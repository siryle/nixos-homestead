//go:build !windows

package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"harbordesk/internal/fileshelf/store"
)

func TestCrossBackendTransferCreatesReadableLocalFile(t *testing.T) {
	root := t.TempDir()
	m := NewManager()
	err := m.writeTransfer(context.Background(), &store.Mount{ID: 1, Kind: store.MountKindLocal, Path: root}, "copied.txt", strings.NewReader("data"), 4, nil)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "copied.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0644 {
		t.Fatalf("transferred file mode=%04o, want 0644", info.Mode().Perm())
	}
}
