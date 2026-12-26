//go:build sharelive && !windows

package share

// A manual check against the real Cloudflare (network, ~30 s):
//
//	SHARE_LIVE_HOME=/some/scratch/dir go test -tags sharelive -run Live -v ./internal/share/
//
// It downloads cloudflared into $SHARE_LIVE_HOME (never ~/.mullion),
// publishes a toy page behind the gate for at most 90 seconds and stops.

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"pm/internal/pmdir"
)

func TestLiveQuickTunnel(t *testing.T) {
	home := os.Getenv("SHARE_LIVE_HOME")
	if home == "" {
		t.Skip("SHARE_LIVE_HOME not set")
	}
	paths := pmdir.Paths{Home: home}
	var seenXFF string
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		seenXFF = r.Header.Get("X-Forwarded-For")
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<p>toy fixture</p><a href="https://toy.test/next">next</a>`)
	})
	o := Options{Site: "toy", SiteHost: "toy.test", Upstream: strings.TrimPrefix(u.URL, "http://"),
		Password: testPW, Expires: time.Now().Add(90 * time.Second), Open: []string{"/hook"}}
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- Serve(context.Background(), paths, o) }()
	var st State
	for deadline := time.Now().Add(80 * time.Second); ; time.Sleep(250 * time.Millisecond) {
		s, err := Load(paths, "toy")
		if err == nil && s.Status == StatusReady {
			st = s
			break
		}
		if err == nil && s.Status == StatusFailed || time.Now().After(deadline) {
			t.Fatalf("not ready: %+v %v", s, err)
		}
	}
	t.Logf("public URL %s after %s", st.URL, time.Since(start).Round(time.Millisecond))
	defer func() {
		Stop(paths, "toy")
		<-done
		if processAlive(st.TunnelPID) {
			t.Errorf("cloudflared %d still running", st.TunnelPID)
		}
	}()

	// A brand-new trycloudflare name is often cached as missing by the
	// system resolver: ask Cloudflare's resolver directly.
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "1.1.1.1:53")
	}}
	dialer := &net.Dialer{Resolver: resolver, Timeout: 10 * time.Second}
	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DialContext: dialer.DialContext}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var resp *http.Response
	var err error
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		resp, err = client.Get(st.URL + "/")
		if err == nil && resp.StatusCode != 530 && resp.StatusCode != 502 {
			break
		}
		if err == nil {
			resp.Body.Close()
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("GET / without password: %d, X-Robots-Tag %q, login page %v, names site %v",
		resp.StatusCode, resp.Header.Get("X-Robots-Tag"), strings.Contains(string(body), "Shared from Mullion"), strings.Contains(string(body), "toy"))
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", resp.StatusCode)
	}

	form := url.Values{"password": {testPW}, "next": {"/"}}
	req, _ := http.NewRequest("POST", st.URL+loginPath, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", st.URL)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var cookie string
	for _, c := range resp.Cookies() {
		if c.Name == cookieName {
			cookie = c.Name + "=" + c.Value
		}
	}
	t.Logf("login: %d, cookie set %v", resp.StatusCode, cookie != "")
	req, _ = http.NewRequest("GET", st.URL+"/", nil)
	req.Header.Set("Cookie", cookie)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("GET / with cookie: %d %q (X-Forwarded-For seen by site: %q, Cache-Control %q)",
		resp.StatusCode, body, seenXFF, resp.Header.Get("Cache-Control"))
	if !strings.Contains(string(body), st.URL+"/next") {
		t.Fatal("page not rewritten to the public URL")
	}
	t.Logf("total %s", time.Since(start).Round(time.Millisecond))
}
