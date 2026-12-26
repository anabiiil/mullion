package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"pm/internal/config"
	"pm/internal/redis"
)

func TestEnvQuoteRoundTrips(t *testing.T) {
	for _, v := range []string{
		"", "plain", "127.0.0.1", "base64:abc+/=", "http://shop.test",
		"with space", "has#hash", `dq"inside`, "sq'inside", `both'and"`, "dollar$HOME", "${APP_NAME}",
		`back\slash`, "trailing ", " leading", "émoji 🚀", "x # y",
	} {
		q, err := envQuote(v)
		if err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		got := redis.ParseEnv("K=" + q + "\n")["K"]
		if got != v {
			t.Errorf("%q written as %s reads back as %q", v, q, got)
		}
	}
	for _, v := range []string{"a\nb", "a\rb", "a\x00b", "a\x1bb"} {
		if _, err := envQuote(v); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
}

func TestSetEnvValuesKeepsTheRest(t *testing.T) {
	in := "# Laravel\nAPP_NAME=Shop\nAPP_KEY=\n\n# database\nDB_CONNECTION=sqlite\n# DB_HOST=127.0.0.1\nexport DB_PORT=3306\nDB_DATABASE=old\nDB_DATABASE=older\nOTHER=\"keep me\"\n"
	out, err := setEnvValues(in, [][2]string{
		{"DB_CONNECTION", "mysql"}, {"DB_HOST", "127.0.0.1"}, {"DB_PORT", "3307"},
		{"DB_DATABASE", "shop"}, {"DB_PASSWORD", "p w#'"}, {"APP_URL", "https://shop.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	vals := redis.ParseEnv(out)
	want := map[string]string{"APP_NAME": "Shop", "DB_CONNECTION": "mysql", "DB_HOST": "127.0.0.1", "DB_PORT": "3307",
		"DB_DATABASE": "shop", "DB_PASSWORD": "p w#'", "APP_URL": "https://shop.test", "OTHER": "keep me", "APP_KEY": ""}
	for k, v := range want {
		if vals[k] != v {
			t.Errorf("%s = %q, want %q\n%s", k, vals[k], v, out)
		}
	}
	for _, keep := range []string{"# Laravel\n", "# database\n", "# DB_HOST=127.0.0.1\n", "export DB_PORT=3307\n", "DB_DATABASE=old\n", "OTHER=\"keep me\"\n"} {
		if !strings.Contains(out, keep) {
			t.Errorf("lost %q:\n%s", keep, out)
		}
	}
	if !strings.Contains(out, "# Added by Mullion\n") || strings.Contains(out, "Redis") {
		t.Errorf("appended block:\n%s", out)
	}
	if strings.Count(out, "DB_HOST=127.0.0.1") != 2 { // the comment and the new line
		t.Errorf("DB_HOST:\n%s", out)
	}
}

func TestReadEnvExampleStaysInProject(t *testing.T) {
	dir := t.TempDir()
	if _, err := readEnvExample(dir); !os.IsNotExist(err) {
		t.Errorf("missing example: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env.example"), []byte("APP_NAME=x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := readEnvExample(dir)
	if err != nil || string(data) != "APP_NAME=x\n" {
		t.Fatalf("read = %q, %v", data, err)
	}
	if runtime.GOOS == "windows" {
		return // symlinks need privileges there
	}
	outside := filepath.Join(t.TempDir(), "secrets")
	if err := os.WriteFile(outside, []byte("TOKEN=stolen\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(link, ".env.example")); err != nil {
		t.Fatal(err)
	}
	if _, err := readEnvExample(link); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Errorf("a link out of the project was read: %v", err)
	}
	// A link inside the project is fine.
	in := t.TempDir()
	if err := os.WriteFile(filepath.Join(in, "env.dist"), []byte("A=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("env.dist", filepath.Join(in, ".env.example")); err != nil {
		t.Fatal(err)
	}
	if data, err := readEnvExample(in); err != nil || string(data) != "A=1\n" {
		t.Errorf("inside link: %q %v", data, err)
	}
	// A directory is refused.
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, ".env.example"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := readEnvExample(d); err == nil {
		t.Error("a directory was read")
	}
}

func TestCreateEnvFileNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	if envPresent(dir) {
		t.Fatal("present in an empty dir")
	}
	if err := createEnvFile(dir, []byte("A=1\n")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(filepath.Join(dir, ".env"))
		if st.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v", st.Mode().Perm())
		}
	}
	if err := createEnvFile(dir, []byte("B=2\n")); err == nil {
		t.Error("overwrote an existing .env")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, ".env")); string(data) != "A=1\n" {
		t.Errorf(".env = %q", data)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// A dangling link named .env counts as present and is not followed.
	d := t.TempDir()
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(target, filepath.Join(d, ".env")); err != nil {
		t.Fatal(err)
	}
	if !envPresent(d) {
		t.Error("dangling link not present")
	}
	if err := createEnvFile(d, []byte("A=1\n")); err == nil {
		t.Error("wrote through a dangling link")
	}
	if _, err := os.Stat(target); err == nil {
		t.Error("the link's target was created")
	}
}

func TestNewAppKey(t *testing.T) {
	k1, k2 := newAppKey(), newAppKey()
	if !strings.HasPrefix(k1, "base64:") || len(k1) != len("base64:")+44 || k1 == k2 {
		t.Errorf("keys %q %q", k1, k2)
	}
	if q, _ := envQuote(k1); q != k1 {
		t.Errorf("a key needs quoting: %s", q)
	}
}

// The project's own .env is read the same careful way: a link out of the
// project (another project's .env, /dev/zero) is not followed.
func TestProjectEnvReadStaysInProject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	b := newUpBox(t)
	b.a.State.Config.MySQL = "8.4.3"
	other := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(other, []byte("DB_CONNECTION=mysql\nDB_DATABASE=someone_elses\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "app")
	writeFiles(t, dir, map[string]string{"index.php": "", "mullion.yml": "version: 1\n"})
	if err := os.Symlink(other, filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}
	p := b.plan(dir, UpOptions{})
	if strings.Contains(strings.Join(p.Notes, " "), "someone_elses") {
		t.Errorf("notes read through the link: %v", p.Notes)
	}
	b.a.State.AddSite(config.Site{Name: "app", Path: dir})
	f, _, err := b.a.ExportProjectFile("app")
	if err != nil {
		t.Fatal(err)
	}
	if f.Database != nil {
		t.Errorf("export read through the link: %+v", f.Database)
	}
	// /dev/zero behind the name would never end: refused at once.
	dz := filepath.Join(t.TempDir(), "app2")
	writeFiles(t, dz, map[string]string{"index.php": "", "mullion.yml": "version: 1\n"})
	if err := os.Symlink("/dev/zero", filepath.Join(dz, ".env")); err != nil {
		t.Fatal(err)
	}
	b.plan(dz, UpOptions{})
}

// Every project file planning reads is bounded: .nvmrc and composer.lock
// behind a link to a pipe (which would block an open) or to another place
// are not followed, and PlanUp returns.
func TestPlanUpReadsNoUnboundedProjectFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks and pipes")
	}
	b := newUpBox(t)
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := mkfifo(pipe); err != nil {
		t.Skip("no mkfifo:", err)
	}
	dir := filepath.Join(t.TempDir(), "app")
	writeFiles(t, dir, map[string]string{"artisan": "", "composer.json": `{"require":{"laravel/octane":"^2"}}`, "package.json": "{}",
		"mullion.yml": "version: 1\nnode: \"22\"\nserver: octane\n"})
	for _, name := range []string{".nvmrc", "composer.lock"} {
		if err := os.Symlink(pipe, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(b.a.Paths.NodeVersionDir("22.1.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := b.a.PlanUp(dir, UpOptions{}); done <- err }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("PlanUp blocked on a project file")
	}
	// The limits: composer.lock up to 20 MB, .nvmrc small.
	big := filepath.Join(t.TempDir(), "p")
	writeFiles(t, big, map[string]string{"composer.lock": `{"packages":[{"name":"laravel/octane","version":"v2.12.0"}],"pad":"` + strings.Repeat("x", 2<<20) + `"}`})
	if !readComposerLock(big).OctaneInstalled {
		t.Error("a 2 MB composer.lock was not read")
	}
	writeFiles(t, big, map[string]string{".nvmrc": strings.Repeat("9", 5000)})
	if got := b.a.nodeArgFor(config.Site{Path: big}); got != b.a.State.Config.GlobalNode {
		t.Errorf("an oversized .nvmrc was used: %q", got[:10])
	}
}
