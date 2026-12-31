package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fsauth "harbordesk/internal/fileshelf/auth"
	fsstore "harbordesk/internal/fileshelf/store"
	"harbordesk/internal/syshelper"
)

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }
func int64Ptr(v int64) *int64     { return &v }

func TestParseProcNetDevHighByteCountersWithoutSpace(t *testing.T) {
	raw := strings.Join([]string{
		"Inter-|   Receive                                                |  Transmit",
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed",
		"    lo: 12345 10 0 0 0 0 0 0 12345 10 0 0 0 0 0 0",
		"  eno1:123456789012  987654 0 0 0 0 0 0 987654321098 111111 0 0 0 0 0 0",
		"docker0:999999999999 100 0 0 0 0 0 0 111111111111 100 0 0 0 0 0 0",
	}, "\n")
	got := parseProcNetDevMap(raw, nil)
	c, ok := got["eno1"]
	if !ok {
		t.Fatalf("expected eno1 to be parsed even without space after colon, got %+v", got)
	}
	if c.rx != 123456789012 || c.tx != 987654321098 {
		t.Fatalf("unexpected eno1 counters: %+v", c)
	}
	if _, hasDocker := got["docker0"]; hasDocker {
		t.Fatalf("expected virtual docker0 to be excluded")
	}
}

func TestMetricsHistoryInsertPruneAndWindow(t *testing.T) {
	db, err := fsstore.Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := initMetricsHistorySchema(db.SQL); err != nil {
		t.Fatal(err)
	}
	// Idempotent second call.
	if err := initMetricsHistorySchema(db.SQL); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	now := time.Unix(1735300000, 0)

	// Older samples are retained for the 7 and 30 day views.
	oldPt := MetricsHistoryPoint{At: now.Unix() - 25*3600, CPUPct: 5, MemPct: 10, Load1: 0.1}
	if err := recordMetricsPoint(ctx, db.SQL, oldPt); err != nil {
		t.Fatal(err)
	}

	// Point 3h ago with nullable sensors absent.
	p3h := MetricsHistoryPoint{At: now.Unix() - 3*3600, CPUPct: 22.5, MemPct: 48.0, Load1: 0.65}
	if err := recordMetricsPoint(ctx, db.SQL, p3h); err != nil {
		t.Fatal(err)
	}

	// Recent point with all sensors and net/disk metrics populated.
	pNow := MetricsHistoryPoint{
		At:           now.Unix(),
		CPUPct:       12.4,
		MemPct:       41.2,
		Load1:        0.45,
		CPUTempC:     floatPtr(44.0),
		DiskTempC:    floatPtr(32.0),
		Fan1RPM:      intPtr(1650),
		Fan2RPM:      intPtr(0),
		NetRxBps:     int64Ptr(12500000),
		NetTxBps:     int64Ptr(3800000),
		DiskReadBps:  int64Ptr(28600000),
		DiskWriteBps: int64Ptr(11200000),
		DiskIOPS:     int64Ptr(412),
	}
	if err := recordMetricsPoint(ctx, db.SQL, pNow); err != nil {
		t.Fatal(err)
	}
	// Upsert same timestamp replaces cleanly.
	pNow.CPUPct = 15.8
	if err := recordMetricsPoint(ctx, db.SQL, pNow); err != nil {
		t.Fatal(err)
	}

	for _, hours := range []int{168, 720} {
		points, e := queryMetricsHistory(ctx, db.SQL, hours, now)
		if e != nil || len(points) != 3 || historyInterval(hours) < 900 {
			t.Fatalf("bad long range %d %v %v", hours, points, e)
		}
	}
	pts24, err := queryMetricsHistory(ctx, db.SQL, 24, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts24) != 2 {
		t.Fatalf("expected 2 points in 24h window (old pruned), got %d: %+v", len(pts24), pts24)
	}
	if pts24[0].CPUTempC != nil || pts24[0].DiskTempC != nil || pts24[0].Fan1RPM != nil || pts24[0].Fan2RPM != nil ||
		pts24[0].NetRxBps != nil || pts24[0].DiskReadBps != nil || pts24[0].DiskIOPS != nil {
		t.Fatalf("expected nil sensors/io for p3h, got %+v", pts24[0])
	}
	if pts24[1].CPUPct != 15.8 || pts24[1].CPUTempC == nil || *pts24[1].CPUTempC != 44.0 || pts24[1].Fan1RPM == nil || *pts24[1].Fan1RPM != 1650 ||
		pts24[1].NetRxBps == nil || *pts24[1].NetRxBps != 12500000 ||
		pts24[1].DiskReadBps == nil || *pts24[1].DiskReadBps != 28600000 ||
		pts24[1].DiskIOPS == nil || *pts24[1].DiskIOPS != 412 {
		t.Fatalf("unexpected replaced point: %+v", pts24[1])
	}

	pts1, err := queryMetricsHistory(ctx, db.SQL, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts1) != 1 || pts1[0].At != now.Unix() {
		t.Fatalf("expected 1 point in 1h window, got %+v", pts1)
	}
}

