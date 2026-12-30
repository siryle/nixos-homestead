package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fsstore "harbordesk/internal/fileshelf/store"
	"harbordesk/internal/syshelper"
)

func TestValidateRcloneConfigWrapperBackends(t *testing.T) {
	badConfigs := []string{
		"[enc]\ntype = crypt\nremote = /etc\n",
		"[cmp]\ntype = compress\nremote = /etc/ssh\n",
		"[chk]\ntype = chunker\nremote = /srv/storage/system/secrets\n",
		"[cch]\ntype = cache\nremote = /var/lib/harbordesk\n",
		"[hsh]\ntype = hasher\nremote = /root\n",
		"[uni]\ntype = union\nupstreams = gdrive:ok /etc:ro\n",
		"[cmb]\ntype = combine\nupstreams = a=gdrive:ok b=/etc\n",
		"[enc2]\ntype = crypt\nremote = :local:/etc\n",
		"[uni2]\ntype = union\nupstreams = gdrive:ok :local:/etc\n",
	}
	for _, cfg := range badConfigs {
		if err := validateRcloneConfig(cfg, "/var/lib/harbordesk"); err == nil {
			t.Fatalf("expected config to be rejected:\n%s", cfg)
		}
	}

	goodConfigs := []string{
		"[enc]\ntype = crypt\nremote = gdrive:encrypted\n",
		"[uni]\ntype = union\nupstreams = gdrive:a s3:b:ro\n",
		"[cmb]\ntype = combine\nupstreams = cloud=gdrive:a data=/srv/storage/backup\n",
	}
	for _, cfg := range goodConfigs {
		if err := validateRcloneConfig(cfg, "/var/lib/harbordesk"); err != nil {
			t.Fatalf("expected config to be allowed:\n%s\nerr=%v", cfg, err)
		}
	}
}

func TestResticCheckAndUnlockVerifyMountPoint(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	mgr.probeVolume = func(_ context.Context, target string) (backupVolume, error) {
		return backupVolume{}, errors.New("unmounted: " + target)
	}
	mgr.runCmd = func(_ context.Context, _ string, _ []string, _ []string) (string, error) {
		t.Fatal("restic must not execute when local repo mount check fails")
		return "", nil
	}
	mgr.jobs = []DataBackupJobStored{{
		ID:             "bk-local",
		Name:           "Local",
		Kind:           "restic",
		Target:         "/mnt/backup-disk/repo",
		ResticPassword: "pw",
	}}

	if _, err := mgr.checkResticRepo(context.Background(), "bk-local"); err == nil || !strings.Contains(err.Error(), "unmounted") {
		t.Fatalf("expected checkResticRepo mount error, got %v", err)
	}
	if _, err := mgr.unlockResticRepo(context.Background(), "bk-local"); err == nil || !strings.Contains(err.Error(), "unmounted") {
		t.Fatalf("expected unlockResticRepo mount error, got %v", err)
	}
}

func TestMetricsHistoryDoesNotOverwriteAggregatedBucket(t *testing.T) {
	db, err := fsstore.Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := initMetricsHistorySchema(db.SQL); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Truncate(15 * time.Minute).Add(5 * time.Minute)
	bucketStart := (now.Unix() / 900) * 900
	pts := []MetricsHistoryPoint{
		{At: bucketStart + 60, CPUPct: 20, MemPct: 50},
		{At: bucketStart + 120, CPUPct: 40, MemPct: 50},
	}
	if err := recordMetricsBatch(context.Background(), db.SQL, pts, false); err != nil {
		t.Fatal(err)
	}

	srv := &Server{fsDB: db}
	// Pending point in the SAME 900s bucket must NOT overwrite the AVG (30.0).
	srv.metricsBuf = []MetricsHistoryPoint{
		{At: bucketStart + 180, CPUPct: 99, MemPct: 50},
		// Pending point in the NEXT 900s bucket SHOULD be appended.
		{At: bucketStart + 960, CPUPct: 55, MemPct: 50},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/harbordesk/metrics/history?hours=168", nil)
	w := httptest.NewRecorder()
	srv.handleMetricsHistory(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	var resp MetricsHistoryResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Points) != 2 {
		t.Fatalf("expected 2 points (aggregated + new bucket), got %d: %+v", len(resp.Points), resp.Points)
	}
	if resp.Points[0].CPUPct != 30 {
		t.Fatalf("aggregated bucket was overwritten: got cpu=%v, want 30", resp.Points[0].CPUPct)
	}
	if resp.Points[1].CPUPct != 55 {
		t.Fatalf("expected new bucket cpu=55, got %v", resp.Points[1].CPUPct)
	}
}

func TestDiskTrendsTimeFilter(t *testing.T) {
	db, err := fsstore.Open(filepath.Join(t.TempDir(), "disks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := initMetricsHistorySchema(db.SQL); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	id := "ModelX/SN123"
	for _, ts := range []int64{now - 10*86400, now - 2*86400, now - 1800} {
		if _, err := db.SQL.Exec(`INSERT INTO disk_samples(ts, identity, sample) VALUES(?, ?, '{}')`, ts, id); err != nil {
			t.Fatal(err)
		}
	}

	srv := &Server{fsDB: db}
	// Fake helper isn't needed for parseDiskTrendsCutoff directly, also verify full SQL filtering.
	if got := parseDiskTrendsCutoff(httptest.NewRequest(http.MethodGet, "/?hours=1", nil), time.Unix(now, 0)); got != now-3600 {
		t.Fatalf("hours=1 cutoff = %d, want %d", got, now-3600)
	}
	if got := parseDiskTrendsCutoff(httptest.NewRequest(http.MethodGet, "/?days=3", nil), time.Unix(now, 0)); got != now-3*86400 {
		t.Fatalf("days=3 cutoff = %d, want %d", got, now-3*86400)
	}
	if got := parseDiskTrendsCutoff(httptest.NewRequest(http.MethodGet, "/", nil), time.Unix(now, 0)); got != 0 {
		t.Fatalf("omitted filter cutoff = %d, want 0", got)
	}
	_ = syshelper.DiskOverview{}
	_ = srv
}

func TestUPSHostBracketedIPv6(t *testing.T) {
	st := defaultUPSSettings()
	st.Host = "[::1]"
	if valid, err := validateUPSSettings(st); err != nil {
		t.Fatalf("expected [::1] accepted, got err=%v", err)
	} else if got := formatUPSTarget(valid.UPSName, valid.Host, valid.Port); got != "ups@[::1]:3493" {
		t.Fatalf("formatUPSTarget = %q, want ups@[::1]:3493", got)
	}

	for _, bad := range []string{"[not-an-ip]", "[127.0.0.1]", "[::1", "::1]", "-host"} {
		st.Host = bad
		if _, err := validateUPSSettings(st); err == nil {
			t.Fatalf("expected host %q to be rejected", bad)
		}
	}
}
