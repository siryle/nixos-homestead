package syshelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParentDiskName(t *testing.T) {
	cases := map[string]string{
		"/dev/nvme0n1p1":             "nvme0n1",
		"/dev/nvme1n1p4":             "nvme1n1",
		"/dev/nvme1n1p3[/nix/store]": "nvme1n1",
		"/dev/sda1":                  "sda",
		"/dev/sdb12":                 "sdb",
		"/dev/vda2":                  "vda",
		"/dev/mmcblk0p2":             "mmcblk0",
		"nvme2n1":                    "nvme2n1",
	}
	for in, want := range cases {
		if got := ParentDiskName(in); got != want {
			t.Errorf("ParentDiskName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProtectedDisksFromMounts(t *testing.T) {
	mounts := []MountEntry{
		{Source: "/dev/nvme1n1p3", Target: "/", FSType: "ext4"},
		{Source: "/dev/nvme1n1p1", Target: "/boot", FSType: "vfat"},
		{Source: "/dev/nvme1n1p2", Target: "[SWAP]", FSType: "swap"},
		{Source: "/dev/nvme1n1p4", Target: "/srv/data-ssd", FSType: "xfs"},
		{Source: "/dev/nvme0n1p1", Target: "/srv/storage", FSType: "xfs"},
		{Source: "/dev/sda1", Target: "/srv/pools/movies", FSType: "xfs"},
	}
	protected := ProtectedDisksFromMounts(mounts, []string{"/srv/storage/appdata/harbordesk", "/srv/data-ssd/docker"})
	if _, ok := protected["nvme1n1"]; !ok {
		t.Fatalf("expected nvme1n1 protected, got %v", protected)
	}
	if _, ok := protected["nvme0n1"]; !ok {
		t.Fatalf("expected nvme0n1 protected, got %v", protected)
	}
	if _, ok := protected["sda"]; ok {
		t.Fatalf("did not expect independent pool sda protected, got %v", protected)
	}
}

func TestValidateFSTypeAndMountPoint(t *testing.T) {
	for _, ok := range []string{"ext4", "xfs", "EXT4"} {
		if err := ValidateFSType(ok); err != nil {
			t.Errorf("expected %q allowed, got %v", ok, err)
		}
	}
	for _, bad := range []string{"btrfs", "zfs", "ntfs", "vfat", ""} {
		if err := ValidateFSType(bad); err == nil {
			t.Errorf("expected %q rejected", bad)
		}
	}
	if err := ValidateMountPoint("/srv/pools/movies"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if err := ValidateMountPoint("/mnt/backup"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	for _, bad := range []string{"/srv/storage", "/srv/data-ssd/sub", "/srv/pools/a/b", "/etc/foo", "/srv/pools/../storage"} {
		if err := ValidateMountPoint(bad); err == nil {
			t.Errorf("expected mount point %q rejected", bad)
		}
	}
}

func TestValidateBlockDevicePath(t *testing.T) {
	for _, ok := range []string{"/dev/sda", "/dev/sdb", "/dev/nvme2n1", "/dev/vdb"} {
		if err := ValidateBlockDevicePath(ok); err != nil {
			t.Errorf("expected %q allowed, got %v", ok, err)
		}
	}
	for _, bad := range []string{"/dev/sda1", "/dev/nvme0n1p1", "/dev/mapper/crypt", "/dev/../dev/sda", "sda"} {
		if err := ValidateBlockDevicePath(bad); err == nil {
			t.Errorf("expected %q rejected", bad)
		}
	}
}

func TestRenderAndParseSMBConf(t *testing.T) {
	cfg := SMBConfig{
		Global: SMBGlobal{
			Workgroup:  "WORKGROUP",
			Interfaces: []string{"eno1"},
			MinProto:   "NT1", // must be overridden to SMB3
			Encrypt:    "off", // must be overridden to required
		},
		Shares: []SMBShare{
			{
				Name:       "data",
				Path:       "/srv/storage/data",
				Browseable: true,
				ReadOnly:   false,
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
	for _, must := range []string{
		"server min protocol = SMB3",
		"smb encrypt = required",
		"map to guest = never",
		"invalid users = root",
		"bind interfaces only = yes",
		"interfaces = lo eno1",
		"guest ok = no",
	} {
		if !strings.Contains(rendered, must) {
			t.Errorf("rendered smb.conf missing baseline %q:\n%s", must, rendered)
		}
	}
	parsed := ParseSMBConf(rendered)
	if parsed.Global.Workgroup != "WORKGROUP" {
		t.Errorf("workgroup=%q", parsed.Global.Workgroup)
	}
	if len(parsed.Shares) != 2 {
		t.Fatalf("expected 2 shares, got %d", len(parsed.Shares))
	}
	if !parsed.Shares[1].ReadOnly {
		t.Errorf("expected media share read-only after round-trip")
	}
}

func TestRenderSMBConfRejectsUnsafe(t *testing.T) {
	if _, err := RenderSMBConf(SMBConfig{
		Global: SMBGlobal{Workgroup: "WG", Interfaces: []string{"eno1"}},
		Shares: []SMBShare{{Name: "rootshare", Path: "/etc", ValidUsers: []string{"sean"}}},
	}); err == nil {
		t.Fatal("expected /etc share rejected")
	}
	if _, err := RenderSMBConf(SMBConfig{
		Global: SMBGlobal{Workgroup: "WG", Interfaces: []string{"eno1"}},
		Shares: []SMBShare{{Name: "docker", Path: "/srv/data-ssd/docker", ValidUsers: []string{"sean"}}},
	}); err == nil {
		t.Fatal("expected docker rootfs share rejected")
	}
	if _, err := RenderSMBConf(SMBConfig{
		Global: SMBGlobal{Workgroup: "WG", Interfaces: []string{"eno1"}},
		Shares: []SMBShare{{Name: "bad", Path: "/srv/storage/data", ValidUsers: []string{"root"}}},
	}); err == nil {
		t.Fatal("expected root user rejected")
	}
}

func TestParseProcNetDev(t *testing.T) {
	raw := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0
  eno1: 524288 400 1 2 0 0 0 0 262144 200 3 4 0 0 0 0
`
	m := ParseProcNetDev(raw)
	got, ok := m["eno1"]
	if !ok {
		t.Fatalf("missing eno1 in parsed /proc/net/dev: %v", m)
	}
	if got.RxBytes != 524288 || got.TxBytes != 262144 || got.RxErrors != 1 || got.TxDrops != 4 {
		t.Errorf("unexpected counters: %+v", got)
	}
}

func TestParseSmartctlFull(t *testing.T) {
	nvmeJSON := []byte(`{
		"model_name": "KIOXIA-EXCERIA PLUS G3 SSD",
		"serial_number": "ABC123",
		"device": {"protocol": "NVMe"},
		"smart_status": {"passed": true},
		"temperature": {"current": 41},
		"power_on_time": {"hours": 1234},
		"nvme_smart_health_information_log": {"percentage_used": 4, "media_errors": 0}
	}`)
	d := ParseSmartctlFull("/dev/nvme0n1", nvmeJSON, 0)
	if !d.Available || d.Health != "PASSED" || d.TempC == nil || *d.TempC != 41 {
		t.Fatalf("unexpected smart parse: %+v", d)
	}
	if d.PercentUsed == nil || *d.PercentUsed != 4 || d.PowerOnHours == nil || *d.PowerOnHours != 1234 {
		t.Fatalf("unexpected smart metrics: %+v", d)
	}
	standby := ParseSmartctlFull("/dev/sda", nil, 2)
	if !standby.Standby || !standby.Available {
		t.Fatalf("expected standby flagged: %+v", standby)
	}
}

func TestPrimaryMountPoint(t *testing.T) {
	if got := primaryMountPoint([]string{"/nix/store", "/"}); got != "/" {
		t.Fatalf("expected /, got %q", got)
	}
	if got := primaryMountPoint([]string{"", "/srv/storage"}); got != "/srv/storage" {
		t.Fatalf("expected /srv/storage, got %q", got)
	}
	if got := primaryMountPoint(nil); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestValidateSSIDAndParseWifiScan(t *testing.T) {
	if err := ValidateSSID("Home-WiFi_5G"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, bad := range []string{"", "-bad", "a\nb"} {
		if err := ValidateSSID(bad); err == nil {
			t.Errorf("expected SSID %q rejected", bad)
		}
	}
	raw := " :My\\:Home:45:WPA2\n*:My\\:Home:72:WPA2\n ::99:WPA2\n :Guest:88:\n"
	nets := ParseWifiScanList(raw)
	if len(nets) != 2 {
		t.Fatalf("expected 2 unique SSIDs, got %d: %+v", len(nets), nets)
	}
	if nets[0].SSID != "My:Home" || !nets[0].InUse || nets[0].Signal != 72 {
		t.Fatalf("expected connected escaped SSID first, got %+v", nets[0])
	}
	if nets[1].SSID != "Guest" || nets[1].Signal != 88 {
		t.Fatalf("unexpected second network: %+v", nets[1])
	}
}

func TestParseSSListeningPorts(t *testing.T) {
	raw := `udp UNCONN 0 0 0.0.0.0:51820 0.0.0.0:*
tcp LISTEN 0 4096 10.10.10.10:445 0.0.0.0:* users:(("smbd",pid=1234,fd=32))
tcp LISTEN 0 4096 *:8090 *:* users:(("harbordesk",pid=2345,fd=9))
tcp LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:(("sshd",pid=800,fd=3),("sshd",pid=800,fd=4))
`
	ports := ParseSSListeningPorts(raw)
	if len(ports) != 4 {
		t.Fatalf("expected 4 ports, got %d: %+v", len(ports), ports)
	}
	if ports[0].Protocol != "udp" || ports[0].Local != "0.0.0.0:51820" || ports[0].Process != "" {
		t.Errorf("unexpected udp row: %+v", ports[0])
	}
	if ports[1].Process != "smbd (1234)" {
		t.Errorf("unexpected smbd process: %+v", ports[1])
	}
	if ports[2].Local != "*:8090" || ports[2].Process != "harbordesk (2345)" {
		t.Errorf("unexpected harbordesk row: %+v", ports[2])
	}
	if ports[3].Process != "sshd (800)" {
		t.Errorf("expected deduplicated sshd process, got %+v", ports[3])
	}
}

func TestMergerFSValidationAndOptions(t *testing.T) {
	for _, ok := range []string{"", "epmfs", "mfs", "ff", "lfs", "lus", "pfrd", "rand"} {
		if err := ValidateMergerFSPolicy(ok); err != nil {
			t.Errorf("expected policy %q allowed, got %v", ok, err)
		}
	}
	if err := ValidateMergerFSPolicy("invalid"); err == nil {
		t.Fatal("expected invalid policy rejected")
	}
	for _, ok := range []string{"", "4G", "10G", "512M", "0"} {
		if err := ValidateMergerFSMinFree(ok); err != nil {
			t.Errorf("expected minFree %q allowed, got %v", ok, err)
		}
	}
	if err := ValidateMergerFSMinFree("4G,allow_root"); err == nil {
		t.Fatal("expected option injection rejected")
	}

	branches, err := ValidateMergerFSBranches(
		[]string{"/srv/storage/media", "/srv/pools/data2", "/srv/pools/data2/"},
		"/srv/pools/merged",
	)
	if err != nil {
		t.Fatalf("unexpected branch error: %v", err)
	}
	if len(branches) != 2 {
		t.Fatalf("expected 2 deduplicated branches, got %v", branches)
	}
	for _, bad := range [][]string{
		{"/srv/pools/data2"},                                    // < 2 branches
		{"/srv/pools/data2", "/srv/data-ssd/docker"},            // docker dir
		{"/srv/pools/data2", "/srv/storage"},                    // bare /srv/storage
		{"/srv/pools/data2", "/srv/storage/appdata/harbordesk"}, // appdata
		{"/srv/pools/data2", "/srv/pools/merged/sub"},           // nested inside mp
		{"/srv/pools/a:b", "/srv/pools/c"},                      // colon injection
	} {
		if _, err := ValidateMergerFSBranches(bad, "/srv/pools/merged"); err == nil {
			t.Errorf("expected branches %v rejected", bad)
		}
	}

	opts := BuildMergerFSOptions("merged", "mfs", "10G")
	for _, must := range []string{"allow_other", "use_ino", "fsname=mergerfs:merged", "category.create=mfs", "minfreespace=10G"} {
		if !strings.Contains(opts, must) {
			t.Errorf("options missing %q: %s", must, opts)
		}
	}
}

func TestProtectedDisksResolvesDMSlaves(t *testing.T) {
	fakeSys := t.TempDir()
	// /dev/mapper/cryptroot -> /dev/dm-0 -> slave dm-1 -> slave nvme0n1p2
	if err := os.MkdirAll(filepath.Join(fakeSys, "dm-0", "slaves", "dm-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeSys, "dm-1", "slaves", "nvme0n1p2"), 0o755); err != nil {
		t.Fatal(err)
	}
	origSys := sysBlockDir
	origEval := evalDevSymlink
	t.Cleanup(func() {
		sysBlockDir = origSys
		evalDevSymlink = origEval
	})
	sysBlockDir = fakeSys
	evalDevSymlink = func(p string) (string, error) {
		if p == "/dev/mapper/cryptroot" {
			return "/dev/dm-0", nil
		}
		return p, nil
	}

	mounts := []MountEntry{
		{Source: "/dev/mapper/cryptroot", Target: "/", FSType: "ext4"},
	}
	protected := ProtectedDisksFromMounts(mounts, nil)
	if _, ok := protected["nvme0n1"]; !ok {
		t.Fatalf("expected underlying nvme0n1 protected through dm slaves, got %v", protected)
	}
}

func TestRenderSMBConfValidatesMasksAndComment(t *testing.T) {
	base := SMBConfig{
		Global: SMBGlobal{Workgroup: "WG", Interfaces: []string{"eno1"}},
		Shares: []SMBShare{{Name: "data", Path: "/srv/storage/data", ValidUsers: []string{"alice"}}},
	}
	// Bad CreateMask rejected instead of silently overridden.
	badCreate := base
	badCreate.Shares = []SMBShare{{Name: "data", Path: "/srv/storage/data", ValidUsers: []string{"alice"}, CreateMask: "0999"}}
	if _, err := RenderSMBConf(badCreate); err == nil {
		t.Fatal("expected invalid createMask rejected")
	}
	// Bad DirectoryMask rejected.
	badDir := base
	badDir.Shares = []SMBShare{{Name: "data", Path: "/srv/storage/data", ValidUsers: []string{"alice"}, DirectoryMask: "777"}}
	if _, err := RenderSMBConf(badDir); err == nil {
		t.Fatal("expected invalid directoryMask rejected")
	}
	// CRLF in comment rejected instead of silently dropped.
	badComment := base
	badComment.Shares = []SMBShare{{Name: "data", Path: "/srv/storage/data", ValidUsers: []string{"alice"}, Comment: "ok\nguest ok = yes"}}
	if _, err := RenderSMBConf(badComment); err == nil {
		t.Fatal("expected comment injection rejected")
	}
}

func TestValidateWifiPasswordAndParseNmcliKV(t *testing.T) {
	for _, ok := range []string{"", "password123", strings.Repeat("a", 63), strings.Repeat("ab", 32)} {
		if err := ValidateWifiPassword(ok); err != nil {
			t.Errorf("expected password len=%d valid, got %v", len(ok), err)
		}
	}
	for _, bad := range []string{"short", strings.Repeat("a", 65), "validpass\n802-11-wireless.ssid:evil", "validpass\r\n", "validpass\x00", strings.Repeat("z", 64)} {
		if err := ValidateWifiPassword(bad); err == nil {
			t.Errorf("expected password %q rejected", bad)
		}
	}

	raw := "connection.type:802-11-wireless\n802-11-wireless.ssid:My\\:Home\\:5G\nipv4.addresses:10.10.10.5/24\n"
	kv := parseNmcliKV(raw)
	if kv["connection.type"] != "802-11-wireless" {
		t.Fatalf("unexpected type: %q", kv["connection.type"])
	}
	if kv["802-11-wireless.ssid"] != "My:Home:5G" {
		t.Fatalf("escaped colons not preserved: %q", kv["802-11-wireless.ssid"])
	}
	if kv["ipv4.addresses"] != "10.10.10.5/24" {
		t.Fatalf("unexpected address: %q", kv["ipv4.addresses"])
	}
}

func TestDefaultPasswdProgramPortable(t *testing.T) {
	orig := passwdCandidates
	t.Cleanup(func() { passwdCandidates = orig })
	dir := t.TempDir()
	fakePasswd := filepath.Join(dir, "passwd")
	if err := os.WriteFile(fakePasswd, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	passwdCandidates = []string{filepath.Join(dir, "missing"), fakePasswd}
	if got := defaultPasswdProgram(); got != fakePasswd {
		t.Fatalf("expected %q, got %q", fakePasswd, got)
	}
}

func TestValidateSMBPassword(t *testing.T) {
	for _, ok := range []string{"secret1", "P@ssw0rd!2026", strings.Repeat("a", 256)} {
		if err := ValidateSMBPassword(ok); err != nil {
			t.Errorf("expected valid SMB password len=%d, got %v", len(ok), err)
		}
	}
	for _, bad := range []string{
		"",
		"12345",
		"goodpass\n",
		"goodpass\r\n",
		"good\x00pass",
		strings.Repeat("a", 257),
	} {
		if err := ValidateSMBPassword(bad); err == nil {
			t.Errorf("expected SMB password %q rejected", bad)
		}
	}
}

func TestSymlinkBypassRejected(t *testing.T) {
	orig := evalPathSymlinks
	t.Cleanup(func() { evalPathSymlinks = orig })
	evalPathSymlinks = func(p string) (string, error) {
		switch p {
		case "/srv/storage/escape":
			return "/etc", nil
		case "/srv/storage/docker-link":
			return "/srv/data-ssd/docker", nil
		case "/srv/pools/link-etc":
			return "/etc/evil", nil
		case "/srv/pools/link-storage":
			return "/srv/storage/data", nil
		case "/srv/pools/branch-link":
			return "/srv/data-ssd/docker", nil
		case "/srv/pools/nested-link":
			return "/srv/pools/merged", nil
		default:
			if strings.HasPrefix(p, "/srv/storage/escape/") {
				return "", os.ErrNotExist
			}
			return p, nil
		}
	}

	// Non-existent child under a symlinked parent pointing to /etc must be rejected.
	if err := ValidateSharePath("/srv/storage/escape/shadow"); err == nil {
		t.Fatal("expected symlinked share path child pointing to /etc rejected")
	}
	if err := ValidateSharePath("/srv/storage/docker-link"); err == nil {
		t.Fatal("expected symlinked share path pointing to docker dir rejected")
	}
	if err := ValidateMountPoint("/srv/pools/link-etc"); err == nil {
		t.Fatal("expected symlinked mount point pointing to /etc rejected")
	}
	if err := ValidateMountPoint("/srv/pools/link-storage"); err == nil {
		t.Fatal("expected symlinked mount point pointing to /srv/storage rejected")
	}
	if _, err := ValidateMergerFSBranches([]string{"/srv/pools/ok1", "/srv/pools/branch-link"}, "/srv/pools/merged"); err == nil {
		t.Fatal("expected symlinked mergerfs branch pointing to docker dir rejected")
	}
	if _, err := ValidateMergerFSBranches([]string{"/srv/pools/ok1", "/srv/pools/nested-link"}, "/srv/pools/merged"); err == nil {
		t.Fatal("expected symlinked mergerfs branch aliasing mountPoint rejected")
	}
}

func TestValidateSharePathBlocksSystemAndDataDirs(t *testing.T) {
	orig := evalPathSymlinks
	t.Cleanup(func() { evalPathSymlinks = orig })
	evalPathSymlinks = func(p string) (string, error) {
		switch p {
		case "/srv/storage/syslink":
			return "/srv/storage/system/harbordesk", nil
		case "/srv/storage/customlink":
			return "/srv/custom/hd-data", nil
		default:
			return p, nil
		}
	}

	for _, bad := range []string{
		"/srv/storage",
		"/srv/storage/system",
		"/srv/storage/system/harbordesk",
		"/srv/storage/system/harbordesk/cache",
		"/srv/storage/appdata/harbordesk",
		"/srv/storage/appdata/harbordesk/syshelper",
		"/var/lib/harbordesk",
		"/var/lib/harbordesk/data",
		"/srv/data-ssd",
		"/srv/data-ssd/docker",
		"/srv/storage/syslink",
	} {
		if err := ValidateSharePath(bad); err == nil {
			t.Errorf("expected ValidateSharePath(%q) to reject sensitive path", bad)
		}
	}

	for _, bad := range []string{
		"/srv/custom/hd-data",
		"/srv/custom/hd-data/db",
		"/srv/custom",
		"/srv/storage/customlink",
	} {
		if err := ValidateSharePathWithProtected(bad, []string{"/srv/custom/hd-data"}); err == nil {
			t.Errorf("expected ValidateSharePathWithProtected(%q) to reject custom DataDir path", bad)
		}
	}

	for _, ok := range []string{
		"/srv/storage/data",
		"/srv/storage/system2",
		"/srv/pools/movies",
		"/mnt/backup",
	} {
		if err := ValidateSharePathWithProtected(ok, []string{"/srv/custom/hd-data"}); err != nil {
			t.Errorf("expected %q allowed, got %v", ok, err)
		}
	}
}

func TestValidateConnNameAndSSIDRejectTraversal(t *testing.T) {
	if err := ValidateConnName("homelab-lan"); err != nil {
		t.Fatalf("expected valid conn name, got %v", err)
	}
	for _, bad := range []string{"../etc/passwd", "foo..bar", ".."} {
		if err := ValidateConnName(bad); err == nil {
			t.Errorf("expected ValidateConnName(%q) rejected", bad)
		}
	}
	for _, bad := range []string{"wifi/evil", "wifi..evil", "../ap", "/ap"} {
		if err := ValidateSSID(bad); err == nil {
			t.Errorf("expected ValidateSSID(%q) rejected", bad)
		}
	}
}
