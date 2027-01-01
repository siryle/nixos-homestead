package stackpier

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOpsRetention(t *testing.T) {
	at := time.Now()
	items := []Backup{}
	for i, id := range []string{"new", "middle", "old"} {
		items = append(items, Backup{ID: id, AutomaticStack: "app", Kind: "application", CreatedAt: timestamp(at.AddDate(0, 0, -i*2)), Size: 2 << 30})
	}
	items = append(items, Backup{ID: "manual", Kind: "application"}, Backup{ID: "other", Kind: "application", AutomaticStack: "other"})
	for r, want := range map[BundleRetention]string{
		{}: "", {Count: 2}: "old", {Days: 3}: "old", {GiB: 4}: "old", {GiB: 1}: "middle,old", {Days: 1, Count: 3}: "middle,old",
	} {
		if got := strings.Join(r.expired(items, "app", at), ","); got != want {
			t.Fatal(r, got, want)
		}
	}
}
func TestOpsRecoveryPlan(t *testing.T) {
	b := appBundle{Name: "docs", Architecture: "amd64", Env: "secret-env", Compose: "secret-compose", Runtime: []recoveryService{{Name: "web", Ports: portMappings("0.0.0.0:8080->80/tcp")}}}
	snap := Snapshot{Info: Info{Connected: true, Arch: "arm64"}, Containers: []Container{{Name: "other", State: "running", Ports: "0.0.0.0:8070-8090->8070-8090/tcp"}}}
	for _, bad := range []string{"8080", "80", "70000", "abc"} {
		if _, e := planBundle(b, snap, "private", []string{bad}); e == nil {
			t.Fatal("invalid port", bad)
		}
	}
	if _, e := planBundle(b, snap, "none", []string{"9001"}); e == nil {
		t.Fatal("isolated port")
	}
	p, e := planBundle(b, snap, "private", []string{"9090"})
	if e != nil || len(p.Warnings) != 1 || len(p.Ports) != 1 || p.Ports[0].Owner != "other" || p.Ports[0].Local != 9090 {
		t.Fatal(p, e)
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "secret-") {
		t.Fatal("private configuration exposed")
	}
}
func TestOpsHostPorts(t *testing.T) {
	if _, err := os.Stat("/proc/net/tcp"); err != nil {
		t.Skip("requires Linux procfs")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	for _, addr := range []net.Addr{ln.Addr(), udp.LocalAddr()} {
		_, raw, _ := net.SplitHostPort(addr.String())
		n, _ := strconv.Atoi(raw)
		plan := &RecoveryPlan{Ports: []restoreBinding{{Original: raw, Protocol: addr.Network(), Local: n}}}
		if checkHostPorts(plan) == nil || plan.Ports[0].Owner != "宿主机" {
			t.Fatal(plan)
		}
	}
}
func TestOpsSQLite(t *testing.T) {
	dir := t.TempDir()
	db, e := sql.Open("sqlite", filepath.Join(dir, "catalog.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("CREATE TABLE items(id INTEGER PRIMARY KEY);INSERT INTO items VALUES(1)")
	if err := errors.Join(e, db.Close()); err != nil {
		t.Fatal(err)
	}
	checked := false
	if err := checkStagedSQLite(t.Context(), dir, func(string) { checked = true }); err != nil || !checked {
		t.Fatal(err)
	}
	for _, image := range []string{"postgres:17", "registry.example.com/mysql:8", "mariadb:11"} {
		if dbExport(image) == "" {
			t.Fatal(image)
		}
	}
	if dbExport("example/my-postgres:1") != "" {
		t.Fatal("unrecognized image selected")
	}
}
func TestPersonalAppVM(t *testing.T) {
	if os.Getenv("HD_PERSONAL_VM") != "1" {
		t.Skip("isolated VMware only")
	}
	dir := t.TempDir()
	name := "hdcheck" + randomID(5)
	folder := filepath.Join(dir, "stacks", name)
	if e := os.MkdirAll(folder, 0700); e != nil {
		t.Fatal(e)
	}
	compose := "services:\n  test:\n    image: busybox:latest\n    network_mode: none\n    command: ['sh','-c','echo ok > /data/probe; echo ok >/bind/probe; trap \"exit 0\" TERM; while true; do sleep 1; done']\n    volumes: [data:/data, ./bind:/bind]\nvolumes:\n  data: {}\n"
	if e := os.WriteFile(filepath.Join(folder, "compose.yaml"), []byte(compose), 0600); e != nil {
		t.Fatal(e)
	}
	run := func(args ...string) string {
		cmd := exec.Command("docker", append([]string{"compose", "-p", name}, args...)...)
		cmd.Dir = folder
		raw, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatal(e, string(raw))
		}
		return string(raw)
	}
	defer run("down", "-v")
	run("up", "-d", "--pull", "never")
	app, e := NewApp(Options{DataDir: dir, ValidateTrustedRequest: func(*http.Request) bool { return true }})
	if e != nil {
		t.Fatal(e)
	}
	defer app.Close()
	out := func(msg string) { t.Log(msg) }
	if e = app.appExport(context.Background(), name, out); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(run("ps", "--status", "running", "--services"), "test") {
		t.Fatal("not restarted")
	}
	_, file, e := app.getBackup(app.db.Backups[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	msg := ""
	if e = drillBundle(context.Background(), file, func(s string) { msg = s }); e != nil || !strings.Contains(msg, "2 个普通文件") {
		t.Fatal(msg, e)
	}
	t.Log(msg)
	if e = app.exportWithOptions(t.Context(), name, out, true, true); e != nil {
		t.Fatal(e)
	}
	_, file, e = app.getBackup(app.db.Backups[0].ID)
	if e != nil {
		t.Fatal(e)
	}
	dest := t.TempDir()
	plan, e := app.PlanRecovery(t.Context(), app.db.Backups[0].ID, dest, "none", nil)
	if e != nil || plan.Bytes == 0 || len(plan.Mounts) != 2 || len(plan.Services) != 1 || plan.Digest == "" {
		t.Fatal(plan, e)
	}
	if started, err := app.ScheduleBundle(t.Context(), "missing"+randomID(5), false, false, BundleRetention{Count: 1}); !started || err == nil {
		t.Fatal("missing stack reported success", started, err)
	}
	for range 2 {
		if started, err := app.ScheduleBundle(t.Context(), name, false, false, BundleRetention{Count: 1}); err != nil || !started {
			t.Fatal(started, err)
		}
	}
	if !strings.Contains(run("ps", "--status", "running", "--services"), "test") {
		t.Fatal("scheduled bundle did not restart the application")
	}
	if len(app.db.Backups) != 3 || app.db.Backups[0].AutomaticStack != name {
		t.Fatal("automatic retention changed manual bundles")
	}
	if e = unpackBundleWithPlan(t.Context(), file, out, dest, plan); e != nil {
		t.Fatal(e)
	}
	// Serve the recovered file with a known image on private loopback, without running a restored Compose file.
	probes, _ := filepath.Glob(filepath.Join(dest, "restore-*", "0", "*", "probe"))
	if len(probes) != 1 {
		t.Fatal(probes)
	}
	httpCheck := exec.CommandContext(t.Context(), "docker", "run", "--rm", "--network", "none", "--pull", "never", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--mount", "type=bind,src="+filepath.Dir(probes[0])+",dst=/recovered,readonly", "busybox:latest", "sh", "-ec", "httpd -p 127.0.0.1:8080 -h /recovered; wget -qO- http://127.0.0.1:8080/probe")
	if raw, err := httpCheck.CombinedOutput(); err != nil || strings.TrimSpace(string(raw)) != "ok" {
		t.Fatal(string(raw), err)
	}
	for _, n := range []string{"images.tar", "compose.yaml", "manifest.json", "restore-plan.json", "0/*/probe", "1/*/probe"} {
		hits, _ := filepath.Glob(filepath.Join(dest, "restore-*", n))
		if len(hits) != 1 {
			t.Fatal(n, hits)
		}
	}
}

func TestPersonalRollbackVM(t *testing.T) {
	if os.Getenv("HD_PERSONAL_VM") != "1" {
		t.Skip("isolated VMware only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dir, name := t.TempDir(), "hdrollback"+randomID(5)
	folder := filepath.Join(dir, "stacks", name)
	if e := os.MkdirAll(folder, 0700); e != nil {
		t.Fatal(e)
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := listener.Addr().String()
	listener.Close()
	compose := "services:\n  web:\n    image: busybox:latest\n    command: ['sh','-c','echo ok >/tmp/index.html; exec httpd -f -p 8080 -h /tmp']\n    ports: ['" + addr + ":8080']\n"
	if e = os.WriteFile(filepath.Join(folder, "compose.yaml"), []byte(compose), 0600); e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(Options{DataDir: dir, ValidateTrustedRequest: func(*http.Request) bool { return true }})
	if e != nil {
		t.Fatal(e)
	}
	defer app.Close()
	base, e := app.engine.ResolveProject(ctx, name)
	if e != nil {
		t.Fatal(e)
	}
	run := func(args ...string) {
		t.Helper()
		if out, err := app.engine.Compose(context.Background(), name, args, RunOptions{Timeout: 30 * time.Second}, &base); err != nil {
			t.Fatal(err, out)
		}
	}
	defer run("down", "-v", "--timeout", "1")
	run("up", "-d", "--pull", "never")
	waitReady := func() {
		t.Helper()
		for range 40 {
			if (serviceProbe{addr, true}).ready(ctx) {
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatal("HTTP probe did not recover")
	}
	waitReady()
	before, e := app.engine.Snapshot(ctx, true)
	if e != nil {
		t.Fatal(e)
	}
	checks := liveEndpoints(ctx, name, before.Containers)
	if len(checks) != 1 || checks[0].address != addr || !checks[0].http {
		t.Fatal("HTTP probe missing", checks)
	}
	run("down", "--timeout", "1")
	injected := errors.New("simulated failed deployment")
	e = app.checkUpgrade(ctx, Stack{Name: name, Managed: true, Services: 1}, base, before.Containers, func(msg string) { t.Log(msg) }, checks, injected)
	if !errors.Is(e, injected) || !strings.Contains(e.Error(), "已按原镜像 ID") {
		t.Fatalf("rollback did not complete: %v", e)
	}
	waitReady()
	after, e := app.engine.Snapshot(ctx, true)
	if e != nil {
		t.Fatal(e)
	}
	oldPins, _ := stackPins(name, before.Containers)
	newPins, safe := stackPins(name, after.Containers)
	if !safe || oldPins.Services["web"].Image != newPins.Services["web"].Image {
		t.Fatal("pinned image mismatch")
	}
	t.Log("HTTP recovered with the original image")
}
