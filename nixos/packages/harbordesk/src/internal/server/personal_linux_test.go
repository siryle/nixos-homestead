package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPersonalLimits(t *testing.T) {
	if !(&activityCount{Extensions: 41}).abnormal() || (&activityCount{Renames: 3}).abnormal() {
		t.Fatal("threshold")
	}
	if validRule(personalRule{"daily", "restart", "db", true, 10}) || !validRule(personalRule{"activity", "hold", "", false, 60}) {
		t.Fatal("rules")
	}
	if allowedText("private/config.txt", "") || allowedText("foo/note.md", "foo") || !allowedText("docs/文档.txt", "") {
		t.Fatal("exclusions")
	}
	j := DataBackupJobStored{SourcePaths: []string{"/mnt/data"}}
	if covers(j, "/mnt/data/../escape") || covers(j, "/mnt/data2/x") {
		t.Fatal("path scope")
	}
}
func TestPersonalShareListener(t *testing.T) {
	h := shareOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	for _, u := range []string{"/api/host/nas/personal", "/api/auth/me", "/dav/", "/api/terminal", "/assets/../api/auth/me", "/api/public/shares/" + strings.Repeat("a", 32) + "/collect"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
		if w.Code != 404 {
			t.Fatal(u)
		}
	}
	for _, u := range []string{"/s/" + strings.Repeat("a", 32), "/assets/index-aBc.js", "/api/public/shares/" + strings.Repeat("a", 32) + "/raw"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
		if w.Code != 200 {
			t.Fatal(u)
		}
	}
}
func TestPersonalVM(t *testing.T) {
	if os.Getenv("HD_PERSONAL_VM") != "1" {
		t.Skip("isolated VMware only")
	}
	d, e := os.MkdirTemp("/srv/storage", "hd-personal-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(d)
	src := filepath.Join(d, "资料")
	if e = os.Mkdir(src, 0700); e != nil {
		t.Fatal(e)
	}
	repo := filepath.Join(d, "repo")
	ctx := context.Background()
	s, e := New(Config{Host: "127.0.0.1", Port: "18080", DataDir: t.TempDir(), StacksDir: t.TempDir()}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	m, e := s.fsDB.CreateMount("test", "personal", src, false)
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(src, "示例 1.txt")
	if e = os.WriteFile(file, []byte("中文检索 示例"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.fsServer.Indexer.ReindexMount(ctx, m, nil); e != nil {
		t.Fatal(e)
	}
	if v, e := s.personalSearch(ctx, personalInput{Action: "index", Mount: m.ID}); e != nil {
		t.Fatal(e)
	} else {
		t.Log(v)
	}
	if v, e := s.personalSearch(ctx, personalInput{Action: "content", Query: "中文检索", Mount: m.ID}); e != nil || len(v.([]contentHit)) != 1 {
		t.Fatal(v, e)
	}
	if v, e := s.personalFiles(ctx, nil, personalInput{Action: "folderSummary", Mount: m.ID}); e != nil || v.(map[string]any)["count"] != int64(1) {
		t.Fatal(v, e)
	}
	if v, e := s.fileTools(ctx, personalInput{Action: "smart", Mount: m.ID, Format: "txt", Query: "示例"}); e != nil || len(v.([]contentHit)) != 1 {
		t.Fatal(v, e)
	}
	for _, ext := range []string{"zip", "7z"} {
		p := personalInput{Action: "pack", Mount: m.ID, Path: "示例." + ext, Paths: []string{filepath.Base(file)}}
		if _, e := s.personalFiles(ctx, nil, p); e != nil {
			t.Fatal(e)
		}
		extracted, e := s.personalFiles(ctx, nil, personalInput{Action: "extractSelected", Mount: m.ID, Path: p.Path, Paths: p.Paths})
		if e != nil {
			t.Fatal(e)
		}
		if data, e := os.ReadFile(filepath.Join(src, extracted.(string), p.Paths[0])); e != nil || !strings.Contains(string(data), "中文检索") {
			t.Fatal(e)
		}
		var out strings.Builder
		if e := readMember(ctx, filepath.Join(src, p.Path), p.Paths[0], "", &out, 1024); e != nil || !strings.Contains(out.String(), "中文检索") {
			t.Fatal(ext, e, out.String())
		}
	}
	if raw := os.Getenv("HD_OCR_TEST"); raw != "" {
		f, e := os.Open(raw)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		info, _ := f.Stat()
		body, e := extractBody(ctx, f, raw, info.Size())
		if e != nil || !strings.Contains(body, "HarborDesk") {
			t.Fatal("ocr", body, e)
		}
		t.Log("OCR", body)
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if e = os.WriteFile(filepath.Join(src, name), []byte(name), 0600); e != nil {
			t.Fatal(e)
		}
	}
	pRename := personalInput{Action: "rename", Mount: m.ID, Paths: []string{"a.txt"}, Names: []string{"b.txt"}}
	if _, e = s.personalFiles(ctx, nil, pRename); e == nil {
		t.Fatal("overwrite")
	}
	pRename.Names = []string{"new.txt"}
	if _, e = s.personalFiles(ctx, nil, pRename); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(src, "left"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(src, "right"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(filepath.Join(src, "new.txt"), filepath.Join(src, "left/a.txt")); e != nil {
		t.Fatal(e)
	}
	if _, e = s.personalFiles(ctx, nil, personalInput{Action: "sync", Mount: m.ID, Destination: m.ID, Path: "left", Target: "right", Paths: []string{"a.txt"}}); e != nil {
		t.Fatal(e)
	}
	if !plainFile(filepath.Join(src, "right/a.txt")) {
		t.Fatal("sync missing")
	}
	j := DataBackupJobStored{ID: "personalvm", Kind: "restic", Target: repo, SourcePaths: []string{src}, ResticPassword: newDataBackupID(), Enabled: true}
	j.Volumes, e = s.dataBackups.captureVolumes(ctx, localBackupPaths(j))
	if e != nil {
		t.Fatal(e)
	}
	s.dataBackups.mu.Lock()
	s.dataBackups.jobs = []DataBackupJobStored{j}
	s.dataBackups.mu.Unlock()
	for _, args := range [][]string{{"init"}, {"backup", "--tag", j.ID, src}} {
		cmd := exec.Command("restic", args...)
		cmd.Env = append(os.Environ(), "RESTIC_REPOSITORY="+repo, "RESTIC_PASSWORD="+j.ResticPassword)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
	}
	if _, e = s.inspectFiles(ctx, personalInput{Action: "baseline", Mount: m.ID}, false); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(file); e != nil {
		t.Fatal(e)
	}
	p := personalInput{Action: "versions", Path: file, Job: j.ID, Target: d}
	data, e := s.versionFile(ctx, nil, p)
	if e != nil || len(data.([]fileRevision)) != 1 {
		t.Fatal(data, e)
	}
	p.Action = "recover"
	p.Snapshot = "deadbeef"
	if _, e = s.versionFile(ctx, nil, p); e == nil {
		t.Fatal("foreign snapshot")
	}
	p.Snapshot = data.([]fileRevision)[0].ID
	restored, e := s.versionFile(ctx, nil, p)
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(restored.(string))
	if e != nil || !strings.Contains(string(b), "中文检索") {
		t.Fatal(e)
	}
	copyPath, err := s.verifiedRestore(ctx, personalInput{Mount: m.ID, Job: j.ID, Name: filepath.Base(file), Target: d})
	if err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(copyPath.(string)); err != nil || string(content) != string(b) {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("original replaced")
	}
	p.Value = strings.Repeat("0", 64)
	if _, err := s.versionFile(ctx, nil, p); err != errDigestMismatch {
		t.Fatalf("wrong digest: %v", err)
	}
	p.Value = ""
	p.Action = "download"
	w := httptest.NewRecorder()
	if _, e = s.versionFile(ctx, w, p); e != nil || w.Body.String() != string(b) {
		t.Fatal(e)
	}
	if _, e = s.overview(ctx); e != nil {
		t.Fatal(e)
	}
	s.sampleUsage(ctx)
	day := time.Now().Unix() / 86400
	if _, e := s.fsDB.SQL.Exec("INSERT OR REPLACE INTO personal_usage VALUES(?,?)", day-7, `{"cache":50}`); e != nil {
		t.Fatal(e)
	}
	totals := map[string]int64{"cache": 40}
	delta := s.usageHistory(ctx, totals)
	if totals["Docker 镜像"] <= 0 || delta["cache"][7] != -10 || len(delta["cache"]) != 1 {
		t.Fatal("usage", totals, delta)
	}
	if e = s.setPref("rules", "[{\"Trigger\":\"activity\",\"Action\":\"hold\",\"Enabled\":true,\"Minutes\":5}]"); e != nil {
		t.Fatal(e)
	}
	if _, err := exec.LookPath("rclone"); err != nil {
		t.Fatal(err)
	} else {
		for i := 0; i < 80; i++ {
			if err = os.WriteFile(filepath.Join(src, "right", newDataBackupID()), []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if e := s.syncCheck(ctx, []string{"sync", filepath.Join(src, "left"), filepath.Join(src, "right")}, nil); e == nil || !s.dataBackups.guard() {
			t.Fatal("mirror guard", e)
		}
		entries, _ := os.ReadDir(filepath.Join(src, "right"))
		if len(entries) != 81 {
			t.Fatal("preflight changed files")
		}
		_ = s.setPref("hold", "0")
	}
	s.trigger(ctx, "activity", "test", nil)
	if !s.dataBackups.guard() || !s.usbCopy.guard() {
		t.Fatal("protection")
	}
	t.Log("VM restore, download, index, archives and hold verified", time.Now())
}

func TestPersonalUPSVirtualBattery(t *testing.T) {
	if os.Getenv("HD_PERSONAL_VM") != "1" {
		t.Skip("isolated VMware only")
	}
	name := "hdups" + newDataBackupID()
	links := []serviceLink{{Name: name, Host: "127.0.0.1", Mode: "http", Port: 8080}}
	before := linkFingerprint(t.Context(), links)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	id, err := dockerRead(ctx, "run", "--pull=never", "--network", "none", "-d", "--name", name, "busybox:latest", "sh", "-c", `trap 'exit 0' TERM; echo up >/tmp/ok; while true; do sleep 1; done`)
	if err != nil || !dockerID.MatchString(id) {
		t.Fatal(id, err)
	}
	defer dockerRead(context.Background(), "rm", "-f", id)
	for i := 0; i < 30; i++ {
		if _, err = dockerRead(ctx, "exec", id, "test", "-f", "/tmp/ok"); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err = dockerRead(ctx, "exec", id, "httpd", "-p", "127.0.0.1:8080", "-h", "/tmp"); err != nil {
		t.Fatal(err)
	}
	if _, err = dockerRead(ctx, "exec", id, "cp", "/tmp/ok", "/tmp/index.html"); err != nil {
		t.Fatal(err)
	}
	if before == linkFingerprint(ctx, links) {
		t.Fatal("new container did not trigger recheck")
	}
	if status := probeLink(ctx, links[0]); !strings.HasPrefix(status, "正常") {
		t.Fatal(status)
	}
	if status := probeLink(ctx, serviceLink{Name: name, Host: "127.0.0.1", Mode: "http", Port: 8099}); strings.HasPrefix(status, "正常") {
		t.Fatal("false health")
	}
	s := Server{ups: &upsManager{settings: UPSSettings{Enabled: true, PollSeconds: 15}}}
	reading := func(status string, at time.Time) {
		s.ups.lastReading = parseUpscOutput("ups.status: "+status, "test", 25, at)
	}
	reading("OB LB", time.Now().Add(-time.Hour))
	if _, err = s.stopOnBattery(ctx, name, false); err == nil {
		t.Fatal("stale battery status accepted")
	}
	reading("OL", time.Now())
	if _, err = s.stopOnBattery(ctx, name, false); err == nil {
		t.Fatal("mains power accepted")
	}
	reading("OB LB", time.Now())
	if _, err = s.stopOnBattery(ctx, name, true); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		v, e := dockerRead(ctx, "inspect", "--format", "{{.State.Status}} {{.State.ExitCode}}", id)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	if state() != "running 0" {
		t.Fatal("trial stopped the container")
	}
	if _, err = s.stopOnBattery(ctx, name, false); err != nil || state() != "exited 0" {
		t.Fatal("graceful stop", err)
	}
}
