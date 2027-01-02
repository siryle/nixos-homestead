package stackpier

import (
	"archive/zip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	bundleEncMagic   = "HDBENC1\n"
	bundleEncSaltLen = 16
	bundleEncNonce   = 12
	bundleEncChunk   = 64 << 10
)

// BundleOptions controls hot/layered/encrypted application migration bundles.
type BundleOptions struct {
	SQLDump      bool     `json:"sqlDump,omitempty"`
	Images       bool     `json:"images,omitempty"`
	Hot          bool     `json:"hot,omitempty"`          // online export without stopping containers
	ExcludePaths []string `json:"excludePaths,omitempty"` // mount sources/targets to skip (e.g. large media dirs)
	MaxMountMiB  int      `json:"maxMountMiB,omitempty"`  // auto-skip mounts larger than this threshold (0 = unlimited)
	Passphrase   string   `json:"passphrase,omitempty"`   // encrypt bundle using chunked AES-256-GCM
	Automatic    bool     `json:"-"`
}

// LiveDrillReport summarizes an isolated container startup & DB verification drill.
type LiveDrillReport struct {
	BackupID     string             `json:"backupId"`
	Stack        string             `json:"stack"`
	OK           bool               `json:"ok"`
	Mode         string             `json:"mode"` // "live" | "static"
	DurationMs   int64              `json:"durationMs"`
	SQLiteChecks []string           `json:"sqliteChecks"`
	SQLChecks    []string           `json:"sqlChecks"`
	Services     []LiveDrillService `json:"services"`
	Warnings     []string           `json:"warnings"`
	LogTail      string             `json:"logTail,omitempty"`
}

type LiveDrillService struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	State  string `json:"state"`
	Status string `json:"status"`
	OK     bool   `json:"ok"`
}

func deriveBundleKey(passphrase string, salt []byte) ([]byte, error) {
	if len(passphrase) < 6 {
		return nil, errors.New("加密口令至少需要 6 个字符")
	}
	return pbkdf2.Key(sha256.New, passphrase, salt, 210000, 32)
}

func chunkNonce(base []byte, idx uint64) []byte {
	n := make([]byte, bundleEncNonce)
	copy(n, base)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], idx)
	for i := 0; i < 8; i++ {
		n[bundleEncNonce-8+i] ^= counter[i]
	}
	return n
}

func chunkAAD(idx uint64, final byte) []byte {
	aad := make([]byte, len(bundleEncMagic)+9)
	copy(aad, bundleEncMagic)
	binary.BigEndian.PutUint64(aad[len(bundleEncMagic):], idx)
	aad[len(bundleEncMagic)+8] = final
	return aad
}

// IsEncryptedBundle reports whether the file begins with the HDBENC1 header.
func IsEncryptedBundle(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	var hdr [len(bundleEncMagic)]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return false, err
	}
	return n == len(bundleEncMagic) && string(hdr[:]) == bundleEncMagic, nil
}

// EncryptFile encrypts srcPath into dstPath using chunked AES-256-GCM with scrypt KDF.
// Every chunk binds its sequence number and final-frame flag in AAD, preventing truncation or reordering.
func EncryptFile(srcPath, dstPath, passphrase string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	salt := make([]byte, bundleEncSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return err
	}
	baseNonce := make([]byte, bundleEncNonce)
	if _, err := io.ReadFull(rand.Reader, baseNonce); err != nil {
		return err
	}
	key, err := deriveBundleKey(passphrase, salt)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = dst.Close()
		if !ok {
			_ = os.Remove(dstPath)
		}
	}()
	if _, err := dst.Write([]byte(bundleEncMagic)); err != nil {
		return err
	}
	if _, err := dst.Write(salt); err != nil {
		return err
	}
	if _, err := dst.Write(baseNonce); err != nil {
		return err
	}
	buf := make([]byte, bundleEncChunk)
	var idx uint64
	for {
		n, rerr := io.ReadFull(src, buf)
		var final byte
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			final = 1
		} else if rerr != nil {
			return rerr
		}
		nonce := chunkNonce(baseNonce, idx)
		sealed := gcm.Seal(nil, nonce, buf[:n], chunkAAD(idx, final))
		var hdr [5]byte
		binary.BigEndian.PutUint32(hdr[0:4], uint32(len(sealed)))
		hdr[4] = final
		if _, err := dst.Write(hdr[:]); err != nil {
			return err
		}
		if _, err := dst.Write(sealed); err != nil {
			return err
		}
		idx++
		if final == 1 {
			break
		}
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

