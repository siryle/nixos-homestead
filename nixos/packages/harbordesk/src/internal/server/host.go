package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"harbordesk/internal/syshelper"
)

type hostRuntime struct {
	mu           sync.Mutex
	helper       *syshelper.Client
	diagRL       *simpleRateLimiter
	lastCounters map[string]syshelper.NetCounter
	lastSampleAt time.Time
	traffic      []syshelper.NetTrafficPoint
	demoSMB      syshelper.SMBStatus
	demoNet      syshelper.NetOverview
	demoDisks    syshelper.DiskOverview
}

func newHostRuntime(socketPath string) *hostRuntime {
	if strings.TrimSpace(socketPath) == "" {
		socketPath = strings.TrimSpace(os.Getenv("HARBORDESK_SYSHELPER_SOCKET"))
	}
	temp1 := 41.0
	temp2 := 38.0
	poh1 := uint64(1820)
	poh2 := uint64(2410)
	used1 := 4
	used2 := 7
	carrierOn := true
	carrierOff := false
	wifiOn := false
	return &hostRuntime{
		helper: syshelper.NewClient(socketPath),
		diagRL: newSimpleRateLimiter(20, time.Minute),
		demoSMB: syshelper.SMBStatus{
			ServiceActive: true,
			ServiceUnit:   "samba-smbd.service",
			ConfigPath:    syshelper.DefaultStateDir + "/" + syshelper.ManagedSMBConfRel,
			Managed:       true,
			TestparmOK:    true,
			HostAddress:   "10.10.10.10",
			Config: syshelper.SMBConfig{
				Global: syshelper.SMBGlobal{
					Workgroup:  "WORKGROUP",
					Interfaces: []string{"lo", "eno1"},
					MinProto:   "SMB3",
					Encrypt:    "required",
				},
				Shares: []syshelper.SMBShare{
					{Name: "data", Path: "/srv/storage/data", Browseable: true, ReadOnly: false, ValidUsers: []string{"sean"}, CreateMask: "0660", DirectoryMask: "0770", Sessions: 1},
					{Name: "media", Path: "/srv/storage/media", Browseable: true, ReadOnly: false, ValidUsers: []string{"sean"}, CreateMask: "0660", DirectoryMask: "0770", Sessions: 1},
					{Name: "public", Path: "/srv/storage/public", Browseable: true, ReadOnly: false, ValidUsers: []string{"sean"}, CreateMask: "0660", DirectoryMask: "0770", Sessions: 0},
				},
			},
			Users: []syshelper.SMBUser{{Username: "sean", Enabled: true}},
			Sessions: []syshelper.SMBSession{
				{PID: "21401", Username: "sean", Machine: "10.10.10.52", Share: "media", Protocol: "SMB3_11", Encrypt: "AES-128-GCM", Locks: 1},
				{PID: "21408", Username: "sean", Machine: "10.10.10.52", Share: "data", Protocol: "SMB3_11", Encrypt: "AES-128-GCM", Locks: 0},
			},
		},
		demoNet: syshelper.NetOverview{
			Manager:         "NetworkManager",
			BridgeCount:     14,
			DefaultGateway:  "10.10.10.254",
			DNSServers:      []string{"10.10.10.254"},
			HelperConnected: true,
			WifiEnabled:     &wifiOn,
			Interfaces: []syshelper.NetInterface{
				{
					Name: "eno1", Kind: "ethernet", State: "UP", MAC: "84:47:09:86:b9:07", MTU: 1500, SpeedMbps: 2500, Driver: "igc",
					IPv4: []string{"10.10.10.10/24"}, IPv6: []string{"fe80::8647:9ff:fe86:b907/64"},
					Connection: "homelab-lan", SavedConnection: "homelab-lan", NMState: "connected", Active: true, Carrier: &carrierOn,
					IPv4Method: "manual", IPv6Method: "auto", Gateway: "10.10.10.254", DNS: []string{"10.10.10.254"},
					Managed: true, DefaultRoute: true,
				},
				{
					Name: "enp4s0", Kind: "ethernet", State: "DOWN", MAC: "84:47:09:86:b9:06", MTU: 1500, Driver: "igc",
					IPv4: []string{}, IPv6: []string{}, Connection: "", NMState: "disconnected", Active: false, Carrier: &carrierOff,
					IPv4Method: "auto", Managed: true,
				},
				{
					Name: "wlp3s0", Kind: "wireless", State: "DOWN", MAC: "62:83:ca:3f:27:58", MTU: 1500,
					IPv4: []string{}, IPv6: []string{}, NMState: "unavailable", Active: false, Managed: true,
				},
			},
			Routes: []syshelper.NetRoute{
				{Destination: "default", Gateway: "10.10.10.254", Interface: "eno1", Metric: "100", Proto: "static"},
				{Destination: "10.10.10.0/24", Interface: "eno1", Metric: "100", Proto: "kernel"},
				{Destination: "172.17.0.0/16", Interface: "docker0", Proto: "kernel"},
			},
			ListeningPorts: []syshelper.NetPort{
				{Protocol: "tcp", Local: "0.0.0.0:8090", Process: "harbordesk"},
				{Protocol: "tcp", Local: "10.10.10.10:445", Process: "smbd"},
				{Protocol: "tcp", Local: "0.0.0.0:22", Process: "sshd"},
			},
		},
		demoDisks: syshelper.DiskOverview{
			SmartctlReady:   true,
			FormatReady:     true,
			MergerFSReady:   true,
			HelperConnected: true,
			SupportedFS:     []string{"ext4", "xfs"},
			Disks: []syshelper.DiskDevice{
				{
					Name: "nvme0n1", Path: "/dev/nvme0n1", Model: "KIOXIA-EXCERIA PLUS G3 SSD", Kind: "NVMe",
					SizeBytes: 2000398934016, TempC: &temp1, Health: "PASSED", PowerOnHours: &poh1, PercentUsed: &used1,
					Protected: true, ProtectReason: "主数据盘（受保护）",
					Partitions: []syshelper.DiskPartition{
						{Name: "nvme0n1p1", Path: "/dev/nvme0n1p1", SizeBytes: 2000397885440, FSType: "xfs", MountPoint: "/srv/storage", Protected: true, ProtectWhy: "主数据盘（受保护）"},
					},
				},
				{
					Name: "nvme1n1", Path: "/dev/nvme1n1", Model: "UMIS RPEYJ512MML1QWQ", Kind: "NVMe",
					SizeBytes: 512110190592, TempC: &temp2, Health: "PASSED", PowerOnHours: &poh2, PercentUsed: &used2,
					Protected: true, ProtectReason: "系统根分区 / Docker 数据盘（受保护）",
					Partitions: []syshelper.DiskPartition{
						{Name: "nvme1n1p1", Path: "/dev/nvme1n1p1", SizeBytes: 1073741824, FSType: "vfat", Label: "NIXOS_EFI", MountPoint: "/boot", Protected: true, ProtectWhy: "系统引导分区"},
						{Name: "nvme1n1p2", Path: "/dev/nvme1n1p2", SizeBytes: 8589934592, FSType: "swap", Label: "NIXOS_SWAP", MountPoint: "[SWAP]", Protected: true, ProtectWhy: "系统 SWAP"},
						{Name: "nvme1n1p3", Path: "/dev/nvme1n1p3", SizeBytes: 103079215104, FSType: "ext4", Label: "NIXOS_ROOT", MountPoint: "/", Protected: true, ProtectWhy: "系统根分区"},
						{Name: "nvme1n1p4", Path: "/dev/nvme1n1p4", SizeBytes: 399364000000, FSType: "xfs", Label: "SSD_DATA", MountPoint: "/srv/data-ssd", Protected: true, ProtectWhy: "Docker / SSD 数据盘"},
					},
				},
				{
					Name: "sda", Path: "/dev/sda", Model: "模拟新接入硬盘 (示例)", Serial: "DEMO-4TB-001", Kind: "HDD",
					SizeBytes: 4000787030016, Health: "PASSED", Idle: true, Partitions: []syshelper.DiskPartition{},
				},
			},
			ManagedMounts: []syshelper.ManagedMount{},
			MergerFSPools: []syshelper.MergerFSPool{},
		},
	}
}

