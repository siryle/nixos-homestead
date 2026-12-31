package fsops

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"mime"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwaples/rardecode/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const TrashDirName = ".fileshelf_trash"

const (
	maxArchiveEntries = 100_000
	maxArchiveBytes   = int64(100) << 30
)

var ErrPathEscape = errors.New("path escapes mount root")

type FileItem struct {
	MountID   int64      `json:"mountId"`
	MountName string     `json:"mountName,omitempty"`
	Name      string     `json:"name"`
	RelPath   string     `json:"relPath"`
	IsDir     bool       `json:"isDir"`
	Size      int64      `json:"size"`
	ModTime   time.Time  `json:"modTime"`
	CreatedAt *time.Time `json:"createdAt,omitempty"`
	AccessAt  *time.Time `json:"accessAt,omitempty"`
	Ext       string     `json:"ext"`
	Kind      string     `json:"kind"` // folder | image | video | audio | pdf | code | archive | file
	Mime      string     `json:"mime"`
	Perm      string     `json:"perm"`
	Owner     string     `json:"owner,omitempty"`
	Group     string     `json:"group,omitempty"`
	HasThumb  bool       `json:"hasThumb"`
	Starred   bool       `json:"starred"`
}

// NormalizeRel normalizes any client-supplied relative path to forward-slash form with no leading slash.
func NormalizeRel(rel string) string {
	rel = strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	clean := path.Clean("/" + rel)
	clean = strings.TrimPrefix(clean, "/")
	if clean == "." {
		return ""
	}
	return clean
}

// SafeJoin safely resolves relPath under rootDir, preventing traversal & symlink escapes.
func SafeJoin(rootDir, relPath string) (string, string, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", "", err
	}
	cleanRel := NormalizeRel(relPath)
	if strings.EqualFold(strings.SplitN(cleanRel, "/", 2)[0], TrashDirName) {
		return "", "", ErrPathEscape
	}

	candidate := filepath.Join(absRoot, filepath.FromSlash(cleanRel))
	relCheck, err := filepath.Rel(absRoot, candidate)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", "", ErrPathEscape
	}

	// An in-mount link can also alias a restricted subtree.
	for cur := candidate; cur != absRoot; cur = filepath.Dir(cur) {
		fi, e := os.Lstat(cur)
		if e != nil && !os.IsNotExist(e) {
			return "", "", e
		}
		if fi != nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", "", ErrPathEscape
		}
		if filepath.Dir(cur) == cur {
			return "", "", ErrPathEscape
		}
	}
	return candidate, cleanRel, nil
}

// SafeTrashPath resolves a file inside <root>/.fileshelf_trash/<trashRel> safely.
func SafeTrashPath(rootDir, trashRel string) (string, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", err
	}
	trashRoot := filepath.Join(absRoot, TrashDirName)
	clean := NormalizeRel(trashRel)
	if clean == "" || clean != trashRel || strings.Contains(clean, "/") {
		return "", ErrPathEscape
	}
	target := filepath.Join(trashRoot, filepath.FromSlash(clean))
	relCheck, err := filepath.Rel(trashRoot, target)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", ErrPathEscape
	}
	if err := rejectSymlinkPathUnder(absRoot, trashRoot); err != nil {
		return "", err
	}
	if err := rejectSymlinkPathUnder(absRoot, target); err != nil {
		return "", err
	}
	return target, nil
}

