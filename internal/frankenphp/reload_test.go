package frankenphp

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"pm/internal/pmdir"
)

// adminServer serves FrankenPHP's admin endpoint on a free loopback port
// and returns the site port Reload derives it from (admin = port+1000).
func adminServer(t *testing.T, h http.HandlerFunc) (port int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	admin := l.Addr().(*net.TCPAddr).Port
	if admin <= 1000 {
		t.Skip("ephemeral port too low to subtract 1000")
	}
	return admin - 1000
}

// runningAs makes the site look running: its pid file names this process.
func runningAs(t *testing.T) pmdir.Paths {
	t.Helper()
	paths := pmdir.Paths{Home: t.TempDir()}
	if err := paths.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PidPath(paths, "blog"), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestReloadRestartsWorkers(t *testing.T) {
	var mu sync.Mutex
	var method, path string
	port := adminServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method, path = r.Method, r.URL.Path
		mu.Unlock()
		w.Write([]byte("workers restarted successfully"))
	})
	if err := Reload(runningAs(t), "blog", port); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if method != "POST" || path != "/frankenphp/workers/restart" {
		t.Errorf("request = %s %s, want POST /frankenphp/workers/restart", method, path)
	}
}

func TestReloadReportsRefusal(t *testing.T) {
	port := adminServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no workers here", http.StatusInternalServerError)
	})
	err := Reload(runningAs(t), "blog", port)
	if err == nil || !strings.Contains(err.Error(), "no workers here") {
		t.Fatalf("err = %v, want the server's reason", err)
	}
}

func TestReloadNothingListening(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := l.Addr().(*net.TCPAddr).Port - 1000
	l.Close() // the admin port is free again: nothing answers there
	if free <= 0 {
		t.Skip("ephemeral port too low to subtract 1000")
	}
	if err := Reload(runningAs(t), "blog", free); err == nil {
		t.Fatal("reload with nothing on the admin port succeeded")
	}
}

func TestReloadNotRunning(t *testing.T) {
	paths := pmdir.Paths{Home: t.TempDir()}
	if err := paths.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	called := false
	port := adminServer(t, func(http.ResponseWriter, *http.Request) { called = true })
	err := Reload(paths, "blog", port)
	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("err = %v, want a not-running refusal", err)
	}
	if called {
		t.Error("the admin endpoint was called for a stopped site")
	}
}
