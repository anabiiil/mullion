package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"pm/internal/config"
	"pm/internal/share"
)

// shareSandbox is an App over a temp HOME with one plain PHP site "shop"
// and every outside step of a share faked: nothing starts Caddy, nothing
// downloads cloudflared, and no share-serve is spawned unless a test
// installs its own spawner.
func shareSandbox(t *testing.T) (*App, *fakeShares) {
	t.Helper()
	a := sandboxApp(t)
	proj := filepath.Join(t.TempDir(), "shop")
	os.MkdirAll(filepath.Join(proj, "public"), 0o755)
	os.WriteFile(filepath.Join(proj, "public", "index.php"), []byte("<?php echo 1;"), 0o644)
	a.State.Sites = []config.Site{{Name: "shop", Path: proj}}
	a.State.Config.TLD = "test"
	f := &fakeShares{t: t, a: a}
	oe, oc, os_, op := shareEnsureServing, shareEnsureCloudflared, spawnShareServe, sharePoll
	shareEnsureServing = func(*App, config.Site) error { f.served.Add(1); return nil }
	shareEnsureCloudflared = func(context.Context, *App, func(string)) error { f.cloudflared.Add(1); return nil }
	spawnShareServe = f.spawn
	sharePoll = 5 * time.Millisecond
	ot := shareStartTimeout
	shareStartTimeout = 5 * time.Second
	t.Cleanup(func() {
		shareEnsureServing, shareEnsureCloudflared, spawnShareServe, sharePoll, shareStartTimeout = oe, oc, os_, op, ot
	})
	return a, f
}

// fakeShares stands in for the share-serve child: it records what it was
// given and acts out a result through the state file, as Serve would.
type fakeShares struct {
	t           *testing.T
	a           *App
	served      atomic.Int32
	cloudflared atomic.Int32
	spawned     atomic.Int32
	payload     sharePayload
	act         func(f *fakeShares, pid int) // what the "child" does
	killed      atomic.Int32
	gatePort    int
}

func (f *fakeShares) spawn(a *App, site string, payload []byte) (*shareChild, error) {
	f.spawned.Add(1)
	if err := json.Unmarshal(payload, &f.payload); err != nil {
		f.t.Fatalf("payload is not JSON: %v", err)
	}
	// This test process plays the gate: the share package then sees a
	// live share (its pid runs and its gate port listens).
	pid := os.Getpid()
	if f.gatePort == 0 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			f.t.Fatal(err)
		}
		f.t.Cleanup(func() { l.Close() })
		f.gatePort = l.Addr().(*net.TCPAddr).Port
	}
	exited := make(chan struct{})
	ch := &shareChild{pid: pid, exited: exited, kill: func() { f.killed.Add(1) }}
	if f.act != nil {
		go func() {
			f.act(f, pid)
		}()
	}
	return ch, nil
}

