package stackpier

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"
)

type Stack struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Icon            string   `json:"icon"`
	Color           string   `json:"color"`
	Status          string   `json:"status"`
	Services        int      `json:"services"`
	Running         int      `json:"running"`
	CPU             *float64 `json:"cpu"`
	Memory          *float64 `json:"memory"`
	Ports           []string `json:"ports"`
	Images          []string `json:"images"`
	Managed         bool     `json:"managed"`
	UpdatedAt       string   `json:"updatedAt"`
	UpdateAvailable bool     `json:"updateAvailable"`
	ComposeFile     string   `json:"composeFile"`
	Compose         string   `json:"compose,omitempty"`
	Env             string   `json:"env,omitempty"`
	CanUpdate       bool     `json:"canUpdate"`
	UpdateError     string   `json:"updateError,omitempty"`
}

type Mount struct {
	Type        string `json:"Type"`
	Name        string `json:"Name"`
	Source      string `json:"Source,omitempty"`
	Destination string `json:"Destination,omitempty"`
}

type ContainerNetwork struct {
	Name      string `json:"name"`
	Driver    string `json:"driver,omitempty"`
	IPAddress string `json:"ipAddress,omitempty"`
	PrefixLen int    `json:"prefixLen,omitempty"`
	Gateway   string `json:"gateway,omitempty"`
}

type Container struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Image        string             `json:"image"`
	Stack        string             `json:"stack"`
	Service      string             `json:"service,omitempty"`
	OneOff       bool               `json:"oneOff,omitempty"`
	State        string             `json:"state"`
	Status       string             `json:"status"`
	Ports        string             `json:"ports"`
	PortMappings []PortMapping      `json:"portMappings"`
	Networks     []ContainerNetwork `json:"networks,omitempty"`
	CPU          *float64           `json:"cpu"`
	Memory       *float64           `json:"memory"`
	ImageID      string             `json:"imageId,omitempty"`
	Mounts       []Mount            `json:"mounts,omitempty"`
}

type PortMapping struct {
	HostPort      string `json:"hostPort"`
	ContainerPort string `json:"containerPort"`
	Protocol      string `json:"protocol"`
	LocalOnly     bool   `json:"localOnly"`
	HostIP        string `json:"hostIp,omitempty"`
	Ambiguous     bool   `json:"ambiguous,omitempty"`
}

type Image struct {
	ID         string  `json:"id"`
	Repository string  `json:"repository"`
	Tag        string  `json:"tag"`
	Size       float64 `json:"size"`
	Created    string  `json:"created"`
	InUse      bool    `json:"inUse"`
}

type Network struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Driver       string   `json:"driver"`
	Scope        string   `json:"scope"`
	Subnet       string   `json:"subnet"`
	Gateway      string   `json:"gateway,omitempty"`
	IPRange      string   `json:"ipRange,omitempty"`
	Mode         string   `json:"mode,omitempty"` // "range" | "dynamic"
	DynamicCIDRs []string `json:"dynamicCidrs,omitempty"`
	Parent       string   `json:"parent,omitempty"`
	HostAccess   bool     `json:"hostAccess,omitempty"`
	ShimName     string   `json:"shimName,omitempty"`
	Containers   int      `json:"containers"`
}

type NetworkCreateRequest struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver,omitempty"` // "" | "bridge" | "macvlan"
	Mode       string            `json:"mode,omitempty"`   // "range" | "dynamic"
	Parent     string            `json:"parent,omitempty"`
	Subnet     string            `json:"subnet,omitempty"`
	Gateway    string            `json:"gateway,omitempty"`
	IPRange    string            `json:"ipRange,omitempty"`
	HostAccess bool              `json:"hostAccess,omitempty"`
	AuxAddress map[string]string `json:"-"`
}

type MacvlanHostInfo struct {
	NetworkName  string   `json:"networkName"`
	Parent       string   `json:"parent"`
	ShimName     string   `json:"shimName"`
	Mode         string   `json:"mode,omitempty"`
	Subnet       string   `json:"subnet"`
	Gateway      string   `json:"gateway,omitempty"`
	IPRange      string   `json:"ipRange,omitempty"`
	RouteCIDR    string   `json:"routeCidr,omitempty"`
	DynamicCIDRs []string `json:"dynamicCidrs,omitempty"`
	HostIP       string   `json:"hostIp"`
	HostAccess   bool     `json:"hostAccess"`
}

