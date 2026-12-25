package fsops

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiskIdentityIsStableAcrossSubdirectories(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "child")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	a, b := StatDisk(root), StatDisk(sub)
	if a.ID == "" || a.ID != b.ID || a.Total == 0 {
		t.Fatalf("invalid filesystem identity: %+v %+v", a, b)
	}
}
