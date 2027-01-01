package syshelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMediaPropagation(t *testing.T) {
	base := "10 1 8:4 / /mnt/hd-test rw shared:42 - ext4 /dev/sda4 rw"
	group := mediaPeerGroup(base, "8:4", "/mnt/hd-test")
	if group != "42" {
		t.Fatal(group)
	}
	slave := strings.Replace(base, "shared:42", "shared:81 master:42", 1)
	if mediaReference(slave+"\n"+strings.Replace(slave, "shared:81", "shared:82", 1), "8:4", "/mnt/hd-test", group, false) {
		t.Fatal("systemd propagation blocked eject")
	}
	for _, other := range []string{
		strings.Replace(base, "shared:42 ", "", 1),
		strings.Replace(slave, "master:42", "master:420", 1),
		strings.Replace(slave, " / ", " /docs ", 1),
		strings.Replace(slave, "/mnt/hd-test", "/data", 1),
		slave + "\n" + strings.Replace(base, "shared:42 ", "", 1),
	} {
		if !mediaReference(other, "8:4", "/mnt/hd-test", group, false) {
			t.Fatal(other)
		}
	}
}
func TestExistingVolumeOptions(t *testing.T) {
	for _, fs := range []string{"ntfs", "vfat", "exfat", "xfs", "ext2", "ext3", "ext4", "btrfs", "hfsplus", "udf", "iso9660"} {
		v := MediaVolume{FS: fs}
		opts, err := mediaOptions(v, "root")
		if err != nil || !strings.Contains(opts, "nodev,nosuid,noexec,noatime,ro") || strings.Contains(opts, "force") {
			t.Errorf("%s: %q %v", fs, opts, err)
		}
		if fs == "ntfs" && (!strings.Contains(opts, "windows_names") || !strings.Contains(opts, "uid=")) {
			t.Error(opts)
		}
		v.Writable = true
		_, err = mediaOptions(v, "root")
		if (err != nil) != (fs == "hfsplus" || fs == "udf" || fs == "iso9660") {
			t.Errorf("unexpected write policy: %s %v", fs, err)
		}
	}
	for _, v := range []MediaVolume{{FS: "crypto_LUKS"}, {FS: "ntfs,force"}, {FS: "ext4", ReadOnly: true, Writable: true}} {
		if _, err := mediaOptions(v, "root"); err == nil {
			t.Error("unsafe mount", v)
		}
	}
	if safeMountFlags("rw,nosuid,nodev", "rw") || safeMountFlags("rw,nosuid,noexec,nodev", "ro") {
		t.Fatal("unsafe mount flags")
	}
	if fs, _ := mediaDriver("ntfs"); fs != "ntfs3" {
		t.Fatal(fs)
	}
}

func TestBlankDiskAndMediaGuards(t *testing.T) {
	for _, d := range []lsblkNode{{Size: 4096, FSType: "exfat"}, {Size: 4096, PTType: "gpt"}, {Size: 4096, Children: []lsblkNode{{Type: "part"}}}, {Size: 4096, ReadOnly: true}, {Size: 4096, MountPoints: []string{"/mnt/data"}}} {
		if blankDisk(d) {
			t.Errorf("unsafe initialization %#v", d)
		}
	}
	if !blankDisk(lsblkNode{Size: 4096}) {
		t.Fatal("blank disk rejected")
	}
	for _, ext := range []bool{false, true} {
		mp := volumePath(mediaID("uuid", "serial"), ext)
		if ValidateMountPoint(mp) == nil {
			t.Fatal("reserved path allowed")
		}
		if _, e := ValidateMergerFSBranches([]string{mp, "/srv/pools/other"}, "/srv/pools/all"); e == nil {
			t.Fatal("removable branch")
		}
		conf, e := RenderSMBConf(SMBConfig{Global: SMBGlobal{Workgroup: "WORKGROUP", Interfaces: []string{"eth0"}}, Shares: []SMBShare{{Name: "movies", Path: mp, ValidUsers: []string{"admin"}}}})
		if e != nil || !strings.Contains(conf, "mountpoint -q "+mp+"\npreexec close = yes") {
			t.Fatalf("SMB guard %v %s", e, conf)
		}
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "link")
	if err := os.Symlink(dir, p); err != nil {
		t.Fatal(err)
	}
	if prepareVolumeDir(p) == nil || prepareVolumeDir(dir) == nil {
		t.Fatal("unsafe target accepted")
	}
}
