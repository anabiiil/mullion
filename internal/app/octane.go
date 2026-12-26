package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"pm/internal/config"
	"pm/internal/frankenphp"
)

// reloadFranken restarts a worker-mode site's workers. A variable so
// tests never need a server.
var reloadFranken = frankenphp.Reload

// OctaneInfo is a site's Laravel Octane state, for the panel's Octane
// card and `mullion octane status`.
type OctaneInfo struct {
	// Installed says laravel/octane is in the project's composer.lock;
	// Version is its locked version without a leading "v" ("" when not
	// installed); Laravel is the locked laravel/framework version ("" when
	// unknown).
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	Laravel   string `json:"laravel,omitempty"`
	// Watch is the site's auto reload setting (default on). Whether
	// Octane really starts with --watch also needs WatchSupported and no
	// production-like mode; WatchNote says why when it won't.
	Watch          bool   `json:"watch"`
	WatchSupported bool   `json:"watchSupported"`
	WatchNote      string `json:"watchNote,omitempty"`
	// Workers is the worker count (default config.DefaultOctaneWorkers).
	Workers int `json:"workers"`
	// CanInstall says Install Octane makes sense for the project;
	// InstallNote is why not, or "" (Composer still has the last word).
	CanInstall  bool   `json:"canInstall"`
	InstallNote string `json:"installNote,omitempty"`
}

// octaneWatchMin is the first Octane release whose --watch uses
// FrankenPHP's own watcher; the older ones start Node and chokidar,
// which dies when it is missing.
const octaneWatchMin = "2.11.0"

var (
	semverRe     = regexp.MustCompile(`^(\d+)(?:\.(\d+))?(?:\.(\d+))?`)
	branchDevRe  = regexp.MustCompile(`^(\d+)\.x-dev$`)
	constraintRe = regexp.MustCompile(`\d+(?:\.[0-9x*]+)*`)
)

// octaneWatchSupported reports whether a locked laravel/octane version
// has the native FrankenPHP watcher: 2.11.0 or newer, with or without a
// leading "v". Branch versions (dev-main, 2.x-dev) count when they are
// the current line.
func octaneWatchSupported(version string) bool {
	v := strings.TrimSpace(version)
	if strings.HasPrefix(v, "dev-") {
		return true
	}
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if m := branchDevRe.FindStringSubmatch(v); m != nil {
		major, _ := strconv.Atoi(m[1])
		return major >= 2
	}
	m := semverRe.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	switch {
	case major != 2:
		return major > 2
	default:
		return minor >= 11
	}
}

// composerLockInfo is what a project's composer.lock says about Octane
// and Laravel.
type composerLockInfo struct {
	OctaneInstalled bool
	OctaneVersion   string // as locked, without a leading "v"
	LaravelVersion  string
}

func readComposerLock(dir string) composerLockInfo {
	var out composerLockInfo
	// From the repository: a regular file, bounded.
	data, err := readBoundedFile(filepath.Join(dir, "composer.lock"), maxComposerLock)
	if err != nil {
		return out
	}
	var lock struct {
		Packages    []struct{ Name, Version string } `json:"packages"`
		PackagesDev []struct{ Name, Version string } `json:"packages-dev"`
	}
	if json.Unmarshal(data, &lock) != nil {
		return out
	}
	for _, p := range append(lock.Packages, lock.PackagesDev...) {
		switch strings.ToLower(p.Name) {
		case "laravel/octane":
			out.OctaneInstalled = true
			out.OctaneVersion = strings.TrimPrefix(p.Version, "v")
		case "laravel/framework":
			out.LaravelVersion = strings.TrimPrefix(p.Version, "v")
		}
	}
	return out
}

// octaneInstalled reports whether the project's composer.lock lists
// laravel/octane.
func octaneInstalled(dir string) bool { return readComposerLock(dir).OctaneInstalled }

// octaneWatching says whether Octane is started with --watch for the
// site: the setting is on, the locked version has FrankenPHP's own
// watcher, and production-like mode (which wants code frozen) is off.
func octaneWatching(s config.Site, lock composerLockInfo) bool {
	if s.Franken == nil || !s.Franken.AutoReload() || s.ProdMode() {
		return false
	}
	return lock.OctaneInstalled && octaneWatchSupported(lock.OctaneVersion)
}

