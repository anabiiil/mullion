package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMain points HOME (and its Windows and XDG cousins) at a throwaway
// folder for the whole package, so no test can reach the real
// ~/.mullion, shell profiles or Caddy data even when it forgets its own
// sandbox. Tests that need a particular home still set their own.
func TestMain(m *testing.M) {
	shareHelperMain() // a stand-in share-serve child (share_test.go)
	home, err := os.MkdirTemp("", "mullion-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "homeguard:", err)
		os.Exit(2)
	}
	for _, k := range []string{"HOME", "USERPROFILE"} {
		os.Setenv(k, home)
	}
	os.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
