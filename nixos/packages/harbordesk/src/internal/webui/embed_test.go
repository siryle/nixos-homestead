package webui

import (
	"io/fs"
	"testing"
)

func TestEmbeddedFSContainsIndex(t *testing.T) {
	sub, err := FS()
	if err != nil {
		t.Fatalf("FS(): %v", err)
	}
	info, err := fs.Stat(sub, "index.html")
	if err != nil || info.Size() == 0 {
		t.Fatalf("embedded index.html missing or empty: info=%v err=%v", info, err)
	}
}
