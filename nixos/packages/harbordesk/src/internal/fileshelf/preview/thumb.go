package preview

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"harbordesk/internal/fileshelf/fsops"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/singleflight"
)

type Service struct {
	cacheDir          string
	flight            singleflight.Group
	ffmpegPath        string
	ctx               context.Context
	cancel            context.CancelFunc
	imgSem            chan struct{}
	videoThumbSem     chan struct{}
	videoTranscodeSem chan struct{}
	audioSem          chan struct{}
}

const (
	maxThumbnailPixels     = int64(40_000_000)
	thumbGenerateTimeout   = 15 * time.Second
	minMediaCacheFreeBytes = uint64(512 << 20) // Keep at least 512 MiB free on cache disk
	maxMediaCacheBytes     = int64(2) << 30    // 2 GiB LRU cap for transcoded .flac/.mp4
	transcodeCacheTTL      = 24 * time.Hour
	staleTempTTL           = time.Hour
	maxFFmpegStderrBytes   = 16 << 10
)

func New(cacheDir string) *Service {
	_ = os.MkdirAll(cacheDir, 0o755)
	ff, _ := exec.LookPath("ffmpeg")
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		cacheDir:          cacheDir,
		ffmpegPath:        ff,
		ctx:               ctx,
		cancel:            cancel,
		imgSem:            make(chan struct{}, 2),
		videoThumbSem:     make(chan struct{}, 2),
		videoTranscodeSem: make(chan struct{}, 1),
		audioSem:          make(chan struct{}, 2),
	}
}

// Close cancels any in-flight transcode or thumbnail ffmpeg processes so server shutdown finishes promptly.
func (s *Service) Close() {
	if s != nil && s.cancel != nil {
		s.cancel()
	}
}

