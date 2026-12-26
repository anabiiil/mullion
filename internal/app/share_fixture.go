//go:build sharefixture

package app

// Built only with -tags sharefixture, for the live check: the share's
// upstream becomes a throwaway local server named by
// MULLION_SHARE_FIXTURE_UPSTREAM (still loopback only: the gate refuses
// anything else), and nothing brings Caddy up. Release builds never
// contain this file.

import (
	"os"

	"pm/internal/config"
)

func init() {
	up := os.Getenv("MULLION_SHARE_FIXTURE_UPSTREAM")
	if up == "" {
		return
	}
	shareUpstream = func(bool) string { return up }
	shareEnsureServing = func(*App, config.Site) error { return nil }
}
