package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigEncryptionFailClosedAndPerDBIsolation(t *testing.T) {
	// Ensure global default key is empty for this test.
	SetConfigKey(nil)

	if got, err := ProtectConfigJSON("{}"); err != nil || got != "{}" {
		t.Fatalf("empty object should pass through: (%q, %v)", got, err)
	}
	if _, err := ProtectConfigJSON(`{"cookie":"secret"}`); err == nil {
		t.Fatal("expected ProtectConfigJSON to fail closed without key")
	}
	if _, err := UnprotectConfigJSON("v1:AAAA"); err == nil {
		t.Fatal("expected UnprotectConfigJSON to fail closed without key")
	}

	// Per-DB keys must isolate two DB instances independently.
	db1, err := Open(filepath.Join(t.TempDir(), "db1.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db1.Close()
	db1.SetConfigKey([]byte("key-one-secret"))

	db2, err := Open(filepath.Join(t.TempDir(), "db2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	db2.SetConfigKey([]byte("key-two-secret"))

	m1, err := db1.CreateMountWithKind("cloud1", "cloud1", MountKind115, "115://cloud1/0", `{"cookie":"UID=1"}`, false)
	if err != nil {
		t.Fatalf("db1 CreateMountWithKind: %v", err)
	}
	if m1.Parse115Config().Cookie != "UID=1" {
		t.Fatalf("db1 decrypted mismatch: %q", m1.ConfigJSON)
	}

	// Raw column must be encrypted (v1:...), never plaintext.
	var stored string
	if err := db1.SQL.QueryRow(`SELECT config_json FROM mounts WHERE id = ?`, m1.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "v1:") || strings.Contains(stored, "UID=1") {
		t.Fatalf("expected encrypted config_json, got %q", stored)
	}

	// Decrypting with the wrong key must fail closed.
	if _, err := unprotectWithKey(stored, db2.effectiveConfigKey()); err == nil {
		t.Fatal("expected decryption with wrong key to fail closed")
	}
	if _, err := unprotectWithKey("v1:not-valid-base64!!!", db1.effectiveConfigKey()); err == nil {
		t.Fatal("expected corrupted base64 to fail closed")
	}
	if _, err := unprotectWithKey("v1:AA", db1.effectiveConfigKey()); err == nil {
		t.Fatal("expected truncated ciphertext to fail closed")
	}

	// db2 continues to work with its own key without interfering with db1.
	m2, err := db2.CreateMountWithKind("smb2", "smb2", MountKindSMB, "smb://host/share", `{"host":"nas","share":"data","password":"pw2"}`, false)
	if err != nil {
		t.Fatalf("db2 CreateMountWithKind: %v", err)
	}
	if m2.ParseSMBConfig().Password != "pw2" {
		t.Fatalf("db2 decrypted mismatch: %q", m2.ConfigJSON)
	}
}

func TestSQLiteURIEncodingAndIndexesAndRecentPrune(t *testing.T) {
	if got := encodeSQLiteURIPath(`/data/a?b#c%d.db`); got != `/data/a%3Fb%23c%25d.db` {
		t.Fatalf("encodeSQLiteURIPath = %q", got)
	}

	// Open a real file whose path contains '#' and '%'.
	specialPath := filepath.Join(t.TempDir(), "test#100%.db")
	db, err := Open(specialPath)
	if err != nil {
		t.Fatalf("Open special path failed: %v", err)
	}
	defer db.Close()

	// Verify indexes exist.
	for _, idxName := range []string{"idx_trash_items_mount_id", "idx_shares_user_id"} {
		var name string
		err := db.SQL.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, idxName).Scan(&name)
		if err != nil || name != idxName {
			t.Fatalf("missing index %s: %v", idxName, err)
		}
	}

	u, err := db.CreateUser("bob", "hash", "user")
	if err != nil {
		t.Fatal(err)
	}
	m, err := db.CreateMount("local", "local", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}

	// ToggleFavorite toggles cleanly in a transaction.
	on, err := db.ToggleFavorite(u.ID, m.ID, "a.txt")
	if err != nil || !on {
		t.Fatalf("first toggle: (%v, %v)", on, err)
	}
	off, err := db.ToggleFavorite(u.ID, m.ID, "a.txt")
	if err != nil || off {
		t.Fatalf("second toggle: (%v, %v)", off, err)
	}

	// RecordRecent prunes old rows per user (keeps maxRecentPerUser).
	for i := 0; i < maxRecentPerUser+25; i++ {
		db.RecordRecent(u.ID, m.ID, filepath.Join("dir", string(rune('a'+(i%26))), strings.Repeat("x", 1), formatInt(i)))
	}
	var count int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM recent_access WHERE user_id = ?`, u.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != maxRecentPerUser {
		t.Fatalf("recent_access count = %d, want %d", count, maxRecentPerUser)
	}
}

func formatInt(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
