//go:build !windows

package share

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"context"

	"pm/internal/pmdir"
)

// TestMain doubles as the fake cloudflared (when run under that name)
// and as a gate process for the hard-kill test.
func TestMain(m *testing.M) {
	if baseName(os.Args[0]) == "cloudflared" {
		fakeCloudflared()
		return
	}
	// No test may reach the real DNS-over-HTTPS resolver: a fake that
	// knows every name.
	doh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"Status":0,"Answer":[{"name":%q,"type":1,"data":"104.16.0.1"}]}`, r.URL.Query().Get("name"))
	}))
	dohURL, dohURL2, dohDelay = doh.URL, "", 0
	// The fake cloudflared is steered through these.
	extraEnvKeys = []string{"FAKE_CF_RECORD", "FAKE_CF_MODE"}
	if spec := os.Getenv("SHARE_TEST_SERVE"); spec != "" {
		var s struct {
			Home string
			Opts Options
		}
		json.Unmarshal([]byte(spec), &s)
		if os.Getenv("SHARE_TEST_REAL_DOH") != "" {
			dohURL, dohURL2, dohDelay = realDoH, realDoH2, time.Second
		}
		err := Serve(context.Background(), pmdir.Paths{Home: s.Home}, s.Opts)
		fmt.Fprintln(os.Stderr, "serve:", err)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeCloudflared answers the metrics endpoints the way cloudflared
// 2026.12.2 does and records how it was started.
func fakeCloudflared() {
	if addr := os.Getenv("FAKE_METRICS_ONLY"); addr != "" {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			os.Exit(5)
		}
		http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/quicktunnel" {
				io.WriteString(w, `{"hostname":"impostor.trycloudflare.com"}`)
			}
		}))
		return
	}
	var metrics, origin string
	for i, a := range os.Args {
		if i+1 < len(os.Args) {
			switch a {
			case "--metrics":
				metrics = os.Args[i+1]
			case "--url":
				origin = os.Args[i+1]
			}
		}
	}
	if rec := os.Getenv("FAKE_CF_RECORD"); rec != "" {
		b, _ := json.Marshal(map[string]any{"args": os.Args[1:], "env": os.Environ(), "pid": os.Getpid()})
		os.WriteFile(rec, b, 0o600)
	}
	host := "fake-tunnel.trycloudflare.com"
	switch os.Getenv("FAKE_CF_MODE") {
	case "exit":
		fmt.Fprintln(os.Stderr, "fake cloudflared: failed to connect")
		os.Exit(3)
	case "badhost":
		host = "evil.example.com"
	}
	_ = origin
	if os.Getenv("FAKE_CF_MODE") == "impostor" {
		// Another process answers on the metrics port, as a local user
		// who grabbed it first would.
		self, _ := os.Executable()
		c := exec.Command(self)
		c.Env = append(os.Environ(), "FAKE_METRICS_ONLY="+metrics)
		c.Start()
		select {}
	}
	l, err := net.Listen("tcp", metrics)
	if err != nil {
		os.Exit(4)
	}
	http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/quicktunnel":
			fmt.Fprintf(w, `{"hostname":%q}`, host)
		case "/ready":
			w.WriteHeader(200)
		default:
			w.WriteHeader(404)
		}
	}))
}

// installFake puts the test binary at Mullion's cloudflared path.
func installFake(t *testing.T, paths pmdir.Paths) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(paths.CloudflaredDir(), 0o755)
	if err := os.WriteFile(cloudflaredPath(paths, "darwin"), b, 0o755); err != nil {
		t.Fatal(err)
	}
}

type record struct {
	Args []string
	Env  []string
	PID  int
}

func readRecord(t *testing.T, path string) record {
	t.Helper()
	var r record
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &r) == nil {
			return r
		}
	}
	t.Fatal("fake cloudflared never started")
	return r
}

func waitState(t *testing.T, paths pmdir.Paths, site string, ok func(State) bool) State {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if st, err := Load(paths, site); err == nil && ok(st) {
			return st
		}
	}
	st, err := Load(paths, site)
	t.Fatalf("state never reached the wanted shape: %+v %v", st, err)
	return st
}

func waitGoneT(t *testing.T, pid int, what string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if !processAlive(pid) {
			return
		}
		// A zombie child of ours counts as gone.
		var ws syscall.WaitStatus
		if p, _ := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil); p == pid {
			return
		}
	}
	syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("%s (pid %d) still running", what, pid)
}

func shortTick(t *testing.T) {
	old := tick
	tick = 50 * time.Millisecond
	t.Cleanup(func() { tick = old })
}

func gateGet(t *testing.T, st State, path, cookie string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(st.GatePort)+path, nil)
	req.Host = "fake-tunnel.trycloudflare.com"
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func gateLogin(t *testing.T, st State) string {
	t.Helper()
	form := url.Values{"password": {testPW}, "next": {"/"}}
	req, _ := http.NewRequest("POST", "http://127.0.0.1:"+strconv.Itoa(st.GatePort)+loginPath, strings.NewReader(form.Encode()))
	req.Host = "fake-tunnel.trycloudflare.com"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://fake-tunnel.trycloudflare.com")
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, ck := range resp.Cookies() {
		if ck.Name == cookieName {
			return ck.Name + "=" + ck.Value
		}
	}
	t.Fatalf("login: %d", resp.StatusCode)
	return ""
}

func serveOpts(u *upstream, d time.Duration) Options {
	return Options{Site: "shop", SiteHost: "shop.test", Upstream: strings.TrimPrefix(u.URL, "http://"),
		Password: testPW, Expires: time.Now().Add(d), Open: []string{"/hook"}}
}

func TestServeWholeLife(t *testing.T) {
	shortTick(t)
	paths := testPaths(t)
	installFake(t, paths)
	rec := filepath.Join(t.TempDir(), "rec.json")
	t.Setenv("FAKE_CF_RECORD", rec)
	t.Setenv("TUNNEL_TOKEN", "users-token")
	t.Setenv("tunnel_hostname", "users.example.com")
	u := newUpstream(t, nil)

	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), paths, serveOpts(u, time.Hour)) }()
	st := waitState(t, paths, "shop", func(s State) bool { return s.Status == StatusReady })
	// Shorten the share now that it is up (startup time doesn't count).
	if err := Extend(paths, "shop", time.Now().Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if st.URL != "https://fake-tunnel.trycloudflare.com" || st.PID != os.Getpid() || st.TunnelPID == 0 || st.Password != testPW {
		t.Fatalf("state %+v", st)
	}
	if fi, _ := os.Stat(statePath(paths, "shop")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode %v", fi.Mode().Perm())
	}

	r := readRecord(t, rec)
	if r.PID != st.TunnelPID || !tunnelAlive(paths, st.TunnelPID) {
		t.Fatalf("recorded tunnel pid %d, cloudflared ran as %d (%q)", st.TunnelPID, r.PID, processName(st.TunnelPID))
	}
	args := strings.Join(r.Args, " ")
	for _, want := range []string{"tunnel ", "--no-autoupdate", "--metrics 127.0.0.1:", "--url http://127.0.0.1:" + strconv.Itoa(st.GatePort)} {
		if !strings.Contains(args, want) {
			t.Errorf("cloudflared args %q lack %q", args, want)
		}
	}
	conf := ""
	for i, a := range r.Args {
		if a == "--config" && i+1 < len(r.Args) {
			conf = r.Args[i+1]
		}
	}
	if fi, err := os.Stat(conf); err != nil || fi.Size() != 0 || !strings.HasPrefix(conf, paths.CloudflaredDir()) {
		t.Errorf("--config %q is not Mullion's empty file (%v)", conf, err)
	}
	for _, kv := range r.Env {
		if strings.HasPrefix(strings.ToUpper(kv), "TUNNEL_") {
			t.Errorf("cloudflared got the user's %s", kv)
		}
		if strings.HasPrefix(kv, "HOME=") && kv != "HOME="+filepath.Join(paths.CloudflaredDir(), "home") {
			t.Errorf("cloudflared HOME %s: it could read ~/.cloudflared", kv)
		}
	}

	// The gate works end to end.
	resp := gateGet(t, st, "/", "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no password: %d", resp.StatusCode)
	}
	c := gateLogin(t, st)
	resp = gateGet(t, st, "/", c)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != `<a href="https://fake-tunnel.trycloudflare.com/next">next</a>` {
		t.Fatalf("page %q", body)
	}

	// Extend past the shortened end: still serving after it.
	if err := Extend(paths, "shop", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3500 * time.Millisecond)
	resp = gateGet(t, st, "/", c)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("after extending: %d", resp.StatusCode)
	}

	// Stop: Serve returns, the tunnel and the state file go.
	if err := Stop(paths, "shop"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept running after Stop")
	}
	waitGoneT(t, st.TunnelPID, "cloudflared")
	if _, err := Load(paths, "shop"); !os.IsNotExist(err) {
		t.Fatal("state left after Stop")
	}
	if _, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(st.GatePort), time.Second); err == nil {
		t.Fatal("gate still listening")
	}
}

func TestServeEndsOnExpiry(t *testing.T) {
	shortTick(t)
	paths := testPaths(t)
	installFake(t, paths)
	u := newUpstream(t, nil)
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), paths, serveOpts(u, time.Hour)) }()
	st := waitState(t, paths, "shop", func(s State) bool { return s.Status == StatusReady })
	if err := Extend(paths, "shop", time.Now().Add(300*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve outlived the share")
	}
	waitGoneT(t, st.TunnelPID, "cloudflared")
	if _, err := Load(paths, "shop"); !os.IsNotExist(err) {
		t.Fatal("state left after expiry")
	}
}

func TestServeStartupFailures(t *testing.T) {
	for _, mode := range []string{"exit", "badhost", "impostor"} {
		t.Run(mode, func(t *testing.T) {
			shortTick(t)
			paths := testPaths(t)
			installFake(t, paths)
			rec := filepath.Join(t.TempDir(), "rec.json")
			t.Setenv("FAKE_CF_RECORD", rec)
			t.Setenv("FAKE_CF_MODE", mode)
			old := startTimeout
			startTimeout = 3 * time.Second
			defer func() { startTimeout = old }()
			u := newUpstream(t, nil)
			err := Serve(context.Background(), paths, serveOpts(u, time.Hour))
			if err == nil {
				t.Fatal("Serve succeeded")
			}
			st, lerr := Load(paths, "shop")
			if lerr != nil || st.Status != StatusFailed || st.Error == "" || st.Password != "" {
				t.Fatalf("failed state %+v %v", st, lerr)
			}
			if r := readRecord(t, rec); r.PID > 0 {
				waitGoneT(t, r.PID, "cloudflared")
			}
			// The failed state is swept once its gate (this test) is
			// no longer the owner; here the pid is ours, so remove it.
			os.Remove(statePath(paths, "shop"))
		})
	}
}

func TestServeRefusesSecondShareOfASite(t *testing.T) {
	paths := testPaths(t)
	u := newUpstream(t, nil)
	save(paths, State{Site: "shop", PID: os.Getpid(), Expires: time.Now().Add(time.Hour), Status: StatusReady})
	if err := Serve(context.Background(), paths, serveOpts(u, time.Hour)); err == nil || !strings.Contains(err.Error(), "already shared") {
		t.Fatalf("got %v", err)
	}
	if st, _ := Load(paths, "shop"); st.PID != os.Getpid() {
		t.Fatal("the running share's state was replaced")
	}
}

// The gate process is SIGKILLed: its cloudflared must not keep pointing
// the internet at a port another program may open next.
func TestHardKilledGateTakesItsTunnel(t *testing.T) {
	paths := testPaths(t)
	installFake(t, paths)
	u := newUpstream(t, nil)
	spec, _ := json.Marshal(map[string]any{"Home": paths.Home, "Opts": serveOpts(u, time.Hour)})
	self, _ := os.Executable()
	cmd := exec.Command(self, "-test.run=^$")
	cmd.Env = append(os.Environ(), "SHARE_TEST_SERVE="+string(spec))
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	st := waitState(t, paths, "shop", func(s State) bool { return s.Status == StatusReady })
	if st.PID != cmd.Process.Pid || !tunnelAlive(paths, st.TunnelPID) {
		t.Fatalf("state %+v", st)
	}
	cmd.Process.Signal(syscall.SIGKILL)
	cmd.Wait()
	waitGoneT(t, st.TunnelPID, "cloudflared after its gate was SIGKILLed")
	if swept := Sweep(paths); len(swept) != 1 || swept[0] != "shop" {
		t.Fatalf("Sweep: %v", swept)
	}
	if _, err := Load(paths, "shop"); !os.IsNotExist(err) {
		t.Fatal("state left after sweep")
	}
}

// Without the watchdog (it was killed too), Sweep still finds and kills
// the orphan.
func TestSweepKillsOrphanTunnel(t *testing.T) {
	paths := testPaths(t)
	installFake(t, paths)
	orphan := exec.Command(cloudflaredPath(paths, "darwin"), "tunnel", "--metrics", "127.0.0.1:0")
	orphan.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := orphan.Start(); err != nil {
		t.Fatal(err)
	}
	defer orphan.Process.Kill()
	go orphan.Wait()
	for deadline := time.Now().Add(3 * time.Second); !tunnelAlive(paths, orphan.Process.Pid) && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	save(paths, State{Site: "shop", PID: 999999, TunnelPID: orphan.Process.Pid, Expires: time.Now().Add(time.Hour)})
	if swept := Sweep(paths); len(swept) != 1 {
		t.Fatalf("Sweep: %v", swept)
	}
	waitGoneT(t, orphan.Process.Pid, "orphan cloudflared")
}

func TestServeWaitsForPublicDNS(t *testing.T) {
	shortTick(t)
	paths := testPaths(t)
	installFake(t, paths)
	var asked int32
	doh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/dns-json" || r.URL.Query().Get("name") != "fake-tunnel.trycloudflare.com" || r.URL.Query().Get("type") != "A" {
			t.Errorf("DoH query %v %v", r.URL, r.Header)
		}
		if atomic.AddInt32(&asked, 1) < 4 {
			io.WriteString(w, `{"Status":3}`) // NXDOMAIN, not yet
			return
		}
		io.WriteString(w, `{"Status":0,"Answer":[{"type":1,"data":"104.16.0.1"}]}`)
	}))
	defer doh.Close()
	defer func(u string, d time.Duration) { dohURL, dohPoll = u, d }(dohURL, dohPoll)
	dohURL, dohPoll = doh.URL, 20*time.Millisecond
	u := newUpstream(t, nil)
	stopAfter(t, paths, serveOpts(u, time.Hour))
	st := waitState(t, paths, "shop", func(s State) bool { return s.Status == StatusReady })
	if n := atomic.LoadInt32(&asked); n < 4 {
		t.Fatalf("ready after %d DNS answers; the name didn't resolve yet", n)
	}
	if st.Note != "" {
		t.Fatalf("note %q", st.Note)
	}
}

func TestServeReadyWithNoteWhenDoHIsBlocked(t *testing.T) {
	shortTick(t)
	paths := testPaths(t)
	installFake(t, paths)
	defer func(u string, w, p time.Duration) { dohURL, dohWait, dohPoll = u, w, p }(dohURL, dohWait, dohPoll)
	dohURL, dohWait, dohPoll = "http://127.0.0.1:1/dns-query", 300*time.Millisecond, 20*time.Millisecond
	u := newUpstream(t, nil)
	stopAfter(t, paths, serveOpts(u, time.Hour))
	st := waitState(t, paths, "shop", func(s State) bool { return s.Status == StatusReady })
	if st.Note == "" {
		t.Fatal("ready without DNS confirmation but no note")
	}
}

func TestCloudflaredGetsAMinimalEnvironment(t *testing.T) {
	shortTick(t)
	paths := testPaths(t)
	installFake(t, paths)
	rec := filepath.Join(t.TempDir(), "rec.json")
	t.Setenv("FAKE_CF_RECORD", rec)
	t.Setenv("SOME_APP_SECRET", "hunter2-hunter2")
	t.Setenv("PASSWORD_ECHO", testPW)
	u := newUpstream(t, nil)
	stopAfter(t, paths, serveOpts(u, time.Hour))
	waitState(t, paths, "shop", func(s State) bool { return s.Status == StatusReady })
	for _, kv := range readRecord(t, rec).Env {
		if strings.Contains(kv, testPW) || strings.Contains(kv, "hunter2") {
			t.Errorf("cloudflared's environment has %q", kv)
		}
	}
}

// A tunnel that dies after the share was up leaves the reason behind.
func TestServeRecordsWhyALiveShareEnded(t *testing.T) {
	shortTick(t)
	paths := testPaths(t)
	installFake(t, paths)
	u := newUpstream(t, nil)
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), paths, serveOpts(u, time.Hour)) }()
	st := waitState(t, paths, "shop", func(s State) bool { return s.Status == StatusReady })
	syscall.Kill(st.TunnelPID, syscall.SIGKILL)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Serve returned no error when the tunnel died")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve didn't notice the tunnel dying")
	}
	got, err := Load(paths, "shop")
	if err != nil || got.Status != StatusFailed || got.Error == "" || got.Password != "" {
		t.Fatalf("state after the tunnel died: %+v %v", got, err)
	}
	os.Remove(statePath(paths, "shop"))
}

func TestLogIsCapped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	f, _ := os.Create(path)
	w := newCappedLog(f, 100)
	for i := 0; i < 50; i++ {
		fmt.Fprintf(w, "line %d of some length\n", i)
	}
	f.Close()
	if fi, _ := os.Stat(path); fi.Size() > 200 {
		t.Fatalf("log grew to %d bytes", fi.Size())
	}
}

// stopAfter runs Serve and, when the test ends, stops the share and
// waits for Serve to return (before the next test changes tick).
func stopAfter(t *testing.T, paths pmdir.Paths, o Options) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), paths, o) }()
	t.Cleanup(func() {
		Stop(paths, o.Site)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Serve kept running after Stop")
		}
	})
}
