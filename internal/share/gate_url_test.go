package share

import (
	"strings"
	"testing"
	"time"
)

func TestSetPublicURLAcceptsOnlyTunnelOrLoopback(t *testing.T) {
	u := newUpstream(t, nil)
	for in, want := range map[string]string{
		"https://abc.trycloudflare.com":  "https://abc.trycloudflare.com",
		"http://localhost:8123":          "http://localhost:8123",
		"http://127.0.0.1:8123":          "http://127.0.0.1:8123",
		"http://abc.trycloudflare.com":   "",
		"http://localhost":               "",
		"http://evil.com:80":             "",
		"https://user@abc.example":       "",
		"https://abc.example/path":       "",
		"https://ABC..example":           "",
		"javascript:alert(1)":            "",
		"https://abc.trycloudflare.com?": "",
	} {
		g, err := NewGate(Options{Site: "shop", SiteHost: "shop.test", Upstream: strings.TrimPrefix(u.URL, "http://"),
			Password: testPW, Expires: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		g.logf = func(string, ...any) {}
		g.SetPublicURL(in)
		if got := g.publicOriginStr(); got != want {
			t.Errorf("SetPublicURL(%q) → %q, want %q", in, got, want)
		}
	}
}
