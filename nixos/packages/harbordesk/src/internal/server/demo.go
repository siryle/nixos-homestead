package server

import (
	"fmt"
	"sync"
	"time"
)

type DemoFile struct {
	ID       string `json:"id"`
	Mount    string `json:"mount"`
	Folder   string `json:"folder"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // dir | img | vid | yaml | json | env | md
	Cat      string `json:"cat"`  // dir | img | vid | code
	Size     string `json:"size"`
	MTime    string `json:"mtime"`
	Perm     string `json:"perm"`
	Starred  bool   `json:"starred"`
	StackRef string `json:"stackRef,omitempty"`
	Content  string `json:"content,omitempty"`
}

type DemoShare struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Code   string `json:"code"`
	Expiry string `json:"expiry"`
	Mode   string `json:"mode"`
	URL    string `json:"url"`
}

type DemoTrashItem struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Mount   string `json:"mount"`
	Size    string `json:"size"`
	Deleted string `json:"deleted"`
}

type DemoStack struct {
	Name        string `json:"name"`
	Status      string `json:"status"` // running | stopped | inactive
	Services    string `json:"services"`
	CPU         string `json:"cpu"`
	Mem         string `json:"mem"`
	Port        int    `json:"port"`
	HasUpdate   bool   `json:"hasUpdate"`
	Blacklisted bool   `json:"blacklisted"`
	Desc        string `json:"desc"`
	Tint        string `json:"tint"`
	ComposeYAML string `json:"composeYaml"`
	EnvText     string `json:"envText"`
}

type DemoImage struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	SizeMB     int    `json:"sizeMb"`
	InUse      bool   `json:"inUse"`
}

type DemoVolume struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
	InUse  bool   `json:"inUse"`
}

type DemoNetwork struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Subnet     string `json:"subnet"`
	Containers int    `json:"containers"`
}

type DemoRegistryAccount struct {
	Server   string `json:"server"`
	Platform string `json:"platform"`
	Username string `json:"username"`
}

type DemoAutomation struct {
	HostLabel           string   `json:"hostLabel"`
	BackupSchedule      string   `json:"backupSchedule"`
	UpdateCheckSchedule string   `json:"updateCheckSchedule"`
	AutoUpdateSchedule  string   `json:"autoUpdateSchedule"`
	Blacklist           []string `json:"blacklist"`
}

type DemoMount struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"` // local | pan115 | smb
	Path   string `json:"path"`
	Access string `json:"access"` // rw | ro | 302
	Note   string `json:"note"`
}

type DemoSnapshot struct {
	Demo       bool                  `json:"demo"`
	Files      []DemoFile            `json:"files"`
	Shares     []DemoShare           `json:"shares"`
	Trash      []DemoTrashItem       `json:"trash"`
	Stacks     []DemoStack           `json:"stacks"`
	Images     []DemoImage           `json:"images"`
	Volumes    []DemoVolume          `json:"volumes"`
	Networks   []DemoNetwork         `json:"networks"`
	UnusedVols []string              `json:"unusedVols"`
	Registries []DemoRegistryAccount `json:"registries"`
	Automation DemoAutomation        `json:"automation"`
	Mounts     []DemoMount           `json:"mounts"`
}

type DemoAction struct {
	Type    string         `json:"type"`
	Payload map[string]any `json:"payload"`
}

type DemoStore struct {
	mu         sync.Mutex
	files      []DemoFile
	shares     []DemoShare
	trash      []DemoTrashItem
	stacks     []DemoStack
	images     []DemoImage
	volumes    []DemoVolume
	networks   []DemoNetwork
	unusedVols []string
	registries []DemoRegistryAccount
	automation DemoAutomation
	mounts     []DemoMount
}

