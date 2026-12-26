package app

// Sharing a site through a temporary public link (internal/share does
// the gate, the tunnel and the state files). This file is the policy
// both the CLI and the panel go through: which sites may be shared, the
// password and duration rules, the open-path confirmation, the warnings,
// and starting the hidden `mullion share-serve` process that runs one
// share. The password reaches that process on its standard input only —
// never in its command line or environment, which other local users can
// read.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"pm/internal/agent"
	"pm/internal/caddy"
	"pm/internal/config"
	"pm/internal/detect"
	"pm/internal/frankenphp"
	"pm/internal/pmdir"
	"pm/internal/proc"
	"pm/internal/share"
)

// ErrToolSite refuses sharing one of Mullion's own tool sites
// (phpMyAdmin, Adminer, phpRedisAdmin, mongo-express, pgAdmin, the Mail
// inbox): they are logged in to the databases.
var ErrToolSite = errors.New("Mullion's own tool sites can't be shared: they are logged in to your databases")

// ShareInput is what a share is started with.
type ShareInput struct {
	Site     string
	Duration time.Duration
	Password string   // "" = generate one
	Open     []string // exact paths or "/prefix/*" that skip the password
	// AcceptOpenPathRisk confirms open paths on a site that routes by
	// query string (see share.OpenPathRisk).
	AcceptOpenPathRisk bool
	// AcceptExposedFiles confirms sharing a web root that holds files
	// usually kept private (see ExposedFilesError).
	AcceptExposedFiles bool
}

