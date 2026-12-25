package stackpier

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func nativeOverviewCLI(_ context.Context, args []string, _ RunOptions) (string, error) {
	switch args[0] {
	case "info":
		return `{"Name":"native-nas","ServerVersion":"29.10.1","OperatingSystem":"Debian","Architecture":"x86_64","NCPU":4,"MemTotal":8589934592}`, nil
	case "ps":
		return `{"ID":"c11111111111","Names":"web","Image":"nginx:stable","State":"running","Status":"Up 2 hours","Ports":"8080->80/tcp"}`, nil
	case "inspect":
		return `[{"Id":"c11111111111","Image":"sha256:abc","Config":{"Image":"nginx:stable","Labels":{}}}]`, nil
	case "stats":
		return `{"ID":"c11111111111","CPUPerc":"8.00%","MemUsage":"128MiB / 8GiB"}`, nil
	case "image", "network", "volume":
		return "", nil
	default:
		return "", errors.New("unexpected CLI command: " + strings.Join(args, " "))
	}
}

func TestNativeOverviewFallsBackToCLIWhenAPIReadFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"API compatibility error"}`))
	}))
	defer srv.Close()
	e := NewEngine(t.TempDir(), t.TempDir(), nativeOverviewCLI)
	defer e.Close()
	e.api = &dockerAPIClient{client: srv.Client(), baseURL: srv.URL}
	snap, err := e.ReadState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Info.Connected || snap.Info.Version != "29.10.1" || len(snap.Containers) != 1 || snap.Containers[0].Name != "web" {
		t.Fatalf("CLI resources were lost: %+v", snap)
	}
	if !strings.Contains(snap.Info.Error, "Docker CLI") || !strings.Contains(snap.Info.Error, "/info") || !strings.Contains(snap.Info.Error, "API compatibility error") {
		t.Fatalf("missing actionable API warning: %+v", snap.Info)
	}
	// Stats must use the same working CLI fallback rather than remain blank.
	e.wg.Wait()
	snap, err = e.ReadState(context.Background())
	if err != nil || snap.Info.CPU == nil || *snap.Info.CPU != 2 || snap.Containers[0].Memory == nil || *snap.Containers[0].Memory != 128 {
		t.Fatalf("CLI sampling fallback failed: %+v, %v", snap, err)
	}
}

func TestNativeOverviewKeepsDockerResourcesWhenStacksDirectoryCannotBeRead(t *testing.T) {
	for _, api := range []bool{false, true} {
		t.Run(map[bool]string{false: "CLI", true: "API"}[api], func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/info":
					text, _ := nativeOverviewCLI(r.Context(), []string{"info"}, RunOptions{})
					_, _ = w.Write([]byte(text))
				case "/containers/json":
					_, _ = w.Write([]byte(`[{"Id":"c11111111111","Names":["/web"],"Image":"nginx:stable","State":"running"}]`))
				case "/volumes":
					_, _ = w.Write([]byte(`{"Volumes":[]}`))
				default:
					_, _ = w.Write([]byte(`[]`))
				}
			}))
			defer srv.Close()
			e := NewEngine(filepath.Join(t.TempDir(), "unavailable-stacks"), t.TempDir(), nativeOverviewCLI)
			defer e.Close()
			if api {
				e.api = &dockerAPIClient{client: srv.Client(), baseURL: srv.URL}
			}
			snap, err := e.collect(context.Background())
			if err != nil || !snap.Info.Connected || len(snap.Containers) != 1 {
				t.Fatalf("directory error hid Docker resources: %+v, %v", snap, err)
			}
			if !strings.Contains(snap.Info.Error, "unavailable-stacks") {
				t.Fatalf("directory error was hidden: %+v", snap.Info)
			}
		})
	}
}

func TestNativeOverviewRetainsBothCollectionErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "API unavailable", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	e := NewEngine(t.TempDir(), t.TempDir(), func(context.Context, []string, RunOptions) (string, error) {
		return "", errors.New("socket permission denied")
	})
	defer e.Close()
	e.api = &dockerAPIClient{client: srv.Client(), baseURL: srv.URL}
	_, err := e.collect(context.Background())
	if err == nil || !strings.Contains(err.Error(), "API unavailable") || !strings.Contains(err.Error(), "socket permission denied") {
		t.Fatalf("missing original diagnostic: %v", err)
	}
}
