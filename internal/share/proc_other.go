//go:build !windows

package share

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"pm/internal/proc"
)

// lsofPath finds lsof, also when Mullion runs with a short PATH (the
// agent, Mullion.app): macOS ships it in /usr/sbin.
func lsofPath() string {
	if p, err := exec.LookPath("lsof"); err == nil {
		return p
	}
	for _, p := range []string{"/usr/sbin/lsof", "/usr/bin/lsof", "/sbin/lsof"} {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return "lsof"
}

// portOwnerPID is the pid listening on a loopback TCP port, or 0. lsof
// as this user sees only this user's sockets, so another user's
// listener reads as 0, which callers treat as "not ours".
func portOwnerPID(port int) int {
	out, err := exec.Command(lsofPath(), "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fp").Output()
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(out), "\n") {
		if pid, ok := strings.CutPrefix(line, "p"); ok {
			n, _ := strconv.Atoi(strings.TrimSpace(pid))
			return n
		}
	}
	return 0
}

func processAlive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }

// processName is the executable of pid (`ps -o comm=`), or "".
func processName(pid int) string {
	out, err := proc.Quiet("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// killGate asks a gate to exit (SIGTERM: it closes its tunnel on the
// way out) and forces it after a few seconds.
func killGate(pid int) {
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if !processAlive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// killTunnel SIGKILLs cloudflared's process group (it leads its own, see
// tunnelCommand), which takes its watchdog along. cloudflared holds no
// state worth a graceful stop, and SIGTERM would start a grace period
// during which it still serves.
func killTunnel(pid int) {
	if pid <= 1 {
		return
	}
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid == pid && pgid != syscall.Getpgrp() {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// stopSignals end a gate cleanly; SIGHUP too, for a gate started from a
// terminal that is closed.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
