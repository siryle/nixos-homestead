package fsops

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type FileMeta struct {
	CreatedAt *time.Time
	AccessAt  *time.Time
	Owner     string
	Group     string
}

type idMapCache struct {
	mu      sync.RWMutex
	path    string
	modTime time.Time
	checked time.Time
	entries map[uint32]string
}

func (c *idMapCache) lookup(id uint32) string {
	now := time.Now()
	c.mu.RLock()
	needReload := c.entries == nil || now.Sub(c.checked) > 15*time.Second
	if !needReload {
		name, ok := c.entries[id]
		c.mu.RUnlock()
		if ok {
			return name
		}
		return strconv.FormatUint(uint64(id), 10)
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries != nil && now.Sub(c.checked) <= 15*time.Second {
		if name, ok := c.entries[id]; ok {
			return name
		}
		return strconv.FormatUint(uint64(id), 10)
	}
	c.checked = now
	fi, err := os.Stat(c.path)
	if err == nil && (c.entries == nil || !fi.ModTime().Equal(c.modTime)) {
		if raw, rerr := os.ReadFile(c.path); rerr == nil {
			c.entries = parseIDMap(string(raw))
			c.modTime = fi.ModTime()
		}
	}
	if name, ok := c.entries[id]; ok {
		return name
	}
	return strconv.FormatUint(uint64(id), 10)
}

// parseIDMap parses colon-separated /etc/passwd or /etc/group content (name:pass:id:...).
// Works purely in Go with CGO_ENABLED=0 across Debian, Alpine, and NixOS.
func parseIDMap(content string) map[uint32]string {
	out := make(map[uint32]string)
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, ":", 4)
		if len(parts) < 3 || parts[0] == "" {
			continue
		}
		id, err := strconv.ParseUint(parts[2], 10, 32)
		if err != nil {
			continue
		}
		out[uint32(id)] = parts[0]
	}
	return out
}