// writeState writes a share's state file as the gate would.
func writeState(t *testing.T, a *App, st share.State) {
	t.Helper()
	dir := a.Paths.SharesDir()
	os.MkdirAll(dir, 0o700)
	data, _ := json.Marshal(st)
	if err := os.WriteFile(filepath.Join(dir, st.Site+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// liveState is a share whose gate looks alive to the share package: the
// pid is this test process and its gate port is really listening.
func liveState(t *testing.T, a *App, site string, until time.Time) share.State {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	st := share.State{Site: site, SiteHost: site + ".test", URL: "https://a-b.trycloudflare.com", Password: "secret-pass",
		Expires: until.Round(0), Started: time.Now().Round(0), PID: os.Getpid(), GatePort: l.Addr().(*net.TCPAddr).Port, Status: share.StatusReady}
	writeState(t, a, st)
	return st
}

func TestGeneratedSharePassword(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		p := GenerateSharePassword()
		if utf8.RuneCountInString(strings.ReplaceAll(p, "-", "")) < 16 {
			t.Fatalf("%q has fewer than 16 random characters", p)
		}
		if strings.ContainsAny(p, "0O1lIo") {
			t.Fatalf("%q has an ambiguous character", p)
		}
		for _, r := range strings.ReplaceAll(p, "-", "") {
			if !strings.ContainsRune(sharePasswordAlphabet, r) {
				t.Fatalf("%q has %q outside the alphabet", p, r)
			}
		}
		if seen[p] {
			t.Fatalf("%q generated twice", p)
		}
		seen[p] = true
	}
}

func TestStartShareRefusesToolSitesBeforeAnything(t *testing.T) {
	a, f := shareSandbox(t)
	inHome := filepath.Join(a.Paths.Home, "something")
	os.MkdirAll(inHome, 0o755)
	a.State.Sites = append(a.State.Sites,
		config.Site{Name: "phpmyadmin", Path: t.TempDir()},
		config.Site{Name: "renamed-tool", Path: inHome}, // a tool under another name
		config.Site{Name: "redis", Path: t.TempDir()},
	)
	for _, name := range []string{"phpmyadmin", "renamed-tool", "redis"} {
		_, err := a.StartShare(context.Background(), ShareInput{Site: name, Duration: time.Hour})
		if !errors.Is(err, ErrToolSite) {
			t.Fatalf("%s: err = %v, want ErrToolSite", name, err)
		}
	}
	if f.served.Load()+f.cloudflared.Load()+f.spawned.Load() != 0 {
		t.Fatalf("a refused share started something: serve %d, cloudflared %d, spawn %d", f.served.Load(), f.cloudflared.Load(), f.spawned.Load())
	}
	// A link to Mullion's home is still Mullion's home.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(inHome, link); err == nil {
		a.State.Sites = append(a.State.Sites, config.Site{Name: "linked", Path: link})
		if _, err := a.StartShare(context.Background(), ShareInput{Site: "linked", Duration: time.Hour}); !errors.Is(err, ErrToolSite) {
			t.Fatalf("symlinked tool folder: err = %v", err)
		}
	}
	if !a.IsToolSite("phpmyadmin") || a.IsToolSite("shop") {
		t.Fatal("IsToolSite")
	}
}

func TestStartShareValidatesInput(t *testing.T) {
	a, f := shareSandbox(t)
	cases := []struct {
		name string
		in   ShareInput
		want string
	}{
		{"short password", ShareInput{Site: "shop", Duration: time.Hour, Password: "short12"}, "at least 8"},
		{"control char", ShareInput{Site: "shop", Duration: time.Hour, Password: "abc\ndefghij"}, "control"},
		{"no duration", ShareInput{Site: "shop"}, "at least"},
		{"too long", ShareInput{Site: "shop", Duration: 25 * time.Hour}, "at most"},
		{"open everything", ShareInput{Site: "shop", Duration: time.Hour, Open: []string{"/*"}}, "/*"},
		{"unknown site", ShareInput{Site: "nope", Duration: time.Hour}, "no site"},
	}
	for _, c := range cases {
		_, err := a.StartShare(context.Background(), c.in)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want it to mention %q", c.name, err, c.want)
		}
	}
	if f.spawned.Load() != 0 {
		t.Fatal("an invalid share was spawned")
	}
}

func TestStartShareOpenPathsOnQueryRoutedSitesNeedConfirmation(t *testing.T) {
	a, f := shareSandbox(t)
	os.MkdirAll(filepath.Join(a.State.Sites[0].Path, "wp-content"), 0o755) // WordPress
	f.act = func(f *fakeShares, pid int) {
		writeState(f.t, f.a, share.State{Site: "shop", URL: "https://x-y.trycloudflare.com", PID: pid, GatePort: f.gatePort, Status: share.StatusReady, Expires: time.Now().Add(time.Hour)})
	}
	_, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour, Open: []string{"/wp-json/hook"}})
	var risk *OpenPathRiskError
	if !errors.As(err, &risk) || !strings.Contains(risk.Reason, "WordPress") {
		t.Fatalf("err = %v, want an OpenPathRiskError about WordPress", err)
	}
	if f.spawned.Load() != 0 {
		t.Fatal("spawned before the risk was accepted")
	}
	// No open paths: no question.
	if _, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour}); err != nil {
		t.Fatal(err)
	}
	a.StopShare("shop")
	if _, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour, Open: []string{"/wp-json/hook"}, AcceptOpenPathRisk: true}); err != nil {
		t.Fatalf("accepted risk: %v", err)
	}
}

