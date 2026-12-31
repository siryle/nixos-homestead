package fsops

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	maxUploadChunks          int64  = 1 << 20
	defaultMaxUploadSessions        = 32
	defaultMaxUserSessions          = 8
	defaultMinFreeReserve    uint64 = 256 << 20 // 256 MiB safety margin
)

var (
	ErrTooManyUploads    = errors.New("活跃上传会话数已达上限，请等待现有上传完成后重试")
	ErrInsufficientSpace = errors.New("磁盘可用空间不足，已拒绝上传")
)

type UploadSession struct {
	ID      string `json:"uploadId"`
	UserID  int64  `json:"userId"`
	MountID int64  `json:"mountId"`

	RelPath     string    `json:"relPath"`
	TotalSize   int64     `json:"totalSize"`
	ChunkSize   int64     `json:"chunkSize"`
	TotalChunks int       `json:"totalChunks"`
	CreatedAt   time.Time `json:"createdAt"`
}

type UploadManager struct {
	tmpDir          string
	maxSessions     int
	maxUserSessions int
	minFreeReserve  uint64
	statDisk        func(string) DiskStats
	lockMu          sync.Mutex
	locks           map[string]*uploadLock
}

type uploadLock struct {
	mu   sync.Mutex
	refs int
}

func NewUploadManager(tmpDir string) *UploadManager {
	_ = os.MkdirAll(tmpDir, 0o755)
	return &UploadManager{
		tmpDir:          tmpDir,
		maxSessions:     defaultMaxUploadSessions,
		maxUserSessions: defaultMaxUserSessions,
		minFreeReserve:  defaultMinFreeReserve,
		statDisk:        StatDisk,
		locks:           make(map[string]*uploadLock),
	}
}

func (m *UploadManager) checkFreeSpace(dir string, needed uint64) error {
	if dir == "" {
		return nil
	}
	ds := m.statDisk(dir)
	if ds.Total == 0 {
		return nil
	}
	reserve := m.minFreeReserve
	// Guard against uint64 overflow.
	if ds.Free < reserve || ds.Free-reserve < needed {
		return ErrInsufficientSpace
	}
	return nil
}

func (m *UploadManager) countActiveSessions(userID int64) (total, forUser int) {
	entries, err := os.ReadDir(m.tmpDir)
	if err != nil {
		return 0, 0
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		parsed, err := uuid.Parse(id)
		if err != nil || parsed.String() != id {
			continue
		}
		total++
		if raw, err := os.ReadFile(filepath.Join(m.tmpDir, id, "meta.json")); err == nil {
			var s UploadSession
			if json.Unmarshal(raw, &s) == nil && s.UserID == userID {
				forUser++
			}
		}
	}
	return total, forUser
}

func (m *UploadManager) acquire(uploadID string) func() {
	m.lockMu.Lock()
	l := m.locks[uploadID]
	if l == nil {
		l = &uploadLock{}
		m.locks[uploadID] = l
	}
	l.refs++
	m.lockMu.Unlock()
	l.mu.Lock()
	return func() { m.release(uploadID, l) }
}

func (m *UploadManager) release(uploadID string, l *uploadLock) {
	l.mu.Unlock()
	m.lockMu.Lock()
	l.refs--
	if l.refs == 0 {
		delete(m.locks, uploadID)
	}
	m.lockMu.Unlock()
}