func NewDemoStore() *DemoStore {
	return &DemoStore{
		unusedVols: []string{"old_cache_vol (412 MB)", "anon_7f3a9c2e1b8d (18 MB)"},
		mounts: []DemoMount{
			{ID: "media", Name: "本地媒体", Type: "local", Path: "/mnt/media", Access: "rw", Note: "PUID 1000 · 本地零侵入"},
			{ID: "pan115", Name: "115 网盘", Type: "pan115", Path: "cid:0", Access: "302", Note: "扫码登录 · 302 直链不占带宽"},
			{ID: "smb", Name: "SMB 共享", Type: "smb", Path: "smb://192.168.1.20/share", Access: "rw", Note: "纯 Go SMB3 · 无需特权模式"},
			{ID: "stacks", Name: "/opt/stacks", Type: "local", Path: "/opt/stacks", Access: "rw", Note: "与 StackPier 共享路径"},
		},
		registries: []DemoRegistryAccount{
			{Server: "ghcr.io", Platform: "GitHub (GHCR)", Username: "harbor-admin"},
		},
		automation: DemoAutomation{
			HostLabel:           "debian-nas",
			BackupSchedule:      "daily",
			UpdateCheckSchedule: "daily",
			AutoUpdateSchedule:  "off",
			Blacklist:           []string{"qbittorrent"},
		},
		volumes: []DemoVolume{
			{Name: "immich_model_cache", Driver: "local", InUse: true},
			{Name: "immich_pgdata", Driver: "local", InUse: true},
			{Name: "gitea_data", Driver: "local", InUse: true},
			{Name: "old_cache_vol", Driver: "local", InUse: false},
			{Name: "anon_7f3a9c2e1b8d", Driver: "local", InUse: false},
		},
		networks: []DemoNetwork{
			{ID: "net-bridge", Name: "bridge", Driver: "bridge", Subnet: "172.17.0.0/16", Containers: 1},
			{ID: "net-host", Name: "host", Driver: "host", Subnet: "—", Containers: 0},
			{ID: "net-none", Name: "none", Driver: "null", Subnet: "—", Containers: 0},
			{ID: "net-immich", Name: "immich_default", Driver: "bridge", Subnet: "172.18.0.0/16", Containers: 4},
			{ID: "net-media", Name: "media_net", Driver: "bridge", Subnet: "172.19.0.0/16", Containers: 2},
			{ID: "net-unused", Name: "temp_test_net", Driver: "bridge", Subnet: "172.20.0.0/16", Containers: 0},
		},
		images: []DemoImage{
			{ID: "sha256:8f2a9c1d4e70b3a1", Repository: "ghcr.io/immich-app/immich-server", Tag: "release", SizeMB: 1420, InUse: true},
			{ID: "sha256:5c1b7e209a44f128", Repository: "lscr.io/linuxserver/jellyfin", Tag: "latest", SizeMB: 890, InUse: true},
			{ID: "sha256:3d90a8f12c65e419", Repository: "lscr.io/linuxserver/qbittorrent", Tag: "latest", SizeMB: 215, InUse: true},
			{ID: "sha256:7a4c2d81f039b612", Repository: "gitea/gitea", Tag: "1.22", SizeMB: 168, InUse: true},
			{ID: "sha256:9e11b204d732a881", Repository: "nginx", Tag: "1.26-alpine", SizeMB: 48, InUse: false},
			{ID: "sha256:1b60f9c28d41e305", Repository: "<none>", Tag: "<none>", SizeMB: 312, InUse: false},
		},
		files: []DemoFile{
			{ID: "f1", Mount: "media", Folder: "", Name: "2026 旅行相册", Kind: "dir", Cat: "dir", Size: "184 项", MTime: "今天 21:27", Perm: "drwxr-xr-x", Starred: true},
			{ID: "f2", Mount: "media", Folder: "", Name: "媒体库", Kind: "dir", Cat: "dir", Size: "42 项", MTime: "今天 21:27", Perm: "drwxr-xr-x"},
			{ID: "f3", Mount: "media", Folder: "", Name: "Docker 配置", Kind: "dir", Cat: "dir", Size: "5 项", MTime: "今天 21:27", Perm: "drwxr-xr-x"},
			{ID: "f4", Mount: "media", Folder: "", Name: "项目概况.md", Kind: "md", Cat: "code", Size: "345 B", MTime: "今天 21:27", Perm: "-rw-r--r--", Content: "# HarborDesk\n\n融合 StackPier 与 FileShelf 的 Debian NAS 统一工作台。\n\n- 文件空间：本地 / 115 网盘 302 直链 / SMB3\n- 容器编排：Compose 应用栈 / 控制台 TTY / 镜像更新\n"},
			{ID: "f5", Mount: "media", Folder: "", Name: "雪山日出.png", Kind: "img", Cat: "img", Size: "132 KB", MTime: "今天 21:27", Perm: "-rw-r--r--", Starred: true},
			{ID: "f6", Mount: "media", Folder: "", Name: "docker-compose.yml", Kind: "yaml", Cat: "code", Size: "358 B", MTime: "今天 21:11", Perm: "-rw-rw-rw-", Starred: true, StackRef: "immich", Content: "services:\n  immich-server:\n    image: ghcr.io/immich-app/immich-server:release\n    ports:\n      - \"2283:2283\"\n    volumes:\n      - /mnt/media:/usr/src/app/upload:rw\n    restart: unless-stopped\n"},
			{ID: "f7", Mount: "media", Folder: "", Name: "settings.json", Kind: "json", Cat: "code", Size: "194 B", MTime: "今天 21:27", Perm: "-rw-r--r--", Content: "{\n  \"theme\": \"system\",\n  \"puid\": 1000,\n  \"pgid\": 1000,\n  \"webdav\": true\n}\n"},
			{ID: "f8", Mount: "media", Folder: "2026 旅行相册", Name: "雪山日出.png", Kind: "img", Cat: "img", Size: "4.2 MB", MTime: "今天 14:15", Perm: "-rw-r--r--", Starred: true},
			{ID: "f9", Mount: "media", Folder: "2026 旅行相册", Name: "旅途剪辑.mp4", Kind: "vid", Cat: "vid", Size: "680 MB", MTime: "昨天 19:40", Perm: "-rw-r--r--"},
			{ID: "f10", Mount: "media", Folder: "2026 旅行相册", Name: "行程记录.md", Kind: "md", Cat: "code", Size: "1.8 KB", MTime: "3 天前", Perm: "-rw-r--r--", Content: "# 2026 川西行程\n\n- Day 1：成都 → 康定\n- Day 2：新都桥 → 鱼子西日照金山\n"},
			{ID: "f11", Mount: "pan115", Folder: "", Name: "4K 蓝光原盘", Kind: "dir", Cat: "dir", Size: "96 项", MTime: "昨天 22:10", Perm: "302 直链"},
			{ID: "f12", Mount: "pan115", Folder: "", Name: "家庭录像归档", Kind: "dir", Cat: "dir", Size: "28 项", MTime: "4 天前", Perm: "302 直链", Starred: true},
			{ID: "f13", Mount: "pan115", Folder: "", Name: "纪录片合集.mp4", Kind: "vid", Cat: "vid", Size: "18.6 GB", MTime: "1 周前", Perm: "302 流式"},
			{ID: "f14", Mount: "smb", Folder: "", Name: "Windows 备份", Kind: "dir", Cat: "dir", Size: "15 项", MTime: "今天 09:40", Perm: "SMB3 RW"},
			{ID: "f15", Mount: "smb", Folder: "", Name: "路由器导出.json", Kind: "json", Cat: "code", Size: "18 KB", MTime: "5 天前", Perm: "SMB3 RW", Content: "{\n  \"wan\": \"wan\",\n  \"wan6\": \"wan6\"\n}\n"},
			{ID: "f16", Mount: "stacks", Folder: "", Name: "immich/compose.yaml", Kind: "yaml", Cat: "code", Size: "1.4 KB", MTime: "今天 18:10", Perm: "-rw-r--r--", Starred: true, StackRef: "immich", Content: "services:\n  immich-server:\n    image: ghcr.io/immich-app/immich-server:release\n    ports:\n      - \"2283:2283\"\n    volumes:\n      - /mnt/media/photos:/usr/src/app/upload\n    restart: unless-stopped\n"},
			{ID: "f17", Mount: "stacks", Folder: "", Name: "immich/.env", Kind: "env", Cat: "code", Size: "342 B", MTime: "今天 18:08", Perm: "-rw-------", StackRef: "immich", Content: "UPLOAD_LOCATION=/mnt/media/photos\nTZ=Asia/Shanghai\nDB_PASSWORD=demo_redacted\n"},
			{ID: "f18", Mount: "stacks", Folder: "", Name: "jellyfin/compose.yaml", Kind: "yaml", Cat: "code", Size: "980 B", MTime: "昨天 11:20", Perm: "-rw-r--r--", StackRef: "jellyfin", Content: "services:\n  jellyfin:\n    image: lscr.io/linuxserver/jellyfin:latest\n    ports:\n      - \"8096:8096\"\n    volumes:\n      - /mnt/media:/data/media:ro\n    restart: unless-stopped\n"},
			{ID: "f19", Mount: "stacks", Folder: "", Name: "gitea/compose.yaml", Kind: "yaml", Cat: "code", Size: "860 B", MTime: "3 天前", Perm: "-rw-r--r--", StackRef: "gitea", Content: "services:\n  gitea:\n    image: gitea/gitea:latest\n    ports:\n      - \"3000:3000\"\n    restart: unless-stopped\n"},
		},
		shares: []DemoShare{
			{ID: "s1", Name: "2026 旅行相册", Code: "8K2M", Expiry: "7 天后到期", Mode: "允许下载", URL: "https://nas.home.example.com/s/ab39"},
			{ID: "s2", Name: "项目概况.md", Code: "无", Expiry: "永久有效", Mode: "仅预览", URL: "https://nas.home.example.com/s/md01"},
		},
		trash: []DemoTrashItem{
			{ID: "t1", Name: "旧版配置_backup.yml", Mount: "本地媒体", Size: "412 B", Deleted: "今天 10:22"},
			{ID: "t2", Name: "temp_preview.png", Mount: "本地媒体", Size: "98 KB", Deleted: "昨天 20:05"},
		},
		stacks: []DemoStack{
			{Name: "immich", Status: "running", Services: "4/4", CPU: "6.2%", Mem: "1.8 GB", Port: 2283, Desc: "家庭相册与 AI 检索", Tint: "#2563eb", ComposeYAML: "services:\n  immich-server:\n    image: ghcr.io/immich-app/immich-server:release\n    ports:\n      - \"2283:2283\"\n    volumes:\n      - ${UPLOAD_LOCATION}:/usr/src/app/upload\n    restart: unless-stopped\n", EnvText: "UPLOAD_LOCATION=/mnt/media/photos\nTZ=Asia/Shanghai\nDB_PASSWORD=请替换为强密码\n"},
			{Name: "jellyfin", Status: "running", Services: "1/1", CPU: "3.1%", Mem: "840 MB", Port: 8096, HasUpdate: true, Desc: "硬解影音库", Tint: "#7c3aed", ComposeYAML: "services:\n  jellyfin:\n    image: lscr.io/linuxserver/jellyfin:latest\n    ports:\n      - \"8096:8096\"\n    volumes:\n      - /mnt/media:/data/media:ro\n    restart: unless-stopped\n", EnvText: "PUID=1000\nPGID=1000\nTZ=Asia/Shanghai\n"},
			{Name: "qbittorrent", Status: "running", Services: "1/1", CPU: "1.4%", Mem: "310 MB", Port: 8085, HasUpdate: true, Blacklisted: true, Desc: "BT 下载服务", Tint: "#0284c7", ComposeYAML: "services:\n  qbittorrent:\n    image: lscr.io/linuxserver/qbittorrent:latest\n    ports:\n      - \"8085:8085\"\n    restart: unless-stopped\n", EnvText: "PUID=1000\nPGID=1000\nWEBUI_PORT=8085\n"},
			{Name: "gitea", Status: "stopped", Services: "0/1", CPU: "—", Mem: "—", Port: 3000, HasUpdate: true, Desc: "已停止 · 保留容器与卷引用", Tint: "#64748b", ComposeYAML: "services:\n  gitea:\n    image: gitea/gitea:latest\n    ports:\n      - \"3000:3000\"\n    restart: unless-stopped\n", EnvText: "USER_UID=1000\nUSER_GID=1000\n"},
			{Name: "uptime-kuma", Status: "inactive", Services: "0/1", CPU: "—", Mem: "—", Port: 3001, Desc: "非活动 · 已移除容器，保留配置", Tint: "#059669", ComposeYAML: "services:\n  uptime-kuma:\n    image: louislam/uptime-kuma:1\n    ports:\n      - \"3001:3001\"\n    restart: unless-stopped\n", EnvText: "TZ=Asia/Shanghai\n"},
		},
	}
}

