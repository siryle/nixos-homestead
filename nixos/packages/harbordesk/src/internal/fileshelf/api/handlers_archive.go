package api

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"harbordesk/internal/fileshelf/store"
)

const (
	maxArchiveListEntries      = 500
	maxArchiveScanBytes        = 128 << 20 // 128 MiB cap on scanned archive/decompressed stream bytes
	maxArchiveHeaderCount      = 100000    // sanity ceiling against zero-byte entry DoS
	maxConcurrentRemoteArchive = 2
)

var remoteArchiveSem = make(chan struct{}, maxConcurrentRemoteArchive)

// ArchiveEntry describes a single header entry inside a previewed archive.
type ArchiveEntry struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	IsDir      bool   `json:"isDir"`
	ModTime    string `json:"modTime,omitempty"`
	UnsafePath bool   `json:"unsafePath,omitempty"`
}

type archiveListResponse struct {
	Name         string         `json:"name"`
	Format       string         `json:"format"`
	Entries      []ArchiveEntry `json:"entries"`
	TotalEntries int            `json:"totalEntries"`
	TotalSize    int64          `json:"totalSize"`
	Truncated    bool           `json:"truncated"`
}

func detectArchiveFormat(filename string) string {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(lower, ".tar"):
		return "tar"
	case strings.HasSuffix(lower, ".zip"):
		return "zip"
	case strings.HasSuffix(lower, ".rar"):
		return "rar"
	default:
		return ""
	}
}

func sanitizeArchiveEntryName(raw string) (display string, unsafe bool) {
	normalized := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(normalized, "/") {
		unsafe = true
	}
	parts := strings.Split(normalized, "/")
	for i, seg := range parts {
		if seg == ".." {
			unsafe = true
		}
		if i == 0 && len(seg) >= 2 && seg[1] == ':' && ((seg[0] >= 'a' && seg[0] <= 'z') || (seg[0] >= 'A' && seg[0] <= 'Z')) {
			unsafe = true
		}
	}
	display = strings.TrimLeft(normalized, "/")
	for strings.HasPrefix(display, "./") {
		display = strings.TrimPrefix(display, "./")
	}
	if display == "" {
		display = "."
	}
	return display, unsafe
}

func formatArchiveModTime(t time.Time) string {
	if t.IsZero() || t.Year() <= 1 {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func listZipEntries(ra io.ReaderAt, size int64) ([]ArchiveEntry, int, int64, bool, error) {
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return nil, 0, 0, false, err
	}
	entries := make([]ArchiveEntry, 0, min(len(zr.File), maxArchiveListEntries))
	var totalEntries int
	var totalSize int64
	var truncated bool
	for _, f := range zr.File {
		totalEntries++
		if totalEntries > maxArchiveHeaderCount {
			truncated = true
			totalEntries--
			break
		}
		isDir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/")
		var sz int64
		if !isDir && f.UncompressedSize64 <= uint64(math.MaxInt64) {
			sz = int64(f.UncompressedSize64)
			if sz <= math.MaxInt64-totalSize {
				totalSize += sz
			}
		}
		if len(entries) < maxArchiveListEntries {
			name, unsafe := sanitizeArchiveEntryName(decodeArchiveHeaderName(f.Name))
			entries = append(entries, ArchiveEntry{
				Name:       name,
				Size:       sz,
				IsDir:      isDir,
				ModTime:    formatArchiveModTime(f.Modified),
				UnsafePath: unsafe,
			})
		} else {
			truncated = true
		}
	}
	return entries, totalEntries, totalSize, truncated, nil
}

func listTarEntries(r io.Reader) ([]ArchiveEntry, int, int64, bool, error) {
	tr := tar.NewReader(io.LimitReader(r, maxArchiveScanBytes))
	entries := make([]ArchiveEntry, 0, 64)
	var totalEntries int
	var totalSize int64
	var truncated bool
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// If we hit the scan cap cleanly during a huge tar, mark truncated rather than crashing.
			if totalEntries > 0 && errors.Is(err, io.ErrUnexpectedEOF) {
				truncated = true
				break
			}
			return nil, 0, 0, false, err
		}
		totalEntries++
		if totalEntries > maxArchiveHeaderCount {
			truncated = true
			totalEntries--
			break
		}
		isDir := hdr.Typeflag == tar.TypeDir || strings.HasSuffix(hdr.Name, "/")
		sz := hdr.Size
		if isDir || sz < 0 {
			sz = 0
		}
		if sz <= math.MaxInt64-totalSize {
			totalSize += sz
		}
		if len(entries) < maxArchiveListEntries {
			name, unsafe := sanitizeArchiveEntryName(hdr.Name)
			entries = append(entries, ArchiveEntry{
				Name:       name,
				Size:       sz,
				IsDir:      isDir,
				ModTime:    formatArchiveModTime(hdr.ModTime),
				UnsafePath: unsafe,
			})
		} else {
			truncated = true
		}
	}
	return entries, totalEntries, totalSize, truncated, nil
}

func listTarGzEntries(r io.Reader) ([]ArchiveEntry, int, int64, bool, error) {
	gz, err := gzip.NewReader(io.LimitReader(r, maxArchiveScanBytes))
	if err != nil {
		return nil, 0, 0, false, err
	}
	defer gz.Close()
	return listTarEntries(gz)
}

