package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	fsauth "harbordesk/internal/fileshelf/auth"
	fsstore "harbordesk/internal/fileshelf/store"
)

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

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

	// Recent point with all sensors populated.
	pNow := MetricsHistoryPoint{
		At:        now.Unix(),
		CPUPct:    12.4,
		MemPct:    41.2,
		Load1:     0.45,
		CPUTempC:  floatPtr(44.0),
		DiskTempC: floatPtr(32.0),
		Fan1RPM:   intPtr(1650),
		Fan2RPM:   intPtr(0),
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
	if pts24[0].CPUTempC != nil || pts24[0].DiskTempC != nil || pts24[0].Fan1RPM != nil || pts24[0].Fan2RPM != nil {
		t.Fatalf("expected nil sensors for p3h, got %+v", pts24[0])
	}
	if pts24[1].CPUPct != 15.8 || pts24[1].CPUTempC == nil || *pts24[1].CPUTempC != 44.0 || pts24[1].Fan1RPM == nil || *pts24[1].Fan1RPM != 1650 {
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
