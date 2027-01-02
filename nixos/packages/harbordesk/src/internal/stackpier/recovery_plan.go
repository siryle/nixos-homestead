package stackpier

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"harbordesk/internal/fileshelf/fsops"
)

// Keep the plan separate from Compose: neither the environment nor the original
// commands are suitable for exposing in a preview or running unattended.
type recoveryService struct {
	Name, Image string
	Networks    []string
	Ports       []PortMapping
}
type restoreBinding struct {
	Service, Original, Container, Protocol, Owner string
	Local                                         int
}
type RecoveryPlan struct {
	Name, Digest, Architecture, Network string
	Hot, Encrypted                      bool
	Services, Mounts, Extras, Warnings  []string
	ExcludedMounts                      []string `json:",omitempty"`
	Ports                               []restoreBinding
	Bytes                               uint64
}

func (a *App) PlanRecovery(ctx context.Context, id, target, network string, ports []string) (*RecoveryPlan, error) {
	return a.PlanRecoveryWithPassphrase(ctx, id, "", target, network, ports)
}

func (a *App) PlanRecoveryWithPassphrase(ctx context.Context, id, passphrase, target, network string, ports []string) (*RecoveryPlan, error) {
	item, file, err := a.getBackup(id)
	if err != nil {
		return nil, err
	}
	if item.Kind != "application" || a.opts.Demo {
		return nil, errors.New("请选择应用迁移包")
	}
	zipPath, cleanupZip, err := openBundleArchive(file, passphrase)
	if err != nil {
		return nil, err
	}
	defer cleanupZip()
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, errors.New("无法打开迁移包")
	}
	defer reader.Close()
	f, err := reader.Open("manifest.json")
	if err != nil {
		return nil, errors.New("迁移包缺少清单")
	}
	defer f.Close()
	var b appBundle
	if json.NewDecoder(io.LimitReader(f, 16<<20)).Decode(&b) != nil || b.Format != "harbordesk/application-v1" || b.Compose == "" {
		return nil, errors.New("迁移包清单格式不兼容")
	}
	var size uint64
	for _, entry := range reader.File {
		if entry.UncompressedSize64 > ^uint64(0)-size {
			return nil, errors.New("迁移包大小无效")
		}
		size += entry.UncompressedSize64
	}
	if disk := fsops.StatDisk(target); disk.Total > 0 && size > disk.Free {
		return nil, errors.New("剩余空间不足以解包")
	}
	state, err := a.snapshot(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		state = Snapshot{}
	}
	plan, err := planBundle(b, state, network, ports)
	if err != nil {
		return nil, err
	}
	if err := checkHostPorts(plan); err != nil {
		return nil, err
	}
	plan.Digest = item.SHA256
	plan.Bytes = size
	plan.Hot = b.Hot
	plan.Encrypted = item.Encrypted
	plan.ExcludedMounts = b.ExcludedMounts
	return plan, nil
}
func planBundle(b appBundle, s Snapshot, network string, ports []string) (*RecoveryPlan, error) {
	if network == "" {
		network = "none"
	}
	if network != "none" && network != "private" {
		return nil, errors.New("仅支持断网或独立内部网络")
	}
	p := &RecoveryPlan{Name: b.Name, Architecture: b.Architecture, Network: network, Extras: b.Extras}
	if !s.Info.Connected {
		p.Warnings = append(p.Warnings, "Docker 不可用，无法核对镜像、端口和运行状态")
	}
	if b.Architecture != "" && s.Info.Arch != "" && b.Architecture != s.Info.Arch {
		p.Warnings = append(p.Warnings, "原主机与当前 Docker 架构不同，需确认镜像平台")
	}
	if slices.ContainsFunc(s.Containers, func(c Container) bool { return c.Stack == b.Name }) {
		p.Warnings = append(p.Warnings, "存在同名栈，隔离启动时请使用新项目名")
	}
	for i, m := range b.Data {
		p.Mounts = append(p.Mounts, fmt.Sprintf("%d/ · %s → %s", i, filepath.Clean(m.Source), m.Target))
	}
	runtime := b.Runtime
	if len(runtime) == 0 {
		p.Warnings = append(p.Warnings, "旧版迁移包未记录运行端口和网络，请核对原配置")
		for name, v := range b.Images.Services {
			runtime = append(runtime, recoveryService{Name: name, Image: v.Image})
		}
		sort.Slice(runtime, func(i, j int) bool { return runtime[i].Name < runtime[j].Name })
	}
	used := map[string]bool{}
	for _, v := range runtime {
		status := "本地未检测到"
		if slices.ContainsFunc(s.Images, func(img Image) bool { return img.ID != "" && img.ID == v.Image }) {
			status = "本地已有"
		} else if slices.Contains(b.Extras, "images.tar") {
			status = "包内附镜像，需加载核对"
		}
		service := v.Name + " · " + v.Image + " · " + status
		if len(v.Networks) > 0 {
			service += " · 原网络 " + strings.Join(v.Networks, "、")
		}
		p.Services = append(p.Services, service)
		for _, m := range v.Ports {
			binding := restoreBinding{Service: v.Name, Original: m.HostPort, Container: m.ContainerPort, Protocol: m.Protocol}
			if len(ports) > len(p.Ports) && ports[len(p.Ports)] != "" {
				n, err := strconv.Atoi(ports[len(p.Ports)])
				key := fmt.Sprintf("%s/%d", m.Protocol, n)
				if err != nil || network != "private" || n < 1024 || n > 65535 || strings.Contains(m.ContainerPort, "-") || used[key] {
					return nil, errors.New("请指定不重复的 1024–65535 端口，端口范围需手动核对")
				}
				used[key] = true
				binding.Local = n
				if owner := portOwner(s, n, m.Protocol); owner != "" {
					return nil, fmt.Errorf("计划端口 %d/%s 已由 %s 使用", n, m.Protocol, owner)
				}
			}
			if n, err := strconv.Atoi(m.HostPort); err == nil {
				binding.Owner = portOwner(s, n, m.Protocol)
			}
			p.Ports = append(p.Ports, binding)
		}
	}
	if len(ports) > len(p.Ports) {
		return nil, errors.New("端口清单已变更")
	}
	return p, nil
}

