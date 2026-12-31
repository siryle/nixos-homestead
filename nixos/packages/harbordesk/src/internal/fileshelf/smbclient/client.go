package smbclient

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hirochachacha/go-smb2"

	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
)

type Conn struct {
	ctx   context.Context
	stop  func() bool
	tcp   net.Conn
	sess  *smb2.Session
	share *smb2.Share
	base  string
}

func Dial(ctx context.Context, cfg store.MountConfigSMB) (*Conn, error) {
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.Share) == "" {
		return nil, errors.New("SMB 服务器地址与共享名称不能为空")
	}
	port := cfg.Port
	if port <= 0 {
		port = 445
	}
	addr := net.JoinHostPort(strings.TrimSpace(cfg.Host), fmt.Sprintf("%d", port))
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	tcp, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("连接 SMB 服务器 %s 失败: %w", addr, err)
	}

	d := &smb2.Dialer{
		Initiator: &smb2.NTLMInitiator{
			User:     cfg.Username,
			Password: cfg.Password,
			Domain:   cfg.Domain,
		},
	}
	setup, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	deadline, _ := setup.Deadline()
	_ = tcp.SetDeadline(deadline)
	sess, err := d.DialContext(setup, tcp)
	if err != nil {
		_ = tcp.Close()
		return nil, fmt.Errorf("SMB 认证失败: %w", err)
	}
	sess = sess.WithContext(setup)
	sh, err := sess.Mount(strings.TrimSpace(cfg.Share))
	if err != nil {
		_ = tcp.Close()
		return nil, fmt.Errorf("挂载 SMB 共享 %q 失败: %w", cfg.Share, err)
	}

	_ = tcp.SetDeadline(time.Time{})
	base := fsops.NormalizeRel(cfg.BasePath)
	return &Conn{
		ctx: ctx, stop: context.AfterFunc(ctx, func() { _ = tcp.Close() }),
		tcp:   tcp,
		sess:  sess.WithContext(ctx),
		share: sh.WithContext(ctx),
		base:  base,
	}, nil
}

func (c *Conn) Close() {
	if c.stop != nil {
		c.stop()
	}
	if c.tcp != nil {
		_ = c.tcp.SetDeadline(time.Now().Add(time.Second))
	}
	if c.share != nil {
		_ = c.share.Umount()
	}
	if c.sess != nil {
		_ = c.sess.Logoff()
	}
	if c.tcp != nil {
		_ = c.tcp.Close()
	}
}

func (c *Conn) smbPath(rel string) string {
	clean := fsops.NormalizeRel(rel)
	if c.base == "" {
		if clean == "" {
			return "."
		}
		return clean
	}
	if clean == "" {
		return c.base
	}
	return c.base + "/" + clean
}

func (c *Conn) StatDisk() fsops.DiskStats {
	ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	defer cancel()
	st, err := c.share.WithContext(ctx).Statfs(c.smbPath(""))
	if err != nil || st == nil {
		return fsops.DiskStats{}
	}
	total := st.TotalBlockCount() * st.BlockSize()
	free := st.FreeBlockCount() * st.BlockSize()
	used := uint64(0)
	if total > free {
		used = total - free
	}
	return fsops.DiskStats{Total: total, Used: used, Free: free}
}

func (c *Conn) Stat(rel string) (os.FileInfo, error) {
	ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	defer cancel()
	return c.share.WithContext(ctx).Stat(c.smbPath(rel))
}

func (c *Conn) readDir(rel string) ([]os.FileInfo, error) {
	ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	defer cancel()
	return c.share.WithContext(ctx).ReadDir(c.smbPath(rel))
}

func (c *Conn) ListDir(mountID int64, mountName, rel string, showHidden bool) ([]fsops.FileItem, error) {
	cleanRel := fsops.NormalizeRel(rel)
	entries, err := c.readDir(cleanRel)
	if err != nil {
		return nil, err
	}
	items := make([]fsops.FileItem, 0, len(entries))
	for _, info := range entries {
		name := info.Name()
		if name == "." || name == ".." || strings.EqualFold(name, fsops.TrashDirName) {
			continue
		}
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		childRel := name
		if cleanRel != "" {
			childRel = cleanRel + "/" + name
		}
		items = append(items, fsops.BuildFileItem(mountID, mountName, childRel, info))
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	return items, nil
}

// OpenOwnedFile returns a ReadSeekCloser that also closes the underlying SMB connection on Close.
type OwnedFile struct {
	*smb2.File
	conn *Conn
}

func (f *OwnedFile) Close() error {
	err := f.File.Close()
	f.conn.Close()
	return err
}

func OpenReadStream(ctx context.Context, cfg store.MountConfigSMB, rel string) (*OwnedFile, os.FileInfo, error) {
	conn, err := Dial(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	f, err := conn.share.Open(conn.smbPath(rel))
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		conn.Close()
		return nil, nil, err
	}
	return &OwnedFile{File: f, conn: conn}, fi, nil
}

func (c *Conn) ReadFile(rel string, maxBytes int64) ([]byte, os.FileInfo, error) {
	f, err := c.share.Open(c.smbPath(rel))
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if maxBytes > 0 && fi.Size() > maxBytes {
		return nil, fi, fmt.Errorf("文件超过 %d 字节", maxBytes)
	}
	var reader io.Reader = f
	if maxBytes > 0 {
		reader = io.LimitReader(f, maxBytes+1)
	}
	data, err := io.ReadAll(reader)
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, fi, fmt.Errorf("文件超过 %d 字节", maxBytes)
	}
	return data, fi, err
}

