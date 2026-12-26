package cmd

import (
	"testing"

	"pm/internal/app"
	"pm/internal/testhome"
)

// TestMain runs this package's tests with a temporary home folder, so no
// test can reach the real shell profiles or ~/.mullion, and with Apply
// only saving (it edits the real hosts file and Caddy whatever HOME
// says).
func TestMain(m *testing.M) {
	app.ApplyDisabledForTests = true
	testhome.Main(m)
}
