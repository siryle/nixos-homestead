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
	"runtime"
	"strconv"
	"strings"
	"time"
)

const videoTranscodeTimeout = 5 * time.Minute

// NeedsVideoTranscode reports whether browsers cannot natively play the video
// container (such as .flv / .avi / .wmv / .rmvb) and need server-side MP4
// remux or H.264/AAC transcoding via ffmpeg.
func NeedsVideoTranscode(name string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	switch ext {
	case "flv", "avi", "wmv", "rmvb", "rm", "vob", "mpg", "mpeg", "m2ts", "asf":
		return true
	default:
		return false
	}
}

func probeVideoStreamCodecs(ctx context.Context, ffmpegPath, srcPath string) (vCodec, pixFmt, aCodec string, ok bool) {
	ffprobe := filepath.Join(filepath.Dir(ffmpegPath), "ffprobe")
	if _, err := os.Stat(ffprobe); err != nil {
		if p, lErr := exec.LookPath("ffprobe"); lErr == nil {
			ffprobe = p
		} else {
			return "", "", "", false
		}
	}
	pCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	vOut, vErr := exec.CommandContext(
		pCtx, ffprobe, "-v", "error", "-protocol_whitelist", "file", "-select_streams", "v:0",
		"-show_entries", "stream=codec_name,pix_fmt", "-of", "csv=p=0", srcPath,
	).Output()
	if vErr != nil {
		return "", "", "", false
	}
	if line := strings.TrimSpace(string(vOut)); line != "" {
		parts := strings.Split(line, ",")
		if len(parts) >= 1 {
			vCodec = strings.ToLower(strings.TrimSpace(parts[0]))
		}
		if len(parts) >= 2 {
			pixFmt = strings.ToLower(strings.TrimSpace(parts[1]))
		}
	}
	aOut, aErr := exec.CommandContext(
		pCtx, ffprobe, "-v", "error", "-protocol_whitelist", "file", "-select_streams", "a:0",
		"-show_entries", "stream=codec_name", "-of", "csv=p=0", srcPath,
	).Output()
	if aErr != nil {
		return vCodec, pixFmt, "", false
	}
	aCodec = strings.ToLower(strings.TrimSpace(string(aOut)))
	return vCodec, pixFmt, aCodec, vCodec != ""
}

func vaapiRenderDevice() string {
	if strings.TrimSpace(os.Getenv("HD_FFMPEG_VAAPI")) != "1" {
		return ""
	}
	const dev = "/dev/dri/renderD128"
	if fi, err := os.Stat(dev); err == nil && !fi.IsDir() {
		return dev
	}
	return ""
}

func (s *Service) videoCachePath(key string, size int64, modTime time.Time) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("video-v1|%s|%d|%d", key, size, modTime.UnixNano())))
	return filepath.Join(s.cacheDir, "video-"+hex.EncodeToString(h[:16])+".mp4")
}

// LookupCachedVideo returns the cached MP4 path if already present on disk without running ffmpeg.
func (s *Service) LookupCachedVideo(key string, size int64, modTime time.Time) (string, bool) {
	out := s.videoCachePath(key, size, modTime)
	if st, err := os.Stat(out); err == nil && st.Size() > 0 {
		return out, true
	}
	return "", false
}

// GetPlayableVideo converts or remuxes a local non-browser video (e.g. .flv)
// into a cached faststart MP4 file with full HTTP Range seeking support.
func (s *Service) GetPlayableVideo(ctx context.Context, fullPath string) (string, error) {
	info, err := os.Stat(fullPath)
	if err != nil {
		return "", err
	}
	return s.GetPlayableVideoFromSource(ctx, fullPath, info.Size(), info.ModTime(), func(context.Context) (string, func(), error) {
		return fullPath, func() {}, nil
	})
}

