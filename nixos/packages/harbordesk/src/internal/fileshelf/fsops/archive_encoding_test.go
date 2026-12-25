package fsops

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func mustEncodeGBK(t *testing.T, s string) string {
	t.Helper()
	out, err := simplifiedchinese.GBK.NewEncoder().String(s)
	if err != nil {
		t.Fatalf("encode gbk %q: %v", s, err)
	}
	return out
}

func makeUnicodePathExtra(rawName, utf8Name string) []byte {
	fieldLen := 1 + 4 + len(utf8Name)
	buf := make([]byte, 4+fieldLen)
	binary.LittleEndian.PutUint16(buf[0:2], 0x7075)
	binary.LittleEndian.PutUint16(buf[2:4], uint16(fieldLen))
	buf[4] = 1
	binary.LittleEndian.PutUint32(buf[5:9], crc32.ChecksumIEEE([]byte(rawName)))
	copy(buf[9:], utf8Name)
	return buf
}

func TestExtractZipDecodesGBKAndInfoZipUnicodeNames(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "sample.zip")
	dest := filepath.Join(tmp, "out")

	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)

	// 1. Legacy Windows GBK entry (no UTF-8 flag), matching exact mojibake bytes for "plt文件".
	gbkDir := mustEncodeGBK(t, "plt文件/")
	gbkFile := mustEncodeGBK(t, "plt文件/说明.txt")
	if _, err := zw.CreateHeader(&zip.FileHeader{
		Name:    gbkDir,
		NonUTF8: true,
	}); err != nil {
		t.Fatal(err)
	}
	w1, err := zw.CreateHeader(&zip.FileHeader{
		Name:    gbkFile,
		NonUTF8: true,
		Method:  zip.Deflate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w1.Write([]byte("ok-gbk")); err != nil {
		t.Fatal(err)
	}

	// 2. Entry with Info-ZIP Unicode Path extra field (0x7075).
	rawLegacy := "raw_fallback.txt"
	utf8Target := "unicode目录/日本語.txt"
	w2, err := zw.CreateHeader(&zip.FileHeader{
		Name:    rawLegacy,
		NonUTF8: true,
		Extra:   makeUnicodePathExtra(rawLegacy, utf8Target),
		Method:  zip.Deflate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w2.Write([]byte("ok-unicode-extra")); err != nil {
		t.Fatal(err)
	}

	// 3. Standard UTF-8 entry without NonUTF8.
	w3, err := zw.Create("中文目录/Config.ini")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w3.Write([]byte("ok-utf8")); err != nil {
		t.Fatal(err)
	}

	// 4. Invalid CRC32 on 0x7075 should be ignored and fall back to GBK decoding.
	badExtra := makeUnicodePathExtra("wrong-name", "should-not-use.txt")
	gbkFallback := mustEncodeGBK(t, "备用目录/文件.txt")
	w4, err := zw.CreateHeader(&zip.FileHeader{
		Name:    gbkFallback,
		NonUTF8: true,
		Extra:   badExtra,
		Method:  zip.Deflate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w4.Write([]byte("ok-fallback")); err != nil {
		t.Fatal(err)
	}

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	if err := ExtractArchive(context.Background(), zipPath, dest, nil); err != nil {
		t.Fatalf("ExtractArchive failed: %v", err)
	}

	cases := map[string]string{
		filepath.Join(dest, "plt文件", "说明.txt"):      "ok-gbk",
		filepath.Join(dest, "unicode目录", "日本語.txt"): "ok-unicode-extra",
		filepath.Join(dest, "中文目录", "Config.ini"):   "ok-utf8",
		filepath.Join(dest, "备用目录", "文件.txt"):       "ok-fallback",
	}
	for p, want := range cases {
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("expected extracted file %s: %v", p, err)
		}
		if string(got) != want {
			t.Fatalf("file %s = %q, want %q", p, string(got), want)
		}
	}
}

func TestExtractZipContainsDecodedTraversalInsideDest(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "slip.zip")
	dest := filepath.Join(tmp, "out")

	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	raw := "safe.txt"
	w, err := zw.CreateHeader(&zip.FileHeader{
		Name:    raw,
		NonUTF8: true,
		Extra:   makeUnicodePathExtra(raw, "../escape.txt"),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("clamped"))
	_ = zw.Close()
	_ = zf.Close()

	if err := ExtractArchive(context.Background(), zipPath, dest, nil); err != nil {
		t.Fatalf("ExtractArchive failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("decoded ../escape.txt escaped extraction root")
	}
	if got, err := os.ReadFile(filepath.Join(dest, "escape.txt")); err != nil || string(got) != "clamped" {
		t.Fatalf("expected file clamped inside dest, got=%q err=%v", string(got), err)
	}
}
