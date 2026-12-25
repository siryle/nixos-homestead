package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// HardwareInfo summarizes host CPU, thermal, fan, and physical disk metrics
// for the admin-only runtime status card. Fields are omitted or nil when the
// platform or runtime privileges do not expose them.
type HardwareInfo struct {
	CPUModel   string     `json:"cpuModel,omitempty"`
	CPUCores   int        `json:"cpuCores,omitempty"`
	CPUThreads int        `json:"cpuThreads,omitempty"`
	CPUTempC   *float64   `json:"cpuTempC,omitempty"`
	Fans       []FanInfo  `json:"fans,omitempty"`
	Disks      []DiskInfo `json:"disks,omitempty"`
	Demo       bool       `json:"demo,omitempty"`
}

// FanInfo represents a single hardware fan speed sensor in RPM.
type FanInfo struct {
	Label string `json:"label"`
	RPM   int    `json:"rpm"`
}

// DiskInfo represents a physical block device model, capacity, and optional temperature.
type DiskInfo struct {
	Device    string   `json:"device"`
	Model     string   `json:"model"`
	Kind      string   `json:"kind,omitempty"`
	SizeBytes uint64   `json:"sizeBytes,omitempty"`
	TempC     *float64 `json:"tempC,omitempty"`
}

func (s *Server) handleHardware(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Demo {
		cpuTemp := 42.0
		nvmeTemp := 38.0
		hddTemp := 34.0
		writeJSON(w, http.StatusOK, HardwareInfo{
			CPUModel: "Intel(R) Core(TM) i5-13500",
			CPUCores: 14, CPUThreads: 20,
			CPUTempC: &cpuTemp,
			Fans: []FanInfo{
				{Label: "fan1", RPM: 1180},
				{Label: "fan2", RPM: 920},
			},
			Disks: []DiskInfo{
				{Device: "/dev/nvme0n1", Model: "Samsung SSD 980 PRO 1TB", Kind: "NVMe", SizeBytes: 1000204886016, TempC: &nvmeTemp},
				{Device: "/dev/sda", Model: "WDC WD80EFZZ-68BTXN0", Kind: "HDD", SizeBytes: 8001563222016, TempC: &hddTemp},
			},
			Demo: true,
		})
		return
	}
	writeJSON(w, http.StatusOK, collectHardware(r.Context()))
}

// parseCPUModel extracts a readable processor model name from Linux /proc/cpuinfo.
func parseCPUModel(content string) string {
	var fallback string
	for _, line := range strings.Split(content, "\n") {
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		if val == "" {
			continue
		}
		if key == "model name" {
			return val
		}
		if fallback == "" && (key == "cpu model" || key == "hardware") {
			fallback = val
		}
	}
	return fallback
}

// parseMillidegrees validates and converts a Linux sysfs temperature reading
// (millidegrees Celsius) into Celsius.
func parseMillidegrees(raw string) (float64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	c := float64(v) / 1000.0
	if c <= -40 || c >= 150 {
		return 0, false
	}
	return c, true
}

func isPhysicalDiskName(name string) bool {
	if name == "" {
		return false
	}
	if strings.HasPrefix(name, "loop") ||
		strings.HasPrefix(name, "ram") ||
		strings.HasPrefix(name, "dm-") ||
		strings.HasPrefix(name, "zram") ||
		strings.HasPrefix(name, "sr") ||
		strings.HasPrefix(name, "md") {
		return false
	}
	return strings.HasPrefix(name, "nvme") ||
		strings.HasPrefix(name, "sd") ||
		strings.HasPrefix(name, "vd") ||
		strings.HasPrefix(name, "hd")
}

func diskKind(name, rotationalRaw string) string {
	if strings.HasPrefix(name, "nvme") {
		return "NVMe"
	}
	switch strings.TrimSpace(rotationalRaw) {
	case "0":
		return "SSD"
	case "1":
		return "HDD"
	default:
		return ""
	}
}

func parseBlockSizeBytes(raw string) uint64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	sectors, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || sectors == 0 {
		return 0
	}
	// Linux /sys/block/<dev>/size is always reported in 512-byte sectors.
	const sectorSize = 512
	if sectors > ^uint64(0)/sectorSize {
		return 0
	}
	return sectors * sectorSize
}

func readTrimmedFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func cpuHwmonPriority(name string) int {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "coretemp":
		return 10
	case "k10temp", "zenpower":
		return 10
	case "cpu_thermal", "soc_thermal", "x86_pkg_temp":
		return 8
	case "acpitz":
		return 4
	default:
		return 0
	}
}

