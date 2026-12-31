package server

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	fsstore "harbordesk/internal/fileshelf/store"
)

// rcloneObscureKey is rclone's documented public fixed AES-256 key for config password obscuring.
var rcloneObscureKey = []byte{
	0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d,
	0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
	0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb,
	0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38,
}

func rcloneObscure(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	block, err := aes.NewCipher(rcloneObscureKey)
	if err != nil {
		return "", err
	}
	buf := make([]byte, aes.BlockSize+len(plain))
	iv := buf[:aes.BlockSize]
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return "", err
	}
	cipher.NewCTR(block, iv).XORKeyStream(buf[aes.BlockSize:], []byte(plain))
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func formatSFTPRclonePath(raw string) string {
	p := path.Clean(strings.TrimSpace(raw))
	if p == "" || p == "." {
		return ""
	}
	return p
}

func encodeResticSFTPPath(raw string) string {
	p := path.Clean(strings.TrimSpace(raw))
	abs := strings.HasPrefix(p, "/")
	trimmed := strings.TrimPrefix(p, "/")
	var parts []string
	if trimmed != "" && trimmed != "." {
		for _, seg := range strings.Split(trimmed, "/") {
			parts = append(parts, url.PathEscape(seg))
		}
	}
	encoded := strings.Join(parts, "/")
	if abs {
		return "//" + encoded
	}
	return "/" + encoded
}

