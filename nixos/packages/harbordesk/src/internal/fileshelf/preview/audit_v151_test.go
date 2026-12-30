package preview

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"
	"time"
)

func TestVSDXDepthLimitAndResolveColor(t *testing.T) {
	// resolveColor must validate hex digits for #RGB and #RRGGBB.
	if got := resolveColor("#abc", "#000000"); got != "#abc" {
		t.Fatalf("expected #abc accepted, got %q", got)
	}
	if got := resolveColor("#1a2B3c", "#000000"); got != "#1a2B3c" {
		t.Fatalf("expected #1a2B3c accepted, got %q", got)
	}
	for _, bad := range []string{"#GGGGGG", "#XYZ", "#12zz56"} {
		if got := resolveColor(bad, "#112233"); got != "#112233" {
			t.Fatalf("expected invalid color %q to fall back, got %q", bad, got)
		}
	}

	// Build a deeply nested shape tree exceeding maxVSDXDepth.
	node := vsdxShapeNode{
		ID:    "leaf",
		Cells: []vsdxCell{{N: "Width", V: "1"}, {N: "Height", V: "1"}},
	}
	for i := 0; i < maxVSDXDepth+5; i++ {
		node = vsdxShapeNode{
			ID:    "lvl",
			Cells: []vsdxCell{{N: "Width", V: "1"}, {N: "Height", V: "1"}},
			Sub:   []vsdxShapeNode{node},
		}
	}
	var out []VSDXShape
	truncated := false
	collectShapes(node, nil, 10, 0, 0, 0, 1, 1, 0, &out, &truncated)
	if !truncated {
		t.Fatal("expected truncated=true when nesting exceeds maxVSDXDepth")
	}
	if len(out) > maxVSDXDepth+1 {
		t.Fatalf("expected at most %d shapes collected, got %d", maxVSDXDepth+1, len(out))
	}
}

func TestThumbSingleflightIgnoresFirstCallerCancel(t *testing.T) {
	svc := New(t.TempDir())
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := buf.Bytes()

	started := make(chan struct{})
	release := make(chan struct{})
	ctx1, cancel1 := context.WithCancel(context.Background())

	var wg sync.WaitGroup
	var err1, err2 error
	var path2 string
	wg.Add(2)
	load := func() ([]byte, error) {
		close(started)
		<-release
		return pngBytes, nil
	}
	go func() {
		defer wg.Done()
		_, err1 = svc.GetImageThumbnailContext(ctx1, "shared-key", int64(len(pngBytes)), time.Unix(1, 0), load)
	}()
	<-started
	go func() {
		defer wg.Done()
		path2, err2 = svc.GetImageThumbnailContext(context.Background(), "shared-key", int64(len(pngBytes)), time.Unix(1, 0), load)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel1()
	close(release)
	wg.Wait()

	if err1 != nil || err2 != nil {
		t.Fatalf("expected shared thumbnail generation to succeed despite first caller cancel: err1=%v err2=%v", err1, err2)
	}
	if path2 == "" {
		t.Fatal("expected thumbnail path for second caller")
	}
}