func cpuTempLabelPriority(label string) int {
	l := strings.ToLower(strings.TrimSpace(label))
	switch {
	case strings.Contains(l, "package"):
		return 10
	case l == "tctl" || l == "tdie":
		return 10
	case strings.Contains(l, "cpu"):
		return 8
	case strings.HasPrefix(l, "core"):
		return 5
	default:
		return 1
	}
}

// collectHardwareFromRoot parses Linux /proc and /sys files relative to root
// (pass "/" in production, or a tempdir fixture in tests).
func collectHardwareFromRoot(root string) HardwareInfo {
	var info HardwareInfo
	info.CPUModel = parseCPUModel(readTrimmedFile(filepath.Join(root, "proc", "cpuinfo")))
	info.CPUCores, info.CPUThreads = readCPUTopology(root)

	// 1. CPU temperature & fans from /sys/class/hwmon
	bestTempScore := 0
	hwmonEntries, _ := os.ReadDir(filepath.Join(root, "sys", "class", "hwmon"))
	sort.Slice(hwmonEntries, func(i, j int) bool { return hwmonEntries[i].Name() < hwmonEntries[j].Name() })

	var fans []FanInfo
	for _, entry := range hwmonEntries {
		dir := filepath.Join(root, "sys", "class", "hwmon", entry.Name())
		driver := readTrimmedFile(filepath.Join(dir, "name"))
		driverScore := cpuHwmonPriority(driver)

		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
		for _, f := range files {
			fname := f.Name()
			if driverScore > 0 && strings.HasPrefix(fname, "temp") && strings.HasSuffix(fname, "_input") {
				if c, ok := parseMillidegrees(readTrimmedFile(filepath.Join(dir, fname))); ok {
					base := strings.TrimSuffix(fname, "_input")
					label := readTrimmedFile(filepath.Join(dir, base+"_label"))
					score := driverScore*100 + cpuTempLabelPriority(label)
					if score > bestTempScore {
						bestTempScore = score
						v := c
						info.CPUTempC = &v
					}
				}
			}
			if strings.HasPrefix(fname, "fan") && strings.HasSuffix(fname, "_input") {
				raw := readTrimmedFile(filepath.Join(dir, fname))
				rpm, err := strconv.Atoi(raw)
				if err != nil || rpm < 0 {
					continue
				}
				base := strings.TrimSuffix(fname, "_input")
				label := readTrimmedFile(filepath.Join(dir, base+"_label"))
				if label == "" {
					label = base
				}
				fans = append(fans, FanInfo{Label: label, RPM: rpm})
			}
		}
	}

	// Keep active fans first so primary display prioritizes spinning fans.
	sort.SliceStable(fans, func(i, j int) bool {
		if (fans[i].RPM > 0) != (fans[j].RPM > 0) {
			return fans[i].RPM > 0
		}
		return fans[i].Label < fans[j].Label
	})
	info.Fans = fans

	// 2. Fallback CPU temperature from /sys/class/thermal/thermal_zone*
	if info.CPUTempC == nil {
		zones, _ := os.ReadDir(filepath.Join(root, "sys", "class", "thermal"))
		sort.Slice(zones, func(i, j int) bool { return zones[i].Name() < zones[j].Name() })
		bestZoneScore := 0
		for _, z := range zones {
			if !strings.HasPrefix(z.Name(), "thermal_zone") {
				continue
			}
			dir := filepath.Join(root, "sys", "class", "thermal", z.Name())
			ztype := strings.ToLower(readTrimmedFile(filepath.Join(dir, "type")))
			score := 0
			switch {
			case ztype == "x86_pkg_temp", ztype == "cpu-thermal", ztype == "cpu_thermal":
				score = 10
			case strings.Contains(ztype, "cpu"), strings.Contains(ztype, "pkg"), strings.Contains(ztype, "soc"):
				score = 6
			case ztype == "acpitz":
				score = 2
			}
			if score <= bestZoneScore {
				continue
			}
			if c, ok := parseMillidegrees(readTrimmedFile(filepath.Join(dir, "temp"))); ok {
				bestZoneScore = score
				v := c
				info.CPUTempC = &v
			}
		}
	}

	// 3. Physical disks from /sys/block
	blockEntries, _ := os.ReadDir(filepath.Join(root, "sys", "block"))
	sort.Slice(blockEntries, func(i, j int) bool { return blockEntries[i].Name() < blockEntries[j].Name() })
	for _, entry := range blockEntries {
		name := entry.Name()
		if !isPhysicalDiskName(name) {
			continue
		}
		dir := filepath.Join(root, "sys", "block", name)
		model := readTrimmedFile(filepath.Join(dir, "device", "model"))
		if model == "" {
			// Skip virtual/empty block placeholders with no reported model.
			continue
		}
		kind := diskKind(name, readTrimmedFile(filepath.Join(dir, "queue", "rotational")))
		var temp *float64
		if t, ok := readDeviceHwmonTemp(filepath.Join(dir, "device", "hwmon")); ok {
			v := t
			temp = &v
		} else if t, ok := readDeviceHwmonTemp(filepath.Join(dir, "device")); ok {
			// On NVMe devices, hwmonN lives directly under /sys/block/nvmeXnY/device/
			// instead of inside a device/hwmon/ subdirectory.
			v := t
			temp = &v
		} else if t, ok := readDeviceHwmonTemp(filepath.Join(dir, "hwmon")); ok {
			v := t
			temp = &v
		}
		sizeBytes := parseBlockSizeBytes(readTrimmedFile(filepath.Join(dir, "size")))
		info.Disks = append(info.Disks, DiskInfo{
			Device:    "/dev/" + name,
			Model:     model,
			Kind:      kind,
			SizeBytes: sizeBytes,
			TempC:     temp,
		})
	}
	return info
}

