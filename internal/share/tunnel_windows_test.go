//go:build windows

package share

import (
	"testing"
	"unsafe"
)

func TestJobLimitLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 && unsafe.Sizeof(jobExtendedLimit{}) != 144 {
		t.Fatalf("JOBOBJECT_EXTENDED_LIMIT_INFORMATION is %d bytes, want 144", unsafe.Sizeof(jobExtendedLimit{}))
	}
}
