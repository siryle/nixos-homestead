package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ThrottlePolicy struct {
	BgNice     bool `json:"bgNice"`
	BgCPUQuota int  `json:"bgCpuQuota"` // 0 = unlimited, 10..100
	BgMemMiB   int  `json:"bgMemMiB"`   // 0 = unlimited, 256..8192
}

type ThrottleCapability struct {
	SystemdUserScope bool `json:"systemdUserScope"`
	NiceAvailable    bool `json:"niceAvailable"`
	IoniceAvailable  bool `json:"ioniceAvailable"`
}

var throttleProbeCache struct {
	mu      sync.Mutex
	checked time.Time
	cap     ThrottleCapability
}

func probeThrottleCapabilities() ThrottleCapability {
	throttleProbeCache.mu.Lock()
	defer throttleProbeCache.mu.Unlock()
	if !throttleProbeCache.checked.IsZero() && time.Since(throttleProbeCache.checked) < 10*time.Minute {
		return throttleProbeCache.cap
	}
	var cap ThrottleCapability
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("nice"); err == nil {
			cap.NiceAvailable = true
		}
		if _, err := exec.LookPath("ionice"); err == nil {
			cap.IoniceAvailable = true
		}
		if _, err := exec.LookPath("systemd-run"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := exec.CommandContext(ctx, "systemd-run", "--user", "--scope", "--quiet", "true").Run()
			cancel()
			cap.SystemdUserScope = err == nil
		}
	}
	throttleProbeCache.cap = cap
	throttleProbeCache.checked = time.Now()
	return cap
}

// wrapThrottledCommand wraps heavy background CLI commands (restic/rclone/ocr)
// with systemd-run --user --scope cgroup limits when supported, falling back to ionice/nice.
func wrapThrottledCommand(policy ThrottlePolicy, name string, args []string) (string, []string) {
	if runtime.GOOS != "linux" {
		return name, args
	}
	if !policy.BgNice && policy.BgCPUQuota <= 0 && policy.BgMemMiB <= 0 {
		return name, args
	}
	cap := probeThrottleCapabilities()
	if cap.SystemdUserScope && (policy.BgCPUQuota > 0 || policy.BgMemMiB > 0) {
		wrapArgs := []string{"--user", "--scope", "--quiet", "-p", "Nice=15", "-p", "IOSchedulingClass=idle"}
		if policy.BgCPUQuota >= 10 && policy.BgCPUQuota <= 100 {
			wrapArgs = append(wrapArgs, "-p", fmt.Sprintf("CPUQuota=%d%%", policy.BgCPUQuota))
		}
		if policy.BgMemMiB >= 256 && policy.BgMemMiB <= 8192 {
			wrapArgs = append(wrapArgs, "-p", fmt.Sprintf("MemoryHigh=%dM", policy.BgMemMiB))
		}
		wrapArgs = append(wrapArgs, "--", name)
		wrapArgs = append(wrapArgs, args...)
		return "systemd-run", wrapArgs
	}
	curName, curArgs := name, args
	if cap.NiceAvailable {
		curArgs = append([]string{"-n", "15", curName}, curArgs...)
		curName = "nice"
	}
	if cap.IoniceAvailable {
		curArgs = append([]string{"-c", "3", curName}, curArgs...)
		curName = "ionice"
	}
	return curName, curArgs
}

type ContainerMemoryAdvice struct {
	Name           string  `json:"name"`
	Stack          string  `json:"stack,omitempty"`
	State          string  `json:"state"`
	UsageBytes     int64   `json:"usageBytes"`
	LimitBytes     int64   `json:"limitBytes"`
	ReserveBytes   int64   `json:"reserveBytes,omitempty"`
	RecommendedMiB int64   `json:"recommendedMiB"`
	CPUPerc        string  `json:"cpuPerc,omitempty"`
	MemPerc        float64 `json:"memPerc"`
	OOMKilled      bool    `json:"oomKilled"`
	RestartCount   int     `json:"restartCount"`
	Unlimited      bool    `json:"unlimited"`
	Risk           string  `json:"risk"` // ok | warn | critical
}

