//go:build frankenreal && !windows

package frankenphp

// Opt-in check of worker mode against a real FrankenPHP binary and a real
// Laravel project with laravel/octane (>= 2.11) installed:
//
//	FRANKEN_REAL_BIN=/path/to/frankenphp OCTANE_REAL_PROJECT=/path/to/laravel \
//	  go test -tags frankenreal -run TestOctaneReal -v ./internal/frankenphp/
//
// The project's routes/web.php is edited (a /ping route is appended) and
// nothing else of it is touched, so point it at a throwaway project. The
// Mullion home is a temp folder, the ports are free ones picked at run
// time, and no network is needed.

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"pm/internal/pmdir"
)

func realFreePair(t *testing.T) int {
	t.Helper()
	for i := 0; i < 100; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		p := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if p+1000 > 65000 || accepts(p+1000) || accepts(p) {
			continue
		}
		return p
	}
	t.Fatal("no free port pair")
	return 0
}

func realGet(port int, path string) string {
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + strconv.Itoa(port) + path)
	if err != nil {
		return "ERR " + err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
	if resp.StatusCode != 200 {
		return fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return strings.TrimSpace(string(b))
}

// waitFor polls /ping until it answers want, and says how long it took.
func waitFor(t *testing.T, port int, want string, within time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	for time.Since(start) < within {
		if realGet(port, "/ping") == want {
			return time.Since(start)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("/ping still %q after %s, want %q", realGet(port, "/ping"), within, want)
	return 0
}

// workerCount reads the number of workers from the admin endpoint.
func workerCount(t *testing.T, port int) int {
	t.Helper()
	resp, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port+1000) + "/config/apps/frankenphp")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var cfg struct {
		Workers []struct {
			Num   int      `json:"num"`
			Watch []string `json:"watch"`
		} `json:"workers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil || len(cfg.Workers) != 1 {
		t.Fatalf("admin config: %v %+v", err, cfg)
	}
	return cfg.Workers[0].Num
}

func TestOctaneReal(t *testing.T) {
	bin, project := os.Getenv("FRANKEN_REAL_BIN"), os.Getenv("OCTANE_REAL_PROJECT")
	if bin == "" || project == "" {
		t.Skip("set FRANKEN_REAL_BIN and OCTANE_REAL_PROJECT")
	}
	t.Setenv("HOME", t.TempDir()) // artisan and Octane write under HOME
	paths := pmdir.Paths{Home: t.TempDir()}
	if err := paths.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { StopAll(paths) })

	routes := filepath.Join(project, "routes", "web.php")
	orig, err := os.ReadFile(routes)
	if err != nil {
		t.Fatal(err)
	}
	setRoute := func(v string) {
		body := strings.Join([]string{string(orig), "Route::get('/ping', fn () => '" + v + "');", ""}, "\n")
		if err := os.WriteFile(routes, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { os.WriteFile(routes, orig, 0o644) })
	setRoute("v1")

	port := realFreePair(t)
	r := Run{
		Paths:      paths,
		Bin:        bin,
		ProjectDir: project,
		Site:       SiteConf{Name: "demo", Root: filepath.Join(project, "public"), Port: port},
		Worker:     true,
		Workers:    2,
		Watch:      true,
	}
	if _, err := Ensure(r); err != nil {
		t.Fatal(err)
	}
	pid := pidOf(t, paths, "demo")
	if got := waitFor(t, port, "v1", 20*time.Second); got > 0 {
		t.Logf("pid %d serving /ping = v1 on %d", pid, port)
	}
	if n := workerCount(t, port); n != 2 {
		t.Fatalf("workers = %d, want 2", n)
	}
	t.Logf("workers: %d", workerCount(t, port))

	// Unchanged settings leave the server alone.
	if _, err := Ensure(r); err != nil {
		t.Fatal(err)
	}
	if got := pidOf(t, paths, "demo"); got != pid {
		t.Fatalf("unchanged settings restarted the server: %d -> %d", pid, got)
	}

	// 1. Auto reload: edit the route, the response changes, nobody restarts.
	setRoute("v2")
	took := waitFor(t, port, "v2", 20*time.Second)
	if got := pidOf(t, paths, "demo"); got != pid {
		t.Fatalf("the watcher restarted the server: %d -> %d", pid, got)
	}
	t.Logf("watch on: edit -> v2 after %s, pid still %d", took.Round(10*time.Millisecond), pid)

	// 2. A different worker count restarts it (new pid, new count).
	r.Workers = 3
	if _, err := Ensure(r); err != nil {
		t.Fatal(err)
	}
	pid3 := pidOf(t, paths, "demo")
	if pid3 == pid {
		t.Fatal("a new worker count did not restart the server")
	}
	waitFor(t, port, "v2", 20*time.Second)
	if n := workerCount(t, port); n != 3 {
		t.Fatalf("workers = %d, want 3", n)
	}
	t.Logf("workers 2 -> 3: pid %d -> %d, workers now %d", pid, pid3, workerCount(t, port))

	// 3. Watch off: edits do not show; Reload makes them show, same pid.
	r.Workers, r.Watch = 2, false
	if _, err := Ensure(r); err != nil {
		t.Fatal(err)
	}
	pidOff := pidOf(t, paths, "demo")
	if pidOff == pid3 {
		t.Fatal("turning the watcher off did not restart the server")
	}
	waitFor(t, port, "v2", 20*time.Second)
	if n := workerCount(t, port); n != 2 {
		t.Fatalf("workers = %d, want 2", n)
	}
	setRoute("v3")
	time.Sleep(4 * time.Second)
	if got := realGet(port, "/ping"); got != "v2" {
		t.Fatalf("with the watcher off the edit showed up on its own: %q", got)
	}
	t.Logf("watch off: edit made, 4s later /ping still v2")
	if err := Reload(paths, "demo", port); err != nil {
		t.Fatal(err)
	}
	waitFor(t, port, "v3", 20*time.Second)
	if got := pidOf(t, paths, "demo"); got != pidOff {
		t.Fatalf("Reload changed the pid: %d -> %d", pidOff, got)
	}
	if n := workerCount(t, port); n != 2 {
		t.Fatalf("workers after reload = %d, want 2", n)
	}
	t.Logf("Reload: /ping = v3, pid still %d, workers %d", pidOff, workerCount(t, port))
}
