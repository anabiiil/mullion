package frankenphp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"pm/internal/pmdir"
	"pm/internal/proc"
)

// Run is one site's FrankenPHP server as Ensure starts it.
type Run struct {
	Paths      pmdir.Paths
	Bin        string // the frankenphp executable
	Site       SiteConf
	ProjectDir string // the project root (worker mode runs artisan there)
	// Worker runs Laravel Octane's `octane:frankenphp` (handing it our
	// WorkerCaddyfile) instead of `frankenphp run` with our Caddyfile.
	Worker bool
	// PHPCLI is the argv prefix that runs artisan in worker mode:
	// [<bin>, "php-cli"].
	PHPCLI []string
	// Workers is how many workers Octane starts (--workers=N); 0 leaves
	// it to Octane ("auto"). Watch passes --watch: FrankenPHP's own
	// watcher then reloads the workers when the project's files change.
	// Both only count in worker mode (and in its restart hash).
	Workers int
	Watch   bool
}

// PidPath is the pid file of a site's FrankenPHP server.
func PidPath(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.PidsDir(), "franken-"+site+".pid")
}
func hashFile(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.PidsDir(), "franken-"+site+".hash")
}

// LogPath is the log file of a site's FrankenPHP server.
func LogPath(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.LogsDir(), "franken-"+site+".log")
}
func caddyfilePath(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.FrankenDir(), "sites", site, "Caddyfile")
}

// readyTimeout is how long a fresh server gets to open its port. A
// variable so tests can shorten it.
var readyTimeout = 30 * time.Second

// stopGrace is how long Stop waits after the polite kill before forcing
// it. A variable so tests can shorten it.
var stopGrace = 10 * time.Second

// Running reports whether the site's FrankenPHP server process is alive.
func Running(paths pmdir.Paths, site string) bool {
	pid := readInt(PidPath(paths, site))
	return pid > 0 && processAlive(pid)
}

