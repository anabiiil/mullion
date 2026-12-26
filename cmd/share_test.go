package cmd

import (
	"strings"
	"testing"
	"time"
)

func TestShareHelpStatesTheLimits(t *testing.T) {
	for _, want := range []string{"200 requests", "Server-Sent Events", "Cf-Connecting-Ip", "sessions still apply",
		"reachable", "through Cloudflare", "~/.cloudflared is never", "--accept-open-path-risk"} {
		if !strings.Contains(shareCmd.Long, want) {
			t.Errorf("share help lacks %q", want)
		}
	}
	for _, f := range []string{"for", "password", "open", "accept-open-path-risk", "no-qr"} {
		if shareCmd.Flags().Lookup(f) == nil {
			t.Errorf("no --%s flag", f)
		}
	}
	if !shareServeCmd.Hidden {
		t.Error("share-serve must be hidden")
	}
	names := map[string]bool{}
	for _, c := range shareCmd.Commands() {
		names[c.Name()] = true
	}
	for _, n := range []string{"list", "stop", "extend"} {
		if !names[n] {
			t.Errorf("no `share %s`", n)
		}
	}
}

func TestLeftOf(t *testing.T) {
	for _, c := range []struct {
		mins int
		want string
	}{{0, "less than a minute left"}, {42, "42m left"}, {60, "1h left"}, {95, "1h 35m left"}} {
		if got := leftOf(timeIn(c.mins)); got != c.want {
			t.Errorf("%d min: %q, want %q", c.mins, got, c.want)
		}
	}
}

func timeIn(mins int) time.Time {
	return time.Now().Add(time.Duration(mins)*time.Minute + 10*time.Second)
}
