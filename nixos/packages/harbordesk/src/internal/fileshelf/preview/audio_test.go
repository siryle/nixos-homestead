package preview

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNeedsAudioTranscode(t *testing.T) {
	for _, name := range []string{"album.ape", "Track.APE", "song.wma", "cd.wv", "hi.tta", "sacd.dsf", "sacd.dff"} {
		if !NeedsAudioTranscode(name) {
			t.Errorf("expected NeedsAudioTranscode(%q) = true", name)
		}
	}
	for _, name := range []string{"song.mp3", "album.flac", "sound.wav", "track.m4a", "voice.ogg", "sheet.cue"} {
		if NeedsAudioTranscode(name) {
			t.Errorf("expected NeedsAudioTranscode(%q) = false", name)
		}
	}
}

func TestGetPlayableAudioWithoutFFmpegReturnsClearError(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "album.ape")
	if err := os.WriteFile(src, []byte("MAC "), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := &Service{cacheDir: filepath.Join(tmp, "cache"), ffmpegPath: "", audioSem: make(chan struct{}, 1)}
	if _, err := svc.GetPlayableAudio(context.Background(), src); err == nil {
		t.Fatal("expected error when ffmpeg is unavailable")
	}
}

func TestNeedsVideoTranscodeAndMissingFFmpeg(t *testing.T) {
	for _, name := range []string{"lesson.flv", "Clip.FLV", "movie.avi", "old.wmv", "disc.rmvb", "dvd.vob", "tape.mpg", "clip.m2ts"} {
		if !NeedsVideoTranscode(name) {
			t.Errorf("expected NeedsVideoTranscode(%q) = true", name)
		}
	}
	for _, name := range []string{"movie.mp4", "clip.webm", "video.m4v", "movie.mkv"} {
		if NeedsVideoTranscode(name) {
			t.Errorf("expected NeedsVideoTranscode(%q) = false", name)
		}
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "demo.flv")
	if err := os.WriteFile(src, []byte("FLV\x01"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := &Service{cacheDir: filepath.Join(tmp, "cache"), ffmpegPath: "", videoTranscodeSem: make(chan struct{}, 1)}
	if _, err := svc.GetPlayableVideo(context.Background(), src); err == nil {
		t.Fatal("expected error when ffmpeg is unavailable")
	}
}
