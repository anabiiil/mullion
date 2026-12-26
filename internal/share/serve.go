package share

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"pm/internal/pmdir"
)

// tick is how often Serve re-reads its state file (Stop, Extend) and
// checks the clock. A variable so tests can shorten it.
var tick = time.Second

// startTimeout is how long cloudflared gets to report its public name
// and connect.
var startTimeout = 60 * time.Second

// quickTunnelHost is the only kind of public name Serve accepts from
// cloudflared's metrics endpoint.
var quickTunnelHost = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*\.trycloudflare\.com$`)

// LogPath is the log of a site's share (gate events and cloudflared).
func LogPath(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.LogsDir(), "share-"+site+".log")
}

// Serve runs one share from start to end: it listens on a random
// loopback port with the gate, starts cloudflared as a quick tunnel to
// it, records the public URL in the state file and serves until the
// share expires, its state file is removed (Stop), ctx ends, or a
// SIGINT/SIGTERM arrives. On every way out it closes open connections,
// kills cloudflared and removes the state file. cloudflared is also tied
// to this process should it be killed outright: a watchdog on macOS, a
// kill-on-close job object on Windows (see tunnel_*.go), and Sweep
// catches whatever escapes both.
//
// A startup failure leaves the state file with Status "failed" and the
// reason in Error (the password removed), for the command that launched
// this process to report; Sweep removes it later.
func Serve(ctx context.Context, paths pmdir.Paths, o Options) (err error) {
	if err := checkSite(o.Site); err != nil {
		return err
	}
	g, err := NewGate(o)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if st, err := Load(paths, o.Site); err == nil {
		if st.PID != os.Getpid() && shareAlive(st) || st.PID == os.Getpid() && st.Status != StatusFailed {
			return fmt.Errorf("%s is already shared", o.Site)
		}
		if tunnelAlive(paths, st.TunnelPID) {
			killTunnelFn(st.TunnelPID)
		}
	}

	if err := os.MkdirAll(paths.LogsDir(), 0o755); err != nil {
		return err
	}
	logFile, err := os.OpenFile(LogPath(paths, o.Site), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	logger := log.New(logFile, "", log.LstdFlags)
	g.logf = logger.Printf
	logger.Printf("---- mullion share of %s (%s) until %s ----", o.Site, o.SiteHost, o.Expires.Format(time.RFC3339))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := l.Addr().(*net.TCPAddr).Port
	pid := os.Getpid()
	st := State{Site: o.Site, SiteHost: o.SiteHost, Password: o.Password, Open: o.Open,
		Expires: o.Expires.Round(0), Started: time.Now().Round(0), PID: pid, GatePort: port, Status: StatusStarting}
	if err := save(paths, st); err != nil {
		l.Close()
		return err
	}
	started := false
	defer func() {
		if err != nil && !started {
			logger.Printf("share failed: %v", err)
			_ = update(paths, o.Site, pid, func(s *State) {
				s.Status, s.Error, s.Password = StatusFailed, err.Error(), ""
			})
			return
		}
		removeIfOwned(paths, o.Site, pid)
		logger.Printf("---- share of %s ended ----", o.Site)
	}()

	srv := &http.Server{
		Handler:           g,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          log.New(logWriter{g}, "", 0),
	}
	go srv.Serve(l)
	defer func() {
		g.end() // closes WebSockets; srv.Close the rest
		srv.Close()
	}()

	exe, err := EnsureCloudflared(ctx, paths, func(m string) { logger.Print(m) })
	if err != nil {
		return err
	}
	conf, home, err := cloudflaredFiles(paths)
	if err != nil {
		return err
	}
	metrics, err := freePort()
	if err != nil {
		return err
	}
	args := []string{"tunnel", "--no-autoupdate", "--config", conf,
		"--metrics", "127.0.0.1:" + strconv.Itoa(metrics), "--url", "http://127.0.0.1:" + strconv.Itoa(port)}
	tun, err := startTunnel(exe, args, cloudflaredEnv(os.Environ(), home), logFile)
	if err != nil {
		return fmt.Errorf("starting cloudflared: %w", err)
	}
	defer tun.stop()
	// Recorded at once, so Sweep can find it should this process die
	// during startup.
	if err := update(paths, o.Site, pid, func(s *State) { s.TunnelPID = tun.pid }); err != nil {
		return err
	}

	host, err := waitTunnel(ctx, metrics, tun.exited)
	if err != nil {
		return fmt.Errorf("%w (log: %s)", err, LogPath(paths, o.Site))
	}
	public := "https://" + host
	g.SetPublicURL(public)
	if err := update(paths, o.Site, pid, func(s *State) { s.URL, s.Status = public, StatusReady }); err != nil {
		return err
	}
	started = true
	logger.Printf("share of %s is public at %s", o.Site, public)

	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			logger.Print("stopping: asked to")
			return nil
		case <-g.Done():
			logger.Print("stopping: the share's time is over")
			return nil
		case <-tun.exited:
			return errors.New("cloudflared exited; the share is closed")
		case <-t.C:
			cur, err := Load(paths, o.Site)
			if errors.Is(err, os.ErrNotExist) || err == nil && cur.PID != pid {
				logger.Print("stopping: the share was stopped")
				return nil
			}
			if err != nil {
				// A read that collided with a rewrite: try next tick.
				g.checkExpiry()
				continue
			}
			if !cur.Expires.Equal(g.expiresAt()) {
				g.SetExpires(cur.Expires)
				logger.Printf("share extended until %s", cur.Expires.Format(time.RFC3339))
			}
			g.checkExpiry()
		}
	}
}

// cloudflaredFiles makes Mullion's empty cloudflared config (quick
// tunnels refuse to start next to a user's config.yml) and the HOME it
// runs with, so ~/.cloudflared is neither read nor written.
func cloudflaredFiles(paths pmdir.Paths) (conf, home string, err error) {
	dir := paths.CloudflaredDir()
	home = filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", "", err
	}
	conf = filepath.Join(dir, "quicktunnel.yml")
	if err := os.WriteFile(conf, nil, 0o644); err != nil {
		return "", "", err
	}
	return conf, home, nil
}

// cloudflaredEnv is env without the TUNNEL_* variables cloudflared reads
// as flags (a token, a hostname, an origin URL could change what is
// published), and with HOME/USERPROFILE moved to Mullion's folder.
func cloudflaredEnv(env []string, home string) []string {
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		uk := strings.ToUpper(k)
		if strings.HasPrefix(uk, "TUNNEL_") || uk == "HOME" || uk == "USERPROFILE" {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "HOME="+home, "USERPROFILE="+home)
}

// freePort asks the OS for a free loopback port for cloudflared's
// metrics.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// waitTunnel polls cloudflared's metrics server until it names its
// quick tunnel and reports ready. The name is untrusted input: only a
// plain *.trycloudflare.com host is accepted.
func waitTunnel(ctx context.Context, metrics int, exited <-chan struct{}) (string, error) {
	base := "http://127.0.0.1:" + strconv.Itoa(metrics)
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	deadline := time.NewTimer(startTimeout)
	defer deadline.Stop()
	host := ""
	for {
		if host == "" {
			if h, err := quickTunnelName(ctx, client, base); err == nil && h != "" {
				if !quickTunnelHost.MatchString(h) {
					return "", fmt.Errorf("cloudflared reported an unexpected public name %q", h)
				}
				host = h
			}
		}
		if host != "" && ready(ctx, client, base) {
			return host, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-exited:
			return "", errors.New("cloudflared exited before the tunnel was up")
		case <-deadline.C:
			return "", fmt.Errorf("cloudflared did not open the tunnel within %s", startTimeout)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func quickTunnelName(ctx context.Context, c *http.Client, base string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/quicktunnel", nil)
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var v struct {
		Hostname string `json:"hostname"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&v); err != nil {
		return "", err
	}
	return strings.TrimSpace(v.Hostname), nil
}

func ready(ctx context.Context, c *http.Client, base string) bool {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/ready", nil)
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// tunnel is a running cloudflared.
type tunnel struct {
	pid      int
	exited   chan struct{}
	kill     func() // platform: kill the process (group) / job
	stopOnce sync.Once
}

// stop kills cloudflared and waits briefly for it to be reaped.
func (t *tunnel) stop() {
	t.stopOnce.Do(func() {
		t.kill()
		select {
		case <-t.exited:
		case <-time.After(5 * time.Second):
		}
	})
}