func ClassifyFile(name string, isDir bool) (kind string, ext string, mimeType string, hasThumb bool) {
	if isDir {
		return "folder", "", "inode/directory", false
	}
	rawExt := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	ext = strings.ToUpper(rawExt)
	mimeType = mime.TypeByExtension("." + rawExt)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	switch rawExt {
	case "jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "avif", "ico":
		return "image", ext, mimeType, rawExt != "svg" && rawExt != "ico" && rawExt != "avif"
	case "mp4", "mkv", "mov", "webm", "avi", "m4v", "m2ts", "flv", "wmv", "rmvb", "rm", "vob", "mpg", "mpeg":
		return "video", ext, mimeType, true
	case "mp3", "flac", "wav", "aac", "ogg", "m4a", "opus", "wma", "ape", "cue", "wv", "tta", "dsf", "dff":
		return "audio", ext, mimeType, false
	case "pdf":
		return "pdf", ext, "application/pdf", false
	case "dxf":
		return "cad", ext, "application/dxf", false
	case "vsdx", "vsdm":
		return "diagram", ext, "application/vnd.ms-visio.drawing", false
	case "docx":
		return "document", ext, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", false
	case "xlsx":
		return "spreadsheet", ext, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", false
	case "pptx":
		return "presentation", ext, "application/vnd.openxmlformats-officedocument.presentationml.presentation", false
	case "zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar", "zst":
		return "archive", ext, mimeType, false
	case "md", "markdown", "mdx", "txt", "json", "yml", "yaml", "toml", "ini", "conf", "env", "log",
		"go", "ts", "tsx", "js", "jsx", "py", "rs", "java", "c", "cpp", "h", "sh",
		"css", "html", "xml", "sql", "dockerfile", "csv":
		return "code", ext, "text/plain; charset=utf-8", false
	default:
		lower := strings.ToLower(name)
		if lower == "dockerfile" || lower == "makefile" || lower == "readme" || lower == "license" {
			return "code", "TXT", "text/plain; charset=utf-8", false
		}
		return "file", ext, mimeType, false
	}
}

func BuildFileItem(mountID int64, mountName, relPath string, info os.FileInfo) FileItem {
	kind, ext, mimeType, hasThumb := ClassifyFile(info.Name(), info.IsDir())
	return FileItem{
		MountID:   mountID,
		MountName: mountName,
		Name:      info.Name(),
		RelPath:   relPath,
		IsDir:     info.IsDir(),
		Size:      info.Size(),
		ModTime:   info.ModTime(),
		Ext:       ext,
		Kind:      kind,
		Mime:      mimeType,
		Perm:      info.Mode().String(),
		HasThumb:  hasThumb,
	}
}

func BuildFileItemWithPath(mountID int64, mountName, relPath, fullPath string, info os.FileInfo) FileItem {
	it := BuildFileItem(mountID, mountName, relPath, info)
	if fullPath != "" {
		meta := collectFileMeta(fullPath, info)
		it.CreatedAt = meta.CreatedAt
		it.AccessAt = meta.AccessAt
		it.Owner = meta.Owner
		it.Group = meta.Group
	}
	return it
}

func ListDir(mountID int64, mountName, rootDir, relPath string, showHidden bool) ([]FileItem, error) {
	fullDir, cleanRel, err := SafeJoin(rootDir, relPath)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(fullDir)
	if err != nil {
		return nil, err
	}
	items := make([]FileItem, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.Type()&os.ModeSymlink != 0 || strings.EqualFold(name, TrashDirName) {
			continue
		}
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		childRel := name
		if cleanRel != "" {
			childRel = cleanRel + "/" + name
		}
		items = append(items, BuildFileItemWithPath(mountID, mountName, childRel, filepath.Join(fullDir, name), info))
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	return items, nil
}

// DirSnapshot holds only sorted directory entries; metadata is read per page.
type DirSnapshot struct {
	root, rel string
	entries   []os.DirEntry
}

func ReadDirSnapshot(ctx context.Context, rootDir, relPath string, showHidden bool) (*DirSnapshot, error) {
	fullDir, cleanRel, err := SafeJoin(rootDir, relPath)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(fullDir)
	if err != nil {
		return nil, err
	}
	filtered := make([]os.DirEntry, 0, len(entries))
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := e.Name()
		if e.Type()&os.ModeSymlink != 0 || strings.EqualFold(name, TrashDirName) {
			continue
		}
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		filtered = append(filtered, e)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		idi := filtered[i].IsDir()
		idj := filtered[j].IsDir()
		if idi != idj {
			return idi
		}
		return strings.ToLower(filtered[i].Name()) < strings.ToLower(filtered[j].Name())
	})

	return &DirSnapshot{root: rootDir, rel: cleanRel, entries: filtered}, nil
}
func (s *DirSnapshot) Len() int { return len(s.entries) }
func (s *DirSnapshot) Page(ctx context.Context, mountID int64, mountName string, offset, limit int) ([]FileItem, int, bool, error) {
	fullDir, cleanRel, err := SafeJoin(s.root, s.rel)
	if err != nil {
		return nil, offset, false, err
	}
	offset = max(0, offset)
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	filtered := s.entries
	if offset >= len(filtered) {
		return []FileItem{}, offset, false, nil
	}
	end := offset + limit
	if end > len(filtered) {
		end = len(filtered)
	}
	items := make([]FileItem, 0, end-offset)
	for _, e := range filtered[offset:end] {
		if err := ctx.Err(); err != nil {
			return nil, offset, false, err
		}
		info, err := os.Lstat(filepath.Join(fullDir, e.Name()))
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			// A disappearing or unreadable entry should not make the whole mount
			// appear offline. It will be retried on the next refresh.
			continue
		}
		childRel := e.Name()
		if cleanRel != "" {
			childRel = cleanRel + "/" + e.Name()
		}
		items = append(items, BuildFileItemWithPath(mountID, mountName, childRel, filepath.Join(fullDir, e.Name()), info))
	}
	return items, end, end < len(filtered), nil
}