type MemoryGovernanceReport struct {
	HostTotalBytes     int64                   `json:"hostTotalBytes"`
	HostAvailBytes     int64                   `json:"hostAvailBytes"`
	HostUsedBytes      int64                   `json:"hostUsedBytes"`
	HostSwapTotalBytes int64                   `json:"hostSwapTotalBytes"`
	HostSwapUsedBytes  int64                   `json:"hostSwapUsedBytes"`
	PressureSomeAvg10  float64                 `json:"pressureSomeAvg10"`
	PressureFullAvg10  float64                 `json:"pressureFullAvg10"`
	RunningContainers  int                     `json:"runningContainers"`
	UnlimitedCount     int                     `json:"unlimitedCount"`
	OOMKilledCount     int                     `json:"oomKilledCount"`
	SumUsageBytes      int64                   `json:"sumUsageBytes"`
	SumLimitBytes      int64                   `json:"sumLimitBytes"`
	OvercommitPct      float64                 `json:"overcommitPct"`
	Containers         []ContainerMemoryAdvice `json:"containers"`
	OOMEvents          []string                `json:"oomEvents"`
	Recommendations    []string                `json:"recommendations"`
	ThrottlePolicy     ThrottlePolicy          `json:"throttlePolicy"`
	ThrottleCapability ThrottleCapability      `json:"throttleCapability"`
}

func parseMeminfo() (total, avail, swapTotal, swapFree int64) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, 0, 0
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		bytesVal := v * 1024
		switch fields[0] {
		case "MemTotal:":
			total = bytesVal
		case "MemAvailable:":
			avail = bytesVal
		case "SwapTotal:":
			swapTotal = bytesVal
		case "SwapFree:":
			swapFree = bytesVal
		}
	}
	return total, avail, swapTotal, swapFree
}

func parseMemPSI() (some10, full10 float64) {
	raw, err := os.ReadFile("/proc/pressure/memory")
	if err != nil {
		return 0, 0
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		for _, tok := range strings.Fields(line) {
			if strings.HasPrefix(tok, "avg10=") {
				v, err := strconv.ParseFloat(strings.TrimPrefix(tok, "avg10="), 64)
				if err != nil {
					continue
				}
				if strings.HasPrefix(line, "some ") {
					some10 = v
				} else if strings.HasPrefix(line, "full ") {
					full10 = v
				}
			}
		}
	}
	return some10, full10
}

// parseDockerSize parses docker stats memory strings like "256.4MiB", "1.2GiB", "512kB".
func parseDockerSize(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" || s == "--" {
		return 0
	}
	units := []struct {
		suffix string
		mult   float64
	}{
		{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10},
		{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"kB", 1e3}, {"KB", 1e3}, {"B", 1},
	}
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			numStr := strings.TrimSpace(strings.TrimSuffix(s, u.suffix))
			if v, err := strconv.ParseFloat(numStr, 64); err == nil && v >= 0 {
				return int64(v * u.mult)
			}
		}
	}
	return 0
}

func recommendMemoryLimitMiB(usageBytes int64) int64 {
	usageMiB := float64(usageBytes) / (1 << 20)
	target := math.Max(256, usageMiB*2.0)
	// Round up to clean 64 MiB or 256 MiB steps.
	step := 64.0
	if target >= 1024 {
		step = 256.0
	}
	rounded := int64(math.Ceil(target/step) * step)
	if rounded > 8192 {
		rounded = 8192
	}
	return rounded
}

