package server

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	fsstore "harbordesk/internal/fileshelf/store"
)

func TestBackupTargetConfigBuildersAndSecurity(t *testing.T) {
	// 1. Restic S3 visual config builds canonical URL + env vars and never leaks secret in view().
	target, cfg, err := buildTargetFromConfig("restic", nil, &BackupTargetConfig{
		Type:        "s3",
		S3Provider:  "Cloudflare",
		S3Endpoint:  "https://acct.r2.cloudflarestorage.com/",
		S3Region:    "auto",
		S3Bucket:    "my-nas",
		S3Prefix:    "/restic/home/",
		S3AccessKey: "AKIA_TEST",
		S3SecretKey: "SECRET_S3_VALUE",
	}, false)
	if err != nil {
		t.Fatalf("s3 build failed: %v", err)
	}
	if target != "s3:https://acct.r2.cloudflarestorage.com/my-nas/restic/home" {
		t.Fatalf("unexpected s3 target: %q", target)
	}
	view := cfg.view()
	rawView, _ := json.Marshal(view)
	if strings.Contains(string(rawView), "SECRET_S3_VALUE") || !view.HasS3SecretKey {
		t.Fatalf("view leaked secret or missing flag: %s", rawView)
	}
	// Editing without re-entering secret keeps previous secret.
	_, kept, err := buildTargetFromConfig("restic", cfg, &BackupTargetConfig{
		Type:        "s3",
		S3Provider:  "Cloudflare",
		S3Endpoint:  "https://acct.r2.cloudflarestorage.com",
		S3Region:    "auto",
		S3Bucket:    "my-nas",
		S3Prefix:    "restic/home",
		S3AccessKey: "AKIA_TEST",
		S3SecretKey: "",
	}, false)
	if err != nil || kept.S3SecretKey != "SECRET_S3_VALUE" {
		t.Fatalf("expected secret preserved on edit, err=%v got=%+v", err, kept)
	}

	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.dataDir = t.TempDir()
	mgr.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	env, extra, cleanup, err := mgr.buildResticEnvAndArgs(context.Background(), DataBackupJobStored{
		Kind:           "restic",
		Target:         target,
		TargetConfig:   cfg,
		ResticPassword: "repo-pw",
	})
	defer cleanup()
	if err != nil {
		t.Fatalf("buildResticEnvAndArgs s3 failed: %v", err)
	}
	if len(extra) != 0 {
		t.Fatalf("unexpected extra args for s3: %v", extra)
	}
	if !slices.Contains(env, "AWS_ACCESS_KEY_ID=AKIA_TEST") || !slices.Contains(env, "AWS_SECRET_ACCESS_KEY=SECRET_S3_VALUE") || !slices.Contains(env, "AWS_DEFAULT_REGION=auto") {
		t.Fatalf("missing AWS env vars: %v", env)
	}

	// 2. Restic REST Server uses env vars instead of embedding password in URL.
	restTarget, restCfg, err := buildTargetFromConfig("restic", nil, &BackupTargetConfig{
		Type:         "rest",
		RESTURL:      "https://backup.example.com:8000/nas/",
		RESTUsername: "alice",
		RESTPassword: "rest-secret-password",
	}, false)
	if err != nil {
		t.Fatalf("rest build failed: %v", err)
	}
	if restTarget != "rest:https://backup.example.com:8000/nas/" || strings.Contains(restTarget, "rest-secret-password") {
		t.Fatalf("unexpected rest target: %q", restTarget)
	}
	renv, _, rcleanup, err := mgr.buildResticEnvAndArgs(context.Background(), DataBackupJobStored{
		Kind:           "restic",
		Target:         restTarget,
		TargetConfig:   restCfg,
		ResticPassword: "pw",
	})
	defer rcleanup()
	if err != nil || !slices.Contains(renv, "RESTIC_REST_USERNAME=alice") || !slices.Contains(renv, "RESTIC_REST_PASSWORD=rest-secret-password") {
		t.Fatalf("unexpected rest env: err=%v env=%v", err, renv)
	}

	// 3. Restic SFTP rejects password-only, accepts SSH key and injects -o sftp.args.
	if _, _, err := buildTargetFromConfig("restic", nil, &BackupTargetConfig{
		Type:         "sftp",
		SFTPHost:     "nas.local",
		SFTPUser:     "bak",
		SFTPPath:     "/srv/bak",
		SFTPPassword: "pw",
	}, false); err == nil {
		t.Fatal("expected restic sftp password-only rejected")
	}
	sftpTarget, sftpCfg, err := buildTargetFromConfig("restic", nil, &BackupTargetConfig{
		Type:        "sftp",
		SFTPHost:    "nas.local",
		SFTPPort:    2222,
		SFTPUser:    "bak",
		SFTPPath:    "/srv/bak",
		SFTPKeyPath: "/root/.ssh/id_ed25519",
	}, false)
	if err != nil {
		t.Fatalf("sftp key build failed: %v", err)
	}
	if sftpTarget != "sftp://bak@nas.local:2222//srv/bak" {
		t.Fatalf("unexpected sftp target: %q", sftpTarget)
	}
	_, sftpExtra, scleanup, err := mgr.buildResticEnvAndArgs(context.Background(), DataBackupJobStored{
		Kind:           "restic",
		Target:         sftpTarget,
		TargetConfig:   sftpCfg,
		ResticPassword: "pw",
	})
	defer scleanup()
	if err != nil || len(sftpExtra) != 2 || sftpExtra[0] != "-o" || !strings.Contains(sftpExtra[1], "/root/.ssh/id_ed25519") {
		t.Fatalf("unexpected sftp extra args: err=%v extra=%v", err, sftpExtra)
	}

	// 4. Rclone visual WebDAV builder calls rclone obscure and synthesizes valid INI.
	var obscureCalled bool
	mgr.runCmd = func(_ context.Context, name string, args []string, _ []string) (string, error) {
		if name == "rclone" && len(args) == 2 && args[0] == "obscure" && args[1] == "dav-plain-pw" {
			obscureCalled = true
			return "OBSCURED_TOKEN", nil
		}
		return "", os.ErrInvalid
	}
	rcTarget, rcCfg, err := buildTargetFromConfig("restic", nil, &BackupTargetConfig{
		Type:           "rclone",
		RcloneRemote:   "alist",
		RcloneBackend:  "webdav",
		RclonePath:     "backup/repo",
		WebDAVURL:      "https://dav.example.com/dav",
		WebDAVVendor:   "other",
		WebDAVUser:     "sean",
		WebDAVPassword: "dav-plain-pw",
	}, false)
	if err != nil {
		t.Fatalf("rclone webdav build failed: %v", err)
	}
	if rcTarget != "rclone:alist:backup/repo" {
		t.Fatalf("unexpected rclone webdav target: %q", rcTarget)
	}
	conf, err := mgr.buildEffectiveRcloneConfig(context.Background(), DataBackupJobStored{
		Kind:         "restic",
		Target:       rcTarget,
		TargetConfig: rcCfg,
	})
	if err != nil || !obscureCalled || !strings.Contains(conf, "pass = OBSCURED_TOKEN") || strings.Contains(conf, "dav-plain-pw") {
		t.Fatalf("unexpected generated webdav conf: err=%v obscure=%v conf=%q", err, obscureCalled, conf)
	}
	if err := validateRcloneConfig(conf, mgr.dataDir); err != nil {
		t.Fatalf("generated rclone conf rejected: %v", err)
	}

	// 5. Reject INI/newline injection and embedded credentials in URLs.
	for _, bad := range []*BackupTargetConfig{
		{Type: "s3", S3Bucket: "b", S3AccessKey: "ak\ntype=local", S3SecretKey: "sk"},
		{Type: "rest", RESTURL: "https://user:pass@backup.example.com/repo"},
		{Type: "rclone", RcloneRemote: "bad remote", RcloneBackend: "custom", RclonePath: "x"},
		{Type: "rclone", RcloneRemote: "ok", RcloneBackend: "webdav", RclonePath: "x", WebDAVURL: "https://u:p@dav.example.com", WebDAVUser: "u", WebDAVPassword: "p"},
	} {
		if _, _, err := buildTargetFromConfig("restic", nil, bad, false); err == nil {
			t.Errorf("expected error for %+v", bad)
		}
	}

	// 6. Secrets are scrubbed from output logs.
	scrubbed := scrubJobOutput("failed with SECRET_S3_VALUE and rest-secret-password", DataBackupJobStored{
		TargetConfig: &BackupTargetConfig{S3SecretKey: "SECRET_S3_VALUE", RESTPassword: "rest-secret-password"},
	})
	if strings.Contains(scrubbed, "SECRET_S3_VALUE") || strings.Contains(scrubbed, "rest-secret-password") {
		t.Fatalf("expected target secrets scrubbed, got %q", scrubbed)
	}
}

