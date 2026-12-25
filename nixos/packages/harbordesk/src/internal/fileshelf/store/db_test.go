package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestOpenFileDBSplitsReadWritePoolsAndCRUD(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	if db.ReadSQL == nil || db.ReadSQL == db.SQL {
		t.Fatalf("expected separate ReadSQL pool for file-backed DB")
	}

	u, err := db.CreateUser("alice", "hash", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	// Reader pool must immediately see committed WAL writes.
	got, err := db.GetUserByID(u.ID)
	if err != nil || got == nil || got.Username != "alice" {
		t.Fatalf("GetUserByID via reader pool: %+v %v", got, err)
	}

	if err := db.UpdateUserPassword(u.ID, "newhash"); err != nil {
		t.Fatalf("UpdateUserPassword: %v", err)
	}
	got, err = db.GetUserByID(u.ID)
	if err != nil || got == nil || got.TokenVersion != u.TokenVersion+1 {
		t.Fatalf("expected token_version increment on reader pool: %+v %v", got, err)
	}

	// Revocation check
	if err := db.RevokeSession("tokhash", time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	revoked, err := db.SessionRevoked("tokhash")
	if err != nil || !revoked {
		t.Fatalf("expected session revoked: %v %v", revoked, err)
	}

	// Mounts + Favorites
	m, err := db.CreateMount("media", "media", "/srv/media", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ToggleFavorite(u.ID, m.ID, "movies/a.mp4"); err != nil {
		t.Fatal(err)
	}
	favs, err := db.ListFavorites(u.ID)
	if err != nil || len(favs) != 1 {
		t.Fatalf("ListFavorites: %+v %v", favs, err)
	}
}

func TestOpenMemoryDBReusesSinglePool(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open memory: %v", err)
	}
	defer db.Close()
	if db.ReadSQL != db.SQL {
		t.Fatal("in-memory DB must reuse single connection pool")
	}
}
