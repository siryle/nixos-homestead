package main

import (
	"fmt"
	"harbordesk/internal/server"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMainPackageBuilds(t *testing.T) {
	out := filepath.Join(t.TempDir(), "harbordesk-check")
	cmd := exec.Command("go", "build", "-o", out, ".")
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(data))
	}
}

func TestReleaseProbe(t *testing.T) {
	for _, version := range []string{server.Version, "stale"} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/harbordesk/status" {
				fmt.Fprintf(w, `{"app":"HarborDesk","version":%q}`, version)
			}
		}))
		host, port, err := net.SplitHostPort(ts.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		rc := runHealthcheck(server.Config{Host: host, Port: port, DataDir: t.TempDir()}, true)
		ts.Close()
		if (rc == 0) != (version == server.Version) {
			t.Fatal(version, rc)
		}
	}
}