func (m *UploadManager) Init(userID, mountID int64, mountRoot, relPath string, totalSize, chunkSize int64) (*UploadSession, []int, error) {
	if totalSize < 0 || totalSize > 1<<40 {
		return nil, nil, errors.New("invalid upload size")
	}
	if chunkSize <= 0 {
		chunkSize = 4 * 1024 * 1024
	}
	if chunkSize > 64*1024*1024 {
		return nil, nil, errors.New("invalid chunk size")
	}
	if _, cleanRel, err := SafeJoin(mountRoot, relPath); err != nil {
		return nil, nil, err
	} else {
		relPath = cleanRel
	}
	chunkCount := (totalSize + chunkSize - 1) / chunkSize
	if chunkCount == 0 {
		chunkCount = 1
	}
	if chunkCount > maxUploadChunks {
		return nil, nil, fmt.Errorf("too many upload chunks, use a larger chunk size (maximum %d)", maxUploadChunks)
	}
	totalChunks := int(chunkCount)

	m.lockMu.Lock()
	totalActive, userActive := m.countActiveSessions(userID)
	maxAll := m.maxSessions
	if maxAll <= 0 {
		maxAll = defaultMaxUploadSessions
	}
	maxUser := m.maxUserSessions
	if maxUser <= 0 {
		maxUser = defaultMaxUserSessions
	}
	if totalActive >= maxAll || userActive >= maxUser {
		m.lockMu.Unlock()
		return nil, nil, ErrTooManyUploads
	}
	required := uint64(totalSize)
	tempDisk := m.statDisk(m.tmpDir)
	targetDisk := m.statDisk(mountRoot)
	if filepath.Clean(mountRoot) == filepath.Clean(m.tmpDir) || tempDisk.ID != "" && tempDisk.ID == targetDisk.ID {
		required *= 2 // retain chunks until the complete file has been published
	}
	if err := m.checkFreeSpace(m.tmpDir, required); err != nil {
		m.lockMu.Unlock()
		return nil, nil, err
	}
	if mountRoot != "" && filepath.Clean(mountRoot) != filepath.Clean(m.tmpDir) {
		if err := m.checkFreeSpace(mountRoot, uint64(totalSize)); err != nil {
			m.lockMu.Unlock()
			return nil, nil, err
		}
	}

	id := uuid.NewString()
	sessDir := filepath.Join(m.tmpDir, id)
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		m.lockMu.Unlock()
		return nil, nil, err
	}

	sess := &UploadSession{
		ID:      id,
		UserID:  userID,
		MountID: mountID,

		RelPath:     relPath,
		TotalSize:   totalSize,
		ChunkSize:   chunkSize,
		TotalChunks: totalChunks,
		CreatedAt:   time.Now(),
	}
	raw, _ := json.Marshal(sess)
	if err := os.WriteFile(filepath.Join(sessDir, "meta.json"), raw, 0o600); err != nil {
		_ = os.RemoveAll(sessDir)
		m.lockMu.Unlock()
		return nil, nil, err
	}
	m.lockMu.Unlock()
	return sess, []int{}, nil
}

// Resume accepts only the original, private upload session. Never merge sessions by filename.
func (m *UploadManager) Resume(id string, userID, mountID int64, rel string, size, chunk int64) (*UploadSession, []int, error) {
	if chunk <= 0 {
		chunk = 4 * 1024 * 1024
	}
	release := m.acquire(id)
	defer release()
	sess, err := m.loadMeta(id)
	if err != nil || sess.UserID != userID || sess.MountID != mountID || sess.RelPath != rel || sess.TotalSize != size || sess.ChunkSize != chunk {
		return nil, nil, errors.New("上传会话已失效")
	}
	entries, err := os.ReadDir(filepath.Join(m.tmpDir, id))
	if err != nil {
		return nil, nil, err
	}
	uploaded := []int{}
	for _, e := range entries {
		var i int
		if _, err := fmt.Sscanf(e.Name(), "chunk_%d", &i); err != nil || i < 0 || i >= sess.TotalChunks || e.Name() != fmt.Sprintf("chunk_%06d", i) {
			continue
		}
		info, err := e.Info()
		if err == nil && info.Mode().IsRegular() && info.Size() == min(chunk, size-int64(i)*chunk) {
			uploaded = append(uploaded, i)
		}
	}
	return sess, uploaded, nil
}