func TestStartSharePassesOptionsOnStdinAndWaitsForReady(t *testing.T) {
	a, f := shareSandbox(t)
	f.act = func(f *fakeShares, pid int) {
		// A stale failed file from an earlier share must not be taken
		// for this one's answer.
		writeState(f.t, f.a, share.State{Site: "shop", PID: 12345, Status: share.StatusFailed, Error: "old failure"})
		time.Sleep(30 * time.Millisecond)
		writeState(f.t, f.a, share.State{Site: "shop", PID: pid, Status: share.StatusStarting})
		time.Sleep(30 * time.Millisecond)
		writeState(f.t, f.a, share.State{Site: "shop", SiteHost: "shop.test", URL: "https://x-y.trycloudflare.com", Password: f.payload.Password,
			PID: pid, GatePort: f.gatePort, Status: share.StatusReady, Note: "may take a few seconds", Expires: f.payload.Expires, Started: time.Now()})
	}
	var steps []string
	a.Progress = func(s string) { steps = append(steps, s) }
	v, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: 30 * time.Minute, Open: []string{" /stripe/webhook ", ""}})
	if err != nil {
		t.Fatal(err)
	}
	if v.URL != "https://x-y.trycloudflare.com" || v.Status != share.StatusReady || v.Note == "" || v.Host != "shop.test" {
		t.Fatalf("view = %+v", v)
	}
	if v.Password == "" || v.Password != f.payload.Password {
		t.Fatalf("view password %q, payload %q", v.Password, f.payload.Password)
	}
	p := f.payload
	if p.Site != "shop" || len(p.Open) != 1 || p.Open[0] != "/stripe/webhook" {
		t.Fatalf("payload = %+v", p)
	}
	if d := time.Until(p.Expires); d < 29*time.Minute || d > 31*time.Minute {
		t.Fatalf("expires in %s", d)
	}
	if f.served.Load() != 1 || f.cloudflared.Load() != 1 {
		t.Fatalf("serve %d cloudflared %d", f.served.Load(), f.cloudflared.Load())
	}
	if len(steps) == 0 {
		t.Fatal("no progress reported")
	}
	// Shares() lists it without the password; ShareOf has it.
	list := a.Shares()
	if len(list) != 1 || list[0].Password != "" || list[0].URL == "" {
		t.Fatalf("Shares() = %+v", list)
	}
	if one, ok := a.ShareOf("shop"); !ok || one.Password == "" {
		t.Fatalf("ShareOf = %+v %v", one, ok)
	}
	// A second share of the same site is refused while this one lives.
	f.act = nil
	if _, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour}); err == nil || !strings.Contains(err.Error(), "already shared") {
		t.Fatalf("second share: %v", err)
	}
}

func TestStartShareReportsFailureAndCleansUp(t *testing.T) {
	a, f := shareSandbox(t)
	f.act = func(f *fakeShares, pid int) {
		writeState(f.t, f.a, share.State{Site: "shop", PID: pid, Status: share.StatusFailed, Error: "cloudflared exited: no network"})
	}
	_, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour})
	if err == nil || !strings.Contains(err.Error(), "no network") {
		t.Fatalf("err = %v", err)
	}
	// The failure stays on record for a while (share.Sweep keeps it);
	// a new start isn't held up by it.
	f.act = func(f *fakeShares, pid int) {
		writeState(f.t, f.a, share.State{Site: "shop", URL: "https://x-y.trycloudflare.com", PID: pid, GatePort: f.gatePort, Status: share.StatusReady, Expires: f.payload.Expires})
	}
	if _, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour}); err != nil {
		t.Fatalf("start after a failure: %v", err)
	}
}

func TestStartShareChildDiesWithoutState(t *testing.T) {
	a, f := shareSandbox(t)
	spawnShareServe = func(a *App, site string, payload []byte) (*shareChild, error) {
		f.spawned.Add(1)
		os.MkdirAll(a.Paths.LogsDir(), 0o755)
		os.WriteFile(shareStartLog(a.Paths, site), []byte("Error: something broke early\n"), 0o600)
		exited := make(chan struct{})
		close(exited)
		return &shareChild{pid: 4_100_000, exited: exited, kill: func() {}}, nil
	}
	_, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour})
	if err == nil || !strings.Contains(err.Error(), "something broke early") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartShareCancelStopsIt(t *testing.T) {
	a, f := shareSandbox(t)
	f.act = func(f *fakeShares, pid int) {
		writeState(f.t, f.a, share.State{Site: "shop", PID: pid, Status: share.StatusStarting})
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(80 * time.Millisecond); cancel() }()
	_, err := a.StartShare(ctx, ShareInput{Site: "shop", Duration: time.Hour})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if f.killed.Load() == 0 {
		t.Fatal("the child was not killed")
	}
	if _, err := share.Load(a.Paths, "shop"); !os.IsNotExist(err) {
		t.Fatalf("state left after cancel: %v", err)
	}
}

