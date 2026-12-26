package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"pm/internal/config"
	"pm/internal/share"
)

// deadShare writes the state of a share whose gate is gone.
func deadShare(t *testing.T, a *App, site string) {
	t.Helper()
	writeState(t, a, share.State{Site: site, PID: 999_999_0, Status: share.StatusReady, Expires: time.Now().Add(time.Hour)})
}

func shareGone(a *App, site string) bool {
	_, err := share.Load(a.Paths, site)
	return os.IsNotExist(err)
}

// Every way a site changes under its public link ends the share: one
// app method per action, used by the CLI, the panel and the tray.
func TestSiteChangesEndTheirShare(t *testing.T) {
	cases := []struct {
		name string
		run  func(a *App) error
	}{
		{"unlink", func(a *App) error { _, err := a.UnlinkSite("shop"); return err }},
		{"rename", func(a *App) error { _, _, err := a.RenameSite("shop", "store"); return err }},
		{"https on", func(a *App) error { _, err := a.SetSiteSecure("shop", true); return err }},
		{"https all on", func(a *App) error { return a.SecureAll(true) }},
		{"tld", func(a *App) error { return a.SetTLD("localhost") }},
		{"stop everything", func(a *App) error { a.StopAllShares(); return nil }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, _ := shareSandbox(t)
			deadShare(t, a, "shop")
			if err := c.run(a); err != nil {
				t.Fatal(err)
			}
			if !shareGone(a, "shop") {
				t.Fatal("the share survived")
			}
		})
	}
	// Turning HTTPS off ends it too; setting the same value doesn't.
	a, _ := shareSandbox(t)
	a.State.Sites[0].Secure = true
	deadShare(t, a, "shop")
	if ended, _ := a.SetSiteSecure("shop", true); ended || shareGone(a, "shop") {
		t.Fatal("an unchanged HTTPS setting ended the share")
	}
	if ended, _ := a.SetSiteSecure("shop", false); !ended || !shareGone(a, "shop") {
		t.Fatal("HTTPS off kept the share")
	}
}

// I2: a second start of a site that is starting fails at once, and its
// failure doesn't touch the first share.
func TestSecondStartFailsAndTheFirstSurvives(t *testing.T) {
	a, f := shareSandbox(t)
	release := make(chan struct{})
	f.act = func(f *fakeShares, pid int) {
		<-release
		writeState(f.t, f.a, share.State{Site: "shop", URL: "https://x-y.trycloudflare.com", PID: pid, GatePort: f.gatePort, Status: share.StatusReady, Expires: f.payload.Expires})
	}
	var wg sync.WaitGroup
	var firstErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, firstErr = a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour})
	}()
	waitFor(t, func() bool { return f.spawned.Load() == 1 })
	_, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour})
	if err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("second start: %v", err)
	}
	close(release)
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("first start: %v", firstErr)
	}
	if st, err := share.Load(a.Paths, "shop"); err != nil || st.Status != share.StatusReady {
		t.Fatalf("the first share is gone: %v", err)
	}
	if f.spawned.Load() != 1 {
		t.Fatalf("spawned %d", f.spawned.Load())
	}
}

// I2: when the child of this start loses to another share (it exits
// with "already shared"), the parent must not stop the other one.
func TestAFailedStartLeavesAnotherShareAlone(t *testing.T) {
	a, f := shareSandbox(t)
	spawnShareServe = func(a *App, site string, payload []byte) (*shareChild, error) {
		f.spawned.Add(1)
		// Someone else's live share appears; this child dies.
		liveState(t, a, "shop", time.Now().Add(time.Hour))
		exited := make(chan struct{})
		close(exited)
		return &shareChild{pid: 4_200_000, exited: exited, kill: func() {}}, nil
	}
	if _, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour}); err == nil {
		t.Fatal("no error")
	}
	if shareGone(a, "shop") {
		t.Fatal("the other share was stopped")
	}
}

// I4: Stop (of the site, or of everything) during the slow steps before
// the child exists cancels the start: nothing is spawned.
func TestStopDuringTheDownloadCancelsTheStart(t *testing.T) {
	for _, all := range []bool{false, true} {
		a, f := shareSandbox(t)
		downloading := make(chan struct{})
		shareEnsureCloudflared = func(ctx context.Context, _ *App, _ func(string)) error {
			close(downloading)
			time.Sleep(200 * time.Millisecond)
			return nil
		}
		go func() {
			<-downloading
			if all {
				a.StopAllShares()
			} else {
				a.StopShare("shop")
			}
		}()
		_, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour})
		if err == nil || !strings.Contains(err.Error(), "stopped") {
			t.Fatalf("all=%v: err = %v", all, err)
		}
		if f.spawned.Load() != 0 {
			t.Fatalf("all=%v: spawned after a stop", all)
		}
		if a.ShareStarting("shop") {
			t.Fatal("the start marker was left behind")
		}
	}
}

