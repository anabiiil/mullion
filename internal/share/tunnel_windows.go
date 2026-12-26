//go:build windows

package share

import (
	"errors"
	"io"
	"os/exec"
	"syscall"
	"unsafe"

	"pm/internal/proc"
)

// UNTESTED on Windows (compile-checked and vetted only): cloudflared is
// put in a job object with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE. Only this
// process holds the job's handle, so when it exits in any way, killed
// included, Windows closes the handle and kills cloudflared.

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
)

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x2000
	processSetQuota                   = 0x0100
	processTerminate                  = 0x0001
)

type jobBasicLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount, WriteOperationCount, OtherOperationCount uint64
	ReadTransferCount, WriteTransferCount, OtherTransferCount    uint64
}

// jobExtendedLimit is JOBOBJECT_EXTENDED_LIMIT_INFORMATION (144 bytes on
// amd64).
type jobExtendedLimit struct {
	BasicLimitInformation jobBasicLimit
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// killOnCloseJob creates a job that kills its processes when its last
// handle closes.
func killOnCloseJob() (syscall.Handle, error) {
	h, _, err := procCreateJobObjectW.Call(0, 0)
	if h == 0 {
		return 0, err
	}
	var info jobExtendedLimit
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	r, _, err := procSetInformationJobObject.Call(h, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r == 0 {
		syscall.CloseHandle(syscall.Handle(h))
		return 0, err
	}
	return syscall.Handle(h), nil
}

func startTunnel(exe string, args, env []string, out io.Writer) (*tunnel, error) {
	job, err := killOnCloseJob()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	proc.HideConsole(cmd)
	cmd.Env = env
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		syscall.CloseHandle(job)
		return nil, err
	}
	ph, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(cmd.Process.Pid))
	if err == nil {
		r, _, aerr := procAssignProcessToJobObject.Call(uintptr(job), uintptr(ph))
		syscall.CloseHandle(ph)
		if r == 0 {
			err = aerr
			if err == nil {
				err = errors.New("AssignProcessToJobObject failed")
			}
		}
	}
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		syscall.CloseHandle(job)
		return nil, err
	}
	t := &tunnel{pid: cmd.Process.Pid, exited: make(chan struct{})}
	go func() {
		cmd.Wait()
		close(t.exited)
	}()
	t.kill = func() {
		procTerminateJobObject.Call(uintptr(job), 1)
		syscall.CloseHandle(job)
	}
	return t, nil
}