func CalcSize(ctx context.Context, fullPath string) (int64, error) {
	var total int64
	err := filepath.WalkDir(fullPath, func(_ string, d os.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || d.IsDir() {
			return err
		}
		fi, err := d.Info()
		if err == nil {
			total += fi.Size()
		}
		return err
	})
	return total, err
}

type ProgressFn func(doneBytes, totalBytes int64)

// CheckCopyDestination also handles overlapping local mounts and symlink aliases.
func CheckCopyDestination(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	for {
		real, err := filepath.EvalSymlinks(dst)
		if err == nil {
			dst = real
			fi, err := os.Stat(dst)
			if err != nil {
				return err
			}
			if os.SameFile(info, fi) {
				return errors.New("不能把目录复制或移动到自身或其子目录")
			}
			if !info.IsDir() {
				return nil
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(dst)
		if parent == dst {
			return nil
		}
		dst = parent
	}
}

func CopyPath(ctx context.Context, src, dst string, total int64, progress ProgressFn) error {
	if err := CheckCopyDestination(src, dst); err != nil {
		return err
	}
	return publishCopy(ctx, src, dst, total, progress, nil)
}

// Keep incomplete trees out of the final namespace, including across devices.
func publishCopy(ctx context.Context, src, dst string, total int64, progress ProgressFn, record *[]copiedEntry) (result error) {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	var copied int64
	if !info.IsDir() {
		return copyRecursive(ctx, src, dst, &copied, total, progress, record, false)
	}
	parent := filepath.Dir(dst)
	if err := rejectSymlinkPath(parent); err != nil {
		return err
	}
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".fileshelf-copy-*")
	if err != nil {
		return err
	}
	original, err := os.Lstat(stage)
	if err != nil {
		return err
	}
	ownsStage := func() bool { current, e := os.Lstat(stage); return e == nil && os.SameFile(original, current) }
	defer func() {
		if result == nil || !ownsStage() {
			return
		}
		// A completed read-only subdirectory may need owner write access for cleanup.
		_ = filepath.WalkDir(stage, func(name string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				return os.Chmod(name, 0700)
			}
			return err
		})
		result = errors.Join(result, os.RemoveAll(stage))
	}()
	if err := copyRecursive(ctx, src, stage, &copied, total, progress, record, true); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ownsStage() {
		return errors.New("复制暂存目录已被替换")
	}
	return RenameExclusive(stage, dst)
}

