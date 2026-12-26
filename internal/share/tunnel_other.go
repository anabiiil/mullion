//go:build !windows

package share

import (
	"io"
	"os"
	"os/exec"
	"syscall"
)

// watchdog runs cloudflared ("$@") in place of the shell, so its pid is
// cloudflared's and it leads its own process group, after forking a
// watcher that holds the read end of a pipe whose write end only the
// gate has. When the gate exits in any way, SIGKILL included, the kernel
// closes the write end, the watcher's read returns and it kills
// cloudflared. macOS has no parent-death signal; this is the cheap,
// race-free equivalent. ($$ in the watcher is the shell's pid, which
// exec turns into cloudflared's; while the watcher lives the group, and
// so the pid, can't be reused.) The watcher's output goes nowhere, so
// only cloudflared holds the log pipe and its exit is seen at once.
const watchdog = `exec 3<&0 </dev/null
p=$$
{ read _ <&3; kill -KILL "$p"; } >/dev/null 2>&1 &
exec "$@" 3<&-`

func startTunnel(exe string, args, env []string, out io.Writer) (*tunnel, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/bin/sh", append([]string{"-c", watchdog, "sh", exe}, args...)...)
	cmd.Env = env
	cmd.Stdin = r
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		return nil, err
	}
	r.Close()
	t := &tunnel{pid: cmd.Process.Pid, exited: make(chan struct{})}
	go func() {
		cmd.Wait()
		close(t.exited)
	}()
	t.kill = func() {
		// The group first (cloudflared and the watcher), then the pipe.
		_ = syscall.Kill(-t.pid, syscall.SIGKILL)
		w.Close()
	}
	return t, nil
}
