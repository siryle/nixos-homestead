package syshelper

import "encoding/json"

const (
	DefaultSocketPath  = "/run/harbordesk-syshelper/helper.sock"
	DefaultStateDir    = "/srv/storage/appdata/harbordesk/syshelper"
	ManagedSMBConfRel  = "samba/smb.conf"
	ManagedSMBBakRel   = "samba/smb.conf.bak"
	StorageStateRel    = "storage.json"
	MacvlanStateRel    = "macvlan.json"
	StandbyStateRel    = "standby.json"
	MacvlanRoutesFile  = "/run/harbordesk-macvlan/routes"
	MacvlanPortsFile   = "/run/harbordesk-macvlan/ports"
	NetworkBackupRel   = "network-backup"
	SystemJobStateRel  = "nixos-job.json"
	SystemJobLogRel    = "nixos-job.log"
	SystemPowerRel     = "power-pending.json"
	SystemJobUnit      = "harbordesk-nixos-job"
	SystemPowerUnit    = "harbordesk-power"
	DefaultFlakeRoot   = "/etc/nixos/nixos-homestead"
	DefaultFlakeAttr   = "homeserver"
	MaxSystemLogLines  = 200
	FallbackSMBConf    = "/run/homelab/smb.conf"
	StaticSMBConf      = "/etc/samba/smb.conf"
	NetworkRollbackSec = 60
	MaxRPCMessageBytes = 6 << 20 // 6 MiB cap per JSON-RPC request/response line (fits 4 MiB backup bundles)
)

