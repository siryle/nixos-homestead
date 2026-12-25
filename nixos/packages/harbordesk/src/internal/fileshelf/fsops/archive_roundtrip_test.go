package fsops

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestStreamZipPreservesEmptyDirectories(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"empty", "tree/nested/empty", "tree/with-file"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "tree/with-file/data.txt"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := StreamZip(&out, root, []string{"empty", "tree"}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	entries := make(map[string]*zip.File)
	for _, f := range zr.File {
		entries[f.Name] = f
	}
	for _, name := range []string{"empty/", "tree/", "tree/nested/", "tree/nested/empty/", "tree/with-file/"} {
		if f := entries[name]; f == nil || !f.FileInfo().IsDir() {
			t.Errorf("missing directory %q", name)
		}
	}
	if entries["tree/with-file/data.txt"] == nil {
		t.Fatal("missing file")
	}
}
