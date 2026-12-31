package syshelper

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSocketDoesNotOwnSharedDirectory(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "helper.sock")
	if owned, err := prepareSocketDir(sock); err != nil || owned {
		t.Fatalf("existing parent: %t %v", owned, err)
	}
	if owned, err := prepareSocketDir(filepath.Join(dir, "dedicated", "helper.sock")); err != nil || !owned {
		t.Fatalf("new parent: %t %v", owned, err)
	}
	if err := os.WriteFile(sock, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	svc := &Service{cfg: Config{SocketPath: sock}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := svc.Serve(ctx); err == nil {
		t.Fatal("non-socket accepted")
	}
	if data, err := os.ReadFile(sock); err != nil || string(data) != "keep" {
		t.Fatal("existing file replaced")
	}
}
