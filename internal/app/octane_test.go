package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"pm/internal/composer"
	"pm/internal/config"
	"pm/internal/frankenphp"
	"pm/internal/phpver"
	"pm/internal/pmdir"
)

// writeLock writes a composer.lock listing the given name=version pairs.
func writeLock(t *testing.T, dir string, pkgs ...string) {
	t.Helper()
	var parts []string
	for _, p := range pkgs {
		name, ver, _ := strings.Cut(p, "=")
		parts = append(parts, fmt.Sprintf(`{"name":%q,"version":%q}`, name, ver))
	}
	lock := `{"packages":[` + strings.Join(parts, ",") + `],"packages-dev":[]}`
	if err := os.WriteFile(filepath.Join(dir, "composer.lock"), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeComposerJSON(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// octaneSite is a Laravel site on a FrankenPHP build with Octane (the
// given version) in its lock, worker mode on.
func octaneSite(t *testing.T, version string) (*App, *config.Site, string) {
	t.Helper()
	a, _ := frankenTestApp(t)
	dir := addLaravelSite(t, a, "shop", "")
	writeLock(t, dir, "laravel/framework=v11.3.0", "laravel/octane="+version)
	if err := a.SetSiteServer(context.Background(), "shop", "frankenphp", "", true, nil); err != nil {
		t.Fatal(err)
	}
	return a, a.State.FindSite("shop"), dir
}

func TestOctaneWatchSupported(t *testing.T) {
	for v, want := range map[string]bool{
		"v2.11.0": true, "2.11.0": true, "v2.28.0": true, "v2.11.3": true, "v3.0.0": true, "3.0": true,
		"v2.10.9": false, "2.10.0": false, "v2.3.0": false, "v1.0.5": false,
		"dev-main": true, "dev-master": true, "dev-feature/x": true,
		"2.x-dev": true, "1.x-dev": false,
		"": false, "garbage": false,
	} {
		if got := octaneWatchSupported(v); got != want {
			t.Errorf("octaneWatchSupported(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestOctaneInfoFromLock(t *testing.T) {
	a, _, _ := octaneSite(t, "v2.28.0")
	info, err := a.FrankenInfo("shop")
	if err != nil {
		t.Fatal(err)
	}
	o := info.Octane
	if !o.Installed || o.Version != "2.28.0" || o.Laravel != "11.3.0" {
		t.Errorf("octane = %+v", o)
	}
	if !o.WatchSupported || !o.Watch || o.WatchNote != "" || o.Workers != 2 || o.CanInstall {
		t.Errorf("octane = %+v", o)
	}
	// The old fields stay.
	if !info.OctaneInstalled || !info.Worker {
		t.Errorf("legacy fields = %+v", info)
	}
}

func TestOctaneInfoOldVersionHasNoWatcher(t *testing.T) {
	a, _, _ := octaneSite(t, "v2.5.1")
	o, _ := a.FrankenInfo("shop")
	if o.Octane.WatchSupported || !strings.Contains(o.Octane.WatchNote, "2.11.0") || !strings.Contains(o.Octane.WatchNote, "2.5.1") {
		t.Errorf("octane = %+v", o.Octane)
	}
	if !o.Octane.Watch {
		t.Error("the setting itself should still read on")
	}
}

func TestOctaneInfoProductionModeTurnsWatchOff(t *testing.T) {
	a, s, _ := octaneSite(t, "v2.28.0")
	s.Perf = &config.Perf{Prod: true}
	info, _ := a.FrankenInfo("shop")
	if info.Octane.WatchSupported != true || !strings.Contains(strings.ToLower(info.Octane.WatchNote), "production") {
		t.Errorf("octane = %+v", info.Octane)
	}
}

func TestOctaneInfoNotOnFranken(t *testing.T) {
	a, _ := frankenTestApp(t)
	dir := addLaravelSite(t, a, "shop", "")
	writeComposerJSON(t, dir, `{"require":{"laravel/framework":"^11.0"}}`)
	info, _ := a.FrankenInfo("shop")
	if info.Octane.Installed || !info.Octane.CanInstall || info.Octane.Workers != 2 || !info.Octane.Watch {
		t.Errorf("octane = %+v", info.Octane)
	}
}

func TestOctaneInstallNotes(t *testing.T) {
	cases := []struct {
		name     string
		json     string // composer.json ("" = none)
		lock     []string
		php      string
		can      bool
		contains string
	}{
		{"fresh laravel 11", `{"require":{"laravel/framework":"^11.0"}}`, nil, "8.3.26", true, ""},
		{"laravel 10 by lock", `{"require":{"laravel/framework":"^10.0"}}`, []string{"laravel/framework=v10.48.0"}, "8.1.0", true, ""},
		{"no composer.json", "", nil, "8.3.26", false, "composer.json"},
		{"not laravel", `{"require":{"symfony/console":"^7.0"}}`, nil, "8.3.26", false, "Laravel"},
		{"laravel 9 by lock", `{"require":{"laravel/framework":"^9.0"}}`, []string{"laravel/framework=v9.52.16"}, "8.3.26", false, "Laravel 9"},
		{"laravel 8 by constraint", `{"require":{"laravel/framework":"^8.0"}}`, nil, "8.3.26", false, "Laravel 8"},
		{"laravel in require-dev", `{"require-dev":{"laravel/framework":"^11.0"}}`, nil, "8.3.26", true, ""},
		{"php 8.0", `{"require":{"laravel/framework":"^11.0"}}`, nil, "8.0.30", false, "PHP 8.0"},
		{"php 8.1", `{"require":{"laravel/framework":"^11.0"}}`, nil, "8.1.0", true, ""},
		{"unknown laravel constraint", `{"require":{"laravel/framework":"*"}}`, nil, "8.3.26", true, ""},
		{"already installed", `{"require":{"laravel/framework":"^11.0"}}`, []string{"laravel/octane=v2.28.0"}, "8.3.26", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, _ := frankenBareApp(t)
			dir := addLaravelSite(t, a, "shop", "")
			a.State.FindSite("shop").PHP = c.php
			if c.json != "" {
				writeComposerJSON(t, dir, c.json)
			}
			if c.lock != nil {
				writeLock(t, dir, c.lock...)
			}
			info, err := a.FrankenInfo("shop")
			if err != nil {
				t.Fatal(err)
			}
			o := info.Octane
			if o.CanInstall != c.can {
				t.Errorf("CanInstall = %v (%q), want %v", o.CanInstall, o.InstallNote, c.can)
			}
			if !c.can && c.contains != "" && !strings.Contains(o.InstallNote, c.contains) {
				t.Errorf("InstallNote = %q, want it to mention %q", o.InstallNote, c.contains)
			}
			if c.can && o.InstallNote != "" {
				t.Errorf("InstallNote = %q on an installable site", o.InstallNote)
			}
		})
	}
}

func TestSetOctaneValidatesAndSaves(t *testing.T) {
	a, s, _ := octaneSite(t, "v2.28.0")
	for _, n := range []int{0, -1, 65, 1000} {
		if err := a.SetOctane("shop", n, true); err == nil {
			t.Errorf("SetOctane(%d) accepted", n)
		}
	}
	if s.Franken.Workers != 0 || s.Franken.NoWatch {
		t.Fatalf("a refused call changed the site: %+v", s.Franken)
	}
	if err := a.SetOctane("shop", 64, false); err != nil {
		t.Fatal(err)
	}
	if err := a.SetOctane("shop", 1, true); err != nil {
		t.Fatal(err)
	}
	if err := a.SetOctane("shop", 5, false); err != nil {
		t.Fatal(err)
	}
	st, err := config.Load(a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	if f := st.FindSite("shop").Franken; f.Workers != 5 || !f.NoWatch || !f.Worker {
		t.Errorf("saved franken = %+v", f)
	}
	if err := a.SetOctane("ghost", 2, true); err == nil {
		t.Error("unknown site accepted")
	}
}

func TestSetOctaneNeedsFranken(t *testing.T) {
	a, _ := frankenTestApp(t)
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	err := a.SetOctane("shop", 3, true)
	if err == nil || !strings.Contains(err.Error(), "FrankenPHP") {
		t.Fatalf("err = %v", err)
	}
}

// What EnsureFrankenServers hands the server decides its restart.
func TestFrankenRunGetsWorkersAndWatch(t *testing.T) {
	a, s, _ := octaneSite(t, "v2.28.0")
	var got frankenphp.Run
	ensureFranken = func(r frankenphp.Run) (int, error) { got = r; return r.Site.Port, nil }

	a.EnsureFrankenServers()
	if !got.Worker || got.Workers != 2 || !got.Watch {
		t.Errorf("defaults: worker=%v workers=%d watch=%v", got.Worker, got.Workers, got.Watch)
	}

	s.Franken.Workers, s.Franken.NoWatch = 7, true
	a.EnsureFrankenServers()
	if got.Workers != 7 || got.Watch {
		t.Errorf("set: workers=%d watch=%v", got.Workers, got.Watch)
	}

	s.Franken.NoWatch = false
	s.Perf = &config.Perf{Prod: true}
	a.EnsureFrankenServers()
	if got.Watch {
		t.Error("watch stays on in production-like mode")
	}
	s.Perf = nil
	a.EnsureFrankenServers()
	if !got.Watch {
		t.Error("watch does not come back after production-like mode")
	}
}

func TestFrankenRunNoWatchBeforeOctane211(t *testing.T) {
	for v, want := range map[string]bool{"v2.10.0": false, "2.11.0": true, "dev-main": true} {
		a, _, _ := octaneSite(t, v)
		var got frankenphp.Run
		ensureFranken = func(r frankenphp.Run) (int, error) { got = r; return r.Site.Port, nil }
		a.EnsureFrankenServers()
		if got.Watch != want {
			t.Errorf("octane %s: watch = %v, want %v", v, got.Watch, want)
		}
	}
}

func TestOctaneSettingsSurviveWorkerToggle(t *testing.T) {
	a, s, _ := octaneSite(t, "v2.28.0")
	ctx := context.Background()
	if err := a.SetOctane("shop", 9, false); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSiteServer(ctx, "shop", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	s = a.State.FindSite("shop") // SetOctane read the state again
	if s.Franken.Worker || s.Franken.Workers != 9 || !s.Franken.NoWatch {
		t.Fatalf("after off: %+v", s.Franken)
	}
	if err := a.SetSiteServer(ctx, "shop", "frankenphp", "", true, nil); err != nil {
		t.Fatal(err)
	}
	if !s.Franken.Worker || s.Franken.Workers != 9 || !s.Franken.NoWatch {
		t.Fatalf("after on: %+v", s.Franken)
	}
	// php-fpm clears them with the rest of the FrankenPHP settings.
	if err := a.SetSiteServer(ctx, "shop", "fpm", "", false, nil); err != nil {
		t.Fatal(err)
	}
	if s.Franken != nil {
		t.Fatalf("franken kept on php-fpm: %+v", s.Franken)
	}
	if err := a.SetSiteServer(ctx, "shop", "frankenphp", "", true, nil); err != nil {
		t.Fatal(err)
	}
	if f := s.Franken; f.Workers != 0 || f.NoWatch {
		t.Errorf("settings came back after php-fpm: %+v", f)
	}
}

func TestEnableOctane(t *testing.T) {
	a, _ := frankenTestApp(t)
	dir := addLaravelSite(t, a, "shop", "")
	writeLock(t, dir, "laravel/framework=v11.3.0", "laravel/octane=v2.28.0")
	saveState(t, a)
	if err := a.EnableOctane(context.Background(), "shop", 4, false, nil); err != nil {
		t.Fatal(err)
	}
	s := a.State.FindSite("shop")
	if !s.OnFranken() || !s.Franken.Worker || s.Franken.Workers != 4 || !s.Franken.NoWatch {
		t.Fatalf("site = %+v", s.Franken)
	}
	if err := a.EnableOctane(context.Background(), "shop", 0, true, nil); err == nil {
		t.Error("0 workers accepted")
	}
	if err := a.EnableOctane(context.Background(), "shop", 65, true, nil); err == nil {
		t.Error("65 workers accepted")
	}
}

func TestEnableOctaneRefusedWithoutOctane(t *testing.T) {
	a, _ := frankenTestApp(t)
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	err := a.EnableOctane(context.Background(), "shop", 2, true, nil)
	if err == nil || !errors.Is(err, errOctaneMissing) {
		t.Fatalf("err = %v", err)
	}
	if a.State.FindSite("shop").OnFranken() {
		t.Error("a refused enable still switched the site")
	}
}

func TestReloadOctane(t *testing.T) {
	a, s, _ := octaneSite(t, "v2.28.0")
	var site string
	var port int
	old := reloadFranken
	t.Cleanup(func() { reloadFranken = old })
	reloadFranken = func(_ pmdir.Paths, name string, p int) error { site, port = name, p; return nil }

	if err := a.ReloadOctane("shop"); err != nil {
		t.Fatal(err)
	}
	if site != "shop" || port != s.Franken.Port {
		t.Errorf("reloaded %q on %d, want shop on %d", site, port, s.Franken.Port)
	}

	reloadFranken = func(pmdir.Paths, string, int) error { return errors.New("boom") }
	if err := a.ReloadOctane("shop"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v", err)
	}

	// Refusals never reach the server.
	reloadFranken = func(pmdir.Paths, string, int) error { t.Error("reload called"); return nil }
	s.Franken.Worker = false
	if err := a.ReloadOctane("shop"); err == nil || !strings.Contains(err.Error(), "worker mode") {
		t.Errorf("classic site: err = %v", err)
	}
	s.Franken.Worker = true
	if err := a.ReloadOctane("ghost"); err == nil {
		t.Error("unknown site accepted")
	}
	if err := a.SetSiteServer(context.Background(), "shop", "fpm", "", false, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.ReloadOctane("shop"); err == nil || !strings.Contains(err.Error(), "FrankenPHP") {
		t.Errorf("php-fpm site: err = %v", err)
	}
}

func TestInstallOctaneRefusals(t *testing.T) {
	a, _ := frankenTestApp(t)
	dir := addLaravelSite(t, a, "shop", "")
	err := a.InstallOctane(context.Background(), "shop", nil)
	if err == nil || !strings.Contains(err.Error(), "composer.json") {
		t.Errorf("no composer.json: err = %v", err)
	}
	writeComposerJSON(t, dir, `{"require":{"laravel/framework":"^9.0"}}`)
	if err := a.InstallOctane(context.Background(), "shop", nil); err == nil || !strings.Contains(err.Error(), "Laravel 9") {
		t.Errorf("laravel 9: err = %v", err)
	}
	writeComposerJSON(t, dir, `{"require":{"laravel/framework":"^11.0"}}`)
	writeLock(t, dir, "laravel/octane=v2.28.0")
	if err := a.InstallOctane(context.Background(), "shop", nil); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("installed: err = %v", err)
	}
	if err := a.InstallOctane(context.Background(), "ghost", nil); err == nil {
		t.Error("unknown site accepted")
	}
}

// InstallOctane is composer require laravel/octane in the project with the
// site's PHP, as the Packages tab does.
func TestInstallOctaneRunsComposerRequire(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake php is a shell script")
	}
	a, _ := frankenTestApp(t)
	dir := addLaravelSite(t, a, "shop", "")
	writeComposerJSON(t, dir, `{"require":{"laravel/framework":"^11.0"}}`)
	a.State.FindSite("shop").PHP = "8.3.26"

	phpDir := a.Paths.PhpVersionDir("8.3.26")
	if err := os.MkdirAll(phpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "run")
	script := "#!/bin/sh\npwd > '" + record + "'\necho \"$@\" >> '" + record + "'\necho 'Using version ^2.28 for laravel/octane'\n"
	if err := os.WriteFile(filepath.Join(phpDir, phpver.PhpExeName), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	phar := composer.PharPath(a.Paths)
	if err := os.MkdirAll(filepath.Dir(phar), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(phar, []byte("phar"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	if err := a.InstallOctane(context.Background(), "shop", func(b []byte) { out.Write(b) }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(record)
	realDir, _ := filepath.EvalSymlinks(dir)
	if first, _, _ := strings.Cut(string(got), "\n"); first != dir && first != realDir || !strings.Contains(string(got), phar+" require laravel/octane --no-interaction") {
		t.Errorf("composer ran as:\n%s", got)
	}
	if !strings.Contains(out.String(), "laravel/octane") {
		t.Errorf("output not streamed: %q", out.String())
	}
}

// otherSiteOnDisk adds a site to the saved state behind the App's back, as
// another process (the panel, another mullion command) would.
func otherSiteOnDisk(t *testing.T, a *App) {
	t.Helper()
	st, err := config.Load(a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	st.AddSite(config.Site{Name: "other", Path: t.TempDir()})
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
}

func siteOnDisk(t *testing.T, a *App, name string) *config.Site {
	t.Helper()
	st, err := config.Load(a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	return st.FindSite(name)
}

// A change saved by someone else while this App waited (for the lock, for
// Composer) must not be overwritten by its older copy.
func TestSetOctaneKeepsChangesSavedMeanwhile(t *testing.T) {
	a, _, _ := octaneSite(t, "v2.28.0")
	otherSiteOnDisk(t, a)
	if err := a.SetOctane("shop", 6, false); err != nil {
		t.Fatal(err)
	}
	if siteOnDisk(t, a, "other") == nil {
		t.Fatal("SetOctane saved an old copy over a site added meanwhile")
	}
	if f := siteOnDisk(t, a, "shop").Franken; f.Workers != 6 || !f.NoWatch {
		t.Errorf("settings = %+v", f)
	}
}

func TestEnableOctaneKeepsChangesSavedMeanwhile(t *testing.T) {
	a, _ := frankenTestApp(t)
	dir := addLaravelSite(t, a, "shop", "")
	writeLock(t, dir, "laravel/framework=v11.3.0", "laravel/octane=v2.28.0")
	saveState(t, a)
	otherSiteOnDisk(t, a)
	if err := a.EnableOctane(context.Background(), "shop", 3, true, nil); err != nil {
		t.Fatal(err)
	}
	if siteOnDisk(t, a, "other") == nil {
		t.Fatal("EnableOctane saved an old copy over a site added meanwhile")
	}
	if f := siteOnDisk(t, a, "shop").Franken; f == nil || !f.Worker || f.Workers != 3 {
		t.Errorf("settings = %+v", f)
	}
}

// Composer can run for minutes: the App is current again when it is done.
func TestInstallOctaneReloadsStateAfterComposer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake php is a shell script")
	}
	a, _ := frankenTestApp(t)
	dir := addLaravelSite(t, a, "shop", "")
	writeComposerJSON(t, dir, `{"require":{"laravel/framework":"^11.0"}}`)
	a.State.FindSite("shop").PHP = "8.3.26"
	saveState(t, a)
	phpDir := a.Paths.PhpVersionDir("8.3.26")
	os.MkdirAll(phpDir, 0o755)
	os.WriteFile(filepath.Join(phpDir, phpver.PhpExeName), []byte("#!/bin/sh\necho composing\n"), 0o755)
	phar := composer.PharPath(a.Paths)
	os.MkdirAll(filepath.Dir(phar), 0o755)
	os.WriteFile(phar, []byte("phar"), 0o644)

	added := false
	err := a.InstallOctane(context.Background(), "shop", func([]byte) {
		if !added { // while Composer runs
			added = true
			otherSiteOnDisk(t, a)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.State.FindSite("other") == nil {
		t.Fatal("the App still holds its pre-Composer state")
	}
	// What the caller does next keeps it.
	writeLock(t, dir, "laravel/framework=v11.3.0", "laravel/octane=v2.28.0")
	if err := a.EnableOctane(context.Background(), "shop", 2, true, nil); err != nil {
		t.Fatal(err)
	}
	if siteOnDisk(t, a, "other") == nil {
		t.Fatal("enabling after the install lost the site added meanwhile")
	}
}

func TestValidateOctaneWorkers(t *testing.T) {
	for n, ok := range map[int]bool{-1: false, 0: false, 1: true, 2: true, 64: true, 65: false} {
		if err := ValidateOctaneWorkers(n); (err == nil) != ok {
			t.Errorf("ValidateOctaneWorkers(%d) = %v", n, err)
		}
	}
}

// A server that had to start without the watcher says so.
func TestOctaneInfoSaysWhenTheServerFellBack(t *testing.T) {
	a, _, _ := octaneSite(t, "v2.28.0")
	if info, _ := a.FrankenInfo("shop"); info.Octane.WatchNote != "" || !info.Octane.WatchSupported {
		t.Fatalf("before: %+v", info.Octane)
	}
	// A running server (this process's pid) and the marker Ensure leaves.
	if err := os.WriteFile(frankenphp.PidPath(a.Paths, "shop"), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(a.Paths.PidsDir(), "franken-shop.nowatch")
	if err := os.WriteFile(marker, []byte("this FrankenPHP build has no file watcher (watcher support is not enabled)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := a.FrankenInfo("shop")
	if !strings.Contains(info.Octane.WatchNote, "no file watcher") || info.Octane.WatchSupported {
		t.Errorf("octane = %+v", info.Octane)
	}
}
