package server

import (
	"context"
	"encoding/json"
	"harbordesk/internal/stackpier"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func systemRelease() string {
	b, _ := os.ReadFile("/etc/os-release")
	for line := range strings.SplitSeq(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(v, "\"")
		}
	}
	return ""
}
func currentRevision() string {
	v := os.Getenv("HD_BUILD_REV")
	if v == "" {
		const dir = "/etc/nixos/nixos-homestead/.git/"
		b, _ := os.ReadFile(dir + "HEAD")
		v = strings.TrimSpace(string(b))
		if strings.HasPrefix(v, "ref: refs/heads/") && !strings.Contains(v, "..") {
			b, _ = os.ReadFile(dir + strings.TrimPrefix(v, "ref: "))
			v = strings.TrimSpace(string(b))
		}
	}
	if regexp.MustCompile("^[0-9a-f]{7,64}$").MatchString(v) {
		return v[:min(12, len(v))]
	}
	return ""
}
func (s *Server) managedUsage(ctx context.Context) map[string]int64 {
	// Keep an unavailable path distinct from an empty directory.
	totals := map[string]int64{}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for _, name := range []string{"cache", "backups", "logs", "uploads"} {
		p := filepath.Join(s.cfg.DataDir, name)
		b, e := exec.CommandContext(ctx, "du", "-sx", "-B1", "--", p).Output()
		if e == nil {
			if n, e := strconv.ParseInt(strings.SplitN(string(b), "\t", 2)[0], 10, 64); e == nil {
				totals[name] = n
			}
		}
	}
	jobs, _ := s.jobs()
	for _, j := range jobs {
		if j.Kind != "restic" || !strings.HasPrefix(j.Target, "/") {
			continue
		}
		b, e := exec.CommandContext(ctx, "du", "-sx", "-B1", "--", j.Target).Output()
		if e == nil {
			if n, e := strconv.ParseInt(strings.SplitN(string(b), "\t", 2)[0], 10, 64); e == nil {
				totals["仓库 · "+j.Name] = n
			}
		}
	}
	ids, _ := dockerRead(ctx, "ps", "-aq", "--no-trunc")
	args := []string{"inspect", "--type", "container", "--format", "{{.LogPath}}"}
	for _, id := range strings.Fields(ids) {
		if dockerID.MatchString(id) {
			args = append(args, id)
		}
	}
	if len(args) > 5 {
		if output, e := dockerRead(ctx, args...); e == nil {
			for log := range strings.SplitSeq(output, "\n") {
				if info, e := os.Lstat(log); e == nil && info.Mode().IsRegular() {
					totals["Docker 当前可读日志"] += info.Size()
				}
			}
		}
	}
	return totals
}

// Snapshot expensive Docker statistics once a day, outside the overview request.
func (s *Server) sampleUsage(ctx context.Context) {
	totals := s.managedUsage(ctx)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if dump, err := dockerRead(ctx, "system", "df", "--format", "{{json .}}"); err == nil {
		labels := map[string]string{"Images": "Docker 镜像", "Containers": "Docker 可写层", "Local Volumes": "Docker 本地卷", "Build Cache": "Docker 构建缓存"}
		for line := range strings.SplitSeq(dump, "\n") {
			var row struct{ Type, Size string }
			if json.Unmarshal([]byte(line), &row) == nil && labels[row.Type] != "" && strings.HasSuffix(row.Size, "B") {
				totals[labels[row.Type]] = stackpier.DockerSizeBytes(row.Size)
			}
		}
	}
	body, _ := json.Marshal(totals)
	_, _ = s.fsDB.SQL.ExecContext(ctx, "INSERT OR REPLACE INTO personal_usage(day,totals) VALUES(?,?)", time.Now().Unix()/86400, string(body))
}

func (s *Server) usageHistory(ctx context.Context, usage map[string]int64) map[string]map[int]int64 {
	today := time.Now().Unix() / 86400
	deltas := map[string]map[int]int64{}
	for _, days := range []int{0, 7, 30, 90} {
		var raw string
		var snapshot map[string]int64
		day := today - int64(days)
		err := s.fsDB.Reader().QueryRowContext(ctx, "SELECT totals FROM personal_usage WHERE day BETWEEN ? AND ? ORDER BY day DESC LIMIT 1", day-1, day).Scan(&raw)
		if err != nil || json.Unmarshal([]byte(raw), &snapshot) != nil {
			continue
		}
		for k, n := range snapshot {
			if days == 0 {
				if strings.HasPrefix(k, "Docker ") && k != "Docker 当前可读日志" {
					usage[k] = n
				}
			} else if current, ok := usage[k]; ok {
				if deltas[k] == nil {
					deltas[k] = map[int]int64{}
				}
				deltas[k][days] = current - n
			}
		}
	}
	return deltas
}
