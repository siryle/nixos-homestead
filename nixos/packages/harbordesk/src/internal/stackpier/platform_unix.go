//go:build unix

package stackpier

import (
	"os"
	"os/exec"
	"syscall"
)

func lockDataFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
func configureDockerProcess(cmd *exec.Cmd) {
	// Compose starts a plugin process. Cancel the whole process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return nil
		}
		return err
	}
}