// Inspect listeners without opening any ports.
func checkHostPorts(plan *RecoveryPlan) error {
	if len(plan.Ports) == 0 {
		return nil
	}
	used := map[string]bool{}
	for _, proto := range []string{"tcp", "udp"} {
		for _, suffix := range []string{"", "6"} {
			f, err := os.Open("/proc/net/" + proto + suffix)
			if err != nil {
				if suffix == "" || !os.IsNotExist(err) {
					plan.Warnings = append(plan.Warnings, "无法读取宿主机 "+proto+suffix+" 端口，请手动核对")
				}
				continue
			}
			scan := bufio.NewScanner(f)
			for scan.Scan() {
				fields := strings.Fields(scan.Text())
				if len(fields) < 4 || proto == "tcp" && fields[3] != "0A" {
					continue
				}
				_, hex, ok := strings.Cut(fields[1], ":")
				if !ok {
					continue
				}
				if n, err := strconv.ParseUint(hex, 16, 16); err == nil {
					used[fmt.Sprintf("%d/%s", n, proto)] = true
				}
			}
			f.Close()
			if scan.Err() != nil {
				return errors.New("读取宿主机端口失败")
			}
		}
	}
	for i, m := range plan.Ports {
		if m.Owner == "" && used[m.Original+"/"+m.Protocol] {
			plan.Ports[i].Owner = "宿主机"
		}
		if m.Local == 0 {
			continue
		}
		if m.Protocol != "tcp" && m.Protocol != "udp" {
			return errors.New("仅支持规划 TCP 和 UDP 端口")
		}
		if used[fmt.Sprintf("%d/%s", m.Local, m.Protocol)] {
			return fmt.Errorf("计划端口 %d/%s 已被宿主机占用", m.Local, m.Protocol)
		}
	}
	return nil
}

func portOwner(s Snapshot, n int, proto string) string {
	for _, c := range s.Containers {
		if c.State != "running" {
			continue
		}
		for _, m := range portMappings(c.Ports) {
			if m.Protocol != proto {
				continue
			}
			start, end, span := strings.Cut(m.HostPort, "-")
			lo, _ := strconv.Atoi(start)
			hi := lo
			if span {
				hi, _ = strconv.Atoi(end)
			}
			if lo <= n && n <= hi {
				return c.Name
			}
		}
	}
	return ""
}
