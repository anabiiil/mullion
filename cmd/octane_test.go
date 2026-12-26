package cmd

import (
	"strings"
	"testing"

	"pm/internal/app"
)

func TestOctaneStatusLines(t *testing.T) {
	on := app.FrankenInfo{
		Server: "frankenphp", Worker: true, Tag: "v1.14.0", Port: 44001, Running: true,
		Octane: app.OctaneInfo{Installed: true, Version: "2.28.0", Laravel: "13.49.0",
			Watch: true, WatchSupported: true, Workers: 3},
	}
	out := strings.Join(octaneStatusLines("blog", on), "\n")
	for _, want := range []string{"blog", "worker mode", "2.28.0", "13.49.0", "workers:", "3", "auto reload", "on"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}

	old := on
	old.Octane.Version, old.Octane.WatchSupported = "2.5.1", false
	old.Octane.WatchNote = "Auto reload needs Octane 2.11.0 or newer (2.5.1 is installed)"
	out = strings.Join(octaneStatusLines("blog", old), "\n")
	if !strings.Contains(out, "2.11.0") || !strings.Contains(out, "off") {
		t.Errorf("old Octane status:\n%s", out)
	}

	missing := app.FrankenInfo{Server: "fpm", Octane: app.OctaneInfo{CanInstall: true, Workers: 2, Watch: true}}
	out = strings.Join(octaneStatusLines("blog", missing), "\n")
	if !strings.Contains(out, "not installed") || !strings.Contains(out, "mullion octane install blog") {
		t.Errorf("missing Octane status:\n%s", out)
	}

	blocked := app.FrankenInfo{Server: "fpm", Octane: app.OctaneInfo{InstallNote: "Laravel 9 is older than Laravel 10"}}
	out = strings.Join(octaneStatusLines("blog", blocked), "\n")
	if !strings.Contains(out, "Laravel 9 is older") || strings.Contains(out, "mullion octane install") {
		t.Errorf("blocked Octane status:\n%s", out)
	}
}

func TestOctaneSettingsKeepWhatIsNotGiven(t *testing.T) {
	cur := app.OctaneInfo{Workers: 5, Watch: false}
	if w, watch := octaneSettings(cur, 0, false, true, false); w != 5 || watch {
		t.Errorf("nothing given: %d %v", w, watch)
	}
	if w, watch := octaneSettings(cur, 8, true, true, false); w != 8 || watch {
		t.Errorf("workers given: %d %v", w, watch)
	}
	if w, watch := octaneSettings(cur, 0, false, true, true); w != 5 || !watch {
		t.Errorf("watch given: %d %v", w, watch)
	}
	// An explicit 0 is passed on, for validation to refuse.
	if w, _ := octaneSettings(cur, 0, true, false, false); w != 0 {
		t.Errorf("explicit 0 workers = %d", w)
	}
}

func TestOctaneCommandShape(t *testing.T) {
	for _, name := range []string{"status", "install", "on", "off", "reload"} {
		sub, _, err := octaneCmd.Find([]string{name})
		if err != nil || sub == octaneCmd || sub.Name() != name {
			t.Errorf("octane %s: %v %v", name, sub, err)
		}
	}
	on, _, _ := octaneCmd.Find([]string{"on"})
	if on.Flags().Lookup("workers") == nil || on.Flags().Lookup("watch") == nil {
		t.Error("octane on needs --workers and --watch")
	}
}

// `mullion octane blog` is the status of blog, not an unknown command.
func TestOctaneSiteAloneIsStatus(t *testing.T) {
	c, rest, err := octaneCmd.Find([]string{"blog"})
	if err != nil || c != octaneCmd || len(rest) != 1 || rest[0] != "blog" {
		t.Fatalf("Find = %v %v %v", c, rest, err)
	}
	if err := octaneCmd.Args(octaneCmd, rest); err != nil {
		t.Error(err)
	}
}

func TestOctaneStatusLabelsAreAligned(t *testing.T) {
	info := app.FrankenInfo{
		Server: "frankenphp", Worker: true, Tag: "v1.14.0", Port: 44001, Running: true,
		Octane: app.OctaneInfo{Installed: true, Version: "2.28.0", Laravel: "13.49.0",
			Watch: true, WatchSupported: true, Workers: 3},
	}
	lines := octaneStatusLines("blog", info)
	for _, want := range []string{
		"site:        blog",
		"server:      FrankenPHP v1.14.0 in worker mode (running on 127.0.0.1:44001)",
		"octane:      laravel/octane 2.28.0 (Laravel 13.49.0)",
		"workers:     3",
		"auto reload: on (the workers restart when you edit code)",
	} {
		found := false
		for _, l := range lines {
			found = found || l == want
		}
		if !found {
			t.Errorf("no line %q in:\n%s", want, strings.Join(lines, "\n"))
		}
	}
}

// Workers are checked before Composer runs for minutes.
func TestOctanePlanRefusesBadWorkers(t *testing.T) {
	cur := app.OctaneInfo{Workers: 2, Watch: true}
	if _, _, err := octanePlan(cur, 65, true, true, false); err == nil {
		t.Error("65 workers accepted")
	}
	if _, _, err := octanePlan(cur, 0, true, true, false); err == nil {
		t.Error("an explicit 0 accepted")
	}
	if w, wa, err := octanePlan(cur, 0, false, true, false); err != nil || w != 2 || !wa {
		t.Errorf("nothing given: %d %v %v", w, wa, err)
	}
}
