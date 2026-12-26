//go:build !windows

package share

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// The agent and Mullion.app run with a short PATH: lsof must still be
// found, or every share fails its metrics-port check.
func TestPortOwnerWithoutLsofOnPath(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS path")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("PATH", "/nonexistent")
	if pid := portOwnerPID(l.Addr().(*net.TCPAddr).Port); pid != os.Getpid() {
		t.Fatalf("port owner %d, want %d", pid, os.Getpid())
	}
}

// N3: while waiting for DNS, a dying tunnel, a Stop or a cancel ends the
// wait at once, and "ready" is never written.
func TestDNSWaitEndsOnTunnelDeathStopOrCancel(t *testing.T) {
	never := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Status":3}`))
	}))
	defer never.Close()
	defer func(u string, w, p time.Duration) { dohURL, dohWait, dohPoll = u, w, p }(dohURL, dohWait, dohPoll)
	dohURL, dohWait, dohPoll = never.URL, 20*time.Second, 20*time.Millisecond
	for _, how := range []string{"tunnel dies", "stop", "cancel"} {
		t.Run(how, func(t *testing.T) {
			shortTick(t)
			paths := testPaths(t)
			installFake(t, paths)
			u := newUpstream(t, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, paths, serveOpts(u, time.Hour)) }()
			st := waitState(t, paths, "shop", func(s State) bool { return s.TunnelPID != 0 })
			sawReady := make(chan bool, 1)
			finished := make(chan struct{})
			go func() {
				for {
					s, err := Load(paths, "shop")
					if err == nil && s.Status == StatusReady {
						sawReady <- true
						return
					}
					select {
					case <-finished:
						sawReady <- false
						return
					default:
					}
					time.Sleep(2 * time.Millisecond)
				}
			}()
			time.Sleep(700 * time.Millisecond) // well inside the DNS wait
			start := time.Now()
			switch how {
			case "tunnel dies":
				syscall.Kill(st.TunnelPID, syscall.SIGKILL)
			case "stop":
				os.Remove(statePath(paths, "shop"))
			case "cancel":
				cancel()
			}
			select {
			case <-done:
				close(finished)
			case <-time.After(3 * time.Second):
				t.Fatalf("%s: Serve still waiting for DNS", how)
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("%s: took %s", how, d)
			}
			if <-sawReady {
				t.Fatalf("%s: state said ready", how)
			}
			os.Remove(statePath(paths, "shop"))
		})
	}
}
