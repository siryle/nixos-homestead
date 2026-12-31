package syshelper

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"harbordesk/internal/fsutil"
)

var (
	sysBlockDir      = "/sys/block"
	evalDevSymlink   = filepath.EvalSymlinks
	evalPathSymlinks = fsutil.EvalPOSIXSymlinks
	passwdCandidates = []string{"/run/wrappers/bin/passwd", "/usr/bin/passwd", "/bin/passwd"}
)

func resolveWithExistingAncestor(cleaned string) (string, error) {
	return fsutil.ResolveExistingAncestor(cleaned, evalPathSymlinks)
}

func defaultPasswdProgram() string {
	for _, c := range passwdCandidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath("passwd"); err == nil {
		return p
	}
	return "/usr/bin/passwd"
}

var (
	reShareName  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,48}$`)
	reSMBUser    = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	reWorkgroup  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,15}$`)
	reIfaceName  = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,15}$`)
	reFSLabel    = regexp.MustCompile(`^[A-Za-z0-9_-]{0,16}$`)
	reMinFree    = regexp.MustCompile(`^[0-9]{1,8}[KMGTP]?$`)
	reBlockDev   = regexp.MustCompile(`^/dev/(sd[a-z]+|vd[a-z]+|hd[a-z]+|nvme[0-9]+n[0-9]+|mmcblk[0-9]+)$`)
	rePartDev    = regexp.MustCompile(`^/dev/(sd[a-z]+[0-9]+|vd[a-z]+[0-9]+|hd[a-z]+[0-9]+|nvme[0-9]+n[0-9]+p[0-9]+|mmcblk[0-9]+p[0-9]+)$`)
	reDeviceUUID = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)
	reNVMePart   = regexp.MustCompile(`^(nvme[0-9]+n[0-9]+)p[0-9]+$`)
	reMMCPart    = regexp.MustCompile(`^(mmcblk[0-9]+)p[0-9]+$`)
	reSimplePart = regexp.MustCompile(`^([a-z]+)[0-9]+$`)
	reDiagHost   = regexp.MustCompile(`^[A-Za-z0-9.:-]+$`)
	rePID        = regexp.MustCompile(`^[0-9]+$`)
	reMask       = regexp.MustCompile(`^0[0-7]{3}$`)
	reConnName   = regexp.MustCompile(`^[A-Za-z0-9_.: -]{1,64}$`)
	reSSProc     = regexp.MustCompile(`"([^"]+)"(?:,pid=([0-9]+))?`)
)

func ValidateShareName(name string) error {
	name = strings.TrimSpace(name)
	if !reShareName.MatchString(name) {
		return fmt.Errorf("共享名仅支持字母、数字、下划线和连字符（1-48 位）")
	}
	switch strings.ToLower(name) {
	case "global", "homes", "printers", "print$", "ipc$":
		return fmt.Errorf("共享名 %q 为 Samba 保留名称", name)
	}
	return nil
}

func isSameOrSubpath(target, base string) bool {
	return target == base || strings.HasPrefix(target, base+"/")
}

func isParentOf(target, child string) bool {
	return strings.HasPrefix(child, target+"/")
}

func ValidateSharePath(p string) error {
	return ValidateSharePathWithProtected(p, nil)
}

func ValidateSharePathWithProtected(p string, extraProtected []string) error {
	p = strings.TrimSpace(p)
	if p == "" || !strings.HasPrefix(p, "/") || strings.Contains(p, "\x00") || strings.ContainsAny(p, "\r\n") {
		return fmt.Errorf("共享路径必须是合法的绝对路径")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return fmt.Errorf("共享路径禁止包含 '..'")
		}
	}
	cleaned := path.Clean(p)
	resolved, err := resolveWithExistingAncestor(cleaned)
	if err != nil {
		return fmt.Errorf("共享路径无效: %w", err)
	}
	builtInBlocked := []struct {
		path   string
		reason string
	}{
		{"/srv/data-ssd/docker", "禁止将 Docker 系统数据目录导出为 SMB 共享"},
		{"/srv/storage/system", "禁止将系统目录 /srv/storage/system 导出为 SMB 共享"},
		{"/srv/storage/system/harbordesk", "禁止将 HarborDesk 数据目录导出为 SMB 共享"},
		{"/srv/storage/appdata/harbordesk", "禁止将 HarborDesk 数据目录导出为 SMB 共享"},
		{"/var/lib/harbordesk", "禁止将 HarborDesk 数据目录导出为 SMB 共享"},
	}
	var resolvedExtra []string
	for _, raw := range extraProtected {
		ep := strings.TrimSpace(raw)
		if ep == "" || !strings.HasPrefix(ep, "/") {
			continue
		}
		epClean := path.Clean(ep)
		if epClean == "/" {
			continue
		}
		resolvedExtra = append(resolvedExtra, epClean)
		if epRes, rerr := resolveWithExistingAncestor(epClean); rerr == nil && epRes != epClean && epRes != "/" {
			resolvedExtra = append(resolvedExtra, epRes)
		}
	}
	for _, target := range []string{cleaned, resolved} {
		if isSameOrSubpath(target, "/var/lib/harbordesk") {
			return fmt.Errorf("禁止将 HarborDesk 数据目录导出为 SMB 共享")
		}
		if !strings.HasPrefix(target, "/srv/") && !strings.HasPrefix(target, "/mnt/") {
			return fmt.Errorf("共享路径仅允许位于 /srv/ 或 /mnt/ 下")
		}
		if target == "/srv/data-ssd" {
			return fmt.Errorf("禁止将 Docker 系统数据目录导出为 SMB 共享")
		}
		for _, rule := range builtInBlocked {
			if isSameOrSubpath(target, rule.path) || isParentOf(target, rule.path) {
				return fmt.Errorf("%s", rule.reason)
			}
		}
		for _, ep := range resolvedExtra {
			if isSameOrSubpath(target, ep) || isParentOf(target, ep) {
				return fmt.Errorf("禁止将受保护目录 %s（或其父/子目录）导出为 SMB 共享", ep)
			}
		}
	}
	return nil
}

