package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"pm/internal/caddy"
	"pm/internal/config"
	"pm/internal/frankenphp"
	"pm/internal/pmdir"
	"pm/internal/redisadmin"
)

// frankenBareApp is a sandbox App with a global PHP for the php-fpm
// sites, no FrankenPHP installed, and the hooks replaced so no test ever
// downloads, looks up releases or spawns a server. Installs go through a
// fake that seeds the build folder (binary and php-version).
func frankenBareApp(t *testing.T) (*App, *[]string) {
	t.Helper()
	a := redisTestApp(t)
	a.State.Config.GlobalPHP = "8.3.26"
	stopped := &[]string{}
	oldEnsure, oldStop, oldAvail, oldInstall := ensureFranken, stopFranken, availableFranken, installFranken
	t.Cleanup(func() {
		ensureFranken, stopFranken, availableFranken, installFranken = oldEnsure, oldStop, oldAvail, oldInstall
	})
	ensureFranken = func(r frankenphp.Run) (int, error) { return r.Site.Port, nil }
	stopFranken = func(_ pmdir.Paths, site string) { *stopped = append(*stopped, site) }
	availableFranken = func(context.Context) ([]frankenphp.Release, error) {
		t.Fatal("unexpected FrankenPHP release lookup")
		return nil, nil
	}
	installFranken = func(context.Context, pmdir.Paths, frankenphp.Release, func(string)) error {
		t.Fatal("unexpected FrankenPHP install")
		return nil
	}
	forgetFrankenReleases()
	t.Cleanup(forgetFrankenReleases)
	return a, stopped
}

// saveState saves the sandbox state: the switches that download reload
// it from disk afterwards.
func saveState(t *testing.T, a *App) {
	t.Helper()
	if err := a.State.Save(); err != nil {
		t.Fatal(err)
	}
}

// frankenTestApp is frankenBareApp with the legacy v1.14.0 build
// (PHP 8.3.26, the global PHP's branch) installed.
func frankenTestApp(t *testing.T) (*App, *[]string) {
	t.Helper()
	a, stopped := frankenBareApp(t)
	seedFranken(t, a.Paths, "v1.14.0", "8.3.26")
	return a, stopped
}