// I4/M6: a stop after the spawn, before the child wrote its state, ends
// the start too; the child is killed.
func TestStopRightAfterTheSpawnKillsTheChild(t *testing.T) {
	a, f := shareSandbox(t)
	f.act = func(f *fakeShares, pid int) { time.Sleep(50 * time.Millisecond); f.a.StopShare("shop") }
	_, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour})
	if err == nil || f.killed.Load() == 0 {
		t.Fatalf("err = %v, killed %d", err, f.killed.Load())
	}
}

// M6: share-serve ends when its starter dies before the link is ready,
// or when the start was stopped (the marker is gone).
func TestShareServeFollowsItsStarter(t *testing.T) {
	a, _ := shareSandbox(t)
	for _, c := range []struct {
		name    string
		starter int
		marker  bool
	}{{"starter died", 999_999_1, true}, {"stopped", os.Getpid(), false}} {
		if c.marker {
			writeStartMark(t, a, "shop", c.starter)
		}
		ctx, cancel := context.WithCancel(context.Background())
		go watchStarter(ctx, cancel, a.Paths, "shop", c.starter, 10*time.Millisecond)
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: share-serve kept going", c.name)
		}
		os.Remove(startMarkPath(a.Paths, "shop"))
	}
	// A live starter and a ready share: it keeps going.
	writeStartMark(t, a, "shop", os.Getpid())
	liveState(t, a, "shop", time.Now().Add(time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go watchStarter(ctx, cancel, a.Paths, "shop", os.Getpid(), 10*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal("a ready share was ended")
	}
}

func writeStartMark(t *testing.T, a *App, site string, pid int) {
	t.Helper()
	os.MkdirAll(a.Paths.SharesDir(), 0o700)
	if err := os.WriteFile(startMarkPath(a.Paths, site), []byte(`{"pid":`+strconv.Itoa(pid)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// M2: two extends at the same moment add up.
func TestParallelExtendsAddUp(t *testing.T) {
	a, _ := shareSandbox(t)
	st := liveState(t, a, "shop", time.Now().Add(time.Hour))
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); a.ExtendShare("shop", time.Hour) }()
	}
	wg.Wait()
	got, _ := share.Load(a.Paths, "shop")
	if want := st.Expires.Add(2 * time.Hour); !got.Expires.Equal(want) {
		t.Fatalf("expires %s, want %s", got.Expires, want)
	}
}

// I1: a web root holding secrets needs a confirmation that names them.
func TestExposedFilesNeedConfirmation(t *testing.T) {
	a, f := shareSandbox(t)
	dir := t.TempDir()
	for _, n := range []string{".env", ".env.production", "db.sqlite", "dump.sql", "backup.zip", "site.key", "index.php", "style.css", "sub/old.bak"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, n)), 0o755)
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	a.State.Sites[0].Path = dir // no public/index.php: served from the folder itself
	f.act = func(f *fakeShares, pid int) {
		writeState(f.t, f.a, share.State{Site: "shop", URL: "https://x-y.trycloudflare.com", PID: pid, GatePort: f.gatePort, Status: share.StatusReady, Expires: f.payload.Expires})
	}
	_, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour})
	var ex *ExposedFilesError
	if !errors.As(err, &ex) {
		t.Fatalf("err = %v, want ExposedFilesError", err)
	}
	got := strings.Join(ex.Files, " ")
	for _, want := range []string{".env", ".env.production", ".git", "db.sqlite", "dump.sql", "backup.zip", "site.key", "sub/old.bak"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q not named in %q", want, got)
		}
	}
	if strings.Contains(got, "index.php") || strings.Contains(got, "style.css") {
		t.Errorf("harmless files named: %q", got)
	}
	if f.spawned.Load() != 0 {
		t.Fatal("spawned before the confirmation")
	}
	if _, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour, AcceptExposedFiles: true}); err != nil {
		t.Fatalf("confirmed: %v", err)
	}
	// The gate of a disk-served site hides dot files; a dev server's doesn't.
	if !a.shareOptions(a.State.Sites[0], "pw-pw-pw-pw", nil, time.Now().Add(time.Hour)).HideDotFiles {
		t.Fatal("dot files not hidden for a PHP site")
	}
	if a.shareOptions(config.Site{Name: "vite", Kind: "node"}, "pw-pw-pw-pw", nil, time.Now().Add(time.Hour)).HideDotFiles {
		t.Fatal("dot files hidden for a dev server")
	}
	// A Laravel site served from public/ has nothing to confirm.
	lar := t.TempDir()
	os.MkdirAll(filepath.Join(lar, "public"), 0o755)
	os.WriteFile(filepath.Join(lar, "public", "index.php"), []byte("<?php"), 0o644)
	os.WriteFile(filepath.Join(lar, ".env"), []byte("APP_KEY=x"), 0o600)
	if files := exposedFiles(servedRootOf(config.Site{Name: "l", Path: lar})); len(files) != 0 {
		t.Fatalf("public/ root exposes %v", files)
	}
}

