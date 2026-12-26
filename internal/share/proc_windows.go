//go:build windows

package share

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"unsafe"

	"pm/internal/proc"
	"pm/internal/sysproc"
)

// portOwnerPID is the pid listening on a TCP port, or 0.
func portOwnerPID(port int) int {
	pid, _ := sysproc.PortOwner(port)
	return pid
}

func processAlive(pid int) bool {
	out, err := proc.Quiet("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/FO", "CSV", "/NH").Output()
	return err == nil && proc.TasklistHasPID(out, pid)
}

var queryFullProcessImageName = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")

// processName is the full executable path of pid, or its image name
// ("cloudflared.exe") when the path can't be read, or "".
func processName(pid int) string {
	const processQueryLimitedInformation = 0x1000
	if h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid)); err == nil {
		buf := make([]uint16, 1024)
		size := uint32(len(buf))
		r, _, _ := queryFullProcessImageName.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
		syscall.CloseHandle(h)
		if r != 0 {
			return syscall.UTF16ToString(buf[:size])
		}
	}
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

// stopSignals end a gate cleanly (Ctrl+C in a console; Windows has no
// SIGTERM to send it).
var stopSignals = []os.Signal{os.Interrupt}
