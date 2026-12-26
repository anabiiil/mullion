package app

// The guards around a share: the "starting" marker that makes a start
// stoppable before its process exists (and keeps a second start out),
// the check of the folder that is really served, the files in it that
// shouldn't go public, and the extra warnings.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"pm/internal/caddy"
	"pm/internal/config"
	"pm/internal/detect"
	"pm/internal/pmdir"
	"pm/internal/share"
)

// ── the start marker ──

// startMarkPath is <Home>/shares/<site>.starting: it exists while a
// start runs, names the starting process, and is removed by the start
// when it ends or by Stop to cancel it.
func startMarkPath(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.SharesDir(), site+".starting")
}

type startMark struct {
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
}

func readStartMark(paths pmdir.Paths, site string) (startMark, bool) {
	data, err := os.ReadFile(startMarkPath(paths, site))
	if err != nil {
		return startMark{}, false
	}
	var m startMark
	if json.Unmarshal(data, &m) != nil {
		return startMark{}, true
	}
	return m, true
}

// claimStart creates the marker, or says a start of the site already
// runs. A marker whose process is gone is taken over.
func claimStart(paths pmdir.Paths, site string) (release func(), err error) {
	if err := os.MkdirAll(paths.SharesDir(), 0o700); err != nil {
		return nil, err
	}
	p := startMarkPath(paths, site)
	data, _ := json.Marshal(startMark{PID: os.Getpid(), Started: time.Now()})
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, werr := f.Write(data)
			f.Close()
			if werr != nil {
				os.Remove(p)
				return nil, werr
			}
			return func() {
				if m, ok := readStartMark(paths, site); ok && m.PID == os.Getpid() {
					os.Remove(p)
				}
			}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if m, ok := readStartMark(paths, site); ok && m.PID > 0 && share.ProcessAlive(m.PID) && time.Since(m.Started) < 30*time.Minute {
			return nil, fmt.Errorf("a share of %s is already starting", site)
		}
		os.Remove(p) // its starter is gone
	}
	return nil, fmt.Errorf("a share of %s is already starting", site)
}

// startHeld reports whether this process still holds the site's marker
// (Stop removes it to cancel the start).
func startHeld(paths pmdir.Paths, site string) bool {
	m, ok := readStartMark(paths, site)
	return ok && m.PID == os.Getpid()
}

// ShareStarting reports whether a start of the site is running.
func (a *App) ShareStarting(name string) bool {
	m, ok := readStartMark(a.Paths, config.Slugify(name))
	return ok && m.PID > 0 && share.ProcessAlive(m.PID)
}

var errStartStopped = errors.New("the share was stopped while it was starting")