// DecryptFile decrypts an HDBENC1 file at srcPath into dstPath, verifying full AEAD integrity.
func DecryptFile(srcPath, dstPath, passphrase string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	hdr := make([]byte, len(bundleEncMagic)+bundleEncSaltLen+bundleEncNonce)
	if _, err := io.ReadFull(src, hdr); err != nil {
		return errors.New("加密归档头无效")
	}
	if string(hdr[:len(bundleEncMagic)]) != bundleEncMagic {
		return errors.New("不是有效的 HarborDesk 加密归档")
	}
	salt := hdr[len(bundleEncMagic) : len(bundleEncMagic)+bundleEncSaltLen]
	baseNonce := hdr[len(bundleEncMagic)+bundleEncSaltLen:]
	key, err := deriveBundleKey(passphrase, salt)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = dst.Close()
		if !ok {
			_ = os.Remove(dstPath)
		}
	}()
	var idx uint64
	maxFrame := uint32(bundleEncChunk + gcm.Overhead())
	for {
		var frameHdr [5]byte
		if _, err := io.ReadFull(src, frameHdr[:]); err != nil {
			return errors.New("加密归档不完整或已损坏")
		}
		frameLen := binary.BigEndian.Uint32(frameHdr[0:4])
		final := frameHdr[4]
		if frameLen < uint32(gcm.Overhead()) || frameLen > maxFrame || (final != 0 && final != 1) {
			return errors.New("加密归档帧格式无效")
		}
		sealed := make([]byte, frameLen)
		if _, err := io.ReadFull(src, sealed); err != nil {
			return errors.New("加密归档数据截断")
		}
		plain, err := gcm.Open(nil, chunkNonce(baseNonce, idx), sealed, chunkAAD(idx, final))
		if err != nil {
			return errors.New("解密失败：口令错误或文件已损坏")
		}
		if len(plain) > 0 {
			if _, err := dst.Write(plain); err != nil {
				return err
			}
		}
		idx++
		if final == 1 {
			var extra [1]byte
			if n, _ := src.Read(extra[:]); n > 0 {
				return errors.New("加密归档包含非法尾随数据")
			}
			break
		}
	}
	if err := dst.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