func (s *Service) GetPlayableVideoFromSource(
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
		return "", errors.New("宿主机未安装 ffmpeg，无法转码播放此视频格式")
	}
	out := s.videoCachePath(key, size, modTime)
	if st, err := os.Stat(out); err == nil && st.Size() > 0 {
		now := time.Now()
		_ = os.Chtimes(out, now, now)
		return out, nil
	}

	err := s.doFlight(ctx, out, func() (any, error) {
		if st, err := os.Stat(out); err == nil && st.Size() > 0 {
			return nil, nil
		}
		release, err := acquireSem(ctx, s.videoTranscodeSem)
		if err != nil {
			return nil, err
		}
		defer release()

		if err := s.ensureMediaCacheSpace(); err != nil {
			return nil, err
		}
		workCtx, cancel := context.WithTimeout(s.baseContext(), videoTranscodeTimeout)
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

		vCodec, pixFmt, aCodec, probeOK := probeVideoStreamCodecs(workCtx, s.ffmpegPath, srcPath)
		vCopy := probeOK && vCodec == "h264" && pixFmt == "yuv420p"
		aCopy := probeOK && (aCodec == "" || aCodec == "aac" || aCodec == "mp3")
		threads := strconv.Itoa(max(1, min(4, runtime.NumCPU()/2)))

		runFFmpeg := func(copyVideo, copyAudio, useVAAPI bool) error {
			args := []string{
				"-nostdin", "-hide_banner", "-loglevel", "error",
				"-protocol_whitelist", "file",
				"-y",
			}
			vaapiDev := ""
			if useVAAPI && !copyVideo {
				vaapiDev = vaapiRenderDevice()
			}
			if vaapiDev != "" {
				args = append(args, "-vaapi_device", vaapiDev)
			}
			args = append(args, "-i", srcPath, "-map", "0:v:0", "-map", "0:a:0?")
			if copyVideo {
				args = append(args, "-c:v", "copy")
			} else if vaapiDev != "" {
				args = append(args, "-vf", "format=nv12,hwupload", "-c:v", "h264_vaapi", "-qp", "23")
			} else {
				args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p", "-threads", threads)
			}
			if copyAudio {
				args = append(args, "-c:a", "copy")
			} else {
				args = append(args, "-c:a", "aac", "-b:a", "160k", "-ac", "2")
			}
			args = append(args, "-movflags", "+faststart", "-f", "mp4", tmp)
			stderr := &limitedStderr{max: maxFFmpegStderrBytes}
			cmd := exec.CommandContext(workCtx, s.ffmpegPath, args...)
			cmd.Stderr = stderr
			if err := cmd.Run(); err != nil {
				if msg := stderr.String(); msg != "" {
					log.Printf("[preview] video transcode failed (%s): %s", filepath.Base(srcPath), msg)
				}
				if errors.Is(workCtx.Err(), context.DeadlineExceeded) {
					return errors.New("视频转码超时，请下载后播放")
				}
				return errors.New("视频转码失败，文件格式不受支持或已损坏")
			}
			st, stErr := os.Stat(tmp)
			if stErr != nil || st.Size() == 0 {
				return errors.New("视频转码输出为空")
			}
			return nil
		}

		transcodeFull := func() error {
			if vaapiRenderDevice() != "" {
				if err := runFFmpeg(false, false, true); err == nil {
					return nil
				}
				_ = os.Remove(tmp)
				if workCtx.Err() != nil {
					return workCtx.Err()
				}
			}
			return runFFmpeg(false, false, false)
		}

		// Try instant remux / partial copy when codecs are already browser-compatible;
		// fall back to full H.264/AAC transcode if remuxing fails (e.g. broken FLV timestamps).
		if vCopy || aCopy {
			if err := runFFmpeg(vCopy, aCopy, !vCopy); err != nil {
				_ = os.Remove(tmp)
				if workCtx.Err() != nil {
					return nil, err
				}
				if err2 := transcodeFull(); err2 != nil {
					return nil, err2
				}
			}
		} else {
			if err := transcodeFull(); err != nil {
				return nil, err
			}
		}
		if err := os.Rename(tmp, out); err != nil {
			return nil, err
		}
		s.evictMediaCacheBudget(maxMediaCacheBytes)
		return nil, nil
	})
	return out, err
}