// Ensure starts the site's FrankenPHP server, or restarts it when its
// configuration (Caddyfile, mode or binary) changed, and returns the port
// Caddy should proxy to.
func Ensure(r Run) (int, error) {
	port, err := ensure(r)
	if err != nil {
		// Callers only print this to the agent's stdout, and the UI shows
		// the log tail — so the reason itself must land in the log.
		reason := strings.SplitN(err.Error(), "\n", 2)[0]
		reason = strings.TrimSuffix(reason, " — last log lines:")
		if f, ferr := os.OpenFile(LogPath(r.Paths, r.Site.Name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); ferr == nil {
			fmt.Fprintf(f, "---- %s: mullion: %s ----\n", time.Now().Format(time.RFC3339), reason)
			f.Close()
		}
	}
	return port, err
}

func ensure(r Run) (int, error) {
	paths, site, port := r.Paths, r.Site.Name, r.Site.Port
	if site == "" || port <= 0 {
		return 0, fmt.Errorf("FrankenPHP server needs a site name and a port (got %q, %d)", site, port)
	}
	// Held across the check, the stop and the start: two Mullion
	// processes applying at once would otherwise both start a server and
	// lose track of one.
	lock, err := lockSite(paths, site)
	if err != nil {
		return 0, err
	}
	defer lock.unlock()

	conf := Caddyfile(r.Site)
	if r.Worker {
		conf = WorkerCaddyfile(r.Site)
	}
	hash := configHash(conf, r.Worker, r.Bin, r.Workers, r.Watch)
	// The port check guards against a recycled pid (after a reboot) that
	// merely looks alive.
	if Running(paths, site) && readString(hashFile(paths, site)) == hash && portListening(port) {
		return port, nil
	}
	stop(paths, site) // the old config, or a half-dead leftover

	confPath := caddyfilePath(paths, site)
	if err := os.MkdirAll(filepath.Dir(confPath), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(confPath, []byte(conf), 0o644); err != nil {
		return 0, err
	}
	// A server we just stopped can take a moment to let go of the port;
	// anything still on it after that is not ours, and the readiness
	// dial would mistake it for the new server.
	if !waitPortFree(port, 10*time.Second) {
		return 0, fmt.Errorf("port %d for %s's FrankenPHP server is in use by another program", port, site)
	}

	logPath := LogPath(paths, site)
	logStart := fileSize(logPath)
	err = launch(r, confPath, hash)
	if err != nil && r.Worker && r.Watch && noWatcherInLog(logPath, logStart) {
		// This FrankenPHP is built without the file watcher (its `nowatcher`
		// build tag: the worker's watch directive is refused). Auto reload
		// is a convenience, so the site comes up without it. The hash of
		// what was asked for stays recorded, so the next Ensure doesn't
		// restart the server over and over; WatchFallback says why.
		appendLog(logPath, "mullion: this FrankenPHP has no file watcher ("+watcherMissingMsg+"); starting `artisan octane:frankenphp` again without --watch")
		without := r
		without.Watch = false
		if waitPortFree(port, 10*time.Second) {
			err = launch(without, confPath, hash)
		}
		if err == nil {
			_ = os.WriteFile(noWatchFile(paths, site), []byte(watcherMissingReason+"\n"), 0o644)
		}
	} else if err == nil {
		_ = os.Remove(noWatchFile(paths, site))
	}
	if err != nil {
		return 0, err
	}
	return port, nil
}

// launch starts the site's server with r as it is and waits for its port,
// recording hash once it is up. The caller holds the site lock.
func launch(r Run, confPath, hash string) error {
	paths, site, port := r.Paths, r.Site.Name, r.Site.Port
	var argv []string
	env := withoutPHPIni(os.Environ())
	// Caddy reads XDG_* first on every OS: give each site its own data
	// and config folders, so this server never touches the main Caddy's
	// (its local CA, autosave.json) or another site's.
	siteDir := filepath.Dir(confPath)
	env = withVar(env, "XDG_DATA_HOME", filepath.Join(siteDir, "data"))
	env = withVar(env, "XDG_CONFIG_HOME", filepath.Join(siteDir, "config"))
	if r.Worker {
		cli := r.PHPCLI
		if len(cli) == 0 {
			cli = []string{r.Bin, "php-cli"}
		}
		argv = append(append([]string{}, cli...), "artisan", "octane:frankenphp",
			// Our Caddyfile, not Octane's stub: that one listens on every
			// interface and drops the scheme, watcher and prod settings.
			"--caddyfile="+confPath,
			"--host=127.0.0.1",
			"--port="+strconv.Itoa(port),
			"--admin-host=127.0.0.1",
			"--admin-port="+strconv.Itoa(port+1000),
			// Octane may offer to install or download things; nobody
			// can answer that prompt.
			"--no-interaction")
		if r.Workers > 0 {
			argv = append(argv, "--workers="+strconv.Itoa(r.Workers))
		}
		if r.Watch {
			argv = append(argv, "--watch")
		}
		// Octane looks for `frankenphp` on PATH before downloading its own.
		env = withPathPrefix(env, filepath.Dir(r.Bin))
		keys := make([]string, 0, len(r.Site.Env))
		for k := range r.Site.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			env = append(env, k+"="+r.Site.Env[k])
		}
	} else {
		argv = []string{r.Bin, "run", "--config", confPath, "--adapter", "caddyfile"}
	}

	logPath := LogPath(paths, site)
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()
	desc := "frankenphp run"
	if r.Worker {
		desc = "artisan octane:frankenphp"
	}
	fmt.Fprintf(logFile, "\n---- %s: mullion starting `%s` on 127.0.0.1:%d (FrankenPHP %s) ----\n",
		time.Now().Format(time.RFC3339), desc, port, filepath.Base(filepath.Dir(r.Bin)))

	cmd := proc.Quiet(argv[0], argv[1:]...)
	cmd.Dir = r.ProjectDir
	cmd.Env = env
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	// An invisible console, not none: under DETACHED_PROCESS (proc.Detach)
	// every console program it starts would pop a visible console window
	// on Windows.
	proc.DetachHiddenConsole(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting %s's FrankenPHP server: %w", site, err)
	}
	pid := cmd.Process.Pid
	// Reap it in the background and record how it ended: a server that
	// dies without a word otherwise leaves only the header line.
	exited := make(chan struct{})
	go func() {
		err := cmd.Wait()
		how := "exited (status 0)"
		if err != nil {
			how = err.Error()
		}
		if f, ferr := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o644); ferr == nil {
			fmt.Fprintf(f, "---- %s: `%s` %s ----\n", time.Now().Format(time.RFC3339), desc, how)
			f.Close()
		}
		close(exited)
	}()
	if err := os.WriteFile(PidPath(paths, site), []byte(strconv.Itoa(pid)), 0o644); err != nil {
		killTree(pid)
		return err
	}

	deadline := time.Now().Add(readyTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			removePidFile(paths, site, pid)
			return fmt.Errorf("%s's FrankenPHP server exited — last log lines:\n%s(full log: %s)",
				site, logTail(logPath), logPath)
		default:
		}
		if portListening(port) {
			// Recorded only once it is up: a failed start must not look
			// current to the next Ensure.
			if err := os.WriteFile(hashFile(paths, site), []byte(hash), 0o644); err != nil {
				return err
			}
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	killTree(pid)
	if !waitGone(pid, stopGrace) {
		forceKillTree(pid)
		waitGone(pid, 5*time.Second)
	}
	removePidFile(paths, site, pid)
	return fmt.Errorf("%s's FrankenPHP server did not open port %d within %s — last log lines:\n%s(full log: %s)",
		site, port, readyTimeout, logTail(logPath), logPath)
}

// reloadTimeout bounds the restart request: FrankenPHP answers once the
// workers are back, and a worker that boots slowly takes a few seconds.
const reloadTimeout = 30 * time.Second

// Reload restarts a running worker-mode site's workers, so they boot the
// application again from the files on disk. It asks the site's own admin
// endpoint on loopback (Octane is started with --admin-port=port+1000),
// the same restart `octane:reload` performs, without stopping the server:
// the process, its port and the connections it holds all stay.
func Reload(paths pmdir.Paths, site string, port int) error {
	if !Running(paths, site) {
		return fmt.Errorf("%s's FrankenPHP server is not running", site)
	}
	// Held so an Ensure that is restarting the server can't swap it
	// from under the request.
	lock, err := lockSite(paths, site)
	if err != nil {
		return err
	}
	defer lock.unlock()

	url := "http://127.0.0.1:" + strconv.Itoa(port+1000) + "/frankenphp/workers/restart"
	req, err := http.NewRequest(http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: reloadTimeout}).Do(req)
	if err != nil {
		return fmt.Errorf("reloading %s's workers: %w", site, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("reloading %s's workers: %s: %s", site, resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

// configHash identifies what a running server was started with. Worker
// count and watcher are part of it for worker mode only: a classic
// server's hash is what it always was, so an upgrade never restarts it.
func configHash(conf string, worker bool, bin string, workers int, watch bool) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00worker=%t\x00%s", conf, worker, bin)
	if worker {
		fmt.Fprintf(h, "\x00workers=%d\x00watch=%t", workers, watch)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// removePidFile removes the site's pid file only while it still holds
// pid, so a failed start never forgets a server someone else started.
func removePidFile(paths pmdir.Paths, site string, pid int) {
	if readInt(PidPath(paths, site)) == pid {
		_ = os.Remove(PidPath(paths, site))
	}
}

// Stop terminates one site's FrankenPHP server (no-op when not running)
// and waits briefly for it to go.
func Stop(paths pmdir.Paths, site string) {
	lock, err := lockSite(paths, site)
	if err == nil {
		defer lock.unlock()
	}
	// Without the lock (a holder that hangs) stopping anyway beats
	// leaving the server up.
	stop(paths, site)
}

// isFrankenPID reports whether pid is a FrankenPHP process. A variable
// so tests with a fake (shell script) server can accept theirs.
var isFrankenPID = func(pid int) bool { return isFrankenName(processName(pid)) }

// isFrankenName reports whether a process name (`ps -o comm=` on unix,
// tasklist's image name on Windows) is a frankenphp executable. Only the
// base name counts: the binary lives in a folder that is also called
// frankenphp. Worker mode's root process is `frankenphp php-cli`, too.
func isFrankenName(name string) bool {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return strings.Contains(strings.ToLower(name), "frankenphp")
}

func stop(paths pmdir.Paths, site string) {
	// A pid file that outlived a reboot can name an unrelated process
	// that now has the same pid: only a frankenphp one is killed.
	if pid := readInt(PidPath(paths, site)); pid > 0 && processAlive(pid) && isFrankenPID(pid) {
		killTree(pid)
		if !waitGone(pid, stopGrace) {
			// It ignored the polite kill: force it, so the pid file never
			// goes while the server still holds the port.
			forceKillTree(pid)
			waitGone(pid, 5*time.Second)
		}
	}
	_ = os.Remove(PidPath(paths, site))
	_ = os.Remove(hashFile(paths, site))
	_ = os.Remove(noWatchFile(paths, site))
}

// waitGone waits up to timeout for pid to exit and reports whether it did.
func waitGone(pid int, timeout time.Duration) bool {
	for deadline := time.Now().Add(timeout); processAlive(pid); {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return true
}

// StopAll terminates every managed FrankenPHP server.
func StopAll(paths pmdir.Paths) {
	for _, site := range Sites(paths) {
		Stop(paths, site)
	}
}

// Sites lists the sites that have a FrankenPHP pid file (running, or
// left over from a server that died).
func Sites(paths pmdir.Paths) []string {
	entries, err := os.ReadDir(paths.PidsDir())
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "franken-") && strings.HasSuffix(name, ".pid") {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(name, "franken-"), ".pid"))
		}
	}
	return out
}

// AssignPort returns the first FrankenPHP port from 44001 not in used.
func AssignPort(used map[int]bool) int {
	for p := 44001; ; p++ {
		if !used[p] {
			return p
		}
	}
}

// withVar sets key=val in env, replacing any existing value.
func withVar(env []string, key, val string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !strings.EqualFold(k, key) {
			out = append(out, kv)
		}
	}
	return append(out, key+"="+val)
}

// withPathPrefix puts dir first on PATH (matched case-insensitively:
// Windows spells it Path).
func withPathPrefix(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	found := false
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if strings.EqualFold(k, "PATH") {
			if found {
				continue
			}
			found = true
			if v != "" {
				dir += string(os.PathListSeparator) + v
			}
			out = append(out, k+"="+dir)
			continue
		}
		out = append(out, kv)
	}
	if !found {
		out = append(out, "PATH="+dir)
	}
	return out
}

func waitPortFree(port int, timeout time.Duration) bool {
	for deadline := time.Now().Add(timeout); ; {
		if !portListening(port) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// portListening dials the loopback port we told the server to bind.
func portListening(port int) bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 500*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func readString(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func readInt(path string) int {
	n, err := strconv.Atoi(readString(path))
	if err != nil {
		return 0
	}
	return n
}

func logTail(path string) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	return "  " + strings.Join(lines, "\n  ") + "\n"
}