// I6 and links: the folder really served may not be, contain or link
// into Mullion's home, nor be the user's home folder.
func TestServedFolderChecks(t *testing.T) {
	a, f := shareSandbox(t)
	ouh := userHomeDir
	t.Cleanup(func() { userHomeDir = ouh })
	other := t.TempDir()
	userHomeDir = func() (string, error) { return other, nil }
	parentOfHome := filepath.Dir(a.Paths.Home)
	linked := t.TempDir()
	os.Symlink(filepath.Join(a.Paths.Home), filepath.Join(linked, "public"))
	toolLink := t.TempDir()
	os.MkdirAll(filepath.Join(a.Paths.Home, "phpmyadmin"), 0o755)
	os.Symlink(filepath.Join(a.Paths.Home, "phpmyadmin"), filepath.Join(toolLink, "pma"))
	for _, c := range []struct{ name, path, kind, build string }{
		{"contains mullion's home", parentOfHome, "static", "."},
		{"user's home", other, "static", "."},
		{"build dir links into the home", linked, "static", "public"},
		{"top-level link into the home", toolLink, "static", "."},
	} {
		a.State.Sites = []config.Site{{Name: "shop", Path: c.path, Kind: c.kind, BuildDir: c.build}}
		if _, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour, AcceptExposedFiles: true}); err == nil {
			t.Errorf("%s: shared", c.name)
		}
	}
	if f.spawned.Load() != 0 {
		t.Fatal("spawned")
	}
	// A top-level link leaving the project is a warning, not a refusal;
	// Laravel's public/storage inside the project is neither.
	proj := t.TempDir()
	os.MkdirAll(filepath.Join(proj, "public"), 0o755)
	os.MkdirAll(filepath.Join(proj, "storage", "app", "public"), 0o755)
	os.WriteFile(filepath.Join(proj, "public", "index.php"), []byte("<?php"), 0o644)
	os.Symlink(filepath.Join(proj, "storage", "app", "public"), filepath.Join(proj, "public", "storage"))
	a.State.Sites = []config.Site{{Name: "shop", Path: proj}}
	if w := a.ShareWarnings("shop"); len(w) != 0 {
		t.Fatalf("public/storage warned: %v", w)
	}
	os.Symlink(t.TempDir(), filepath.Join(proj, "public", "elsewhere"))
	w := a.ShareWarnings("shop")
	if len(w) != 1 || !strings.Contains(w[0], "elsewhere") {
		t.Fatalf("outside link warnings = %v", w)
	}
}

// M5, M12: other debug modes and dev servers are pointed out.
func TestMoreShareWarnings(t *testing.T) {
	a, _ := shareSandbox(t)
	sym := t.TempDir()
	os.WriteFile(filepath.Join(sym, "composer.json"), []byte(`{"require":{"symfony/framework-bundle":"^7.1"}}`), 0o644)
	os.WriteFile(filepath.Join(sym, ".env"), []byte("APP_ENV=prod\n"), 0o600)
	os.WriteFile(filepath.Join(sym, ".env.local"), []byte("APP_ENV=dev\n"), 0o600)
	wp := t.TempDir()
	os.MkdirAll(filepath.Join(wp, "wp-content"), 0o755)
	os.WriteFile(filepath.Join(wp, "wp-config.php"), []byte("<?php\ndefine( 'WP_DEBUG', true );\n"), 0o644)
	wpQuiet := t.TempDir()
	os.MkdirAll(filepath.Join(wpQuiet, "wp-content"), 0o755)
	os.WriteFile(filepath.Join(wpQuiet, "wp-config.php"), []byte("<?php\ndefine('WP_DEBUG', true);\ndefine('WP_DEBUG_DISPLAY', false);\n"), 0o644)
	a.State.Sites = []config.Site{
		{Name: "sym", Path: sym}, {Name: "wp", Path: wp}, {Name: "wpq", Path: wpQuiet},
		{Name: "vite", Path: t.TempDir(), Kind: "node"},
	}
	for site, want := range map[string]string{"sym": "APP_ENV=dev", "wp": "WP_DEBUG", "vite": "source"} {
		w := strings.Join(a.ShareWarnings(site), " ")
		if !strings.Contains(w, want) {
			t.Errorf("%s: warnings %q lack %q", site, w, want)
		}
	}
	if w := a.ShareWarnings("wpq"); len(w) != 0 {
		t.Errorf("WP_DEBUG without display warned: %v", w)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("timed out")
}

// The share's time starts when its link works: a tunnel that takes half
// a minute to come up doesn't eat into it.
func TestShareTimeStartsWhenTheLinkWorks(t *testing.T) {
	a, f := shareSandbox(t)
	f.act = func(f *fakeShares, pid int) {
		time.Sleep(1500 * time.Millisecond)
		writeState(f.t, f.a, share.State{Site: "shop", URL: "https://x-y.trycloudflare.com", PID: pid, GatePort: f.gatePort, Status: share.StatusReady, Expires: f.payload.Expires})
	}
	v, err := a.StartShare(context.Background(), ShareInput{Site: "shop", Duration: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if left := time.Until(v.Expires); left < time.Hour-200*time.Millisecond {
		t.Fatalf("%s left of an hour's share", left)
	}
	if st, _ := share.Load(a.Paths, "shop"); !st.Expires.Equal(v.Expires) {
		t.Fatalf("state ends %s, view %s", st.Expires, v.Expires)
	}
}
