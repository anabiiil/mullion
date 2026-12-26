package ui

import (
	"context"
	"errors"
	"testing"

	"pm/internal/selfupdate"
	"pm/internal/testhome"
)

// TestMain runs this package's tests with a temporary home folder, so no
// test can reach the real shell profiles or ~/.mullion, and with the
// upgrade step replaced: no test may upgrade the installed Mullion.
func TestMain(m *testing.M) {
	upgradeRun = func(context.Context, selfupdate.Reporter) (selfupdate.Result, error) {
		return selfupdate.Result{}, errors.New("tests never upgrade Mullion")
	}
	testhome.Main(m)
}
