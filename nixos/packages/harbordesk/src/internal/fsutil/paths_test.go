package fsutil

import (
	"os"
	"testing"
)

func TestResolveExistingAncestorPreservesResolvedPrefix(t *testing.T) {
	eval := func(name string) (string, error) {
		if name == "/mnt/link" {
			return "/srv/storage/real", nil
		}
		return "", os.ErrNotExist
	}
	got, err := ResolveExistingAncestor("/mnt/link/missing/child", eval)
	if err != nil || got != "/srv/storage/real/missing/child" {
		t.Fatalf("%s %v", got, err)
	}
}