// Count unique package/core pairs, not logical processors. Missing topology
// remains unknown rather than presenting thread count as physical core count.
func readCPUTopology(root string) (int, int) {
	cores, threads := map[string]bool{}, 0
	complete := true
	entries, _ := filepath.Glob(filepath.Join(root, "sys/devices/system/cpu/cpu[0-9]*"))
	for _, dir := range entries {
		if _, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(dir), "cpu")); err != nil {
			continue
		}
		if readTrimmedFile(filepath.Join(dir, "online")) == "0" {
			continue
		}
		threads++
		pkg, core := readTrimmedFile(filepath.Join(dir, "topology/physical_package_id")), readTrimmedFile(filepath.Join(dir, "topology/core_id"))
		p, pe := strconv.Atoi(pkg)
		c, ce := strconv.Atoi(core)
		if pe != nil || ce != nil || p < 0 || c < 0 {
			complete = false
			continue
		}
		cores[pkg+":"+core] = true
	}
	if threads > 0 && complete {
		return len(cores), threads
	}
	procCores, processors := map[string]bool{}, map[string]bool{}
	procComplete := true
	for _, block := range strings.Split(readTrimmedFile(filepath.Join(root, "proc/cpuinfo")), "\n\n") {
		fields := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			key, val, ok := strings.Cut(line, ":")
			if ok {
				fields[strings.TrimSpace(key)] = strings.TrimSpace(val)
			}
		}
		id, err := strconv.Atoi(fields["processor"])
		if err != nil || id < 0 {
			continue
		}
		processors[fields["processor"]] = true
		pkg, pe := strconv.Atoi(fields["physical id"])
		core, ce := strconv.Atoi(fields["core id"])
		if pe != nil || ce != nil || pkg < 0 || core < 0 {
			procComplete = false
			continue
		}
		procCores[fields["physical id"]+":"+fields["core id"]] = true
	}
	if threads == 0 {
		threads = len(processors)
	}
	if procComplete && len(processors) > 0 && len(processors) == threads {
		return len(procCores), threads
	}
	return 0, threads
}

func readDeviceHwmonTemp(hwmonDir string) (float64, bool) {
	entries, err := os.ReadDir(hwmonDir)
	if err != nil {
		return 0, false
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "hwmon") {
			continue
		}
		if c, ok := parseMillidegrees(readTrimmedFile(filepath.Join(hwmonDir, e.Name(), "temp1_input"))); ok {
			return c, true
		}
	}
	return 0, false
}

// parseSmartctlTemp extracts the current drive temperature (Celsius) from
// `smartctl -j -A` JSON output.
func parseSmartctlTemp(data []byte) (float64, bool) {
	if len(data) == 0 {
		return 0, false
	}
	var payload struct {
		Temperature struct {
			Current *float64 `json:"current"`
		} `json:"temperature"`
	}
	if err := json.Unmarshal(data, &payload); err != nil || payload.Temperature.Current == nil {
		return 0, false
	}
	c := *payload.Temperature.Current
	if c <= -40 || c >= 150 {
		return 0, false
	}
	return c, true
}