// watchStarter ends a share-serve (cancel) when its start was stopped
// (the marker is gone) or its starter died, before the share is ready:
// nobody would see the link of a share that comes up after that.
func watchStarter(ctx context.Context, cancel context.CancelFunc, paths pmdir.Paths, site string, starter int, every time.Duration) {
	if starter <= 0 {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if st, err := share.Load(paths, site); err == nil && st.PID == os.Getpid() && st.Status == share.StatusReady {
			return
		}
		m, ok := readStartMark(paths, site)
		if !ok || m.PID != starter || !share.ProcessAlive(starter) {
			// Ready meanwhile? Then the starter just finished.
			if st, err := share.Load(paths, site); err == nil && st.PID == os.Getpid() && st.Status == share.StatusReady {
				return
			}
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// lockFor serialises short read-modify-write steps on a site's share
// across processes (two quick extends).
func lockFor(paths pmdir.Paths, site, kind string) (func(), error) {
	if err := os.MkdirAll(paths.SharesDir(), 0o700); err != nil {
		return nil, err
	}
	p := filepath.Join(paths.SharesDir(), site+"."+kind+".lock")
	for end := time.Now().Add(5 * time.Second); ; {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(p) }, nil
		}
		if fi, serr := os.Stat(p); serr == nil && time.Since(fi.ModTime()) > 15*time.Second {
			os.Remove(p) // left by a killed process
			continue
		}
		if time.Now().After(end) {
			return nil, fmt.Errorf("the share of %s is busy; try again", site)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ── the folder that is served ──

// servedRootOf is the folder Caddy serves a site from, or "" for a dev
// server (its own process serves it).
func servedRootOf(s config.Site) string {
	switch s.Kind {
	case "node":
		if s.Mode == "build" {
			return filepath.Join(s.Path, s.BuildDir)
		}
		return ""
	case "static":
		return filepath.Join(s.Path, s.BuildDir)
	}
	return caddy.DocRoot(s.Path)
}

// userHomeDir is the user's home folder; a variable for tests.
var userHomeDir = os.UserHomeDir

func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return strings.ToLower(filepath.Clean(p))
}

// checkServedFolders refuses a share whose folder, or the folder really
// served (links resolved), is inside or contains Mullion's home (its
// settings, the tools, this share's password) or is the user's home
// folder; and one whose web root has a top-level link into Mullion's
// home.
func (a *App) checkServedFolders(s config.Site) error {
	home := resolved(a.Paths.Home)
	userHome := ""
	if h, err := userHomeDir(); err == nil && h != "" {
		userHome = resolved(h)
	}
	dirs := []string{s.Path}
	root := servedRootOf(s)
	if root != "" {
		dirs = append(dirs, root)
	}
	for _, d := range dirs {
		r := resolved(d)
		switch {
		case insideDir(r, home):
			return fmt.Errorf("%s: %w", s.Name, ErrToolSite)
		case insideDir(home, r):
			return fmt.Errorf("%s can't be shared: %s contains Mullion's own folder (%s), with its settings and this share's password", s.Name, d, a.Paths.Home)
		case userHome != "" && r == userHome:
			return fmt.Errorf("%s can't be shared: it serves your whole home folder (%s)", s.Name, d)
		}
	}
	if root != "" {
		for _, l := range topLevelLinks(root) {
			t := resolved(filepath.Join(root, l))
			if insideDir(t, home) || insideDir(home, t) {
				return fmt.Errorf("%s can't be shared: %s in its web root links into Mullion's own folder", s.Name, l)
			}
		}
	}
	return nil
}

// topLevelLinks lists the symbolic links directly in dir.
func topLevelLinks(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 {
			out = append(out, e.Name())
		}
	}
	return out
}

// outsideLinks are top-level links of the web root that lead out of the
// project folder (Laravel's public/storage stays inside and is fine).
func outsideLinks(s config.Site, root string) []string {
	proj := resolved(s.Path)
	var out []string
	for _, l := range topLevelLinks(root) {
		if t := resolved(filepath.Join(root, l)); !insideDir(t, proj) {
			out = append(out, l)
		}
	}
	return out
}

// ── files that shouldn't go public ──

// ExposedFilesError asks for confirmation before sharing a web root that
// holds files people usually keep private.
type ExposedFilesError struct {
	Root  string
	Files []string
}

func (e *ExposedFilesError) Error() string {
	return "everything in " + e.Root + " is reachable through the link, including " + strings.Join(e.Files, ", ") +
		"; move them out of the web root or confirm"
}

var exposedExt = map[string]bool{
	".sqlite": true, ".sqlite3": true, ".db": true, ".sql": true, ".dump": true,
	".pem": true, ".key": true, ".p12": true, ".pfx": true,
	".bak": true, ".backup": true, ".old": true, ".orig": true, ".swp": true,
	".zip": true, ".tar": true, ".tgz": true, ".gz": true, ".7z": true, ".rar": true,
}

func exposedName(name string) bool {
	n := strings.ToLower(name)
	switch {
	case strings.HasPrefix(n, ".env"), n == ".git", n == ".svn", n == ".hg", n == ".htpasswd",
		strings.HasPrefix(n, "id_rsa"), strings.HasPrefix(n, "id_ed25519"), strings.HasPrefix(n, "id_ecdsa"),
		strings.HasSuffix(n, "~"):
		return true
	}
	return exposedExt[filepath.Ext(n)]
}

// exposedFiles names such files in the web root and one level below it
// (at most 30 names, a bounded walk).
func exposedFiles(root string) []string {
	if root == "" {
		return nil
	}
	var out []string
	seen := 0
	var walk func(dir, rel string, depth int)
	walk = func(dir, rel string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if seen++; seen > 5000 || len(out) >= 30 {
				return
			}
			name := filepath.ToSlash(filepath.Join(rel, e.Name()))
			if exposedName(e.Name()) {
				out = append(out, name)
				continue
			}
			if e.IsDir() && depth < 1 && e.Name() != "node_modules" && e.Name() != "vendor" {
				walk(filepath.Join(dir, e.Name()), name, depth+1)
			}
		}
	}
	walk(root, "", 0)
	sort.Strings(out)
	return out
}

// ExposedFiles lists, for the panel, what the site's web root would hand
// out that is usually private.
func (a *App) ExposedFiles(name string) []string {
	s := a.State.FindSite(name)
	if s == nil {
		return nil
	}
	return exposedFiles(servedRootOf(*s))
}

// ── more warnings ──

var (
	wpDebugOn      = regexp.MustCompile(`define\(\s*['"]WP_DEBUG['"]\s*,\s*true\s*\)`)
	wpDisplayOff   = regexp.MustCompile(`define\(\s*['"]WP_DEBUG_DISPLAY['"]\s*,\s*false\s*\)`)
	symfonyDevKeys = []string{".env", ".env.local"}
)

// shareEnvValue is a key's last assignment across the given .env files, in
// order (later files win, as Symfony's .env.local does).
func shareEnvValue(dir, key string, files ...string) string {
	v := ""
	for _, f := range files {
		data, err := readProjectText(dir, f, maxProjectText)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if envLineKey(line) != key {
				continue
			}
			_, val, _ := strings.Cut(line, "=")
			val = strings.TrimSpace(val)
			if i := strings.Index(val, " #"); i >= 0 {
				val = strings.TrimSpace(val[:i])
			}
			v = strings.Trim(val, `"'`)
		}
	}
	return v
}

