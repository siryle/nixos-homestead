package preview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const audioTranscodeTimeout = 3 * time.Minute

// NeedsAudioTranscode reports whether browsers generally cannot decode the
// audio container natively and need server-side lossless transcoding via ffmpeg.
func NeedsAudioTranscode(name string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	switch ext {
	case "ape", "wma", "wv", "tta", "dsf", "dff":
		return true
	default:
		return false
	}
}

func (s *Service) audioCachePath(key string, size int64, modTime time.Time) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("audio-v1|%s|%d|%d", key, size, modTime.UnixNano())))
	return filepath.Join(s.cacheDir, "audio-"+hex.EncodeToString(h[:16])+".flac")
}

// LookupCachedAudio returns the cached FLAC path if already present on disk without running ffmpeg.
func (s *Service) LookupCachedAudio(key string, size int64, modTime time.Time) (string, bool) {
	out := s.audioCachePath(key, size, modTime)
	if st, err := os.Stat(out); err == nil && st.Size() > 0 {
		return out, true
	}
	return "", false
}

// GetPlayableAudio transcodes a local non-browser audio file (e.g. .ape) into a
// cached lossless FLAC file so browsers can play it with full HTTP Range seeking.
func (s *Service) GetPlayableAudio(ctx context.Context, fullPath string) (string, error) {
	info, err := os.Stat(fullPath)
	if err != nil {
		return "", err
	}
	return s.GetPlayableAudioFromSource(ctx, fullPath, info.Size(), info.ModTime(), func(context.Context) (string, func(), error) {
		return fullPath, func() {}, nil
	})
}

// GetPlayableAudioFromSource caches a lossless FLAC transcode keyed by source
// identity, deduplicating concurrent requests via singleflight.
func (s *Service) GetPlayableAudioFromSource(
	ctx context.Context,
	key string,
	size int64,
	modTime time.Time,
	materialize func(context.Context) (localPath string, cleanup func(), err error),
) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.ffmpegPath == "" {
		return "", errors.New("宿主机未安装 ffmpeg，无法解码该无损音频格式")
	}
	out := s.audioCachePath(key, size, modTime)
	if st, err := os.Stat(out); err == nil && st.Size() > 0 {
		now := time.Now()
		_ = os.Chtimes(out, now, now)
		return out, nil
	}

	err := s.doFlight(ctx, out, func() (any, error) {
		if st, err := os.Stat(out); err == nil && st.Size() > 0 {
			return nil, nil
		}
		release, err := acquireSem(ctx, s.audioSem)
		if err != nil {
			return nil, err
		}
		defer release()

		if err := s.ensureMediaCacheSpace(); err != nil {
			return nil, err
		}
		workCtx, cancel := context.WithTimeout(s.baseContext(), audioTranscodeTimeout)
		defer cancel()

		srcPath, cleanup, err := materialize(workCtx)
		if err != nil {
			return nil, err
		}
		if cleanup != nil {
			defer cleanup()
		}

		tmp := out + ".tmp." + fmt.Sprintf("%d", time.Now().UnixNano())
		defer os.Remove(tmp)

		stderr := &limitedStderr{max: maxFFmpegStderrBytes}
		cmd := exec.CommandContext(
			workCtx,
			s.ffmpegPath,
			"-nostdin",
			"-hide_banner",
			"-loglevel", "error",
			"-protocol_whitelist", "file",
			"-y",
			"-i", srcPath,
			"-map", "0:a:0",
			"-vn",
			"-c:a", "flac",
			"-compression_level", "1",
			"-f", "flac",
			tmp,
		)
		cmd.Stderr = stderr
		if err := cmd.Run(); err != nil {
			if msg := stderr.String(); msg != "" {
				log.Printf("[preview] audio transcode failed (%s): %s", filepath.Base(srcPath), msg)
			}
			if errors.Is(workCtx.Err(), context.DeadlineExceeded) {
				return nil, errors.New("音频转码超时，请下载后播放")
			}
			return nil, errors.New("音频转码失败，文件格式不受支持或已损坏")
		}
		if st, err := os.Stat(tmp); err != nil || st.Size() == 0 {
			return nil, errors.New("音频转码输出为空")
		}
		if err := os.Rename(tmp, out); err != nil {
			return nil, err
		}
		s.evictMediaCacheBudget(maxMediaCacheBytes)
		return nil, nil
	})
	return out, err
}
