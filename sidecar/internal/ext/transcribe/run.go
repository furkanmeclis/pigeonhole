// Package transcribe is the voice/video transcription extension: tool discovery, a no-shell
// subprocess runner, the whisper model catalog and download, and the transcription engine.
package transcribe

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// maxOutput caps what is kept of a child's stdout and of its stderr (each).
const maxOutput = 1 << 20

// ErrTimeout is returned when a child process ran past its timeout and was killed.
var ErrTimeout = errors.New("transcribe: process timed out")

// ExitError is a child process that exited non-zero. Stderr holds its last 512 bytes.
type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	return "transcribe: process exited with status " + strconv.Itoa(e.Code)
}

// Runner starts external tools with a fixed argument list (never through a shell), in their
// own process group, with a minimal environment and capped output.
type Runner struct {
	// Home is the Pigeonhole home directory: the child's HOME and working directory.
	Home string
}

// Run runs bin with args and waits at most timeout. On timeout or ctx cancellation the whole
// process group is killed; a timeout returns ErrTimeout. A non-zero exit returns *ExitError.
// stdout and stderr are each capped at 1 MiB (the rest is discarded).
func (r Runner) Run(ctx context.Context, bin string, args []string, timeout time.Duration) (stdout, stderr []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + r.Home}
	cmd.Dir = r.Home
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = 2 * time.Second
	var out, errb capped
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	// Leftover grandchildren (if any) go with the group. The group id cannot be reused
	// while any member of the group is alive, so this never hits an unrelated process.
	if cmd.Process != nil {
		_ = killGroup(cmd)
	}
	stdout, stderr = out.buf.Bytes(), errb.buf.Bytes()
	if err == nil {
		return stdout, stderr, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return stdout, stderr, ErrTimeout
	}
	if ctx.Err() != nil {
		return stdout, stderr, ctx.Err()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		tail := stderr
		if len(tail) > 512 {
			tail = tail[len(tail)-512:]
		}
		return stdout, stderr, &ExitError{Code: ee.ExitCode(), Stderr: string(tail)}
	}
	return stdout, stderr, err
}

func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil || cmd.Process.Pid <= 0 {
		return nil
	}
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// capped keeps the first maxOutput bytes written and silently discards the rest.
type capped struct{ buf bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxOutput - c.buf.Len(); room > 0 {
		if len(p) > room {
			c.buf.Write(p[:room])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}
