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
