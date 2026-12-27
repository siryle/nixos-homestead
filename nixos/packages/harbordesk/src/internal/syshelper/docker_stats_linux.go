package syshelper

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func dockerRules(ctx context.Context) map[string]string {
	out := map[string]string{}
	for _, tool := range []string{"iptables", "ip6tables"} {
		for _, chain := range []string{"homelab-docker-pub", "homelab-docker-host"} {
			key := tool + " · " + chain
			b, e := runTool(ctx, 3*time.Second, tool, "-w", "1", "-S", chain)
			if e != nil {
				out[key] = "规则链不可用"
				continue
			}
			lines := []string{}
			for _, line := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(line, "-A "+chain+" ") {
					lines = append(lines, strings.TrimPrefix(line, "-A "+chain+" "))
				}
			}
			if len(lines) == 0 {
				out[key] = "无规则"
				continue
			}
			out[key] = strings.Join(lines, "\n")
		}
	}
	return out
}
func dockerLogSize() (int64, error) {
	path := os.Getenv("HD_DOCKER_ROOT")
	if !filepath.IsAbs(path) || path == "/" {
		return 0, errors.New("未配置 Docker 数据目录")
	}
	root, e := os.OpenRoot(filepath.Join(path, "containers"))
	if e != nil {
		return 0, e
	}
	defer root.Close()
	var size int64
	err := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			if strings.Contains(p, "/") && d.Name() != "local-logs" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || (!strings.Contains(p, "/local-logs/") && !strings.Contains(d.Name(), "-json.log")) {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		size += info.Size()
		return nil
	})
	return size, err
}
