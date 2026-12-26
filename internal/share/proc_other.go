//go:build !windows

package share

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"pm/internal/proc"
)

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