func (c *Conn) UploadExclusive(rel string, r io.Reader) error {
	tmp := path.Join(path.Dir(rel), ".fileshelf-"+uuid.NewString())
	if err := c.CreateFile(tmp, r); err != nil {
		return err
	}
	defer c.Remove(tmp)
	return c.Rename(tmp, rel)
}

func (c *Conn) WriteFile(rel string, r io.Reader) error {
	tmp := path.Join(path.Dir(rel), ".fileshelf-"+uuid.NewString())
	if err := c.CreateFile(tmp, r); err != nil {
		return err
	}
	defer c.Remove(tmp)
	info, err := c.Stat(rel)
	if os.IsNotExist(err) {
		return c.Rename(tmp, rel)
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return os.ErrExist
	}
	// go-smb2 Rename never replaces a target. Keep the original until publication succeeds.
	backup := tmp + ".bak"
	if err = c.Rename(rel, backup); err != nil {
		return err
	}
	if err = c.Rename(tmp, rel); err != nil {
		if restore := c.Rename(backup, rel); restore != nil {
			return fmt.Errorf("保存失败，原文件保留在 %s: %w", backup, errors.Join(err, restore))
		}
		return err
	}
	if err = c.Remove(backup); err != nil {
		return fmt.Errorf("已保存，未能清除备份 %s: %w", backup, err)
	}
	return nil
}

func (c *Conn) CreateFile(rel string, r io.Reader) error {
	target := c.smbPath(rel)
	if dir := path.Dir(target); dir != "." && dir != "" {
		if err := c.share.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := c.share.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, r)
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		fi, e := f.Stat()
		if e != nil {
			err = e
		} else if fi.Size() != n {
			err = io.ErrShortWrite
		}
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		_ = c.Remove(rel)
	}
	return err
}

func (c *Conn) MkdirAll(rel string) error {
	return c.share.MkdirAll(c.smbPath(rel), 0o755)
}

func (c *Conn) Mkdir(rel string) error {
	return c.share.Mkdir(c.smbPath(rel), 0o755)
}

func (c *Conn) Rename(oldRel, newRel string) error {
	return c.share.Rename(c.smbPath(oldRel), c.smbPath(newRel))
}

func (c *Conn) Remove(rel string) error {
	return c.share.Remove(c.smbPath(rel))
}

func (c *Conn) RemoveAll(rel string) error {
	return c.share.RemoveAll(c.smbPath(rel))
}

func (c *Conn) calcSize(ctx context.Context, rel string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	fi, err := c.Stat(rel)
	if err != nil {
		return 0, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return 0, nil
	}
	if !fi.IsDir() {
		return fi.Size(), nil
	}
	entries, err := c.readDir(rel)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, e := range entries {
		if e.Name() == "." || e.Name() == ".." || e.Mode()&os.ModeSymlink != 0 {
			continue
		}
		child := e.Name()
		if rel != "" {
			child = rel + "/" + e.Name()
		}
		if e.IsDir() {
			sub, err := c.calcSize(ctx, child)
			if err != nil {
				return 0, err
			}
			total += sub
		} else {
			total += e.Size()
		}
	}
	return total, nil
}

func (c *Conn) CopyRecursive(ctx context.Context, srcRel, dstRel string, progress fsops.ProgressFn) error {
	normSrc := strings.ToLower(fsops.NormalizeRel(srcRel))
	normDst := strings.ToLower(fsops.NormalizeRel(dstRel))
	if normDst == normSrc {
		return errors.New("源文件和目标路径相同")
	}
	if normSrc == "" || strings.HasPrefix(normDst, normSrc+"/") {
		return errors.New("不能把目录复制或移动到自身或其子目录")
	}
	var total int64
	if progress != nil {
		if sz, err := c.calcSize(ctx, fsops.NormalizeRel(srcRel)); err == nil {
			total = sz
		}
	}
	var copied int64
	return c.copyRecursive(ctx, fsops.NormalizeRel(srcRel), fsops.NormalizeRel(dstRel), &copied, total, progress)
}

