package share

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// With HideDotFiles (every site Caddy serves from disk), a path with a
// segment that starts with a dot is answered 404 by the gate itself,
// logged in or not, open path or not, however it is spelled; only
// /.well-known/ passes.
func TestGateHidesDotFiles(t *testing.T) {
	u := newUpstream(t, nil)
	g := newTestGate(t, u, func(o *Options) { o.HideDotFiles = true; o.Open = []string{"/hooks/*"} })
	cookie := login(t, g)
	before := u.count()
	for _, p := range []string{
		"/.env", "/.env.local", "/.git/config", "/sub/.git/HEAD", "/%2eenv", "/%2Egit/config",
		"/a/%2e%2e/.env", "/hooks/.env", "/a\\.git\\config", "/.well-known/../.env", "/x/.well-known/acme",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.RawPath, r.RequestURI = "", p
		if pu, err := r.URL.Parse(p); err == nil {
			r.URL = pu
		}
		r.Header.Set("Cookie", cookie)
		if w := serve(g, r); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, w.Code)
		}
	}
	if u.count() != before {
		t.Fatalf("%d dot-file requests reached the site", u.count()-before)
	}
	for _, p := range []string{"/.well-known/acme-challenge/x", "/page.v2/x", "/a..b"} {
		if w := get(g, p, cookie); w.Code != http.StatusOK {
			t.Errorf("%s: %d, want 200", p, w.Code)
		}
	}
	// Off (a dev server's site: Vite serves /node_modules/.vite/…).
	g2 := newTestGate(t, u, nil)
	if w := get(g2, "/node_modules/.vite/deps/x.js", login(t, g2)); w.Code != http.StatusOK {
		t.Fatalf("dot files hidden without HideDotFiles: %d", w.Code)
	}
}

// A failed share's file stays a while after its gate is gone (the
// password is cleared already), so whoever looks next learns why; Sweep
// removes it later. A dead share that didn't fail goes at once.
func TestSweepKeepsAFailureForAWhile(t *testing.T) {
	paths := testPaths(t)
	defer fakeProcs(t, map[int]string{})()
	future := time.Now().Add(time.Hour)
	save(paths, State{Site: "failed", PID: 300, Status: StatusFailed, Error: "cloudflared exited", Expires: future})
	save(paths, State{Site: "dead", PID: 301, Status: StatusReady, Password: "x-secret-x", Expires: future})
	Sweep(paths)
	if _, err := Load(paths, "dead"); !os.IsNotExist(err) {
		t.Fatal("a dead share's state (with its password) survived the sweep")
	}
	if st, err := Load(paths, "failed"); err != nil || st.Error == "" {
		t.Fatalf("the failure was swept at once: %v", err)
	}
	old := time.Now().Add(-failedKeep - time.Minute)
	os.Chtimes(statePath(paths, "failed"), old, old)
	Sweep(paths)
	if _, err := Load(paths, "failed"); !os.IsNotExist(err) {
		t.Fatal("an old failure was kept")
	}
}

// DNS is asked of two resolvers at once each round, and the first
// positive answer wins: one resolver remembering an early miss (or
// hanging) doesn't hold the share back.
func TestDNSAsksTwoResolversAndTakesTheFirstAnswer(t *testing.T) {
	miss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"Status":3}`)
	}))
	defer miss.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		io.WriteString(w, `{"Status":3}`)
	}))
	defer slow.Close()
	hit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"Status":0,"Answer":[{"type":1,"data":"104.16.0.1"}]}`)
	}))
	defer hit.Close()
	defer func(a, b string, w, p, d time.Duration) { dohURL, dohURL2, dohWait, dohPoll, dohDelay = a, b, w, p, d }(dohURL, dohURL2, dohWait, dohPoll, dohDelay)
	dohWait, dohPoll, dohDelay = 5*time.Second, 20*time.Millisecond, 0
	none := func() error { return nil }
	for _, c := range []struct{ a, b string }{{miss.URL, hit.URL}, {hit.URL, miss.URL}, {slow.URL, hit.URL}} {
		dohURL, dohURL2 = c.a, c.b
		start := time.Now()
		ok, err := waitDNS(context.Background(), "x-y.trycloudflare.com", none)
		if !ok || err != nil || time.Since(start) > time.Second {
			t.Fatalf("%v: ok=%v err=%v after %s", c, ok, err, time.Since(start))
		}
	}
	// The first question waits dohDelay after the tunnel is ready.
	dohURL, dohURL2, dohDelay = hit.URL, "", 300*time.Millisecond
	start := time.Now()
	if ok, _ := waitDNS(context.Background(), "x-y.trycloudflare.com", none); !ok || time.Since(start) < 300*time.Millisecond {
		t.Fatalf("asked before the delay (%s)", time.Since(start))
	}
}
