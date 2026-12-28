//go:build !windows

package fsops

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCopyReadOnlyDirectoryRestoresModeAfterPopulating(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "source")
	dst := filepath.Join(root, "copy")
	if err := os.MkdirAll(filepath.Join(src, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "nested", "data.txt"), []byte("payload"), 0640); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{src, filepath.Join(src, "nested")} {
		if err := os.Chmod(name, 0555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, name := range []string{src, filepath.Join(src, "nested"), dst, filepath.Join(dst, "nested")} {
			_ = os.Chmod(name, 0755)
		}
	})
	if err := CopyPath(context.Background(), src, dst, 0, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{dst, filepath.Join(dst, "nested")} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != 0555 {
			t.Fatalf("directory mode was not restored: %s %v %v", name, info, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dst, "nested", "data.txt"))
	if err != nil || string(data) != "payload" {
		t.Fatalf("copy content: %q %v", data, err)
	}
}
