package fsops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTransferScanAndProgress(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CalcSize(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if n, err := CalcSize(t.Context(), dir); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	for name, fn := range map[string]func(context.Context, string, string, int64, ProgressFn) error{"copy": CopyPath, "move": MovePath} {
		if _, err := os.Stat(src); err != nil {
			if err = os.WriteFile(src, []byte("abc"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		var got int64
		if err := fn(t.Context(), src, filepath.Join(dir, name), 19, func(_, total int64) { got = total }); err != nil || got != 19 {
			t.Fatal(name, got, err)
		}
	}
}