// octaneInfo describes the site's Octane.
func (a *App) octaneInfo(s config.Site) OctaneInfo {
	lock := readComposerLock(s.Path)
	f := config.Franken{}
	if s.Franken != nil {
		f = *s.Franken
	}
	info := OctaneInfo{
		Installed:      lock.OctaneInstalled,
		Version:        lock.OctaneVersion,
		Laravel:        lock.LaravelVersion,
		Watch:          f.AutoReload(),
		WatchSupported: lock.OctaneInstalled && octaneWatchSupported(lock.OctaneVersion),
		Workers:        f.WorkerCount(),
	}
	if why := frankenphp.WatchFallback(a.Paths, s.Name); why != "" && s.OnFranken() && s.Franken != nil && s.Franken.Worker {
		// The server was started without --watch although it was asked for.
		info.WatchSupported = false
		info.WatchNote = "Auto reload is off: " + why
	}
	switch {
	case info.WatchNote != "":
	case lock.OctaneInstalled && !info.WatchSupported:
		info.WatchNote = fmt.Sprintf("Auto reload needs Octane %s or newer (%s is installed) — run: composer update laravel/octane",
			octaneWatchMin, lock.OctaneVersion)
	case s.ProdMode():
		info.WatchNote = "Auto reload is off while production-like mode is on"
	}
	switch {
	case !s.IsPHP():
		info.InstallNote = "Only PHP sites can run Octane"
	case lock.OctaneInstalled:
	default:
		info.InstallNote = octaneInstallNote(s.Path, a.SiteVersion(s), lock)
		info.CanInstall = info.InstallNote == ""
	}
	return info
}

