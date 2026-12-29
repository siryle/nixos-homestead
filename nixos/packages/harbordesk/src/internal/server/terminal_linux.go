//go:build linux

package server

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

type localPTY struct {
	mu        sync.Mutex
	master    *os.File
	closed    bool
	cmd       *exec.Cmd
	rcFile    string
	closeOnce sync.Once
}

const bashInitScript = `# HarborDesk interactive shell wrapper
[ -r /etc/bashrc ] && . /etc/bashrc
[ -r /etc/bash.bashrc ] && . /etc/bash.bashrc
[ -r "$HOME/.bashrc" ] && . "$HOME/.bashrc"
# Remove leading blank line injected by distros such as NixOS default PS1="\n[...]$ "
while [[ "$PS1" == '\n'* ]]; do PS1="${PS1:2}"; done
while [[ "$PS1" == $'\n'* ]]; do PS1="${PS1:1}"; done
`

func writeBashRCWrapper() string {
	f, err := os.CreateTemp("", "harbordesk-rc-*.sh")
	if err != nil {
		return ""
	}
	path := f.Name()
	if _, err := f.WriteString(bashInitScript); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return ""
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return ""
	}
	return path
}

func resolveLocalShell(preferred string) (string, error) {
	candidates := []string{}
	switch preferred {
	case "bash":
		candidates = []string{"/run/current-system/sw/bin/bash", "/bin/bash", "/usr/bin/bash"}
		if p, err := exec.LookPath("bash"); err == nil {
			candidates = append([]string{p}, candidates...)
		}
	case "sh":
		candidates = []string{"/run/current-system/sw/bin/sh", "/bin/sh", "/usr/bin/sh"}
		if p, err := exec.LookPath("sh"); err == nil {
			candidates = append([]string{p}, candidates...)
		}
	default:
		if p, err := exec.LookPath("bash"); err == nil {
			candidates = append(candidates, p)
		}
		candidates = append(candidates,
			"/run/current-system/sw/bin/bash",
			"/bin/bash",
			"/usr/bin/bash",
			"/run/current-system/sw/bin/sh",
			"/bin/sh",
			"/usr/bin/sh",
		)
		if p, err := exec.LookPath("sh"); err == nil {
			candidates = append(candidates, p)
		}
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", errors.New("未在系统中找到可用的 bash 或 sh 解释器")
}

func openLocalPTY(preferredShell, workDir string, cols, rows int) (*localPTY, string, error) {
	shellPath, err := resolveLocalShell(preferredShell)
	if err != nil {
		return nil, "", err
	}

	masterFD, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", fmt.Errorf("打开伪终端失败：%w", err)
	}
	master := os.NewFile(uintptr(masterFD), "/dev/ptmx")

	ptsNum, err := unix.IoctlGetInt(masterFD, unix.TIOCGPTN)
	if err != nil {
		_ = master.Close()
		return nil, "", fmt.Errorf("分配伪终端编号失败：%w", err)
	}
	if err := unix.IoctlSetPointerInt(masterFD, unix.TIOCSPTLCK, 0); err != nil {
		_ = master.Close()
		return nil, "", fmt.Errorf("解锁伪终端失败：%w", err)
	}

	slavePath := fmt.Sprintf("/dev/pts/%d", ptsNum)
	slaveFD, err := unix.Open(slavePath, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = master.Close()
		return nil, "", fmt.Errorf("打开从终端设备失败：%w", err)
	}
	slave := os.NewFile(uintptr(slaveFD), slavePath)

	_ = unix.IoctlSetWinsize(masterFD, unix.TIOCSWINSZ, &unix.Winsize{
		Row: uint16(rows),
		Col: uint16(cols),
	})

	var args []string
	var rcFile string
	if strings.HasSuffix(filepath.Base(shellPath), "bash") {
		if f := writeBashRCWrapper(); f != "" {
			rcFile = f
			args = []string{"--rcfile", rcFile}
		}
	}

	cmd := exec.Command(shellPath, args...)
	cmd.Dir = workDir
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
	}

	env := currentSanitizedEnv()
	hasTerm := false
	hasColorTerm := false
	hasHome := false
	hasLSColors := false
	hasGrepColors := false
	filteredEnv := make([]string, 0, len(env))
	for _, kv := range env {
		switch {
		case len(kv) >= 5 && kv[:5] == "TERM=":
			filteredEnv = append(filteredEnv, "TERM=xterm-256color")
			hasTerm = true
		case len(kv) >= 10 && kv[:10] == "COLORTERM=":
			hasColorTerm = true
			filteredEnv = append(filteredEnv, kv)
		case len(kv) >= 5 && kv[:5] == "HOME=":
			hasHome = true
			filteredEnv = append(filteredEnv, kv)
		case len(kv) >= 10 && kv[:10] == "LS_COLORS=":
			hasLSColors = true
			filteredEnv = append(filteredEnv, kv)
		case len(kv) >= 12 && kv[:12] == "GREP_COLORS=":
			hasGrepColors = true
			filteredEnv = append(filteredEnv, kv)
		default:
			filteredEnv = append(filteredEnv, kv)
		}
	}
	env = filteredEnv
	if !hasTerm {
		env = append(env, "TERM=xterm-256color")
	}
	if !hasColorTerm {
		env = append(env, "COLORTERM=truecolor")
	}
	if !hasLSColors {
		env = append(env, "LS_COLORS=di=1;34:ln=36:so=35:pi=33:ex=32:bd=33;40:cd=33;40:su=37;41:sg=30;43:tw=30;42:ow=34;42:*.tar=31:*.tgz=31:*.zip=31:*.gz=31:*.bz2=31:*.xz=31:*.zst=31:*.json=33:*.yaml=33:*.yml=33:*.sh=32")
	}
	if !hasGrepColors {
		env = append(env, "GREP_COLORS=ms=01;31:mc=01;31:sl=:cx=:fn=35:ln=32:bn=32:se=36")
	}
	env = append(env, "CLICOLOR=1")
	if !hasHome && workDir != "" {
		env = append(env, "HOME="+workDir)
	}
	cmd.Env = env

	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		if rcFile != "" {
			_ = os.Remove(rcFile)
		}
		return nil, "", fmt.Errorf("启动终端进程失败：%w", err)
	}
	_ = slave.Close()

	return &localPTY{master: master, cmd: cmd, rcFile: rcFile}, shellPath, nil
}

func (p *localPTY) masterFile() *os.File {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	return p.master
}

func (p *localPTY) Read(buf []byte) (int, error) {
	f := p.masterFile()
	if f == nil {
		return 0, os.ErrClosed
	}
	return f.Read(buf)
}

func (p *localPTY) Write(buf []byte) (int, error) {
	f := p.masterFile()
	if f == nil {
		return 0, os.ErrClosed
	}
	return f.Write(buf)
}

func (p *localPTY) Resize(cols, rows int) error {
	if cols < 2 || cols > 500 || rows < 1 || rows > 300 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.master == nil {
		return nil
	}
	return unix.IoctlSetWinsize(int(p.master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{
		Row: uint16(rows),
		Col: uint16(cols),
	})
}

func (p *localPTY) Close() {
	p.closeOnce.Do(func() {
		if p.cmd != nil && p.cmd.Process != nil {
			_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
			_, _ = p.cmd.Process.Wait()
		}
		p.mu.Lock()
		p.closed = true
		if p.master != nil {
			_ = p.master.Close()
			p.master = nil
		}
		p.mu.Unlock()
		if p.rcFile != "" {
			_ = os.Remove(p.rcFile)
			p.rcFile = ""
		}
	})
}
