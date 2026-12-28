package syshelper

// The client selects an observed partition, never a device path, driver or mount option.
type MediaRequest struct {
	Action   string `json:"action"`
	ID       string `json:"id,omitempty"`
	Instance string `json:"instance,omitempty"`
	Name     string `json:"name,omitempty"`
	Writable bool   `json:"writable,omitempty"`
	Auto     bool   `json:"auto,omitempty"`
}

type MediaVolume struct {
	ID         string `json:"id"`
	Instance   string `json:"instance"`
	Disk       string `json:"disk"`
	Device     string `json:"device"`
	Model      string `json:"model"`
	UUID       string `json:"uuid"`
	Label      string `json:"label"`
	FS         string `json:"fs"`
	Size       uint64 `json:"size"`
	External   bool   `json:"external"`
	Speed      string `json:"speed,omitempty"`
	MountPoint string `json:"mountPoint"`
	Name       string `json:"name"`
	Auto       bool   `json:"auto"`
	Writable   bool   `json:"writable"`
	ReadOnly   bool   `json:"readOnly"`
	Mounted    bool   `json:"mounted"`
	CanTrust   bool   `json:"canTrust"`
	Reason     string `json:"reason,omitempty"`
	Warning    string `json:"warning,omitempty"`
	Offline    bool   `json:"offline,omitempty"`
}
