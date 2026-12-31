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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/singleflight"
)

type Service struct {
	cacheDir   string
	flight     singleflight.Group
	ffmpegPath string
	imgSem     chan struct{}
	videoSem   chan struct{}
	audioSem   chan struct{}
}

const (
	maxThumbnailPixels   = int64(40_000_000)
	thumbGenerateTimeout = 15 * time.Second
)

func New(cacheDir string) *Service {
	_ = os.MkdirAll(cacheDir, 0o755)
	ff, _ := exec.LookPath("ffmpeg")
	return &Service{
		cacheDir:   cacheDir,
		ffmpegPath: ff,
		imgSem:     make(chan struct{}, 2),
		videoSem:   make(chan struct{}, 1),
		audioSem:   make(chan struct{}, 2),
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
		workCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), thumbGenerateTimeout)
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
	return s.cached(ctx, key, size, modTime, func(workCtx context.Context, out string) error {
		release, err := acquireSem(workCtx, s.imgSem)
		if err != nil {
			return err
		}
		defer release()
		if err := workCtx.Err(); err != nil {
			return err
		}
		raw, err := load()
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
			release, err := acquireSem(workCtx, s.videoSem)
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

// ClearCache removes cached thumbnails older than maxAge (or all if maxAge == 0).
func (s *Service) ClearCache(maxAge time.Duration) {
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".jpg") && !strings.HasSuffix(name, ".tmp") {
			continue
		}
		if maxAge == 0 {
			_ = os.Remove(filepath.Join(s.cacheDir, name))
			continue
		}
		if fi, err := e.Info(); err == nil && fi.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(s.cacheDir, name))
		}
	}
}