// moreWarnings are the warnings beyond APP_DEBUG and Vite: other debug
// modes, dev servers, and links out of the project.
func (a *App) moreWarnings(s config.Site) []string {
	var out []string
	fw := detect.Project(s.Path).Framework
	if !s.ProdMode() && fw == "Symfony" && strings.EqualFold(shareEnvValue(s.Path, "APP_ENV", symfonyDevKeys...), "dev") {
		out = append(out, "APP_ENV=dev: Symfony's debug toolbar and profiler show requests, configuration and queries to whoever has the link. Use APP_ENV=prod while it is shared.")
	}
	if fw == "WordPress" {
		if data, err := readProjectText(s.Path, "wp-config.php", maxProjectText); err == nil && wpDebugOn.Match(data) && !wpDisplayOff.Match(data) {
			out = append(out, "WP_DEBUG is on in wp-config.php: PHP errors with file paths are shown to visitors. Turn it off, or set WP_DEBUG_DISPLAY to false, while it is shared.")
		}
	}
	if s.Kind == "node" && s.Mode != "build" {
		out = append(out, "This site is served by its dev server, which hands out the project's source files to whoever has the link. Serve the build instead (Mode: build) to share only what you'd deploy.")
	}
	if root := servedRootOf(s); root != "" {
		if links := outsideLinks(s, root); len(links) > 0 {
			out = append(out, "The web root links to folders outside the project ("+strings.Join(links, ", ")+"): everything those links reach is shared too.")
		}
	}
	return out
}