func copyRecursive(ctx context.Context, src, dst string, copied *int64, total int64, progress ProgressFn, record *[]copiedEntry, staged bool) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to copy symlink %q", src)
	}
	if record != nil {
		// Capture file identity now. Windows can defer allocating it until SameFile.
		if !os.SameFile(info, info) {
			return errors.New("无法确认源文件身份")
		}
		*record = append(*record, copiedEntry{src, info})
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return os.ErrInvalid
	}
	if info.IsDir() {
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		if err := rejectSymlinkPath(dst); err != nil {
			return err
		}
		// Populate read-only source directories before restoring their exact mode.
		if !staged {
			if err := os.Mkdir(dst, info.Mode().Perm()|0700); err != nil {
				return err
			}
		}
		defer func() { result = errors.Join(result, os.Chmod(dst, info.Mode().Perm())) }()
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyRecursive(ctx, filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), copied, total, progress, record, false); err != nil {
				return err
			}
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := rejectSymlinkPath(dst); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.CreateTemp(filepath.Dir(dst), ".fileshelf-copy-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer func() {
		if out != nil {
			out.Close()
		}
	}()
	start := *copied

	buf := make([]byte, 256*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			*copied += int64(n)
			if progress != nil {
				progress(*copied, total)
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if fi, err := in.Stat(); err != nil || !SameSource(info, fi) {
		return errors.New("源文件在复制时发生变化")
	}
	if *copied-start != info.Size() {
		return errors.New("源文件大小在复制时发生变化")
	}
	if err := out.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	tmp := out.Name()
	err = out.Close()
	out = nil
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return RenameExclusive(tmp, dst)
}

// rejectSymlinkPath prevents writes through any pre-existing symlink anywhere
// along target's ancestry.
func rejectSymlinkPath(target string) error {
	return rejectSymlinkPathUnder("", target)
}

// rejectSymlinkPathUnder walks every ancestor from target up to root (or the
// filesystem root when root is empty) and Lstats every existing component
// without stopping at the first non-symlink directory.
func rejectSymlinkPathUnder(root, target string) error {
	cur, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	var absRoot string
	if root != "" {
		absRoot, err = filepath.Abs(root)
		if err != nil {
			return err
		}
	}
	for {
		if absRoot != "" && cur == absRoot {
			return nil
		}
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("refusing to write through symlink %q", cur)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		cur = parent
	}
}

type copiedEntry struct {
	name string
	info os.FileInfo
}

func SameSource(before, after os.FileInfo) bool {
	return os.SameFile(before, after) && (before.IsDir() || before.Size() == after.Size() && before.ModTime().Equal(after.ModTime()))
}

// Only a cross-device error allows a move to fall back to copy and delete.
func MovePath(ctx context.Context, src, dst string, total int64, progress ProgressFn) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := CheckCopyDestination(src, dst); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := RenameExclusive(src, dst); err == nil {
		if progress != nil {
			progress(total, total)
		}
		return nil
	} else if !errors.Is(err, crossDevice) {
		return err
	}
	return moveAcrossDevices(ctx, src, dst, total, progress)
}

func moveAcrossDevices(ctx context.Context, src, dst string, total int64, progress ProgressFn) error {
	var entries []copiedEntry
	if err := publishCopy(ctx, src, dst, total, progress, &entries); err != nil {
		return err
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return err
		}
		e := entries[i]
		fi, err := os.Lstat(e.name)
		if err != nil {
			return err
		}
		if !SameSource(e.info, fi) {
			return errors.New("源文件已变化，保留源文件")
		}
		// Remove fails on nonempty directories, preserving newly added files.
		if err := os.Remove(e.name); err != nil {
			return err
		}
	}
	return nil
}

// StreamZip writes one or more files/directories directly into w as a ZIP stream.
func StreamZip(w io.Writer, rootDir string, relPaths []string) error {
	zw := zip.NewWriter(w)

	for _, rel := range relPaths {
		full, cleanRel, err := SafeJoin(rootDir, rel)
		if err != nil {
			return err
		}
		basePrefix := filepath.Base(full)
		if cleanRel == "" {
			basePrefix = "root"
		}
		info, err := os.Stat(full)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			if err := addFileToZip(zw, full, basePrefix, info); err != nil {
				return err
			}
			continue
		}
		err = filepath.WalkDir(full, func(p string, d os.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if strings.EqualFold(d.Name(), TrashDirName) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			sub, err := filepath.Rel(full, p)
			if err != nil {
				return err
			}
			arcName := path.Join(basePrefix, filepath.ToSlash(sub))
			return addFileToZip(zw, p, arcName, fi)
		})
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

func addFileToZip(zw *zip.Writer, fullPath, arcName string, info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil
	}
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name = arcName
	if info.IsDir() {
		hdr.Name += "/"
		_, err = zw.CreateHeader(hdr)
		return err
	}
	if isPrecompressedExt(info.Name()) {
		hdr.Method = zip.Store
	} else {
		hdr.Method = zip.Deflate
	}
	f, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	in, err := os.Open(fullPath)
	if err != nil {
		return err
	}
	defer in.Close()
	n, err := io.Copy(f, in)
	if err == nil && n != info.Size() {
		return io.ErrUnexpectedEOF
	}
	return err
}

func isPrecompressedExt(name string) bool {
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(name), ".")) {
	case "mp4", "mkv", "avi", "mov", "webm", "flv", "m4v", "wmv", "rmvb",
		"mp3", "m4a", "aac", "flac", "ogg", "opus", "wma", "ape", "wv",
		"jpg", "jpeg", "png", "webp", "gif", "avif", "heic",
		"zip", "gz", "tgz", "bz2", "xz", "zst", "7z", "rar", "pdf":
		return true
	default:
		return false
	}
}