func (c *Conn) copyRecursive(ctx context.Context, srcRel, dstRel string, copied *int64, total int64, progress fsops.ProgressFn) error {
	fi, err := c.Stat(srcRel)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to copy symlink %q", srcRel)
	}
	if fi.IsDir() {
		if err := c.share.Mkdir(c.smbPath(dstRel), 0755); err != nil {
			return err
		}
		entries, err := c.readDir(srcRel)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if e.Name() == "." || e.Name() == ".." || e.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if err := c.copyRecursive(ctx, srcRel+"/"+e.Name(), dstRel+"/"+e.Name(), copied, total, progress); err != nil {
				return err
			}
		}
		return nil
	}
	in, err := c.share.Open(c.smbPath(srcRel))
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := path.Join(path.Dir(dstRel), ".fileshelf-"+uuid.NewString())
	limited := &io.LimitedReader{R: in, N: fi.Size() + 1}
	if err := c.CreateFile(tmp, limited); err != nil {
		return err
	}
	defer c.Remove(tmp)
	if limited.N != 1 {
		return io.ErrUnexpectedEOF
	}
	if err := c.Rename(tmp, dstRel); err != nil {
		return err
	}
	*copied += fi.Size()
	if progress != nil {
		progress(*copied, max(total, *copied))
	}
	return nil
}

func (c *Conn) StreamZip(w io.Writer, relPaths []string) error {
	zw := zip.NewWriter(w)

	var add func(rel, arcPrefix string) error
	add = func(rel, arcPrefix string) error {
		if c.ctx != nil {
			if err := c.ctx.Err(); err != nil {
				return err
			}
		}
		fi, err := c.Stat(rel)
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if fi.IsDir() {
			hdr, err := zip.FileInfoHeader(fi)
			if err != nil {
				return err
			}
			hdr.Name = arcPrefix + "/"
			if _, err := zw.CreateHeader(hdr); err != nil {
				return err
			}
			entries, err := c.readDir(rel)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if c.ctx != nil {
					if err := c.ctx.Err(); err != nil {
						return err
					}
				}
				if strings.EqualFold(e.Name(), fsops.TrashDirName) || e.Name() == "." || e.Name() == ".." || e.Mode()&os.ModeSymlink != 0 {
					continue
				}
				childRel := e.Name()
				if rel != "" {
					childRel = rel + "/" + e.Name()
				}
				if err := add(childRel, arcPrefix+"/"+e.Name()); err != nil {
					return err
				}
			}
			return nil
		}
		hdr, err := zip.FileInfoHeader(fi)
		if err != nil {
			return err
		}
		hdr.Name = arcPrefix
		hdr.Method = zip.Deflate
		zf, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		in, err := c.share.Open(c.smbPath(rel))
		if err != nil {
			return err
		}
		defer in.Close()
		n, err := io.Copy(zf, in)
		if err == nil && n != fi.Size() {
			return io.ErrUnexpectedEOF
		}
		return err
	}

	for _, rel := range relPaths {
		if c.ctx != nil {
			if err := c.ctx.Err(); err != nil {
				return err
			}
		}
		clean := fsops.NormalizeRel(rel)
		base := path.Base(clean)
		if clean == "" {
			base = "share"
		}
		if err := add(clean, base); err != nil {
			return err
		}
	}
	return zw.Close()
}

func (c *Conn) Walk(ctx context.Context, rel string, fn func(childRel string, info os.FileInfo) error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	entries, err := c.readDir(rel)
	if err != nil {
		return err
	}
	for _, info := range entries {
		name := info.Name()
		if name == "." || name == ".." || strings.EqualFold(name, fsops.TrashDirName) || strings.HasPrefix(name, ".") || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		childRel := name
		if rel != "" {
			childRel = rel + "/" + name
		}
		if err := fn(childRel, info); err != nil {
			if errors.Is(err, filepath.SkipDir) {
				if info.IsDir() {
					continue
				}
				return nil
			}
			return err
		}
		if info.IsDir() {
			if err := c.Walk(ctx, childRel, fn); err != nil {
				if errors.Is(err, filepath.SkipDir) {
					continue
				}
				return err
			}
		}
	}
	return nil
}
