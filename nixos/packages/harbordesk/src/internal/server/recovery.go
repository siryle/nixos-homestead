package server

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func (s *Server) recoveryManifest(ctx context.Context) json.RawMessage {
	var profile map[string]any
	if json.Unmarshal([]byte(os.Getenv("HD_RECOVERY")), &profile) != nil || profile == nil {
		return nil
	}
	port, _ := strconv.Atoi(s.cfg.Port)
	profile["port"] = port
	if fw, ok := profile["firewall"].(map[string]any); ok {
		fw["firewallPorts"] = []int{port}
	}
	profile["harborDesk"] = Version
	if target, e := os.Readlink("/run/current-system"); e == nil {
		profile["system"] = target
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var inventory []json.RawMessage
	ids, err := dockerRead(ctx, "ps", "-aq", "--no-trunc")
	if err == nil && ids != "" {
		args := []string{"inspect", "--type", "container", "--format", `{"name":{{json .Name}},"image":{{json .Config.Image}},"mounts":{{json .Mounts}},"stack":{{json (index .Config.Labels "com.docker.compose.project")}},"depends":{{json (index .Config.Labels "com.docker.compose.depends_on")}}}`}
		for _, id := range strings.Fields(ids) {
			if dockerID.MatchString(id) {
				args = append(args, id)
			}
		}
		var body string
		body, err = dockerRead(ctx, args...)
		if err == nil {
			for _, line := range strings.Split(body, "\n") {
				if json.Valid([]byte(line)) {
					inventory = append(inventory, json.RawMessage(line))
				}
			}
		}
	}
	profile["inventoryComplete"] = err == nil
	profile["containers"] = inventory
	profile["revision"] = currentRevision()
	var release map[string]string
	if json.Unmarshal([]byte(s.pref("ops-release")), &release) == nil {
		profile["release"] = release
	}
	if layout, e := exec.CommandContext(ctx, "lsblk", "--json", "-b", "-o", "NAME,TYPE,SIZE,FSTYPE,UUID,PARTUUID,MOUNTPOINTS").Output(); e == nil && json.Valid(layout) {
		profile["diskLayout"] = json.RawMessage(layout)
	}
	jobs, _ := s.jobs()
	var tasks []map[string]any
	for _, job := range jobs {
		tasks = append(tasks, map[string]any{"name": job.Name, "kind": job.Kind, "sources": job.SourcePaths, "schedule": job.Schedule})
	}
	profile["backupTasks"] = tasks
	profile["steps"] = []string{"断开原数据盘，核对离线 ISO 摘要与磁盘标识", "在新系统盘安装，核对管理端口与网络后挂载副本", "恢复工作台及独立保存的密钥，按依赖恢复数据库、业务卷和应用", "验证应用与文件校验清单后再开放外链及自动任务"}
	profile["checks"] = s.plan().Links
	b, _ := json.Marshal(profile)
	if len(b) > 900*1024 {
		delete(profile, "containers")
		profile["inventoryComplete"] = false
		b, _ = json.Marshal(profile)
	}
	return b
}
