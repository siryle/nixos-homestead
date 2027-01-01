package syshelper

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Only run from tests/media-vm.sh. Refuse any device outside dummy_hcd,
// even if its model, serial, size and current /dev name all match.
func TestVirtualUSB(t *testing.T) {
	dir := os.Getenv("HD_USB_FIXTURE")
	if dir == "" {
		t.Skip("requires isolated Linux VM")
	}
	ctx := t.Context()
	s, err := NewService(Config{StateDir: dir + "/state", SocketGroup: "root"})
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := s.listBlockDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var disk lsblkNode
	for _, d := range nodes {
		sys, _ := filepath.EvalSymlinks("/sys/class/block/" + d.Name)
		if d.Serial == "484454455354" && d.Size == 512<<20 && d.Transport == "usb" && strings.HasPrefix(sys, "/sys/devices/platform/dummy_hcd.") {
			if disk.Path != "" {
				t.Fatal("multiple test drives")
			}
			disk = d
		}
	}
	if disk.Path == "" {
		t.Fatal("missing simulated USB disk")
	}
	phase := os.Getenv("HD_USB_PHASE")
	if phase == "preview" || phase == "replace" {
		if !blankDisk(disk) {
			t.Fatal("expected blank fixture")
		}
		mp := "/mnt/hdtest-" + filepath.Base(dir)
		req := DiskInitRequest{Device: disk.Path, MountPoint: mp, FSType: "ext4", DryRun: true}
		plan, e := s.diskInit(ctx, req)
		if e != nil {
			t.Fatal(e)
		}
		id := plan.(DiskInitPlan).Instance
		if phase == "preview" {
			if e = os.WriteFile(dir+"/previous", []byte(id), 0600); e != nil {
				t.Fatal(e)
			}
			return
		}
		req.DryRun = false
		req.ConfirmName = disk.Path
		req.Instance = sysValue(dir + "/previous")
		if req.Instance == "" || req.Instance == id {
			t.Fatal("expected a new generation")
		}
		if _, e = s.diskInit(ctx, req); e == nil || !strings.Contains(e.Error(), "磁盘已变化") {
			t.Fatalf("stale request: %v", e)
		}
		if e = os.Mkdir(mp, 0700); e != nil {
			t.Fatal(e)
		}
		defer os.Remove(mp)
		req.Instance = id
		if _, e = s.diskInit(ctx, req); e != nil {
			t.Fatal(e)
		}
		defer func() {
			if s.isTargetMounted(mp) {
				_ = s.umountFS(context.Background(), mp)
			}
		}()
		ids, e := s.branchUUIDs(ctx, []string{mp}, nil)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.umountFS(ctx, mp); e != nil {
			t.Fatal(e)
		}
		pool := MergerFSPool{Name: filepath.Base(mp), MountPoint: mp + "-pool", Branches: []string{mp, mp + "-other"}, BranchUUIDs: ids}
		if e = s.mountMergerFS(ctx, pool); e == nil || !strings.Contains(e.Error(), "未挂载在预期数据盘上") {
			t.Fatalf("missing disk did not block pool startup: %v", e)
		}
		return
	}
	policy := dir + "/policies.json"
	call := func(req MediaRequest) MediaVolume {
		t.Helper()
		list, e := s.mediaAt(ctx, req, policy)
		if e != nil {
			t.Fatal(e)
		}
		for _, v := range list {
			if v.Device == disk.Path {
				return v
			}
		}
		t.Fatal("fixture not found")
		return MediaVolume{}
	}
	v := call(MediaRequest{Action: "list"})
	if !v.External || v.Reason != "" || v.Mounted || v.FS != phase {
		t.Fatalf("unexpected volume %+v", v)
	}
	if _, e := os.Lstat(v.MountPoint); !os.IsNotExist(e) {
		t.Fatal("mount directory already in use")
	}
	defer func() {
		if s.isTargetMounted(v.MountPoint) {
			_ = s.umountFS(context.Background(), v.MountPoint)
		}
		os.Remove(v.MountPoint)
	}()
	req := MediaRequest{ID: v.ID, Instance: v.Instance, Name: "测试", Action: "mount", Writable: true, Auto: true}
	// New USB volumes are auto-eligible too. Only the second attachment
	// of the same fixture should already contain the file written below.
	if os.Getenv("HD_USB_RECONNECT") == "1" {
		if !v.Auto || v.Name != "测试" {
			t.Fatal("reconnect lost saved policy")
		}
		v = call(MediaRequest{Action: "scan"})
		if b, e := os.ReadFile(v.MountPoint + "/中文.txt"); e != nil || string(b) != "ok" {
			t.Fatal("reconnect", e)
		}
	} else {
		ro := req
		ro.Writable = false
		ro.Auto = false
		v = call(ro)
		if e := os.WriteFile(v.MountPoint+"/readonly", nil, 0600); e == nil {
			t.Fatal("readonly write succeeded")
		}
		v = call(MediaRequest{Action: "unmount", ID: v.ID, Instance: v.Instance})
		v = call(req)
	}
	if !v.Mounted || !v.Writable {
		t.Fatalf("not writable: %+v", v)
	}
	if err := os.WriteFile(v.MountPoint+"/中文.txt", []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ bin, name string }{{"api", "TestSharePolicyAndUploadIsolation"}, {"server", "TestRecycleExternal"}} {
		cmd := exec.CommandContext(ctx, os.Getenv("HD_TEST_BIN")+"/"+test.bin, "-test.run", "^"+test.name+"$", "-test.v")
		cmd.Env = append(os.Environ(), "HD_TEST_MEDIA_DIR="+v.MountPoint)
		if out, e := cmd.CombinedOutput(); e != nil || !strings.Contains(string(out), "--- PASS:") {
			t.Fatalf("%s: %s %v", test.name, out, e)
		}
	}
	eject := MediaRequest{Action: "eject", ID: v.ID, Instance: v.Instance}
	file, e := os.Open(v.MountPoint + "/中文.txt")
	if e != nil {
		t.Fatal(e)
	}
	_, busy := s.mediaAt(ctx, eject, policy)
	file.Close()
	if busy == nil {
		t.Fatal("open file did not block eject")
	}
	if phase == "exfat" {
		out, e := exec.CommandContext(ctx, "losetup", "--find", "--show", "--read-only", dir+"/clone.img").Output()
		if e != nil {
			t.Fatal(e)
		}
		loop := strings.TrimSpace(string(out))
		defer exec.Command("losetup", "-d", loop).Run()
		if e = exec.CommandContext(ctx, "udevadm", "settle").Run(); e != nil {
			t.Fatal(e)
		}
		v = call(MediaRequest{Action: "list"})
		if v.Warning == "" || v.Reason != "" {
			t.Fatalf("clone prevented removal %+v", v)
		}
	}
	v = call(eject)
	if v.Mounted || call(MediaRequest{Action: "scan"}).Mounted {
		t.Fatal("eject not respected")
	}
	fmt.Println("verified", phase, "read/write, collection, restore, busy guard, eject")
}
