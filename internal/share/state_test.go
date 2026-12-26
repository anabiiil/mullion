package share

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"pm/internal/pmdir"
)

func testPaths(t *testing.T) pmdir.Paths {
	t.Helper()
	return pmdir.Paths{Home: filepath.Join(t.TempDir(), "home")}
}

func TestStateFilesArePrivateAndRoundTrip(t *testing.T) {
	paths := testPaths(t)
	exp := time.Now().Add(time.Hour).Round(time.Second)
	st := State{Site: "shop", SiteHost: "shop.test", URL: "https://a-b.trycloudflare.com", Password: "secret-pw",
		Open: []string{"/hook"}, Expires: exp, PID: 123, TunnelPID: 456, GatePort: 7000, Status: StatusReady}
	if err := save(paths, st); err != nil {
		t.Fatal(err)
	}
	got, err := Load(paths, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != st.URL || got.Password != st.Password || !got.Expires.Equal(exp) || got.TunnelPID != 456 || len(got.Open) != 1 {
		t.Fatalf("round trip: %+v", got)
	}
	if runtime.GOOS != "windows" {
		di, _ := os.Stat(paths.SharesDir())
		fi, _ := os.Stat(statePath(paths, "shop"))
		if di.Mode().Perm() != 0o700 || fi.Mode().Perm() != 0o600 {
			t.Fatalf("modes: dir %v file %v", di.Mode().Perm(), fi.Mode().Perm())
		}
		// A folder that already existed with looser rights is tightened.
		os.Chmod(paths.SharesDir(), 0o755)
		save(paths, st)
		if di, _ := os.Stat(paths.SharesDir()); di.Mode().Perm() != 0o700 {
			t.Fatalf("existing dir left at %v", di.Mode().Perm())
		}
	}
	save(paths, State{Site: "blog", Expires: exp})
	list := List(paths)
	if len(list) != 2 || list[0].Site != "blog" || list[1].Site != "shop" {
		t.Fatalf("List: %+v", list)
	}
	// No leftovers from the atomic write.
	entries, _ := os.ReadDir(paths.SharesDir())
	if len(entries) != 2 {
		t.Fatalf("shares dir has %d entries", len(entries))
	}
}

func TestSiteNamesCannotEscape(t *testing.T) {
	paths := testPaths(t)
	for _, bad := range []string{"", "..", "../x", "a/b", `a\b`, "A", "a.b", "-a", "a b", "a\x00"} {
		if _, err := Load(paths, bad); err == nil {
			t.Errorf("Load(%q) accepted", bad)
		}
		if err := save(paths, State{Site: bad}); err == nil {
			t.Errorf("save(%q) accepted", bad)
		}
		if err := Stop(paths, bad); err == nil {
			t.Errorf("Stop(%q) accepted", bad)
		}
		if err := Extend(paths, bad, time.Now().Add(time.Hour)); err == nil {
			t.Errorf("Extend(%q) accepted", bad)
		}
	}
	if _, err := Load(paths, "my-shop2"); !os.IsNotExist(err) {
		t.Fatalf("missing share: %v", err)
	}
}

func TestNameMatchers(t *testing.T) {
	for _, n := range []string{"/opt/homebrew/Cellar/mullion/2.8.0/bin/mullion", "mullion.exe", `C:\Mullion\bin\mullion.exe`} {
		if !isGateName(n) {
			t.Errorf("%q should be a gate", n)
		}
	}
	for _, n := range []string{"", "sh", "/usr/bin/python3", "cloudflared"} {
		if isGateName(n) {
			t.Errorf("%q should not be a gate", n)
		}
	}
	paths := testPaths(t)
	os.MkdirAll(paths.CloudflaredDir(), 0o755)
	os.WriteFile(cloudflaredPath(paths, runtime.GOOS), []byte("x"), 0o755)
	if !samePath(cloudflaredPath(paths, runtime.GOOS), filepath.Join(paths.CloudflaredDir(), ".", filepath.Base(cloudflaredPath(paths, runtime.GOOS)))) {
		t.Error("samePath: same file, different spelling")
	}
	for _, n := range []string{"", "/opt/homebrew/bin/cloudflared", "cloudflared"} {
		if samePath(n, cloudflaredPath(paths, runtime.GOOS)) {
			t.Errorf("%q taken for Mullion's cloudflared", n)
		}
	}
}

func TestExtendValidates(t *testing.T) {
	paths := testPaths(t)
	restore := fakeProcs(t, map[int]string{os.Getpid(): "mullion"})
	defer restore()
	save(paths, State{Site: "shop", PID: os.Getpid(), Expires: time.Now().Add(time.Hour)})
	if err := Extend(paths, "shop", time.Now().Add(-time.Minute)); err == nil {
		t.Fatal("extended into the past")
	}
	if err := Extend(paths, "shop", time.Now().Add(MaxDuration+time.Hour)); err == nil {
		t.Fatal("extended beyond the maximum")
	}
	until := time.Now().Add(3 * time.Hour)
	if err := Extend(paths, "shop", until); err != nil {
		t.Fatal(err)
	}
	if st, _ := Load(paths, "shop"); !st.Expires.Equal(until.Round(0)) {
		t.Fatalf("expires %v", st.Expires)
	}
	if err := Extend(paths, "blog", until); err == nil {
		t.Fatal("extended a share that doesn't exist")
	}
	save(paths, State{Site: "dead", PID: 999999, Expires: time.Now().Add(time.Hour)})
	if err := Extend(paths, "dead", until); err == nil {
		t.Fatal("extended a share whose gate is gone")
	}
}

// fakeProcs makes the process checks see only the given pids, with the
// given names, and records kills instead of sending them.
func fakeProcs(t *testing.T, procs map[int]string) func() {
	t.Helper()
	oldAlive, oldName, oldKG, oldKT := aliveFn, nameFn, killGateFn, killTunnelFn
	aliveFn = func(pid int) bool { _, ok := procs[pid]; return ok }
	nameFn = func(pid int) string { return procs[pid] }
	killGateFn = func(pid int) { delete(procs, pid) }
	killTunnelFn = func(pid int) { delete(procs, pid) }
	return func() { aliveFn, nameFn, killGateFn, killTunnelFn = oldAlive, oldName, oldKG, oldKT }
}

func TestSweepAndStopCheckNamesBeforeKilling(t *testing.T) {
	paths := testPaths(t)
	cf := cloudflaredPath(paths, runtime.GOOS)
	procs := map[int]string{
		100: "/opt/homebrew/bin/mullion", 101: cf, // live share
		200: "/usr/bin/vim", 201: "/usr/bin/ssh", // pids recycled by other programs
		301: cf,                                         // orphan tunnel, gate 300 gone
		400: "/opt/homebrew/bin/mullion", 401: cf, // overdue share
		402: "/opt/homebrew/bin/cloudflared", // the user's own cloudflared
		500: "/opt/homebrew/bin/mullion", // the tray, on a pid a dead gate once had
	}
	defer fakeProcs(t, procs)()
	future, past := time.Now().Add(time.Hour), time.Now().Add(-10*time.Minute)
	save(paths, State{Site: "live", PID: 100, TunnelPID: 101, Expires: future})
	save(paths, State{Site: "recycled", PID: 200, TunnelPID: 201, Expires: future})
	save(paths, State{Site: "users", PID: 300, TunnelPID: 402, Expires: future})
	save(paths, State{Site: "orphan", PID: 300, TunnelPID: 301, Expires: future})
	save(paths, State{Site: "overdue", PID: 400, TunnelPID: 401, Expires: past})
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := l.Addr().(*net.TCPAddr).Port
	l.Close()
	save(paths, State{Site: "stale", PID: 500, GatePort: closed, Expires: future})

	swept := Sweep(paths)
	if _, ok := procs[500]; !ok {
		t.Fatal("killed the Mullion process that reused a dead gate's pid")
	}
	if _, ok := procs[402]; !ok {
		t.Fatal("killed the user's own cloudflared: a recycled tunnel pid")
	}
	if len(swept) != 5 {
		t.Fatalf("swept %v", swept)
	}
	if _, ok := procs[200]; !ok {
		t.Fatal("killed vim: a recycled gate pid")
	}
	if _, ok := procs[201]; !ok {
		t.Fatal("killed ssh: a recycled tunnel pid")
	}
	for _, pid := range []int{301, 400, 401} {
		if _, ok := procs[pid]; ok {
			t.Errorf("pid %d survived the sweep", pid)
		}
	}
	if _, ok := procs[100]; !ok {
		t.Fatal("swept a live share")
	}
	if l := List(paths); len(l) != 1 || l[0].Site != "live" {
		t.Fatalf("left %+v", l)
	}

	// Stop: the gate is asked first (state file removed); one that
	// doesn't go is killed, and so is its tunnel.
	defer func(w time.Duration) { stopWait = w }(stopWait)
	stopWait = 50 * time.Millisecond
	if err := Stop(paths, "live"); err != nil {
		t.Fatal(err)
	}
	if _, ok := procs[100]; ok {
		t.Fatal("gate survived Stop")
	}
	if _, ok := procs[101]; ok {
		t.Fatal("tunnel survived Stop")
	}
	if _, err := Load(paths, "live"); !os.IsNotExist(err) {
		t.Fatal("state survived Stop")
	}
	if err := Stop(paths, "live"); err != nil {
		t.Fatalf("stopping a share that isn't there: %v", err)
	}

	// After a reboot the pid of a dead gate belongs to Mullion's agent,
	// with no gate port open: Stop must not kill it.
	procs[600] = "/opt/homebrew/bin/mullion"
	save(paths, State{Site: "reboot", PID: 600, GatePort: closed, Expires: future})
	if err := Stop(paths, "reboot"); err != nil {
		t.Fatal(err)
	}
	if _, ok := procs[600]; !ok {
		t.Fatal("Stop killed a Mullion process that reused a dead gate's pid")
	}
}

func TestSweepRemovesLeftoverTempFiles(t *testing.T) {
	paths := testPaths(t)
	save(paths, State{Site: "shop", Expires: time.Now().Add(time.Hour)})
	old := filepath.Join(paths.SharesDir(), ".shop-123.tmp")
	fresh := filepath.Join(paths.SharesDir(), ".blog-456.tmp")
	os.WriteFile(old, []byte(`{"password":"x"}`), 0o600)
	os.WriteFile(fresh, []byte(`{}`), 0o600)
	past := time.Now().Add(-time.Hour)
	os.Chtimes(old, past, past)
	Sweep(paths)
	if _, err := os.Stat(old); err == nil {
		t.Fatal("an old temp file (with a password) survived the sweep")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("swept a temp file that may be being written")
	}
}
