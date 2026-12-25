package workspace

import (
	"os"
	"syscall"
	"testing"
)

func TestRestoreAcrossFilesystems(t *testing.T) {
	other, err := os.MkdirTemp("/dev/shm", "harbordesk-restore-test-*")
	if err != nil {
		t.Skipf("second writable filesystem unavailable: %v", err)
	}
	defer os.RemoveAll(other)
	root := t.TempDir()
	var a, b syscall.Stat_t
	if err := syscall.Stat(root, &a); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Stat(other, &b); err != nil {
		t.Fatal(err)
	}
	if a.Dev == b.Dev {
		t.Skip("temporary directories share one device")
	}
	checkRestore(t, root, other, restoreFixture(t))
	// Exercise a data directory that is also on a different filesystem from
	// its staging parent in the old implementation.
	if err := os.RemoveAll(other); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	checkRestore(t, other, t.TempDir(), restoreFixture(t))
}
