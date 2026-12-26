package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pm/internal/config"
	"pm/internal/share"
)

// B2: every change of what a site serves ends its share, through one
// method, and the callers learn that it happened (B4).
func TestServingChangesEndTheShare(t *testing.T) {
	node := func(t *testing.T, a *App, mode string) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "dist"), 0o755)
		os.WriteFile(filepath.Join(dir, "dist", "index.html"), []byte("x"), 0o644)
		os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"vite","build":"vite build"}}`), 0o644)
		a.State.Sites = []config.Site{{Name: "shop", Path: dir, Kind: "node", Mode: mode, BuildDir: "dist"}}
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, a *App)
		run   func(a *App) (bool, error)
	}{
		{"dev to build", func(t *testing.T, a *App) { node(t, a, "dev") }, func(a *App) (bool, error) { return a.SetSiteMode("shop", "build") }},
		{"build to dev", func(t *testing.T, a *App) { node(t, a, "build") }, func(a *App) (bool, error) { return a.SetSiteMode("shop", "dev") }},
		{"production-like on", nil, func(a *App) (bool, error) {
			var out strings.Builder
			err := a.SetProdMode(context.Background(), "shop", true, false, func(b []byte) { out.Write(b) })
			return strings.Contains(out.String(), "public link"), err
		}},
		{"https", nil, func(a *App) (bool, error) { return a.SetSiteSecure("shop", true) }},
		{"unlink", nil, func(a *App) (bool, error) { return a.UnlinkSite("shop") }},
		{"rename", nil, func(a *App) (bool, error) { _, ended, err := a.RenameSite("shop", "store"); return ended, err }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, _ := shareSandbox(t)
			if c.setup != nil {
				c.setup(t, a)
			}
			deadShare(t, a, "shop")
			ended, err := c.run(a)
			if err != nil {
				t.Fatal(err)
			}
			if !shareGone(a, "shop") || !ended {
				t.Fatalf("share gone %v, reported %v", shareGone(a, "shop"), ended)
			}
		})
	}
	// The same mode again changes nothing and ends nothing.
	a, _ := shareSandbox(t)
	node(t, a, "build")
	deadShare(t, a, "shop")
	if ended, _ := a.SetSiteMode("shop", "build"); ended || shareGone(a, "shop") {
		t.Fatal("an unchanged mode ended the share")
	}
	// No share: nothing to report.
	a.StopShare("shop")
	if ended, _ := a.SetSiteSecure("shop", true); ended {
		t.Fatal("reported an ended share that didn't exist")
	}
}

// B3: a refused rename or unlink leaves the share alone.
func TestRefusedRenameKeepsTheShare(t *testing.T) {
	a, _ := shareSandbox(t)
	a.State.Sites = append(a.State.Sites, config.Site{Name: "taken", Path: t.TempDir()})
	deadShare(t, a, "shop")
	if _, _, err := a.RenameSite("shop", "taken"); err == nil {
		t.Fatal("renamed onto a taken name")
	}
	if _, _, err := a.RenameSite("shop", "!!!"); err == nil {
		t.Fatal("renamed to an invalid name")
	}
	if _, err := a.UnlinkSite("nope"); err == nil {
		t.Fatal("unlinked a missing site")
	}
	if shareGone(a, "shop") {
		t.Fatal("a refused change ended the share")
	}
}

// B1: `mullion up` ends the share when it changes HTTPS or the build
// folder, and says so in its plan; a share can't start while up runs.
func TestUpEndsTheShareAndBlocksStarts(t *testing.T) {
	b := newUpBox(t)
	// Nothing of a real share may run here.
	oe, oc, os_ := shareEnsureServing, shareEnsureCloudflared, spawnShareServe
	shareEnsureServing = func(*App, config.Site) error { t.Fatal("started serving"); return nil }
	shareEnsureCloudflared = func(context.Context, *App, func(string)) error { t.Fatal("got cloudflared"); return nil }
	spawnShareServe = func(*App, string, []byte) (*shareChild, error) { t.Fatal("spawned"); return nil, nil }
	t.Cleanup(func() { shareEnsureServing, shareEnsureCloudflared, spawnShareServe = oe, oc, os_ })
	dir := filepath.Join(t.TempDir(), "blog")
	writeFiles(t, dir, map[string]string{"index.php": "", "mullion.yml": "version: 1\n"})
	if _, err := b.run(b.plan(dir, UpOptions{})); err != nil {
		t.Fatal(err)
	}
	deadShare(t, b.a, "blog")
	writeFiles(t, dir, map[string]string{"mullion.yml": "version: 1\nhttps: true\n"})
	p := b.plan(dir, UpOptions{})
	if st := stepByID(p, "site"); st == nil || !strings.Contains(st.Detail, "public link") {
		t.Fatalf("plan doesn't say the share ends: %+v", st)
	}
	out, err := b.run(p)
	if err != nil {
		t.Fatal(err)
	}
	if !shareGone(b.a, "blog") || !strings.Contains(out, "public link") {
		t.Fatalf("share gone %v, output %q", shareGone(b.a, "blog"), out)
	}

	if err := b.a.beginUp("blog"); err != nil {
		t.Fatal(err)
	}
	defer b.a.endUp("blog")
	_, err = b.a.StartShare(context.Background(), ShareInput{Site: "blog", Duration: time.Hour})
	if err == nil || !strings.Contains(err.Error(), "mullion up") {
		t.Fatalf("share while up runs: %v", err)
	}
	if _, err := share.Load(b.a.Paths, "blog"); !os.IsNotExist(err) {
		t.Fatal("a share was started")
	}
}

// C7: composer.json is read like the other project files: a regular file
// of at most 1 MB.
func TestOctaneNoteReadsComposerJSONWithALimit(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "composer.json"), []byte(`{"require":{"laravel/framework":"^11"}`+strings.Repeat(" ", 1<<20)+`}`), 0o644)
	if note := octaneInstallNote(dir, "8.4.1", composerLockInfo{}); !strings.Contains(note, "can't be read") {
		t.Fatalf("note for a 1 MB+ composer.json: %q", note)
	}
	if note := octaneInstallNote(t.TempDir(), "8.4.1", composerLockInfo{}); !strings.Contains(note, "no composer.json") {
		t.Fatalf("note without composer.json: %q", note)
	}
}
