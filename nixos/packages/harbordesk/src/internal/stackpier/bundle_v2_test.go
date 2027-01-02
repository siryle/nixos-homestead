package stackpier

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundleEncryptionRoundTripAndTamper(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.bin")
	payload := strings.Repeat("harbordesk-encrypted-bundle-test-payload-0123456789\n", 4000) // > 200 KiB (multi-chunk)
	if err := os.WriteFile(plain, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	enc := filepath.Join(dir, "bundle.hdb")
	dec := filepath.Join(dir, "out.bin")
	if err := EncryptFile(plain, enc, "short"); err == nil {
		t.Fatal("expected short passphrase rejection")
	}
	if err := EncryptFile(plain, enc, "strong-passphrase-2027"); err != nil {
		t.Fatal(err)
	}
	isEnc, err := IsEncryptedBundle(enc)
	if err != nil || !isEnc {
		t.Fatalf("expected encrypted header, got %v %v", isEnc, err)
	}
	if err := DecryptFile(enc, dec, "wrong-passphrase-2027"); err == nil {
		t.Fatal("expected wrong passphrase failure")
	}
	if err := DecryptFile(enc, dec, "strong-passphrase-2027"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dec)
	if err != nil || string(got) != payload {
		t.Fatalf("decrypted mismatch len=%d want=%d", len(got), len(payload))
	}
	// Truncation must fail AEAD authentication.
	raw, _ := os.ReadFile(enc)
	trunc := filepath.Join(dir, "trunc.hdb")
	if err := os.WriteFile(trunc, raw[:len(raw)-20], 0600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyEncryptedFile(trunc, "strong-passphrase-2027"); err == nil {
		t.Fatal("expected truncated bundle rejection")
	}
	// Bit flip must fail AEAD authentication.
	flipped := append([]byte(nil), raw...)
	flipped[len(flipped)-10] ^= 0xff
	flipPath := filepath.Join(dir, "flip.hdb")
	if err := os.WriteFile(flipPath, flipped, 0600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyEncryptedFile(flipPath, "strong-passphrase-2027"); err == nil {
		t.Fatal("expected tampered bundle rejection")
	}
}

func TestOnlineSQLiteSnapshotWhileOpen(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "vault.sqlite3")
	db, err := sql.Open("sqlite", dbFile+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE secrets(id INTEGER PRIMARY KEY, val TEXT); INSERT INTO secrets VALUES(1, 'ok')"); err != nil {
		t.Fatal(err)
	}
	// Keep an active reader/writer connection open while snapshotting!
	zipFile := filepath.Join(dir, "snap.zip")
	f, err := os.Create(zipFile)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	b := appBundle{Name: "vault"}
	var msgs []string
	if err := snapshotOnlineSQLite(t.Context(), zw, &b, []Mount{{Type: "bind", Source: dir, Destination: "/data"}}, func(s string) { msgs = append(msgs, s) }); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if len(b.Extras) != 1 || !strings.HasPrefix(b.Extras[0], "sqlite-000-") {
		t.Fatalf("expected sqlite extra, got %v", b.Extras)
	}
}

func TestIsolatedDrillComposeHardening(t *testing.T) {
	b := appBundle{
		Name: "myapp",
		Compose: `services:
  web:
    image: nginx:alpine
    container_name: prod-web
    restart: always
    ports:
      - "8080:80"
    volumes:
      - /srv/storage/myapp/data:/data
      - /var/run/docker.sock:/var/run/docker.sock
      - /srv/storage/huge-media:/media
`,
		Data: []appData{{File: "mount-000.tar", Target: "/data", Source: "/srv/storage/myapp/data"}},
	}
	stage := t.TempDir()
	out, warns, canLive, err := buildIsolatedDrillCompose(b, stage, map[string]bool{"nginx:alpine": true})
	if err != nil {
		t.Fatal(err)
	}
	if !canLive {
		t.Fatal("expected canLive=true when local image present")
	}
	if strings.Contains(out, "8080:80") || strings.Contains(out, "prod-web") || strings.Contains(out, "docker.sock") || strings.Contains(out, "huge-media") {
		t.Fatalf("unsafe host references leaked into drill compose:\n%s", out)
	}
	if !strings.Contains(out, "network_mode: none") || !strings.Contains(out, "restart: \"no\"") {
		t.Fatalf("expected isolated network_mode and restart policy:\n%s", out)
	}
	if len(warns) < 2 {
		t.Fatalf("expected warnings for socket and unbacked media mount, got %v", warns)
	}
}

func TestStackRevisionsDiffAndRollback(t *testing.T) {
	dir := t.TempDir()
	app, err := NewApp(Options{DataDir: dir, Demo: true, ValidateTrustedRequest: func(*http.Request) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	// Create stack in demo mode.
	createBody := `{"name":"notes","description":"v1","compose":"services:\n  app:\n    image: alpine:3.20\n","env":"DB_PASS=supersecret1\nPORT=3000\n"}`
	req := httptest.NewRequest("POST", "/api/stacks", strings.NewReader(createBody))
	req.Header.Set("X-StackPier-Request", "1")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != 201 {
		t.Fatalf("create failed: %d %s", rec.Code, rec.Body.String())
	}

	// Edit stack to v2.
	editBody := `{"description":"v2","compose":"services:\n  app:\n    image: alpine:3.21\n","env":"DB_PASS=supersecret2\nNEW_KEY=abc\n"}`
	req = httptest.NewRequest("PUT", "/api/stacks/notes", strings.NewReader(editBody))
	req.Header.Set("X-StackPier-Request", "1")
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("edit failed: %d %s", rec.Code, rec.Body.String())
	}

	// List revisions -> expect 2 revisions.
	req = httptest.NewRequest("GET", "/api/stacks/notes/revisions", nil)
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("list revisions failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "supersecret") {
		t.Fatalf("env secret leaked in revision list: %s", rec.Body.String())
	}
	var revs []StackRevisionView
	if err := json.Unmarshal(rec.Body.Bytes(), &revs); err != nil || len(revs) < 2 {
		t.Fatalf("expected >=2 revisions, got %v %v", revs, err)
	}
	v1ID := revs[len(revs)-1].ID

	// Diff v1 vs current v2 -> secret values must be masked.
	req = httptest.NewRequest("GET", "/api/stacks/notes/revisions/"+v1ID+"/diff", nil)
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("diff failed: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "supersecret") || strings.Contains(body, "=abc") {
		t.Fatalf("env secret leaked in diff: %s", body)
	}
	if !strings.Contains(body, "alpine:3.20") || !strings.Contains(body, "DB_PASS=***") {
		t.Fatalf("expected compose & masked env diff, got: %s", body)
	}

	// Rollback to v1.
	req = httptest.NewRequest("POST", "/api/stacks/notes/revisions/"+v1ID+"/rollback", strings.NewReader(`{"confirm":"notes"}`))
	req.Header.Set("X-StackPier-Request", "1")
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("rollback failed: %d %s", rec.Code, rec.Body.String())
	}
	st, err := app.managedStack("notes")
	if err != nil || !strings.Contains(st.Compose, "alpine:3.20") || !strings.Contains(st.Env, "DB_PASS=supersecret1") {
		t.Fatalf("rollback did not restore v1: %+v %v", st, err)
	}
}

func TestHotEncryptedBundleAndLiveDrillVM(t *testing.T) {
	if os.Getenv("HD_PERSONAL_VM") != "1" {
		t.Skip("isolated VMware only")
	}
	dir := t.TempDir()
	name := "hdhot" + randomID(5)
	folder := filepath.Join(dir, "stacks", name)
	bindDir := filepath.Join(folder, "bind")
	mediaDir := filepath.Join(folder, "bigmedia")
	if err := os.MkdirAll(bindDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mediaDir, 0700); err != nil {
		t.Fatal(err)
	}
	// Create a live SQLite DB inside bindDir and a large file inside bigmedia.
	db, err := sql.Open("sqlite", filepath.Join(bindDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = db.Exec("CREATE TABLE t(x TEXT); INSERT INTO t VALUES('live-hot-ok')")
	_ = db.Close()
	if err := os.WriteFile(filepath.Join(mediaDir, "movie.bin"), make([]byte, 3<<20), 0600); err != nil {
		t.Fatal(err)
	}
	compose := "services:\n  app:\n    image: busybox:latest\n    network_mode: none\n    command: ['sh','-c','echo hot > /bind/ready; trap \"exit 0\" TERM; while true; do sleep 1; done']\n    volumes:\n      - ./bind:/bind\n      - ./bigmedia:/media\n"
	if err := os.WriteFile(filepath.Join(folder, "compose.yaml"), []byte(compose), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		cmd := exec.Command("docker", append([]string{"compose", "-p", name}, args...)...)
		cmd.Dir = folder
		raw, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(raw))
		}
		return string(raw)
	}
	defer run("down", "-v")
	run("up", "-d", "--pull", "never")
	beforeID := strings.TrimSpace(run("ps", "-q"))

	app, err := NewApp(Options{DataDir: dir, ValidateTrustedRequest: func(*http.Request) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	pass := "vmware-hot-secret-2027"
	err = app.ExportBundle(context.Background(), name, BundleOptions{
		SQLDump:      true,
		Hot:          true,
		ExcludePaths: []string{"/media"},
		Passphrase:   pass,
	}, func(s string) { t.Log(s) })
	if err != nil {
		t.Fatal(err)
	}
	// Verify container was NEVER stopped/recreated!
	afterID := strings.TrimSpace(run("ps", "-q"))
	if beforeID == "" || beforeID != afterID {
		t.Fatalf("hot export changed container id: %s -> %s", beforeID, afterID)
	}
	b := app.db.Backups[0]
	if !b.Encrypted || !b.Hot || len(b.ExcludedMounts) == 0 {
		t.Fatalf("unexpected backup metadata: %+v", b)
	}
	// Live drill with wrong passphrase must fail.
	if _, err := app.LiveDrillBundle(context.Background(), b.ID, "wrong-pass"); err == nil {
		t.Fatal("expected wrong passphrase failure")
	}
	// Live drill with correct passphrase must pass and start isolated container.
	rep, err := app.LiveDrillBundle(context.Background(), b.ID, pass)
	if err != nil {
		t.Fatalf("live drill failed: %v %+v", err, rep)
	}
	if !rep.OK || rep.Mode != "live" || len(rep.SQLiteChecks) == 0 || len(rep.Services) == 0 {
		t.Fatalf("unexpected live drill report: %+v", rep)
	}
	t.Logf("Live drill passed in %dms: services=%+v sqlite=%v", rep.DurationMs, rep.Services, rep.SQLiteChecks)
}
