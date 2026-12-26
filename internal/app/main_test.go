package app

import (
	"testing"

	"pm/internal/testhome"
)

// TestMain runs this package's tests with a temporary home folder, so no
// test can reach the real shell profiles or ~/.mullion, and with Apply
// only saving (it edits the real hosts file and Caddy whatever HOME
// says).
func TestMain(m *testing.M) {
	ApplyDisabledForTests = true
	testhome.Main(m)
}
