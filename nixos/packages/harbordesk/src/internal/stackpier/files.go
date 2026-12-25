package stackpier

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"

	"go.yaml.in/yaml/v3"

	"harbordesk/internal/fsutil"
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
var resourcePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/@-]{0,255}$`)

const (
	maxComposeBytes int64 = 512000
	maxEnvBytes     int64 = 256000
)

var composeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

func assertName(v string) error {
	if !namePattern.MatchString(v) {
		return errors.New("名称必须以小写字母或数字开头，仅包含小写字母、数字、- 和 _，最多 63 字符")
	}
	return nil
}

func assertResource(v string) error {
	if !resourcePattern.MatchString(v) {
		return errors.New("资源标识不合法")
	}
	return nil
}

// Match JavaScript's UTF-16 length for existing request limits and passwords.
func textLen(s string) int { return len(utf16.Encode([]rune(s))) }

type composeConfig struct {
	Services map[string]map[string]any `yaml:"services"`
}

func validateCompose(source string) (composeConfig, error) {
	var c composeConfig
	if int64(len(source)) > maxComposeBytes {
		return c, errors.New("Compose 文件不能超过 512 KB")
	}
	decoder := yaml.NewDecoder(strings.NewReader(source))
	if err := decoder.Decode(&c); err != nil {
		return c, errors.New("YAML 格式错误：" + err.Error())
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return c, errors.New("Compose 只能包含一个 YAML 文档")
	}
	if len(c.Services) == 0 {
		return c, errors.New("Compose 必须包含至少一个 services 服务")
	}
	for _, s := range c.Services {
		if len(s) == 0 || (s["image"] == nil && s["build"] == nil) || (s["image"] == "" && s["build"] == nil) {
			return c, errors.New("每个服务必须包含 image 或 build")
		}
	}
	return c, nil
}

func randomID(n int) string {
	b := make([]byte, n)
	// crypto/rand.Read is guaranteed not to fail on Go 1.24+.
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func hash(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }

func hashFile(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func persistText(file string, data []byte) error {
	return fsutil.AtomicWrite(file, data, 0o600)
}

func persist(file string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return persistText(file, b)
}

func load(file string, v any) error {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func stackPath(root, name string) (string, error) {
	if err := assertName(name); err != nil {
		return "", err
	}
	candidate := filepath.Join(root, name)
	entry, err := os.Lstat(candidate)
	if errors.Is(err, os.ErrNotExist) {
		return candidate, nil
	}
	if err != nil {
		return "", err
	}
	if entry.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("不支持符号链接项目目录")
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	if filepath.Dir(resolved) != resolvedRoot {
		return "", errors.New("项目路径超出管理目录")
	}
	for _, file := range append(append([]string{}, composeFiles...), ".env", ".stackpier.json", imagePinsFile) {
		info, err := os.Lstat(filepath.Join(candidate, file))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("项目文件不允许使用符号链接")
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("项目文件必须是普通文件")
		}
	}
	return candidate, nil
}

func readLimited(file string, limit int64) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("文件超过 %d KB", limit/1000)
	}
	return data, nil
}

func readEnv(folder string) (string, error) {
	data, err := readLimited(filepath.Join(folder, ".env"), maxEnvBytes)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(data), err
}
