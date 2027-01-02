package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEvolutionHotMirrorAndResilienceScorecard(t *testing.T) {
	allowSameDiskMirrorForTest = true
	defer func() { allowSameDiskMirrorForTest = false }()

	dataDir := t.TempDir()
	mirrorDir := t.TempDir()
	srv, err := New(Config{
		Host:            "127.0.0.1",
		Port:            "8080",
		DataDir:         dataDir,
		StacksDir:       filepath.Join(dataDir, "stacks"),
		DisableEngines:  false,
		Demo:            true,
		StartBackground: false,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Write a secret.key to simulate an initialized workspace.
	if err := os.WriteFile(filepath.Join(dataDir, "secret.key"), []byte("test-workspace-secret-key-2027\n"), 0600); err != nil {
		t.Fatal(err)
	}

	rec, err := srv.runHotMirror(context.Background(), mirrorDir, "", 2, 64)
	if err != nil {
		t.Fatalf("runHotMirror failed: %v", err)
	}
	if !rec.Verified || rec.SHA256 == "" || rec.Size <= 0 {
		t.Fatalf("unexpected mirror record: %+v", rec)
	}
	if _, err := srv.verifyLatestMirror(""); err != nil {
		t.Fatalf("verifyLatestMirror failed: %v", err)
	}
	// Wrong custom passphrase must fail verification.
	if _, err := srv.verifyLatestMirror("wrong-passphrase"); err == nil {
		t.Fatal("expected wrong passphrase failure")
	}

	card := srv.resilienceScorecard(context.Background())
	if !card.CrossDiskMirrorReady || card.Score < 30 {
		t.Fatalf("expected mirror ready in scorecard: %+v", card)
	}
}

func TestEvolutionGovernanceHelpers(t *testing.T) {
	if got := parseDockerSize("256MiB"); got != 256<<20 {
		t.Fatalf("parseDockerSize(256MiB)=%d", got)
	}
	if got := parseDockerSize("1.5GiB"); got != int64(1.5*(1<<30)) {
		t.Fatalf("parseDockerSize(1.5GiB)=%d", got)
	}
	if rec := recommendMemoryLimitMiB(100 << 20); rec != 256 {
		t.Fatalf("expected floor 256 MiB, got %d", rec)
	}
	if rec := recommendMemoryLimitMiB(900 << 20); rec != 1792 && rec != 2048 {
		t.Fatalf("unexpected recommendation for 900 MiB: %d", rec)
	}
}

func TestEvolutionDeclarativeAuditSnapraidAndMigration(t *testing.T) {
	allowSameDiskMirrorForTest = true
	defer func() { allowSameDiskMirrorForTest = false }()

	dir := t.TempDir()
	// 1. Personal env file inspection must NEVER expose values.
	envFile := filepath.Join(dir, "personal.env")
	if err := os.WriteFile(envFile, []byte("# comment\nHD_SHARE_LISTEN=127.0.0.1:18081\nHD_APNS_KEY=SUPER_SECRET_VALUE\n"), 0600); err != nil {
		t.Fatal(err)
	}
	exists, _, keys, _ := inspectPersonalEnvFile(envFile)
	if !exists || len(keys) != 2 || keys[0] != "HD_APNS_KEY" || keys[1] != "HD_SHARE_LISTEN" {
		t.Fatalf("unexpected env inspect: exists=%v keys=%v", exists, keys)
	}

	// 2. SnapRAID parser + declarative snippet.
	conf := filepath.Join(dir, "snapraid.conf")
	if err := os.WriteFile(conf, []byte("parity /srv/parity/snapraid.parity\ncontent /var/lib/snapraid.content\ndata d1 /srv/storage\nexclude *.tmp\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfgd, parity, content, excludes, disks := parseSnapraidConf(conf)
	if !cfgd || len(parity) != 1 || len(content) != 1 || len(excludes) != 1 || disks["d1"] != "/srv/storage" {
		t.Fatalf("snapraid parse failed: %v %v %v %v %v", cfgd, parity, content, excludes, disks)
	}
	snippet := buildSnapraidNixSnippet([]string{"/srv/storage"})
	if !strings.Contains(snippet, "homestead.snapraid") || !strings.Contains(snippet, "/srv/storage") {
		t.Fatalf("unexpected snippet: %s", snippet)
	}

	// 3. Cross-disk migration preflight + verified SHA-256 copy + overwrite guard.
	dataDir := filepath.Join(dir, "hd-data")
	srcDir := filepath.Join(dir, "src-app")
	dstParent := filepath.Join(dir, "dst-disk")
	_ = os.MkdirAll(filepath.Join(srcDir, "sub"), 0700)
	_ = os.MkdirAll(dstParent, 0700)
	_ = os.WriteFile(filepath.Join(srcDir, "sub", "data.txt"), []byte("important-nas-payload"), 0600)

	srv, err := New(Config{Host: "127.0.0.1", Port: "8080", DataDir: dataDir, StacksDir: filepath.Join(dataDir, "stacks"), Demo: true, StartBackground: false}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Import DR rehearsal summary.
	drRaw := `{"at":"` + time.Now().UTC().Format(time.RFC3339) + `","result":0,"step":"完成","seconds":24,"version":"1.6.5","commit":"1952d26","isoOk":true}`
	if _, err := srv.importDRRehearsal(drRaw); err != nil {
		t.Fatalf("importDRRehearsal failed: %v", err)
	}
	audit := srv.declarativeAudit(context.Background(), envFile)
	if audit.LastDRRehearsal == nil || audit.LastDRRehearsal.Result != 0 || audit.ReadinessScore <= 0 {
		t.Fatalf("unexpected audit: %+v", audit)
	}

	plan, err := srv.migratePreflight(context.Background(), srcDir, dstParent)
	if err != nil {
		t.Fatalf("migratePreflight failed: %v", err)
	}
	if plan.Files != 1 || plan.Confirmation == "" {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	res, err := srv.migrateCopy(context.Background(), srcDir, dstParent, plan.Confirmation, false)
	if err != nil {
		t.Fatalf("migrateCopy failed: %v", err)
	}
	if !res.VerifiedHash || res.CopiedFiles != 1 {
		t.Fatalf("unexpected migrate result: %+v", res)
	}
	got, err := os.ReadFile(filepath.Join(res.DestPath, "sub", "data.txt"))
	if err != nil || string(got) != "important-nas-payload" {
		t.Fatalf("copied file mismatch: %q %v", string(got), err)
	}
	// Second copy to same dest must be rejected (no overwrite).
	if _, err := srv.migratePreflight(context.Background(), srcDir, dstParent); err == nil {
		t.Fatal("expected existing destination rejection")
	}
}
