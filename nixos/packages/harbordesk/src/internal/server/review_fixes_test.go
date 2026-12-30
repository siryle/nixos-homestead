package server

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"harbordesk/internal/syshelper"
)

func TestSampleTrafficCounterResetDoesNotUnderflow(t *testing.T) {
	hm := &hostRuntime{
		lastSampleAt: time.Now().Add(-2 * time.Second),
		lastCounters: map[string]syshelper.NetCounter{
			"eno1": {RxBytes: 10_000, TxBytes: 5_000},
		},
	}
	points := hm.sampleTraffic([]syshelper.NetInterface{
		{
			Name:     "eno1",
			Kind:     "ethernet",
			State:    "UP",
			Counters: syshelper.NetCounter{RxBytes: 200, TxBytes: 100},
		},
	})
	if len(points) != 0 {
		t.Fatalf("expected counter reset to be skipped (0 points), got %d: %+v", len(points), points)
	}

	// Prefer default-route UP wireless interface over non-default ethernet.
	hm2 := &hostRuntime{
		lastSampleAt: time.Now().Add(-2 * time.Second),
		lastCounters: map[string]syshelper.NetCounter{
			"eno1":  {RxBytes: 1000, TxBytes: 1000},
			"wlan0": {RxBytes: 2000, TxBytes: 1000},
		},
	}
	points = hm2.sampleTraffic([]syshelper.NetInterface{
		{Name: "eno1", Kind: "ethernet", State: "UP", DefaultRoute: false, Counters: syshelper.NetCounter{RxBytes: 1200, TxBytes: 1100}},
		{Name: "wlan0", Kind: "wireless", State: "UP", DefaultRoute: true, Counters: syshelper.NetCounter{RxBytes: 4000, TxBytes: 2000}},
	})
	if len(points) != 1 || points[0].Interface != "wlan0" || points[0].RxBytesPS <= 0 {
		t.Fatalf("expected default-route wlan0 traffic point, got %+v", points)
	}
}

func TestLookupInterpreterRejectsTraversal(t *testing.T) {
	if _, ok := lookupInterpreter("../bin/sh"); ok {
		t.Fatal("expected traversal interpreter name to be rejected")
	}
	if _, ok := lookupInterpreter(""); ok {
		t.Fatal("expected empty interpreter name to be rejected")
	}
}

func TestFlushAuditIncrementalAndScriptManagerUpsert(t *testing.T) {
	staticFS := fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}}
	tmp := t.TempDir()
	srv, err := New(Config{
		DataDir:         tmp,
		StacksDir:       filepath.Join(tmp, "stacks"),
		Demo:            false,
		StartBackground: false,
	}, staticFS)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	defer srv.Close()

	// Record two audit events, flush, record a third, flush again.
	srv.logs.recordAudit(workspaceAuditEvent{Component: "host", Resource: "disk", Action: "list"})
	srv.logs.recordAudit(workspaceAuditEvent{Component: "host", Resource: "smb", Action: "save"})
	srv.logs.flushAudit()
	srv.logs.recordAudit(workspaceAuditEvent{Component: "host", Resource: "network", Action: "apply"})
	srv.logs.flushAudit()

	var count int
	if err := srv.fsDB.SQL.QueryRow(`SELECT COUNT(*) FROM workspace_audit_events`).Scan(&count); err != nil {
		t.Fatalf("count audit events: %v", err)
	}
	if count != 3 {
		t.Fatalf("expected 3 persisted audit events, got %d", count)
	}

	// Verify script create / update / delete work incrementally without wiping sibling rows.
	s1, err := srv.scripts.create("one", "first", "#!/bin/sh\necho 1\n", "")
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	s2, err := srv.scripts.create("two", "second", "#!/bin/sh\necho 2\n", "")
	if err != nil {
		t.Fatalf("create s2: %v", err)
	}
	if _, err := srv.scripts.update(s1.ID, "one-updated", "first", "#!/bin/sh\necho 11\n", "", false); err != nil {
		t.Fatalf("update s1: %v", err)
	}
	if err := srv.scripts.remove(s2.ID); err != nil {
		t.Fatalf("remove s2: %v", err)
	}
	var scriptCount int
	var gotName string
	if err := srv.fsDB.SQL.QueryRow(`SELECT COUNT(*) FROM user_scripts`).Scan(&scriptCount); err != nil {
		t.Fatalf("count user_scripts: %v", err)
	}
	if scriptCount != 1 {
		t.Fatalf("expected 1 remaining script, got %d", scriptCount)
	}
	if err := srv.fsDB.SQL.QueryRow(`SELECT name FROM user_scripts WHERE id = ?`, s1.ID).Scan(&gotName); err != nil {
		t.Fatalf("select updated script: %v", err)
	}
	if gotName != "one-updated" {
		t.Fatalf("expected updated name 'one-updated', got %q", gotName)
	}
	// Ensure script file was created and removed properly.
	if _, err := os.Stat(srv.scripts.scriptPath(s2.ID)); !os.IsNotExist(err) {
		t.Fatalf("expected removed script file to be gone, err=%v", err)
	}
}
