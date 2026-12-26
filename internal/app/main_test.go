package app

import (
	"testing"

	"pm/internal/testhome"
)

// TestMain runs this package's tests with a temporary home folder, so no
// test can reach the real shell profiles or ~/.mullion.
func TestMain(m *testing.M) {
	shareHelperMain() // a stand-in share-serve child (share_test.go)
	testhome.Main(m)
}
