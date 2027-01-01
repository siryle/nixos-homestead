package stackpier

import (
	"archive/tar"
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type appData struct{ File, Container, Target, Source string }
type appBundle struct {
	Format, Name, Compose, Env string
	Images                     imagePins
	Data                       []appData
	Extras                     []string
	Architecture               string            `json:",omitempty"`
	Runtime                    []recoveryService `json:",omitempty"`
}

func stackPins(name string, containers []Container) (imagePins, bool) {
	pins := imagePins{Services: map[string]imagePin{}}
	safe := true
	for _, c := range containers {
		if c.Stack != name || c.OneOff {
			continue
		}
		if len(c.Mounts) > 0 || c.State != "running" {
			safe = false
		}
		if c.Service == "" || c.Image == "" || !strings.HasPrefix(c.ImageID, "sha256:") {
			safe = false
			continue
		}
		if _, dup := pins.Services[c.Service]; dup {
			safe = false
		}
		pins.Services[c.Service] = imagePin{c.ImageID, "never", map[string]string{originalImageLabel: c.Image}}
	}
	return pins, safe && len(pins.Services) > 0
}
func (a *App) appExport(ctx context.Context, name string, out func(string)) (err error) {
	return a.exportWithOptions(ctx, name, out, false, false)
}
func (a *App) exportWithOptions(ctx context.Context, name string, out func(string), sqlDump, images bool) error {
	return a.createBundle(ctx, name, out, sqlDump, images, false)
}
func (a *App) createBundle(ctx context.Context, name string, out func(string), sqlDump, images, automatic bool) (err error) {
	if a.opts.Demo {
		return errors.New("演示环境不导出实际数据")
	}
	p, e := a.engine.ResolveProject(ctx, name)
	if e != nil {
		return e
	}
	if p.External || p.Compose == "" {
		return errors.New("请先导入托管栈")
	}
	env, e := readEnv(filepath.Dir(p.ComposeFile))
	if e != nil {
		return e
	}
	snap, e := a.engine.Snapshot(ctx, true)
	if e != nil {
		return e
	}
	pins, _ := stackPins(name, snap.Containers)
	b := appBundle{Format: "harbordesk/application-v1", Name: name, Compose: p.Compose, Env: env, Images: pins}
	var running []string
	sources := map[string]bool{}
	for _, c := range snap.Containers {
		if c.Stack != name || c.OneOff {
			continue
		}
		b.Architecture = snap.Info.Arch
		v := recoveryService{Name: c.Service, Image: c.ImageID, Ports: portMappings(c.Ports)}
		for _, n := range c.Networks {
			v.Networks = append(v.Networks, n.Name)
		}
		b.Runtime = append(b.Runtime, v)
		if c.State == "running" {
			running = append(running, c.ID)
		} else if c.State != "exited" && c.State != "created" {
			return errors.New("请先处理暂停或重启中的容器")
		}
		for _, m := range c.Mounts {
			if m.Type != "bind" && m.Type != "volume" {
				continue
			}
			src := filepath.Clean(m.Source)
			if !filepath.IsAbs(src) || src == "/" || strings.HasSuffix(src, ".sock") || strings.HasPrefix(a.backupDir+"/", src+"/") {
				return errors.New("挂载包含系统套接字、备份目录或不支持的路径，取消导出")
			}
			if sources[src] {
				continue
			}
			sources[src] = true
			b.Data = append(b.Data, appData{fmt.Sprintf("mount-%03d.tar", len(b.Data)), c.ID, m.Destination, src})
		}
	}
	if len(pins.Services) == 0 {
		return errors.New("未找到可备份的服务")
	}
	for _, c := range snap.Containers {
		if c.Stack == name && !c.OneOff || !activeContainer(c) {
			continue
		}
		for _, m := range c.Mounts {
			for src := range sources {
				if strings.HasPrefix(src+"/", m.Source+"/") || strings.HasPrefix(m.Source+"/", src+"/") {
					return errors.New("挂载仍被其他运行中的容器使用")
				}
			}
		}
	}
	tmp, e := os.CreateTemp(a.backupDir, ".app-*.tmp")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	z := zip.NewWriter(tmp)
	if e = a.bundleExtras(ctx, z, &b, snap.Containers, sqlDump, images, out); e != nil {
		return e
	}
	manifest, e := z.Create("manifest.json")
	if e != nil {
		return e
	}
	if e = json.NewEncoder(manifest).Encode(b); e != nil {
		return e
	}
	opts := RunOptions{Timeout: 3 * time.Minute}
	if len(running) > 0 {
		out("正在正常停止服务以保存数据库文件及其日志，完成后恢复原运行容器。\n")
		defer func() {
			if _, e := a.engine.exec(context.Background(), append([]string{"start"}, running...), opts); e != nil {
				err = errors.Join(err, errors.New("容器未全部重新启动，请立即检查"))
			}
			a.engine.Invalidate()
		}()
		if _, e = a.engine.exec(ctx, append([]string{"stop", "--time", "90"}, running...), opts); e != nil {
			return e
		}
		for _, id := range running {
			code, e := a.engine.exec(ctx, []string{"inspect", "--format", "{{.State.ExitCode}}", id}, opts)
			if e != nil || strings.TrimSpace(code) == "137" {
				return errors.New("服务可能被强制终止，已取消归档")
			}
		}
	}
	for _, v := range b.Data {
		w, e := z.Create(v.File)
		if e != nil {
			return e
		}
		if _, e = a.engine.exec(ctx, []string{"cp", "-a", v.Container + ":" + v.Target, "-"}, RunOptions{Timeout: 2 * time.Hour, Output: w}); e != nil {
			return fmt.Errorf("读取 %s 失败：%w", v.Target, e)
		}
	}
	if e = z.Close(); e != nil {
		return e
	}
	if e = tmp.Close(); e != nil {
		return e
	}
	digest, e := hashFile(tmp.Name())
	if e != nil {
		return e
	}
	info, e := os.Stat(tmp.Name())
	if e != nil {
		return e
	}
	item := Backup{ID: randomID(12), Name: name + " · 应用迁移包", Kind: "application", Size: info.Size(), CreatedAt: now(), SHA256: digest, Stacks: 1}
	if automatic {
		item.AutomaticStack = name
	}
	file := filepath.Join(a.backupDir, item.ID+".zip")
	if e = os.Rename(tmp.Name(), file); e != nil {
		return e
	}
	a.mu.Lock()
	a.db.Backups = append([]Backup{item}, a.db.Backups...)
	if e = a.saveLocked(); e != nil {
		a.db.Backups = a.db.Backups[1:]
	}
	a.mu.Unlock()
	if e != nil {
		_ = os.Remove(file)
		return e
	}
	// The task logger takes a.mu to notify subscribers.
	out(fmt.Sprintf("已保存配置、镜像 ID 与 %d 个独立挂载，请妥善保管含凭据的迁移包。\n", len(b.Data)))
	return nil
}
func drillBundle(ctx context.Context, file string, out func(string)) error {
	return unpackBundle(ctx, file, out, "")
}
func unpackBundle(ctx context.Context, file string, out func(string), target string) error {
	return unpackBundleWithPlan(ctx, file, out, target, nil)
}
func unpackBundleWithPlan(ctx context.Context, file string, out func(string), target string, plan *RecoveryPlan) (err error) {
	z, e := zip.OpenReader(file)
	if e != nil {
		return e
	}
	defer z.Close()
	f, e := z.Open("manifest.json")
	if e != nil {
		return e
	}
	defer f.Close()
	var b appBundle
	if json.NewDecoder(io.LimitReader(f, 16<<20)).Decode(&b) != nil || b.Format != "harbordesk/application-v1" || b.Compose == "" {
		return errors.New("应用清单无效")
	}
	parent := filepath.Dir(file)
	if target != "" {
		parent = target
	}
	dir, e := os.MkdirTemp(parent, "restore-")
	if e != nil {
		return e
	}
	defer func() {
		if target == "" || err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	root, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer root.Close()
	if e = extractExtras(ctx, z, root, b); e != nil {
		return e
	}
	count := 0
	skipped := 0
	for i, v := range b.Data {
		r, e := z.Open(v.File)
		if e != nil {
			return e
		}
		tr := tar.NewReader(r)
		for {
			if e = ctx.Err(); e != nil {
				r.Close()
				return e
			}
			h, e := tr.Next()
			if e == io.EOF {
				break
			}
			if e != nil {
				r.Close()
				return e
			}
			if h.Typeflag == tar.TypeDir {
				continue
			}
			if !fs.ValidPath(h.Name) || h.Name == "." {
				r.Close()
				return errors.New("不安全的归档路径")
			}
			if h.Typeflag != tar.TypeReg {
				skipped++
				continue
			}
			name := filepath.Join(fmt.Sprint(i), h.Name)
			if e = root.MkdirAll(filepath.Dir(name), 0700); e != nil {
				r.Close()
				return e
			}
			dst, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				r.Close()
				return e
			}
			_, e = io.Copy(dst, tr)
			ce := dst.Close()
			if e != nil || ce != nil {
				r.Close()
				return errors.New("临时恢复失败")
			}
			count++
		}
		_, e = io.Copy(io.Discard, r)
		r.Close()
		if e != nil {
			return e
		}
	}
	if e = checkStagedSQLite(ctx, dir, out); e != nil {
		return e
	}
	if plan != nil {
		raw, e := json.MarshalIndent(plan, "", "  ")
		if e != nil {
			return e
		}
		if e = root.WriteFile("restore-plan.json", raw, 0600); e != nil {
			return e
		}
		out("已生成恢复清单 restore-plan.json，原 Compose 保持不变。\n")
	}
	if target != "" {
		out("已恢复至独立目录 " + dir + "，请核对清单与权限，未覆盖原挂载。\n")
	}
	out(fmt.Sprintf("隔离恢复 %d 个普通文件，跳过 %d 个链接或特殊文件，未启动服务。\n", count, skipped))
	return nil
}

type serviceProbe struct {
	address string
	http    bool
}

func (p serviceProbe) ready(ctx context.Context) bool {
	if p.http {
		req, e := http.NewRequestWithContext(ctx, "HEAD", "http://"+p.address+"/", nil)
		if e != nil {
			return false
		}
		client := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, e := client.Do(req)
		if e != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode < 500
	}
	d := net.Dialer{Timeout: time.Second}
	c, e := d.DialContext(ctx, "tcp", p.address)
	if e != nil {
		return false
	}
	c.Close()
	return true
}

// Only require local endpoints which responded before the upgrade.
func liveEndpoints(ctx context.Context, name string, items []Container) []serviceProbe {
	var checks []serviceProbe
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, c := range items {
		if c.Stack != name || c.State != "running" || c.OneOff {
			continue
		}
		// Raw engine snapshots carry Docker's port string. The UI projection
		// that normally populates PortMappings has not run during upgrades.
		mappings := c.PortMappings
		if len(mappings) == 0 {
			mappings = portMappings(c.Ports)
		}
		for _, m := range mappings {
			port, e := strconv.Atoi(m.HostPort)
			if e != nil || port < 1 || port > 65535 || m.Ambiguous || m.Protocol != "tcp" || !slices.Contains([]string{"", "127.0.0.1", "0.0.0.0"}, m.HostIP) {
				continue
			}
			p := serviceProbe{net.JoinHostPort("127.0.0.1", m.HostPort), slices.Contains([]string{"80", "8080", "8000", "3000"}, m.ContainerPort)}
			if p.ready(ctx) {
				checks = append(checks, p)
			}
		}
	}
	return checks
}
func (a *App) checkUpgrade(ctx context.Context, stack Stack, base Project, previous []Container, out func(string), checks []serviceProbe, deploymentErr error) error {
	pins, safe := stackPins(stack.Name, previous)
	if len(pins.Services) == 0 {
		return deploymentErr
	}
	for i := 0; deploymentErr == nil && i < 12; i++ {
		if i > 0 {
			if e := sleepContext(ctx, 5*time.Second); e != nil {
				return e
			}
		}
		a.engine.Invalidate()
		snap, e := a.engine.Snapshot(ctx, true)
		if e != nil {
			return fmt.Errorf("更新后状态读取失败：%w", e)
		}
		ok := true
		for service := range pins.Services {
			if !slices.ContainsFunc(snap.Containers, func(c Container) bool {
				return c.Stack == stack.Name && c.Service == service && c.State == "running" && !strings.Contains(c.Status, "unhealthy") && !strings.Contains(c.Status, "starting")
			}) {
				ok = false
				break
			}
		}
		if ok && !slices.ContainsFunc(checks, func(p serviceProbe) bool { return !p.ready(ctx) }) {
			return nil
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !safe || !stack.Managed || stack.Services > len(pins.Services) {
		return errors.Join(deploymentErr, errors.New("部署或健康检查失败。存在数据挂载、非运行实例或外部栈，避免自动降级破坏数据，请核对迁移与备份"))
	}
	if e := persist(filepath.Join(filepath.Dir(base.ComposeFile), imagePinsFile), pins); e != nil {
		return e
	}
	project, e := projectWithImagePins(base)
	if e != nil {
		return e
	}
	if _, e = a.engine.Compose(ctx, stack.Name, []string{"up", "-d", "--pull", "never", "--no-build"}, RunOptions{Timeout: 5 * time.Minute, OnOutput: out}, &project); e != nil {
		return fmt.Errorf("回退失败：%w", e)
	}
	return errors.Join(deploymentErr, errors.New("部署或健康检查失败，已按原镜像 ID 重新部署，请复核服务状态"))
}