func (s *Server) hostMgr() *hostRuntime {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	if s.host == nil {
		s.host = newHostRuntime("")
	}
	return s.host
}

func (s *Server) hostActor(r *http.Request) string {
	if s.cfg.Demo {
		return "demo-admin"
	}
	if user, _, err := s.resolveUnifiedUser(r); err == nil && user != nil {
		return user.Username
	}
	return "admin"
}

func decodeBody(w http.ResponseWriter, r *http.Request, out any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	return dec.Decode(out)
}

func (s *Server) handleHostCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
		return
	}
	hm := s.hostMgr()
	if s.cfg.Demo {
		writeJSON(w, http.StatusOK, syshelper.Capabilities{
			HelperConnected: true,
			SocketPath:      hm.helper.SocketPath,
			StateDir:        syshelper.DefaultStateDir,
			Platform:        "demo",
			Demo:            true,
			Tools: map[string]bool{
				"smbd": true, "testparm": true, "pdbedit": true, "smbpasswd": true, "smbstatus": true,
				"nmcli": true, "smartctl": true, "lsblk": true, "sgdisk": true, "mkfs.ext4": true, "mkfs.xfs": true,
				"systemd-mount": true, "systemd-run": true, "mergerfs": true, "fusermount3": true,
			},
			Notes: []string{"当前运行于演示模式，所有操作仅在内存中模拟。"},
		})
		return
	}
	var caps syshelper.Capabilities
	if hm.helper.SocketExists() {
		if err := hm.helper.Call(r.Context(), "capabilities", s.hostActor(r), nil, &caps); err == nil {
			writeJSON(w, http.StatusOK, caps)
			return
		}
	}
	tools := map[string]bool{}
	for _, name := range []string{"smbd", "testparm", "pdbedit", "smbstatus", "nmcli", "smartctl", "lsblk", "sfdisk", "sgdisk", "mkfs.ext4", "mkfs.xfs"} {
		_, err := exec.LookPath(name)
		tools[name] = err == nil
	}
	caps = syshelper.Capabilities{
		HelperConnected: false,
		SocketPath:      hm.helper.SocketPath,
		StateDir:        syshelper.DefaultStateDir,
		Platform:        runtime.GOOS,
		Tools:           tools,
		Notes:           []string{"未检测到 harbordesk-syshelper Socket，当前仅提供只读采集视图。"},
	}
	writeJSON(w, http.StatusOK, caps)
}

