package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

type InitialMount struct {
	Name     string
	Slug     string
	Path     string
	ReadOnly bool
}

type Config struct {
	Port              string
	ConfigDir         string
	CacheDir          string
	SearchIndexDBPath string
	UploadTmpDir      string
	DBPath            string
	Secret            []byte
	AdminUser         string
	AdminPass         string
	Mounts            []InitialMount
	AutoScanMnt       string
	CORSOrigins       []string
}

func loadOrCreateSecret(configDir, fromEnv string) ([]byte, error) {
	if strings.TrimSpace(fromEnv) != "" {
		return []byte(fromEnv), nil
	}
	keyPath := filepath.Join(configDir, "secret.key")
	if b, err := os.ReadFile(keyPath); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return []byte(strings.TrimSpace(string(b))), nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	hexKey := hex.EncodeToString(raw)
	if err := os.WriteFile(keyPath, []byte(hexKey), 0o600); err != nil {
		return nil, err
	}
	return []byte(hexKey), nil
}

// parseMounts parses "name:/path:rw,backup:/mnt/backup:ro"
// Supports Windows paths like "docs:D:\Data\Docs:rw" by checking trailing :ro/:rw.
func parseMounts(raw string) []InitialMount {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out []InitialMount
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		ro := false
		if strings.HasSuffix(part, ":ro") {
			ro = true
			part = strings.TrimSuffix(part, ":ro")
		} else if strings.HasSuffix(part, ":rw") {
			part = strings.TrimSuffix(part, ":rw")
		}
		idx := strings.Index(part, ":")
		if idx <= 0 {
			continue
		}
		name := strings.TrimSpace(part[:idx])
		path := strings.TrimSpace(part[idx+1:])
		if name == "" || path == "" {
			continue
		}
		absPath, err := filepath.Abs(path)
		if err != nil {
			absPath = path
		}
		out = append(out, InitialMount{
			Name:     name,
			Slug:     SanitizeSlug(name),
			Path:     absPath,
			ReadOnly: ro,
		})
	}
	return out
}

func SanitizeSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '/':
			b.WriteRune('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "volume"
	}
	return res
}