// seedFranken fakes an installed build: a binary that is never run and
// the php-version file, so nothing asks the binary for its PHP.
func seedFranken(t *testing.T, p pmdir.Paths, id, php string) {
	t.Helper()
	bin := frankenphp.Binary(p, id)
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(bin), "php-version"), []byte(php+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeBuild is an Available build of a PHP version under a tag.
func fakeBuild(tag, php string) frankenphp.Release {
	return frankenphp.Release{Tag: tag, ID: frankenphp.BuildID(tag, php), PHP: php,
		Asset: frankenphp.Asset{Name: "frankenphp-mac-arm64-php" + php, Digest: "sha256:00"}}
}

// fakeFrankenNet makes availableFranken return rels and installFranken
// seed what it is asked to install; it returns the installed ids.
func fakeFrankenNet(t *testing.T, rels ...frankenphp.Release) *[]string {
	t.Helper()
	installs := &[]string{}
	availableFranken = func(context.Context) ([]frankenphp.Release, error) { return rels, nil }
	installFranken = func(_ context.Context, p pmdir.Paths, rel frankenphp.Release, _ func(string)) error {
		*installs = append(*installs, rel.ID)
		seedFranken(t, p, rel.ID, rel.PHP)
		return nil
	}
	return installs
}

func frankenCaddyfile(t *testing.T, a *App) string {
	t.Helper()
	if err := a.WriteCaddyfile(nil, a.EnsureFrankenServers()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(a.Paths.Caddyfile())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSetSiteServerFranken(t *testing.T) {
	a, _ := frankenTestApp(t)
	addLaravelSite(t, a, "shop", "")
	if err := a.SetSiteServer(context.Background(), "shop", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	s := a.State.FindSite("shop")
	if s.Server != "frankenphp" || !s.OnFranken() || s.Franken == nil {
		t.Fatalf("site = %+v", s)
	}
	if s.Franken.Port < 44001 || s.Franken.Tag != "v1.14.0" || s.Franken.Worker {
		t.Fatalf("franken = %+v", s.Franken)
	}
	out := frankenCaddyfile(t, a)
	if !strings.Contains(out, "reverse_proxy 127.0.0.1:"+strconv.Itoa(s.Franken.Port)) {
		t.Errorf("no reverse_proxy to the FrankenPHP port:\n%s", out)
	}
	if strings.Contains(out, "php_fastcgi") {
		t.Errorf("php_fastcgi still in the Caddyfile:\n%s", out)
	}
	// Persisted.
	st, err := config.Load(a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.FindSite("shop"); got == nil || !got.OnFranken() || got.Franken.Port != s.Franken.Port {
		t.Errorf("saved site = %+v", got)
	}
}

func TestSwitchBackToFpm(t *testing.T) {
	a, stopped := frankenTestApp(t)
	addLaravelSite(t, a, "shop", "")
	ctx := context.Background()
	if err := a.SetSiteServer(ctx, "shop", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSiteServer(ctx, "shop", "fpm", "", false, nil); err != nil {
		t.Fatal(err)
	}
	s := a.State.FindSite("shop")
	if s.Server != "" || s.Franken != nil || s.OnFranken() {
		t.Fatalf("site = %+v", s)
	}
	if len(*stopped) == 0 || (*stopped)[0] != "shop" {
		t.Errorf("stopped = %v", *stopped)
	}
	if out := frankenCaddyfile(t, a); !strings.Contains(out, "php_fastcgi") {
		t.Errorf("no php_fastcgi after switching back:\n%s", out)
	}
}

func TestWorkerModeNeedsOctane(t *testing.T) {
	a, _ := frankenTestApp(t)
	dir := addLaravelSite(t, a, "shop", "")
	ctx := context.Background()
	err := a.SetSiteServer(ctx, "shop", "frankenphp", "", true, nil)
	if err == nil || err.Error() != "worker mode needs Laravel Octane — run: composer require laravel/octane" {
		t.Fatalf("err = %v", err)
	}
	if a.State.FindSite("shop").OnFranken() {
		t.Fatal("refused switch still changed the site")
	}
	lock := `{"packages":[{"name":"laravel/framework"},{"name":"laravel/octane"}],"packages-dev":[]}`
	if err := os.WriteFile(filepath.Join(dir, "composer.lock"), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSiteServer(ctx, "shop", "frankenphp", "", true, nil); err != nil {
		t.Fatal(err)
	}
	if s := a.State.FindSite("shop"); !s.OnFranken() || !s.Franken.Worker {
		t.Errorf("site = %+v", s.Franken)
	}
}

func TestOnlyPHPSites(t *testing.T) {
	a, _ := frankenTestApp(t)
	a.State.AddSite(config.Site{Name: "web", Path: t.TempDir(), Kind: "node", DevPort: 5173})
	err := a.SetSiteServer(context.Background(), "web", "frankenphp", "", false, nil)
	if err == nil || err.Error() != "only PHP sites can run on FrankenPHP" {
		t.Fatalf("err = %v", err)
	}
}

func TestFrankenPortsAvoidCollisions(t *testing.T) {
	a, _ := frankenTestApp(t)
	a.State.AddSite(config.Site{Name: "web", Path: t.TempDir(), Kind: "node", DevPort: 44001})
	a.State.AddSite(config.Site{Name: "old", Path: t.TempDir(), Server: "frankenphp",
		Franken: &config.Franken{Tag: "v1.14.0", Port: 44002}})
	a.State.AddSite(config.Site{Name: "octane", Path: t.TempDir(), Server: "frankenphp",
		Franken: &config.Franken{Tag: "v1.14.0", Port: 43003, Worker: true}})
	addLaravelSite(t, a, "shop", "")
	if err := a.SetSiteServer(context.Background(), "shop", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	// 44001 is a dev port, 44002 another FrankenPHP site's port and
	// 44003 the admin port of a worker on 43003 (+1000).
	if p := a.State.FindSite("shop").Franken.Port; p != 44004 {
		t.Errorf("port = %d, want 44004", p)
	}
	// A new port whose own admin port (+1000) is taken is skipped too.
	a.State.AddSite(config.Site{Name: "dev2", Path: t.TempDir(), Kind: "node", DevPort: 45005})
	addLaravelSite(t, a, "blog", "")
	if err := a.SetSiteServer(context.Background(), "blog", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	if p := a.State.FindSite("blog").Franken.Port; p != 44006 {
		t.Errorf("port = %d, want 44006 (44005's admin port 45005 is taken)", p)
	}
}

// TestPlainPHPSiteUnchanged: a PHP site that never chose a server still
// goes through php_fastcgi, with nothing FrankenPHP in its block.
func TestPlainPHPSiteUnchanged(t *testing.T) {
	a, _ := frankenTestApp(t)
	addLaravelSite(t, a, "shop", "")
	out := frankenCaddyfile(t, a)
	if !strings.Contains(out, "php_fastcgi 127.0.0.1:") {
		t.Errorf("no php_fastcgi:\n%s", out)
	}
	if strings.Contains(out, "reverse_proxy") || strings.Contains(strings.ToLower(out), "franken") {
		t.Errorf("FrankenPHP leaked into a plain PHP site:\n%s", out)
	}
}

func TestFrankenSiteConfMapping(t *testing.T) {
	a, _ := frankenTestApp(t)
	dir := addLaravelSite(t, a, "shop", "")
	s := a.State.FindSite("shop")
	s.Server, s.Franken = "frankenphp", &config.Franken{Tag: "v1.14.0", Port: 44005}
	s.Secure = true
	s.Perf = &config.Perf{Prod: true}
	var got frankenphp.Run
	ensureFranken = func(r frankenphp.Run) (int, error) { got = r; return r.Site.Port, nil }
	ports := a.EnsureFrankenServers()
	if ports["shop"] != 44005 {
		t.Fatalf("ports = %v", ports)
	}
	c := got.Site
	if c.Name != "shop" || c.Port != 44005 || !c.Secure || !c.FreezeOpcache || c.Env["APP_ENV"] != "production" {
		t.Errorf("conf = %+v", c)
	}
	if c.Root != caddy.DocRoot(dir) || got.ProjectDir != dir || got.Bin != frankenphp.Binary(a.Paths, "v1.14.0") {
		t.Errorf("run = %+v", got)
	}
	// Production-like mode stays out of the main Caddyfile for it.
	out := frankenCaddyfile(t, a)
	if strings.Contains(out, "APP_ENV") {
		t.Errorf("production env leaked into the main Caddyfile:\n%s", out)
	}
}

func TestEnsureFrankenStopsOrphans(t *testing.T) {
	a, stopped := frankenTestApp(t)
	if err := os.WriteFile(filepath.Join(a.Paths.PidsDir(), "franken-gone.pid"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.EnsureFrankenServers()
	if len(*stopped) != 1 || (*stopped)[0] != "gone" {
		t.Errorf("stopped = %v", *stopped)
	}
}

func TestFrankenServerDownIs503(t *testing.T) {
	a, _ := frankenTestApp(t)
	addLaravelSite(t, a, "shop", "")
	if err := a.SetSiteServer(context.Background(), "shop", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	ensureFranken = func(frankenphp.Run) (int, error) { return 0, os.ErrDeadlineExceeded }
	out := frankenCaddyfile(t, a)
	if strings.Contains(out, "reverse_proxy 127.0.0.1:44") || !strings.Contains(out, "503") {
		t.Errorf("a failed server should render the 503:\n%s", out)
	}
}

func TestFrankenInfo(t *testing.T) {
	a, _ := frankenTestApp(t)
	addLaravelSite(t, a, "shop", "")
	info, err := a.FrankenInfo("shop")
	if err != nil || info.Server != "fpm" || len(info.Installed) != 1 {
		t.Fatalf("info = %+v %v", info, err)
	}
	if err := a.SetSiteServer(context.Background(), "shop", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	info, err = a.FrankenInfo("shop")
	if err != nil || info.Server != "frankenphp" || info.Tag != "v1.14.0" || info.Port < 44001 || info.Running ||
		info.PHPVersion != "8.3.26" || info.Branch != "8.3" || !strings.HasSuffix(info.Log, "franken-shop.log") {
		t.Fatalf("info = %+v %v", info, err)
	}
}

// The site runs the FrankenPHP build of its own PHP branch.
func TestSetSiteServerUsesSitePHPBranch(t *testing.T) {
	a, _ := frankenBareApp(t)
	a.State.Config.GlobalPHP = "8.3.30"
	installs := fakeFrankenNet(t, fakeBuild("v1.14.0", "8.6.0"), fakeBuild("v1.14.0", "8.3.30"))
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	if err := a.SetSiteServer(context.Background(), "shop", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	s := a.State.FindSite("shop")
	if s.Franken == nil || s.Franken.Tag != "v1.14.0-php8.3.30" || s.Franken.Port < 44001 {
		t.Fatalf("franken = %+v", s.Franken)
	}
	if strings.Join(*installs, ",") != "v1.14.0-php8.3.30" {
		t.Errorf("installs = %v", *installs)
	}
	// A second site of the branch reuses the installed build.
	addLaravelSite(t, a, "blog", "")
	if err := a.SetSiteServer(context.Background(), "blog", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	if got := a.State.FindSite("blog").Franken.Tag; got != "v1.14.0-php8.3.30" || len(*installs) != 1 {
		t.Errorf("blog tag = %q, installs = %v", got, *installs)
	}
}

// No build of the site's branch anywhere: a clear error, still on fpm.
func TestSetSiteServerMissingBranch(t *testing.T) {
	a, _ := frankenTestApp(t) // 8.3 installed
	fakeFrankenNet(t, fakeBuild("v1.14.0", "8.6.0"), fakeBuild("v1.14.0", "8.4.27"))
	addLaravelSite(t, a, "shop", "")
	a.State.FindSite("shop").PHP = "8.1.33"
	err := a.SetSiteServer(context.Background(), "shop", "frankenphp", "", false, nil)
	if err == nil || !strings.Contains(err.Error(), "no FrankenPHP build for PHP 8.1 on this computer") ||
		!strings.Contains(err.Error(), "available: 8.6, 8.4, 8.3") {
		t.Fatalf("err = %v", err)
	}
	if s := a.State.FindSite("shop"); s.OnFranken() || s.Franken != nil {
		t.Errorf("site changed: %+v", s)
	}
}

// --php picks another branch: the server stops, the build changes, the
// port stays.
func TestSetSiteServerSwitchBranchKeepsPort(t *testing.T) {
	a, stopped := frankenTestApp(t) // 8.3 installed
	installs := fakeFrankenNet(t, fakeBuild("v1.14.0", "8.4.27"))
	addLaravelSite(t, a, "shop", "")
	ctx := context.Background()
	if err := a.SetSiteServer(ctx, "shop", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	port := a.State.FindSite("shop").Franken.Port
	// The same branch again keeps everything.
	if err := a.SetSiteServer(ctx, "shop", "frankenphp", "8.3", false, nil); err != nil {
		t.Fatal(err)
	}
	if len(*stopped) != 0 || len(*installs) != 0 {
		t.Fatalf("same branch: stopped = %v, installs = %v", *stopped, *installs)
	}
	if err := a.SetSiteServer(ctx, "shop", "frankenphp", "8.4", false, nil); err != nil {
		t.Fatal(err)
	}
	f := a.State.FindSite("shop").Franken
	if f.Tag != "v1.14.0-php8.4.27" || f.Port != port {
		t.Errorf("franken = %+v, want the 8.4 build on port %d", f, port)
	}
	if strings.Join(*stopped, ",") != "shop" {
		t.Errorf("stopped = %v", *stopped)
	}
	// Without --php an existing FrankenPHP site keeps its build.
	if err := a.SetSiteServer(ctx, "shop", "frankenphp", "", false, nil); err != nil {
		t.Fatal(err)
	}
	if got := a.State.FindSite("shop").Franken.Tag; got != "v1.14.0-php8.4.27" {
		t.Errorf("tag = %q", got)
	}
}

func TestUpdateFrankenPerBranch(t *testing.T) {
	a, stopped := frankenBareApp(t)
	seedFranken(t, a.Paths, "v1.14.0-php8.4.26", "8.4.26")
	seedFranken(t, a.Paths, "v1.14.0-php8.3.30", "8.3.30")
	addLaravelSite(t, a, "shop", "")
	a.State.FindSite("shop").Server = "frankenphp"
	a.State.FindSite("shop").Franken = &config.Franken{Tag: "v1.14.0-php8.4.26", Port: 44001}
	installs := fakeFrankenNet(t, fakeBuild("v1.14.0", "8.4.27"), fakeBuild("v1.14.0", "8.3.30"))
	ids, err := a.UpdateFranken(context.Background(), "", nil)
	if err != nil || strings.Join(ids, ",") != "v1.14.0-php8.4.27" {
		t.Fatalf("ids = %v, err = %v", ids, err)
	}
	if strings.Join(*installs, ",") != "v1.14.0-php8.4.27" {
		t.Errorf("installs = %v", *installs)
	}
	if f := a.State.FindSite("shop").Franken; f.Tag != "v1.14.0-php8.4.27" || f.Port != 44001 {
		t.Errorf("franken = %+v", f)
	}
	if strings.Join(*stopped, ",") != "shop" {
		t.Errorf("stopped = %v", *stopped)
	}
	if got := strings.Join(frankenphp.Installed(a.Paths), ","); got != "v1.14.0-php8.4.27,v1.14.0-php8.3.30" {
		t.Errorf("installed = %s", got)
	}
	// Nothing newer: no install, nothing returned.
	ids, err = a.UpdateFranken(context.Background(), "8.4", nil)
	if err != nil || len(ids) != 0 || len(*installs) != 1 {
		t.Errorf("second update: ids = %v, err = %v, installs = %v", ids, err, *installs)
	}
	// A branch that isn't installed is refused.
	if _, err := a.UpdateFranken(context.Background(), "8.6", nil); err == nil ||
		!strings.Contains(err.Error(), "8.6") {
		t.Errorf("uninstalled branch: err = %v", err)
	}
}

// A v2.6.0 install (folder named by tag only) is listed with its PHP and
// moves into the per-PHP scheme on update.
func TestLegacyTagListedAndUpdated(t *testing.T) {
	a, _ := frankenBareApp(t)
	seedFranken(t, a.Paths, "v1.14.0", "8.6.0")
	addLaravelSite(t, a, "shop", "")
	a.State.FindSite("shop").Server = "frankenphp"
	a.State.FindSite("shop").Franken = &config.Franken{Tag: "v1.14.0", Port: 44001}
	fakeFrankenNet(t, fakeBuild("v1.14.0", "8.6.1"))

	builds := a.FrankenBuilds(context.Background())
	if len(builds.Installed) != 1 {
		t.Fatalf("installed = %+v", builds.Installed)
	}
	b := builds.Installed[0]
	if b.ID != "v1.14.0" || b.PHP != "8.6.0" || b.Branch != "8.6" || strings.Join(b.Sites, ",") != "shop" ||
		b.Update != "v1.14.0-php8.6.1" {
		t.Errorf("build = %+v", b)
	}

	ids, err := a.UpdateFranken(context.Background(), "8.6", nil)
	if err != nil || strings.Join(ids, ",") != "v1.14.0-php8.6.1" {
		t.Fatalf("ids = %v, err = %v", ids, err)
	}
	if got := a.State.FindSite("shop").Franken.Tag; got != "v1.14.0-php8.6.1" {
		t.Errorf("tag = %q", got)
	}
	if got := strings.Join(frankenphp.Installed(a.Paths), ","); got != "v1.14.0-php8.6.1" {
		t.Errorf("installed = %s, want the legacy folder gone", got)
	}
}

// The same PHP and tag as a legacy folder is still a migration.
func TestLegacySamePHPMigrates(t *testing.T) {
	a, _ := frankenBareApp(t)
	seedFranken(t, a.Paths, "v1.14.0", "8.6.0")
	fakeFrankenNet(t, fakeBuild("v1.14.0", "8.6.0"))
	ids, err := a.UpdateFranken(context.Background(), "", nil)
	if err != nil || strings.Join(ids, ",") != "v1.14.0-php8.6.0" {
		t.Fatalf("ids = %v, err = %v", ids, err)
	}
	if got := strings.Join(frankenphp.Installed(a.Paths), ","); got != "v1.14.0-php8.6.0" {
		t.Errorf("installed = %s", got)
	}
}

func TestUninstallFrankenRefusedWhileUsed(t *testing.T) {
	a, _ := frankenTestApp(t)
	addLaravelSite(t, a, "shop", "")
	addLaravelSite(t, a, "blog", "")
	ctx := context.Background()
	for _, n := range []string{"blog", "shop"} {
		if err := a.SetSiteServer(ctx, n, "frankenphp", "", false, nil); err != nil {
			t.Fatal(err)
		}
	}
	err := a.UninstallFranken("v1.14.0")
	if err == nil || err.Error() != "FrankenPHP v1.14.0 is used by blog, shop — switch them first" {
		t.Fatalf("err = %v", err)
	}
	if len(frankenphp.Installed(a.Paths)) != 1 {
		t.Fatal("a refused uninstall removed the build")
	}
	for _, n := range []string{"blog", "shop"} {
		if err := a.SetSiteServer(ctx, n, "fpm", "", false, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.UninstallFranken("v1.14.0"); err != nil {
		t.Fatal(err)
	}
	if len(frankenphp.Installed(a.Paths)) != 0 {
		t.Error("build still installed")
	}
	if err := a.UninstallFranken("v1.14.0"); err == nil {
		t.Error("uninstalling a missing build should fail")
	}
	if err := a.UninstallFranken("../x"); err == nil {
		t.Error("a path is not a build id")
	}
}

func TestFrankenBuildsOfflineStillListsInstalled(t *testing.T) {
	a, _ := frankenTestApp(t)
	availableFranken = func(context.Context) ([]frankenphp.Release, error) {
		return nil, errors.New("checking for FrankenPHP releases: offline")
	}
	b := a.FrankenBuilds(context.Background())
	if len(b.Installed) != 1 || b.Installed[0].ID != "v1.14.0" || b.Installed[0].Sites == nil {
		t.Errorf("installed = %+v", b.Installed)
	}
	if !strings.Contains(b.Error, "offline") || !b.Supported || b.Available == nil {
		t.Errorf("builds = %+v", b)
	}
	// An unsupported platform is not a network error.
	forgetFrankenReleases()
	availableFranken = func(context.Context) ([]frankenphp.Release, error) {
		return nil, fmt.Errorf("probe: %w", frankenphp.ErrUnsupported)
	}
	if b := a.FrankenBuilds(context.Background()); b.Supported || b.Error == "" {
		t.Errorf("unsupported: %+v", b)
	}
}

func TestInstallFrankenBranch(t *testing.T) {
	a, _ := frankenTestApp(t) // 8.3 installed
	installs := fakeFrankenNet(t, fakeBuild("v1.14.0", "8.4.27"))
	id, err := a.InstallFrankenBranch(context.Background(), "8.4", nil)
	if err != nil || id != "v1.14.0-php8.4.27" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
	// Installed already: nothing downloaded.
	if id, err := a.InstallFrankenBranch(context.Background(), "8.3", nil); err != nil || id != "v1.14.0" || len(*installs) != 1 {
		t.Errorf("id = %q, err = %v, installs = %v", id, err, *installs)
	}
	if _, err := a.InstallFrankenBranch(context.Background(), "8.1", nil); err == nil ||
		!strings.Contains(err.Error(), "no FrankenPHP build for PHP 8.1") {
		t.Errorf("err = %v", err)
	}
	if _, err := a.InstallFrankenBranch(context.Background(), "../8", nil); err == nil {
		t.Error("a bad branch should be refused")
	}
}

func TestSetDefaultServerValidates(t *testing.T) {
	a, _ := frankenBareApp(t)
	// A slice, not a map: the refusal below checks the last stored value.
	for _, c := range []struct{ in, want string }{
		{"", ""}, {"fpm", ""}, {"php-fpm", ""}, {"FPM", ""}, {" frankenphp ", "frankenphp"}, {"FrankenPHP", "frankenphp"},
	} {
		if err := a.SetDefaultServer(c.in); err != nil {
			t.Fatalf("SetDefaultServer(%q) = %v", c.in, err)
		}
		if got := a.State.Config.DefaultServer; got != c.want {
			t.Errorf("SetDefaultServer(%q): stored %q, want %q", c.in, got, c.want)
		}
	}
	if err := a.SetDefaultServer("nginx"); err == nil {
		t.Error("an unknown server should be refused")
	}
	if a.State.Config.DefaultServer != "frankenphp" {
		t.Errorf("a refused value changed the setting: %q", a.State.Config.DefaultServer)
	}
	// It is saved: a reload sees it.
	st, err := config.Load(a.Paths)
	if err != nil || st.Config.DefaultServer != "frankenphp" {
		t.Errorf("reloaded default = %q, err = %v", st.Config.DefaultServer, err)
	}
}

// A failed FrankenPHP setup never blocks linking: the site stays on
// php-fpm and the note says why.
func TestLinkDefaultFrankenFallsBack(t *testing.T) {
	a, _ := frankenBareApp(t)
	if err := a.SetDefaultServer("frankenphp"); err != nil {
		t.Fatal(err)
	}
	availableFranken = func(context.Context) ([]frankenphp.Release, error) {
		return nil, errors.New("checking for FrankenPHP releases: offline")
	}
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	note := a.ApplyDefaultServer(context.Background(), "shop", nil)
	if !strings.HasPrefix(note, "kept on PHP-FPM: ") || !strings.Contains(note, "offline") {
		t.Fatalf("note = %q", note)
	}
	if s := a.State.FindSite("shop"); s.Server != "" || s.Franken != nil {
		t.Errorf("site changed: %+v", s)
	}
}

func TestLinkDefaultFrankenUsesSiteBranch(t *testing.T) {
	a, _ := frankenBareApp(t)
	a.State.Config.GlobalPHP = "8.3.30"
	installs := fakeFrankenNet(t, fakeBuild("v1.14.0", "8.6.0"), fakeBuild("v1.14.0", "8.3.30"), fakeBuild("v1.14.0", "8.4.27"))
	if err := a.SetDefaultServer("frankenphp"); err != nil {
		t.Fatal(err)
	}
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	if note := a.ApplyDefaultServer(context.Background(), "shop", nil); note != "" {
		t.Fatalf("note = %q", note)
	}
	s := a.State.FindSite("shop")
	if !s.OnFranken() || s.Franken == nil || s.Franken.Tag != "v1.14.0-php8.3.30" || s.Franken.Worker {
		t.Fatalf("site = %+v franken = %+v", s, s.Franken)
	}
	if strings.Join(*installs, ",") != "v1.14.0-php8.3.30" {
		t.Errorf("installs = %v", *installs)
	}
	// A site isolated on another PHP gets that branch.
	addLaravelSite(t, a, "blog", "")
	a.State.FindSite("blog").PHP = "8.4.27"
	saveState(t, a)
	if note := a.ApplyDefaultServer(context.Background(), "blog", nil); note != "" {
		t.Fatalf("note = %q", note)
	}
	if got := a.State.FindSite("blog").Franken.Tag; got != "v1.14.0-php8.4.27" {
		t.Errorf("blog tag = %q", got)
	}
	// The change is saved, not only held in memory.
	st, err := config.Load(a.Paths)
	if err != nil || st.FindSite("shop") == nil || !st.FindSite("shop").OnFranken() {
		t.Errorf("not saved: %v %+v", err, st.FindSite("shop"))
	}
}

// With php-fpm as the default, and for sites that are not PHP, nothing
// happens (and no release lookup).
func TestApplyDefaultServerNoOps(t *testing.T) {
	a, _ := frankenBareApp(t) // any lookup or install fails the test
	addLaravelSite(t, a, "shop", "")
	if note := a.ApplyDefaultServer(context.Background(), "shop", nil); note != "" {
		t.Errorf("fpm default: note = %q", note)
	}
	if err := a.SetDefaultServer("frankenphp"); err != nil {
		t.Fatal(err)
	}
	a.State.AddSite(config.Site{Name: "ui", Path: t.TempDir(), Kind: "node"})
	if note := a.ApplyDefaultServer(context.Background(), "ui", nil); note != "" {
		t.Errorf("node site: note = %q", note)
	}
	if note := a.ApplyDefaultServer(context.Background(), "missing", nil); note != "" {
		t.Errorf("missing site: note = %q", note)
	}
	if s := a.State.FindSite("shop"); s.Server != "" {
		t.Errorf("shop = %+v", s)
	}
}

// The default is for sites the user links. A tool site linked by Mullion
// (phpRedisAdmin here; phpMyAdmin, Adminer and mongo-express take the
// same kind of path) stays on php-fpm.
func TestDefaultServerNotAppliedToToolSites(t *testing.T) {
	a, _ := frankenBareApp(t) // any lookup or install fails the test
	a.State.Config.Redis = "8.10.2"
	if err := a.SetDefaultServer("frankenphp"); err != nil {
		t.Fatal(err)
	}
	dir := redisadmin.Dir(a.Paths)
	for _, f := range []string{"index.php", "vendor/autoload.php"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte("<?php"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.EnsureRedisAdmin(context.Background(), -1); err != nil {
		t.Fatal(err)
	}
	s := a.State.FindSite(redisadmin.SiteName)
	if s == nil || s.Server != "" || s.Franken != nil {
		t.Fatalf("tool site = %+v", s)
	}
}

// A site counts as using a build by its pin alone: uninstall refuses it
// and prune keeps it, whatever its server field says.
func TestFrankenUsePredicateIsThePin(t *testing.T) {
	a, _ := frankenTestApp(t)
	addLaravelSite(t, a, "shop", "")
	a.State.FindSite("shop").Franken = &config.Franken{Tag: "v1.14.0", Port: 44001} // Server left ""
	err := a.UninstallFranken("v1.14.0")
	if err == nil || !strings.Contains(err.Error(), "used by shop") {
		t.Fatalf("uninstall err = %v", err)
	}
	seedFranken(t, a.Paths, "v1.14.0-php8.3.30", "8.3.30")
	a.pruneFranken([]string{"v1.14.0-php8.3.30"})
	have := map[string]bool{}
	for _, id := range frankenphp.Installed(a.Paths) {
		have[id] = true
	}
	if !have["v1.14.0"] || !have["v1.14.0-php8.3.30"] {
		t.Errorf("prune removed a pinned build: %v", have)
	}
}

// A site left on an older build of its branch (a legacy folder beside
// the per-PHP one) moves to the branch's best build, even when nothing
// new is published; the build nobody uses is then pruned.
func TestUpdateFrankenMovesSitesOffOlderBuilds(t *testing.T) {
	a, stopped := frankenBareApp(t)
	seedFranken(t, a.Paths, "v1.14.0", "8.6.0")
	seedFranken(t, a.Paths, "v1.14.0-php8.6.0", "8.6.0")
	addLaravelSite(t, a, "shop", "")
	a.State.FindSite("shop").Server = "frankenphp"
	a.State.FindSite("shop").Franken = &config.Franken{Tag: "v1.14.0", Port: 44001}
	fakeFrankenNet(t, fakeBuild("v1.14.0", "8.6.0")) // already current
	ids, err := a.UpdateFranken(context.Background(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Errorf("ids = %v, nothing was installed", ids)
	}
	if f := a.State.FindSite("shop").Franken; f.Tag != "v1.14.0-php8.6.0" || f.Port != 44001 {
		t.Errorf("franken = %+v", f)
	}
	if strings.Join(*stopped, ",") != "shop" {
		t.Errorf("stopped = %v", *stopped)
	}
	if got := strings.Join(frankenphp.Installed(a.Paths), ","); got != "v1.14.0-php8.6.0" {
		t.Errorf("installed = %s", got)
	}
}

// blockingInstall makes installFranken seed the build only once release
// is closed; started is closed when the download begins.
func blockingInstall(t *testing.T, rels ...frankenphp.Release) (started, release chan struct{}) {
	t.Helper()
	started, release = make(chan struct{}), make(chan struct{})
	availableFranken = func(context.Context) ([]frankenphp.Release, error) { return rels, nil }
	installFranken = func(_ context.Context, p pmdir.Paths, rel frankenphp.Release, _ func(string)) error {
		close(started)
		<-release
		seedFranken(t, p, rel.ID, rel.PHP)
		return nil
	}
	return started, release
}

// changeOnDisk edits the saved state the way another request would while
// this App downloads: load, change, save.
func changeOnDisk(t *testing.T, a *App, change func(*config.State)) {
	t.Helper()
	st, err := config.Load(a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	change(st)
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
}

// What is saved while the default server's build downloads (another
// link, a setting) survives the switch.
func TestApplyDefaultServerKeepsChangesMadeDuringDownload(t *testing.T) {
	a, _ := frankenBareApp(t)
	if err := a.SetDefaultServer("frankenphp"); err != nil {
		t.Fatal(err)
	}
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	started, release := blockingInstall(t, fakeBuild("v1.14.0", "8.3.26"))
	done := make(chan string)
	go func() { done <- a.ApplyDefaultServer(context.Background(), "shop", nil) }()
	<-started
	other := t.TempDir()
	changeOnDisk(t, a, func(st *config.State) {
		st.AddSite(config.Site{Name: "blog", Path: other})
		st.Config.MySQLPassword = "changed-meanwhile"
	})
	close(release)
	if note := <-done; note != "" {
		t.Fatalf("note = %q", note)
	}
	st, err := config.Load(a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	if st.FindSite("blog") == nil || st.Config.MySQLPassword != "changed-meanwhile" {
		t.Errorf("a change made during the download was lost: sites %+v, config %+v", st.Sites, st.Config)
	}
	if s := st.FindSite("shop"); s == nil || !s.OnFranken() || s.Franken == nil || s.Franken.Tag != "v1.14.0-php8.3.26" {
		t.Errorf("shop = %+v", s)
	}
	if a.State.FindSite("blog") == nil {
		t.Error("the App's state was not reloaded")
	}
}

// A site unlinked while its build downloads is not brought back.
func TestApplyDefaultServerSiteRemovedDuringDownload(t *testing.T) {
	a, _ := frankenBareApp(t)
	if err := a.SetDefaultServer("frankenphp"); err != nil {
		t.Fatal(err)
	}
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	started, release := blockingInstall(t, fakeBuild("v1.14.0", "8.3.26"))
	done := make(chan string)
	go func() { done <- a.ApplyDefaultServer(context.Background(), "shop", nil) }()
	<-started
	changeOnDisk(t, a, func(st *config.State) { st.RemoveSite("shop") })
	close(release)
	if note := <-done; note != "" {
		t.Errorf("note = %q", note)
	}
	st, err := config.Load(a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	if st.FindSite("shop") != nil {
		t.Errorf("the unlinked site came back: %+v", st.FindSite("shop"))
	}
}

// A site switched by hand while its build downloads keeps that choice.
func TestApplyDefaultServerSiteSwitchedDuringDownload(t *testing.T) {
	a, _ := frankenBareApp(t)
	if err := a.SetDefaultServer("frankenphp"); err != nil {
		t.Fatal(err)
	}
	seedFranken(t, a.Paths, "v1.14.0-php8.4.27", "8.4.27")
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	started, release := blockingInstall(t, fakeBuild("v1.14.0", "8.3.26"))
	done := make(chan string)
	go func() { done <- a.ApplyDefaultServer(context.Background(), "shop", nil) }()
	<-started
	changeOnDisk(t, a, func(st *config.State) {
		s := st.FindSite("shop")
		s.Server, s.Franken = "frankenphp", &config.Franken{Tag: "v1.14.0-php8.4.27", Port: 44001}
	})
	close(release)
	if note := <-done; note != "" {
		t.Errorf("note = %q", note)
	}
	st, _ := config.Load(a.Paths)
	if f := st.FindSite("shop").Franken; f == nil || f.Tag != "v1.14.0-php8.4.27" || f.Port != 44001 {
		t.Errorf("franken = %+v", f)
	}
}

// The panel's switch job (SetSiteServer on a freshly loaded App) also
// keeps what was saved while it downloaded.
func TestSetSiteServerKeepsChangesMadeDuringDownload(t *testing.T) {
	a, _ := frankenBareApp(t)
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	started, release := blockingInstall(t, fakeBuild("v1.14.0", "8.3.26"))
	done := make(chan error)
	go func() { done <- a.SetSiteServer(context.Background(), "shop", "frankenphp", "", false, nil) }()
	<-started
	other := t.TempDir()
	changeOnDisk(t, a, func(st *config.State) { st.AddSite(config.Site{Name: "blog", Path: other}) })
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	st, err := config.Load(a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	if st.FindSite("blog") == nil {
		t.Error("a site linked during the download was lost")
	}
	if s := st.FindSite("shop"); !s.OnFranken() || s.Franken.Tag != "v1.14.0-php8.3.26" {
		t.Errorf("shop = %+v", s)
	}

	// Unlinked during the download: an error, and it stays unlinked.
	addLaravelSite(t, a, "cart", "")
	a.State.FindSite("cart").PHP = "8.4.27"
	saveState(t, a)
	started, release = blockingInstall(t, fakeBuild("v1.14.0", "8.4.27"))
	go func() { done <- a.SetSiteServer(context.Background(), "cart", "frankenphp", "", false, nil) }()
	<-started
	changeOnDisk(t, a, func(st *config.State) { st.RemoveSite("cart") })
	close(release)
	if err := <-done; err == nil || !strings.Contains(err.Error(), `no site named "cart"`) {
		t.Errorf("err = %v", err)
	}
	if st, _ := config.Load(a.Paths); st.FindSite("cart") != nil {
		t.Error("the unlinked site came back")
	}
}

// Downloads, installs, prunes and pins are serialised: an uninstall (or
// update, or another switch) waits for the link's download and pin.
func TestFrankenOperationsAreSerialised(t *testing.T) {
	a, _ := frankenBareApp(t)
	if err := a.SetDefaultServer("frankenphp"); err != nil {
		t.Fatal(err)
	}
	addLaravelSite(t, a, "shop", "")
	saveState(t, a)
	started, release := blockingInstall(t, fakeBuild("v1.14.0", "8.3.26"))
	done := make(chan string)
	go func() { done <- a.ApplyDefaultServer(context.Background(), "shop", nil) }()
	<-started

	// A second App, as a parallel panel job would load.
	st, err := config.Load(a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	b := &App{Paths: a.Paths, State: st, skipApply: true}
	seedFranken(t, a.Paths, "v1.14.0", "8.6.0") // an unused build to uninstall
	uninstalled := make(chan error)
	go func() { uninstalled <- b.UninstallFranken("v1.14.0") }()
	select {
	case err := <-uninstalled:
		t.Fatalf("uninstall ran during the download: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if note := <-done; note != "" {
		t.Fatalf("note = %q", note)
	}
	if err := <-uninstalled; err != nil {
		t.Fatal(err)
	}
	// The pinned build is still there; only the unused one went.
	if got := strings.Join(frankenphp.Installed(a.Paths), ","); got != "v1.14.0-php8.3.26" {
		t.Errorf("installed = %s", got)
	}
}

// The panel's build list asks GitHub once per ten minutes; an install
// forgets the cached answer.
func TestFrankenBuildsCachesReleases(t *testing.T) {
	a, _ := frankenBareApp(t)
	calls := 0
	rels := []frankenphp.Release{fakeBuild("v1.14.0", "8.4.27")}
	availableFranken = func(context.Context) ([]frankenphp.Release, error) {
		calls++
		return rels, nil
	}
	installFranken = func(_ context.Context, p pmdir.Paths, rel frankenphp.Release, _ func(string)) error {
		seedFranken(t, p, rel.ID, rel.PHP)
		return nil
	}
	now := time.Now()
	frankenNow = func() time.Time { return now }
	t.Cleanup(func() { frankenNow = time.Now })

	ctx := context.Background()
	if b := a.FrankenBuilds(ctx); len(b.Available) != 1 || calls != 1 {
		t.Fatalf("first: available = %+v, calls = %d", b.Available, calls)
	}
	now = now.Add(9 * time.Minute)
	if b := a.FrankenBuilds(ctx); len(b.Available) != 1 || calls != 1 {
		t.Errorf("within the TTL: available = %+v, calls = %d", b.Available, calls)
	}
	// An install asks for real and forgets the cache.
	if _, err := a.InstallFrankenBranch(ctx, "8.4", nil); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("install used the cache: calls = %d", calls)
	}
	if a.FrankenBuilds(ctx); calls != 3 {
		t.Errorf("after an install: calls = %d, want a fresh lookup", calls)
	}
	now = now.Add(11 * time.Minute)
	if a.FrankenBuilds(ctx); calls != 4 {
		t.Errorf("after the TTL: calls = %d", calls)
	}

	// A failure is kept for a minute only.
	forgetFrankenReleases()
	availableFranken = func(context.Context) ([]frankenphp.Release, error) {
		calls++
		return nil, errors.New("403 rate limited")
	}
	calls = 0
	for i := 0; i < 3; i++ {
		if b := a.FrankenBuilds(ctx); !strings.Contains(b.Error, "403") {
			t.Fatalf("error = %q", b.Error)
		}
	}
	if calls != 1 {
		t.Errorf("a failure hammered the API: calls = %d", calls)
	}
	now = now.Add(61 * time.Second)
	a.FrankenBuilds(ctx)
	if calls != 2 {
		t.Errorf("a failure was kept past a minute: calls = %d", calls)
	}

	// A lookup cut short by the request is not kept.
	forgetFrankenReleases()
	calls = 0
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	availableFranken = func(c context.Context) ([]frankenphp.Release, error) {
		calls++
		return nil, c.Err()
	}
	a.FrankenBuilds(cctx)
	availableFranken = func(context.Context) ([]frankenphp.Release, error) { calls++; return rels, nil }
	if b := a.FrankenBuilds(ctx); len(b.Available) != 1 || calls != 2 {
		t.Errorf("a cancelled lookup was cached: available = %+v, calls = %d", b.Available, calls)
	}
}

// The build list counts a site by its pin, like uninstall and prune.
func TestFrankenBuildsSitesByPin(t *testing.T) {
	a, _ := frankenTestApp(t)
	availableFranken = func(context.Context) ([]frankenphp.Release, error) { return nil, nil }
	addLaravelSite(t, a, "shop", "")
	a.State.FindSite("shop").Franken = &config.Franken{Tag: "v1.14.0", Port: 44001} // Server left ""
	b := a.FrankenBuilds(context.Background())
	if len(b.Installed) != 1 || strings.Join(b.Installed[0].Sites, ",") != "shop" {
		t.Errorf("installed = %+v", b.Installed)
	}
}