func (s *Server) handleArchiveList(w http.ResponseWriter, r *http.Request) {
	mountRaw := r.URL.Query().Get("mountId")
	if strings.TrimSpace(mountRaw) == "" {
		mountRaw = r.URL.Query().Get("mount")
	}
	mountID := parseMountID(mountRaw)
	relPath := r.URL.Query().Get("path")

	m, full, cleanRel, code, msg := s.resolveMountAccess(r, mountID, relPath, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if cleanRel == "" {
		writeError(w, http.StatusBadRequest, "请指定压缩文件路径")
		return
	}
	baseName := path.Base(cleanRel)
	if full != "" {
		baseName = filepath.Base(full)
	}
	format := detectArchiveFormat(baseName)
	if format == "" {
		writeError(w, http.StatusBadRequest, "不支持预览该压缩包格式，仅支持 .zip、.rar、.tar、.tar.gz、.tgz")
		return
	}

	var (
		entries      []ArchiveEntry
		totalEntries int
		totalSize    int64
		truncated    bool
		err          error
	)

	if m.Kind == store.MountKindLocal || m.Kind == "" {
		fi, statErr := os.Stat(full)
		if statErr != nil || !fi.Mode().IsRegular() {
			writeError(w, http.StatusNotFound, "文件不存在")
			return
		}
		f, openErr := os.Open(full)
		if openErr != nil {
			writeError(w, http.StatusBadRequest, "无法读取压缩文件")
			return
		}
		defer f.Close()
		switch format {
		case "zip":
			entries, totalEntries, totalSize, truncated, err = listZipEntries(f, fi.Size())
		case "rar":
			entries, totalEntries, totalSize, truncated, err = listRarEntries(f)
		case "tar":
			entries, totalEntries, totalSize, truncated, err = listTarEntries(f)
		case "tar.gz":
			entries, totalEntries, totalSize, truncated, err = listTarGzEntries(f)
		}
	} else {
		select {
		case remoteArchiveSem <- struct{}{}:
			defer func() { <-remoteArchiveSem }()
		case <-r.Context().Done():
			writeError(w, http.StatusRequestTimeout, "请求已取消")
			return
		}
		target, resolveErr := s.Storage.ResolveDownload(r.Context(), m, cleanRel, r.UserAgent(), true)
		if resolveErr != nil {
			writeError(w, http.StatusBadRequest, resolveErr.Error())
			return
		}
		if format == "zip" {
			if ra, ok := target.Stream.(io.ReaderAt); ok && target.Size >= 0 {
				defer target.Stream.Close()
				entries, totalEntries, totalSize, truncated, err = listZipEntries(ra, target.Size)
			} else {
				if target.Size > maxArchiveScanBytes {
					if target.Stream != nil {
						_ = target.Stream.Close()
					}
					writeError(w, http.StatusBadRequest, "压缩包超过远程预览大小上限（128 MB）")
					return
				}
				rc, openErr := s.Storage.OpenDownloadStream(r.Context(), target)
				if openErr != nil {
					writeError(w, http.StatusBadRequest, openErr.Error())
					return
				}
				defer rc.Close()
				tmpBase := s.Cfg.UploadTmpDir
				if tmpBase != "" {
					if mkErr := os.MkdirAll(tmpBase, 0o750); mkErr != nil {
						writeError(w, http.StatusInternalServerError, "无法创建临时缓存目录")
						return
					}
				}
				tmp, tmpErr := os.CreateTemp(tmpBase, "fileshelf-archive-*.zip")
				if tmpErr != nil {
					writeError(w, http.StatusInternalServerError, "无法创建临时文件")
					return
				}
				tmpPath := tmp.Name()
				defer os.Remove(tmpPath)
				defer tmp.Close()
				written, copyErr := io.Copy(tmp, io.LimitReader(rc, maxArchiveScanBytes+1))
				if copyErr != nil {
					writeError(w, http.StatusBadRequest, "读取远程压缩包失败")
					return
				}
				if written > maxArchiveScanBytes {
					writeError(w, http.StatusBadRequest, "压缩包超过远程预览大小上限（128 MB）")
					return
				}
				entries, totalEntries, totalSize, truncated, err = listZipEntries(tmp, written)
			}
		} else if format == "rar" {
			if rs, ok := target.Stream.(io.ReadSeeker); ok {
				defer target.Stream.Close()
				entries, totalEntries, totalSize, truncated, err = listRarEntries(rs)
			} else {
				rc, openErr := s.Storage.OpenDownloadStream(r.Context(), target)
				if openErr != nil {
					writeError(w, http.StatusBadRequest, openErr.Error())
					return
				}
				defer rc.Close()
				entries, totalEntries, totalSize, truncated, err = listRarEntries(rc)
			}
		} else {
			rc, openErr := s.Storage.OpenDownloadStream(r.Context(), target)
			if openErr != nil {
				writeError(w, http.StatusBadRequest, openErr.Error())
				return
			}
			defer rc.Close()
			switch format {
			case "tar":
				entries, totalEntries, totalSize, truncated, err = listTarEntries(rc)
			case "tar.gz":
				entries, totalEntries, totalSize, truncated, err = listTarGzEntries(rc)
			}
		}
	}

	if err != nil {
		if errors.Is(err, errRarEncryptedHeaders) {
			writeError(w, http.StatusUnprocessableEntity, errRarEncryptedHeaders.Error())
			return
		}
		writeError(w, http.StatusUnprocessableEntity, "无法解析压缩包内容")
		return
	}
	if entries == nil {
		entries = []ArchiveEntry{}
	}
	writeJSON(w, http.StatusOK, archiveListResponse{
		Name:         baseName,
		Format:       format,
		Entries:      entries,
		TotalEntries: totalEntries,
		TotalSize:    totalSize,
		Truncated:    truncated,
	})
}
