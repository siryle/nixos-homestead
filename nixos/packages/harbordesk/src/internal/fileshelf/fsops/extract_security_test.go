package fsops

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func appendTestRarVint(dst []byte, v uint64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if v == 0 {
			return dst
		}
	}
}

type testRar5Entry struct {
	name string
	body []byte
	dir  bool
}

func buildValidRar5Archive(encrypted bool, entries []testRar5Entry) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x01, 0x00})

	writeBlock := func(body, data []byte) {
		sizeVint := appendTestRarVint(nil, uint64(len(body)))
		h := crc32.NewIEEE()
		_, _ = h.Write(sizeVint)
		_, _ = h.Write(body)
		var crc [4]byte
		binary.LittleEndian.PutUint32(crc[:], h.Sum32())
		buf.Write(crc[:])
		buf.Write(sizeVint)
		buf.Write(body)
		buf.Write(data)
	}

	if encrypted {
		var body []byte
		body = appendTestRarVint(body, 4) // encryption header
		body = appendTestRarVint(body, 0) // flags
		body = appendTestRarVint(body, 0) // enc version
		body = appendTestRarVint(body, 0) // enc flags
		body = appendTestRarVint(body, 15)
		body = append(body, make([]byte, 16)...) // salt
		writeBlock(body, nil)
		return buf.Bytes()
	}

	// Main archive header (type 1)
	var mainBody []byte
	mainBody = appendTestRarVint(mainBody, 1)
	mainBody = appendTestRarVint(mainBody, 0)
	mainBody = appendTestRarVint(mainBody, 0)
	writeBlock(mainBody, nil)

	for _, e := range entries {
		var hdrFlags uint64
		if len(e.body) > 0 {
			hdrFlags |= 0x0002
		}
		var fileFlags uint64
		if e.dir {
			fileFlags |= 0x0001
		} else {
			fileFlags |= 0x0004 // data CRC32 present
		}
		var body []byte
		body = appendTestRarVint(body, 2) // file header
		body = appendTestRarVint(body, hdrFlags)
		if hdrFlags&0x0002 != 0 {
			body = appendTestRarVint(body, uint64(len(e.body)))
		}
		body = appendTestRarVint(body, fileFlags)
		body = appendTestRarVint(body, uint64(len(e.body)))
		body = appendTestRarVint(body, 0) // attributes
		if !e.dir {
			var dcrc [4]byte
			binary.LittleEndian.PutUint32(dcrc[:], crc32.ChecksumIEEE(e.body))
			body = append(body, dcrc[:]...)
		}
		body = appendTestRarVint(body, 0) // compression info (method 0 = store)
		body = appendTestRarVint(body, 0) // host OS
		nb := []byte(e.name)
		body = appendTestRarVint(body, uint64(len(nb)))
		body = append(body, nb...)
		writeBlock(body, e.body)
	}

	// End of archive (type 5)
	var endBody []byte
	endBody = appendTestRarVint(endBody, 5)
	endBody = appendTestRarVint(endBody, 0)
	endBody = appendTestRarVint(endBody, 0)
	writeBlock(endBody, nil)
	return buf.Bytes()
}

func TestExtractRar5ArchiveAndSecurityGuards(t *testing.T) {
	tmp := t.TempDir()

	// 1. Valid RAR5 archive with directory and UTF-8 Chinese filename
	okArc := filepath.Join(tmp, "03.笔记.rar")
	data := buildValidRar5Archive(false, []testRar5Entry{
		{name: "笔记/", dir: true},
		{name: "笔记/说明.txt", body: []byte("你好 RAR5 解压")},
	})
	if err := os.WriteFile(okArc, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(tmp, "ok-out")
	var progressCalls int
	if err := ExtractArchiveWithLimit(context.Background(), okArc, dest, 1<<20, func(done, total int64) {
		progressCalls++
	}); err != nil {
		t.Fatalf("expected valid RAR5 extract to succeed, got %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "笔记", "说明.txt"))
	if err != nil {
		t.Fatalf("extracted file missing: %v", err)
	}
	if string(got) != "你好 RAR5 解压" {
		t.Fatalf("unexpected extracted content: %q", string(got))
	}
	if progressCalls == 0 {
		t.Fatal("expected progress callback invoked")
	}

	// 2. Byte limit enforced
	limitDest := filepath.Join(tmp, "limit-out")
	if err := ExtractArchiveWithLimit(context.Background(), okArc, limitDest, 4, nil); err == nil || !strings.Contains(err.Error(), "allowed limit") {
		t.Fatalf("expected limit error, got %v", err)
	}

	// 3. Zip-Slip path traversal rejected
	slipArc := filepath.Join(tmp, "slip.rar")
	if err := os.WriteFile(slipArc, buildValidRar5Archive(false, []testRar5Entry{
		{name: "../escape.txt", body: []byte("nope")},
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	slipDest := filepath.Join(tmp, "slip-out")
	if err := ExtractArchiveWithLimit(context.Background(), slipArc, slipDest, 1<<20, nil); err == nil || !strings.Contains(err.Error(), "unsafe rar entry") {
		t.Fatalf("expected unsafe rar entry error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("traversal entry escaped destination directory")
	}

	// 4. Encrypted RAR5 returns clear Chinese error
	encArc := filepath.Join(tmp, "enc.rar")
	if err := os.WriteFile(encArc, buildValidRar5Archive(true, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ExtractArchiveWithLimit(context.Background(), encArc, filepath.Join(tmp, "enc-out"), 1<<20, nil); err == nil || !strings.Contains(err.Error(), "已加密") {
		t.Fatalf("expected encrypted RAR error, got %v", err)
	}

	// 5. Corrupt RAR returns error
	badArc := filepath.Join(tmp, "bad.rar")
	if err := os.WriteFile(badArc, []byte("not a rar"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ExtractArchiveWithLimit(context.Background(), badArc, filepath.Join(tmp, "bad-out"), 1<<20, nil); err == nil {
		t.Fatal("expected corrupt RAR error")
	}
}

func TestExtractTarGzRejectsUnknownTypeflag(t *testing.T) {
	tmp := t.TempDir()
	arc := filepath.Join(tmp, "bad.tar.gz")
	f, err := os.Create(arc)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name:     "weird-fifo",
		Mode:     0o644,
		Typeflag: tar.TypeFifo,
	}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(tmp, "out")
	err = ExtractArchiveWithLimit(context.Background(), arc, dest, 1<<20, nil)
	if err == nil || !strings.Contains(err.Error(), "unsupported tar entry type") {
		t.Fatalf("expected unsupported tar entry type error, got %v", err)
	}
}

func TestIsPrecompressedExt(t *testing.T) {
	for _, name := range []string{"movie.mp4", "song.FLAC", "photo.JPG", "archive.zip", "clip.mkv"} {
		if !isPrecompressedExt(name) {
			t.Fatalf("expected %s treated as precompressed", name)
		}
	}
	for _, name := range []string{"notes.txt", "data.json", "main.go", "sheet.csv"} {
		if isPrecompressedExt(name) {
			t.Fatalf("expected %s deflated, not precompressed", name)
		}
	}
}
