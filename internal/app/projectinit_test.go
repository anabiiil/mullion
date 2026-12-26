package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"pm/internal/config"
	"pm/internal/projectfile"
)

func TestExportProjectFile(t *testing.T) {
	b := newUpBox(t)
	if err := os.MkdirAll(b.a.Paths.NodeVersionDir("22.11.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.a.State.Config.GlobalNode = "22.11.0"
	b.a.State.Config.MySQL = "8.4.3"
	b.a.State.Config.Redis = "8.0.2"
	dir := filepath.Join(t.TempDir(), "shop")
	writeFiles(t, dir, map[string]string{
		"artisan": "", "composer.json": "{}", "package.json": "{}", "package-lock.json": "{}",
		".env": "DB_CONNECTION=mysql\nDB_DATABASE=shop_db\nDB_PASSWORD=hunter2\nREDIS_HOST=127.0.0.1\nREDIS_PORT=6379\n",
	})
	b.a.State.AddSite(config.Site{Name: "shop", Path: dir, PHP: "8.4.1", Secure: true, Aliases: []string{"api", "*"},
		Server: "frankenphp", Franken: &config.Franken{Tag: "v1", Port: 44001, Worker: true, Workers: 4, NoWatch: true},
		Workers: []config.Worker{
			{ID: "a", Name: "Queue", Command: "php artisan queue:work", AutoStart: true},
			{ID: "b", Name: "Queue", Command: "php artisan queue:work --queue=mail"},
			{ID: "c", Name: "", Command: "node sync.js"},
			{ID: "d", Name: "Tab", Command: "echo a\tb"},
			{ID: "e", Name: "Deploy", Command: "curl -H 'Authorization: x' https://user:hunter2@example.com/hook"},
		}})
	f, notes, err := b.a.ExportProjectFile("shop")
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "shop" || f.Type != "php" || f.PHP != "8.4" || f.Node != "22" || f.Server != "octane" ||
		f.Octane == nil || f.Octane.Workers != 4 || f.Octane.Watch == nil || *f.Octane.Watch ||
		f.HTTPS == nil || !*f.HTTPS || strings.Join(f.Domains, ",") != "api,*" {
		t.Errorf("file = %+v", f)
	}
	if f.Database == nil || f.Database.Engine != "mysql" || f.Database.Name != "shop_db" || f.Database.Version != "8.4" {
		t.Errorf("database = %+v", f.Database)
	}
	if strings.Join(f.Services, ",") != "redis" {
		t.Errorf("services = %v", f.Services)
	}
	var names []string
	for _, w := range f.Workers {
		names = append(names, w.Name)
	}
	if got := strings.Join(names, "|"); got != "Queue|Queue 2|node sync.js" {
		t.Errorf("workers = %s", got)
	}
	if strings.Join(f.Setup, "|") != "composer install|npm ci|php artisan migrate" {
		t.Errorf("setup = %v", f.Setup)
	}
	all := strings.Join(notes, "\n")
	if !strings.Contains(all, `"Queue" is written as "Queue 2"`) {
		t.Errorf("no rename note:\n%s", all)
	}
	if !strings.Contains(all, `"Tab" is left out`) || !strings.Contains(all, `"Deploy" is left out`) || !strings.Contains(all, "secret") {
		t.Errorf("notes:\n%s", all)
	}
	data, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "hunter2") || strings.Contains(string(data), "password") {
		t.Errorf("a secret was written:\n%s", data)
	}
	// Confirmed: the secret-looking worker is written.
	f2, _, secrets, err := b.a.ExportProjectFileWith("shop", ExportOptions{KeepSecrets: true})
	if err != nil || len(secrets) != 1 || len(f2.Workers) != 4 {
		t.Errorf("kept: %v %v %+v", err, secrets, f2.Workers)
	}
}

func TestInitThenUpHasNothingToDo(t *testing.T) {
	b := newUpBox(t)
	dir := filepath.Join(t.TempDir(), "blog")
	writeFiles(t, dir, map[string]string{"artisan": "", "composer.json": "{}"})
	b.a.State.AddSite(config.Site{Name: "blog", Path: dir, Workers: []config.Worker{
		{ID: "q1", Name: "Queue", Command: "php artisan queue:work"},
		{ID: "q2", Name: "Queue", Command: "php artisan queue:work --queue=low"},
	}})
	if err := b.a.State.Save(); err != nil {
		t.Fatal(err)
	}
	path, data, _, err := b.a.InitProjectFile("blog", ExportOptions{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "mullion.yml" {
		t.Errorf("path = %s", path)
	}
	if onDisk, _ := os.ReadFile(path); string(onDisk) != string(data) {
		t.Error("written text differs")
	}
	if _, err := projectfile.Parse(data); err != nil {
		t.Fatalf("the written file doesn't parse: %v\n%s", err, data)
	}
	p := b.plan(dir, UpOptions{})
	if !p.Empty() {
		t.Errorf("up after init: steps %+v commands %+v", p.Steps, p.Commands)
	}
	if ws := b.disk().FindSite("blog").Workers; len(ws) != 2 {
		t.Errorf("workers = %+v", ws)
	}
	// Never overwritten without force.
	if _, _, _, err := b.a.InitProjectFile("blog", ExportOptions{}, false); !errors.Is(err, ErrProjectFileExists) {
		t.Errorf("second init: %v", err)
	}
	if _, _, _, err := b.a.InitProjectFile("blog", ExportOptions{}, true); err != nil {
		t.Errorf("forced: %v", err)
	}
}

func TestInitReplacesALinkNotItsTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	b := newUpBox(t)
	dir := filepath.Join(t.TempDir(), "blog")
	writeFiles(t, dir, map[string]string{"index.php": ""})
	target := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "mullion.yml")); err != nil {
		t.Fatal(err)
	}
	b.a.State.AddSite(config.Site{Name: "blog", Path: dir})
	if err := b.a.State.Save(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.a.InitProjectFile("blog", ExportOptions{}, false); err == nil {
		t.Error("wrote over a link without force")
	}
	if _, _, _, err := b.a.InitProjectFile("blog", ExportOptions{}, true); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(target); string(data) != "keep" {
		t.Error("wrote through the link")
	}
	if st, _ := os.Lstat(filepath.Join(dir, "mullion.yml")); st.Mode()&os.ModeSymlink != 0 {
		t.Error("still a link")
	}
}

func TestLooksSecret(t *testing.T) {
	for _, s := range []string{"php artisan x --password=abc", "API_KEY=abc node x", "redis://u:pw@h", "sk_live_abcdefgh123", "AKIAABCDEFGHIJKLMNOP", "x 0123456789abcdef0123456789abcdef"} {
		if !looksSecret(s) {
			t.Errorf("%q not seen", s)
		}
	}
	for _, s := range []string{"php artisan queue:work --tries=3", "npm run dev", "php artisan schedule:work", "node server.js --port=3000"} {
		if looksSecret(s) {
			t.Errorf("%q seen as a secret", s)
		}
	}
}

// A setup list that ran already needs none of its tools: up after init
// on a machine without Node or Composer plans nothing for them.
func TestUpNeedsNoToolsForASetupThatRan(t *testing.T) {
	b := newUpBox(t)
	os.Remove(composerShimPath(b.a.Paths))
	dir := filepath.Join(t.TempDir(), "blog")
	writeFiles(t, dir, map[string]string{"artisan": "", "composer.json": "{}", "package.json": "{}"})
	b.a.State.AddSite(config.Site{Name: "blog", Path: dir})
	if err := b.a.State.Save(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.a.InitProjectFile("blog", ExportOptions{}, false); err != nil {
		t.Fatal(err)
	}
	if p := b.plan(dir, UpOptions{}); !p.Empty() {
		t.Errorf("plan: %+v", p.Steps)
	}
	if p := b.plan(dir, UpOptions{ForceSetup: true}); len(p.Steps) < 3 || p.Steps[0].ID != "node" || p.Steps[1].ID != "composer" {
		t.Errorf("forced plan: %+v", p.Steps)
	}
}