func TestExtendShare(t *testing.T) {
	a, _ := shareSandbox(t)
	st := liveState(t, a, "shop", time.Now().Add(time.Hour))
	v, err := a.ExtendShare("shop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Expires.Equal(st.Expires.Add(time.Hour)) {
		t.Fatalf("expires %s, want %s", v.Expires, st.Expires.Add(time.Hour))
	}
	if _, err := a.ExtendShare("shop", 23*time.Hour); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("past the cap: %v", err)
	}
	// Not while starting: the gate still writes the file then.
	writeState(t, a, share.State{Site: "shop", PID: os.Getpid(), Status: share.StatusStarting, GatePort: st.GatePort, Expires: time.Now().Add(time.Hour)})
	if _, err := a.ExtendShare("shop", time.Hour); err == nil || !strings.Contains(err.Error(), "starting") {
		t.Fatalf("while starting: %v", err)
	}
	if _, err := a.ExtendShare("nope", time.Hour); err == nil {
		t.Fatal("extended a site that isn't shared")
	}
}

func TestShareWarnings(t *testing.T) {
	a, _ := shareSandbox(t)
	dir := a.State.Sites[0].Path
	os.WriteFile(filepath.Join(dir, "artisan"), []byte("#!/usr/bin/env php"), 0o644) // Laravel
	if w := a.ShareWarnings("shop"); len(w) != 0 {
		t.Fatalf("plain site warned: %v", w)
	}
	os.WriteFile(filepath.Join(dir, ".env"), []byte("APP_DEBUG=false\nAPP_DEBUG=\"true\" # last one wins\n"), 0o600)
	w := a.ShareWarnings("shop")
	if len(w) != 1 || !strings.Contains(w[0], "APP_DEBUG") {
		t.Fatalf("debug warnings = %v", w)
	}
	os.WriteFile(filepath.Join(dir, ".env"), []byte("APP_DEBUG=true\nAPP_DEBUG=false\n"), 0o600)
	if w := a.ShareWarnings("shop"); len(w) != 0 {
		t.Fatalf("APP_DEBUG=false warned: %v", w)
	}
	os.WriteFile(filepath.Join(dir, "public", "hot"), []byte("http://[::1]:5173"), 0o644)
	w = a.ShareWarnings("shop")
	if len(w) != 1 || !strings.Contains(w[0], "npm run build") {
		t.Fatalf("vite warnings = %v", w)
	}
}

func TestSharesEndWithTheirSite(t *testing.T) {
	a, _ := shareSandbox(t)
	dead := func(site string) {
		writeState(t, a, share.State{Site: site, PID: 999_999_0, Status: share.StatusReady, Expires: time.Now().Add(time.Hour)})
	}
	dead("shop")
	a.StopShare("shop")
	if _, err := share.Load(a.Paths, "shop"); !os.IsNotExist(err) {
		t.Fatal("StopShare left the state")
	}
	dead("shop")
	dead("blog")
	a.StopAllShares()
	if len(share.List(a.Paths)) != 0 {
		t.Fatal("StopAllShares left shares")
	}
	// A new TLD changes every public site's upstream host: shares end.
	dead("shop")
	if err := a.SetTLD("localhost"); err != nil {
		t.Fatal(err)
	}
	if len(share.List(a.Paths)) != 0 {
		t.Fatal("SetTLD left shares")
	}
}