// octaneInstallNote is why laravel/octane can't be added to the project
// ("" when nothing known stands in the way). Octane's FrankenPHP support
// starts at 2.3, which needs Laravel 10 and PHP 8.1; Composer decides
// the rest and its own error is shown as is.
func octaneInstallNote(dir, phpVersion string, lock composerLockInfo) string {
	data, err := readProjectText(dir, "composer.json", maxProjectText)
	if os.IsNotExist(err) {
		return "This project has no composer.json — Octane is a Composer package"
	}
	if err != nil {
		return "composer.json can't be read: " + err.Error()
	}
	var manifest struct {
		Require    map[string]string `json:"require"`
		RequireDev map[string]string `json:"require-dev"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "composer.json can't be read: " + err.Error()
	}
	constraint, ok := manifest.Require["laravel/framework"]
	if !ok {
		constraint, ok = manifest.RequireDev["laravel/framework"]
	}
	if !ok && lock.LaravelVersion == "" {
		return "This is not a Laravel project (laravel/framework is not required) — Octane is for Laravel"
	}
	if major := octaneLaravelMajor(lock.LaravelVersion, constraint); major > 0 && major < 10 {
		return fmt.Sprintf("Laravel %d is older than Laravel 10, the oldest Octane supports on FrankenPHP", major)
	}
	if m := semverRe.FindStringSubmatch(phpVersion); m != nil {
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		if major < 8 || (major == 8 && minor < 1) {
			return fmt.Sprintf("PHP %d.%d is older than PHP 8.1, the oldest Octane supports on FrankenPHP", major, minor)
		}
	}
	return ""
}

// octaneLaravelMajor is the project's Laravel major version: the locked one,
// else the newest major the composer.json constraint allows (0 when
// neither says).
func octaneLaravelMajor(locked, constraint string) int {
	if m := semverRe.FindStringSubmatch(locked); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	best := 0
	for _, tok := range constraintRe.FindAllString(constraint, -1) {
		if m := semverRe.FindStringSubmatch(tok); m != nil {
			if n, _ := strconv.Atoi(m[1]); n > best {
				best = n
			}
		}
	}
	return best
}

// ValidateOctaneWorkers checks a worker count (1 to config.MaxOctaneWorkers).
func ValidateOctaneWorkers(n int) error {
	if n < 1 || n > config.MaxOctaneWorkers {
		return fmt.Errorf("workers must be between 1 and %d (got %d)", config.MaxOctaneWorkers, n)
	}
	return nil
}

// SetOctane saves a site's worker count (1–64) and auto reload setting
// and applies them: a site in worker mode restarts only when they differ
// from what its server runs with, and a classic one is left alone. The
// site must already be on FrankenPHP; both settings are kept while
// worker mode is off.
//
// The state is read from disk again once the lock is held (another
// command or the panel may have saved meanwhile), so a caller's state
// must be saved already.
func (a *App) SetOctane(name string, workers int, watch bool) error {
	if err := ValidateOctaneWorkers(workers); err != nil {
		return err
	}
	frankenMu.Lock()
	defer frankenMu.Unlock()
	if err := a.reloadState(); err != nil {
		return err
	}
	return a.setOctane(name, workers, watch)
}

func (a *App) setOctane(name string, workers int, watch bool) error {
	site := a.State.FindSite(name)
	if site == nil {
		return fmt.Errorf("no site named %q", name)
	}
	if !site.OnFranken() || site.Franken == nil {
		return fmt.Errorf("%s runs on php-fpm, not FrankenPHP — run: mullion octane on %s", site.Name, site.Name)
	}
	site.Franken.Workers = workers
	site.Franken.NoWatch = !watch
	return a.applyIfEnabled()
}

// EnableOctane puts a site in worker mode (switching it to FrankenPHP
// when it is not there yet) with the given worker count and auto reload
// setting, applying once, so the server starts with them. As for
// SetOctane, the state is read from disk after the lock is taken, so a
// caller's state must be saved already.
func (a *App) EnableOctane(ctx context.Context, name string, workers int, watch bool, progress func(string)) error {
	if err := ValidateOctaneWorkers(workers); err != nil {
		return err
	}
	frankenMu.Lock()
	defer frankenMu.Unlock()
	if err := a.reloadState(); err != nil {
		return err
	}
	if err := a.withoutApply(func() error {
		return a.setSiteServer(ctx, name, frankenServer, "", true, progress, false)
	}); err != nil {
		return err
	}
	return a.setOctane(name, workers, watch)
}

// withoutApply runs fn with the final apply held back: its state changes
// are saved, and the caller applies once afterwards.
func (a *App) withoutApply(fn func() error) error {
	prev := a.skipApply
	a.skipApply = true
	defer func() { a.skipApply = prev }()
	return fn()
}

// ReloadOctane restarts a worker-mode site's workers through its own
// FrankenPHP admin endpoint, so the app boots again from the files on
// disk without the site going down.
func (a *App) ReloadOctane(name string) error {
	site := a.State.FindSite(name)
	if site == nil {
		return fmt.Errorf("no site named %q", name)
	}
	if !site.OnFranken() || site.Franken == nil {
		return fmt.Errorf("%s runs on php-fpm, not FrankenPHP — Octane needs: mullion octane on %s", site.Name, site.Name)
	}
	if !site.Franken.Worker {
		return fmt.Errorf("%s is not in worker mode — nothing to reload (turn it on: mullion octane on %s)", site.Name, site.Name)
	}
	return reloadFranken(a.Paths, site.Name, site.Franken.Port)
}

// InstallOctane runs `composer require laravel/octane` in the site's
// project with the PHP the site uses, as the Packages tab does, streaming
// Composer's output to onOutput. It refuses when the project is known not
// to be able to take Octane; anything else is left to Composer, whose
// error is returned as is. It does not change the site's server: turning
// worker mode on is the caller's next step.
//
// Composer can run for minutes, so once it has succeeded the state is
// read from disk again, to be current for that next step; the caller's
// state must be saved before calling.
func (a *App) InstallOctane(ctx context.Context, name string, onOutput func([]byte)) error {
	site := a.State.FindSite(name)
	if site == nil {
		return fmt.Errorf("no site named %q", name)
	}
	info := a.octaneInfo(*site)
	if info.Installed {
		return fmt.Errorf("Laravel Octane is already installed in %s", site.Name)
	}
	if !info.CanInstall {
		return errors.New(info.InstallNote)
	}
	if err := a.InstallPackage(ctx, site.Name, "composer", "laravel/octane", "", false, onOutput); err != nil {
		return err
	}
	if err := a.reloadState(); err != nil {
		return fmt.Errorf("laravel/octane is installed, but the state could not be read again: %w", err)
	}
	return nil
}