type MacvlanParentInfo struct {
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

type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
	InUse      bool   `json:"inUse"`
}

type Info struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	OS          string   `json:"os"`
	Arch        string   `json:"arch"`
	CPUs        int      `json:"cpus"`
	TotalMemory float64  `json:"totalMemory"`
	UsedMemory  *float64 `json:"usedMemory"`
	CPU         *float64 `json:"cpu"`
	Uptime      string   `json:"uptime,omitempty"`
	Connected   bool     `json:"connected"`
	Error       string   `json:"error,omitempty"`
}

type Freshness struct {
	UpdatedAt  string  `json:"updatedAt"`
	Stale      bool    `json:"stale"`
	Refreshing bool    `json:"refreshing"`
	Error      *string `json:"error"`
}

type Sampling struct {
	UpdatedAt  *string `json:"updatedAt"`
	Refreshing bool    `json:"refreshing"`
	Error      *string `json:"error"`
}

type Snapshot struct {
	Info       Info                `json:"info"`
	Stacks     []Stack             `json:"stacks"`
	Containers []Container         `json:"containers"`
	Images     []Image             `json:"images"`
	Networks   []Network           `json:"networks"`
	Volumes    []Volume            `json:"volumes"`
	Freshness  *Freshness          `json:"freshness,omitempty"`
	Sampling   map[string]Sampling `json:"sampling,omitempty"`
}

func emptySnapshot() Snapshot {
	return Snapshot{Stacks: []Stack{}, Containers: []Container{}, Images: []Image{}, Networks: []Network{}, Volumes: []Volume{}}
}

type Task struct {
	logFailed  bool
	outputSeq  uint64
	outputBuf  *tailWriter
	ID         string `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Output     string `json:"output"`
	CreatedAt  string `json:"createdAt"`
	FinishedAt string `json:"finishedAt,omitempty"`
}

type TaskSummary struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	CreatedAt  string `json:"createdAt"`
	FinishedAt string `json:"finishedAt,omitempty"`
}

type Backup struct {
	AutomaticStack string   `json:"automaticStack,omitempty"`
	Skipped        []string `json:"skipped,omitempty"`
	Encrypted      bool     `json:"encrypted,omitempty"`
	Hot            bool     `json:"hot,omitempty"`
	ExcludedMounts []string `json:"excludedMounts,omitempty"`
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`
	Size           int64    `json:"size"`
	CreatedAt      string   `json:"createdAt"`
	Stacks         int      `json:"stacks,omitempty"`
	Volume         string   `json:"volume,omitempty"`
	SHA256         string   `json:"sha256"`
}

type Activity struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Kind   string `json:"kind"`
	At     string `json:"at"`
}

type Settings struct {
	HostLabel                string   `json:"hostLabel"`
	BackupSchedule           string   `json:"backupSchedule"`
	UpdateCheckSchedule      string   `json:"updateCheckSchedule"`
	AutoUpdateSchedule       string   `json:"autoUpdateSchedule"`
	AutoUpdateBlacklist      []string `json:"autoUpdateBlacklist"`
	LastScheduledBackup      string   `json:"lastScheduledBackup,omitempty"`
	LastScheduledUpdateCheck string   `json:"lastScheduledUpdateCheck,omitempty"`
	LastScheduledAutoUpdate  string   `json:"lastScheduledAutoUpdate,omitempty"`
}

type Updates struct {
	CheckedAt *string           `json:"checkedAt"`
	Updates   map[string]bool   `json:"updates"`
	Errors    map[string]string `json:"errors"`
}

type RegistryAccount struct {
	Server   string `json:"server"`
	Username string `json:"username,omitempty"`
}

type RegistryStatus struct {
	Configured bool              `json:"configured"`
	Persisted  bool              `json:"persisted"`
	ReadOnly   bool              `json:"readOnly,omitempty"`
	Accounts   []RegistryAccount `json:"accounts"`
}