func TestMetricsHistorySafetyCap(t *testing.T) {
	db, err := fsstore.Open(filepath.Join(t.TempDir(), "cap.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := initMetricsHistorySchema(db.SQL); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	base := time.Unix(1735300000, 0).Unix()
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < metricsHistoryMaxRows+20; i++ {
		if _, err := tx.Exec(`INSERT INTO system_metrics_history (ts, cpu_pct, mem_pct, load1) VALUES (?, 1, 2, 0.1)`, base+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	if err := recordMetricsPoint(ctx, db.SQL, MetricsHistoryPoint{At: base + metricsHistoryMaxRows + 20, CPUPct: 9, MemPct: 10, Load1: 0.2}); err != nil {
		t.Fatal(err)
	}

	var count int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM system_metrics_history`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != metricsHistoryMaxRows {
		t.Fatalf("expected row cap %d, got %d", metricsHistoryMaxRows, count)
	}
}

func TestMetricsParsersAndSensors(t *testing.T) {
	var state cpuSampleState
	if got := state.sampleFromProcStat("cpu  100 0 100 800 0 0 0 0\n"); got != 0 {
		t.Fatalf("baseline sample = %v, want 0", got)
	}
	if got := state.sampleFromProcStat("cpu  150 0 150 900 0 0 0 0\n"); got != 50.0 {
		t.Fatalf("delta cpu = %v, want 50.0", got)
	}

	memPct := parseProcMemPct("MemTotal:       16000000 kB\nMemAvailable:    4000000 kB\n")
	if memPct != 75.0 {
		t.Fatalf("memPct = %v, want 75.0", memPct)
	}
	if load1 := parseProcLoad1("1.234 0.56 0.78 1/200 1234\n"); load1 != 1.23 {
		t.Fatalf("load1 = %v, want 1.23", load1)
	}

	cpuT, diskT, f1, f2 := extractMetricsSensors(HardwareInfo{
		CPUTempC: floatPtr(45.67),
		Fans:     []FanInfo{{Label: "fan1", RPM: 1400}},
		Disks: []DiskInfo{
			{Device: "/dev/sda", TempC: floatPtr(31.2)},
			{Device: "/dev/nvme0n1", TempC: floatPtr(39.8)},
			{Device: "/dev/sdb", TempC: nil},
		},
	})
	if cpuT == nil || *cpuT != 45.7 || diskT == nil || *diskT != 39.8 || f1 == nil || *f1 != 1400 || f2 != nil {
		t.Fatalf("unexpected extracted sensors: cpu=%v disk=%v f1=%v f2=%v", cpuT, diskT, f1, f2)
	}

	if h := parseMetricsHoursParam(""); h != 24 {
		t.Fatalf("default hours = %d, want 24", h)
	}
	if h := parseMetricsHoursParam("0"); h != 1 {
		t.Fatalf("clamped min hours = %d, want 1", h)
	}
	if h := parseMetricsHoursParam("999"); h != 24 {
		t.Fatalf("clamped max hours = %d, want 24", h)
	}
	if h := parseMetricsHoursParam("6"); h != 6 {
		t.Fatalf("hours = %d, want 6", h)
	}
}

func TestMetricsHistoryLegacyMigrationAndIOSampling(t *testing.T) {
	db, err := fsstore.Open(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Create old schema without net/disk columns and insert one legacy row.
	if _, err := db.SQL.Exec(`
CREATE TABLE system_metrics_history (
  ts INTEGER PRIMARY KEY,
  cpu_pct REAL NOT NULL,
  mem_pct REAL NOT NULL,
  load1 REAL NOT NULL DEFAULT 0,
  cpu_temp_c REAL,
  disk_temp_c REAL,
  fan1_rpm INTEGER,
  fan2_rpm INTEGER
);`); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1735300000, 0)
	if _, err := db.SQL.Exec(`INSERT INTO system_metrics_history (ts, cpu_pct, mem_pct, load1) VALUES (?, 11.5, 55.0, 0.35)`, now.Unix()-120); err != nil {
		t.Fatal(err)
	}

	if err := initMetricsHistorySchema(db.SQL); err != nil {
		t.Fatal(err)
	}
	// Second run must stay idempotent.
	if err := initMetricsHistorySchema(db.SQL); err != nil {
		t.Fatal(err)
	}

	pts, err := queryMetricsHistory(context.Background(), db.SQL, 1, now)
	if err != nil || len(pts) != 1 {
		t.Fatalf("legacy query failed: len=%d err=%v", len(pts), err)
	}
	if pts[0].CPUPct != 11.5 || pts[0].NetRxBps != nil || pts[0].DiskWriteBps != nil {
		t.Fatalf("unexpected legacy row after migration: %+v", pts[0])
	}

	net1 := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 999999 10 0 0 0 0 0 0 999999 10 0 0 0 0 0 0
vethab: 500000 10 0 0 0 0 0 0 500000 10 0 0 0 0 0 0
docker0: 500000 10 0 0 0 0 0 0 500000 10 0 0 0 0 0 0
shim-eno1: 100000 1 0 0 0 0 0 0 100000 1 0 0 0 0 0 0
  eno1: 1000 10 0 0 0 0 0 0 500 5 0 0 0 0 0 0
`
	net2 := strings.Replace(net1, "eno1: 1000 10 0 0 0 0 0 0 500 5", "eno1: 11000 20 0 0 0 0 0 0 3000 10", 1)
	disk1 := ` 259 0 nvme0n1 100 0 2000 10 50 0 1000 5 0 10 15
 259 1 nvme0n1p1 999 0 9999 10 999 0 9999 5 0 10 15
   7 0 loop0 888 0 8888 1 0 0 0 0 0 1 1
`
	disk2 := ` 259 0 nvme0n1 160 0 6000 10 90 0 3000 5 0 10 15
 259 1 nvme0n1p1 1999 0 19999 10 1999 0 19999 5 0 10 15
   7 0 loop0 999 0 9999 1 0 0 0 0 0 1 1
`
	isWhole := func(name string) bool { return name == "nvme0n1" }

	var ioState ioSampleState
	rx, tx, dr, dw, iops := ioState.sample(now, net1, disk1, isWhole, nil)
	if rx != nil || tx != nil || dr != nil || dw != nil || iops != nil {
		t.Fatalf("expected nil on initial baseline sample, got %v %v %v %v %v", rx, tx, dr, dw, iops)
	}
	rx, tx, dr, dw, iops = ioState.sample(now.Add(10*time.Second), net2, disk2, isWhole, nil)
	if rx == nil || *rx != 1000 || tx == nil || *tx != 250 {
		t.Fatalf("unexpected net bps: rx=%v tx=%v", rx, tx)
	}
	// (6000-2000)*512/10 = 204800, (3000-1000)*512/10 = 102400, (160-100+90-50)/10 = 10
	if dr == nil || *dr != 204800 || dw == nil || *dw != 102400 || iops == nil || *iops != 10 {
		t.Fatalf("unexpected disk bps/iops: r=%v w=%v iops=%v", dr, dw, iops)
	}
	// Counter reset (curr < prev) yields nil instead of negative/wrapped spike.
	rx, tx, dr, dw, iops = ioState.sample(now.Add(20*time.Second), net1, disk1, isWhole, nil)
	if rx != nil || tx != nil || dr != nil || dw != nil || iops != nil {
		t.Fatalf("expected nil on counter reset, got %v %v %v %v %v", rx, tx, dr, dw, iops)
	}
}

func TestMetricsHistoryHTTPEndpoint(t *testing.T) {
	srv, err := New(Config{
		Host:            "127.0.0.1",
		Port:            "18080",
		DataDir:         t.TempDir(),
		StacksDir:       t.TempDir(),
		StartBackground: false,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	handler := srv.Handler()

	// 1. Unauthenticated -> 401
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/api/harbordesk/metrics/history", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", unauthRec.Code)
	}

	hash, err := fsauth.HashPassword("pw-test-only")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := srv.fsDB.CreateUser("admin", hash, "admin")
	if err != nil {
		t.Fatal(err)
	}
	user, err := srv.fsDB.CreateUser("member", hash, "user")
	if err != nil {
		t.Fatal(err)
	}
	adminTok, err := srv.fsServer.Auth.IssueToken(admin, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	userTok, err := srv.fsServer.Auth.IssueToken(user, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Non-admin -> 403
	userReq := httptest.NewRequest(http.MethodGet, "/api/harbordesk/metrics/history", nil)
	userReq.Header.Set("Authorization", "Bearer "+userTok)
	userRec := httptest.NewRecorder()
	handler.ServeHTTP(userRec, userReq)
	if userRec.Code != http.StatusForbidden {
		t.Fatalf("member status = %d, want 403", userRec.Code)
	}

	// 3. Empty points encodes as JSON [] (not null)
	emptyReq := httptest.NewRequest(http.MethodGet, "/api/harbordesk/metrics/history", nil)
	emptyReq.Header.Set("Authorization", "Bearer "+adminTok)
	emptyRec := httptest.NewRecorder()
	handler.ServeHTTP(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusOK {
		t.Fatalf("admin empty status = %d (%s)", emptyRec.Code, emptyRec.Body.String())
	}
	var rawObj map[string]any
	if err := json.Unmarshal(emptyRec.Body.Bytes(), &rawObj); err != nil {
		t.Fatal(err)
	}
	pts, ok := rawObj["points"].([]any)
	if !ok || len(pts) != 0 {
		t.Fatalf("expected empty JSON array for points, got %#v", rawObj["points"])
	}

	// 4. Insert 2 points (3h ago and now) and check hours filtering + clamp.
	now := time.Now()
	_ = recordMetricsPoint(context.Background(), srv.fsDB.SQL, MetricsHistoryPoint{
		At: now.Add(-3 * time.Hour).Unix(), CPUPct: 10, MemPct: 20, Load1: 0.2,
	})
	_ = recordMetricsPoint(context.Background(), srv.fsDB.SQL, MetricsHistoryPoint{
		At: now.Unix(), CPUPct: 30, MemPct: 40, Load1: 0.8, CPUTempC: floatPtr(48.5),
	})

	req1 := httptest.NewRequest(http.MethodGet, "/api/harbordesk/metrics/history?hours=1", nil)
	req1.Header.Set("Authorization", "Bearer "+adminTok)
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("hours=1 status = %d", rec1.Code)
	}
	var res1 MetricsHistoryResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &res1); err != nil {
		t.Fatal(err)
	}
	if res1.Hours != 1 || res1.IntervalSec != 60 || len(res1.Points) != 1 {
		t.Fatalf("unexpected hours=1 response: %+v", res1)
	}

	reqClamp := httptest.NewRequest(http.MethodGet, "/api/harbordesk/metrics/history?hours=100", nil)
	reqClamp.Header.Set("Authorization", "Bearer "+adminTok)
	recClamp := httptest.NewRecorder()
	handler.ServeHTTP(recClamp, reqClamp)
	var resClamp MetricsHistoryResponse
	if err := json.Unmarshal(recClamp.Body.Bytes(), &resClamp); err != nil {
		t.Fatal(err)
	}
	if resClamp.Hours != 24 || len(resClamp.Points) != 2 {
		t.Fatalf("unexpected clamped response: %+v", resClamp)
	}
}

func TestIsVirtualNetNameAndPerDeviceHotplug(t *testing.T) {
	for _, virt := range []string{
		"", "lo", "veth123", "docker0", "br-abc", "shim-eno1", "cni0", "flannel.1",
		"virbr0", "bond0", "tun0", "tap0", "wg0", "tailscale0", "zt1234", "vxlan0",
		"podman0", "kube-ipvs0", "cali123", "dummy0", "sit0", "ip6tnl0", "eno1.100",
	} {
		if !isVirtualNetName(virt) {
			t.Errorf("expected %q to be classified as virtual", virt)
		}
	}
	for _, phys := range []string{"eno1", "eth0", "enp3s0", "wlan0", "wlp2s0"} {
		if isVirtualNetName(phys) {
			t.Errorf("expected %q to be classified as physical", phys)
		}
	}

	now := time.Unix(1735300000, 0)
	net1 := `Inter-|   Receive | Transmit
 face |bytes packets errs drop fifo frame compressed multicast|bytes packets errs drop fifo colls carrier compressed
  eno1: 1000 1 0 0 0 0 0 0 2000 1 0 0 0 0 0 0
  eno2: 5000 1 0 0 0 0 0 0 5000 1 0 0 0 0 0 0
 bond0: 99999 1 0 0 0 0 0 0 99999 1 0 0 0 0 0 0
`
	// eno2 removed, eno1 progressed, slave1 filtered out by isPhysicalNet callback.
	net2 := `Inter-|   Receive | Transmit
 face |bytes packets errs drop fifo frame compressed multicast|bytes packets errs drop fifo colls carrier compressed
  eno1: 11000 1 0 0 0 0 0 0 7000 1 0 0 0 0 0 0
 slave1: 88888 1 0 0 0 0 0 0 88888 1 0 0 0 0 0 0
`
	disk1 := ` 259 0 nvme0n1 100 0 2000 10 50 0 1000 5 0 10 15
   8 0 sda 500 0 10000 10 500 0 10000 5 0 10 15
`
	// sda unplugged, sdb hotplugged, nvme0n1 progressed.
	disk2 := ` 259 0 nvme0n1 140 0 4000 10 70 0 2000 5 0 10 15
   8 16 sdb 900 0 99999 10 900 0 99999 5 0 10 15
`
	isPhysNet := func(name string) bool { return name != "slave1" }
	isWhole := func(name string) bool { return name == "nvme0n1" || name == "sda" || name == "sdb" }

	var st ioSampleState
	st.sample(now, net1, disk1, isWhole, isPhysNet)
	rx, tx, dr, dw, iops := st.sample(now.Add(10*time.Second), net2, disk2, isWhole, isPhysNet)
	if rx == nil || *rx != 1000 || tx == nil || *tx != 500 {
		t.Fatalf("expected only eno1 delta after eno2 removal, got rx=%v tx=%v", rx, tx)
	}
	// nvme0n1 only: read=(4000-2000)*512/10=102400, write=(2000-1000)*512/10=51200, iops=(40+20)/10=6
	if dr == nil || *dr != 102400 || dw == nil || *dw != 51200 || iops == nil || *iops != 6 {
		t.Fatalf("expected only nvme0n1 delta after sda removal & sdb hotplug, got r=%v w=%v iops=%v", dr, dw, iops)
	}

	// Single-device counter reset skips only reset device while surviving device keeps reporting.
	disk3 := ` 259 0 nvme0n1 160 0 6000 10 80 0 3000 5 0 10 15
   8 16 sdb 10 0 100 10 10 0 100 5 0 10 15
`
	_, _, dr, dw, iops = st.sample(now.Add(20*time.Second), net2, disk3, isWhole, isPhysNet)
	if dr == nil || *dr != 102400 || dw == nil || *dw != 51200 || iops == nil || *iops != 3 {
		t.Fatalf("expected nvme0n1 delta when sdb counter resets, got r=%v w=%v iops=%v", dr, dw, iops)
	}
}

func TestMetricsHistoryLongRangeAggregation(t *testing.T) {
	db, err := fsstore.Open(filepath.Join(t.TempDir(), "agg.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := initMetricsHistorySchema(db.SQL); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	bucketStart := int64(1735300000/900) * 900
	now := time.Unix(bucketStart+600, 0)
	// Two points in same 15m (900s) bucket; second has NULL CPUTempC/NetRxBps so AVG must ignore NULL.
	if err := recordMetricsBatch(ctx, db.SQL, []MetricsHistoryPoint{
		{At: bucketStart + 60, CPUPct: 10, MemPct: 40, Load1: 0.2, CPUTempC: floatPtr(50), NetRxBps: int64Ptr(1000)},
		{At: bucketStart + 120, CPUPct: 30, MemPct: 60, Load1: 0.6, CPUTempC: nil, NetRxBps: nil},
	}, false); err != nil {
		t.Fatal(err)
	}

	pts, err := queryMetricsHistory(ctx, db.SQL, 168, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 1 {
		t.Fatalf("expected 1 aggregated bucket, got %d: %+v", len(pts), pts)
	}
	p := pts[0]
	if p.At != bucketStart+120 {
		t.Fatalf("expected MAX(ts)=%d, got %d", bucketStart+120, p.At)
	}
	if p.CPUPct != 20 || p.MemPct != 50 || p.Load1 != 0.4 {
		t.Fatalf("unexpected avg cpu/mem/load: %+v", p)
	}
	if p.CPUTempC == nil || *p.CPUTempC != 50 {
		t.Fatalf("expected AVG to ignore NULL cpuTempC (want 50), got %v", p.CPUTempC)
	}
	if p.NetRxBps == nil || *p.NetRxBps != 1000 {
		t.Fatalf("expected AVG to ignore NULL netRxBps (want 1000), got %v", p.NetRxBps)
	}
	if p.DiskReadBps != nil || p.Fan1RPM != nil {
		t.Fatalf("expected all-NULL columns to remain nil, got %+v", p)
	}
}

func TestCollectorHealthAndDiskSampleIdentity(t *testing.T) {
	srv := &Server{}
	now := time.Unix(1735300000, 0).UTC()
	srv.recordMetricsFail()
	srv.recordMetricsFail()
	snap := srv.collectorHealthSnapshot()
	if snap.Metrics.FailCount != 2 || snap.Metrics.LastOKAt != "" {
		t.Fatalf("unexpected metrics fail snapshot: %+v", snap.Metrics)
	}
	srv.recordMetricsOK(now)
	srv.recordDisksOK(now)
	snap = srv.collectorHealthSnapshot()
	if snap.Metrics.FailCount != 0 || snap.Metrics.LastOKAt != now.Format(time.RFC3339) || snap.Disks.LastOKAt != now.Format(time.RFC3339) {
		t.Fatalf("unexpected ok snapshot: %+v", snap)
	}

	dWithSerial := syshelper.DiskDevice{Model: "WD40", Serial: "SN123", Path: "/dev/sdb"}
	if got := diskSampleIdentity(dWithSerial); got != "WD40/SN123" {
		t.Fatalf("expected serial-based identity, got %q", got)
	}
	dNoSerial := syshelper.DiskDevice{Model: "USB", Serial: "", Path: "/dev/sdc"}
	if got := diskSampleIdentity(dNoSerial); got != "USB///dev/sdc" {
		t.Fatalf("expected fallback identity with path, got %q", got)
	}
}
