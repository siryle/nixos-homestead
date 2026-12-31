package fsops

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
