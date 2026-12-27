//go:build linux

package syshelper

import (
	"os"
	"path/filepath"
	"testing"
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

func TestValidateBlockChildrenForInitRecursive(t *testing.T) {
	mountedNested := []lsblkNode{
		{
			Name: "sda1",
			Path: "/dev/sda1",
			Type: "part",
			Children: []lsblkNode{
				{
					Name:        "dm-0",
					Path:        "/dev/mapper/data",
					Type:        "part",
					MountPoints: []string{"/srv/data"},
				},
			},
		},
	}
	if err := validateBlockChildrenForInit(mountedNested); err == nil {
		t.Fatal("expected nested mounted child rejected")
	}

	for _, typ := range []string{"lvm", "crypt", "raid1"} {
		nodes := []lsblkNode{
			{
				Name: "sda1",
				Path: "/dev/sda1",
				Type: "part",
				Children: []lsblkNode{
					{Name: "child", Path: "/dev/mapper/child", Type: typ},
				},
			},
		}
		if err := validateBlockChildrenForInit(nodes); err == nil {
			t.Errorf("expected nested child type %q rejected", typ)
		}
	}

	clean := []lsblkNode{
		{Name: "sda1", Path: "/dev/sda1", Type: "part", MountPoints: []string{""}},
	}
	if err := validateBlockChildrenForInit(clean); err != nil {
		t.Fatalf("unexpected error for clean unmounted partition: %v", err)
	}
}