func stripINISection(conf, section string) string {
	if strings.TrimSpace(conf) == "" || section == "" {
		return strings.TrimSpace(conf)
	}
	targetHeader := "[" + strings.ToLower(strings.TrimSpace(section)) + "]"
	var out []string
	skipping := false
	for _, line := range strings.Split(conf, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			skipping = strings.ToLower(trimmed) == targetHeader
		}
		if !skipping {
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// BackupTargetConfig stores structured visual configuration for backup targets
// (local / s3 / sftp / rest / rclone), eliminating the need to hand-write
// URLs or rclone.conf INI files. Secret fields are encrypted at rest and never
// returned in API views.
type BackupTargetConfig struct {
	Type string `json:"type"` // local | s3 | sftp | rest | rclone

	// S3 (native for restic `s3:`, or auto-generated `[remote] type=s3` for rclone)
	S3Provider  string `json:"s3Provider,omitempty"`
	S3Endpoint  string `json:"s3Endpoint,omitempty"`
	S3Region    string `json:"s3Region,omitempty"`
	S3Bucket    string `json:"s3Bucket,omitempty"`
	S3Prefix    string `json:"s3Prefix,omitempty"`
	S3AccessKey string `json:"s3AccessKey,omitempty"`
	S3SecretKey string `json:"s3SecretKey,omitempty"`

	// SFTP (restic `sftp://...` with SSH key, or auto-generated `[remote] type=sftp` for rclone)
	SFTPHost     string `json:"sftpHost,omitempty"`
	SFTPPort     int    `json:"sftpPort,omitempty"`
	SFTPUser     string `json:"sftpUser,omitempty"`
	SFTPPath     string `json:"sftpPath,omitempty"`
	SFTPKeyPath  string `json:"sftpKeyPath,omitempty"`
	SFTPPassword string `json:"sftpPassword,omitempty"`

	// REST Server (restic `rest:https://host:port/path` with env auth)
	RESTURL      string `json:"restUrl,omitempty"`
	RESTUsername string `json:"restUsername,omitempty"`
	RESTPassword string `json:"restPassword,omitempty"`

	// Rclone remote visual builder (used when Type == "rclone")
	RcloneRemote  string `json:"rcloneRemote,omitempty"`  // remote section name, default "cloud"
	RclonePath    string `json:"rclonePath,omitempty"`    // remote bucket/folder path
	RcloneBackend string `json:"rcloneBackend,omitempty"` // s3 | sftp | webdav | custom

	// WebDAV (for rclone visual builder when RcloneBackend == "webdav")
	WebDAVURL      string `json:"webdavUrl,omitempty"`
	WebDAVVendor   string `json:"webdavVendor,omitempty"`
	WebDAVUser     string `json:"webdavUser,omitempty"`
	WebDAVPassword string `json:"webdavPassword,omitempty"`
}

// BackupTargetConfigView is the sanitized API response view (no plaintext secrets).
type BackupTargetConfigView struct {
	Type              string `json:"type"`
	S3Provider        string `json:"s3Provider,omitempty"`
	S3Endpoint        string `json:"s3Endpoint,omitempty"`
	S3Region          string `json:"s3Region,omitempty"`
	S3Bucket          string `json:"s3Bucket,omitempty"`
	S3Prefix          string `json:"s3Prefix,omitempty"`
	S3AccessKey       string `json:"s3AccessKey,omitempty"`
	HasS3SecretKey    bool   `json:"hasS3SecretKey,omitempty"`
	SFTPHost          string `json:"sftpHost,omitempty"`
	SFTPPort          int    `json:"sftpPort,omitempty"`
	SFTPUser          string `json:"sftpUser,omitempty"`
	SFTPPath          string `json:"sftpPath,omitempty"`
	SFTPKeyPath       string `json:"sftpKeyPath,omitempty"`
	HasSFTPPassword   bool   `json:"hasSftpPassword,omitempty"`
	RESTURL           string `json:"restUrl,omitempty"`
	RESTUsername      string `json:"restUsername,omitempty"`
	HasRESTPassword   bool   `json:"hasRestPassword,omitempty"`
	RcloneRemote      string `json:"rcloneRemote,omitempty"`
	RclonePath        string `json:"rclonePath,omitempty"`
	RcloneBackend     string `json:"rcloneBackend,omitempty"`
	WebDAVURL         string `json:"webdavUrl,omitempty"`
	WebDAVVendor      string `json:"webdavVendor,omitempty"`
	WebDAVUser        string `json:"webdavUser,omitempty"`
	HasWebDAVPassword bool   `json:"hasWebdavPassword,omitempty"`
}

var (
	reRemoteSectionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$`)
	reSafeKeyPath       = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
)

func (c *BackupTargetConfig) view() *BackupTargetConfigView {
	if c == nil || c.Type == "" {
		return nil
	}
	return &BackupTargetConfigView{
		Type:              c.Type,
		S3Provider:        c.S3Provider,
		S3Endpoint:        c.S3Endpoint,
		S3Region:          c.S3Region,
		S3Bucket:          c.S3Bucket,
		S3Prefix:          c.S3Prefix,
		S3AccessKey:       c.S3AccessKey,
		HasS3SecretKey:    c.S3SecretKey != "",
		SFTPHost:          c.SFTPHost,
		SFTPPort:          c.SFTPPort,
		SFTPUser:          c.SFTPUser,
		SFTPPath:          c.SFTPPath,
		SFTPKeyPath:       c.SFTPKeyPath,
		HasSFTPPassword:   c.SFTPPassword != "",
		RESTURL:           c.RESTURL,
		RESTUsername:      c.RESTUsername,
		HasRESTPassword:   c.RESTPassword != "",
		RcloneRemote:      c.RcloneRemote,
		RclonePath:        c.RclonePath,
		RcloneBackend:     c.RcloneBackend,
		WebDAVURL:         c.WebDAVURL,
		WebDAVVendor:      c.WebDAVVendor,
		WebDAVUser:        c.WebDAVUser,
		HasWebDAVPassword: c.WebDAVPassword != "",
	}
}

func (c *BackupTargetConfig) secrets() []string {
	if c == nil {
		return nil
	}
	var out []string
	for _, s := range []string{c.S3SecretKey, c.SFTPPassword, c.RESTPassword, c.WebDAVPassword} {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func protectBackupTargetConfig(c *BackupTargetConfig) (*BackupTargetConfig, error) {
	if c == nil {
		return nil, nil
	}
	cp := *c
	var err error
	if cp.S3SecretKey != "" {
		if cp.S3SecretKey, err = fsstore.ProtectConfigJSON(cp.S3SecretKey); err != nil {
			return nil, err
		}
	}
	if cp.SFTPPassword != "" {
		if cp.SFTPPassword, err = fsstore.ProtectConfigJSON(cp.SFTPPassword); err != nil {
			return nil, err
		}
	}
	if cp.RESTPassword != "" {
		if cp.RESTPassword, err = fsstore.ProtectConfigJSON(cp.RESTPassword); err != nil {
			return nil, err
		}
	}
	if cp.WebDAVPassword != "" {
		if cp.WebDAVPassword, err = fsstore.ProtectConfigJSON(cp.WebDAVPassword); err != nil {
			return nil, err
		}
	}
	return &cp, nil
}

func unprotectBackupTargetConfig(c *BackupTargetConfig) string {
	if c == nil {
		return ""
	}
	var errs []string
	decrypt := func(label string, field *string) {
		if *field == "" {
			return
		}
		plain, err := fsstore.UnprotectConfigJSON(*field)
		if err != nil {
			*field = ""
			errs = append(errs, label+"解密失败，请重新填写")
			return
		}
		*field = plain
	}
	decrypt("S3 Secret Key", &c.S3SecretKey)
	decrypt("SFTP 密码", &c.SFTPPassword)
	decrypt("REST 密码", &c.RESTPassword)
	decrypt("WebDAV 密码", &c.WebDAVPassword)
	return strings.Join(errs, "；")
}

func hasControlOrNewline(s string) bool {
	return strings.ContainsAny(s, "\x00\r\n")
}

func normalizeTargetField(s, label string, maxLen int) (string, error) {
	v := strings.TrimSpace(s)
	if hasControlOrNewline(v) {
		return "", fmt.Errorf("%s 不能包含换行符或空字符", label)
	}
	if len(v) > maxLen {
		return "", fmt.Errorf("%s 长度超出限制", label)
	}
	return v, nil
}

// buildTargetFromConfig validates structured target fields, preserves existing
// secrets when omitted during edits, and returns the canonical target string
// (e.g. s3:https://..., sftp://..., rest:https://..., rclone:cloud:path).
func buildTargetFromConfig(kind string, prev *BackupTargetConfig, in *BackupTargetConfig, clearSecret bool) (target string, cfg *BackupTargetConfig, err error) {
	if in == nil {
		return "", nil, nil
	}
	typ := strings.ToLower(strings.TrimSpace(in.Type))
	if typ == "" || typ == "local" {
		return "", nil, nil
	}
	out := BackupTargetConfig{Type: typ}
	keepSecret := func(newVal, oldVal string) string {
		if clearSecret {
			return ""
		}
		if newVal != "" {
			return newVal
		}
		if prev != nil && prev.Type == typ {
			return oldVal
		}
		return ""
	}
	prevVal := func(fn func(*BackupTargetConfig) string) string {
		if prev != nil && prev.Type == typ {
			return fn(prev)
		}
		return ""
	}

	validateS3 := func(requireBucket bool) error {
		var e error
		if out.S3Provider, e = normalizeTargetField(in.S3Provider, "S3 服务商", 64); e != nil {
			return e
		}
		if out.S3Endpoint, e = normalizeTargetField(in.S3Endpoint, "S3 Endpoint", 256); e != nil {
			return e
		}
		if out.S3Region, e = normalizeTargetField(in.S3Region, "S3 Region", 64); e != nil {
			return e
		}
		if out.S3Bucket, e = normalizeTargetField(in.S3Bucket, "S3 Bucket", 128); e != nil {
			return e
		}
		if out.S3Prefix, e = normalizeTargetField(in.S3Prefix, "S3 路径前缀", 512); e != nil {
			return e
		}
		out.S3Prefix = strings.Trim(out.S3Prefix, "/")
		if out.S3AccessKey, e = normalizeTargetField(in.S3AccessKey, "S3 Access Key", 256); e != nil {
			return e
		}
		if hasControlOrNewline(in.S3SecretKey) {
			return errors.New("S3 Secret Key 不能包含换行符")
		}
		out.S3SecretKey = keepSecret(strings.TrimSpace(in.S3SecretKey), prevVal(func(p *BackupTargetConfig) string { return p.S3SecretKey }))
		if requireBucket && out.S3Bucket == "" {
			return errors.New("请填写 S3 Bucket 名称")
		}
		if out.S3Endpoint != "" {
			ep := out.S3Endpoint
			if !strings.Contains(ep, "://") {
				ep = "https://" + ep
			}
			u, uerr := url.Parse(ep)
			if uerr != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
				return errors.New("S3 Endpoint 格式无效（例如 https://s3.example.com 或 s3.amazonaws.com）")
			}
			if u.User != nil {
				return errors.New("请勿将 Access Key / Secret Key 写入 S3 Endpoint URL，请填写在下方密钥栏")
			}
			out.S3Endpoint = strings.TrimRight(u.String(), "/")
		}
		if strings.Contains(out.S3Bucket, "/") || strings.Contains(out.S3Bucket, "..") {
			return errors.New("S3 Bucket 名称不能包含斜杠或 '..'")
		}
		if strings.Contains(out.S3Prefix, "..") {
			return errors.New("S3 路径前缀不能包含 '..'")
		}
		if out.S3AccessKey == "" || out.S3SecretKey == "" {
			return errors.New("请填写 S3 Access Key 和 Secret Key")
		}
		return nil
	}

	validateSFTP := func() error {
		var e error
		if out.SFTPHost, e = normalizeTargetField(in.SFTPHost, "SFTP 主机", 256); e != nil {
			return e
		}
		if out.SFTPHost == "" || strings.ContainsAny(out.SFTPHost, " /@?#") {
			return errors.New("请填写有效的 SFTP 主机地址")
		}
		out.SFTPPort = in.SFTPPort
		if out.SFTPPort == 0 {
			out.SFTPPort = 22
		}
		if out.SFTPPort < 1 || out.SFTPPort > 65535 {
			return errors.New("SFTP 端口必须在 1-65535 之间")
		}
		if out.SFTPUser, e = normalizeTargetField(in.SFTPUser, "SFTP 用户名", 128); e != nil {
			return e
		}
		if out.SFTPUser == "" || strings.ContainsAny(out.SFTPUser, " :/@") {
			return errors.New("请填写有效的 SFTP 用户名")
		}
		if out.SFTPPath, e = normalizeTargetField(in.SFTPPath, "SFTP 远端路径", 512); e != nil {
			return e
		}
		if out.SFTPPath == "" {
			return errors.New("请填写 SFTP 远端路径")
		}
		for _, seg := range strings.Split(out.SFTPPath, "/") {
			if seg == ".." {
				return errors.New("SFTP 远端路径不能包含 '..'")
			}
		}
		if out.SFTPKeyPath, e = normalizeTargetField(in.SFTPKeyPath, "SSH 私钥路径", 512); e != nil {
			return e
		}
		if out.SFTPKeyPath != "" && (!reSafeKeyPath.MatchString(out.SFTPKeyPath) || strings.Contains(out.SFTPKeyPath, "..")) {
			return errors.New("SSH 私钥路径必须是合法的绝对路径")
		}
		if hasControlOrNewline(in.SFTPPassword) {
			return errors.New("SFTP 密码不能包含换行符")
		}
		out.SFTPPassword = keepSecret(in.SFTPPassword, prevVal(func(p *BackupTargetConfig) string { return p.SFTPPassword }))
		return nil
	}

	validateWebDAV := func() error {
		var e error
		if out.WebDAVURL, e = normalizeTargetField(in.WebDAVURL, "WebDAV 地址", 512); e != nil {
			return e
		}
		u, uerr := url.Parse(out.WebDAVURL)
		if uerr != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return errors.New("WebDAV 地址必须是合法的 http:// 或 https:// URL")
		}
		if u.User != nil {
			return errors.New("请勿将用户名或密码直接写入 WebDAV URL，请填写在下方账号密码栏")
		}
		if out.WebDAVVendor, e = normalizeTargetField(in.WebDAVVendor, "WebDAV 类型", 32); e != nil {
			return e
		}
		if out.WebDAVVendor == "" {
			out.WebDAVVendor = "other"
		}
		if out.WebDAVUser, e = normalizeTargetField(in.WebDAVUser, "WebDAV 用户名", 128); e != nil {
			return e
		}
		if hasControlOrNewline(in.WebDAVPassword) {
			return errors.New("WebDAV 密码不能包含换行符")
		}
		out.WebDAVPassword = keepSecret(in.WebDAVPassword, prevVal(func(p *BackupTargetConfig) string { return p.WebDAVPassword }))
		if out.WebDAVUser == "" || out.WebDAVPassword == "" {
			return errors.New("请填写 WebDAV 用户名和密码")
		}
		return nil
	}

	switch typ {
	case "s3":
		if err := validateS3(true); err != nil {
			return "", nil, err
		}
		if kind == "restic" {
			ep := out.S3Endpoint
			if ep == "" {
				ep = "s3.amazonaws.com"
			}
			full := strings.TrimRight(ep, "/") + "/" + out.S3Bucket
			if out.S3Prefix != "" {
				full += "/" + out.S3Prefix
			}
			return "s3:" + full, &out, nil
		}
		// rclone engine with structured S3 config
		full := out.S3Bucket
		if out.S3Prefix != "" {
			full += "/" + out.S3Prefix
		}
		return "hd_s3:" + full, &out, nil

	case "sftp":
		if err := validateSFTP(); err != nil {
			return "", nil, err
		}
		if kind == "restic" {
			if out.SFTPPassword != "" && out.SFTPKeyPath == "" {
				return "", nil, errors.New("Restic SFTP 模式请使用 SSH 私钥免密认证（可留空密码）；如需密码认证，请切换为 rclone: 目标并选择 SFTP 后端")
			}
			urlPath := encodeResticSFTPPath(out.SFTPPath)
			hostPort := net.JoinHostPort(strings.Trim(out.SFTPHost, "[]"), strconv.Itoa(out.SFTPPort))
			return fmt.Sprintf("sftp://%s@%s%s", url.PathEscape(out.SFTPUser), hostPort, urlPath), &out, nil
		}
		return "hd_sftp:" + formatSFTPRclonePath(out.SFTPPath), &out, nil

	case "rest":
		if kind != "restic" {
			return "", nil, errors.New("REST Server 目标仅适用于 Restic 引擎")
		}
		var e error
		if out.RESTURL, e = normalizeTargetField(in.RESTURL, "REST Server 地址", 512); e != nil {
			return "", nil, e
		}
		u, uerr := url.Parse(out.RESTURL)
		if uerr != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return "", nil, errors.New("REST Server 地址必须是合法的 http:// 或 https:// URL")
		}
		if u.User != nil {
			return "", nil, errors.New("请勿在 REST URL 中直接嵌入账密，请填写在下方认证字段")
		}
		out.RESTURL = strings.TrimRight(u.String(), "/")
		if out.RESTUsername, e = normalizeTargetField(in.RESTUsername, "REST 用户名", 128); e != nil {
			return "", nil, e
		}
		if hasControlOrNewline(in.RESTPassword) {
			return "", nil, errors.New("REST 密码不能包含换行符")
		}
		out.RESTPassword = keepSecret(in.RESTPassword, prevVal(func(p *BackupTargetConfig) string { return p.RESTPassword }))
		if out.RESTUsername != "" && out.RESTPassword == "" {
			return "", nil, errors.New("填写了 REST 用户名时请同时填写密码")
		}
		if out.RESTPassword != "" && out.RESTUsername == "" {
			return "", nil, errors.New("填写了 REST 密码时请同时填写用户名")
		}
		return "rest:" + out.RESTURL + "/", &out, nil

	case "rclone":
		var e error
		if out.RcloneRemote, e = normalizeTargetField(in.RcloneRemote, "Rclone Remote 名称", 48); e != nil {
			return "", nil, e
		}
		if out.RcloneRemote == "" {
			out.RcloneRemote = "cloud"
		}
		if !reRemoteSectionName.MatchString(out.RcloneRemote) {
			return "", nil, errors.New("Rclone Remote 名称仅支持字母、数字、点、下划线和连字符")
		}
		if out.RclonePath, e = normalizeTargetField(in.RclonePath, "Rclone 远端路径", 512); e != nil {
			return "", nil, e
		}
		out.RclonePath = strings.TrimLeft(out.RclonePath, "/")
		if strings.Contains(out.RclonePath, "..") {
			return "", nil, errors.New("Rclone 远端路径不能包含 '..'")
		}
		out.RcloneBackend = strings.ToLower(strings.TrimSpace(in.RcloneBackend))
		if out.RcloneBackend == "" {
			out.RcloneBackend = "custom"
		}
		switch out.RcloneBackend {
		case "s3":
			if err := validateS3(true); err != nil {
				return "", nil, err
			}
			remotePath := out.S3Bucket
			if out.S3Prefix != "" {
				remotePath += "/" + out.S3Prefix
			}
			out.RclonePath = remotePath
		case "sftp":
			if err := validateSFTP(); err != nil {
				return "", nil, err
			}
			if out.SFTPPassword == "" && out.SFTPKeyPath == "" {
				return "", nil, errors.New("请填写 SFTP 密码或 SSH 私钥路径")
			}
			out.RclonePath = formatSFTPRclonePath(out.SFTPPath)
		case "webdav":
			if err := validateWebDAV(); err != nil {
				return "", nil, err
			}
		case "custom":
			if out.RclonePath == "" {
				return "", nil, errors.New("请填写 Rclone 远端路径")
			}
		default:
			return "", nil, errors.New("不支持的 Rclone 后端类型")
		}
		ref := out.RcloneRemote + ":" + out.RclonePath
		if kind == "restic" {
			return "rclone:" + ref, &out, nil
		}
		return ref, &out, nil

	default:
		return "", nil, fmt.Errorf("不支持的备份目标类型：%s", typ)
	}
}

func rcloneSectionNameForJob(job DataBackupJobStored) string {
	c := job.TargetConfig
	if c == nil {
		return ""
	}
	switch c.Type {
	case "s3":
		if job.Kind == "rclone" {
			return "hd_s3"
		}
	case "sftp":
		if job.Kind == "rclone" {
			return "hd_sftp"
		}
	case "rclone":
		if c.RcloneBackend != "custom" && c.RcloneRemote != "" {
			return c.RcloneRemote
		}
	}
	return ""
}

// buildEffectiveRcloneConfig produces the complete rclone.conf content for a job,
// synthesizing a section from structured TargetConfig when present, and calling
// `rclone obscure` for SFTP/WebDAV plaintext passwords.
func (m *dataBackupManager) buildEffectiveRcloneConfig(ctx context.Context, job DataBackupJobStored) (string, error) {
	c := job.TargetConfig
	sec := rcloneSectionNameForJob(job)
	if c == nil || sec == "" {
		return job.RcloneConfig, nil
	}

	obscure := func(plain string) (string, error) {
		if plain == "" {
			return "", nil
		}
		obs, err := rcloneObscure(plain)
		if err != nil {
			return "", fmt.Errorf("加密远端密码失败：%w", err)
		}
		return obs, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[%s]\n", sec)
	backend := c.Type
	if c.Type == "rclone" {
		backend = c.RcloneBackend
	}
	switch backend {
	case "s3":
		provider := c.S3Provider
		if provider == "" {
			provider = "Other"
		}
		b.WriteString("type = s3\n")
		fmt.Fprintf(&b, "provider = %s\n", provider)
		b.WriteString("env_auth = false\n")
		fmt.Fprintf(&b, "access_key_id = %s\n", c.S3AccessKey)
		fmt.Fprintf(&b, "secret_access_key = %s\n", c.S3SecretKey)
		if c.S3Region != "" {
			fmt.Fprintf(&b, "region = %s\n", c.S3Region)
		}
		if c.S3Endpoint != "" {
			fmt.Fprintf(&b, "endpoint = %s\n", c.S3Endpoint)
		}
	case "sftp":
		b.WriteString("type = sftp\n")
		fmt.Fprintf(&b, "host = %s\n", c.SFTPHost)
		port := c.SFTPPort
		if port == 0 {
			port = 22
		}
		fmt.Fprintf(&b, "port = %d\n", port)
		fmt.Fprintf(&b, "user = %s\n", c.SFTPUser)
		if c.SFTPKeyPath != "" {
			fmt.Fprintf(&b, "key_file = %s\n", c.SFTPKeyPath)
		}
		if c.SFTPPassword != "" {
			obs, err := obscure(c.SFTPPassword)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&b, "pass = %s\n", obs)
		}
	case "webdav":
		b.WriteString("type = webdav\n")
		fmt.Fprintf(&b, "url = %s\n", c.WebDAVURL)
		vendor := c.WebDAVVendor
		if vendor == "" {
			vendor = "other"
		}
		fmt.Fprintf(&b, "vendor = %s\n", vendor)
		fmt.Fprintf(&b, "user = %s\n", c.WebDAVUser)
		obs, err := obscure(c.WebDAVPassword)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "pass = %s\n", obs)
	default:
		return job.RcloneConfig, nil
	}

	if extraConf := stripINISection(job.RcloneConfig, sec); extraConf != "" {
		b.WriteString("\n")
		b.WriteString(extraConf)
		b.WriteString("\n")
	}
	return b.String(), nil
}

// buildResticEnvAndArgs returns the RESTIC_* / AWS_* / RCLONE_CONFIG env vars
// and any extra `-o sftp.args=...` flags derived from job.TargetConfig.
func (m *dataBackupManager) buildResticEnvAndArgs(ctx context.Context, job DataBackupJobStored) (env []string, extraArgs []string, cleanup func(), err error) {
	cleanup = func() {}
	confText, err := m.buildEffectiveRcloneConfig(ctx, job)
	if err != nil {
		return nil, nil, cleanup, err
	}
	cfgPath, cleanupCfg, err := m.writeTempRcloneConfig(confText)
	if err != nil {
		return nil, nil, cleanup, err
	}
	env = []string{
		"RESTIC_REPOSITORY=" + job.Target,
		"RESTIC_PASSWORD=" + job.ResticPassword,
	}
	if cfgPath != "" {
		env = append(env, "RCLONE_CONFIG="+cfgPath)
	}
	if c := job.TargetConfig; c != nil {
		switch c.Type {
		case "s3":
			if c.S3AccessKey != "" {
				env = append(env, "AWS_ACCESS_KEY_ID="+c.S3AccessKey)
			}
			if c.S3SecretKey != "" {
				env = append(env, "AWS_SECRET_ACCESS_KEY="+c.S3SecretKey)
			}
			if c.S3Region != "" {
				env = append(env, "AWS_DEFAULT_REGION="+c.S3Region)
			}
		case "rest":
			if c.RESTUsername != "" {
				env = append(env, "RESTIC_REST_USERNAME="+c.RESTUsername)
			}
			if c.RESTPassword != "" {
				env = append(env, "RESTIC_REST_PASSWORD="+c.RESTPassword)
			}
		case "sftp":
			if c.SFTPKeyPath != "" {
				extraArgs = append(extraArgs, "-o", "sftp.args=-i "+c.SFTPKeyPath+" -o BatchMode=yes")
			}
		}
	}
	return env, extraArgs, cleanupCfg, nil
}

// prependResticExtraArgs inserts restic global options (like `-o sftp.args=...`)
// right before the subcommand so every restic invocation receives them.
func prependResticExtraArgs(extraArgs, cmdArgs []string) []string {
	if len(extraArgs) == 0 {
		return cmdArgs
	}
	out := make([]string, 0, len(extraArgs)+len(cmdArgs))
	out = append(out, extraArgs...)
	out = append(out, cmdArgs...)
	return out
}