func (d *DemoStore) Snapshot(isDemo bool) DemoSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	return DemoSnapshot{
		Demo:       isDemo,
		Files:      append([]DemoFile(nil), d.files...),
		Shares:     append([]DemoShare(nil), d.shares...),
		Trash:      append([]DemoTrashItem(nil), d.trash...),
		Stacks:     append([]DemoStack(nil), d.stacks...),
		Images:     append([]DemoImage(nil), d.images...),
		Volumes:    append([]DemoVolume(nil), d.volumes...),
		Networks:   append([]DemoNetwork(nil), d.networks...),
		UnusedVols: append([]string(nil), d.unusedVols...),
		Registries: append([]DemoRegistryAccount(nil), d.registries...),
		Automation: DemoAutomation{
			HostLabel:           d.automation.HostLabel,
			BackupSchedule:      d.automation.BackupSchedule,
			UpdateCheckSchedule: d.automation.UpdateCheckSchedule,
			AutoUpdateSchedule:  d.automation.AutoUpdateSchedule,
			Blacklist:           append([]string(nil), d.automation.Blacklist...),
		},
		Mounts: append([]DemoMount(nil), d.mounts...),
	}
}

func str(m map[string]any, k string) string {
	v, _ := m[k].(string)
	return v
}

func boolVal(m map[string]any, k string) bool {
	v, _ := m[k].(bool)
	return v
}