// ValidateSMBPassword rejects empty, overly long, too-short, or control/newline-injected SMB passwords.
func ValidateSMBPassword(pw string) error {
	if pw == "" {
		return fmt.Errorf("SMB 密码不能为空")
	}
	if strings.ContainsAny(pw, "\r\n\x00") {
		return fmt.Errorf("SMB 密码不得包含换行或空字符")
	}
	if len(pw) > 256 {
		return fmt.Errorf("SMB 密码长度不能超过 256 字节")
	}
	if len(pw) < 6 {
		return fmt.Errorf("SMB 密码长度至少为 6 位")
	}
	return nil
}

func ValidateSMBUsername(username string) error {
	username = strings.TrimSpace(username)
	if !reSMBUser.MatchString(username) {
		return fmt.Errorf("SMB 用户名格式无效（需以小写字母或下划线开头）")
	}
	if username == "root" || username == "nobody" {
		return fmt.Errorf("禁止在网页端管理 %q 账号", username)
	}
	return nil
}

func ValidateWorkgroup(w string) error {
	w = strings.TrimSpace(w)
	if !reWorkgroup.MatchString(w) {
		return fmt.Errorf("工作组名称仅支持字母、数字、下划线和连字符（1-15 位）")
	}
	return nil
}

func ValidateInterfaceName(name string) error {
	if !reIfaceName.MatchString(strings.TrimSpace(name)) {
		return fmt.Errorf("网卡名 %q 不合法", name)
	}
	return nil
}

