//go:build windows

package cmd

import (
	"syscall"
	"unsafe"
)

var (
	shareKernel32       = syscall.NewLazyDLL("kernel32.dll")
	shareGetConsoleMode = shareKernel32.NewProc("GetConsoleMode")
	shareSetConsoleMode = shareKernel32.NewProc("SetConsoleMode")
)

const enableEchoInput = 0x0004

// setEcho turns the console's echo of typed characters on or off.
func setEcho(on bool) {
	h, err := syscall.GetStdHandle(syscall.STD_INPUT_HANDLE)
	if err != nil {
		return
	}
	var mode uint32
	if r, _, _ := shareGetConsoleMode.Call(uintptr(h), uintptr(unsafe.Pointer(&mode))); r == 0 {
		return
	}
	if on {
		mode |= enableEchoInput
	} else {
		mode &^= enableEchoInput
	}
	shareSetConsoleMode.Call(uintptr(h), uintptr(mode))
}
