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
	"time"

	"pm/internal/pmdir"
)

// tick is how often Serve re-reads its state file (Stop, Extend) and
// checks the clock. A variable so tests can shorten it.
var tick = time.Second

// startTimeout is how long cloudflared gets to report its public name
// and connect.
var startTimeout = 60 * time.Second

// DNS over HTTPS, asked whether the new public name resolves before the
// share is shown as ready. The system resolver is never asked first: a
// lookup made before the record exists is cached as missing (macOS keeps
// that for a while), and the user's browser would hit it.
const realDoH = "https://1.1.1.1/dns-query"

// realDoH2 is Google's JSON resolver, which answers in the same format.
const realDoH2 = "https://dns.google/resolve"

var (
	dohURL = realDoH
	// dohURL2 is asked at the same time ("" = not at all): a resolver
	// that cached an early miss doesn't hold the share back.
	dohURL2 = realDoH2
	// dohDelay is the pause after the tunnel is ready before the first
	// question, so the record has a chance to exist.
	dohDelay = time.Second
	dohWait  = 30 * time.Second // then ready anyway, with a note
	dohPoll  = 500 * time.Millisecond
)

// dnsNote is State.Note when the name couldn't be confirmed.
const dnsNote = "The public address could not be confirmed yet; it may take a few seconds to open."

// extraEnvKeys are passed to cloudflared besides envAllow (tests steer
// their fake through them).
var extraEnvKeys []string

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
	ctx, cancel := signal.NotifyContext(ctx, stopSignals...)
	defer cancel()

	if st, err := Load(paths, o.Site); err == nil {
		if st.PID != os.Getpid() && shareAlive(st) || st.PID == os.Getpid() && st.Status != StatusFailed {
			return fmt.Errorf("%s is already shared", o.Site)
		}
		if tunnelAlive(paths, st.TunnelPID) {
			killTunnelFn(st.TunnelPID)
		}
	}

	f, logFile, err := openShareLog(paths, o.Site)
	if err != nil {
		return err
	}
	defer f.Close()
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
	defer func() {
		if err != nil {
			// The reason stays for the panel and CLI (before or after
			// the share was up); Sweep removes the file once this
			// process is gone.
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
	// Whoever answered on the metrics port must be our cloudflared: a
	// local user who took the port first could name their own tunnel.
	if err := checkMetricsOwner(metrics, tun); err != nil {
		return err
	}
	public := "https://" + host
	g.SetPublicURL(public)
	logger.Printf("tunnel %s ready %s after the start; asking DNS", host, time.Since(st.Started).Round(100*time.Millisecond))
	note := ""
	resolved, err := waitDNS(ctx, host, func() error {
		select {
		case <-tun.exited:
			return errTunnelExited
		default:
		}
		if cur, err := Load(paths, o.Site); errors.Is(err, os.ErrNotExist) || err == nil && cur.PID != pid {
			return errStopped
		}
		if g.expired() {
			return errStopped
		}
		return nil
	})
	switch {
	case errors.Is(err, errStopped):
		logger.Print("stopping: the share was stopped or ended while starting")
		return nil
	case err != nil:
		return err
	case ctx.Err() != nil:
		logger.Print("stopping: asked to")
		return nil
	case resolved:
		logger.Printf("DNS answered for %s %s after the start", host, time.Since(st.Started).Round(100*time.Millisecond))
	case !resolved:
		note = dnsNote
		logger.Printf("%s did not resolve through %s or %s within %s; showing it anyway", host, dohURL, dohURL2, dohWait)
	}
	if err := update(paths, o.Site, pid, func(s *State) { s.URL, s.Status, s.Note = public, StatusReady, note }); err != nil {
		return err
	}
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

// envAllow is all of the gate's environment cloudflared gets: what a
// program needs to run, resolve names and reach the internet (proxies).
// Nothing else, so no secret of the user's and no TUNNEL_* variable (a
// token, hostname or origin that would change what is published) gets
// through. HOME/USERPROFILE point at Mullion's folder, so ~/.cloudflared
// is neither read nor written.
var envAllow = []string{"PATH", "TMPDIR", "TEMP", "TMP", "LANG", "LC_ALL", "LC_CTYPE", "TZ",
	"SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATHEXT", "PROGRAMDATA",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "ALL_PROXY"}

func cloudflaredEnv(env []string, home string) []string {
	out := make([]string, 0, len(envAllow)+2)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		for _, a := range append(envAllow, extraEnvKeys...) {
			if strings.EqualFold(k, a) {
				out = append(out, kv)
				break
			}
		}
	}
	return append(out, "HOME="+home, "USERPROFILE="+home)
}

var (
	errStopped      = errors.New("share stopped")
	errTunnelExited = errors.New("cloudflared exited before the share was ready")
)

// waitDNS asks DNS over HTTPS until host has an address, for at most
// dohWait. It reports whether it saw one. abort is checked on every
// round (a dying tunnel, a Stop, the end of the share) and ends the wait
// with its error; so does ctx.
func waitDNS(ctx context.Context, host string, abort func() error) (bool, error) {
	client := &http.Client{Timeout: 3 * time.Second}
	deadline := time.Now().Add(dohWait)
	select {
	case <-ctx.Done():
		return false, nil
	case <-time.After(dohDelay):
	}
	for {
		if err := abort(); err != nil {
			return false, err
		}
		if resolvesAny(ctx, client, host) {
			return true, nil
		}
		if time.Now().Add(dohPoll).After(deadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, nil
		case <-time.After(dohPoll):
		}
	}
}

// openShareLog starts a share's log afresh, keeping the previous one as
// <log>.1, so a full log from an earlier share doesn't silence this one.
func openShareLog(paths pmdir.Paths, site string) (*os.File, *cappedLog, error) {
	if err := os.MkdirAll(paths.LogsDir(), 0o755); err != nil {
		return nil, nil, err
	}
	p := LogPath(paths, site)
	_ = os.Remove(p + ".1")
	_ = os.Rename(p, p+".1")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, nil, err
	}
	return f, newCappedLog(f, maxLog), nil
}