func ValidateInterfaceList(ifaces []string) ([]string, error) {
	seen := map[string]bool{"lo": true}
	out := []string{"lo"}
	for _, raw := range ifaces {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if err := ValidateInterfaceName(name); err != nil {
			return nil, err
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	if len(out) < 2 {
		return nil, fmt.Errorf("请至少选择一个局域网监听网卡")
	}
	return out, nil
}

func ValidateConnName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.HasPrefix(name, "-") || strings.Contains(name, "..") || !reConnName.MatchString(name) {
		return fmt.Errorf("NetworkManager 连接名不合法")
	}
	return nil
}

func ValidateIPv4CIDR(s string) error {
	s = strings.TrimSpace(s)
	ip, ipNet, err := net.ParseCIDR(s)
	if err != nil || ip.To4() == nil || ipNet == nil {
		return fmt.Errorf("IPv4 地址须为 CIDR 格式（例如 10.10.10.10/24）")
	}
	return nil
}

func ValidateIPv4(s string) error {
	ip := net.ParseIP(strings.TrimSpace(s))
	if ip == nil || ip.To4() == nil {
		return fmt.Errorf("IPv4 地址 %q 格式无效", s)
	}
	return nil
}

func ValidateDNSList(list []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range list {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		ip := net.ParseIP(s)
		if ip == nil {
			return nil, fmt.Errorf("DNS 地址 %q 格式无效", s)
		}
		norm := ip.String()
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out, nil
}

func ValidateFSType(fsType string) error {
	switch strings.ToLower(strings.TrimSpace(fsType)) {
	case "ext4", "xfs":
		return nil
	default:
		return fmt.Errorf("仅支持格式化为 ext4 或 xfs")
	}
}

func ValidateFSLabel(label string) error {
	label = strings.TrimSpace(label)
	if !reFSLabel.MatchString(label) {
		return fmt.Errorf("卷标仅支持字母、数字、下划线和连字符（最多 16 位）")
	}
	return nil
}

func MediaRoot(path string) string { return strings.TrimSuffix(mediaRootPattern.FindString(path), "/") }

var mediaRootPattern = regexp.MustCompile(`^(/mnt|/srv/pools)/hd-[0-9a-f]{24}(/|$)`)

func ValidateMountPoint(mp string) error {
	mp = strings.TrimSpace(mp)
	if mp == "" || !strings.HasPrefix(mp, "/") || strings.Contains(mp, "\x00") || strings.ContainsAny(mp, "\r\n") {
		return fmt.Errorf("挂载点必须是合法的绝对路径")
	}
	for _, seg := range strings.Split(mp, "/") {
		if seg == ".." {
			return fmt.Errorf("挂载点禁止包含 '..'")
		}
	}
	cleaned := path.Clean(mp)
	resolved, err := resolveWithExistingAncestor(cleaned)
	if err != nil {
		return fmt.Errorf("挂载点无效: %w", err)
	}
	for _, target := range []string{cleaned, resolved} {
		if target == "/srv/storage" || target == "/srv/data-ssd" || strings.HasPrefix(target, "/srv/storage/") || strings.HasPrefix(target, "/srv/data-ssd/") {
			return fmt.Errorf("挂载点不能与现有系统托管数据盘路径冲突")
		}
		if mediaRootPattern.MatchString(target) {
			return errors.New("该路径保留给已有分区挂载")
		}
		allowedPool := strings.HasPrefix(target, "/srv/pools/") && len(strings.Split(strings.TrimPrefix(target, "/srv/pools/"), "/")) == 1
		allowedMnt := strings.HasPrefix(target, "/mnt/") && len(strings.Split(strings.TrimPrefix(target, "/mnt/"), "/")) == 1
		if !allowedPool && !allowedMnt {
			return fmt.Errorf("挂载点必须位于 /srv/pools/<名称> 或 /mnt/<名称> 下")
		}
	}
	base := path.Base(cleaned)
	if !reShareName.MatchString(base) {
		return fmt.Errorf("挂载目录名仅支持字母、数字、下划线和连字符")
	}
	return nil
}

func ValidateMergerFSPolicy(policy string) error {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "", "epmfs", "mfs", "ff", "lfs", "lus", "pfrd", "rand":
		return nil
	default:
		return fmt.Errorf("不支持的 mergerfs 写入策略 %q", policy)
	}
}

func NormalizeMergerFSPolicy(policy string) string {
	p := strings.ToLower(strings.TrimSpace(policy))
	if p == "" {
		return "epmfs"
	}
	return p
}

func ValidateMergerFSMinFree(val string) error {
	v := strings.TrimSpace(val)
	if v == "" {
		return nil
	}
	if !reMinFree.MatchString(v) {
		return fmt.Errorf("mergerfs 最小保留空间格式无效（如 4G、10G、512M）")
	}
	return nil
}

func NormalizeMergerFSMinFree(val string) string {
	v := strings.TrimSpace(val)
	if v == "" {
		return "4G"
	}
	return v
}

func ValidateMergerFSBranches(branches []string, mountPoint string) ([]string, error) {
	mp := path.Clean(strings.TrimSpace(mountPoint))
	resolvedMP := mp
	if rmp, err := resolveWithExistingAncestor(mp); err == nil {
		resolvedMP = rmp
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(branches))
	for _, raw := range branches {
		b := strings.TrimSpace(raw)
		if b == "" {
			continue
		}
		if !strings.HasPrefix(b, "/") || strings.ContainsAny(b, "\x00\r\n:,") {
			return nil, fmt.Errorf("分支路径 %q 不合法（不得包含冒号、逗号或控制字符）", b)
		}
		for _, seg := range strings.Split(b, "/") {
			if seg == ".." {
				return nil, fmt.Errorf("分支路径禁止包含 '..'")
			}
		}
		cleaned := path.Clean(b)
		resolved, err := resolveWithExistingAncestor(cleaned)
		if err != nil {
			return nil, fmt.Errorf("分支路径 %s 无效: %w", cleaned, err)
		}
		for _, target := range []string{cleaned, resolved} {
			if target == "/srv/data-ssd" || strings.HasPrefix(target, "/srv/data-ssd/") {
				return nil, fmt.Errorf("禁止将 Docker / SSD 系统目录 %s 加入 mergerfs 池", target)
			}
			if target == "/srv/storage" || target == "/srv/storage/appdata" || strings.HasPrefix(target, "/srv/storage/appdata/") || target == "/srv/storage/system" || strings.HasPrefix(target, "/srv/storage/system/") {
				return nil, fmt.Errorf("禁止将 %s 加入 mergerfs 池（仅允许 /srv/pools/*、/mnt/* 或 /srv/storage/<子目录>）", target)
			}
			if mediaRootPattern.MatchString(target) {
				return nil, fmt.Errorf("外接及导入卷不可加入联合存储池")
			}
			allowed := strings.HasPrefix(target, "/srv/pools/") || strings.HasPrefix(target, "/mnt/") || strings.HasPrefix(target, "/srv/storage/")
			if !allowed {
				return nil, fmt.Errorf("分支路径 %s 必须位于 /srv/pools/、/mnt/ 或 /srv/storage/<子目录> 下", target)
			}
			for _, m := range []string{mp, resolvedMP} {
				if target == m || strings.HasPrefix(target, m+"/") || strings.HasPrefix(m, target+"/") {
					return nil, fmt.Errorf("分支路径 %s 不能与挂载点 %s 重合或互相嵌套", target, m)
				}
			}
		}
		if !seen[cleaned] {
			seen[cleaned] = true
			out = append(out, cleaned)
		}
	}
	if len(out) < 2 {
		return nil, fmt.Errorf("请至少指定 2 个不同的分支目录以创建 mergerfs 联合池")
	}
	return out, nil
}

func BuildMergerFSOptions(name, policy, minFree string) string {
	p := NormalizeMergerFSPolicy(policy)
	mf := NormalizeMergerFSMinFree(minFree)
	fsName := "mergerfs:" + strings.TrimSpace(name)
	return fmt.Sprintf("allow_other,use_ino,cache.files=partial,dropcacheonclose=true,moveonenospc=true,fsname=%s,category.create=%s,minfreespace=%s", fsName, p, mf)
}

func ValidateBlockDevicePath(dev string) error {
	dev = strings.TrimSpace(dev)
	if !reBlockDev.MatchString(dev) {
		return fmt.Errorf("仅允许指定整块物理磁盘设备（如 /dev/sda、/dev/nvme2n1）")
	}
	return nil
}

func ValidatePartitionPath(dev string) error {
	dev = strings.TrimSpace(dev)
	if !rePartDev.MatchString(dev) {
		return fmt.Errorf("分区设备路径 %q 不合法", dev)
	}
	return nil
}

func ValidateDeviceUUID(uuid string) error {
	u := strings.TrimSpace(uuid)
	if !reDeviceUUID.MatchString(u) {
		return fmt.Errorf("设备 UUID %q 格式无效", uuid)
	}
	return nil
}

var forbiddenSMBDirectives = map[string]bool{
	"exec":                          true,
	"root exec":                     true,
	"root preexec":                  true,
	"root postexec":                 true,
	"postexec":                      true,
	"username map script":           true,
	"wins hook":                     true,
	"logon script":                  true,
	"admin users":                   true,
	"force user":                    true,
	"smb passwd file":               true,
	"private dir":                   true,
	"state directory":               true,
	"lock directory":                true,
	"include":                       true,
	"config file":                   true,
	"magic script":                  true,
	"add user script":               true,
	"delete user script":            true,
	"add group script":              true,
	"delete group script":           true,
	"add user to group script":      true,
	"delete user from group script": true,
	"set primary group script":      true,
	"add machine script":            true,
	"rename user script":            true,
	"shutdown script":               true,
	"abort shutdown script":         true,
	"check password script":         true,
	"add share command":             true,
	"change share command":          true,
	"delete share command":          true,
	"message command":               true,
	"dfree command":                 true,
	"get quota command":             true,
	"set quota command":             true,
	"panic action":                  true,
	"print command":                 true,
	"lpq command":                   true,
	"lprm command":                  true,
	"lppause command":               true,
	"lpresume command":              true,
	"queuepause command":            true,
	"queueresume command":           true,
	"wide links":                    true,
	"allow insecure wide links":     true,
	"follow symlinks":               true,
	"unix extensions":               true,
	"log file":                      true,
	"public":                        true,
	"guest only":                    true,
	"guest account":                 true,
	"usershare allow guests":        true,
	"min protocol":                  true,
	"server smb encrypt":            true,
	"force group":                   true,
}

var allowedSMBPasswdVFS = map[string]bool{
	"recycle": true,
}

var allowedSMBRecycleKeys = map[string]bool{
	"recycle:repository":  true,
	"recycle:keeptree":    true,
	"recycle:versions":    true,
	"recycle:touch":       true,
	"recycle:touch_mtime": true,
	"recycle:exclude":     true,
	"recycle:exclude_dir": true,
	"recycle:noversions":  true,
	"recycle:maxsize":     true,
	"recycle:minsize":     true,
}

func joinSMBContinuations(content string) []string {
	rawLines := strings.Split(content, "\n")
	var joined []string
	var buf strings.Builder
	for _, raw := range rawLines {
		line := strings.TrimRight(raw, "\r")
		if strings.HasSuffix(line, `\`) {
			buf.WriteString(strings.TrimSuffix(line, `\`))
			buf.WriteByte(' ')
			continue
		}
		if buf.Len() > 0 {
			buf.WriteString(line)
			joined = append(joined, buf.String())
			buf.Reset()
		} else {
			joined = append(joined, line)
		}
	}
	if buf.Len() > 0 {
		joined = append(joined, buf.String())
	}
	return joined
}

var allowedMediaPreexecPattern = regexp.MustCompile(`^/run/current-system/sw/bin/mountpoint -q (/mnt|/srv/pools)/hd-[0-9a-f]{24}$`)

// ValidateSMBConfRaw checks a raw smb.conf for forbidden execution/include directives
// and validates parsed global/share paths before restoring or applying it.
func ValidateSMBConfRaw(content string) error {
	if strings.ContainsRune(content, '\x00') {
		return fmt.Errorf("smb.conf 包含非法空字符")
	}
	for _, rawLine := range joinSMBContinuations(content) {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || (strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]")) {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(k)), " "))
		val := strings.TrimSpace(v)
		if forbiddenSMBDirectives[key] {
			return fmt.Errorf("smb.conf 包含禁止的指令 %q", key)
		}
		lval := strings.ToLower(val)
		switch key {
		case "guest ok":
			if lval != "no" && lval != "false" && lval != "0" {
				return fmt.Errorf("smb.conf 禁止开启访客访问（guest ok = %q）", val)
			}
		case "map to guest":
			if lval != "never" {
				return fmt.Errorf("smb.conf 禁止修改 map to guest 为 %q", val)
			}
		case "server min protocol":
			if !strings.HasPrefix(lval, "smb3") {
				return fmt.Errorf("smb.conf 禁止降级最低协议（server min protocol = %q）", val)
			}
		case "smb encrypt":
			if lval != "required" && lval != "mandatory" {
				return fmt.Errorf("smb.conf 禁止关闭强制加密（smb encrypt = %q）", val)
			}
		case "bind interfaces only":
			if lval != "yes" && lval != "true" && lval != "1" {
				return fmt.Errorf("smb.conf 必须启用 bind interfaces only = yes")
			}
		case "security":
			if lval != "user" {
				return fmt.Errorf("smb.conf 仅允许 security = user（收到 %q）", val)
			}
		case "invalid users":
			hasRoot := false
			for _, u := range strings.FieldsFunc(lval, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
				if u == "root" {
					hasRoot = true
					break
				}
			}
			if !hasRoot {
				return fmt.Errorf("smb.conf 的 invalid users 必须包含 root")
			}
		}
		if key == "vfs objects" {
			for _, obj := range strings.Fields(val) {
				if !allowedSMBPasswdVFS[strings.ToLower(obj)] {
					return fmt.Errorf("smb.conf 包含不受信任的 vfs object %q", obj)
				}
			}
		}
		if strings.HasPrefix(key, "recycle:") {
			if !allowedSMBRecycleKeys[key] {
				return fmt.Errorf("smb.conf 包含不受信任的回收站配置 %q", key)
			}
			if key == "recycle:repository" {
				if val == "" || strings.HasPrefix(val, "/") || strings.Contains(val, "..") || strings.Contains(val, `\`) {
					return fmt.Errorf("smb.conf recycle:repository 路径非法: %q", val)
				}
			}
		}
		if key == "preexec" && !allowedMediaPreexecPattern.MatchString(val) {
			return fmt.Errorf("smb.conf 包含不受信任的 preexec 指令")
		}
		if key == "passwd program" {
			allowed := false
			for _, c := range append([]string{"/run/wrappers/bin/passwd", "/usr/bin/passwd", "/bin/passwd"}, defaultPasswdProgram()) {
				if val == c+" %u" {
					allowed = true
					break
				}
			}
			if !allowed {
				return fmt.Errorf("smb.conf 包含不受信任的 passwd program")
			}
		}
	}
	cfg := ParseSMBConf(content)
	if wg := strings.TrimSpace(cfg.Global.Workgroup); wg != "" {
		if err := ValidateWorkgroup(wg); err != nil {
			return err
		}
	}
	for _, iface := range cfg.Global.Interfaces {
		if err := ValidateInterfaceName(iface); err != nil {
			return fmt.Errorf("smb.conf interfaces 非法: %w", err)
		}
	}
	for _, sh := range cfg.Shares {
		if err := ValidateShareName(sh.Name); err != nil {
			return err
		}
		if err := ValidateSharePath(sh.Path); err != nil {
			return err
		}
	}
	return nil
}

// ValidateMacvlanState checks macvlan.json entries before restore or apply.
func ValidateMacvlanState(st *MacvlanState) error {
	if st == nil {
		return fmt.Errorf("macvlan.json 为空")
	}
	for i, e := range st.Entries {
		if strings.TrimSpace(e.NetworkName) == "" || strings.ContainsAny(e.NetworkName, "\r\n\x00") {
			return fmt.Errorf("macvlan.json 条目 #%d networkName 非法", i+1)
		}
		if err := ValidateInterfaceName(e.Parent); err != nil {
			return fmt.Errorf("macvlan.json 条目 %q parent 非法: %w", e.NetworkName, err)
		}
		if e.ShimName != "" {
			if err := ValidateInterfaceName(e.ShimName); err != nil {
				return fmt.Errorf("macvlan.json 条目 %q shimName 非法: %w", e.NetworkName, err)
			}
		}
		if e.Mode != "" && e.Mode != MacvlanModeRange && e.Mode != MacvlanModeDynamic {
			return fmt.Errorf("macvlan.json 条目 %q mode 非法: %q", e.NetworkName, e.Mode)
		}
		if e.Subnet != "" {
			if _, _, err := net.ParseCIDR(e.Subnet); err != nil {
				return fmt.Errorf("macvlan.json 条目 %q subnet 非法: %w", e.NetworkName, err)
			}
		}
		if e.Gateway != "" && net.ParseIP(e.Gateway) == nil {
			return fmt.Errorf("macvlan.json 条目 %q gateway 非法: %q", e.NetworkName, e.Gateway)
		}
		if e.HostIP != "" && net.ParseIP(e.HostIP) == nil {
			return fmt.Errorf("macvlan.json 条目 %q hostIp 非法: %q", e.NetworkName, e.HostIP)
		}
		if e.RouteCIDR != "" {
			if _, _, err := net.ParseCIDR(e.RouteCIDR); err != nil {
				return fmt.Errorf("macvlan.json 条目 %q routeCidr 非法: %w", e.NetworkName, err)
			}
		}
		for _, c := range e.DynamicCIDRs {
			if _, _, err := net.ParseCIDR(c); err != nil {
				return fmt.Errorf("macvlan.json 条目 %q dynamicCidrs 非法: %w", e.NetworkName, err)
			}
		}
	}
	return nil
}

// ValidateStorageState checks storage.json mounts and mergerfs pools before restore.
func ValidateStorageState(st *StorageState) error {
	if st == nil {
		return fmt.Errorf("storage.json 配置为空")
	}
	for _, m := range st.Mounts {
		if strings.TrimSpace(m.DeviceUUID) != "" {
			if err := ValidateDeviceUUID(m.DeviceUUID); err != nil {
				return fmt.Errorf("storage.json 挂载 %q: %w", m.ID, err)
			}
		}
		if strings.TrimSpace(m.FSType) != "" {
			if err := ValidateFSType(m.FSType); err != nil {
				return fmt.Errorf("storage.json 挂载 %q: %w", m.ID, err)
			}
		}
		if strings.TrimSpace(m.MountPoint) != "" {
			if err := ValidateMountPoint(m.MountPoint); err != nil {
				return fmt.Errorf("storage.json 挂载 %q: %w", m.ID, err)
			}
		}
		if strings.TrimSpace(m.PartPath) != "" {
			if err := ValidatePartitionPath(m.PartPath); err != nil {
				return fmt.Errorf("storage.json 挂载 %q: %w", m.ID, err)
			}
		}
	}
	for _, p := range st.MergerFSPools {
		if strings.TrimSpace(p.MountPoint) != "" {
			if err := ValidateMountPoint(p.MountPoint); err != nil {
				return fmt.Errorf("storage.json 联合池 %q: %w", p.Name, err)
			}
		}
		if err := ValidateMergerFSPolicy(p.CreatePolicy); err != nil {
			return fmt.Errorf("storage.json 联合池 %q: %w", p.Name, err)
		}
		if err := ValidateMergerFSMinFree(p.MinFreeSpace); err != nil {
			return fmt.Errorf("storage.json 联合池 %q: %w", p.Name, err)
		}
		if len(p.Branches) > 0 {
			if _, err := ValidateMergerFSBranches(p.Branches, p.MountPoint); err != nil {
				return fmt.Errorf("storage.json 联合池 %q: %w", p.Name, err)
			}
		}
	}
	return nil
}

// ValidateStandbyPolicies validates standby.json disk spindown policy entries.
func ValidateStandbyPolicies(policies map[string]int) error {
	if policies == nil {
		return fmt.Errorf("standby.json 配置无效")
	}
	for serial, minutes := range policies {
		s := strings.TrimSpace(serial)
		if s == "" || len(s) > 128 || strings.ContainsAny(s, "\x00\r\n") {
			return fmt.Errorf("standby.json 序列号 %q 无效", serial)
		}
		switch minutes {
		case 0, 5, 10, 15, 20, 30, 60, 120:
		default:
			return fmt.Errorf("standby.json 休眠时长 %d 分钟不受支持", minutes)
		}
	}
	return nil
}

func ValidateDiagTarget(target string) error {
	target = strings.TrimSpace(target)
	if target == "" || len(target) > 253 || strings.HasPrefix(target, "-") || !reDiagHost.MatchString(target) {
		return fmt.Errorf("诊断目标仅支持 IP 地址或域名")
	}
	return nil
}

func ValidateSSID(ssid string) error {
	if ssid == "" || len(ssid) > 64 || strings.HasPrefix(ssid, "-") || strings.Contains(ssid, "/") || strings.Contains(ssid, "..") || strings.ContainsAny(ssid, "\x00\r\n") {
		return fmt.Errorf("Wi-Fi 名称（SSID）无效")
	}
	return nil
}

// ValidateWifiPassword rejects control/newline injection and enforces WPA-PSK length rules.
func ValidateWifiPassword(pw string) error {
	if pw == "" {
		return nil
	}
	if strings.ContainsAny(pw, "\r\n\x00") {
		return fmt.Errorf("Wi-Fi 密码不得包含换行或空字符")
	}
	if len(pw) == 64 {
		for _, r := range pw {
			isHex := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
			if !isHex {
				return fmt.Errorf("64 位 Wi-Fi 密钥必须为十六进制 PSK")
			}
		}
		return nil
	}
	if len(pw) < 8 || len(pw) > 63 {
		return fmt.Errorf("Wi-Fi 密码长度须为 8-63 字节（或 64 位十六进制 PSK）")
	}
	return nil
}

// parseNmcliKV parses `nmcli -t -f <fields> con show` key:value lines honoring `\:` escapes.
func parseNmcliKV(output string) map[string]string {
	out := map[string]string{}
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		parts := ParseNmcliTerseLine(line)
		if len(parts) < 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.Join(parts[1:], ":")
		if k != "" {
			out[k] = v
		}
	}
	return out
}

// ParseNmcliTerseLine splits an `nmcli -t` line while honoring backslash-escaped colons.
func ParseNmcliTerseLine(line string) []string {
	var fields []string
	var cur strings.Builder
	escaped := false
	for _, r := range line {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if r == ':' {
			fields = append(fields, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	fields = append(fields, cur.String())
	return fields
}

// ParseWifiScanList parses `nmcli -t -f IN-USE,SSID,SIGNAL,SECURITY dev wifi list` output,
// deduplicating SSIDs by keeping the strongest entry (or the currently connected one).
func ParseWifiScanList(output string) []WifiNetwork {
	bySSID := map[string]WifiNetwork{}
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		parts := ParseNmcliTerseLine(line)
		if len(parts) < 4 {
			continue
		}
		ssid := parts[1]
		if ssid == "" {
			continue
		}
		inUse := strings.TrimSpace(parts[0]) == "*"
		sig, _ := strconv.Atoi(strings.TrimSpace(parts[2]))
		sec := strings.TrimSpace(parts[3])
		cand := WifiNetwork{SSID: ssid, Signal: sig, Security: sec, InUse: inUse}
		if prev, ok := bySSID[ssid]; !ok || (cand.InUse && !prev.InUse) || (!prev.InUse && cand.Signal > prev.Signal) {
			bySSID[ssid] = cand
		}
	}
	out := make([]WifiNetwork, 0, len(bySSID))
	for _, n := range bySSID {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InUse != out[j].InUse {
			return out[i].InUse
		}
		if out[i].Signal != out[j].Signal {
			return out[i].Signal > out[j].Signal
		}
		return out[i].SSID < out[j].SSID
	})
	return out
}

func ValidatePID(pid string) error {
	if !rePID.MatchString(strings.TrimSpace(pid)) {
		return fmt.Errorf("会话 PID 格式无效")
	}
	return nil
}

// primaryMountPoint chooses the most meaningful display mountpoint when a
// partition is bind-mounted in multiple places (e.g. NixOS ["\/nix\/store", "\/"]).
func primaryMountPoint(mps []string) string {
	first := ""
	for _, raw := range mps {
		m := strings.TrimSpace(raw)
		if m == "" {
			continue
		}
		if m == "/" {
			return "/"
		}
		if first == "" {
			first = m
		}
	}
	return first
}

// ParentDiskName strips partition suffixes to map a partition back to its whole physical disk name.
func ParentDiskName(dev string) string {
	base := strings.TrimPrefix(strings.TrimSpace(dev), "/dev/")
	if idx := strings.IndexByte(base, '['); idx > 0 {
		base = base[:idx]
	}
	if m := reNVMePart.FindStringSubmatch(base); len(m) == 2 {
		return m[1]
	}
	if m := reMMCPart.FindStringSubmatch(base); len(m) == 2 {
		return m[1]
	}
	if strings.HasPrefix(base, "sd") || strings.HasPrefix(base, "vd") || strings.HasPrefix(base, "hd") {
		if m := reSimplePart.FindStringSubmatch(base); len(m) == 2 {
			return m[1]
		}
	}
	return base
}

var protectedMountPrefixes = []struct {
	prefix string
	reason string
	exact  bool
}{
	{"/", "系统根分区", true},
	{"/boot", "系统引导分区", false},
	{"/nix/store", "NixOS 系统存储", false},
	{"/srv/storage", "主数据盘（受保护）", false},
	{"/srv/data-ssd", "Docker / SSD 数据盘（受保护）", false},
}

// resolveBackingDisks maps a block device path (including LVM/LUKS dm-* / /dev/mapper/*)
// back to underlying physical disk names via /sys/block/<name>/slaves.
func resolveBackingDisks(src string) []string {
	cleaned := strings.TrimSpace(src)
	if idx := strings.IndexByte(cleaned, '['); idx > 0 {
		cleaned = cleaned[:idx]
	}
	if strings.HasPrefix(cleaned, "/dev/mapper/") {
		if resolved, err := evalDevSymlink(cleaned); err == nil && resolved != "" {
			cleaned = resolved
		}
	}
	base := strings.TrimPrefix(cleaned, "/dev/")
	if strings.HasPrefix(base, "dm-") || strings.HasPrefix(base, "mapper/") {
		visited := map[string]bool{}
		var out []string
		var walk func(name string)
		walk = func(name string) {
			if name == "" || visited[name] {
				return
			}
			visited[name] = true
			slavesDir := filepath.Join(sysBlockDir, name, "slaves")
			entries, err := os.ReadDir(slavesDir)
			if err != nil || len(entries) == 0 {
				if parent := ParentDiskName(name); parent != "" {
					out = append(out, parent)
				}
				return
			}
			for _, e := range entries {
				slave := e.Name()
				if strings.HasPrefix(slave, "dm-") {
					walk(slave)
					continue
				}
				if parent := ParentDiskName(slave); parent != "" {
					out = append(out, parent)
				}
			}
		}
		walk(base)
		if len(out) > 0 {
			return out
		}
	}
	if parent := ParentDiskName(cleaned); parent != "" {
		return []string{parent}
	}
	return nil
}

// ProtectedDisksFromMounts returns a map of physical disk names to protection reasons
// derived from active mounts, swaps, and explicit critical paths.
func ProtectedDisksFromMounts(mounts []MountEntry, extraPaths []string) map[string]string {
	reasons := map[string]string{}
	add := func(disk, reason string) {
		if disk == "" {
			return
		}
		if prev, ok := reasons[disk]; ok {
			if !strings.Contains(prev, reason) {
				reasons[disk] = prev + " / " + reason
			}
			return
		}
		reasons[disk] = reason
	}

	for _, m := range mounts {
		src := strings.TrimSpace(m.Source)
		if !strings.HasPrefix(src, "/dev/") {
			continue
		}
		disks := resolveBackingDisks(src)
		target := strings.TrimSpace(m.Target)
		if m.FSType == "swap" || target == "[SWAP]" {
			for _, disk := range disks {
				add(disk, "系统 SWAP")
			}
			continue
		}
		for _, rule := range protectedMountPrefixes {
			matched := false
			if rule.exact {
				matched = target == rule.prefix
			} else {
				matched = target == rule.prefix || strings.HasPrefix(target, rule.prefix+"/")
			}
			if matched {
				for _, disk := range disks {
					add(disk, rule.reason)
				}
			}
		}
		for _, ep := range extraPaths {
			ep = strings.TrimSpace(ep)
			if ep != "" && (target == ep || strings.HasPrefix(ep, target+"/") && target != "/") {
				for _, disk := range disks {
					add(disk, "HarborDesk 关键目录")
				}
			}
		}
	}
	return reasons
}

// RenderSMBConf generates a validated, baseline-hardened smb.conf.
// Security baseline options are always enforced regardless of caller input.
func RenderSMBConf(cfg SMBConfig) (string, error) {
	wg := strings.TrimSpace(cfg.Global.Workgroup)
	if wg == "" {
		wg = "WORKGROUP"
	}
	if err := ValidateWorkgroup(wg); err != nil {
		return "", err
	}
	ifaces, err := ValidateInterfaceList(cfg.Global.Interfaces)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("# Managed by HarborDesk harbordesk-syshelper (Scheme A)\n")
	b.WriteString("# Security baseline enforced: SMB3 + encryption + no guest + bind interfaces only\n")
	b.WriteString("[global]\n")
	fmt.Fprintf(&b, "workgroup = %s\n", wg)
	b.WriteString("security = user\n")
	b.WriteString("map to guest = never\n")
	b.WriteString("invalid users = root\n")
	b.WriteString("server min protocol = SMB3\n")
	b.WriteString("smb encrypt = required\n")
	b.WriteString("bind interfaces only = yes\n")
	fmt.Fprintf(&b, "interfaces = %s\n", strings.Join(ifaces, " "))
	fmt.Fprintf(&b, "passwd program = %s %%u\n", defaultPasswdProgram())

	seenShares := map[string]bool{}
	shares := append([]SMBShare(nil), cfg.Shares...)
	sort.Slice(shares, func(i, j int) bool { return shares[i].Name < shares[j].Name })

	for _, sh := range shares {
		name := strings.TrimSpace(sh.Name)
		if err := ValidateShareName(name); err != nil {
			return "", err
		}
		lower := strings.ToLower(name)
		if seenShares[lower] {
			return "", fmt.Errorf("存在重复的共享名 %q", name)
		}
		seenShares[lower] = true

		cleanPath := path.Clean(strings.TrimSpace(sh.Path))
		if err := ValidateSharePath(cleanPath); err != nil {
			return "", err
		}
		var users []string
		userSeen := map[string]bool{}
		for _, u := range sh.ValidUsers {
			u = strings.TrimSpace(u)
			if u == "" {
				continue
			}
			if err := ValidateSMBUsername(u); err != nil {
				return "", err
			}
			if !userSeen[u] {
				userSeen[u] = true
				users = append(users, u)
			}
		}
		if len(users) == 0 {
			return "", fmt.Errorf("共享 %q 至少需要指定一个有效用户", name)
		}
		createMask := strings.TrimSpace(sh.CreateMask)
		if createMask == "" {
			createMask = "0660"
		} else if !reMask.MatchString(createMask) {
			return "", fmt.Errorf("共享 %q 的 create mask %q 格式无效（须为 0660 等四位八进制）", name, createMask)
		}
		dirMask := strings.TrimSpace(sh.DirectoryMask)
		if dirMask == "" {
			dirMask = "0770"
		} else if !reMask.MatchString(dirMask) {
			return "", fmt.Errorf("共享 %q 的 directory mask %q 格式无效（须为 0770 等四位八进制）", name, dirMask)
		}
		if strings.ContainsAny(sh.Comment, "\r\n\x00") {
			return "", fmt.Errorf("共享 %q 的备注不得包含换行或空字符", name)
		}

		fmt.Fprintf(&b, "\n[%s]\n", name)
		if c := strings.TrimSpace(sh.Comment); c != "" {
			fmt.Fprintf(&b, "comment = %s\n", c)
		}
		fmt.Fprintf(&b, "path = %s\n", cleanPath)
		if root := MediaRoot(cleanPath); root != "" {
			fmt.Fprintf(&b, "preexec = /run/current-system/sw/bin/mountpoint -q %s\npreexec close = yes\n", root)
		}
		fmt.Fprintf(&b, "browseable = %s\n", yesNo(sh.Browseable))
		fmt.Fprintf(&b, "read only = %s\n", yesNo(sh.ReadOnly))
		b.WriteString("guest ok = no\n")
		fmt.Fprintf(&b, "valid users = %s\n", strings.Join(users, " "))
		fmt.Fprintf(&b, "create mask = %s\n", createMask)
		fmt.Fprintf(&b, "directory mask = %s\n", dirMask)
	}
	return b.String(), nil
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// ParseSMBConf parses an existing smb.conf into structured global + share settings.
func ParseSMBConf(content string) SMBConfig {
	cfg := SMBConfig{
		Global: SMBGlobal{
			Workgroup:  "WORKGROUP",
			Interfaces: []string{"lo"},
			MinProto:   "SMB3",
			Encrypt:    "required",
		},
		Shares: []SMBShare{},
	}
	var current string
	var currentShare *SMBShare

	flush := func() {
		if currentShare != nil && currentShare.Name != "" {
			cfg.Shares = append(cfg.Shares, *currentShare)
		}
		currentShare = nil
	}

	for _, rawLine := range joinSMBContinuations(content) {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			flush()
			current = strings.TrimSpace(line[1 : len(line)-1])
			if !strings.EqualFold(current, "global") && current != "" {
				currentShare = &SMBShare{
					Name:          current,
					Browseable:    true,
					CreateMask:    "0660",
					DirectoryMask: "0770",
				}
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(k)), " "))
		val := strings.TrimSpace(v)
		if strings.EqualFold(current, "global") {
			switch key {
			case "workgroup":
				cfg.Global.Workgroup = val
			case "interfaces":
				cfg.Global.Interfaces = strings.Fields(val)
			case "server min protocol":
				cfg.Global.MinProto = val
			case "smb encrypt":
				cfg.Global.Encrypt = val
			}
			continue
		}
		if currentShare == nil {
			continue
		}
		switch key {
		case "path":
			currentShare.Path = val
		case "comment":
			currentShare.Comment = val
		case "browseable", "browsable":
			currentShare.Browseable = parseSMBYes(val)
		case "read only":
			currentShare.ReadOnly = parseSMBYes(val)
		case "valid users":
			currentShare.ValidUsers = strings.Fields(val)
		case "create mask":
			currentShare.CreateMask = val
		case "directory mask":
			currentShare.DirectoryMask = val
		}
	}
	flush()
	return cfg
}

func parseSMBYes(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "yes", "true", "1":
		return true
	default:
		return false
	}
}

// ParseSSListeningPorts parses `ss -tulnpH` output, extracting protocol, local
// address, and process names (with optional PID when visible).
func ParseSSListeningPorts(output string) []NetPort {
	ports := []NetPort{}
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		proc := ""
		if idx := strings.Index(line, "users:("); idx >= 0 {
			matches := reSSProc.FindAllStringSubmatch(line[idx:], -1)
			seen := map[string]bool{}
			var parts []string
			for _, m := range matches {
				label := m[1]
				if m[2] != "" {
					label = fmt.Sprintf("%s (%s)", m[1], m[2])
				}
				if !seen[label] {
					seen[label] = true
					parts = append(parts, label)
				}
			}
			proc = strings.Join(parts, ", ")
		}
		ports = append(ports, NetPort{
			Protocol: fields[0],
			Local:    fields[4],
			Process:  proc,
		})
	}
	return ports
}

// ParseProcNetDev parses Linux /proc/net/dev byte/packet/error counters.
func ParseProcNetDev(content string) map[string]NetCounter {
	out := map[string]NetCounter{}
	lines := strings.Split(content, "\n")
	for _, line := range lines[min(2, len(lines)):] {
		iface, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name := strings.TrimSpace(iface)
		fields := strings.Fields(rest)
		if len(fields) < 12 || name == "" {
			continue
		}
		out[name] = NetCounter{
			RxBytes:   parseUint(fields[0]),
			RxPackets: parseUint(fields[1]),
			RxErrors:  parseUint(fields[2]),
			RxDrops:   parseUint(fields[3]),
			TxBytes:   parseUint(fields[8]),
			TxPackets: parseUint(fields[9]),
			TxErrors:  parseUint(fields[10]),
			TxDrops:   parseUint(fields[11]),
		}
	}
	return out
}

func parseUint(s string) uint64 {
	v, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	return v
}

// ParseSmartctlFull extracts health, wear, power-on hours, temperature, and attributes
// from `smartctl -j -n standby -a <dev>` output.
func ParseSmartctlFull(device string, data []byte, exitCode int) SMARTDetail {
	detail := SMARTDetail{Device: device, Health: "UNKNOWN"}
	// smartctl bit 1 (value 2) indicates device was in standby/sleep with -n standby.
	if exitCode&2 != 0 {
		detail.Available = true
		detail.Standby = true
		return detail
	}
	if len(data) == 0 {
		return detail
	}
	var payload struct {
		Cycles *uint64 `json:"power_cycle_count"`
		Tests  struct {
			Standard struct {
				Table []struct {
					Status struct {
						String string `json:"string"`
					} `json:"status"`
					Hours int `json:"lifetime_hours"`
				} `json:"table"`
			} `json:"standard"`
		} `json:"ata_smart_self_test_log"`
		ModelName    string `json:"model_name"`
		SerialNumber string `json:"serial_number"`
		Device       struct {
			Protocol string `json:"protocol"`
		} `json:"device"`
		SmartStatus struct {
			Passed *bool `json:"passed"`
		} `json:"smart_status"`
		Temperature struct {
			Current *float64 `json:"current"`
		} `json:"temperature"`
		PowerOnTime struct {
			Hours *uint64 `json:"hours"`
		} `json:"power_on_time"`
		NVMeSmartHealth struct {
			Written        *uint64  `json:"data_units_written"`
			Cycles         *uint64  `json:"power_cycles"`
			PercentageUsed *int     `json:"percentage_used"`
			MediaErrors    *uint64  `json:"media_errors"`
			PowerOnHours   *uint64  `json:"power_on_hours"`
			Temperature    *float64 `json:"temperature"`
		} `json:"nvme_smart_health_information_log"`
		ATASmartAttributes struct {
			Table []struct {
				ID     int    `json:"id"`
				Name   string `json:"name"`
				Value  int    `json:"value"`
				Worst  int    `json:"worst"`
				Thresh int    `json:"thresh"`
				Raw    struct {
					Value  uint64 `json:"value"`
					String string `json:"string"`
				} `json:"raw"`
			} `json:"table"`
		} `json:"ata_smart_attributes"`
		ATASmartData struct {
			SelfTest struct {
				Status struct {
					String string `json:"string"`
				} `json:"status"`
			} `json:"self_test"`
		} `json:"ata_smart_data"`
		Smartctl struct {
			Messages []struct {
				String string `json:"string"`
			} `json:"messages"`
		} `json:"smartctl"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		detail.Error = "无法解析 smartctl JSON 输出"
		return detail
	}
	detail.Available = true
	detail.Model = strings.TrimSpace(payload.ModelName)
	detail.Serial = strings.TrimSpace(payload.SerialNumber)
	detail.Protocol = strings.TrimSpace(payload.Device.Protocol)
	if payload.SmartStatus.Passed != nil {
		if *payload.SmartStatus.Passed {
			detail.Health = "PASSED"
		} else {
			detail.Health = "FAILED"
		}
	}
	if payload.Temperature.Current != nil && *payload.Temperature.Current > -40 && *payload.Temperature.Current < 150 {
		v := *payload.Temperature.Current
		detail.TempC = &v
	} else if payload.NVMeSmartHealth.Temperature != nil && *payload.NVMeSmartHealth.Temperature > -40 && *payload.NVMeSmartHealth.Temperature < 150 {
		v := *payload.NVMeSmartHealth.Temperature
		detail.TempC = &v
	}
	if payload.PowerOnTime.Hours != nil {
		v := *payload.PowerOnTime.Hours
		detail.PowerOnHours = &v
	} else if payload.NVMeSmartHealth.PowerOnHours != nil {
		v := *payload.NVMeSmartHealth.PowerOnHours
		detail.PowerOnHours = &v
	}
	if payload.NVMeSmartHealth.PercentageUsed != nil {
		v := *payload.NVMeSmartHealth.PercentageUsed
		detail.PercentUsed = &v
	}
	if payload.NVMeSmartHealth.MediaErrors != nil {
		v := *payload.NVMeSmartHealth.MediaErrors
		detail.MediaErrors = &v
	}
	detail.PowerCycles = payload.Cycles
	if detail.PowerCycles == nil {
		detail.PowerCycles = payload.NVMeSmartHealth.Cycles
	}
	if v := payload.NVMeSmartHealth.Written; v != nil {
		b := *v * 512000
		detail.Written = &b
	}
	for _, t := range payload.Tests.Standard.Table {
		detail.Tests = append(detail.Tests, fmt.Sprintf("%d h · %s", t.Hours, t.Status.String))
	}
	for _, row := range payload.ATASmartAttributes.Table {
		if row.ID == 197 {
			v := row.Raw.Value
			detail.Pending = &v
		}
		if row.ID == 12 && detail.PowerCycles == nil {
			v := row.Raw.Value
			detail.PowerCycles = &v
		}
		detail.Attributes = append(detail.Attributes, SMARTAttribute{
			ID:        row.ID,
			Name:      row.Name,
			Raw:       row.Raw.String,
			Value:     row.Value,
			Worst:     row.Worst,
			Threshold: row.Thresh,
		})
		if row.ID == 5 {
			v := row.Raw.Value
			detail.Reallocated = &v
		}
	}
	if detail.SelfTestStatus == "" {
		detail.SelfTestStatus = strings.TrimSpace(payload.ATASmartData.SelfTest.Status.String)
	}
	for _, msg := range payload.Smartctl.Messages {
		if strings.Contains(strings.ToLower(msg.String), "standby") {
			detail.Standby = true
		}
	}
	return detail
}
