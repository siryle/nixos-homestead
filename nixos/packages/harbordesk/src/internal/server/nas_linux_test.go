package server

import (
	"context"
	"fmt"
	"harbordesk/internal/syshelper"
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
	report, e := s.storageInsights(httptest.NewRecorder(), httptest.NewRequest("GET", fmt.Sprintf("/?mountId=%d", m.ID), nil))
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
	if _, e = resourceSnapshot(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(`{"PID":1}`))); e == nil {
		t.Fatal("accepted init")
	}
	if _, e = resourceSnapshot(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil)); e != nil {
		t.Fatal(e)
	}
}

func TestRecycleExternal(t *testing.T) {
	mp := os.Getenv("HD_TEST_MEDIA_DIR")
	if mp == "" {
		mp = t.TempDir()
	}
	dir, err := os.MkdirTemp(mp, "recycle-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	bin := ".smb_recycle"
	if err = root.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	name := "原文件.txt"
	if err = root.WriteFile(bin+"/"+name, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = root.WriteFile(name, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := root.Stat(bin + "/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err = mutateRecycle(root, bin, recycled(dir, name, info), "restore", ""); err != nil {
		t.Fatal(err)
	}
	a, _ := root.ReadFile(name)
	b, _ := root.ReadFile(name + ".restored-1")
	if string(a) != "new" || string(b) != "old" {
		t.Fatal("restore collision")
	}
	if _, err = root.Stat(bin + "/" + name); !os.IsNotExist(err) {
		t.Fatal("source left", err)
	}
}

func TestOfflineShareDoesNotHideOtherTrash(t *testing.T) {
	dir := t.TempDir()
	bin := ".smb_recycle"
	if err := os.Mkdir(filepath.Join(dir, bin), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, bin, "only"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	offline := "/mnt/hd-0123456789abcdef01234567/photos"
	shares := []syshelper.SMBShare{{Path: offline}, {Path: dir}}
	result, err := recycleShares(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), bin, shares)
	if err != nil {
		t.Fatal(err)
	}
	if items := result.([]recycleItem); len(items) != 1 || items[0].Path != "only" {
		t.Fatal(items)
	}
	body := fmt.Sprintf(`{"action":"restore","item":{"root":%q}}`, offline)
	if _, err = recycleShares(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)), bin, shares); err == nil || !strings.Contains(err.Error(), "离线") {
		t.Fatal(err)
	}
}
