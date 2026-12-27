package server

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecycleSafety(t *testing.T) {
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	bin := ".smb_recycle"
	if e = root.Mkdir(bin, 0700); e != nil {
		t.Fatal(e)
	}
	save := func(path string) recycleItem {
		f := filepath.Join(dir, bin, path)
		if e := os.WriteFile(f, []byte("old"), 0600); e != nil {
			t.Fatal(e)
		}
		old := time.Now().AddDate(-1, 0, 0)
		if e = os.Chtimes(f, old, old); e != nil {
			t.Fatal(e)
		}
		i, _ := os.Stat(f)
		return recycled(dir, path, i)
	}
	it := save("a")
	if time.Since(it.Deleted) > time.Minute {
		t.Fatal("used mtime as deletion time")
	}
	if e = os.WriteFile(dir+"/a", []byte("new"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = mutateRecycle(root, bin, it, "restore", ""); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(dir + "/a")
	c, _ := os.ReadFile(dir + "/a.restored-1")
	if string(b) != "new" || string(c) != "old" {
		t.Fatal("collision")
	}
	it = save("b")
	if e = root.Symlink("..", "outside"); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"../escape", "outside", "x/.smb_recycle"} {
		if mutateRecycle(root, bin, it, "restore", p) == nil {
			t.Fatal(p)
		}
	}
	stale := it
	stale.ID = "changed"
	if mutateRecycle(root, bin, stale, "purge", "") == nil {
		t.Fatal("purged stale item")
	}
	if e = mutateRecycle(root, bin, it, "restore", "folder"); e != nil {
		t.Fatal(e)
	}
	if e = mutateRecycle(root, bin, save("c"), "purge", ""); e != nil {
		t.Fatal(e)
	}
}
func TestStorageVerificationAndResources(t *testing.T) {
	s, e := New(Config{Host: "127.0.0.1", Port: "18080", DataDir: t.TempDir(), StacksDir: t.TempDir()}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	path := t.TempDir()
	m, e := s.fsDB.CreateMount("local", "sample", path, false)
	if e != nil {
		t.Fatal(e)
	}
	var files []candidate
	for _, name := range []string{"a", "b", "c", "d"} {
		files = append(files, candidate{m.ID, name})
		if name == "d" {
			e = os.Link(path+"/a", path+"/d")
		} else {
			v := "abc"
			if name == "c" {
				v = "def"
			}
			e = os.WriteFile(path+"/"+name, []byte(v), 0600)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	v, e := s.verifyCandidates(context.Background(), files)
	if e != nil {
		t.Fatal(e)
	}
	rows := v.([]verifiedFile)
	if rows[0].Group != rows[1].Group || rows[1].Group == rows[2].Group || rows[3].Group != 0 {
		t.Fatal(rows)
	}
	if _, e = s.verifyCandidates(context.Background(), append(files, candidate{m.ID, "../bad"})); e == nil {
		t.Fatal("traversal")
	}
	if e = os.Mkdir(path+"/empty", 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(path+"/.smb_recycle", 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path+"/.smb_recycle/recycled", []byte("12345"), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("HD_RECYCLE_DIR", ".smb_recycle")
	if _, e = s.fsDB.SQL.Exec("INSERT INTO volume_samples VALUES(?,?,?,?)", m.ID, time.Now().Unix()/86400-7, 1, "{}"); e != nil {
		t.Fatal(e)
	}
	report, e := s.storageInsights(httptest.NewRequest("GET", fmt.Sprintf("/?mountId=%d", m.ID), nil))
	if e != nil {
		t.Fatal(e)
	}
	data := report.(scanReport)
	if data.Trash != 5 || data.Links != 1 || data.Unique != 9 || len(data.Empty) != 1 || data.Days == nil {
		t.Fatalf("invalid report: %+v", data)
	}
	for _, p := range []string{"resources", "recycle", "verify", "docker-network", "insights", "disks", "stop", "sleep"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/host/nas/"+p, nil))
		if w.Code != 401 {
			t.Fatalf("%s %d", p, w.Code)
		}
	}
	if _, e = resourceSnapshot(httptest.NewRequest("POST", "/", strings.NewReader(`{"PID":1}`))); e == nil {
		t.Fatal("accepted init")
	}
	if _, e = resourceSnapshot(httptest.NewRequest("GET", "/", nil)); e != nil {
		t.Fatal(e)
	}
}
