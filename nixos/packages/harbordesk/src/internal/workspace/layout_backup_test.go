package workspace

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"harbordesk/internal/syshelper"
	_ "modernc.org/sqlite"
)

func TestLayoutMigrationRebaseAndRollback(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"fileshelf/cache/thumbs",
		"fileshelf/cache/uploads",
		"stackpier/backups",
		"stackpier/tasks",
		"stackpier/.docker",
		"linky/ssl",
	} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(rel)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("fileshelf/cache/thumbs/a.jpg", "thumb")
	write("fileshelf/cache/uploads/u1.part", "part")
	write("stackpier/backups/b1.json", "{}")
	write("stackpier/tasks/t1.log", "log")
	write("stackpier/.docker/config.json", "{}")
	write("stackpier/paused.json", "[]")
	write("linky/ssl/site.pem", "cert")
	write("linky/audit-state.json", "[]")
	write("linky/conn-state.json", "[]")

	db, err := sql.Open("sqlite", filepath.Join(root, "harbordesk.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE marker(v TEXT); INSERT INTO marker(v) VALUES ('pre')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	layout, err := PrepareLayout(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"cache/thumbnails/a.jpg", "thumb"},
		{"cache/uploads/u1.part", "part"},
		{"backups/containers/b1.json", "{}"},
		{"tasks/t1.log", "log"},
		{"docker/config.json", "{}"},
		{"runtime/paused-containers.json", "[]"},
		{"certificates/site.pem", "cert"},
		{"logs/audit.json", "[]"},
		{"logs/connections.json", "[]"},
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(pair[0])))
		if err != nil || string(data) != pair[1] {
			t.Fatalf("migrated %s mismatch: %q %v", pair[0], data, err)
		}
	}

	if err := layout.Archive(); err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []string{"fileshelf", "stackpier", "linky"} {
		if _, err := os.Stat(filepath.Join(root, legacy)); !os.IsNotExist(err) {
			t.Fatalf("legacy dir %s should be archived", legacy)
		}
		if _, err := os.Stat(filepath.Join(root, "legacy", legacy)); err != nil {
			t.Fatalf("archived dir legacy/%s missing: %v", legacy, err)
		}
	}
	oldCert := filepath.Join(root, "linky", "ssl", "site.pem")
	wantCert := filepath.Join(root, "certificates", "site.pem")
	if got := layout.RebaseCertificate(oldCert); got != wantCert {
		t.Fatalf("rebase got %q want %q", got, wantCert)
	}
	if got := layout.RebaseCertificate(wantCert); got != wantCert {
		t.Fatalf("idempotent rebase got %q want %q", got, wantCert)
	}

	if err := RollbackLayout(root); err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []string{"fileshelf", "stackpier", "linky"} {
		if _, err := os.Stat(filepath.Join(root, legacy)); err != nil {
			t.Fatalf("rollback failed to restore %s: %v", legacy, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "certificates")); !os.IsNotExist(err) {
		t.Fatalf("new dir certificates should be moved into failed-upgrade backup")
	}
	matches, err := filepath.Glob(filepath.Join(root, "legacy", "failed-upgrade-*", "certificates", "site.pem"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected retained failed-upgrade state, got %v %v", matches, err)
	}
}

func TestWorkspaceBackupAndRestore(t *testing.T) {
	srcRoot := t.TempDir()
	srcStacks := t.TempDir()
	for _, rel := range []string{"certificates", "docker", "tasks", "logs", "cache/thumbnails", "backups/containers"} {
		if err := os.MkdirAll(filepath.Join(srcRoot, filepath.FromSlash(rel)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "secret.key"), []byte("0123456789abcdef"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "certificates", "home.pem"), []byte("CERT"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "certificates", "home.key"), []byte("KEY"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "docker", "config.json"), []byte(`{"auths":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "tasks", "t1.log"), []byte("task-ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "logs", "audit.json"), []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "cache", "thumbnails", "skip.jpg"), []byte("skip"), 0600); err != nil {
		t.Fatal(err)
	}
	stackDir := filepath.Join(srcStacks, "app")
	if err := os.MkdirAll(stackDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stackDir, "compose.yaml"), []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stackDir, ".env"), []byte("FOO=bar\n"), 0600); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", filepath.Join(srcRoot, "harbordesk.db"))
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(srcRoot, "certificates", "home.pem")
	keyPath := filepath.Join(srcRoot, "certificates", "home.key")
	gatewayJSON := `{"cert":{"certs":[{"id":"c1","cert_path":` + quoteJSON(certPath) + `,"key_path":` + quoteJSON(keyPath) + `}]}}`
	containersJSON := `{"settings":{"hostLabel":"nas"},"backups":[{"id":"old-archive"}]}`
	for _, stmt := range []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT)`,
		`INSERT INTO users (username) VALUES ('admin')`,
		`CREATE TABLE workspace_documents (name TEXT PRIMARY KEY, content BLOB)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO workspace_documents (name, content) VALUES ('gateway', ?), ('containers', ?)`, gatewayJSON, containersJSON); err != nil {
		db.Close()
		t.Fatal(err)
	}

	archive := filepath.Join(t.TempDir(), "workspace.zip")
	if err := CreateBackup(context.Background(), db, srcRoot, srcStacks, archive); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	// Verify cache is excluded from archive.
	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, "cache/") {
			zr.Close()
			t.Fatalf("cache entry should be excluded: %s", f.Name)
		}
	}
	zr.Close()

	// Restore into non-empty target must fail.
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackup(nonEmpty, t.TempDir(), archive); err == nil {
		t.Fatal("expected restore into non-empty directory to fail")
	}

	// Restore into empty dirs must succeed and rebase certificate paths.
	dstRoot := t.TempDir()
	dstStacks := t.TempDir()
	if err := RestoreBackup(dstRoot, dstStacks, archive); err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(dstStacks, "app", "compose.yaml"))
	if err != nil || string(compose) != "services: {}\n" {
		t.Fatalf("restored compose mismatch: %q %v", compose, err)
	}
	restoredDB, err := sql.Open("sqlite", filepath.Join(dstRoot, "harbordesk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer restoredDB.Close()
	var gotGateway, gotContainers string
	if err := restoredDB.QueryRow(`SELECT content FROM workspace_documents WHERE name='gateway'`).Scan(&gotGateway); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotGateway, filepath.Base(dstRoot)) {
		t.Fatalf("certificate paths were not rebased to %s: %s", dstRoot, gotGateway)
	}
	if err := restoredDB.QueryRow(`SELECT content FROM workspace_documents WHERE name='containers'`).Scan(&gotContainers); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gotContainers, "old-archive") {
		t.Fatalf("historical backup references should be cleared: %s", gotContainers)
	}
}

