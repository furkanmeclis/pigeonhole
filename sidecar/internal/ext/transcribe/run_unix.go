//go:build !windows

package transcribe

import (
	"errors"
	"os/exec"
	"syscall"
)

func childEnv(home string) []string {
	return []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + home}
}

// group is the child's own process group (Setpgid). The group id cannot be reused while any
// member of the group is alive, so killing it never hits an unrelated process.
type group struct{ cmd *exec.Cmd }

func newGroup(cmd *exec.Cmd) *group {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &group{cmd: cmd}
}

func (g *group) started() {}

func (g *group) close() {}

func (g *group) kill() error {
	cmd := g.cmd
	if cmd.Process == nil || cmd.Process.Pid <= 0 {
		return nil
	}
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
