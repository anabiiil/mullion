//go:build sharelive && !windows

package share

// A manual check against the real Cloudflare (network, about a minute):
//
//	SHARE_LIVE_HOME=/some/scratch/dir go test -tags sharelive -run Live -v ./internal/share/
//
// It downloads cloudflared into $SHARE_LIVE_HOME (never ~/.mullion) and
// runs Serve in a separate gate process for a toy page, for at most 100
// seconds. Through the public URL it checks the login page, a wrong
// password, the login, the rewritten page and an open path; then it
// SIGKILLs the gate and checks that cloudflared went with it.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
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
	var seenXFF, seenHook string
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hook" {
			seenHook = r.Method + " " + r.RequestURI
			io.WriteString(w, "hook ok")
			return
		}
		seenXFF = r.Header.Get("X-Forwarded-For")
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<p>toy fixture</p><a href="https://toy.test/next">next</a>`)
	})
	o := Options{Site: "toy", SiteHost: "toy.test", Upstream: strings.TrimPrefix(u.URL, "http://"),
		Password: testPW, Expires: time.Now().Add(100 * time.Second), Open: []string{"/hook"}}
	spec, _ := json.Marshal(map[string]any{"Home": home, "Opts": o})
	self, _ := os.Executable()
	gate := exec.Command(self, "-test.run=^$")
	gate.Env = append(os.Environ(), "SHARE_TEST_SERVE="+string(spec), "SHARE_TEST_REAL_DOH=1")
	start := time.Now()
	if err := gate.Start(); err != nil {
		t.Fatal(err)
	}
	defer gate.Process.Kill()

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
	t.Logf("ready after %s: %s (note %q, gate pid %d, cloudflared pid %d)",
		time.Since(start).Round(time.Millisecond), st.URL, st.Note, st.PID, st.TunnelPID)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Timeout: 15 * time.Second, Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(req *http.Request) (*http.Response, string) {
		t.Helper()
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", req.Method, req.URL, err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(b)
	}
	// First lookups go through the system resolver, as a browser's would.
	var resp *http.Response
	var body string
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(time.Second) {
		req, _ := http.NewRequest("GET", st.URL+"/orders?id=3", nil)
		r, err := client.Do(req)
		if err == nil {
			b, _ := io.ReadAll(r.Body)
			r.Body.Close()
			resp, body = r, string(b)
			if r.StatusCode != 530 && r.StatusCode != 502 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("public URL unreachable: %v %v", err, r)
		}
		t.Logf("not yet: %v", err)
	}
	t.Logf("GET /orders?id=3: %d, login page %v, names site %v, X-Robots-Tag %q, Referrer-Policy %q",
		resp.StatusCode, strings.Contains(body, "Shared from Mullion"), strings.Contains(body, "toy"),
		resp.Header.Get("X-Robots-Tag"), resp.Header.Get("Referrer-Policy"))
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", resp.StatusCode)
	}

	post := func(pw string) *http.Response {
		form := url.Values{"password": {pw}, "next": {"/orders?id=3"}}
		req, _ := http.NewRequest("POST", st.URL+loginPath, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", st.URL) // what the page's own form sends under Referrer-Policy same-origin
		req.Header.Set("Referer", st.URL+"/orders?id=3")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		r, _ := do(req)
		return r
	}
	if r := post("wrong-password"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", r.StatusCode)
	} else {
		t.Logf("wrong password: %d", r.StatusCode)
	}
	r := post(testPW)
	t.Logf("login: %d → %q, cookie kept %v", r.StatusCode, r.Header.Get("Location"), len(jar.Cookies(mustParse(st.URL))) > 0)
	req, _ := http.NewRequest("GET", st.URL+"/orders?id=3", nil)
	resp, body = do(req)
	t.Logf("GET page with cookie: %d %q (X-Forwarded-For at the gate's upstream: %q, Cache-Control %q, CDN %q)",
		resp.StatusCode, body, seenXFF, resp.Header.Get("Cache-Control"), resp.Header.Get("Cloudflare-CDN-Cache-Control"))
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, st.URL+"/next") {
		t.Fatal("page not served rewritten")
	}

	// The open path without any cookie.
	bare := &http.Client{Timeout: 15 * time.Second}
	req, _ = http.NewRequest("POST", st.URL+"/hook?x=1", strings.NewReader("{}"))
	hr, err := bare.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	hb, _ := io.ReadAll(hr.Body)
	hr.Body.Close()
	t.Logf("open path without login: %d %q (site saw %q)", hr.StatusCode, hb, seenHook)
	if hr.StatusCode != 200 || seenHook != "POST /hook?x=1" {
		t.Fatal("open path failed")
	}

	// Hard kill.
	gate.Process.Signal(syscall.SIGKILL)
	gate.Wait()
	killed := time.Now()
	for processAlive(st.TunnelPID) {
		if time.Since(killed) > 5*time.Second {
			syscall.Kill(st.TunnelPID, syscall.SIGKILL)
			t.Fatalf("cloudflared %d outlived its SIGKILLed gate", st.TunnelPID)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("gate SIGKILLed; cloudflared gone after %s", time.Since(killed).Round(time.Millisecond))
	t.Logf("Sweep: %v; total %s", Sweep(paths), time.Since(start).Round(time.Millisecond))
}

func mustParse(s string) *url.URL { u, _ := url.Parse(s); return u }
