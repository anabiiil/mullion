//go:build windows

package share

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"

	"pm/internal/proc"
)

func processAlive(pid int) bool {
	out, err := proc.Quiet("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/FO", "CSV", "/NH").Output()
	return err == nil && proc.TasklistHasPID(out, pid)
}

// processName is the image name of pid ("cloudflared.exe"), or "".
func processName(pid int) string {
	out, err := proc.Quiet("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/FO", "CSV", "/NH").Output()
	if err != nil {
		return ""
	}
	r := csv.NewReader(bytes.NewReader(out))
	r.FieldsPerRecord = -1
	for {
		rec, err := r.Read()
		if err != nil {
			return ""
		}
		if len(rec) >= 2 && rec[1] == strconv.Itoa(pid) {
			return rec[0]
		}
	}
}

// killGate ends a gate. Windows has no SIGTERM for it to catch; its job
// object then closes, which kills its cloudflared too.
func killGate(pid int) {
	_ = proc.Quiet("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid)).Run()
}

func killTunnel(pid int) {
	_ = proc.Quiet("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid)).Run()
}