// ExtractArchive extracts .zip, .tar.gz/.tgz, or .rar safely into destDir (preventing Zip Slip).
func ExtractArchive(ctx context.Context, archivePath, destDir string, progress ProgressFn) error {
	return ExtractArchiveWithLimit(ctx, archivePath, destDir, maxArchiveBytes, progress)
}

// ExtractArchiveWithLimit extracts .zip, .tar.gz/.tgz, or .rar enforcing a byte limit and free-space reserve.
func ExtractArchiveWithLimit(ctx context.Context, archivePath, destDir string, maxBytes int64, progress ProgressFn) error {
	if maxBytes <= 0 || maxBytes > maxArchiveBytes {
		maxBytes = maxArchiveBytes
	}
	lower := strings.ToLower(archivePath)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	if du := StatDisk(destDir); du.Total > 0 && du.Free < 256<<20 {
		return errors.New("目标磁盘剩余空间不足（低于 256 MiB），已取消解压")
	}
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractZipLimit(ctx, archivePath, destDir, maxBytes, progress)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return extractTarGzLimit(ctx, archivePath, destDir, maxBytes, progress)
	case strings.HasSuffix(lower, ".rar"):
		return extractRarLimit(ctx, archivePath, destDir, maxBytes, progress)
	default:
		return fmt.Errorf("unsupported archive format: %s", filepath.Ext(archivePath))
	}
}

// infoZipUnicodePath returns the UTF-8 filename from Info-ZIP Unicode Path extra field (0x7075)
// when present and matching the CRC32 of the legacy header name.
func infoZipUnicodePath(rawName string, extra []byte) (string, bool) {
	rawCRC := crc32.ChecksumIEEE([]byte(rawName))
	for len(extra) >= 4 {
		tag := binary.LittleEndian.Uint16(extra[0:2])
		size := int(binary.LittleEndian.Uint16(extra[2:4]))
		extra = extra[4:]
		if size > len(extra) {
			return "", false
		}
		field := extra[:size]
		extra = extra[size:]
		if tag != 0x7075 || len(field) < 5 {
			continue
		}
		if field[0] != 1 {
			continue
		}
		if binary.LittleEndian.Uint32(field[1:5]) != rawCRC {
			continue
		}
		decoded := string(field[5:])
		if decoded != "" && utf8.ValidString(decoded) && !strings.ContainsRune(decoded, 0) {
			return decoded, true
		}
	}
	return "", false
}

// decodeArchiveName converts legacy non-UTF-8 (e.g. Windows GBK/GB18030) archive entry names to UTF-8.
func decodeArchiveName(name string, nonUTF8 bool) string {
	if !nonUTF8 && utf8.ValidString(name) {
		return name
	}
	if utf8.ValidString(name) {
		return name
	}
	if decoded, err := simplifiedchinese.GB18030.NewDecoder().String(name); err == nil &&
		utf8.ValidString(decoded) &&
		!strings.ContainsRune(decoded, utf8.RuneError) &&
		!strings.ContainsRune(decoded, 0) {
		return decoded
	}
	return name
}

func decodeZipEntryName(f *zip.File) string {
	if u, ok := infoZipUnicodePath(f.Name, f.Extra); ok {
		return u
	}
	return decodeArchiveName(f.Name, f.NonUTF8)
}

func extractZipLimit(ctx context.Context, archivePath, destDir string, maxBytes int64, progress ProgressFn) error {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer r.Close()

	if len(r.File) > maxArchiveEntries {
		return fmt.Errorf("archive has too many entries")
	}
	var declaredTotal int64
	for _, f := range r.File {
		if f.UncompressedSize64 > uint64(maxBytes) || declaredTotal > maxBytes-int64(f.UncompressedSize64) {
			return fmt.Errorf("archive expands beyond the allowed limit")
		}
		declaredTotal += int64(f.UncompressedSize64)
	}
	var done int64
	absDest, _ := filepath.Abs(destDir)

	for _, f := range r.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		entryName := decodeZipEntryName(f)
		target, cleanRel, err := SafeJoin(absDest, entryName)
		if err != nil {
			return fmt.Errorf("unsafe zip entry %q: %w", entryName, err)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink zip entry %q", entryName)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(entryName, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if cleanRel == "" {
			return fmt.Errorf("unsafe zip entry %q", entryName)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.CreateTemp(filepath.Dir(target), ".fileshelf-zip-*")
		if err != nil {
			rc.Close()
			return err
		}
		remaining := maxBytes - done
		n, err := copyWithProgress(ctx, out, rc, remaining, done, declaredTotal, progress)
		if err == nil {
			err = out.Chmod(0o644)
		}
		err = errors.Join(err, out.Close(), rc.Close(), ctx.Err())
		if err == nil {
			err = RenameExclusive(out.Name(), target)
		}
		if err != nil {
			_ = os.Remove(out.Name())
			return err
		}
		done += n
		if progress != nil {
			progress(done, declaredTotal)
		}
	}
	return nil
}

