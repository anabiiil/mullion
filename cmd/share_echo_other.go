//go:build !windows

package cmd

import (
	"os"
	"os/exec"
)

// setEcho turns the terminal's echo of typed characters on or off.
func setEcho(on bool) {
	arg := "-echo"
	if on {
		arg = "echo"
	}
	c := exec.Command("stty", arg)
	c.Stdin = os.Stdin
	_ = c.Run()
}