// VerifyEncryptedFile validates passphrase and AEAD integrity of an HDBENC1 file without keeping plaintext.
func VerifyEncryptedFile(srcPath, passphrase string) error {
	tmp, err := os.CreateTemp("", "hd-dec-verify-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)
	return DecryptFile(srcPath, tmpPath, passphrase)
}

func openBundleArchive(file, passphrase string) (zipPath string, cleanup func(), err error) {
	enc, err := IsEncryptedBundle(file)
	if err != nil {
		return "", nil, err
	}
	if !enc {
		return file, func() {}, nil
	}
	if passphrase == "" {
		return "", nil, errors.New("该迁移包已加密，请输入解密口令")
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".dec-*.zip")
	if err != nil {
		return "", nil, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	if err := DecryptFile(file, tmpPath, passphrase); err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, err
	}
	return tmpPath, func() { _ = os.Remove(tmpPath) }, nil
}

func mountExcluded(src, target string, excludes []string) bool {
	cleanSrc := filepath.ToSlash(filepath.Clean(src))
	cleanTgt := filepath.ToSlash(filepath.Clean(target))
	for _, raw := range excludes {
		pat := strings.TrimSpace(raw)
		if pat == "" {
			continue
		}
		pat = filepath.ToSlash(filepath.Clean(pat))
		if cleanSrc == pat || cleanTgt == pat ||
			strings.HasPrefix(cleanSrc, pat+"/") || strings.HasPrefix(cleanTgt, pat+"/") ||
			strings.Contains(strings.ToLower(cleanSrc), strings.ToLower(pat)) ||
			strings.Contains(strings.ToLower(cleanTgt), strings.ToLower(pat)) {
			return true
		}
	}
	return false
}

// estimateDirBytes returns bounded directory size up to limit+1 so huge media trees return quickly.
func estimateDirBytes(ctx context.Context, root string, limit int64) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return fs.SkipAll
		}
		if d.Type().IsRegular() {
			if info, e := d.Info(); e == nil {
				total += info.Size()
				if limit > 0 && total > limit {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	return total
}

// snapshotOnlineSQLite creates transactionally consistent SQLite snapshots using VACUUM INTO
// without stopping running containers.
func snapshotOnlineSQLite(ctx context.Context, z *zip.Writer, b *appBundle, mounts []Mount, out func(string)) error {
	seen := map[string]bool{}
	idx := 0
	for _, m := range mounts {
		if m.Type != "bind" || m.Source == "" {
			continue
		}
		root := filepath.Clean(m.Source)
		if seen[root] {
			continue
		}
		seen[root] = true
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		filesVisited := 0
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
			if e != nil || ctx.Err() != nil {
				return nil
			}
			filesVisited++
			if filesVisited > 20000 {
				return fs.SkipAll
			}
			if !d.Type().IsRegular() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if !slices.Contains([]string{".db", ".sqlite", ".sqlite3"}, ext) {
				return nil
			}
			fi, err := d.Info()
			if err != nil || fi.Size() < 100 || fi.Size() > 512<<20 {
				return nil
			}
			f, err := os.Open(p)
			if err != nil {
				return nil
			}
			var header [16]byte
			_, herr := io.ReadFull(f, header[:])
			_ = f.Close()
			if herr != nil || string(header[:]) != "SQLite format 3\x00" {
				return nil
			}
			tmpDir, err := os.MkdirTemp("", "hd-sqlsnap-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(tmpDir)
			snapFile := filepath.Join(tmpDir, "snapshot.db")
			dbPath := filepath.ToSlash(p)
			if filepath.VolumeName(p) != "" && !strings.HasPrefix(dbPath, "/") {
				dbPath = "/" + dbPath
			}
			u := url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro&_pragma=busy_timeout(8000)&_pragma=trusted_schema(OFF)"}
			db, err := sql.Open("sqlite", u.String())
			if err != nil {
				return fmt.Errorf("打开 SQLite %s 失败：%w", filepath.Base(p), err)
			}
			qCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			_, vErr := db.ExecContext(qCtx, "VACUUM INTO ?", snapFile)
			cancel()
			_ = db.Close()
			if vErr != nil {
				return fmt.Errorf("在线快照 SQLite %s 失败：%w", filepath.Base(p), vErr)
			}
			// Verify snapshot integrity before archiving.
			if err := verifySingleSQLite(ctx, snapFile); err != nil {
				return fmt.Errorf("SQLite 快照 %s 校验失败：%w", filepath.Base(p), err)
			}
			safeBase := sanitizeSnapName(filepath.Base(p))
			entryName := fmt.Sprintf("sqlite-%03d-%s", idx, safeBase)
			idx++
			w, err := z.Create(entryName)
			if err != nil {
				return err
			}
			sf, err := os.Open(snapFile)
			if err != nil {
				return err
			}
			n, cerr := io.Copy(w, sf)
			_ = sf.Close()
			if cerr != nil || n == 0 {
				return fmt.Errorf("写入 SQLite 快照 %s 失败", entryName)
			}
			b.Extras = append(b.Extras, entryName)
			out(fmt.Sprintf("在线一致性快照 SQLite %s · %d 字节（PRAGMA quick_check 通过）\n", entryName, n))
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func sanitizeSnapName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), "._-")
	if s == "" {
		s = "db.sqlite"
	}
	if len(s) > 48 {
		s = s[len(s)-48:]
	}
	if !strings.HasSuffix(strings.ToLower(s), ".db") && !strings.HasSuffix(strings.ToLower(s), ".sqlite") && !strings.HasSuffix(strings.ToLower(s), ".sqlite3") {
		s += ".db"
	}
	return s
}

func verifySingleSQLite(ctx context.Context, file string) error {
	dbPath := filepath.ToSlash(file)
	if filepath.VolumeName(file) != "" && !strings.HasPrefix(dbPath, "/") {
		dbPath = "/" + dbPath
	}
	u := url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro&_pragma=trusted_schema(OFF)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var ok string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&ok); err != nil || ok != "ok" {
		return errors.New("SQLite PRAGMA quick_check 未通过")
	}
	return nil
}

func isAllowedExtraName(name string) bool {
	if !fs.ValidPath(name) || strings.ContainsAny(name, "/\\") {
		return false
	}
	if name == "images.tar" {
		return true
	}
	if strings.HasPrefix(name, "database-") && strings.HasSuffix(name, ".sql") {
		return true
	}
	if strings.HasPrefix(name, "sqlite-") && (strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".sqlite") || strings.HasSuffix(name, ".sqlite3")) {
		return true
	}
	return false
}

