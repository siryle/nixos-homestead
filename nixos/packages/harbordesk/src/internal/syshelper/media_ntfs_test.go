//go:build linux

package syshelper

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func makeExitError(t *testing.T, code int) error {
	t.Helper()
	cmd := exec.Command("sh", "-c", "exit "+string(rune('0'+code/10))+string(rune('0'+code%10)))
	if code < 10 {
		cmd = exec.Command("sh", "-c", "exit "+string(rune('0'+code)))
	}
	err := cmd.Run()
	if err == nil {
		t.Fatalf("expected non-zero exit %d", code)
	}
	return err
}

func TestRunToolPreservesExitError(t *testing.T) {
	_, err := runTool(context.Background(), 5*time.Second, "sh", "-c", "echo 'Metadata kept in Windows cache, refused to mount.' >&2; exit 14")
	if err == nil {
		t.Fatal("expected error")
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 14 {
		t.Fatalf("expected *exec.ExitError with exit code 14, got %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), "Metadata kept in Windows cache") {
		t.Fatalf("expected tool message preserved, got %q", err.Error())
	}
}

func TestEnsureNTFSWritableNeverFixesWindowsFastStartup(t *testing.T) {
	calledFix := false
	exit14 := makeExitError(t, 14)
	err := ensureNTFSWritable(context.Background(), "/dev/sdb1", func(_ context.Context, _ time.Duration, name string, args ...string) ([]byte, error) {
		if name == "ntfsfix" {
			calledFix = true
		}
		return []byte("The disk contains an unclean file system (0, 0).\nMetadata kept in Windows cache, refused to mount."), &toolError{msg: "ntfs-3g.probe 失败: unclean", err: exit14}
	})
	if err == nil {
		t.Fatal("expected hibernated NTFS to fail writable check")
	}
	if calledFix {
		t.Fatal("ntfsfix must NEVER run on Windows Fast Startup / exit-14 NTFS volume")
	}
	if !strings.Contains(err.Error(), "休眠") {
		t.Fatalf("expected hibernation hint, got %q", err.Error())
	}
}

func TestEnsureNTFSWritableRepairsDirtyExit15Only(t *testing.T) {
	probeCalls := 0
	fixCalls := 0
	exit15 := makeExitError(t, 15)
	err := ensureNTFSWritable(context.Background(), "/dev/sdb1", func(_ context.Context, _ time.Duration, name string, args ...string) ([]byte, error) {
		switch name {
		case "ntfs-3g.probe":
			probeCalls++
			if probeCalls == 1 {
				return []byte("Volume is dirty"), &toolError{msg: "ntfs-3g.probe 失败: dirty", err: exit15}
			}
			return nil, nil
		case "ntfsfix":
			fixCalls++
			return []byte("OK"), nil
		}
		return nil, nil
	})
	if err != nil {
		t.Fatalf("expected dirty exit-15 NTFS to repair cleanly, got %v", err)
	}
	if fixCalls != 1 || probeCalls != 2 {
		t.Fatalf("expected 1 ntfsfix and 2 probe calls, got fix=%d probe=%d", fixCalls, probeCalls)
	}
}
