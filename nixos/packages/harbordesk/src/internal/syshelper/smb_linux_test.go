//go:build linux

package syshelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInjectSMBRecycleConfig(t *testing.T) {
	cfg := SMBConfig{
		Global: SMBGlobal{
			Workgroup:  "WORKGROUP",
			Interfaces: []string{"eno1"},
		},
		Shares: []SMBShare{
			{
				Name:       "data",
				Path:       "/srv/storage/data",
				Browseable: true,
				ValidUsers: []string{"sean"},
			},
			{
				Name:       "media",
				Path:       "/srv/storage/media",
				Browseable: true,
				ReadOnly:   true,
				ValidUsers: []string{"sean"},
			},
		},
	}
	rendered, err := RenderSMBConf(cfg)
	if err != nil {
		t.Fatalf("RenderSMBConf failed: %v", err)
	}
	got := injectSMBRecycleConfig(rendered, defaultSMBRecycleDir)
	for _, must := range []string{
		"vfs objects = recycle",
		"recycle:repository = .smb_recycle",
		"recycle:keeptree = yes",
		"recycle:versions = yes",
		"recycle:touch = yes",
		"recycle:exclude = *.tmp,*.temp,*.part,*.crdownload,~*",
		"recycle:exclude_dir = .smb_recycle,.fileshelf_trash",
	} {
		if count := strings.Count(got, must); count != 2 {
			t.Errorf("expected %q twice (once per share), got %d:\n%s", must, count, got)
		}
	}
	// Ensure [global] does not receive recycle options.
	globalPart, _, _ := strings.Cut(got, "[data]")
	if strings.Contains(globalPart, "vfs objects = recycle") {
		t.Errorf("did not expect vfs objects in [global]:\n%s", globalPart)
	}
	// Existing custom vfs objects must not be overwritten or duplicated.
	custom := "[global]\nworkgroup = WORKGROUP\n\n[custom]\npath = /srv/storage/custom\nvfs objects = streams_xattr\n"
	gotCustom := injectSMBRecycleConfig(custom, defaultSMBRecycleDir)
	if strings.Contains(gotCustom, "vfs objects = recycle") {
		t.Errorf("expected custom vfs objects preserved:\n%s", gotCustom)
	}
}

func TestActiveSMBConfPathFallback(t *testing.T) {
	stateDir := t.TempDir()
	netDir := t.TempDir()
	fallbackDir := t.TempDir()
	fallbackConf := filepath.Join(fallbackDir, "smb.conf")
	if err := os.WriteFile(fallbackConf, []byte("[global]\ninterfaces = lo eth0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	origNet := sysClassNetDir
	origFallback := fallbackSMBConfPath
	t.Cleanup(func() {
		sysClassNetDir = origNet
		fallbackSMBConfPath = origFallback
	})
	sysClassNetDir = netDir
	fallbackSMBConfPath = fallbackConf

	s := &Service{cfg: Config{StateDir: stateDir}}
	managed := s.managedSMBPath()
	if err := os.MkdirAll(filepath.Dir(managed), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(managed, []byte("[global]\ninterfaces = lo eno1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Interface eno1 does not exist -> fall back to /run/homelab/smb.conf.
	got, isManaged := s.activeSMBConfPath()
	if isManaged || got != fallbackConf {
		t.Fatalf("expected fallback %q (managed=false), got %q (managed=%v)", fallbackConf, got, isManaged)
	}

	// Once eno1 exists in sysClassNetDir -> use managed config.
	if err := os.Mkdir(filepath.Join(netDir, "eno1"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, isManaged = s.activeSMBConfPath()
	if !isManaged || got != managed {
		t.Fatalf("expected managed %q (managed=true), got %q (managed=%v)", managed, got, isManaged)
	}
}
