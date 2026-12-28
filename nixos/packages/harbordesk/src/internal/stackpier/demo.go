package stackpier

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

func createDemo() Snapshot {
	type def struct {
		name, description, icon, color string
		services                       int
		running, update                bool
		image, port                    string
		cpu, memory                    float64
		hours                          int
	}
	defs := []def{
		{"immich", "家庭照片与视频，妥善珍藏每一刻", "camera", "#7b68db", 4, true, true, "ghcr.io/immich-app/immich-server:release", "2283:2283", 2.4, 1232, 2},
		{"nginx-proxy-manager", "统一管理反向代理与 SSL 证书", "globe", "#20a588", 2, true, true, "jc21/nginx-proxy-manager:latest", "81:81", .3, 186, 6},
		{"vaultwarden", "属于自己的安全密码保险库", "shield", "#4385df", 1, true, false, "vaultwarden/server:latest", "8082:80", .1, 64, 24},
		{"monitoring", "Prometheus + Grafana 可观测性平台", "chart", "#e89739", 3, true, true, "grafana/grafana:latest", "3000:3000", 1.6, 768, 3},
		{"homepage", "所有服务的起点，一个整洁的主页", "layout", "#5380be", 1, true, false, "ghcr.io/gethomepage/homepage:latest", "3002:3000", .2, 96, 48},
		{"paperless-ngx", "让文档井井有条的无纸化档案库", "file", "#38a574", 3, false, false, "ghcr.io/paperless-ngx/paperless-ngx:latest", "8000:8000", 0, 0, 72},
	}
	s := emptySnapshot()
	s.Info = Info{Name: "homelab-server", Version: "27.5.1", OS: "Ubuntu 24.04.2 LTS", Arch: "x86_64", CPUs: 8, TotalMemory: 16 * math.Pow(1024, 3),
		CPU: ptr(12.4), UsedMemory: ptr(4.28 * math.Pow(1024, 3)), Uptime: "12 天 6 小时", Connected: true}
	s.Networks = append(s.Networks, Network{ID: "bridge", Name: "bridge", Driver: "bridge", Scope: "local", Subnet: "172.17.0.0/16", Containers: 0})
	for i, d := range defs {
		status, running := "stopped", 0
		if d.running {
			status, running = "running", d.services
		}
		compose := fmt.Sprintf("services:\n  app:\n    image: %s\n    restart: unless-stopped\n    ports:\n      - \"%s\"\n", d.image, d.port)
		s.Stacks = append(s.Stacks, Stack{ID: d.name, Name: d.name, Description: d.description, Icon: d.icon, Color: d.color, Services: d.services, Status: status,
			UpdateAvailable: d.update, Running: running, Managed: true, CPU: ptr(d.cpu), Memory: ptr(d.memory), Ports: []string{d.port}, Images: []string{d.image},
			UpdatedAt: timestamp(time.Now().Add(-time.Duration(d.hours) * time.Hour)), Compose: compose, ComposeFile: "/opt/stacks/" + d.name + "/compose.yaml"})
		for j := 0; j < d.services; j++ {
			service, image, port, cpu := "app", d.image, d.port, d.cpu
			if j > 0 {
				service = []string{"redis", "database", "worker"}[j-1]
				image = []string{"redis:7-alpine", "postgres:16-alpine", "alpine:3.21"}[j-1]
				port = ""
				cpu = .1
			}
			state, display := "exited", "Exited (0) 3 days ago"
			if d.running {
				state, display = "running", "Up 3 days (healthy)"
			}
			s.Containers = append(s.Containers, Container{ID: fmt.Sprintf("%s-%d", d.name, j+1), Name: d.name + "-" + service + "-1", Image: image, Stack: d.name, Service: service, State: state, Status: display,
				CPU: ptr(cpu), Memory: ptr(math.Round(d.memory / float64(d.services))), Ports: port})
		}
		s.Networks = append(s.Networks, Network{ID: d.name + "_default", Name: d.name + "_default", Driver: "bridge", Scope: "local", Subnet: fmt.Sprintf("172.%d.0.0/16", 18+i), Containers: d.services})
	}
	tags := []string{}
	for _, c := range s.Containers {
		if !slices.Contains(tags, c.Image) {
			tags = append(tags, c.Image)
		}
	}
	for i, tag := range tags {
		index := strings.LastIndex(tag, ":")
		s.Images = append(s.Images, Image{fmt.Sprintf("sha256:demo%010d", i), tag[:index], tag[index+1:], float64([]int{487, 32, 242, 8, 96, 185, 312, 165, 287}[i%9]) * 1024 * 1024, timestamp(time.Now().Add(-time.Duration(24*(i+2)) * time.Hour)), true})
	}
	for i, size := range []int{312, 185, 487} {
		s.Images = append(s.Images, Image{fmt.Sprintf("sha256:unused%d", i), "<none>", "<none>", float64(size) * 1024 * 1024, timestamp(time.Now().Add(-16 * 24 * time.Hour)), false})
	}
	s.Networks = append(s.Networks, Network{ID: "host", Name: "host", Driver: "host", Scope: "local", Subnet: "—", Containers: 0}, Network{ID: "none", Name: "none", Driver: "null", Scope: "local", Subnet: "—", Containers: 0})
	for _, name := range []string{"immich_library", "immich_postgres", "grafana_data", "paperless_data", "old_redis_data"} {
		s.Volumes = append(s.Volumes, Volume{name, "local", "/var/lib/docker/volumes/" + name + "/_data", name != "old_redis_data"})
	}
	return s
}