// TestShareServeChildGetsThePasswordOnStdinOnly runs the real spawner
// against this test binary in helper mode, which records its command
// line, environment and standard input.
func TestShareServeChildGetsThePasswordOnStdinOnly(t *testing.T) {
	a, _ := shareSandbox(t)
	spawnShareServe = realSpawnShareServe
	out := filepath.Join(t.TempDir(), "seen.json")
	oe := shareExe
	shareExe = func() (string, error) { return os.Args[0], nil }
	t.Cleanup(func() { shareExe = oe })
	t.Setenv(shareHelperEnv, out)

	payload, _ := json.Marshal(sharePayload{Site: "shop", Password: "pw-ONLY-on-stdin-42", Expires: time.Now().Add(time.Hour)})
	ch, err := spawnShareServe(a, "shop", payload)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch.exited:
	case <-time.After(20 * time.Second):
		ch.kill()
		t.Fatal("helper did not exit")
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var seen helperSeen
	json.Unmarshal(data, &seen)
	if len(seen.Args) != 1 || seen.Args[0] != "share-serve" {
		t.Fatalf("args = %q", seen.Args)
	}
	if strings.Contains(strings.Join(seen.Env, "\n"), "pw-ONLY-on-stdin-42") {
		t.Fatal("the password reached the environment")
	}
	if !strings.Contains(seen.Stdin, "pw-ONLY-on-stdin-42") {
		t.Fatalf("stdin = %q", seen.Stdin)
	}
}

const shareHelperEnv = "MULLION_TEST_SHARE_HELPER_OUT"

type helperSeen struct {
	Args  []string
	Env   []string
	Stdin string
}

// shareHelperMain is called by TestMain: in helper mode this process is
// a stand-in share-serve and records what it was started with.
func shareHelperMain() {
	out := os.Getenv(shareHelperEnv)
	if out == "" || len(os.Args) < 2 || os.Args[1] != "share-serve" {
		return
	}
	in, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<16))
	data, _ := json.Marshal(helperSeen{Args: os.Args[1:], Env: os.Environ(), Stdin: string(in)})
	os.WriteFile(out, data, 0o600)
	os.Exit(0)
}

func TestServeShareChecksItsPayload(t *testing.T) {
	a, _ := shareSandbox(t)
	inHome := filepath.Join(a.Paths.Home, "tool")
	os.MkdirAll(inHome, 0o755)
	a.State.Sites = append(a.State.Sites, config.Site{Name: "tool", Path: inHome})
	exp := time.Now().Add(time.Hour)
	for _, c := range []struct {
		in   string
		want string
	}{
		{"not json", "JSON"},
		{`{"site":"tool","password":"long-enough-1","expires":"` + exp.Format(time.RFC3339) + `"}`, "tool sites"},
		{`{"site":"nope","password":"long-enough-1"}`, "no site"},
		{`{"site":"shop","password":"short"}`, "at least 8"},
	} {
		err := a.ServeShare(context.Background(), strings.NewReader(c.in))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want %q", c.in, err, c.want)
		}
	}
}

// The share's time starts once cloudflared is there: a first share that
// spends a minute downloading it still gets its whole duration.
func TestShareTimeStartsAfterTheDownload(t *testing.T) {
	a, f := shareSandbox(t)
	shareEnsureCloudflared = func(context.Context, *App, func(string)) error { time.Sleep(300 * time.Millisecond); return nil }
	f.act = func(f *fakeShares, pid int) {
		writeState(f.t, f.a, share.State{Site: "shop", URL: "https://x-y.trycloudflare.com", PID: pid, GatePort: f.gatePort, Status: share.StatusReady, Expires: f.payload.Expires})
	}
	before := time.Now()
	if _, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if got := f.payload.Expires.Sub(before); got < time.Hour+250*time.Millisecond {
		t.Fatalf("the share runs %s from the start of the call; the download's time was taken from it", got)
	}
}

// A share that failed after it was up stays listed with its reason for
// a while, though its gate is gone: the panel and `share list` can show
// why it stopped.
func TestSharesKeepAFailureListed(t *testing.T) {
	a, _ := shareSandbox(t)
	writeState(t, a, share.State{Site: "shop", PID: 999_999_0, Status: share.StatusFailed, Error: "cloudflared exited", Expires: time.Now().Add(time.Hour)})
	for i := 0; i < 2; i++ {
		list := a.Shares()
		if len(list) != 1 || list[0].Status != share.StatusFailed || list[0].Error != "cloudflared exited" {
			t.Fatalf("Shares() = %+v, want the failure", list)
		}
	}
}
