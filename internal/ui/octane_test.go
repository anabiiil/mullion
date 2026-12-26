package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pm/internal/app"
	"pm/internal/config"
)

// octaneSandbox is a sandboxed panel with a Laravel project "shop" (the
// artisan file and a composer.json) and the Octane seams replaced, so no
// test applies state to the machine, runs Composer or talks to a server.
type octaneSandbox struct {
	srv      interface{ Close() }
	dir      string
	set      []octaneSetCall
	reloads  []string
	installs []string
	enables  []octaneEnableCall
	// installHook runs inside the stubbed Composer step.
	installHook func(ctx context.Context, a *app.App) error
	// enableApp is the App the enable step received.
	enableApp *app.App
}

type octaneSetCall struct {
	name    string
	workers int
	watch   bool
}

type octaneEnableCall struct {
	name    string
	workers int
	watch   bool
}

func newOctaneSandbox(t *testing.T) (*octaneSandbox, func(path string, body any, data any) (bool, string)) {
	t.Helper()
	a, srv := frankenSandbox(t)
	box := &octaneSandbox{srv: srv, dir: t.TempDir()}
	for name, content := range map[string]string{
		"artisan":       "<?php",
		"composer.json": `{"require":{"laravel/framework":"^11.0"}}`,
	} {
		if err := os.WriteFile(filepath.Join(box.dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.State.AddSite(config.Site{Name: "shop", Path: box.dir, Kind: "php"})
	if err := a.State.Save(); err != nil {
		t.Fatal(err)
	}

	oldSet, oldReload, oldInstall, oldEnable := octaneSet, octaneReload, octaneInstall, octaneEnable
	t.Cleanup(func() {
		octaneSet, octaneReload, octaneInstall, octaneEnable = oldSet, oldReload, oldInstall, oldEnable
	})
	octaneSet = func(_ *app.App, name string, workers int, watch bool) error {
		box.set = append(box.set, octaneSetCall{name, workers, watch})
		return nil
	}
	octaneReload = func(_ *app.App, name string) error {
		box.reloads = append(box.reloads, name)
		return nil
	}
	octaneInstall = func(ctx context.Context, a *app.App, name string, out func([]byte)) error {
		box.installs = append(box.installs, name)
		out([]byte("Using version ^2.28 for laravel/octane\n"))
		if box.installHook != nil {
			return box.installHook(ctx, a)
		}
		return nil
	}
	octaneEnable = func(_ context.Context, a *app.App, name string, workers int, watch bool, progress func(string)) error {
		box.enables = append(box.enables, octaneEnableCall{name, workers, watch})
		box.enableApp = a
		progress("Turning on worker mode…")
		return nil
	}
	return box, func(path string, body any, data any) (bool, string) { return postJSON(t, srv, path, body, data) }
}

// waitJob polls /api/job until the job is done.
func waitJob(t *testing.T, post func(string, any, any) (bool, string), id string) JobStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var st JobStatus
		if ok, msg := post("/api/job", map[string]string{"id": id}, &st); !ok {
			t.Fatalf("/api/job: %s", msg)
		}
		if st.Done {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s still running: %+v", id, st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOctaneSetPassesTheSettings(t *testing.T) {
	box, post := newOctaneSandbox(t)
	if ok, msg := post("/api/sites/octane/set", map[string]any{"name": "shop", "workers": 4, "watch": false}, nil); !ok {
		t.Fatalf("set: %s", msg)
	}
	if len(box.set) != 1 || box.set[0] != (octaneSetCall{"shop", 4, false}) {
		t.Fatalf("set calls = %+v", box.set)
	}
	if ok, msg := post("/api/sites/octane/set", map[string]any{"name": "ghost", "workers": 2, "watch": true}, nil); ok || !strings.Contains(msg, `no site named "ghost"`) {
		t.Fatalf("unknown site: ok=%v %q", ok, msg)
	}
	if len(box.set) != 1 {
		t.Error("an unknown site reached the server")
	}
}

// The real settings call refuses a bad count and a site that is not on
// FrankenPHP before anything is applied.
func TestOctaneSetRefusals(t *testing.T) {
	box, post := newOctaneSandbox(t)
	octaneSet = func(a *app.App, name string, workers int, watch bool) error { return a.SetOctane(name, workers, watch) }
	for _, workers := range []int{0, -1, 65} {
		ok, msg := post("/api/sites/octane/set", map[string]any{"name": "shop", "workers": workers, "watch": true}, nil)
		if ok || !strings.Contains(msg, "workers must be between 1 and 64") {
			t.Errorf("workers %d: ok=%v %q", workers, ok, msg)
		}
	}
	ok, msg := post("/api/sites/octane/set", map[string]any{"name": "shop", "workers": 2, "watch": true}, nil)
	if ok || !strings.Contains(msg, "php-fpm") {
		t.Errorf("a php-fpm site: ok=%v %q", ok, msg)
	}
	_ = box
}

func TestOctaneReloadEndpoint(t *testing.T) {
	box, post := newOctaneSandbox(t)
	if ok, msg := post("/api/sites/octane/reload", map[string]any{"name": "shop"}, nil); !ok {
		t.Fatalf("reload: %s", msg)
	}
	if len(box.reloads) != 1 || box.reloads[0] != "shop" {
		t.Fatalf("reloads = %v", box.reloads)
	}
	if ok, msg := post("/api/sites/octane/reload", map[string]any{"name": "ghost"}, nil); ok || !strings.Contains(msg, `no site named "ghost"`) {
		t.Fatalf("unknown site: ok=%v %q", ok, msg)
	}
	octaneReload = func(a *app.App, name string) error { return a.ReloadOctane(name) }
	if ok, msg := post("/api/sites/octane/reload", map[string]any{"name": "shop"}, nil); ok || !strings.Contains(msg, "php-fpm") {
		t.Fatalf("a php-fpm site: ok=%v %q", ok, msg)
	}
}

// Install answers with a job whose output streams Composer, then turns
// worker mode on with the site's own settings, on a state read after
// Composer finished: it may have run for minutes.
func TestOctaneInstallJob(t *testing.T) {
	box, post := newOctaneSandbox(t)
	box.installHook = func(_ context.Context, _ *app.App) error {
		// What another request saved while Composer ran.
		a2, err := app.New()
		if err != nil {
			return err
		}
		a2.State.AddSite(config.Site{Name: "blog", Path: t.TempDir(), Kind: "php"})
		return a2.State.Save()
	}
	var out struct{ Job string }
	if ok, msg := post("/api/sites/octane/install", map[string]any{"name": "shop"}, &out); !ok || out.Job == "" {
		t.Fatalf("install: ok=%v %q job=%q", ok, msg, out.Job)
	}
	st := waitJob(t, post, out.Job)
	if st.Error != "" {
		t.Fatalf("job failed: %s", st.Error)
	}
	if !strings.Contains(st.Log, "Using version ^2.28 for laravel/octane") {
		t.Errorf("Composer's output is not in the job log: %q", st.Log)
	}
	if len(box.installs) != 1 || len(box.enables) != 1 {
		t.Fatalf("installs=%v enables=%+v", box.installs, box.enables)
	}
	if box.enables[0] != (octaneEnableCall{"shop", config.DefaultOctaneWorkers, true}) {
		t.Errorf("enable = %+v, want the defaults", box.enables[0])
	}
	if box.enableApp == nil || box.enableApp.State.FindSite("blog") == nil {
		t.Error("worker mode was turned on from a state that predates Composer: it would save over the other change")
	}
}

// A site's own settings carry over to the worker mode the install turns on.
func TestOctaneInstallKeepsSavedSettings(t *testing.T) {
	box, post := newOctaneSandbox(t)
	a, err := app.New()
	if err != nil {
		t.Fatal(err)
	}
	s := a.State.FindSite("shop")
	s.Server = "frankenphp"
	s.Franken = &config.Franken{Port: 9100, Workers: 5, NoWatch: true}
	if err := a.State.Save(); err != nil {
		t.Fatal(err)
	}
	var out struct{ Job string }
	if ok, msg := post("/api/sites/octane/install", map[string]any{"name": "shop"}, &out); !ok {
		t.Fatal(msg)
	}
	if st := waitJob(t, post, out.Job); st.Error != "" {
		t.Fatal(st.Error)
	}
	if len(box.enables) != 1 || box.enables[0] != (octaneEnableCall{"shop", 5, false}) {
		t.Fatalf("enables = %+v", box.enables)
	}
}

func TestOctaneInstallFailureStopsThere(t *testing.T) {
	box, post := newOctaneSandbox(t)
	box.installHook = func(context.Context, *app.App) error { return errors.New("Your requirements could not be resolved") }
	var out struct{ Job string }
	if ok, msg := post("/api/sites/octane/install", map[string]any{"name": "shop"}, &out); !ok {
		t.Fatal(msg)
	}
	st := waitJob(t, post, out.Job)
	if !strings.Contains(st.Error, "could not be resolved") {
		t.Errorf("job error = %q, want Composer's own", st.Error)
	}
	if len(box.enables) != 0 {
		t.Error("worker mode was turned on after a failed install")
	}
	// The site's package lock is free again.
	if !claimPackageOp("shop") {
		t.Error("the package operation was not released")
	}
	releasePackageOp("shop")
}

// What can't be installed is refused at once, with the reason, and
// nothing runs.
func TestOctaneInstallRefusals(t *testing.T) {
	box, post := newOctaneSandbox(t)
	if ok, msg := post("/api/sites/octane/install", map[string]any{"name": "ghost"}, nil); ok || !strings.Contains(msg, `no site named "ghost"`) {
		t.Errorf("unknown site: ok=%v %q", ok, msg)
	}

	if err := os.WriteFile(filepath.Join(box.dir, "composer.json"), []byte(`{"require":{"laravel/framework":"^9.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, msg := post("/api/sites/octane/install", map[string]any{"name": "shop"}, nil); ok || !strings.Contains(msg, "Laravel 9") {
		t.Errorf("Laravel 9: ok=%v %q", ok, msg)
	}

	if err := os.WriteFile(filepath.Join(box.dir, "composer.json"), []byte(`{"require":{"laravel/framework":"^11.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lock := `{"packages":[{"name":"laravel/octane","version":"v2.28.0"}],"packages-dev":[]}`
	if err := os.WriteFile(filepath.Join(box.dir, "composer.lock"), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, msg := post("/api/sites/octane/install", map[string]any{"name": "shop"}, nil); ok || !strings.Contains(msg, "already installed") {
		t.Errorf("installed: ok=%v %q", ok, msg)
	}
	if len(box.installs) != 0 {
		t.Errorf("Composer ran for a refused install: %v", box.installs)
	}
}

// One Composer or npm operation per site: the Packages tab's rule.
func TestOctaneInstallSharesThePackageLock(t *testing.T) {
	box, post := newOctaneSandbox(t)
	if !claimPackageOp("shop") {
		t.Fatal("could not claim")
	}
	defer releasePackageOp("shop")
	if ok, msg := post("/api/sites/octane/install", map[string]any{"name": "shop"}, nil); ok || !strings.Contains(msg, "another package operation") {
		t.Fatalf("ok=%v %q", ok, msg)
	}
	if len(box.installs) != 0 {
		t.Error("Composer ran next to another package operation")
	}
}

// Without Composer the job fails with InstallPackage's own message.
func TestOctaneInstallWithoutComposer(t *testing.T) {
	_, post := newOctaneSandbox(t)
	octaneInstall = func(ctx context.Context, a *app.App, name string, out func([]byte)) error {
		return a.InstallOctane(ctx, name, out)
	}
	var out struct{ Job string }
	if ok, msg := post("/api/sites/octane/install", map[string]any{"name": "shop"}, &out); !ok {
		t.Fatal(msg)
	}
	st := waitJob(t, post, out.Job)
	if !strings.Contains(st.Error, "Composer is not installed") {
		t.Errorf("job error = %q", st.Error)
	}
}