// resolvesAny asks every configured resolver at once and reports true at
// the first positive answer (or false once all said no).
func resolvesAny(ctx context.Context, c *http.Client, host string) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	urls := []string{dohURL}
	if dohURL2 != "" {
		urls = append(urls, dohURL2)
	}
	answers := make(chan bool, len(urls))
	for _, u := range urls {
		go func(u string) { answers <- resolves(ctx, c, u, host) }(u)
	}
	for range urls {
		if <-answers {
			return true
		}
	}
	return false
}

func resolves(ctx context.Context, c *http.Client, base, host string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"?name="+host+"&type=A", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/dns-json")
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var v struct {
		Status int
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		}
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&v) != nil {
		return false
	}
	for _, a := range v.Answer {
		if a.Type == 1 && net.ParseIP(a.Data) != nil {
			return true
		}
	}
	return false
}

// checkMetricsOwner waits a moment, then confirms cloudflared still runs
// and is the process listening on its metrics port.
func checkMetricsOwner(port int, tun *tunnel) error {
	select {
	case <-tun.exited:
		return errors.New("cloudflared exited right after starting")
	case <-time.After(300 * time.Millisecond):
	}
	if owner := portOwner(port); owner != tun.pid {
		return fmt.Errorf("another program (pid %d) answers on cloudflared's metrics port %d", owner, port)
	}
	return nil
}

// portOwner is a variable for tests on platforms without a fake.
var portOwner = portOwnerPID

// maxLog caps a share's log (gate errors can be provoked from outside).
const maxLog = 10 << 20

// cappedLog writes to f until it holds max bytes, then drops the rest
// with one note.
type cappedLog struct {
	mu      sync.Mutex
	f       *os.File
	written int64
	max     int64
	full    bool
}

func newCappedLog(f *os.File, max int64) *cappedLog {
	l := &cappedLog{f: f, max: max}
	if fi, err := f.Stat(); err == nil {
		l.written = fi.Size()
	}
	return l
}

func (l *cappedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.full {
		return len(p), nil
	}
	if l.written+int64(len(p)) > l.max {
		l.full = true
		l.f.WriteString("---- log full; further lines dropped ----\n")
		return len(p), nil
	}
	n, err := l.f.Write(p)
	l.written += int64(n)
	return len(p), err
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