func TestBackupTargetConfigEncryptsSecretsAtRest(t *testing.T) {
	fsstore.SetConfigKey([]byte("test-backup-target-secret-key-0123456789"))
	orig := &BackupTargetConfig{
		Type:           "s3",
		S3Bucket:       "vault",
		S3AccessKey:    "ak",
		S3SecretKey:    "top-secret-s3",
		RESTPassword:   "top-secret-rest",
		SFTPPassword:   "top-secret-sftp",
		WebDAVPassword: "top-secret-dav",
	}
	enc, err := protectBackupTargetConfig(orig)
	if err != nil {
		t.Fatalf("protectBackupTargetConfig failed: %v", err)
	}
	if strings.Contains(enc.S3SecretKey, "top-secret") || strings.Contains(enc.RESTPassword, "top-secret") {
		t.Fatal("expected secrets encrypted at rest")
	}
	if derr := unprotectBackupTargetConfig(enc); derr != "" {
		t.Fatalf("unprotectBackupTargetConfig failed: %s", derr)
	}
	if enc.S3SecretKey != "top-secret-s3" || enc.RESTPassword != "top-secret-rest" || enc.SFTPPassword != "top-secret-sftp" || enc.WebDAVPassword != "top-secret-dav" {
		t.Fatalf("round-trip mismatch: %+v", enc)
	}
}
