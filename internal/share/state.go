package share

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"pm/internal/pmdir"
)

// State is a share as other Mullion processes see it, in
// <Home>/shares/<site>.json (0600 in a 0700 folder). The password is
// kept only while the share lives, so the panel can show it again; the
// file goes when the share ends.
type State struct {
	Site      string    `json:"site"`
	SiteHost  string    `json:"siteHost,omitempty"`
	URL       string    `json:"url,omitempty"` // public URL, once the tunnel is up
	Password  string    `json:"password,omitempty"`
	Open      []string  `json:"open,omitempty"`
	Expires   time.Time `json:"expires"`
	Started   time.Time `json:"started"`
	PID       int       `json:"pid"`                 // the gate (mullion share-serve)
	TunnelPID int       `json:"tunnelPid,omitempty"` // its cloudflared
	GatePort  int       `json:"gatePort,omitempty"`
	Status    string    `json:"status"`          // StatusStarting, StatusReady
	Error     string    `json:"error,omitempty"` // why the share failed or ended early
	Note      string    `json:"note,omitempty"`  // shown with the link (DNS not confirmed)
}

const (
	StatusStarting = "starting"
	StatusReady    = "ready"
	StatusFailed   = "failed"
)

// MaxDuration is the longest a share may run from now (Extend's cap).
const MaxDuration = 24 * time.Hour

// sweepGrace is how long a gate may outlive its share's end before
// Sweep kills it (it normally exits within a second).
const sweepGrace = time.Minute

// failedKeep is how long Sweep keeps a failed share's file after its
// gate is gone.
const failedKeep = 10 * time.Minute

var siteRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

func checkSite(site string) error {
	if !siteRe.MatchString(site) {
		return fmt.Errorf("share: %q is not a site name", site)
	}
	return nil
}

func statePath(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.SharesDir(), site+".json")
}

// Load reads one share's state; os.IsNotExist(err) when it isn't shared.
func Load(paths pmdir.Paths, site string) (State, error) {
	if err := checkSite(site); err != nil {
		return State{}, err
	}
	data, err := os.ReadFile(statePath(paths, site))
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, fmt.Errorf("reading %s: %w", statePath(paths, site), err)
	}
	if st.Site != site {
		return State{}, fmt.Errorf("%s names another site (%q)", statePath(paths, site), st.Site)
	}
	return st, nil
}

// List reads every share's state, by site name. Unreadable files are
// skipped.
func List(paths pmdir.Paths) []State {
	entries, err := os.ReadDir(paths.SharesDir())
	if err != nil {
		return nil
	}
	var out []State
	for _, e := range entries {
		site, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() || checkSite(site) != nil {
			continue
		}
		if st, err := Load(paths, site); err == nil {
			out = append(out, st)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Site < out[j].Site })
	return out
}

// save writes st atomically (a temp file renamed over the old one).
func save(paths pmdir.Paths, st State) error {
	if err := checkSite(st.Site); err != nil {
		return err
	}
	dir := paths.SharesDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+st.Site+"-*.tmp") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), statePath(paths, st.Site))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// update changes a share's state file only while it exists and still
// belongs to gate pid: a share stopped meanwhile stays stopped.
func update(paths pmdir.Paths, site string, pid int, change func(*State)) error {
	st, err := Load(paths, site)
	if err != nil {
		return err
	}
	if st.PID != pid {
		return fmt.Errorf("the share of %s belongs to another process", site)
	}
	change(&st)
	return save(paths, st)
}

// removeIfOwned deletes the state file when it still names gate pid.
func removeIfOwned(paths pmdir.Paths, site string, pid int) {
	if st, err := Load(paths, site); err == nil && st.PID == pid {
		_ = os.Remove(statePath(paths, site))
	}
}

// Process checks, variables so tests can fake them.
var (
	aliveFn      = processAlive
	nameFn       = processName
	killGateFn   = killGate
	killTunnelFn = killTunnel
)

// stopWait is how long Stop lets a gate end itself before killing it.
var stopWait = 5 * time.Second

// gateAlive reports whether pid is alive and a Mullion process: a pid
// file that outlived a reboot can name an unrelated program.
func gateAlive(pid int) bool { return pid > 0 && aliveFn(pid) && isGateName(nameFn(pid)) }

// shareAlive is gateAlive plus, once the state names the gate's port,
// a listener on it: a stale file whose pid now belongs to another
// Mullion process (the tray, the panel) doesn't count as a live share.
func shareAlive(st State) bool {
	if !gateAlive(st.PID) {
		return false
	}
	if st.GatePort <= 0 {
		return true
	}
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(st.GatePort), time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// tunnelAlive reports whether pid is alive and is Mullion's own
// cloudflared, compared by full executable path: a recycled pid may
// belong to the user's own cloudflared.
func tunnelAlive(paths pmdir.Paths, pid int) bool {
	return pid > 0 && aliveFn(pid) && samePath(nameFn(pid), cloudflaredPath(paths, runtime.GOOS))
}

// samePath compares two executable paths after resolving symlinks
// (/var → /private/var on macOS), case-insensitively on Windows.
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	norm := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return filepath.Clean(p)
	}
	a, b = norm(a), norm(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// baseName is a process name without its folder and ".exe", lowercased.
func baseName(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(name), ".exe")
}

