//go:build linux

package syshelper

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestActiveMountsReturnsErrorWhenFindmntFails(t *testing.T) {
	binDir := t.TempDir()
	findmnt := filepath.Join(binDir, "findmnt")
	if err := os.WriteFile(findmnt, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	s := &Service{cfg: Config{StateDir: t.TempDir()}}
	if _, err := s.activeMounts(); err == nil {
		t.Fatal("expected activeMounts() to return an error when findmnt fails")
	}
}

func TestInitIdentityAndPoolGuard(t *testing.T) {
	d := lsblkNode{Path: "/dev/sdd", Serial: "A", Size: 123}
	original := diskInstance(d, "1")
	if diskInstance(d, "2") == original || diskInstance(d, "") != "" {
		t.Fatal("device generation not checked")
	}
	d.Size++
	if diskInstance(d, "1") == original {
		t.Fatal("size not checked")
	}
	d.Size--
	d.Serial = "B"
	if diskInstance(d, "1") == original {
		t.Fatal("serial not checked")
	}
	for _, typ := range []string{"part", "lvm", "crypt", "raid1"} {
		if blankDisk(lsblkNode{Size: 4096, Children: []lsblkNode{{Type: typ}}}) {
			t.Fatal(typ)
		}
	}
	mounts := []ManagedMount{{MountPoint: "/srv/pools/a", DeviceUUID: "A"}}
	for _, tc := range []struct {
		br, mp, id, record string
		ok                 bool
	}{
		{"/srv/pools/a/videos", "/srv/pools/a", "A", "", true},
		{"/srv/pools/a", "/", "system", "", false},
		{"/srv/pools/a", "/srv/pools", "other", "", false},
		{"/srv/pools/a", "/srv/pools/a", "B", "", false},
		{"/srv/storage/music", "/srv/storage", "primary", "", true},
		{"/srv/storage/music", "/srv/storage", "other", "", false},
		{"/mnt/other", "/mnt/other", "C", "B", false},
	} {
		if (checkBranch(tc.br, tc.mp, tc.id, tc.record, mounts, "primary") == nil) != tc.ok {
			t.Errorf("%+v", tc)
		}
	}
}

func TestMediaRetries(t *testing.T) {
	s := Service{}
	v := []MediaVolume{{Instance: "i", Auto: true, CanTrust: true}}
	n := 0
	scan := func(err error) {
		s.autoMount(t.Context(), v, false, func(context.Context, MediaVolume) error { n++; return err })
	}
	scan(errMediaPending)
	scan(nil)
	if !v[0].Mounted || n != 2 {
		t.Fatal("temporary failure not retried")
	}
	v[0].Mounted = false
	scan(nil)
	if n != 2 {
		t.Fatal("manual unmount was lost")
	}
	v[0].Instance = "j"
	for range 6 {
		scan(context.DeadlineExceeded)
	}
	if n != 2+maxMediaAttempts {
		t.Fatal(n)
	}
	v[0].Instance = "k"
	scan(errors.New("unsafe filesystem"))
	scan(nil)
	if n != 3+maxMediaAttempts {
		t.Fatal("retried permanent error")
	}
}

func TestExternalUSBAutoMountAndNTFSFallback(t *testing.T) {
	s := Service{}
	// External USB volume without CanTrust or explicit Auto still auto-mounts on boot and hotplug.
	v := []MediaVolume{{ID: "abcdef012345", Instance: "usb-1", External: true, FS: "exfat", Writable: true}}
	calls := 0
	s.autoMount(t.Context(), v, true, func(_ context.Context, vol MediaVolume) error {
		calls++
		if !vol.Writable {
			t.Fatal("expected rw mount for exfat")
		}
		return nil
	})
	if !v[0].Mounted || calls != 1 {
		t.Fatalf("expected external USB auto-mount on boot, mounted=%v calls=%d", v[0].Mounted, calls)
	}
	// After manual eject/unmount (Mounted=false with same Instance), stay suppressed until replug.
	v[0].Mounted = false
	s.autoMount(t.Context(), v, false, func(context.Context, MediaVolume) error {
		calls++
		return nil
	})
	if v[0].Mounted || calls != 1 {
		t.Fatalf("expected manual eject suppression to hold, mounted=%v calls=%d", v[0].Mounted, calls)
	}
	// Replug changes Instance -> auto-mounts again; dirty NTFS falls back to read-only.
	ntfsVol := []MediaVolume{{ID: "ntfs00001111", Instance: "usb-2", External: true, FS: "ntfs", Writable: true}}
	ntfsCalls := 0
	s.autoMount(t.Context(), ntfsVol, false, func(_ context.Context, vol MediaVolume) error {
		ntfsCalls++
		if vol.Writable {
			return errors.New("ntfs dirty")
		}
		return nil
	})
	if !ntfsVol[0].Mounted || ntfsVol[0].Writable || ntfsCalls != 2 || ntfsVol[0].Warning == "" {
		t.Fatalf("expected NTFS RO fallback, got %+v calls=%d", ntfsVol[0], ntfsCalls)
	}
	if name := defaultMediaName(MediaVolume{ID: "abcdef012345", Label: " My/USB ", External: true}); name != "My-USB" {
		t.Fatalf("unexpected defaultMediaName: %q", name)
	}
}

func TestEnsureNTFSWritableRepairAndHibernationGuard(t *testing.T) {
	// 1. Clean NTFS passes immediately without calling ntfsfix.
	var calls []string
	err := ensureNTFSWritable(t.Context(), "/dev/sdb1", func(_ context.Context, _ time.Duration, name string, args ...string) ([]byte, error) {
		calls = append(calls, name)
		return nil, nil
	})
	if err != nil || len(calls) != 1 || calls[0] != "ntfs-3g.probe" {
		t.Fatalf("expected clean probe only, err=%v calls=%v", err, calls)
	}

	// 2. Dirty NTFS (exit 15) triggers ntfsfix -d then re-probes and succeeds for rw mount.
	calls = nil
	probeCount := 0
	exit15 := makeExitError(t, 15)
	err = ensureNTFSWritable(t.Context(), "/dev/sdb1", func(_ context.Context, _ time.Duration, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "ntfs-3g.probe" {
			probeCount++
			if probeCount == 1 {
				return []byte("The disk contains an unclean file system"), &toolError{msg: "ntfs-3g.probe 失败: unclean", err: exit15}
			}
			return nil, nil
		}
		return []byte("NTFS partition was processed successfully"), nil
	})
	if err != nil || len(calls) != 3 || calls[1] != "ntfsfix -d /dev/sdb1" {
		t.Fatalf("expected ntfsfix -d repair and rw pass, err=%v calls=%v", err, calls)
	}

	// 3. Windows hibernated NTFS (exit 14) NEVER runs ntfsfix and returns clear hibernation error.
	calls = nil
	exit14 := makeExitError(t, 14)
	err = ensureNTFSWritable(t.Context(), "/dev/sdb1", func(_ context.Context, _ time.Duration, name string, args ...string) ([]byte, error) {
		calls = append(calls, name)
		return []byte("Windows is hibernated, refused to mount"), &toolError{msg: "ntfs-3g.probe 失败: hibernated", err: exit14}
	})
	if err == nil || !strings.Contains(err.Error(), "休眠") || len(calls) != 1 {
		t.Fatalf("expected hibernation guard without ntfsfix, err=%v calls=%v", err, calls)
	}
}