func checkSQLDumps(dir string, extras []string) ([]string, error) {
	var checks []string
	for _, name := range extras {
		if !strings.HasPrefix(name, "database-") || !strings.HasSuffix(name, ".sql") {
			continue
		}
		p := filepath.Join(dir, name)
		fi, err := os.Stat(p)
		if err != nil || fi.Size() == 0 {
			return nil, fmt.Errorf("SQL 导出 %s 为空或缺失", name)
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		head := make([]byte, min(fi.Size(), 4096))
		n, _ := io.ReadFull(f, head)
		_ = f.Close()
		sample := string(head[:n])
		upper := strings.ToUpper(sample)
		valid := strings.Contains(sample, "PGDMP") ||
			strings.Contains(upper, "CREATE ") ||
			strings.Contains(upper, "INSERT ") ||
			strings.Contains(upper, "SET ") ||
			strings.Contains(sample, "--") ||
			strings.Contains(sample, "/*")
		if !valid {
			return nil, fmt.Errorf("SQL 导出 %s 内容头部异常", name)
		}
		checks = append(checks, fmt.Sprintf("%s 通过（%d 字节）", name, fi.Size()))
	}
	return checks, nil
}

// buildIsolatedDrillCompose rewrites a Compose YAML so it can safely boot in a sealed
// temp directory with zero host port publishing, zero live bind mounts, and isolated networking.
func buildIsolatedDrillCompose(b appBundle, stageDir string, localImageIDs map[string]bool) (string, []string, bool, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(b.Compose), &doc); err != nil || doc == nil {
		return "", nil, false, errors.New("无法解析迁移包 Compose 配置")
	}
	rawServices, ok := doc["services"].(map[string]any)
	if !ok || len(rawServices) == 0 {
		return "", nil, false, errors.New("Compose 缺少 services 定义")
	}
	var warnings []string
	dataBySource := map[string]string{}
	dataByTarget := map[string]string{}
	for i, d := range b.Data {
		staged := filepath.Join(stageDir, fmt.Sprint(i))
		if d.Source != "" {
			dataBySource[filepath.Clean(d.Source)] = staged
		}
		if d.Target != "" {
			dataByTarget[filepath.Clean(d.Target)] = staged
		}
	}
	multi := len(rawServices) > 1
	canRunLive := true
	for svcName, rawSvc := range rawServices {
		svc, ok := rawSvc.(map[string]any)
		if !ok {
			continue
		}
		delete(svc, "ports")
		delete(svc, "container_name")
		delete(svc, "networks")
		delete(svc, "network_mode")
		svc["restart"] = "no"
		if multi {
			svc["networks"] = []string{"hddrill_isolated"}
		} else {
			svc["network_mode"] = "none"
		}
		if pin, ok := b.Images.Services[svcName]; ok && pin.Image != "" {
			if localImageIDs[pin.Image] {
				svc["image"] = pin.Image
			} else if orig := pin.Labels[originalImageLabel]; orig != "" {
				if localImageIDs[orig] {
					svc["image"] = orig
				} else {
					warnings = append(warnings, fmt.Sprintf("服务 %s 镜像未在本地缓存，将跳过实时容器拉起", svcName))
					canRunLive = false
				}
			}
		} else if img, _ := svc["image"].(string); img != "" && !localImageIDs[img] {
			warnings = append(warnings, fmt.Sprintf("服务 %s 镜像 %s 未在本地缓存，将跳过实时容器拉起", svcName, img))
			canRunLive = false
		}
		if rawVols, exists := svc["volumes"]; exists {
			if list, ok := rawVols.([]any); ok {
				var safeVols []any
				for _, item := range list {
					switch v := item.(type) {
					case string:
						parts := strings.Split(v, ":")
						if len(parts) < 2 {
							continue
						}
						src, dst := parts[0], parts[1]
						if strings.HasSuffix(src, ".sock") || strings.HasPrefix(src, "/var/run/docker") {
							warnings = append(warnings, fmt.Sprintf("演练跳过宿主机套接字挂载 %s", src))
							continue
						}
						if mapped, ok := dataByTarget[filepath.Clean(dst)]; ok {
							// Locate inner subdirectory matching docker cp -a output
							sub := findStagedSubdir(mapped)
							safeVols = append(safeVols, sub+":"+dst)
						} else if mapped, ok := dataBySource[filepath.Clean(src)]; ok {
							sub := findStagedSubdir(mapped)
							safeVols = append(safeVols, sub+":"+dst)
						} else if !strings.HasPrefix(src, "/") && !strings.HasPrefix(src, ".") {
							// Named volume -> let ephemeral compose create an isolated temp volume
							safeVols = append(safeVols, v)
						} else {
							warnings = append(warnings, fmt.Sprintf("演练隔离跳过未归档宿主机路径 %s → %s", src, dst))
						}
					case map[string]any:
						src, _ := v["source"].(string)
						dst, _ := v["target"].(string)
						if dst != "" {
							if mapped, ok := dataByTarget[filepath.Clean(dst)]; ok {
								sub := findStagedSubdir(mapped)
								safeVols = append(safeVols, map[string]any{"type": "bind", "source": sub, "target": dst})
							} else if v["type"] == "volume" && src != "" {
								safeVols = append(safeVols, v)
							} else {
								warnings = append(warnings, fmt.Sprintf("演练隔离跳过宿主机挂载 %s → %s", src, dst))
							}
						}
					}
				}
				if len(safeVols) > 0 {
					svc["volumes"] = safeVols
				} else {
					delete(svc, "volumes")
				}
			}
		}
		rawServices[svcName] = svc
	}
	if multi {
		doc["networks"] = map[string]any{
			"hddrill_isolated": map[string]any{
				"driver":   "bridge",
				"internal": true,
			},
		}
	} else {
		delete(doc, "networks")
	}
	outBytes, err := yaml.Marshal(doc)
	if err != nil {
		return "", nil, false, err
	}
	return string(outBytes), warnings, canRunLive, nil
}