// ownExe is this executable's base name: a test binary runs as the gate
// in tests, and a renamed Mullion still recognises its own gates.
var ownExe = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return baseName(exe)
}()

func isGateName(name string) bool {
	b := baseName(name)
	return b != "" && (strings.Contains(b, "mullion") || b == ownExe)
}

// Stop ends a share: it removes the state file (the gate notices within
// a second, closes its tunnel and exits), waits for the gate, and kills
// what is left — each pid only after checking it is still a Mullion gate
// or a cloudflared. Stopping a site that isn't shared is not an error.
func Stop(paths pmdir.Paths, site string) error {
	st, err := Load(paths, site)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		if checkSite(site) != nil {
			return err
		}
		_ = os.Remove(statePath(paths, site)) // unreadable: nothing to ask
		return nil
	}
	// Decided before the file goes: after a reboot the pid may belong
	// to another Mullion process (the agent), which has no gate port.
	alive := shareAlive(st)
	if err := os.Remove(statePath(paths, site)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if alive {
		end(paths, st, stopWait)
	} else if tunnelAlive(paths, st.TunnelPID) {
		killTunnelFn(st.TunnelPID)
	}
	return nil
}

// end waits up to wait for the share's gate to exit, then kills it and
// its tunnel if still there. A gate in this very process (Stop called
// from inside it) is never waited for or killed: it ends itself.
func end(paths pmdir.Paths, st State, wait time.Duration) {
	if st.PID == os.Getpid() {
		return
	}
	for deadline := time.Now().Add(wait); gateAlive(st.PID) && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	if gateAlive(st.PID) {
		killGateFn(st.PID)
	}
	if tunnelAlive(paths, st.TunnelPID) {
		killTunnelFn(st.TunnelPID)
	}
}

// Extend moves a live share's end to until (at most MaxDuration from
// now). The gate reads the new time from the state file within a second.
func Extend(paths pmdir.Paths, site string, until time.Time) error {
	if err := checkSite(site); err != nil {
		return err
	}
	until = until.Round(0)
	now := time.Now()
	if !until.After(now) {
		return errors.New("the new end time has passed")
	}
	if until.After(now.Add(MaxDuration)) {
		return fmt.Errorf("a share can run for at most %s from now", MaxDuration)
	}
	st, err := Load(paths, site)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s is not shared", site)
		}
		return err
	}
	if !shareAlive(st) {
		return fmt.Errorf("the share of %s is no longer running", site)
	}
	st.Expires = until
	return save(paths, st)
}

// Sweep ends the shares whose gate is gone (killing an orphaned
// cloudflared) or that outlived their end, and returns their sites. The
// agent and every `mullion share` command run it.
func Sweep(paths pmdir.Paths) []string {
	var swept []string
	now := time.Now()
	for _, st := range List(paths) {
		switch {
		case !shareAlive(st):
			if tunnelAlive(paths, st.TunnelPID) {
				killTunnelFn(st.TunnelPID)
			}
			// A failure stays a while (its password is cleared), so the
			// panel or `mullion share list` can still say why.
			if st.Status == StatusFailed {
				if fi, err := os.Stat(statePath(paths, st.Site)); err == nil && now.Sub(fi.ModTime()) < failedKeep {
					continue
				}
			}
		case now.After(st.Expires.Add(sweepGrace)):
			end(paths, st, 0)
		default:
			continue
		}
		removeIfOwned(paths, st.Site, st.PID)
		swept = append(swept, st.Site)
	}
	// Temp files of a save that was killed half way may hold a password.
	if entries, err := os.ReadDir(paths.SharesDir()); err == nil {
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") || !strings.HasSuffix(e.Name(), ".tmp") {
				continue
			}
			if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > time.Minute {
				_ = os.Remove(filepath.Join(paths.SharesDir(), e.Name()))
			}
		}
	}
	return swept
}

// ProcessAlive reports whether a process runs, for callers that follow
// the process that started a share.
func ProcessAlive(pid int) bool { return pid > 0 && processAlive(pid) }

// PortOwner is the pid listening on a loopback TCP port, or 0 when
// unknown (another user's process reads as 0).
func PortOwner(port int) int { return portOwnerPID(port) }

// ProcessPath is a process's executable as the share package sees it
// (full path on macOS and Windows), or "".
func ProcessPath(pid int) string { return nameFn(pid) }

// SamePath compares two executable paths, links resolved (and case-
// insensitively on Windows).
func SamePath(a, b string) bool { return samePath(a, b) }