func startsWithWord(s, prefix string) bool {
	if len(s) < len(prefix) || s[:len(prefix)] != prefix {
		return false
	}
	return len(s) == len(prefix) || s[len(prefix)] == ' '
}

func (d *DemoStore) Apply(a DemoAction) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	switch a.Type {
	case "trash.purge":
		for i, item := range d.trash {
			if item.ID == str(a.Payload, "id") {
				d.trash = append(d.trash[:i], d.trash[i+1:]...)
				return "已彻底删除（演示模式）", nil
			}
		}
		return "", fmt.Errorf("trash item not found")
	case "stack.scan", "updates.check", "backup.create":
		return "演示操作已完成（未执行真实 Docker 命令）", nil
	case "stack.restart":
		for _, stack := range d.stacks {
			if stack.Name == str(a.Payload, "name") {
				return "已模拟重启 " + stack.Name, nil
			}
		}
		return "", fmt.Errorf("stack not found")
	case "file.save":
		id := str(a.Payload, "id")
		content := str(a.Payload, "content")
		for i := range d.files {
			if d.files[i].ID == id {
				d.files[i].Content = content
				d.files[i].MTime = "刚刚"
				return "已保存文件 " + d.files[i].Name, nil
			}
		}
		return "", fmt.Errorf("file not found")

	case "file.trash":
		rawIDs, _ := a.Payload["ids"].([]any)
		idSet := map[string]bool{}
		for _, r := range rawIDs {
			if s, ok := r.(string); ok {
				idSet[s] = true
			}
		}
		kept := make([]DemoFile, 0, len(d.files))
		moved := 0
		for _, f := range d.files {
			if idSet[f.ID] {
				d.trash = append([]DemoTrashItem{{
					ID:      fmt.Sprintf("t%d", time.Now().UnixNano()),
					Name:    f.Name,
					Mount:   f.Mount,
					Size:    f.Size,
					Deleted: "刚刚",
				}}, d.trash...)
				moved++
			} else {
				kept = append(kept, f)
			}
		}
		d.files = kept
		return fmt.Sprintf("已将 %d 项移入回收站", moved), nil

	case "trash.restore":
		id := str(a.Payload, "id")
		kept := make([]DemoTrashItem, 0, len(d.trash))
		for _, t := range d.trash {
			if t.ID == id {
				return "已还原「" + t.Name + "」（演示模式）", nil
			}
			kept = append(kept, t)
		}
		d.trash = kept
		return "未找到回收站条目", nil

	case "trash.empty":
		d.trash = nil
		return "已清空回收站", nil

	case "share.delete":
		id := str(a.Payload, "id")
		kept := make([]DemoShare, 0, len(d.shares))
		for _, s := range d.shares {
			if s.ID != id {
				kept = append(kept, s)
			}
		}
		d.shares = kept
		return "已取消外链分享", nil

	case "stack.state":
		name := str(a.Payload, "name")
		next := str(a.Payload, "status")
		for i := range d.stacks {
			if d.stacks[i].Name == name {
				d.stacks[i].Status = next
				switch next {
				case "running":
					d.stacks[i].Services = "1/1"
					d.stacks[i].CPU = "1.2%"
					d.stacks[i].Mem = "210 MB"
					return "已启动 / 重新部署 " + name, nil
				case "stopped":
					d.stacks[i].Services = "0/1"
					d.stacks[i].CPU = "—"
					d.stacks[i].Mem = "—"
					return "已停止 " + name + "（保留容器）", nil
				case "inactive":
					d.stacks[i].Services = "0/1"
					d.stacks[i].CPU = "—"
					d.stacks[i].Mem = "—"
					return "已停用 " + name + "（移除容器与网络，保留配置与命名卷）", nil
				}
			}
		}
		return "", fmt.Errorf("stack not found")

	case "stack.save":
		name := str(a.Payload, "name")
		desc := str(a.Payload, "description")
		yaml := str(a.Payload, "yaml")
		envText := str(a.Payload, "env")
		deploy := boolVal(a.Payload, "deploy")
		for i := range d.stacks {
			if d.stacks[i].Name == name {
				d.stacks[i].ComposeYAML = yaml
				d.stacks[i].EnvText = envText
				if desc != "" {
					d.stacks[i].Desc = desc
				}
				if deploy {
					d.stacks[i].Status = "running"
					d.stacks[i].Services = "1/1"
					return "已保存并重新部署 " + name, nil
				}
				return "已仅保存 " + name + " 的 compose.yaml 与 .env", nil
			}
		}
		// New stack creation
		st := DemoStack{
			Name:        name,
			Status:      "inactive",
			Services:    "0/1",
			CPU:         "—",
			Mem:         "—",
			Port:        8080,
			Desc:        desc,
			Tint:        "#2563eb",
			ComposeYAML: yaml,
			EnvText:     envText,
		}
		if deploy {
			st.Status = "running"
			st.Services = "1/1"
			st.CPU = "0.8%"
			st.Mem = "128 MB"
		}
		d.stacks = append([]DemoStack{st}, d.stacks...)
		if deploy {
			return "已创建并部署应用栈 " + name, nil
		}
		return "已创建应用栈 " + name + "（非活动，待部署）", nil

	case "stack.blacklist":
		name := str(a.Payload, "name")
		for i := range d.stacks {
			if d.stacks[i].Name == name {
				d.stacks[i].Blacklisted = !d.stacks[i].Blacklisted
				if d.stacks[i].Blacklisted {
					return name + " 已加入自动更新黑名单", nil
				}
				return name + " 已移出自动更新黑名单", nil
			}
		}
		return "", fmt.Errorf("stack not found")

	case "stack.update":
		name := str(a.Payload, "name")
		for i := range d.stacks {
			if d.stacks[i].Name == name {
				d.stacks[i].HasUpdate = false
				d.stacks[i].Status = "running"
				d.stacks[i].Services = "1/1"
				return "已更新并重新部署 " + name + "（演示模式，未自动备份配置）", nil
			}
		}
		return "", fmt.Errorf("stack not found")

	case "stack.delete":
		name := str(a.Payload, "name")
		kept := make([]DemoStack, 0, len(d.stacks))
		removed := false
		for _, s := range d.stacks {
			if s.Name == name {
				removed = true
				continue
			}
			kept = append(kept, s)
		}
		if !removed {
			return "", fmt.Errorf("stack not found")
		}
		d.stacks = kept
		return "已移除应用栈 " + name + "（已先备份配置，保留命名数据卷）", nil

	case "volumes.cleanup":
		kept := make([]DemoVolume, 0, len(d.volumes))
		removed := 0
		for _, v := range d.volumes {
			if !v.InUse {
				removed++
				continue
			}
			kept = append(kept, v)
		}
		d.volumes = kept
		d.unusedVols = nil
		return fmt.Sprintf("已清理 %d 个未使用数据卷（演示模式）", removed), nil

	case "volume.create":
		name := str(a.Payload, "name")
		if name == "" {
			return "", fmt.Errorf("数据卷名称不能为空")
		}
		for _, v := range d.volumes {
			if v.Name == name {
				return "", fmt.Errorf("数据卷已存在：%s", name)
			}
		}
		d.volumes = append([]DemoVolume{{Name: name, Driver: "local", InUse: false}}, d.volumes...)
		d.unusedVols = append(d.unusedVols, name)
		return fmt.Sprintf("已创建数据卷 %s（演示模式）", name), nil

	case "volume.remove":
		name := str(a.Payload, "name")
		kept := make([]DemoVolume, 0, len(d.volumes))
		removed := false
		for _, v := range d.volumes {
			if v.Name == name {
				if v.InUse {
					return "", fmt.Errorf("数据卷正在使用中，无法删除")
				}
				removed = true
				continue
			}
			kept = append(kept, v)
		}
		if !removed {
			return "", fmt.Errorf("volume not found")
		}
		d.volumes = kept
		nextUnused := make([]string, 0, len(d.unusedVols))
		for _, u := range d.unusedVols {
			if u != name && !startsWithWord(u, name) {
				nextUnused = append(nextUnused, u)
			}
		}
		d.unusedVols = nextUnused
		return fmt.Sprintf("已删除数据卷 %s（演示模式）", name), nil

	case "volume.backup":
		name := str(a.Payload, "name")
		return fmt.Sprintf("已提交数据卷备份任务：%s.tar.gz（演示模式）", name), nil

	case "network.create":
		name := str(a.Payload, "name")
		if name == "" {
			return "", fmt.Errorf("网络名称不能为空")
		}
		for _, n := range d.networks {
			if n.Name == name {
				return "", fmt.Errorf("网络已存在：%s", name)
			}
		}
		subnet := fmt.Sprintf("172.%d.0.0/16", 21+len(d.networks)%20)
		d.networks = append([]DemoNetwork{{
			ID:         fmt.Sprintf("net-%d", time.Now().UnixNano()),
			Name:       name,
			Driver:     "bridge",
			Subnet:     subnet,
			Containers: 0,
		}}, d.networks...)
		return fmt.Sprintf("已创建 bridge 网络 %s（%s，演示模式）", name, subnet), nil

	case "network.remove":
		name := str(a.Payload, "name")
		if name == "bridge" || name == "host" || name == "none" {
			return "", fmt.Errorf("系统默认网络不可删除")
		}
		kept := make([]DemoNetwork, 0, len(d.networks))
		removed := false
		for _, n := range d.networks {
			if n.Name == name {
				if n.Containers > 0 {
					return "", fmt.Errorf("网络仍有已连接容器，无法删除")
				}
				removed = true
				continue
			}
			kept = append(kept, n)
		}
		if !removed {
			return "", fmt.Errorf("network not found")
		}
		d.networks = kept
		return fmt.Sprintf("已移除网络 %s（演示模式）", name), nil

	case "registry.login":
		server := str(a.Payload, "server")
		platform := str(a.Payload, "platform")
		username := str(a.Payload, "username")
		if server == "" || username == "" {
			return "", fmt.Errorf("仓库地址与用户名不能为空")
		}
		updated := false
		for i := range d.registries {
			if d.registries[i].Server == server {
				d.registries[i].Username = username
				d.registries[i].Platform = platform
				updated = true
				break
			}
		}
		if !updated {
			d.registries = append(d.registries, DemoRegistryAccount{
				Server:   server,
				Platform: platform,
				Username: username,
			})
		}
		return fmt.Sprintf("已登录镜像仓库 %s（%s，演示模式）", server, username), nil

	case "registry.logout":
		server := str(a.Payload, "server")
		kept := make([]DemoRegistryAccount, 0, len(d.registries))
		for _, r := range d.registries {
			if r.Server != server {
				kept = append(kept, r)
			}
		}
		d.registries = kept
		return fmt.Sprintf("已退出镜像仓库 %s（演示模式）", server), nil

	case "settings.automation":
		if label := str(a.Payload, "hostLabel"); label != "" {
			d.automation.HostLabel = label
		}
		if v := str(a.Payload, "backupSchedule"); v != "" {
			d.automation.BackupSchedule = v
		}
		if v := str(a.Payload, "updateCheckSchedule"); v != "" {
			d.automation.UpdateCheckSchedule = v
		}
		if v := str(a.Payload, "autoUpdateSchedule"); v != "" {
			d.automation.AutoUpdateSchedule = v
		}
		if raw, ok := a.Payload["blacklist"].([]any); ok {
			bl := make([]string, 0, len(raw))
			for _, x := range raw {
				if s, ok := x.(string); ok && s != "" {
					bl = append(bl, s)
				}
			}
			d.automation.Blacklist = bl
		}
		return "已保存自动化与定时任务设置（演示模式）", nil

	case "mount.save":
		id := str(a.Payload, "id")
		m := DemoMount{
			ID:     id,
			Name:   str(a.Payload, "name"),
			Type:   str(a.Payload, "type"),
			Path:   str(a.Payload, "path"),
			Access: str(a.Payload, "access"),
			Note:   str(a.Payload, "note"),
		}
		if m.Name == "" || m.Path == "" {
			return "", fmt.Errorf("请填写挂载名称与路径/地址")
		}
		if m.ID == "" {
			m.ID = fmt.Sprintf("m%d", time.Now().UnixNano())
			d.mounts = append(d.mounts, m)
			return fmt.Sprintf("已新增挂载卷「%s」（演示模式）", m.Name), nil
		}
		for i := range d.mounts {
			if d.mounts[i].ID == m.ID {
				d.mounts[i] = m
				return fmt.Sprintf("已更新挂载卷「%s」（演示模式）", m.Name), nil
			}
		}
		return "", fmt.Errorf("mount not found")

	case "mount.delete":
		id := str(a.Payload, "id")
		if len(d.mounts) <= 1 {
			return "", fmt.Errorf("至少保留一个挂载卷")
		}
		kept := make([]DemoMount, 0, len(d.mounts))
		for _, m := range d.mounts {
			if m.ID != id {
				kept = append(kept, m)
			}
		}
		d.mounts = kept
		return "已移除挂载卷（演示模式）", nil

	case "image.pull":
		ref := str(a.Payload, "image")
		if ref == "" {
			return "", fmt.Errorf("镜像地址不能为空")
		}
		repo, tag := ref, "latest"
		for i := len(ref) - 1; i >= 0; i-- {
			if ref[i] == ':' {
				repo, tag = ref[:i], ref[i+1:]
				break
			}
			if ref[i] == '/' {
				break
			}
		}
		d.images = append([]DemoImage{{
			ID:         fmt.Sprintf("sha256:%x", time.Now().UnixNano()),
			Repository: repo,
			Tag:        tag,
			SizeMB:     86,
			InUse:      false,
		}}, d.images...)
		return fmt.Sprintf("已拉取镜像 %s:%s（演示模式）", repo, tag), nil

	case "image.push":
		target := str(a.Payload, "targetRef")
		if target == "" {
			return "", fmt.Errorf("目标镜像引用不能为空")
		}
		return fmt.Sprintf("已推送镜像至 %s（演示模式，未实际连接仓库）", target), nil

	case "image.remove":
		id := str(a.Payload, "id")
		repo := str(a.Payload, "repository")
		tag := str(a.Payload, "tag")
		kept := make([]DemoImage, 0, len(d.images))
		removed := false
		for _, img := range d.images {
			if img.ID == id && img.Repository == repo && img.Tag == tag {
				if img.InUse {
					return "", fmt.Errorf("镜像正被容器引用，无法删除")
				}
				removed = true
				continue
			}
			kept = append(kept, img)
		}
		if !removed {
			return "", fmt.Errorf("image not found")
		}
		d.images = kept
		return fmt.Sprintf("已删除镜像 %s:%s（演示模式）", repo, tag), nil

	case "image.prune":
		all := boolVal(a.Payload, "all")
		kept := make([]DemoImage, 0, len(d.images))
		removed := 0
		freed := 0
		for _, img := range d.images {
			isDangling := img.Repository == "<none>" || img.Tag == "<none>"
			if !img.InUse && (all || isDangling) {
				removed++
				freed += img.SizeMB
				continue
			}
			kept = append(kept, img)
		}
		d.images = kept
		return fmt.Sprintf("已清理 %d 个未使用镜像，估算释放 %d MB（演示模式）", removed, freed), nil

	default:
		return "", fmt.Errorf("unknown action: %s", a.Type)
	}
}