func copyWithProgress(ctx context.Context, dst io.Writer, src io.Reader, maxBytes int64, baseDone, total int64, progress ProgressFn) (int64, error) {
	buf := make([]byte, 128<<10)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxBytes {
				return written, errors.New("archive expands beyond the allowed limit")
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return written, werr
			}
			if progress != nil {
				progress(baseDone+written, total)
			}
		}
		if errors.Is(rerr, io.EOF) {
			return written, nil
		}
		if rerr != nil {
			return written, rerr
		}
	}
}

type countingReader struct {
	r    io.Reader
	read int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += int64(n)
	return n, err
}

type ctxLimitedReader struct {
	ctx    context.Context
	r      io.Reader
	remain int64
}

func (c *ctxLimitedReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	if c.remain <= 0 {
		return 0, errors.New("archive expands beyond the allowed limit")
	}
	if int64(len(p)) > c.remain {
		p = p[:c.remain]
	}
	n, err := c.r.Read(p)
	c.remain -= int64(n)
	return n, err
}

func extractTarGzLimit(ctx context.Context, archivePath, destDir string, maxBytes int64, progress ProgressFn) error {
	fi, err := os.Stat(archivePath)
	if err != nil {
		return err
	}
	in, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer in.Close()

	cr := &countingReader{r: in}
	gz, err := gzip.NewReader(cr)
	if err != nil {
		return err
	}
	defer gz.Close()

	// Bound total decompressed tar stream (headers + payload + skipped/unknown entries).
	streamBudget := maxBytes + int64(maxArchiveEntries)*1024
	if streamBudget < maxBytes {
		streamBudget = maxBytes
	}
	tr := tar.NewReader(&ctxLimitedReader{ctx: ctx, r: gz, remain: streamBudget + 1})
	absDest, _ := filepath.Abs(destDir)
	var done int64
	var entries int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		entries++
		if entries > maxArchiveEntries {
			return fmt.Errorf("archive has too many entries")
		}
		if hdr.Size < 0 || hdr.Size > maxBytes || done > maxBytes-hdr.Size {
			return fmt.Errorf("archive expands beyond the allowed limit")
		}
		entryName := decodeArchiveName(hdr.Name, true)
		if isUnsafeArchivePath(entryName) {
			return fmt.Errorf("unsafe tar entry %q: %w", entryName, ErrPathEscape)
		}
		target, cleanRel, rerr := SafeJoin(absDest, entryName)
		if rerr != nil {
			return fmt.Errorf("unsafe tar entry %q: %w", entryName, rerr)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if cleanRel == "" {
				return fmt.Errorf("unsafe tar entry %q", entryName)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.CreateTemp(filepath.Dir(target), ".fileshelf-tar-*")
			if err != nil {
				return err
			}
			remaining := maxBytes - done
			var tarProg ProgressFn
			if progress != nil {
				tarProg = func(_, _ int64) { progress(cr.read, fi.Size()) }
			}
			n, err := copyWithProgress(ctx, out, tr, remaining, done, fi.Size(), tarProg)
			if err == nil {
				err = out.Chmod(0o644)
			}
			err = errors.Join(err, out.Close(), ctx.Err())
			if err == nil {
				err = RenameExclusive(out.Name(), target)
			}
			if err != nil {
				_ = os.Remove(out.Name())
				return err
			}
			done += n
			if progress != nil {
				progress(cr.read, fi.Size())
			}
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("refusing link tar entry %q", hdr.Name)
		case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			done += hdr.Size
		default:
			return fmt.Errorf("unsupported tar entry type %q for %q", hdr.Typeflag, hdr.Name)
		}
	}
	if progress != nil {
		progress(fi.Size(), fi.Size())
	}
	return nil
}