type database struct {
	Tasks    []*Task    `json:"tasks"`
	Backups  []Backup   `json:"backups"`
	Events   []Activity `json:"events"`
	Updates  Updates    `json:"updates"`
	Settings Settings   `json:"settings"`
	Demo     *Snapshot  `json:"demo,omitempty"`
}

type configEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Compose     string `json:"compose"`
	Env         string `json:"env"`
}

func (entry *configEntry) UnmarshalJSON(data []byte) error {
	var input struct {
		Name        string  `json:"name"`
		Description string  `json:"description"`
		Compose     *string `json:"compose"`
		Env         *string `json:"env"`
	}
	if err := json.Unmarshal(data, &input); err != nil {
		return err
	}
	if input.Compose == nil || input.Env == nil {
		return errors.New("备份的 Compose 或环境变量格式无效")
	}
	*entry = configEntry{input.Name, input.Description, *input.Compose, *input.Env}
	return nil
}

type configBackup struct {
	Format    string        `json:"format"`
	CreatedAt string        `json:"createdAt"`
	Stacks    []configEntry `json:"stacks"`
}

func timestamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
func now() string                  { return timestamp(time.Now()) }
func ptr[T any](v T) *T            { return &v }
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func cloneFloatPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneStack(s Stack) Stack {
	s.CPU = cloneFloatPtr(s.CPU)
	s.Memory = cloneFloatPtr(s.Memory)
	s.Ports = slices.Clone(s.Ports)
	s.Images = slices.Clone(s.Images)
	return s
}

func cloneStacks(items []Stack) []Stack {
	if items == nil {
		return nil
	}
	out := make([]Stack, len(items))
	for i, s := range items {
		out[i] = cloneStack(s)
	}
	return out
}

func cloneContainer(c Container) Container {
	c.PortMappings = slices.Clone(c.PortMappings)
	c.Networks = slices.Clone(c.Networks)
	c.CPU = cloneFloatPtr(c.CPU)
	c.Memory = cloneFloatPtr(c.Memory)
	c.Mounts = slices.Clone(c.Mounts)
	return c
}

func cloneContainers(items []Container) []Container {
	if items == nil {
		return nil
	}
	out := make([]Container, len(items))
	for i, c := range items {
		out[i] = cloneContainer(c)
	}
	return out
}

func cloneSnapshot(s Snapshot) Snapshot {
	s.Info.UsedMemory = cloneFloatPtr(s.Info.UsedMemory)
	s.Info.CPU = cloneFloatPtr(s.Info.CPU)
	s.Stacks = cloneStacks(s.Stacks)
	s.Containers = cloneContainers(s.Containers)
	s.Images = slices.Clone(s.Images)
	s.Networks = slices.Clone(s.Networks)
	s.Volumes = slices.Clone(s.Volumes)
	if s.Freshness != nil {
		f := *s.Freshness
		f.Error = cloneStringPtr(f.Error)
		s.Freshness = &f
	}
	if s.Sampling != nil {
		out := make(map[string]Sampling, len(s.Sampling))
		for k, v := range s.Sampling {
			v.UpdatedAt = cloneStringPtr(v.UpdatedAt)
			v.Error = cloneStringPtr(v.Error)
			out[k] = v
		}
		s.Sampling = out
	}
	return s
}

func cloneBackups(items []Backup) []Backup {
	if items == nil {
		return nil
	}
	out := make([]Backup, len(items))
	for i, b := range items {
		b.Skipped = slices.Clone(b.Skipped)
		out[i] = b
	}
	return out
}

func cloneEvents(items []Activity) []Activity {
	return slices.Clone(items)
}

func cloneSettings(s Settings) Settings {
	s.AutoUpdateBlacklist = slices.Clone(s.AutoUpdateBlacklist)
	return s
}

func cloneUpdates(u Updates) Updates {
	u.CheckedAt = cloneStringPtr(u.CheckedAt)
	u.Updates = maps.Clone(u.Updates)
	u.Errors = maps.Clone(u.Errors)
	return u
}