func (s *Server) recordHostAudit(component, level, title, detail string) {
	if s.logs != nil {
		s.logs.recordLog(component, level, "host", title, detail)
	}
}

func localIPStrings(ctx context.Context) (defaultGW string, dnsServers []string, ifaceAddrs map[string][]string, ifaceV6 map[string][]string) {
	ifaceAddrs = map[string][]string{}
	ifaceV6 = map[string][]string{}
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				if ipNet.IP.To4() != nil {
					ifaceAddrs[iface.Name] = append(ifaceAddrs[iface.Name], ipNet.String())
				} else {
					ifaceV6[iface.Name] = append(ifaceV6[iface.Name], ipNet.String())
				}
			}
		}
	}
	if raw, err := os.ReadFile("/etc/resolv.conf"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(strings.TrimSpace(line))
			if len(fields) >= 2 && fields[0] == "nameserver" {
				dnsServers = append(dnsServers, fields[1])
			}
		}
	}
	subCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(subCtx, "ip", "route", "show", "default").Output(); err == nil {
		fields := strings.Fields(string(out))
		for i := 0; i < len(fields)-1; i++ {
			if fields[i] == "via" {
				defaultGW = fields[i+1]
				break
			}
		}
	}
	return defaultGW, dnsServers, ifaceAddrs, ifaceV6
}

func formatHostErr(w http.ResponseWriter, err error) {
	msg := err.Error()
	status := http.StatusBadRequest
	if strings.Contains(msg, "无法连接 harbordesk-syshelper") {
		status = http.StatusServiceUnavailable
	} else if strings.Contains(msg, "硬保护") || strings.Contains(msg, "禁止") {
		status = http.StatusForbidden
	}
	writeJSON(w, status, map[string]string{"error": fmt.Sprintf("%s", msg)})
}
