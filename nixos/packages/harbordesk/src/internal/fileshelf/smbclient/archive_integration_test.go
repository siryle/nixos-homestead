package smbclient

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"harbordesk/internal/fileshelf/store"
)

// Run only against an explicitly configured, disposable test share.
func TestSMBZipPreservesEmptyDirectories(t *testing.T) {
	raw := os.Getenv("HARBORDESK_TEST_SMB_CONFIG")
	if raw == "" {
		t.Skip("disposable SMB share not configured")
	}
	var cfg store.MountConfigSMB
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Dial(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	base := "archive-test-" + uuid.NewString()
	defer c.RemoveAll(base)
	for _, name := range []string{base + "/empty", base + "/nested/empty"} {
		if err := c.MkdirAll(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.CreateFile(base+"/data.txt", strings.NewReader("data")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := c.StreamZip(&out, []string{base}); err != nil {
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
	for _, name := range []string{base + "/", base + "/empty/", base + "/nested/", base + "/nested/empty/"} {
		if f := entries[name]; f == nil || !f.FileInfo().IsDir() {
			t.Errorf("missing directory %q", name)
		}
	}
	f := entries[base+"/data.txt"]
	if f == nil {
		t.Fatal("missing data.txt")
	}
	r, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil || string(data) != "data" {
		t.Fatalf("file content: %q %v", data, err)
	}
}