func quoteJSON(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

func TestWorkspaceBackupWithSyshelperBundle(t *testing.T) {
	// Prepare syshelper state directory and export bundle.
	srcState := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcState, "samba"), 0o750); err != nil {
		t.Fatal(err)
	}
	wantStorage := `{"version":1,"mounts":[{"id":"m1","name":"pool"}]}`
	wantSMB := "[global]\n\tworkgroup = WORKGROUP\n"
	if err := os.WriteFile(filepath.Join(srcState, syshelper.StorageStateRel), []byte(wantStorage), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcState, syshelper.ManagedSMBConfRel), []byte(wantSMB), 0o644); err != nil {
		t.Fatal(err)
	}

	wantMV := `{"version":1,"entries":[]}`
	if err := os.WriteFile(filepath.Join(srcState, syshelper.MacvlanStateRel), []byte(wantMV), 0600); err != nil {
		t.Fatal(err)
	}
	bundle, bundleBytes, err := syshelper.ExportBackupBundle(srcState)
	if err != nil {
		t.Fatalf("ExportBackupBundle: %v", err)
	}
	if bundle.Format != syshelper.SyshelperBackupFormat {
		t.Fatalf("unexpected format: %q", bundle.Format)
	}

	// Reject traversal & oversized bundles on import.
	traversalJSON := []byte(`{"format":"harbordesk/syshelper-backup-v1","files":{"../evil.txt":"boom"}}`)
	if err := syshelper.ImportBackupBundle(t.TempDir(), traversalJSON); err == nil {
		t.Fatal("expected traversal bundle to be rejected")
	}
	oversized := make([]byte, syshelper.MaxBackupBundleBytes+1)
	if err := syshelper.ImportBackupBundle(t.TempDir(), oversized); err == nil {
		t.Fatal("expected oversized bundle to be rejected")
	}

	// Prepare workspace source and create backup with syshelper bundle.
	srcRoot := t.TempDir()
	srcStacks := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcRoot, "secret.key"), []byte("0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(srcRoot, "harbordesk.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT)`,
		`INSERT INTO users (username) VALUES ('admin')`,
		`CREATE TABLE workspace_documents (name TEXT PRIMARY KEY, content BLOB)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	archive := filepath.Join(t.TempDir(), "with-helper.zip")
	if err := CreateBackupWithOptions(context.Background(), db, srcRoot, srcStacks, archive, BackupOptions{
		SyshelperBundle: bundleBytes, Recovery: json.RawMessage(`{"version":1,"port":80}`),
	}); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	target, stacks := t.TempDir(), t.TempDir()
	broken := filepath.Join(t.TempDir(), "broken.zip")
	brokenBundle := bytes.Replace(bundleBytes, []byte(`"macvlan.json": "`), []byte(`"macvlan.json": "invalid`), 1)
	if bytes.Equal(brokenBundle, bundleBytes) {
		t.Fatal("missing macvlan state")
	}
	// Invalid companion state must leave live settings intact as well.
	if err := syshelper.ImportBackupBundle(srcState, brokenBundle); err == nil {
		t.Fatal("accepted corrupt network state")
	}
	if _, err := os.Stat(filepath.Join(srcState, syshelper.StorageStateRel+".bak")); !os.IsNotExist(err) {
		t.Fatal("wrote files before validating the bundle")
	}
	db2, err := sql.Open("sqlite", filepath.Join(srcRoot, "harbordesk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	if err := CreateBackupWithOptions(context.Background(), db2, srcRoot, srcStacks, broken, BackupOptions{SyshelperBundle: brokenBundle}); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackupWithCompanion(target, stacks, broken, true); err == nil {
		t.Fatal("accepted invalid macvlan")
	}
	if err := RestoreBackupWithCompanion(target, stacks, archive, true); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "syshelper", syshelper.MacvlanStateRel)); err != nil || string(data) != wantMV {
		t.Fatalf("macvlan roundtrip: %s %v", data, err)
	}
	// Verify manifest fields.
	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	var manifest Manifest
	foundManifest := false
	for _, f := range zr.File {
		if f.Name == "manifest.json" {
			rc, err := f.Open()
			if err != nil {
				zr.Close()
				t.Fatal(err)
			}
			err = json.NewDecoder(rc).Decode(&manifest)
			rc.Close()
			if err != nil {
				zr.Close()
				t.Fatal(err)
			}
			foundManifest = true
		}
	}
	zr.Close()
	if !foundManifest || len(manifest.Recovery) == 0 || manifest.SchemaVersion != 1 || !manifest.SyshelperIncluded {
		t.Fatalf("unexpected manifest: found=%v %+v", foundManifest, manifest)
	}

	// Read companion bundle from archive.
	gotBundle, err := ReadSyshelperBundle(archive)
	if err != nil {
		t.Fatalf("ReadSyshelperBundle: %v", err)
	}
	if len(gotBundle) == 0 {
		t.Fatal("expected non-empty syshelper bundle")
	}

	// Restore workspace and verify syshelper-state.json is NOT leaked into data root.
	dstRoot := t.TempDir()
	dstStacks := t.TempDir()
	if err := RestoreBackup(dstRoot, dstStacks, archive); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstRoot, SyshelperBundleEntry)); !os.IsNotExist(err) {
		t.Fatalf("%s should not be copied into live data root", SyshelperBundleEntry)
	}

	// Import companion bundle into a destination state dir that already has older files -> .bak created.
	dstState := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dstState, "samba"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dstState, syshelper.StorageStateRel), []byte(`{"version":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dstState, syshelper.ManagedSMBConfRel), []byte("[global]\n\tworkgroup = OLD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syshelper.ImportBackupBundle(dstState, gotBundle); err != nil {
		t.Fatalf("ImportBackupBundle: %v", err)
	}
	gotStorage, err := os.ReadFile(filepath.Join(dstState, syshelper.StorageStateRel))
	if err != nil {
		t.Fatalf("read restored storage.json: %v", err)
	}
	var gotCompact, wantCompact bytes.Buffer
	if err := json.Compact(&gotCompact, gotStorage); err != nil {
		t.Fatalf("restored storage.json invalid JSON: %v", err)
	}
	if err := json.Compact(&wantCompact, []byte(wantStorage)); err != nil {
		t.Fatalf("wantStorage invalid JSON: %v", err)
	}
	if !bytes.Equal(gotCompact.Bytes(), wantCompact.Bytes()) {
		t.Fatalf("restored storage.json mismatch: got %q want %q", gotCompact.String(), wantCompact.String())
	}
	gotStorageBak, err := os.ReadFile(filepath.Join(dstState, syshelper.StorageStateRel+".bak"))
	if err != nil || string(gotStorageBak) != `{"version":0}` {
		t.Fatalf("storage.json.bak mismatch: %q %v", gotStorageBak, err)
	}
	gotSMB, err := os.ReadFile(filepath.Join(dstState, syshelper.ManagedSMBConfRel))
	if err != nil || string(gotSMB) != wantSMB {
		t.Fatalf("restored smb.conf mismatch: %q %v", gotSMB, err)
	}
	gotSMBBak, err := os.ReadFile(filepath.Join(dstState, syshelper.ManagedSMBBakRel))
	if err != nil || string(gotSMBBak) != "[global]\n\tworkgroup = OLD\n" {
		t.Fatalf("smb.conf.bak mismatch: %q %v", gotSMBBak, err)
	}
}
