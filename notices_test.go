package main

import (
	"os"
	"strings"
	"testing"
)

// TestThirdPartyNoticesCoverGoMod keeps THIRD_PARTY_NOTICES.md in step
// with go.mod: every required module, at its version, has its licence
// there (the binary carries their code).
func TestThirdPartyNoticesCoverGoMod(t *testing.T) {
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	notices, err := os.ReadFile("THIRD_PARTY_NOTICES.md")
	if err != nil {
		t.Fatal(err)
	}
	inRequire := false
	for _, line := range strings.Split(string(mod), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "require ("):
			inRequire = true
			continue
		case line == ")":
			inRequire = false
			continue
		case strings.HasPrefix(line, "require "):
			line = strings.TrimPrefix(line, "require ")
		case !inRequire:
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if !strings.Contains(string(notices), "## "+f[0]+" "+f[1]) {
			t.Errorf("THIRD_PARTY_NOTICES.md lacks %s %s", f[0], f[1])
		}
	}
}
