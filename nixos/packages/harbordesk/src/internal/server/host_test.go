package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newDemoHostTestServer(t *testing.T) *Server {
	t.Helper()
	srv, err := New(Config{
		Demo:            true,
		DisableEngines:  true,
		StartBackground: false,
	}, nil)
	if err != nil {
		t.Fatalf("New demo server: %v", err)
	}
	return srv
}

func TestHostEndpointsRequireAdminWhenNotDemo(t *testing.T) {
	srv, err := New(Config{
		Demo:            false,
		DisableEngines:  true,
		StartBackground: false,
	}, nil)
	if err != nil {
		t.Fatalf("New server: %v", err)
	}
	h := srv.Handler()
	for _, p := range []string{
		"/api/host/capabilities",
		"/api/host/smb/status",
		"/api/host/network/overview",
		"/api/host/disks/overview",
		"/api/host/disks/media",
	} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s expected 401/503 without auth, got %d", p, rec.Code)
		}
	}
}

func TestHostDemoSMBandSafety(t *testing.T) {
	h := newDemoHostTestServer(t).Handler()

	// Unsafe path rejected
	body, _ := json.Marshal(map[string]any{
		"name": "bad", "path": "/etc", "validUsers": []string{"sean"}, "readOnly": false, "browseable": true,
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/smb/shares", bytes.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for /etc share, got %d: %s", rec.Code, rec.Body.String())
	}

	// Valid share added and removed
	body, _ = json.Marshal(map[string]any{
		"name": "testpool", "path": "/srv/pools/testpool", "validUsers": []string{"sean"}, "readOnly": false, "browseable": true,
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/smb/shares", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving valid share, got %d: %s", rec.Code, rec.Body.String())
	}
	delBody, _ := json.Marshal(map[string]string{"name": "testpool"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/smb/shares/delete", bytes.NewReader(delBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting share, got %d", rec.Code)
	}
}

func TestHostDemoNetworkGuardsAndWifi(t *testing.T) {
	h := newDemoHostTestServer(t).Handler()

	// Disabling default route interface must be blocked
	body, _ := json.Marshal(map[string]string{"interface": "eno1", "action": "down"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/network/device", bytes.NewReader(body)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 disabling eno1, got %d: %s", rec.Code, rec.Body.String())
	}

	// Enabling enp4s0 works
	body, _ = json.Marshal(map[string]string{"interface": "enp4s0", "action": "up"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/network/device", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 enabling enp4s0, got %d: %s", rec.Code, rec.Body.String())
	}

	// Deleting default connection must be blocked
	body, _ = json.Marshal(map[string]string{"connection": "homelab-lan"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/network/connection/delete", bytes.NewReader(body)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 deleting default connection, got %d: %s", rec.Code, rec.Body.String())
	}

	// Wi-Fi scan works
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/host/network/wifi/scan?interface=wlp3s0", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on wifi scan, got %d", rec.Code)
	}
}

func TestHostDemoDisksDryRunAndConfirm(t *testing.T) {
	h := newDemoHostTestServer(t).Handler()

	// Reject unsupported fsType
	body, _ := json.Marshal(map[string]any{
		"device": "/dev/sda", "fsType": "btrfs", "mountPoint": "/srv/pools/test", "dryRun": true,
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/disks/init", bytes.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for btrfs, got %d", rec.Code)
	}

	// Reject wrong confirmName
	body, _ = json.Marshal(map[string]any{
		"device": "/dev/sda", "fsType": "xfs", "mountPoint": "/srv/pools/test", "dryRun": false, "confirmName": "/dev/wrong",
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/disks/init", bytes.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for mismatched confirmName, got %d", rec.Code)
	}

	// Valid dry-run
	body, _ = json.Marshal(map[string]any{
		"device": "/dev/sda", "fsType": "ext4", "mountPoint": "/srv/pools/test", "dryRun": true,
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/disks/init", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid dry-run, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHostDemoMergerFSPool(t *testing.T) {
	h := newDemoHostTestServer(t).Handler()

	// Reject single branch
	body, _ := json.Marshal(map[string]any{
		"mountPoint": "/srv/pools/merged", "branches": []string{"/srv/storage/data"}, "createPolicy": "epmfs", "mountNow": true,
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/disks/mergerfs/save", bytes.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for single branch, got %d", rec.Code)
	}

	// Valid mergerfs pool create -> unmount -> mount -> remove
	body, _ = json.Marshal(map[string]any{
		"mountPoint": "/srv/pools/merged", "branches": []string{"/srv/storage/data", "/srv/storage/media"}, "createPolicy": "mfs", "minFreeSpace": "10G", "mountNow": true,
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/disks/mergerfs/save", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 creating mergerfs pool, got %d: %s", rec.Code, rec.Body.String())
	}
	var pool struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pool); err != nil || pool.ID == "" {
		t.Fatalf("unexpected pool response: %s", rec.Body.String())
	}

	unmountBody, _ := json.Marshal(map[string]any{"id": pool.ID, "remove": false})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/disks/mergerfs/unmount", bytes.NewReader(unmountBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 unmounting mergerfs pool, got %d", rec.Code)
	}

	mountBody, _ := json.Marshal(map[string]string{"id": pool.ID})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/disks/mergerfs/mount", bytes.NewReader(mountBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 mounting mergerfs pool, got %d", rec.Code)
	}

	removeBody, _ := json.Marshal(map[string]any{"id": pool.ID, "remove": true})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/disks/mergerfs/unmount", bytes.NewReader(removeBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 removing mergerfs pool, got %d", rec.Code)
	}
}
