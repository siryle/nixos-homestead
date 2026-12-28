package syshelper

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"testing"
)

func TestDynamicRouteSnapshotDistinguishesRemovalFromOutage(t *testing.T) {
	for _, code := range []int{200, 404, 503} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			sock := filepath.Join(t.TempDir(), "docker.sock")
			listener, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				if code == 200 {
					_, _ = w.Write([]byte(`{"Driver":"macvlan","Containers":{}}`))
				}
			})}
			go server.Serve(listener)
			defer server.Close()
			t.Setenv("DOCKER_HOST", "unix://"+sock)
			s := Service{mvDynamicRoutes: map[string][]string{"lan": {"10.0.0.2/32"}}}
			entries := []MacvlanEntry{{NetworkName: "lan", Mode: "dynamic", HostAccess: true, Parent: "test0"}}
			routes, ok := s.computeDynamicRoutes(context.Background(), entries)["lan"]
			if ok != (code != 404) || (len(routes) > 0) != (code == 503) {
				t.Fatalf("status=%d routes=%v present=%t", code, routes, ok)
			}
		})
	}
}
