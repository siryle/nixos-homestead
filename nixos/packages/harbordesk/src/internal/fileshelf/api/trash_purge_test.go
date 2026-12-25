package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/go-chi/chi/v5"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/store"
)

func TestPurgeTrashItemSplitsReadOnlyAndRBACErrors(t *testing.T) {
	tmp := t.TempDir()
	db, err := store.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	admin, err := db.CreateUser("admin", "hash", "admin")
	if err != nil {
		t.Fatal(err)
	}
	user, err := db.CreateUser("bob", "hash", "user")
	if err != nil {
		t.Fatal(err)
	}
	roMount, err := db.CreateMount("ro", "ro", filepath.Join(tmp, "ro"), true)
	if err != nil {
		t.Fatal(err)
	}
	rwMount, err := db.CreateMount("rw", "rw", filepath.Join(tmp, "rw"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetPermission(user.ID, rwMount.ID, "secret", auth.LevelRO); err != nil {
		t.Fatal(err)
	}

	roItem, err := db.AddTrashItem(&store.TrashItem{
		MountID:      roMount.ID,
		OriginalPath: "a.txt",
		TrashRelPath: "uuid-ro",
		Name:         "a.txt",
		DeletedBy:    admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	rbacItem, err := db.AddTrashItem(&store.TrashItem{
		MountID:      rwMount.ID,
		OriginalPath: "secret/b.txt",
		TrashRelPath: "uuid-secret",
		Name:         "b.txt",
		DeletedBy:    user.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	authSvc := auth.New(db, []byte("test-secret"))
	srv := &Server{DB: db, Auth: authSvc}

	doPurge := func(u *store.User, itemID int64) (int, string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodDelete, "/api/trash/"+strconv.FormatInt(itemID, 10), nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", strconv.FormatInt(itemID, 10))
		ctx := context.WithValue(r.Context(), chi.RouteCtxKey, rctx)
		ctx = context.WithValue(ctx, ctxUserKey, u)
		ctx = context.WithValue(ctx, ctxAccessKey, authSvc.AccessFor(u))
		w := httptest.NewRecorder()
		srv.handlePurgeTrashItem(w, r.WithContext(ctx))
		var body struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body.Error
	}

	if code, msg := doPurge(admin, roItem.ID); code != http.StatusForbidden || msg != "挂载卷为只读，无法清理回收站" {
		t.Fatalf("read-only mount got (%d, %q), want (403, 挂载卷为只读，无法清理回收站)", code, msg)
	}
	if code, msg := doPurge(user, rbacItem.ID); code != http.StatusForbidden || msg != "无权清理该记录" {
		t.Fatalf("rbac denial got (%d, %q), want (403, 无权清理该记录)", code, msg)
	}
}