func (s *Service) baseContext() context.Context {
	if s != nil && s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

type limitedStderr struct {
	buf bytes.Buffer
	max int
}

func (l *limitedStderr) Write(p []byte) (int, error) {
	orig := len(p)
	if rem := l.max - l.buf.Len(); rem > 0 {
		if len(p) > rem {
			p = p[:rem]
		}
		_, _ = l.buf.Write(p)
	}
	return orig, nil
}

func (l *limitedStderr) String() string {
	return strings.TrimSpace(l.buf.String())
}

func isMediaCacheFile(name string) bool {
	return strings.HasSuffix(name, ".flac") || strings.HasSuffix(name, ".mp4")
}

func isTempCacheFile(name string) bool {
	return strings.HasSuffix(name, ".tmp") || strings.Contains(name, ".tmp.")
}

func (s *Service) ensureMediaCacheSpace() error {
	if err := os.MkdirAll(s.cacheDir, 0o755); err != nil {
		return err
	}
	s.evictMediaCacheBudget(maxMediaCacheBytes)
	if du := fsops.StatDisk(s.cacheDir); du.Total > 0 && du.Free < minMediaCacheFreeBytes {
		// Try aggressive eviction before refusing.
		s.evictMediaCacheBudget(maxMediaCacheBytes / 4)
		if du2 := fsops.StatDisk(s.cacheDir); du2.Total > 0 && du2.Free < minMediaCacheFreeBytes {
			return errors.New("缓存分区剩余空间不足（低于 512 MiB），已暂停在线转码")
		}
	}
	return nil
}

func (s *Service) evictMediaCacheBudget(budget int64) {
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	type item struct {
		path    string
		size    int64
		modTime time.Time
	}
	var media []item
	var total int64
	staleCutoff := time.Now().Add(-staleTempTTL)
	for _, e := range entries {
		name := e.Name()
		fi, err := e.Info()
		if err != nil || fi.IsDir() {
			continue
		}
		if isTempCacheFile(name) && fi.ModTime().Before(staleCutoff) {
			_ = os.Remove(filepath.Join(s.cacheDir, name))
			continue
		}
		if isMediaCacheFile(name) {
			media = append(media, item{path: filepath.Join(s.cacheDir, name), size: fi.Size(), modTime: fi.ModTime()})
			total += fi.Size()
		}
	}
	if total <= budget {
		return
	}
	sort.Slice(media, func(i, j int) bool { return media[i].modTime.Before(media[j].modTime) })
	for _, m := range media {
		if total <= budget {
			break
		}
		if err := os.Remove(m.path); err == nil {
			total -= m.size
		}
	}
}

func (s *Service) doFlight(ctx context.Context, key string, fn func() (any, error)) error {
	ch := s.flight.DoChan(key, fn)
	select {
	case res := <-ch:
		return res.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func acquireSem(ctx context.Context, sem chan struct{}) (func(), error) {
	if sem == nil {
		return func() {}, nil
	}
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) FFmpegAvailable() bool {
	return s.ffmpegPath != ""
}

func (s *Service) cached(ctx context.Context, key string, size int64, modTime time.Time, generate func(context.Context, string) error) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", key, size, modTime.UnixNano())))
	out := filepath.Join(s.cacheDir, hex.EncodeToString(h[:16])+".jpg")
	_, err, _ := s.flight.Do(out, func() (any, error) {
		if _, err := os.Stat(out); err == nil {
			return nil, nil
		}
		workCtx, cancel := context.WithTimeout(s.baseContext(), thumbGenerateTimeout)
		defer cancel()
		return nil, generate(workCtx, out)
	})
	return out, err
}

// GetImageThumbnail fetches remote bytes only on a cache miss.
func (s *Service) GetImageThumbnail(key string, size int64, modTime time.Time, load func() ([]byte, error)) (string, error) {
	return s.GetImageThumbnailContext(context.Background(), key, size, modTime, load)
}

// GetImageThumbnailContext fetches remote bytes only on a cache miss while respecting ctx.
func (s *Service) GetImageThumbnailContext(ctx context.Context, key string, size int64, modTime time.Time, load func() ([]byte, error)) (string, error) {
	return s.GetImageThumbnailWithContext(ctx, key, size, modTime, func(context.Context) ([]byte, error) {
		return load()
	})
}

// GetImageThumbnailWithContext passes the detached singleflight workCtx into load so
// an aborted first caller never poisons concurrent coalesced callers.
func (s *Service) GetImageThumbnailWithContext(ctx context.Context, key string, size int64, modTime time.Time, load func(context.Context) ([]byte, error)) (string, error) {
	return s.cached(ctx, key, size, modTime, func(workCtx context.Context, out string) error {
		release, err := acquireSem(workCtx, s.imgSem)
		if err != nil {
			return err
		}
		defer release()
		if err := workCtx.Err(); err != nil {
			return err
		}
		raw, err := load(workCtx)
		if err != nil {
			return err
		}
		return generateImageThumb(bytes.NewReader(raw), out)
	})
}

func (s *Service) GetThumbnail(ctx context.Context, fullPath, kind string) (string, error) {
	info, err := os.Stat(fullPath)
	if err != nil {
		return "", err
	}
	return s.cached(ctx, fullPath, info.Size(), info.ModTime(), func(workCtx context.Context, out string) error {
		switch kind {
		case "image":
			release, err := acquireSem(workCtx, s.imgSem)
			if err != nil {
				return err
			}
			defer release()
			f, err := os.Open(fullPath)
			if err != nil {
				return err
			}
			defer f.Close()
			return generateImageThumb(f, out)
		case "video":
			if s.ffmpegPath == "" {
				return errors.New("ffmpeg not available")
			}
			release, err := acquireSem(workCtx, s.videoThumbSem)
			if err != nil {
				return err
			}
			defer release()
			return s.generateVideoThumb(workCtx, fullPath, out)
		default:
			return errors.New("thumbnail unsupported")
		}
	})
}

func generateImageThumb(f io.ReadSeeker, dstPath string) error {
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > maxThumbnailPixels/int64(cfg.Height) {
		return errors.New("image dimensions are too large")
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return err
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	const maxDim = 360
	if w > maxDim || h > maxDim {
		if w >= h {
			h = h * maxDim / w
			w = maxDim
		} else {
			w = w * maxDim / h
			h = maxDim
		}
		if w < 1 {
			w = 1
		}
		if h < 1 {
			h = 1
		}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
		img = dst
	}

	tmp := dstPath + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(out, img, &jpeg.Options{Quality: 82}); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dstPath)
}

func (s *Service) generateVideoThumb(ctx context.Context, srcPath, dstPath string) error {
	tctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	tmp := dstPath + ".tmp.jpg"
	// Try frame at 2 seconds first; fallback to 0s for short clips
	for _, ts := range []string{"00:00:02", "00:00:00"} {
		cmd := exec.CommandContext(tctx, s.ffmpegPath,
			"-hide_banner", "-loglevel", "error",
			"-protocol_whitelist", "file",
			"-ss", ts,
			"-i", srcPath,
			"-frames:v", "1",
			"-vf", "scale=360:-2:force_original_aspect_ratio=decrease",
			"-q:v", "4",
			"-y", tmp,
		)
		if err := cmd.Run(); err == nil {
			if st, serr := os.Stat(tmp); serr == nil && st.Size() > 0 {
				return os.Rename(tmp, dstPath)
			}
		}
	}
	_ = os.Remove(tmp)
	return errors.New("ffmpeg thumbnail extraction failed")
}

// ClearCache removes stale thumbnails, transcoded audio/video files, and leftover temp files.
func (s *Service) ClearCache(maxAge time.Duration) {
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	now := time.Now()
	thumbCutoff := now.Add(-maxAge)
	mediaTTL := min(maxAge, transcodeCacheTTL)
	mediaCutoff := now.Add(-mediaTTL)
	tmpCutoff := now.Add(-staleTempTTL)
	for _, e := range entries {
		name := e.Name()
		isThumb := strings.HasSuffix(name, ".jpg")
		isMedia := isMediaCacheFile(name)
		isTmp := isTempCacheFile(name)
		if !isThumb && !isMedia && !isTmp {
			continue
		}
		if maxAge == 0 {
			_ = os.Remove(filepath.Join(s.cacheDir, name))
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.IsDir() {
			continue
		}
		cutoff := thumbCutoff
		if isTmp {
			cutoff = tmpCutoff
		} else if isMedia {
			cutoff = mediaCutoff
		}
		if fi.ModTime().Before(cutoff) {
			if err := os.Remove(filepath.Join(s.cacheDir, name)); err != nil && !os.IsNotExist(err) {
				log.Printf("[preview] remove cache %s failed: %v", name, err)
			}
		}
	}
	if maxAge > 0 {
		s.evictMediaCacheBudget(maxMediaCacheBytes)
	}
}
