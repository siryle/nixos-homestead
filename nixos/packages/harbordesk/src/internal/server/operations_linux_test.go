package server

import (
	"context"
	"harbordesk/internal/stackpier"
	"harbordesk/internal/syshelper"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpsConfirmation(t *testing.T) {
	plan := &stackpier.RecoveryPlan{Digest: "file", Network: "none"}
	volume := backupVolume{Path: "/srv/storage/test", Identity: "id"}
	key := restoreConfirmation("abc", volume, plan)
	plan.Network = "private"
	if key == restoreConfirmation("abc", volume, plan) {
		t.Fatal("network change accepted")
	}
	plan.Network = "none"
	volume.Identity = "other"
	if key == restoreConfirmation("abc", volume, plan) {
		t.Fatal("disk change accepted")
	}
}
func TestOpsPlan(t *testing.T) {
	if !inHours(1, 22, 6) || inHours(12, 22, 6) || inHours(9, 9, 9) || !inHours(10, 9, 11) {
		t.Fatal("window")
	}
	s, e := New(Config{Host: "127.0.0.1", Port: "18081", DataDir: t.TempDir(), StacksDir: t.TempDir()}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	state := t.TempDir()
	t.Setenv("HARBORDESK_SYSHELPER_STATE_DIR", state)
	s.hostMgr().helper = syshelper.NewClient(filepath.Join(state, "helper.sock"))
	conf := filepath.Join(state, syshelper.ManagedSMBConfRel)
	if e := os.MkdirAll(filepath.Dir(conf), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(conf, []byte("[docs]\npath = /srv/storage/custom\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if s.privateRestoreDir(t.Context(), "/srv/storage/custom/staged") == nil {
		t.Fatal("managed share accepted")
	}
	t.Setenv("HD_SHARE_PATHS", `["/srv/storage/docs"]`)
	if s.privateRestoreDir(t.Context(), "/srv/storage/docs/empty") == nil || s.privateRestoreDir(t.Context(), "/srv/storage/docs-2") != nil {
		t.Fatal("shared restore guard")
	}
	if s.savePlan(operationsPlan{Rate: -2}) == nil {
		t.Fatal("invalid plan")
	}
	if e = s.savePlan(operationsPlan{Append: []string{"safe"}, Rate: 3, Paused: true}); e != nil {
		t.Fatal(e)
	}
	if !s.dataBackups.protected("safe") || s.dataBackups.protected("other") || s.dataBackups.throttle() != 3 || s.waitReason(s.plan(), time.Now()) == "" {
		t.Fatal("settings")
	}
	s.observe("mock", "offline", true)
	s.observe("mock", "offline", true)
	s.observe("mock", "ok", false)
	i := s.incidents()
	if len(i) != 1 || i[0].Count != 2 || i[0].Closed == 0 {
		t.Fatal(i)
	}
	if _, e = s.systemPlan(t.Context(), personalInput{Action: "checkRelease", Value: "commit=abcdef0\nversion=1.6.4\nsha256=" + strings.Repeat("0", 64)}); e != nil {
		t.Fatal(e)
	}
}
func TestOpsFailedScheduleVM(t *testing.T) {
	if os.Getenv("HD_PERSONAL_VM") != "1" {
		t.Skip("VM only")
	}
	s, e := New(Config{Host: "127.0.0.1", Port: "18081", DataDir: t.TempDir(), StacksDir: t.TempDir()}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	name := "missing" + newDataBackupID()
	p := operationsPlan{Archives: []string{name}}
	s.scheduleArchive(t.Context(), p, "2027-01-01")
	s.scheduleArchive(t.Context(), p, "2027-01-01")
	i := s.incidents()
	if len(i) != 1 || i[0].Count != 1 || i[0].Closed != 0 || !strings.Contains(s.pref("ops-last"), "归档失败") || s.pref("archive:"+name) != "2027-01-01" {
		t.Fatal(i, s.pref("ops-last"))
	}
}
func TestOpsFilesVM(t *testing.T) {
	if os.Getenv("HD_PERSONAL_VM") != "1" {
		t.Skip("VM only")
	}
	d, e := os.MkdirTemp("/srv/storage", "hd-check-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(d)
	s, e := New(Config{Host: "127.0.0.1", Port: "18081", DataDir: t.TempDir(), StacksDir: t.TempDir()}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	m, e := s.fsDB.CreateMount("docs", "docs", d, false)
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"left/docs", "right"} {
		if e = os.MkdirAll(filepath.Join(d, p), 0700); e != nil {
			t.Fatal(e)
		}
	}
	stamp := time.Now().Add(-time.Hour)
	put := func(p, b string) {
		t.Helper()
		f := filepath.Join(d, p)
		if e := os.WriteFile(f, []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.Chtimes(f, stamp, stamp); e != nil {
			t.Fatal(e)
		}
	}
	put("left/docs/a.txt", "first")
	put("left/删除.txt", "test")
	p := personalInput{Mount: m.ID, Path: "left", Target: "right", Destination: m.ID, Recursive: true}
	call := func(a string) any {
		t.Helper()
		p.Action = a
		r, e := s.fileTools(context.Background(), p)
		if e != nil {
			t.Fatal(a, e)
		}
		return r
	}
	call("baseline")
	put("left/docs/a.txt", "other")
	put("left/新.txt", "ok")
	if e = os.Remove(filepath.Join(d, "left/删除.txt")); e != nil {
		t.Fatal(e)
	}
	c := call("patrol").(checkResult)
	if len(c.Changes) != 3 || !strings.Contains(c.Changes["docs/a.txt"], "时间未变") {
		t.Fatal(c)
	}
	t.Log(c)
	put("left/docs/a.txt", "first")
	put("left/删除.txt", "test")
	if e := os.Remove(filepath.Join(d, "left/新.txt")); e != nil {
		t.Fatal(e)
	}
	if report := call("patrol").(checkResult); len(report.Changes) != 0 {
		t.Fatal(report)
	}
	if i := s.incidents(); len(i) != 1 || i[0].Closed == 0 {
		t.Fatal("incident did not resolve", i)
	}
	if _, err := s.operations(t.Context(), personalInput{Action: "restorePlan", Mount: m.ID, Path: "left"}); err == nil || !strings.Contains(err.Error(), "空目录") {
		t.Fatal("non-empty destination", err)
	}
	put("right/b.txt", "right")
	p.Paths = []string{"docs/a.txt", "b.txt"}
	p.Names = []string{"仅左侧", "仅右侧"}
	call("mirror")
	if !plainFile(filepath.Join(d, "right/docs/a.txt")) || !plainFile(filepath.Join(d, "left/b.txt")) {
		t.Fatal("copy")
	}
	if _, e = s.treeCompare(t.Context(), p); e == nil {
		t.Fatal("stale preview accepted")
	}
	if e = os.Chtimes(filepath.Join(d, "left/b.txt"), stamp, stamp); e != nil {
		t.Fatal(e)
	}
	p.Format = "txt"
	p.Target = "文档"
	p.Paths = call("organize").([]string)
	p.Value = "APPLY"
	call("organize")
	if !plainFile(filepath.Join(d, "left/文档/b.txt")) {
		t.Fatal("move")
	}
	call("undoMove")
	if !plainFile(filepath.Join(d, "left/b.txt")) {
		t.Fatal("undo")
	}
	p.Path = "../"
	p.Action = "baseline"
	if _, e = s.fileTools(t.Context(), p); e == nil {
		t.Fatal("traversal")
	}
}