func (m *UploadManager) loadMeta(uploadID string) (*UploadSession, error) {
	id, err := uuid.Parse(uploadID)
	if err != nil || id.String() != uploadID {
		return nil, errors.New("invalid upload session")
	}
	p := filepath.Join(m.tmpDir, uploadID, "meta.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, errors.New("upload session not found")
	}
	var s UploadSession
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (m *UploadManager) WriteChunk(uploadID string, userID int64, index int, r io.Reader) error {
	release := m.acquire(uploadID)
	s, err := m.loadMeta(uploadID)
	release()
	if err != nil {
		return err
	}
	if s.UserID != userID {
		return errors.New("forbidden upload session")
	}
	if index < 0 || index >= s.TotalChunks {
		return errors.New("invalid chunk index")
	}
	expected := s.ChunkSize
	if index == s.TotalChunks-1 {
		expected = s.TotalSize - int64(index)*s.ChunkSize
		if expected < 0 {
			return errors.New("invalid upload metadata")
		}
	}
	if err := m.checkFreeSpace(m.tmpDir, uint64(expected)); err != nil {
		return err
	}
	sessDir := filepath.Join(m.tmpDir, filepath.Base(uploadID))
	chunkPath := filepath.Join(sessDir, fmt.Sprintf("chunk_%06d", index))
	tmpPath := fmt.Sprintf("%s.%s.tmp", chunkPath, uuid.NewString())
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(r, expected+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}
	if n != expected {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("chunk %d has %d bytes, expected %d", index, n, expected)
	}
	// Re-acquire per-upload lock only for the brief atomic publish so parallel chunks
	// and abort/complete calls are never blocked behind slow WAN reads.
	release = m.acquire(uploadID)
	defer release()
	if cur, err := m.loadMeta(uploadID); err != nil || cur.UserID != userID {
		_ = os.Remove(tmpPath)
		if err != nil {
			return err
		}
		return errors.New("forbidden upload session")
	}
	if err := os.Rename(tmpPath, chunkPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	now := time.Now()
	return os.Chtimes(filepath.Join(sessDir, "meta.json"), now, now)
}

func (m *UploadManager) Session(uploadID string, userID int64) (*UploadSession, error) {
	release := m.acquire(uploadID)
	defer release()
	s, err := m.loadMeta(uploadID)
	if err != nil {
		return nil, err
	}
	if s.UserID != userID {
		return nil, errors.New("forbidden upload session")
	}
	return s, nil
}

func (m *UploadManager) Complete(uploadID string, userID int64, mountRoot string) (string, string, error) {
	return m.CompleteTo(uploadID, userID, mountRoot, nil)
}

// CompleteTo retains the locked session and all chunks until publication has
// succeeded. A failed remote write can retry without uploading the bytes again.
func (m *UploadManager) CompleteTo(uploadID string, userID int64, mountRoot string, publish func(string, string) error) (string, string, error) {
	return m.CompleteUpload(uploadID, userID, mountRoot, "", false, publish)
}

// A retry may select a sibling name, but only an explicit overwrite replaces a file.
func (m *UploadManager) CompleteUpload(uploadID string, userID int64, mountRoot, rel string, overwrite bool, publish func(string, string) error) (string, string, error) {
	release := m.acquire(uploadID)
	defer release()
	s, err := m.loadMeta(uploadID)
	if err != nil {
		return "", "", err
	}
	if s.UserID != userID {
		return "", "", errors.New("forbidden upload session")
	}
	if rel == "" {
		rel = s.RelPath
	}
	dst, cleanRel, err := SafeJoin(mountRoot, rel)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", "", err
	}

	if !overwrite {
		if _, err := os.Lstat(dst); err == nil {
			return "", "", os.ErrExist
		} else if !os.IsNotExist(err) {
			return "", "", err
		}
	}
	if err := m.checkFreeSpace(filepath.Dir(dst), uint64(s.TotalSize)); err != nil {
		return "", "", err
	}
	sessDir := filepath.Join(m.tmpDir, filepath.Base(uploadID))
	out, err := os.CreateTemp(filepath.Dir(dst), ".fileshelf-upload-*")
	if err != nil {
		return "", "", err
	}
	tmpFinal := out.Name()
	defer os.Remove(tmpFinal)

	for i := 0; i < s.TotalChunks; i++ {
		cp := filepath.Join(sessDir, fmt.Sprintf("chunk_%06d", i))
		in, err := os.Open(cp)
		if err != nil {
			out.Close()
			return "", "", fmt.Errorf("missing chunk %d", i)
		}
		written, cerr := io.Copy(out, in)
		cerr = errors.Join(cerr, in.Close())
		if cerr != nil {
			out.Close()
			return "", "", cerr
		}
		if written != s.ChunkSize && i != s.TotalChunks-1 {
			out.Close()
			return "", "", fmt.Errorf("chunk %d has invalid size", i)
		}
	}
	mode := os.FileMode(0644)
	if publish != nil {
		mode = 0600 // remote staging remains private
	} else if existing, err := os.Lstat(dst); err == nil {
		if !existing.Mode().IsRegular() {
			out.Close()
			return "", "", errors.New("upload target is not a regular file")
		}
		mode = existing.Mode().Perm()
	} else if !os.IsNotExist(err) {
		out.Close()
		return "", "", err
	}
	if err := errors.Join(out.Chmod(mode), out.Sync(), out.Close()); err != nil {
		return "", "", err
	}
	if st, statErr := os.Stat(tmpFinal); statErr != nil || st.Size() != s.TotalSize {
		return "", "", errors.New("assembled upload has invalid size")
	}
	if _, _, err := SafeJoin(mountRoot, cleanRel); err != nil {
		return "", "", err
	}
	rename := RenameExclusive
	if overwrite {
		rename = os.Rename
	}
	if err := rename(tmpFinal, dst); err != nil {
		return "", "", err
	}
	if publish != nil {
		defer os.Remove(dst)
		if err := publish(dst, cleanRel); err != nil {
			return "", "", err
		}
	}
	_ = os.RemoveAll(sessDir)
	return dst, cleanRel, nil
}

func (m *UploadManager) Abort(uploadID string, userID int64) bool {
	release := m.acquire(uploadID)
	defer release()
	s, err := m.loadMeta(uploadID)
	if err != nil || s.UserID != userID {
		return false
	}
	return os.RemoveAll(filepath.Join(m.tmpDir, filepath.Base(uploadID))) == nil
}

// CleanupExpired only owns canonical session directories with matching metadata.
func (m *UploadManager) CleanupExpired(before time.Time) error {
	entries, err := os.ReadDir(m.tmpDir)
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		id := entry.Name()
		if strings.HasPrefix(id, "smb_stage-") || strings.HasPrefix(id, "fileshelf-extract-") || strings.HasPrefix(id, "fileshelf-archive-") {
			full := filepath.Join(m.tmpDir, id)
			if info, e := os.Lstat(full); e == nil && info.ModTime().Before(before) {
				if e = os.RemoveAll(full); e != nil {
					failures = append(failures, e)
				}
			}
			continue
		}
		parsed, err := uuid.Parse(id)
		if !entry.IsDir() || err != nil || parsed.String() != id {
			continue
		}
		m.lockMu.Lock()
		if m.locks[id] != nil {
			m.lockMu.Unlock()
			continue
		}
		l := &uploadLock{refs: 1}
		l.mu.Lock()
		m.locks[id] = l
		m.lockMu.Unlock()
		dir := filepath.Join(m.tmpDir, id)
		info, e := os.Lstat(filepath.Join(dir, "meta.json"))
		if e == nil && info.Mode().IsRegular() && info.ModTime().Before(before) {
			if sess, e := m.loadMeta(id); e == nil && sess.ID == id {
				if e = os.RemoveAll(dir); e != nil {
					failures = append(failures, e)
				}
			}
		} else if errors.Is(e, os.ErrNotExist) {
			if dirInfo, de := os.Lstat(dir); de == nil && dirInfo.IsDir() && dirInfo.ModTime().Before(before) {
				if de = os.RemoveAll(dir); de != nil {
					failures = append(failures, de)
				}
			}
		}
		m.release(id, l)
	}
	return errors.Join(failures...)
}