const maxRarExtractDictBytes = 256 << 20 // cap decoder dictionary memory on 16 GiB NAS hosts

func isRarEncryptedErr(err error) bool {
	return errors.Is(err, rardecode.ErrArchiveEncrypted) ||
		errors.Is(err, rardecode.ErrArchivedFileEncrypted) ||
		errors.Is(err, rardecode.ErrBadPassword)
}

func isUnsafeArchivePath(raw string) bool {
	norm := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(norm, "/") {
		return true
	}
	for i, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
		if i == 0 && len(seg) >= 2 && seg[1] == ':' && ((seg[0] >= 'a' && seg[0] <= 'z') || (seg[0] >= 'A' && seg[0] <= 'Z')) {
			return true
		}
	}
	return false
}

func extractRarLimit(ctx context.Context, archivePath, destDir string, maxBytes int64, progress ProgressFn) error {
	fi, err := os.Stat(archivePath)
	if err != nil {
		return err
	}
	in, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer in.Close()

	cr := &countingReader{r: in}
	rr, err := rardecode.NewReader(cr, rardecode.MaxDictionarySize(maxRarExtractDictBytes))
	if err != nil {
		if isRarEncryptedErr(err) {
			return errors.New("此 RAR 压缩包已加密，暂不支持在线解压")
		}
		return err
	}

	absDest, _ := filepath.Abs(destDir)
	var done int64
	var entries int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := rr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if isRarEncryptedErr(err) {
				return errors.New("此 RAR 压缩包已加密，暂不支持在线解压")
			}
			return err
		}
		entries++
		if entries > maxArchiveEntries {
			return fmt.Errorf("archive has too many entries")
		}
		if hdr.HeaderEncrypted || hdr.Encrypted {
			return errors.New("此 RAR 压缩包已加密，暂不支持在线解压")
		}
		if hdr.LinkType != rardecode.LinkTypeNone || hdr.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing link rar entry %q", hdr.Name)
		}
		if !hdr.UnKnownSize && (hdr.UnPackedSize < 0 || hdr.UnPackedSize > maxBytes || done > maxBytes-hdr.UnPackedSize) {
			return fmt.Errorf("archive expands beyond the allowed limit")
		}
		entryName := decodeArchiveName(hdr.Name, true)
		if isUnsafeArchivePath(entryName) {
			return fmt.Errorf("unsafe rar entry %q: %w", entryName, ErrPathEscape)
		}
		target, cleanRel, rerr := SafeJoin(absDest, entryName)
		if rerr != nil {
			return fmt.Errorf("unsafe rar entry %q: %w", entryName, rerr)
		}
		if hdr.IsDir || strings.HasSuffix(entryName, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if cleanRel == "" {
			return fmt.Errorf("unsafe rar entry %q", entryName)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.CreateTemp(filepath.Dir(target), ".fileshelf-rar-*")
		if err != nil {
			return err
		}
		remaining := maxBytes - done
		var rarProg ProgressFn
		if progress != nil {
			rarProg = func(_, _ int64) { progress(cr.read, fi.Size()) }
		}
		n, err := copyWithProgress(ctx, out, rr, remaining, done, fi.Size(), rarProg)
		if err == nil {
			err = out.Chmod(0o644)
		}
		err = errors.Join(err, out.Close(), ctx.Err())
		if err == nil {
			err = RenameExclusive(out.Name(), target)
		}
		if err != nil {
			_ = os.Remove(out.Name())
			if isRarEncryptedErr(err) {
				return errors.New("此 RAR 压缩包已加密，暂不支持在线解压")
			}
			return err
		}
		done += n
		if progress != nil {
			progress(cr.read, fi.Size())
		}
	}
	if progress != nil {
		progress(fi.Size(), fi.Size())
	}
	return nil
}

// WithUniqueDest checks each candidate, then uses the caller's exclusive
// creation operation to arbitrate concurrent requests.
func WithUniqueDest(dst string, create func(string) error) (string, error) {
	ext := filepath.Ext(dst)
	stem := strings.TrimSuffix(dst, ext)
	for i := 0; i < 10000; i++ {
		candidate := dst
		if i > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		if _, err := os.Lstat(candidate); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", err
		}
		err := create(candidate)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return candidate, err
	}
	return "", errors.New("无法分配不重名的目标路径")
}
