package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"harbordesk/internal/fileshelf/store"
)

func TestLocalPagesReuseEntriesButRefreshFileMetadata(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 605; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%04d.txt", i)), []byte("a"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	m := NewManager()
	mount := &store.Mount{ID: 1, Name: "data", Kind: store.MountKindLocal, Path: root}
	ctx := context.Background()
	first, offset, more, err := m.ListDirPage(ctx, mount, "", false, 0, 200)
	if err != nil || len(first) != 200 || !more {
		t.Fatalf("first page: %d %v %v", len(first), more, err)
	}
	if len(m.pages) != 1 || m.pages[0].local == nil {
		t.Fatal("local entry snapshot not retained")
	}
	snapshot := m.pages[0].local
	// A write changes file metadata without changing directory membership.
	if err := os.WriteFile(filepath.Join(root, "file-0200.txt"), []byte("updated"), 0644); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, item := range first {
		seen[item.Name] = true
	}
	for more {
		page, next, hasMore, err := m.ListDirPage(ctx, mount, "", false, offset, 200)
		if err != nil || next <= offset {
			t.Fatalf("page at %d: %v", offset, err)
		}
		if m.pages[0].local != snapshot {
			t.Fatal("later page re-enumerated the directory")
		}
		for _, item := range page {
			if seen[item.Name] {
				t.Fatalf("duplicate entry: %s", item.Name)
			}
			seen[item.Name] = true
			if item.Name == "file-0200.txt" && item.Size != 7 {
				t.Fatalf("stale file metadata: %+v", item)
			}
		}
		offset, more = next, hasMore
	}
	if len(seen) != 605 {
		t.Fatalf("got %d files", len(seen))
	}
	if _, _, _, err := m.ListDirPage(ctx, mount, "", false, 0, 200); err != nil {
		t.Fatal(err)
	}
	if m.pages[0].local == snapshot {
		t.Fatal("refresh retained stale directory snapshot")
	}
}