// ShareView is a share as the CLI and the panel show it. Password is
// only filled by StartShare and ShareOf, never by Shares.
type ShareView struct {
	Site     string    `json:"site"`
	Host     string    `json:"host,omitempty"`
	URL      string    `json:"url,omitempty"`
	Password string    `json:"password,omitempty"`
	Open     []string  `json:"open,omitempty"`
	Started  time.Time `json:"started"`
	Expires  time.Time `json:"expires"`
	Status   string    `json:"status"`
	Note     string    `json:"note,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// OpenPathRiskError asks for confirmation before open paths on a site
// whose framework routes by query string.
type OpenPathRiskError struct {
	Framework string
	Reason    string
}

func (e *OpenPathRiskError) Error() string {
	return "open paths on a " + e.Framework + " site need confirmation: " + e.Reason
}

// MinShareDuration is the shortest share.
const MinShareDuration = time.Minute

// sharePasswordAlphabet has no characters that read alike (0/O/o, 1/l/I).
const sharePasswordAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// GenerateSharePassword returns 16 random characters from an unambiguous
// alphabet, in groups of four for reading aloud or typing on a phone
// (about 92 bits).
func GenerateSharePassword() string {
	var b strings.Builder
	max := big.NewInt(int64(len(sharePasswordAlphabet)))
	for i := 0; i < 16; i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic("crypto/rand failed: " + err.Error())
		}
		b.WriteByte(sharePasswordAlphabet[n.Int64()])
	}
	return b.String()
}

// The outside steps of a share, variables so tests never start Caddy,
// download cloudflared or spawn a process.
var (
	// shareEnsureServing brings Caddy (and the site's own server) up when
	// they aren't, as opening the site would. A sleeping dev server wakes
	// through Caddy by itself.
	shareEnsureServing = func(a *App, s config.Site) error {
		if !caddy.Running() {
			if err := caddy.EnsureInstalled(context.Background(), a.Paths); err != nil {
				return err
			}
			if err := a.Apply(); err != nil {
				return err
			}
		} else if s.OnFranken() && !frankenphp.Running(a.Paths, s.Name) {
			if err := a.Apply(); err != nil {
				return err
			}
		}
		if err := checkOurCaddy(a, s.Secure); err != nil {
			return err
		}
		// The agent sweeps shares every minute; Apply starts it only
		// when a site needs it.
		return agent.Ensure(a.Paths)
	}
	shareEnsureCloudflared = func(ctx context.Context, a *App, progress func(string)) error {
		_, err := share.EnsureCloudflared(ctx, a.Paths, progress)
		return err
	}
	// shareUpstream is Mullion's Caddy for the site. Mullion's own
	// Caddyfile is not changed for sharing.
	shareUpstream = func(secure bool) string {
		if secure {
			return "127.0.0.1:443"
		}
		return "127.0.0.1:80"
	}
	shareExe        = os.Executable
	spawnShareServe = realSpawnShareServe
	sharePoll       = 150 * time.Millisecond
	// shareStartTimeout bounds the wait for a started share-serve
	// (cloudflared is already installed by then; Serve gives up on the
	// tunnel after a minute and on DNS after 30 s).
	shareStartTimeout = 3 * time.Minute
)

// sharePayload is what share-serve reads on its standard input. The
// host, scheme and upstream are not in it: share-serve works them out
// from Mullion's own state, so the payload can't point the gate
// anywhere else.
type sharePayload struct {
	Site     string    `json:"site"`
	Password string    `json:"password"`
	Open     []string  `json:"open,omitempty"`
	Expires  time.Time `json:"expires"`
	// Starter is the process waiting for the link; the share ends if it
	// dies, or the start is stopped, before the link is ready.
	Starter int `json:"starter,omitempty"`
}

// shareChild is a started share-serve process.
type shareChild struct {
	pid    int
	exited <-chan struct{}
	kill   func()
}

// IsToolSite reports whether the named site is one of Mullion's own
// tools.
func (a *App) IsToolSite(name string) bool {
	s := a.State.FindSite(name)
	return s != nil && a.isToolSite(*s)
}

// isToolSite decides by what a site is: one of the tools' fixed names,
// or a folder inside Mullion's home (where every tool is installed),
// links resolved.
func (a *App) isToolSite(s config.Site) bool {
	if containsFold(mullionSiteNames, s.Name) {
		return true
	}
	home := a.Paths.Home
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	dir := s.Path
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return insideDir(strings.ToLower(dir), strings.ToLower(home))
}

// shareSite finds a site that may be shared.
func (a *App) shareSite(name string) (config.Site, error) {
	s := a.State.FindSite(name)
	if s == nil {
		return config.Site{}, fmt.Errorf("no site named %q", name)
	}
	if a.isToolSite(*s) {
		return config.Site{}, fmt.Errorf("%s: %w", s.Name, ErrToolSite)
	}
	return *s, nil
}

// CheckSharePassword applies the rules for a password the user chose.
func CheckSharePassword(p string) error {
	if utf8.RuneCountInString(p) < share.MinPasswordLen {
		return fmt.Errorf("the password must have at least %d characters", share.MinPasswordLen)
	}
	if len(p) > 256 {
		return errors.New("the password is too long (256 bytes at most)")
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return errors.New("the password can't contain control characters")
		}
	}
	return nil
}

func cleanOpenPaths(in []string) []string {
	var out []string
	for _, p := range in {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ShareWarnings lists what the user should know before sharing the site:
// debug error pages, and a Vite dev server whose assets only load on
// this machine.
func (a *App) ShareWarnings(name string) []string {
	s := a.State.FindSite(name)
	if s == nil {
		return nil
	}
	var out []string
	if !s.ProdMode() && envDebugOn(s.Path) {
		out = append(out, "APP_DEBUG=true in .env: error pages show your code and configuration (database passwords included) to whoever has the link. Set APP_DEBUG=false while it is shared.")
	}
	if detect.Project(s.Path).Framework == "Laravel" {
		if _, err := os.Lstat(filepath.Join(s.Path, "public", "hot")); err == nil {
			out = append(out, "A Vite dev server is running for this site (public/hot): its scripts and styles load from this machine only, so visitors get an unstyled page. Run `npm run build` and stop the dev server first.")
		}
	}
	return append(out, a.moreWarnings(*s)...)
}

// envDebugOn reports whether the project's .env turns APP_DEBUG on (its
// last assignment wins, as in phpdotenv).
func envDebugOn(dir string) bool {
	switch strings.ToLower(shareEnvValue(dir, "APP_DEBUG", ".env")) {
	case "true", "1", "on", "yes", "(true)":
		return true
	}
	return false
}

func viewOf(st share.State, withPassword bool) ShareView {
	v := ShareView{Site: st.Site, Host: st.SiteHost, URL: st.URL, Open: st.Open, Started: st.Started,
		Expires: st.Expires, Status: st.Status, Note: st.Note, Error: st.Error}
	if withPassword {
		v.Password = st.Password
	}
	return v
}

// Shares lists every share without passwords, sweeping the dead ones now
// and then. A failed share stays listed for a while (share.Sweep keeps
// it), so whoever asks learns why it stopped.
func (a *App) Shares() []ShareView {
	sweepSometimes(a.Paths)
	out := []ShareView{}
	for _, st := range share.List(a.Paths) {
		out = append(out, viewOf(st, false))
	}
	return out
}

// sweepSometimes sweeps at most every 30 s per process: the panel asks
// for the list every few seconds, and a sweep looks at processes and
// ports (tasklist on Windows). The agent sweeps every minute anyway.
var (
	sweepMu   sync.Mutex
	lastSweep time.Time
)

func sweepSometimes(paths pmdir.Paths) {
	sweepMu.Lock()
	due := time.Since(lastSweep) > 30*time.Second
	if due {
		lastSweep = time.Now()
	}
	sweepMu.Unlock()
	if due {
		share.Sweep(paths)
	}
}

// ShareOf is one site's share, password included.
func (a *App) ShareOf(name string) (ShareView, bool) {
	st, err := share.Load(a.Paths, config.Slugify(name))
	if err != nil {
		return ShareView{}, false
	}
	return viewOf(st, true), true
}

// siteShared reports whether the site has a share, or one starting.
func (a *App) siteShared(name string) bool {
	st, err := share.Load(a.Paths, config.Slugify(name))
	return err == nil && st.Status != share.StatusFailed || a.ShareStarting(name)
}

// StopShare ends a site's share; a site that isn't shared is fine.
func (a *App) StopShare(name string) error {
	name = config.Slugify(name)
	if name == "" {
		return nil
	}
	// A start still in its slow steps (Caddy, the download) is cancelled
	// by removing its marker; one with a process is stopped below too.
	_ = os.Remove(startMarkPath(a.Paths, name))
	return share.Stop(a.Paths, name)
}

// StopAllShares ends every share (mullion stop, a TLD change, uninstall).
func (a *App) StopAllShares() {
	if entries, err := os.ReadDir(a.Paths.SharesDir()); err == nil {
		for _, e := range entries {
			if site, ok := strings.CutSuffix(e.Name(), ".starting"); ok {
				_ = os.Remove(startMarkPath(a.Paths, site))
			}
		}
	}
	for _, st := range share.List(a.Paths) {
		_ = share.Stop(a.Paths, st.Site)
	}
}

// ExtendShare moves a live share's end by `by`, within the package's cap
// (share.MaxDuration from now).
func (a *App) ExtendShare(name string, by time.Duration) (ShareView, error) {
	name = config.Slugify(name)
	if by <= 0 {
		return ShareView{}, errors.New("extend by a positive duration")
	}
	unlock, err := lockFor(a.Paths, name, "extend")
	if err != nil {
		return ShareView{}, err
	}
	defer unlock()
	st, err := share.Load(a.Paths, name)
	if err != nil {
		if os.IsNotExist(err) {
			return ShareView{}, fmt.Errorf("%s is not shared", name)
		}
		return ShareView{}, err
	}
	if st.Status != share.StatusReady {
		return ShareView{}, fmt.Errorf("the share of %s is still starting; extend it once it is up", name)
	}
	until := st.Expires.Add(by)
	if limit := time.Now().Add(share.MaxDuration); until.After(limit) {
		return ShareView{}, fmt.Errorf("a share can run for at most %s from now (until %s)", fmtHours(share.MaxDuration), limit.Format("15:04"))
	}
	if err := share.Extend(a.Paths, name, until); err != nil {
		return ShareView{}, err
	}
	st.Expires = until.Round(0)
	return viewOf(st, false), nil
}

func fmtHours(d time.Duration) string {
	return fmt.Sprintf("%d hours", int(d.Hours()))
}

// StartShare publishes a site through a temporary public link and waits
// until the link works (or the share failed). Progress (a.Progress)
// reports the steps, including cloudflared's download on first use.
// Cancelling ctx stops the share.
func (a *App) StartShare(ctx context.Context, in ShareInput) (ShareView, error) {
	share.Sweep(a.Paths)
	s, err := a.shareSite(in.Site)
	if err != nil {
		return ShareView{}, err
	}
	if a.UpRunning(s.Name) {
		return ShareView{}, fmt.Errorf("%s is being set up by `mullion up`; share it once that has finished", s.Name)
	}
	if err := a.checkServedFolders(s); err != nil {
		return ShareView{}, err
	}
	switch {
	case in.Duration < MinShareDuration:
		return ShareView{}, fmt.Errorf("a share must last at least %s", MinShareDuration)
	case in.Duration > share.MaxDuration:
		return ShareView{}, fmt.Errorf("a share can last at most %s", fmtHours(share.MaxDuration))
	}
	password := in.Password
	if password == "" {
		password = GenerateSharePassword()
	} else if err := CheckSharePassword(password); err != nil {
		return ShareView{}, err
	}
	open := cleanOpenPaths(in.Open)
	if len(open) > 0 && !in.AcceptOpenPathRisk {
		fw := detect.Project(s.Path).Framework
		if reason := share.OpenPathRisk(fw); reason != "" {
			return ShareView{}, &OpenPathRiskError{Framework: fw, Reason: reason}
		}
	}
	if !in.AcceptExposedFiles {
		root := servedRootOf(s)
		if files := exposedFiles(root); len(files) > 0 {
			return ShareView{}, &ExposedFilesError{Root: root, Files: files}
		}
	}
	// From here a start of this site is on record: a second one is
	// refused, and Stop cancels this one.
	release, err := claimStart(a.Paths, s.Name)
	if err != nil {
		return ShareView{}, err
	}
	defer release()
	if st, err := share.Load(a.Paths, s.Name); err == nil {
		if st.Status != share.StatusFailed {
			return ShareView{}, fmt.Errorf("%s is already shared%s; stop that share or extend it", s.Name, urlSuffix(st.URL))
		}
		_ = share.Stop(a.Paths, s.Name) // a failed one's leftovers
	}

	opts := a.shareOptions(s, password, open, time.Now().Add(in.Duration))
	// The gate's own checks (password, open paths, the local CA for an
	// HTTPS site), here so a mistake is reported instead of a child that
	// dies before writing any state.
	if _, err := share.NewGate(opts); err != nil {
		return ShareView{}, err
	}

	a.progress("Making sure " + opts.SiteHost + " is being served…")
	if err := shareEnsureServing(a, s); err != nil {
		return ShareView{}, fmt.Errorf("starting the site: %w", err)
	}
	a.progress("Checking cloudflared…")
	if err := shareEnsureCloudflared(ctx, a, a.progress); err != nil {
		return ShareView{}, fmt.Errorf("getting cloudflared: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return ShareView{}, err
	}
	if !startHeld(a.Paths, s.Name) {
		return ShareView{}, errStartStopped
	}

	// The time starts now, after a first share's download.
	expires := time.Now().Add(in.Duration).Round(0)
	payload, err := json.Marshal(sharePayload{Site: s.Name, Password: password, Open: open, Expires: expires, Starter: os.Getpid()})
	if err != nil {
		return ShareView{}, err
	}
	a.progress("Opening the tunnel through Cloudflare…")
	child, err := spawnShareServe(a, s.Name, payload)
	if err != nil {
		return ShareView{}, fmt.Errorf("starting the share: %w", err)
	}
	v, err := a.waitShare(ctx, s.Name, child)
	if err != nil {
		return v, err
	}
	// The time starts when the link works: the tunnel can take half a
	// minute to come up.
	if until := time.Now().Add(in.Duration).Round(0); until.Sub(v.Expires) > time.Second {
		if err := share.Extend(a.Paths, s.Name, until); err == nil {
			v.Expires = until
		}
	}
	return v, nil
}

// checkOurCaddy makes sure the server the gate will talk to is Mullion's
// Caddy: the one on the admin port runs Mullion's config, and the
// process on the site's port (when this user can see it) is Mullion's
// caddy program. Another web server there would be published instead.
func checkOurCaddy(a *App, secure bool) error {
	if !caddy.ServingOurs(a.Paths) {
		return errors.New("the Caddy running on this machine isn't serving Mullion's sites; run `mullion start` first")
	}
	port := 80
	if secure {
		port = 443
	}
	if pid := share.PortOwner(port); pid > 0 {
		if exe := share.ProcessPath(pid); exe != "" && !share.SamePath(exe, a.Paths.CaddyExe()) {
			return fmt.Errorf("port %d belongs to another program (%s), not Mullion's Caddy; a share would publish that program", port, exe)
		}
	}
	return nil
}

func urlSuffix(u string) string {
	if u == "" {
		return ""
	}
	return " at " + u
}

// shareOptions are the gate's options for a site, worked out from
// Mullion's state.
func (a *App) shareOptions(s config.Site, password string, open []string, expires time.Time) share.Options {
	return share.Options{Site: s.Name, SiteHost: a.State.Host(s), Secure: s.Secure, Upstream: shareUpstream(s.Secure),
		Password: password, Open: open, Expires: expires, HideDotFiles: servedRootOf(s) != ""}
}

// waitShare follows a started share-serve through its state file until
// the share is ready or failed. Only a state written by this child
// counts: a stale file of an earlier share is ignored.
func (a *App) waitShare(ctx context.Context, site string, child *shareChild) (ShareView, error) {
	t := time.NewTicker(sharePoll)
	defer t.Stop()
	deadline := time.Now().Add(shareStartTimeout)
	tunnelSeen := false
	// Only a share this child owns is stopped: a failed or cancelled
	// start must never end another one of the same site.
	stopMine := func() {
		if st, err := share.Load(a.Paths, site); err == nil && st.PID == child.pid {
			_ = share.Stop(a.Paths, site)
		}
	}
	giveUp := func() {
		stopMine()
		child.kill()
	}
	for {
		st, err := share.Load(a.Paths, site)
		mine := err == nil && st.PID == child.pid
		if mine {
			switch st.Status {
			case share.StatusReady:
				return viewOf(st, true), nil
			case share.StatusFailed:
				child.kill()
				return ShareView{}, fmt.Errorf("the share failed: %s", st.Error)
			}
			if st.TunnelPID > 0 && !tunnelSeen {
				tunnelSeen = true
				a.progress("Waiting for Cloudflare to publish the address…")
			}
		}
		if !startHeld(a.Paths, site) {
			giveUp()
			return ShareView{}, errStartStopped
		}
		select {
		case <-ctx.Done():
			giveUp()
			return ShareView{}, ctx.Err()
		case <-child.exited:
			// One more look: it may have written its answer and exited.
			if st, err := share.Load(a.Paths, site); err == nil && st.PID == child.pid {
				if st.Status == share.StatusReady {
					return viewOf(st, true), nil
				}
				if st.Status == share.StatusFailed {
					return ShareView{}, fmt.Errorf("the share failed: %s", st.Error)
				}
			}
			stopMine()
			return ShareView{}, fmt.Errorf("the share process exited before the link was ready: %s", a.shareStartFailure(site))
		case <-t.C:
		}
		if time.Now().After(deadline) {
			giveUp()
			return ShareView{}, fmt.Errorf("the share did not come up within %s (log: %s)", shareStartTimeout, share.LogPath(a.Paths, site))
		}
	}
}

// shareStartLog keeps share-serve's own standard error, for failures
// before the share's log exists.
func shareStartLog(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.LogsDir(), "share-"+site+"-start.log")
}

// shareStartFailure is the best explanation of a share-serve that died:
// the tail of its standard error, else of the share's log.
func (a *App) shareStartFailure(site string) string {
	for _, p := range []string{shareStartLog(a.Paths, site), share.LogPath(a.Paths, site)} {
		if t := tailText(p, 600); t != "" {
			return t
		}
	}
	return "no reason was logged"
}

func tailText(path string, max int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > max {
		f.Seek(-max, io.SeekEnd)
	}
	data, _ := io.ReadAll(io.LimitReader(f, max))
	return strings.TrimSpace(strings.ToValidUTF8(string(data), "?"))
}

// realSpawnShareServe starts `mullion share-serve` detached from the
// caller (it outlives the panel and the terminal), with the payload on
// its standard input and its standard error in the start log.
func realSpawnShareServe(a *App, site string, payload []byte) (*shareChild, error) {
	exe, err := shareExe()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(a.Paths.LogsDir(), 0o755); err != nil {
		return nil, err
	}
	logf, err := os.OpenFile(shareStartLog(a.Paths, site), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	cmd := exec.Command(exe, "share-serve")
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.Dir = a.Paths.Home
	proc.DetachHiddenConsole(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	// Reaped whenever it ends, so a long-lived panel keeps no zombie (a
	// zombie would still look alive to share.Stop).
	go func() {
		cmd.Wait()
		close(exited)
	}()
	return &shareChild{pid: cmd.Process.Pid, exited: exited, kill: func() { _ = cmd.Process.Kill() }}, nil
}

// ServeShare is the hidden `mullion share-serve`: it reads the payload
// from r, works out the site's host and upstream from Mullion's state
// (refusing tool sites again), and runs the share until it ends.
func (a *App) ServeShare(ctx context.Context, r io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(r, 64<<10))
	if err != nil {
		return err
	}
	var p sharePayload
	if err := json.Unmarshal(data, &p); err != nil {
		return fmt.Errorf("share-serve reads its options as JSON on standard input: %w", err)
	}
	s, err := a.shareSite(p.Site)
	if err != nil {
		return err
	}
	if err := a.checkServedFolders(s); err != nil {
		return err
	}
	if err := CheckSharePassword(p.Password); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go watchStarter(ctx, cancel, a.Paths, s.Name, p.Starter, 500*time.Millisecond)
	return share.Serve(ctx, a.Paths, a.shareOptions(s, p.Password, p.Open, p.Expires))
}