func (s *Server) memoryGovernance(ctx context.Context) MemoryGovernanceReport {
	plan := s.plan()
	rep := MemoryGovernanceReport{
		Containers:         []ContainerMemoryAdvice{},
		OOMEvents:          []string{},
		Recommendations:    []string{},
		ThrottlePolicy:     ThrottlePolicy{BgNice: plan.BgNice, BgCPUQuota: plan.BgCPUQuota, BgMemMiB: plan.BgMemMiB},
		ThrottleCapability: probeThrottleCapabilities(),
	}
	if s.cfg.Demo {
		rep.HostTotalBytes = 16 << 30
		rep.HostAvailBytes = 6 << 30
		rep.HostUsedBytes = 10 << 30
		rep.HostSwapTotalBytes = 4 << 30
		rep.HostSwapUsedBytes = 512 << 20
		rep.RunningContainers = 4
		rep.UnlimitedCount = 2
		rep.SumUsageBytes = 4200 << 20
		rep.SumLimitBytes = 4096 << 20
		rep.OvercommitPct = 25.0
		rep.Containers = []ContainerMemoryAdvice{
			{Name: "immich-server", Stack: "immich", State: "running", UsageBytes: 2100 << 20, LimitBytes: 0, RecommendedMiB: 4352, MemPerc: 12.8, Unlimited: true, Risk: "warn"},
			{Name: "emby", Stack: "emby", State: "running", UsageBytes: 980 << 20, LimitBytes: 2048 << 20, RecommendedMiB: 2048, MemPerc: 6.0, Unlimited: false, Risk: "ok"},
			{Name: "gitea", Stack: "gitea", State: "running", UsageBytes: 420 << 20, LimitBytes: 0, RecommendedMiB: 896, MemPerc: 2.6, Unlimited: true, Risk: "warn"},
		}
		rep.Recommendations = []string{"演示模式：建议为高内存无上限容器配置 deploy.resources.limits.memory。"}
		return rep
	}

	total, avail, swapTotal, swapFree := parseMeminfo()
	rep.HostTotalBytes = total
	rep.HostAvailBytes = avail
	if total >= avail {
		rep.HostUsedBytes = total - avail
	}
	rep.HostSwapTotalBytes = swapTotal
	if swapTotal >= swapFree {
		rep.HostSwapUsedBytes = swapTotal - swapFree
	}
	rep.PressureSomeAvg10, rep.PressureFullAvg10 = parseMemPSI()

	sub, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Collect live docker stats for running containers.
	type liveStat struct {
		usage int64
		cpu   string
	}
	statsMap := map[string]liveStat{}
	if rawStats, err := dockerRead(sub, "stats", "--no-stream", "--no-trunc", "--format", "{{.ID}}\t{{.MemUsage}}\t{{.CPUPerc}}"); err == nil {
		for line := range strings.SplitSeq(rawStats, "\n") {
			parts := strings.Split(line, "\t")
			if len(parts) < 3 {
				continue
			}
			usagePart, _, _ := strings.Cut(parts[1], "/")
			statsMap[strings.TrimSpace(parts[0])] = liveStat{
				usage: parseDockerSize(usagePart),
				cpu:   strings.TrimSpace(parts[2]),
			}
		}
	}

	idsRaw, err := dockerRead(sub, "ps", "-aq", "--no-trunc")
	if err == nil && strings.TrimSpace(idsRaw) != "" {
		var ids []string
		for _, id := range strings.Fields(idsRaw) {
			if dockerID.MatchString(id) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			format := `{"id":{{json .Id}},"name":{{json .Name}},"state":{{json .State.Status}},"oom":{{json .State.OOMKilled}},"restarts":{{json .RestartCount}},"mem":{{json .HostConfig.Memory}},"res":{{json .HostConfig.MemoryReservation}},"stack":{{json (index .Config.Labels "com.docker.compose.project")}}}`
			inspectRaw, iErr := dockerRead(sub, append([]string{"inspect", "--type", "container", "--format", format}, ids...)...)
			if iErr == nil {
				for line := range strings.SplitSeq(inspectRaw, "\n") {
					line = strings.TrimSpace(line)
					if line == "" {
						continue
					}
					var row struct {
						ID       string `json:"id"`
						Name     string `json:"name"`
						State    string `json:"state"`
						OOM      bool   `json:"oom"`
						Restarts int    `json:"restarts"`
						Mem      int64  `json:"mem"`
						Res      int64  `json:"res"`
						Stack    string `json:"stack"`
					}
					if json.Unmarshal([]byte(line), &row) != nil {
						continue
					}
					name := strings.TrimPrefix(row.Name, "/")
					st := statsMap[row.ID]
					unlimited := row.Mem <= 0
					if row.State == "running" {
						rep.RunningContainers++
						rep.SumUsageBytes += st.usage
						if unlimited {
							rep.UnlimitedCount++
						} else {
							rep.SumLimitBytes += row.Mem
						}
					}
					var memPerc float64
					if rep.HostTotalBytes > 0 && st.usage > 0 {
						memPerc = round1(100 * float64(st.usage) / float64(rep.HostTotalBytes))
					}
					risk := "ok"
					if row.OOM {
						risk = "critical"
						rep.OOMKilledCount++
						rep.OOMEvents = append(rep.OOMEvents, fmt.Sprintf("容器 %s（栈 %s）曾被 OOM Killer 终止（累计重启 %d 次，当前上限 %s）", name, orDash(row.Stack), row.Restarts, formatLimitText(row.Mem)))
					} else if row.State == "running" && unlimited && st.usage >= 256<<20 {
						risk = "warn"
					} else if row.Mem > 0 && st.usage > 0 && float64(st.usage)/float64(row.Mem) >= 0.85 {
						risk = "warn"
					}
					if row.State == "running" || row.OOM {
						rep.Containers = append(rep.Containers, ContainerMemoryAdvice{
							Name:           name,
							Stack:          row.Stack,
							State:          row.State,
							UsageBytes:     st.usage,
							LimitBytes:     row.Mem,
							ReserveBytes:   row.Res,
							RecommendedMiB: recommendMemoryLimitMiB(st.usage),
							CPUPerc:        st.cpu,
							MemPerc:        memPerc,
							OOMKilled:      row.OOM,
							RestartCount:   row.Restarts,
							Unlimited:      unlimited,
							Risk:           risk,
						})
					}
				}
			}
		}
	}

	sort.Slice(rep.Containers, func(i, j int) bool {
		if rep.Containers[i].OOMKilled != rep.Containers[j].OOMKilled {
			return rep.Containers[i].OOMKilled
		}
		return rep.Containers[i].UsageBytes > rep.Containers[j].UsageBytes
	})

	if rep.HostTotalBytes > 0 && rep.SumLimitBytes > 0 {
		rep.OvercommitPct = round1(100 * float64(rep.SumLimitBytes) / float64(rep.HostTotalBytes))
	}

	// Best-effort kernel OOM log extraction (7 days).
	if runtime.GOOS == "linux" {
		jCtx, jCancel := context.WithTimeout(sub, 3*time.Second)
		out, jErr := exec.CommandContext(jCtx, "journalctl", "-k", "--since", "7 days ago", "-g", "Out of memory|Killed process|oom-kill", "--no-pager", "-n", "12").Output()
		jCancel()
		if jErr == nil {
			for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
				line = strings.TrimSpace(line)
				if line != "" && !strings.HasPrefix(line, "-- ") {
					rep.OOMEvents = append(rep.OOMEvents, line)
				}
			}
		}
	}

	// Build concrete actionable recommendations.
	if rep.OOMKilledCount > 0 {
		rep.Recommendations = append(rep.Recommendations, fmt.Sprintf("检测到 %d 个容器发生过 OOM，建议结合上方 Top 内存容器调整 mem_limit 并错开后台索引/备份。", rep.OOMKilledCount))
	}
	if rep.UnlimitedCount > 0 {
		var topUnlimited []string
		for _, c := range rep.Containers {
			if c.State == "running" && c.Unlimited && c.UsageBytes >= 256<<20 && len(topUnlimited) < 4 {
				topUnlimited = append(topUnlimited, fmt.Sprintf("%s（建议上限 %d MiB）", c.Name, c.RecommendedMiB))
			}
		}
		if len(topUnlimited) > 0 {
			rep.Recommendations = append(rep.Recommendations, "高占用未设上限容器："+strings.Join(topUnlimited, "、"))
		}
	}
	if rep.OvercommitPct > 110 {
		rep.Recommendations = append(rep.Recommendations, fmt.Sprintf("已配置容器内存上限总和占主机总内存 %.1f%%，并发峰值可能触发 Swap 或 OOM。", rep.OvercommitPct))
	}
	if rep.HostTotalBytes > 0 && float64(rep.HostAvailBytes)/float64(rep.HostTotalBytes) < 0.15 {
		rep.Recommendations = append(rep.Recommendations, "宿主机当前可用内存低于 15%，建议开启后台任务低优先级限流（Nice/IO/内存软上限）。")
	}
	if !plan.BgNice && plan.BgCPUQuota == 0 && plan.BgMemMiB == 0 {
		rep.Recommendations = append(rep.Recommendations, "尚未开启后台重任务限流（Restic/OCR/巡检），建议在维护调度中启用低优先级与 CPU/内存限额。")
	}
	return rep
}

func orDash(s string) string {
	if s == "" {
		return "外部容器"
	}
	return s
}

func formatLimitText(b int64) string {
	if b <= 0 {
		return "未限制"
	}
	return fmt.Sprintf("%d MiB", b>>20)
}