func findStagedSubdir(base string) string {
	entries, err := os.ReadDir(base)
	if err == nil && len(entries) == 1 && entries[0].IsDir() {
		return filepath.Join(base, entries[0].Name())
	}
	return base
}

// LiveDrillBundle unpacks (and optionally decrypts) an application bundle into a private temp directory,
// validates all SQLite DBs & SQL dumps, and—when images are locally available—boots the stack inside a
// completely isolated ephemeral Docker Compose project (no host ports, no live host mounts, internal/none network),
// checks container health/status, and unconditionally tears everything down.
func (a *App) LiveDrillBundle(ctx context.Context, id, passphrase string) (LiveDrillReport, error) {
	started := time.Now()
	report := LiveDrillReport{BackupID: id, Mode: "static", SQLiteChecks: []string{}, SQLChecks: []string{}, Services: []LiveDrillService{}, Warnings: []string{}}
	if a.opts.Demo {
		report.Stack = "demo-app"
		report.OK = true
		report.Mode = "live"
		report.DurationMs = 120
		report.SQLiteChecks = []string{"SQLite 副本校验通过 · data.db"}
		report.Services = []LiveDrillService{{Name: "app", Image: "demo:latest", State: "running", Status: "Up 2 seconds", OK: true}}
		return report, nil
	}
	item, file, err := a.getBackup(id)
	if err != nil {
		return report, err
	}
	if item.Kind != "application" {
		return report, errors.New("仅应用迁移包支持隔离真演练")
	}
	sum, err := hashFile(file)
	if err != nil || sum != item.SHA256 {
		return report, errors.New("迁移包 SHA-256 摘要校验失败")
	}
	zipPath, cleanupZip, err := openBundleArchive(file, passphrase)
	if err != nil {
		return report, err
	}
	defer cleanupZip()

	z, err := zip.OpenReader(zipPath)
	if err != nil {
		return report, errors.New("无法打开迁移包归档")
	}
	defer z.Close()
	mf, err := z.Open("manifest.json")
	if err != nil {
		return report, errors.New("迁移包缺少清单")
	}
	var b appBundle
	decErr := json.NewDecoder(io.LimitReader(mf, 16<<20)).Decode(&b)
	_ = mf.Close()
	if decErr != nil || b.Format != "harbordesk/application-v1" || b.Compose == "" {
		return report, errors.New("应用清单无效")
	}
	report.Stack = b.Name

	stageDir, err := os.MkdirTemp(a.backupDir, "livedrill-")
	if err != nil {
		return report, err
	}
	defer os.RemoveAll(stageDir)

	var sqliteLog []string
	if err := unpackBundleIntoDir(ctx, z, b, stageDir, func(msg string) {
		if strings.Contains(msg, "SQLite") {
			sqliteLog = append(sqliteLog, strings.TrimSpace(msg))
		}
	}); err != nil {
		return report, err
	}
	report.SQLiteChecks = sqliteLog
	sqlChecks, err := checkSQLDumps(stageDir, b.Extras)
	if err != nil {
		return report, err
	}
	report.SQLChecks = sqlChecks

	snap, snapErr := a.engine.Snapshot(ctx, true)
	localImages := map[string]bool{}
	if snapErr == nil && snap.Info.Connected {
		for _, img := range snap.Images {
			if img.ID != "" {
				localImages[img.ID] = true
			}
			if img.Repository != "" && img.Tag != "" {
				localImages[img.Repository+":"+img.Tag] = true
			}
		}
	} else {
		report.Warnings = append(report.Warnings, "Docker 不可用，已完成解包、SQL 与 SQLite 静态验证")
	}
	drillCompose, warns, canLive, err := buildIsolatedDrillCompose(b, stageDir, localImages)
	if err != nil {
		return report, err
	}
	report.Warnings = append(report.Warnings, warns...)
	if !canLive || snapErr != nil || !snap.Info.Connected {
		report.OK = true
		report.DurationMs = time.Since(started).Milliseconds()
		return report, nil
	}
	drillFile := filepath.Join(stageDir, "drill-compose.yaml")
	if err := os.WriteFile(drillFile, []byte(drillCompose), 0600); err != nil {
		return report, err
	}
	project := "hddrill" + randomID(6)
	var logBuf strings.Builder
	composeBase := []string{"compose", "--project-directory", stageDir, "-p", project, "-f", drillFile}
	defer func() {
		tearCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = a.engine.exec(tearCtx, append(slices.Clone(composeBase), "down", "-v", "--remove-orphans"), RunOptions{Timeout: 2 * time.Minute})
	}()

	report.Mode = "live"
	upOut, err := a.engine.exec(ctx, append(slices.Clone(composeBase), "up", "-d", "--pull", "never", "--no-build"), RunOptions{Timeout: 2 * time.Minute})
	logBuf.WriteString(upOut)
	if err != nil {
		report.LogTail = trimDrillLog(logBuf.String(), 2000)
		report.DurationMs = time.Since(started).Milliseconds()
		return report, fmt.Errorf("隔离启动失败：%w", err)
	}

	// Poll up to 15s for containers to settle (running/healthy or clean exit 0).
	var services []LiveDrillService
	allOK := false
	for attempt := 0; attempt < 8; attempt++ {
		if attempt > 0 {
			if err := sleepContext(ctx, 2*time.Second); err != nil {
				break
			}
		}
		psRaw, psErr := a.engine.exec(ctx, append(slices.Clone(composeBase), "ps", "-a", "--format", "json"), RunOptions{Timeout: 15 * time.Second, FullOutput: true})
		if psErr != nil {
			continue
		}
		services = parseComposePS(psRaw)
		if len(services) == 0 {
			continue
		}
		allOK = true
		waiting := false
		for _, sv := range services {
			if strings.Contains(strings.ToLower(sv.Status), "starting") {
				waiting = true
			}
			if !sv.OK {
				allOK = false
			}
		}
		if allOK && !waiting {
			break
		}
	}
	logsOut, _ := a.engine.exec(ctx, append(slices.Clone(composeBase), "logs", "--tail", "30"), RunOptions{Timeout: 15 * time.Second, FullOutput: true})
	if logsOut != "" {
		logBuf.WriteString("\n" + logsOut)
	}
	report.Services = services
	report.OK = allOK && len(services) > 0
	report.LogTail = trimDrillLog(logBuf.String(), 2500)
	report.DurationMs = time.Since(started).Milliseconds()
	return report, nil
}

func parseComposePS(raw string) []LiveDrillService {
	var out []LiveDrillService
	for line := range strings.SplitSeq(strings.TrimSpace(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row struct {
			Service  string `json:"Service"`
			Image    string `json:"Image"`
			State    string `json:"State"`
			Status   string `json:"Status"`
			Health   string `json:"Health"`
			ExitCode int    `json:"ExitCode"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.Service == "" {
			continue
		}
		ok := (row.State == "running" && row.Health != "unhealthy") || (row.State == "exited" && row.ExitCode == 0)
		out = append(out, LiveDrillService{
			Name:   row.Service,
			Image:  row.Image,
			State:  row.State,
			Status: row.Status,
			OK:     ok,
		})
	}
	return out
}

func trimDrillLog(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}
	return s[len(s)-maxBytes:]
}

func (a *App) ExportBundle(ctx context.Context, name string, opts BundleOptions, out func(string)) error {
	return a.createBundleOpts(ctx, name, out, opts)
}