// Request is sent from HarborDesk over the restricted Unix socket.
type Request struct {
	Action  string          `json:"action"`
	Actor   string          `json:"actor,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Response is returned by harbordesk-syshelper for each JSON RPC call.
type Response struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Capabilities describes whether the privileged helper and required tools are present.
type Capabilities struct {
	HelperConnected bool            `json:"helperConnected"`
	SocketPath      string          `json:"socketPath"`
	StateDir        string          `json:"stateDir"`
	Platform        string          `json:"platform"`
	Tools           map[string]bool `json:"tools"`
	Notes           []string        `json:"notes,omitempty"`
	Demo            bool            `json:"demo,omitempty"`
}

// ---- SMB ----

type SMBGlobal struct {
	Workgroup  string   `json:"workgroup"`
	Interfaces []string `json:"interfaces"`
	MinProto   string   `json:"minProtocol"`
	Encrypt    string   `json:"smbEncrypt"`
}

type SMBShare struct {
	Name          string   `json:"name"`
	Path          string   `json:"path"`
	ReadOnly      bool     `json:"readOnly"`
	Browseable    bool     `json:"browseable"`
	ValidUsers    []string `json:"validUsers"`
	CreateMask    string   `json:"createMask"`
	DirectoryMask string   `json:"directoryMask"`
	Comment       string   `json:"comment,omitempty"`
	Sessions      int      `json:"sessions,omitempty"`
}

type SMBConfig struct {
	Global SMBGlobal  `json:"global"`
	Shares []SMBShare `json:"shares"`
}

type SMBUser struct {
	Username string `json:"username"`
	Enabled  bool   `json:"enabled"`
}

type SMBSession struct {
	PID      string `json:"pid"`
	Username string `json:"username"`
	Group    string `json:"group,omitempty"`
	Machine  string `json:"machine"`
	Share    string `json:"share,omitempty"`
	Protocol string `json:"protocol"`
	Encrypt  string `json:"encrypt,omitempty"`
	Locks    int    `json:"locks"`
}

type SMBStatus struct {
	ServiceActive bool         `json:"serviceActive"`
	ServiceUnit   string       `json:"serviceUnit"`
	ConfigPath    string       `json:"configPath"`
	Managed       bool         `json:"managed"`
	TestparmOK    bool         `json:"testparmOk"`
	TestparmError string       `json:"testparmError,omitempty"`
	HostAddress   string       `json:"hostAddress,omitempty"`
	Config        SMBConfig    `json:"config"`
	Users         []SMBUser    `json:"users"`
	Sessions      []SMBSession `json:"sessions"`
	Notice        string       `json:"notice,omitempty"`
}

type SMBShareDeleteRequest struct {
	Name string `json:"name"`
}

type SMBUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
}

type SMBDisconnectRequest struct {
	PID string `json:"pid"`
}

// ---- Network ----

type NetCounter struct {
	RxBytes   uint64 `json:"rxBytes"`
	TxBytes   uint64 `json:"txBytes"`
	RxPackets uint64 `json:"rxPackets"`
	TxPackets uint64 `json:"txPackets"`
	RxErrors  uint64 `json:"rxErrors"`
	TxErrors  uint64 `json:"txErrors"`
	RxDrops   uint64 `json:"rxDrops"`
	TxDrops   uint64 `json:"txDrops"`
}

type NetInterface struct {
	Name            string     `json:"name"`
	Kind            string     `json:"kind"` // ethernet | wireless | bridge | loopback | virtual
	State           string     `json:"state"`
	MAC             string     `json:"mac,omitempty"`
	MTU             int        `json:"mtu,omitempty"`
	SpeedMbps       int        `json:"speedMbps,omitempty"`
	Driver          string     `json:"driver,omitempty"`
	IPv4            []string   `json:"ipv4"`
	IPv6            []string   `json:"ipv6"`
	Connection      string     `json:"connection,omitempty"`
	SavedConnection string     `json:"savedConnection,omitempty"`
	NMState         string     `json:"nmState,omitempty"`
	Active          bool       `json:"active"`
	Carrier         *bool      `json:"carrier,omitempty"`
	IPv4Method      string     `json:"ipv4Method,omitempty"` // manual | auto | disabled
	IPv6Method      string     `json:"ipv6Method,omitempty"`
	Gateway         string     `json:"gateway,omitempty"`
	DNS             []string   `json:"dns,omitempty"`
	Managed         bool       `json:"managed"`
	DefaultRoute    bool       `json:"defaultRoute,omitempty"`
	Counters        NetCounter `json:"counters"`
}

type NetRoute struct {
	Destination string `json:"destination"`
	Gateway     string `json:"gateway,omitempty"`
	Interface   string `json:"interface"`
	Metric      string `json:"metric,omitempty"`
	Proto       string `json:"proto,omitempty"`
}

type NetPort struct {
	Protocol string `json:"protocol"`
	Local    string `json:"local"`
	Process  string `json:"process,omitempty"`
}

type NetTrafficPoint struct {
	Timestamp string  `json:"timestamp"`
	Interface string  `json:"interface"`
	RxBytesPS float64 `json:"rxBytesPerSec"`
	TxBytesPS float64 `json:"txBytesPerSec"`
}

type NetRollbackState struct {
	Pending       bool   `json:"pending"`
	Connection    string `json:"connection,omitempty"`
	Interface     string `json:"interface,omitempty"`
	DeadlineUnix  int64  `json:"deadlineUnix,omitempty"`
	RemainingSec  int    `json:"remainingSec,omitempty"`
	PreviousLabel string `json:"previousLabel,omitempty"`
	Error         string `json:"error,omitempty"`
}

type NetOverview struct {
	Manager         string            `json:"manager"`
	Interfaces      []NetInterface    `json:"interfaces"`
	BridgeCount     int               `json:"bridgeCount"`
	DefaultGateway  string            `json:"defaultGateway,omitempty"`
	DNSServers      []string          `json:"dnsServers"`
	Routes          []NetRoute        `json:"routes"`
	ListeningPorts  []NetPort         `json:"listeningPorts"`
	Rollback        NetRollbackState  `json:"rollback"`
	TrafficHistory  []NetTrafficPoint `json:"trafficHistory,omitempty"`
	WifiEnabled     *bool             `json:"wifiEnabled,omitempty"`
	HelperConnected bool              `json:"helperConnected"`
	Notice          string            `json:"notice,omitempty"`
}

type NetDeviceActionRequest struct {
	Interface string `json:"interface"`
	Action    string `json:"action"` // up | down
}

type WifiRadioRequest struct {
	Enabled bool `json:"enabled"`
}

type WifiNetwork struct {
	SSID     string `json:"ssid"`
	Signal   int    `json:"signal"`
	Security string `json:"security,omitempty"`
	InUse    bool   `json:"inUse"`
}

type WifiScanResult struct {
	Interface string        `json:"interface"`
	Networks  []WifiNetwork `json:"networks"`
}

type WifiConnectRequest struct {
	Interface string `json:"interface"`
	SSID      string `json:"ssid"`
	Password  string `json:"password,omitempty"`
}

type NetApplyRequest struct {
	Connection string   `json:"connection"`
	Interface  string   `json:"interface"`
	IPv4Method string   `json:"ipv4Method"` // manual | auto
	Address    string   `json:"address,omitempty"`
	Gateway    string   `json:"gateway,omitempty"`
	DNS        []string `json:"dns,omitempty"`
	IPv6Method string   `json:"ipv6Method,omitempty"` // auto | ignore
}

type NetDiagRequest struct {
	Kind   string `json:"kind"` // ping | dns | tcp
	Target string `json:"target"`
	Port   int    `json:"port,omitempty"`
}

type NetDiagResult struct {
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	OK      bool   `json:"ok"`
	Output  string `json:"output"`
	Latency string `json:"latency,omitempty"`
}

// ---- Docker Macvlan Host-Access ----

const (
	MacvlanModeRange   = "range"
	MacvlanModeDynamic = "dynamic"
)

type MacvlanEntry struct {
	NetworkName  string   `json:"networkName"`
	Parent       string   `json:"parent"`
	ShimName     string   `json:"shimName"`
	Mode         string   `json:"mode,omitempty"` // "range" | "dynamic"
	Subnet       string   `json:"subnet"`
	Gateway      string   `json:"gateway,omitempty"`
	IPRange      string   `json:"ipRange,omitempty"`
	RouteCIDR    string   `json:"routeCidr,omitempty"`
	DynamicCIDRs []string `json:"dynamicCidrs,omitempty"`
	HostIP       string   `json:"hostIp"`
	HostAccess   bool     `json:"hostAccess"`
	CreatedAt    string   `json:"createdAt"`
}

type MacvlanState struct {
	Version int            `json:"version"`
	Entries []MacvlanEntry `json:"entries"`
}

type MacvlanParent struct {
	Name             string `json:"name"`
	Driver           string `json:"driver,omitempty"`
	MAC              string `json:"mac,omitempty"`
	SpeedMbps        int    `json:"speedMbps,omitempty"`
	State            string `json:"state"`
	IPv4             string `json:"ipv4,omitempty"`
	Subnet           string `json:"subnet,omitempty"`
	Gateway          string `json:"gateway,omitempty"`
	SuggestedIPRange string `json:"suggestedIpRange,omitempty"`
	DefaultRoute     bool   `json:"defaultRoute,omitempty"`
	ShimName         string `json:"shimName"`
}

type MacvlanSyncRequest struct {
	NetworkName string `json:"networkName"`
	Parent      string `json:"parent"`
	Mode        string `json:"mode,omitempty"` // "range" | "dynamic"
	Subnet      string `json:"subnet"`
	Gateway     string `json:"gateway,omitempty"`
	IPRange     string `json:"ipRange,omitempty"`
	HostAccess  bool   `json:"hostAccess"`
}

type MacvlanRemoveRequest struct {
	NetworkName string `json:"networkName"`
}

type MacvlanStatus struct {
	Entries        []MacvlanEntry  `json:"entries"`
	Parents        []MacvlanParent `json:"parents"`
	ArptablesReady bool            `json:"arptablesReady"`
	ModuleReady    bool            `json:"moduleReady"`
	Notice         string          `json:"notice,omitempty"`
}

// ---- Disks ----

type DiskPartition struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	SizeBytes  uint64 `json:"sizeBytes"`
	FSType     string `json:"fsType,omitempty"`
	Label      string `json:"label,omitempty"`
	UUID       string `json:"uuid,omitempty"`
	MountPoint string `json:"mountPoint,omitempty"`
	Managed    bool   `json:"managed,omitempty"`
	Protected  bool   `json:"protected,omitempty"`
	ProtectWhy string `json:"protectWhy,omitempty"`
}

type SMARTAttribute struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Raw       string `json:"raw"`
	Value     int    `json:"value,omitempty"`
	Worst     int    `json:"worst,omitempty"`
	Threshold int    `json:"threshold,omitempty"`
}

type SMARTDetail struct {
	PowerCycles    *uint64          `json:"cycles,omitempty"`
	Pending        *uint64          `json:"pending,omitempty"`
	Written        *uint64          `json:"written,omitempty"`
	Tests          []string         `json:"tests,omitempty"`
	Device         string           `json:"device"`
	Available      bool             `json:"available"`
	Standby        bool             `json:"standby,omitempty"`
	Health         string           `json:"health,omitempty"` // PASSED | FAILED | UNKNOWN
	Model          string           `json:"model,omitempty"`
	Serial         string           `json:"serial,omitempty"`
	Protocol       string           `json:"protocol,omitempty"`
	TempC          *float64         `json:"tempC,omitempty"`
	PowerOnHours   *uint64          `json:"powerOnHours,omitempty"`
	PercentUsed    *int             `json:"percentUsed,omitempty"`
	MediaErrors    *uint64          `json:"mediaErrors,omitempty"`
	Reallocated    *uint64          `json:"reallocated,omitempty"`
	Attributes     []SMARTAttribute `json:"attributes,omitempty"`
	SelfTestStatus string           `json:"selfTestStatus,omitempty"`
	Error          string           `json:"error,omitempty"`
}

type DiskDevice struct {
	Smart           *SMARTDetail    `json:"smart,omitempty"`
	SleepMinutes    *int            `json:"sleepMinutes,omitempty"`
	Name            string          `json:"name"`
	Path            string          `json:"path"`
	Model           string          `json:"model"`
	Serial          string          `json:"serial,omitempty"`
	Kind            string          `json:"kind"` // NVMe | SSD | HDD
	SizeBytes       uint64          `json:"sizeBytes"`
	TempC           *float64        `json:"tempC,omitempty"`
	Health          string          `json:"health,omitempty"`
	PowerOnHours    *uint64         `json:"powerOnHours,omitempty"`
	PercentUsed     *int            `json:"percentUsed,omitempty"`
	Standby         bool            `json:"standby,omitempty"`
	Protected       bool            `json:"protected"`
	ProtectReason   string          `json:"protectReason,omitempty"`
	Idle            bool            `json:"idle"`
	Partitions      []DiskPartition `json:"partitions"`
	ManagedMountIDs []string        `json:"managedMountIds,omitempty"`
}

type ManagedMount struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	DeviceUUID string `json:"deviceUuid"`
	PartPath   string `json:"partPath,omitempty"`
	DiskName   string `json:"diskName,omitempty"`
	FSType     string `json:"fsType"` // ext4 | xfs
	Label      string `json:"label,omitempty"`
	MountPoint string `json:"mountPoint"`
	Options    string `json:"options"`
	Mounted    bool   `json:"mounted"`
	TotalBytes uint64 `json:"totalBytes,omitempty"`
	UsedBytes  uint64 `json:"usedBytes,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

type MergerFSPool struct {
	BranchUUIDs  map[string]string `json:"branchUUIDs,omitempty"`
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Branches     []string          `json:"branches"`
	MountPoint   string            `json:"mountPoint"`
	CreatePolicy string            `json:"createPolicy"` // epmfs | mfs | ff | lfs | lus | pfrd | rand
	MinFreeSpace string            `json:"minFreeSpace"` // e.g. 4G
	Options      string            `json:"options"`
	Mounted      bool              `json:"mounted"`
	TotalBytes   uint64            `json:"totalBytes,omitempty"`
	UsedBytes    uint64            `json:"usedBytes,omitempty"`
	CreatedAt    string            `json:"createdAt"`
}

type MergerFSSaveRequest struct {
	ID           string   `json:"id,omitempty"`
	Branches     []string `json:"branches"`
	MountPoint   string   `json:"mountPoint"`
	CreatePolicy string   `json:"createPolicy"`
	MinFreeSpace string   `json:"minFreeSpace,omitempty"`
	MountNow     bool     `json:"mountNow"`
}

type MergerFSUnmountRequest struct {
	ID     string `json:"id"`
	Remove bool   `json:"remove,omitempty"`
}

type StorageState struct {
	Version       int            `json:"version"`
	Mounts        []ManagedMount `json:"mounts"`
	MergerFSPools []MergerFSPool `json:"mergerfsPools,omitempty"`
}

type DiskOverview struct {
	Disks           []DiskDevice   `json:"disks"`
	ManagedMounts   []ManagedMount `json:"managedMounts"`
	MergerFSPools   []MergerFSPool `json:"mergerfsPools"`
	SmartctlReady   bool           `json:"smartctlReady"`
	FormatReady     bool           `json:"formatReady"`
	MergerFSReady   bool           `json:"mergerfsReady"`
	HelperConnected bool           `json:"helperConnected"`
	SupportedFS     []string       `json:"supportedFs"`
	Notice          string         `json:"notice,omitempty"`
}

type DiskInitRequest struct {
	Instance    string `json:"instance,omitempty"`
	Device      string `json:"device"` // e.g. /dev/sda
	FSType      string `json:"fsType"` // ext4 | xfs
	Label       string `json:"label,omitempty"`
	MountPoint  string `json:"mountPoint"` // under /srv/pools/<name> or /mnt/<name>
	ConfirmName string `json:"confirmName,omitempty"`
	DryRun      bool   `json:"dryRun,omitempty"`
}

type DiskInitPlan struct {
	Instance   string   `json:"instance"`
	Device     string   `json:"device"`
	Model      string   `json:"model,omitempty"`
	Serial     string   `json:"serial,omitempty"`
	SizeBytes  uint64   `json:"sizeBytes"`
	FSType     string   `json:"fsType"`
	Label      string   `json:"label,omitempty"`
	MountPoint string   `json:"mountPoint"`
	Steps      []string `json:"steps"`
}

type DiskInitResult struct {
	Mount  ManagedMount `json:"mount"`
	Output string       `json:"output"`
}

type DiskUnmountRequest struct {
	ID     string `json:"id"`
	Remove bool   `json:"remove,omitempty"`
}

type DiskSelfTestRequest struct {
	Device string `json:"device"`
	Mode   string `json:"mode"` // short | long
}

type MountEntry struct {
	Source  string
	Target  string
	FSType  string
	Options string
}

// ---- NixOS System / Generations / Power ----

type SystemGitInfo struct {
	IsRepo       bool     `json:"isRepo"`
	Branch       string   `json:"branch,omitempty"`
	Commit       string   `json:"commit,omitempty"`
	CommitDate   string   `json:"commitDate,omitempty"`
	LastMessage  string   `json:"lastMessage,omitempty"`
	RemoteURL    string   `json:"remoteUrl,omitempty"`
	Dirty        bool     `json:"dirty"`
	ChangedFiles []string `json:"changedFiles,omitempty"`
}

type SystemGeneration struct {
	Number        int    `json:"number"`
	Date          string `json:"date"`
	NixOSVersion  string `json:"nixosVersion,omitempty"`
	KernelVersion string `json:"kernelVersion,omitempty"`
	ConfigRev     string `json:"configRev,omitempty"`
	Current       bool   `json:"current"`
	StorePath     string `json:"storePath,omitempty"`
}

type SystemJobState struct {
	ID                string   `json:"id,omitempty"`
	Mode              string   `json:"mode,omitempty"`
	Status            string   `json:"status"` // idle | running | success | error
	Stage             string   `json:"stage,omitempty"`
	StartedAt         string   `json:"startedAt,omitempty"`
	FinishedAt        string   `json:"finishedAt,omitempty"`
	ExitCode          *int     `json:"exitCode,omitempty"`
	Error             string   `json:"error,omitempty"`
	TargetGen         int      `json:"targetGen,omitempty"`
	ResultPath        string   `json:"resultPath,omitempty"`
	DiffSummary       string   `json:"diffSummary,omitempty"`
	PreflightWarnings []string `json:"preflightWarnings,omitempty"`
	LogTail           []string `json:"logTail,omitempty"`
	Unit              string   `json:"unit,omitempty"`
}

type SystemPowerState struct {
	Pending       bool   `json:"pending"`
	Action        string `json:"action,omitempty"` // reboot | poweroff
	ExecuteAtUnix int64  `json:"executeAtUnix,omitempty"`
	RemainingSec  int    `json:"remainingSec,omitempty"`
}

type SystemFlakeInfo struct {
	NixpkgsURL   string `json:"nixpkgsUrl,omitempty"`
	Mode         string `json:"mode,omitempty"` // channel | pinned | unknown
	Channel      string `json:"channel,omitempty"`
	LockedRev    string `json:"lockedRev,omitempty"`
	LockedDate   string `json:"lockedDate,omitempty"`
	StateVersion string `json:"stateVersion,omitempty"`
}

type SystemOverview struct {
	Hostname        string             `json:"hostname"`
	NixOSVersion    string             `json:"nixosVersion,omitempty"`
	KernelVersion   string             `json:"kernelVersion,omitempty"`
	UptimeSec       int64              `json:"uptimeSec"`
	ActiveGen       int                `json:"activeGen"`
	RootTotalBytes  uint64             `json:"rootTotalBytes"`
	RootUsedBytes   uint64             `json:"rootUsedBytes"`
	RootFreeBytes   uint64             `json:"rootFreeBytes"`
	FlakeRoot       string             `json:"flakeRoot"`
	FlakeAttr       string             `json:"flakeAttr"`
	Flake           SystemFlakeInfo    `json:"flake"`
	Git             SystemGitInfo      `json:"git"`
	Generations     []SystemGeneration `json:"generations"`
	Job             SystemJobState     `json:"job"`
	Power           SystemPowerState   `json:"power"`
	Tools           map[string]bool    `json:"tools"`
	HelperConnected bool               `json:"helperConnected"`
	ActionReady     bool               `json:"actionReady"`
	Notice          string             `json:"notice,omitempty"`
}

type SystemUpgradeRequest struct {
	Mode    string `json:"mode"` // pull | update | build | pull_build | pull_switch | update_switch | switch | set_channel_build | set_channel
	Channel string `json:"channel,omitempty"`
	Confirm string `json:"confirm,omitempty"`
}

type SystemRollbackRequest struct {
	Generation int    `json:"generation,omitempty"` // 0 = previous (--rollback)
	Confirm    string `json:"confirm"`
}

type SystemDiffRequest struct {
	From int `json:"from"`
	To   int `json:"to,omitempty"` // 0 = current
}

type SystemDiffResult struct {
	From     int    `json:"from"`
	To       int    `json:"to"`
	FromPath string `json:"fromPath"`
	ToPath   string `json:"toPath"`
	Tool     string `json:"tool"`
	Output   string `json:"output"`
}

type SystemGCRequest struct {
	OlderThanDays int    `json:"olderThanDays"`
	Confirm       string `json:"confirm"`
}

type SystemPowerRequest struct {
	Action  string `json:"action"` // reboot | poweroff | cancel
	Confirm string `json:"confirm,omitempty"`
	Force   bool   `json:"force,omitempty"` // honored only for trusted ups-monitor poweroff
}
