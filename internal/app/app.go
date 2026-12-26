// Package app wires the pieces together: it loads state and knows how to
// converge the machine (Caddyfile, hosts file, php-cgi processes, junction)
// to match that state.
package app

import (
	"context"

	"fmt"
	"os"
	"path/filepath"
	"pm/internal/agent"
	"runtime"
	"sort"
	"strings"
	"time"

	"pm/internal/caddy"
	"pm/internal/config"
	"pm/internal/devserver"
	"pm/internal/fcgi"
	"pm/internal/hosts"
	"pm/internal/junction"
	"pm/internal/mongodb"
	"pm/internal/mssql"
	"pm/internal/mysql"
	"pm/internal/nodever"
	"pm/internal/phpver"
	"pm/internal/pmdir"
	"pm/internal/postgres"
)

type App struct {
	Paths pmdir.Paths
	State *config.State

	// skipApply is set by this package's own tests, never by New(). The
	// one production path that sets it is ApplyDefaultServer, briefly,
	// because its caller applies right after (so it only saves). Apply()
	// reconciles the REAL machine —
	// the system hosts file and the global Caddy admin API — regardless
	// of Paths.Home, so a test that points Paths at a sandbox directory
	// must still route through applyIfEnabled() instead of calling
	// Apply() directly, or it would edit the developer's actual
	// /etc/hosts and running Caddy instance.
	skipApply bool

	// Progress, when set, receives a short human-readable line before
	// each slow step of Apply (dev servers, the hosts file, Caddy...),
	// so a caller like the control panel can show what it is waiting
	// on — e.g. an administrator prompt that opened behind its window.
	Progress func(string)
}

// progress reports a step to Progress, when someone is listening.
func (a *App) progress(msg string) {
	if a.Progress != nil {
		a.Progress(msg)
	}
}

func New() (*App, error) {
	paths, err := pmdir.New()
	if err != nil {
		return nil, err
	}
	if err := paths.EnsureLayout(); err != nil {
		return nil, err
	}
	state, err := config.Load(paths)
	if err != nil {
		return nil, err
	}
	ApplyPortConfig(state.Config)
	mysql.RootPassword = state.Config.MySQLPassword
	postgres.Password = state.Config.PostgresPassword
	mssql.Password = state.Config.MSSQLPassword
	paths.Backups = state.Config.BackupDir
	return &App{Paths: paths, State: state}, nil
}

// SiteVersion returns the full PHP version a site should run on.
func (a *App) SiteVersion(s config.Site) string {
	if s.PHP != "" {
		return s.PHP
	}
	return a.State.Config.GlobalPHP
}

// NeededVersions is the set of PHP versions that must have a running
// php-cgi process: the global one plus every isolated site's.
func (a *App) NeededVersions() []string {
	set := map[string]bool{}
	if v := a.State.Config.GlobalPHP; v != "" {
		set[v] = true
	}
	for _, s := range a.State.Sites {
		if s.IsPHP() && s.PHP != "" {
			set[s.PHP] = true
		}
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// Hostnames of all linked sites, plus their explicit subdomain aliases
// (a hosts file can't express the "*" wildcard — that needs WildcardDNS).
func (a *App) Hostnames() []string {
	out := make([]string, 0, len(a.State.Sites))
	for _, s := range a.State.Sites {
		host := a.State.Host(s)
		out = append(out, host)
		out = append(out, explicitAliasHosts(s, host)...)
	}
	if a.mailSiteActive() {
		out = append(out, MailHost(a.State.Config.TLD))
	}
	return out
}

// WriteCaddyfile regenerates ~/.mullion/Caddyfile from the current
// state. devPorts maps node site names to their running dev-server port
// and frankenPorts PHP sites on FrankenPHP to their server's port (0 =
// down, which renders a friendly 503).
func (a *App) WriteCaddyfile(devPorts, frankenPorts map[string]int) error {
	var confs []caddy.SiteConf
	for _, s := range a.State.Sites {
		conf := caddy.SiteConf{
			Name:    s.Name,
			Host:    a.State.Host(s),
			Aliases: SiteHosts(s, a.State.Config.TLD)[1:],
			Kind:    s.Kind,
			Secure:  s.Secure,
		}
		switch s.Kind {
		case "node":
			if s.Mode == "build" {
				conf.Kind = "static"
				conf.Root = filepath.Join(s.Path, s.BuildDir)
				conf.Prod = a.prodCaddyConf(s)
				break
			}
			conf.ProxyPort = devPorts[s.Name]
			conf.RewriteHost = needsHostRewrite(s.Path)
			conf.AgentPort = agent.Port
		case "static":
			conf.Root = filepath.Join(s.Path, s.BuildDir)
			conf.Prod = a.prodCaddyConf(s)
		default: // php
			if s.OnFranken() {
				// The watcher and production-like mode live in the
				// site's own FrankenPHP Caddyfile (frankenSiteConf).
				conf.Kind = "franken"
				conf.FrankenPort = frankenPorts[s.Name]
				break
			}
			version := a.SiteVersion(s)
			if version == "" {
				return fmt.Errorf("no PHP version set: run `mullion use <version>` first")
			}
			port, err := phpver.FcgiPort(version)
			if err != nil {
				return err
			}
			conf.Root = caddy.DocRoot(s.Path)
			conf.FcgiPort = port
			conf.Watch = a.watchCaddyConf(s)
			conf.Prod = a.prodCaddyConf(s)
			conf.FastCGIEnv = a.ProfilerFastCGIEnv(s, version)
		}
		confs = append(confs, conf)
	}
	// Production-like mode's OPcache setting must not leak to the other
	// sites the same php-fpm serves (see caddy.SiteConf.ValidateTimestamps).
	a.pinValidateTimestamps(confs)
	if a.mailSiteActive() {
		confs = append(confs, a.mailSiteConf())
	}
	// Windows' php-cgi loads the watcher through a scan dir while any
	// site watches (fcgi.SetWebWatch); Apply restarts workers to match.
	webWatch := false
	for _, c := range confs {
		webWatch = webWatch || c.Watch != nil
	}
	if err := fcgi.SetWebWatch(a.Paths, webWatch); err != nil {
		return err
	}
	content := caddy.Generate(confs, a.Paths.LogsDir())
	return writeFile(a.Paths.Caddyfile(), content)
}

// NodeVersionDirFor resolves which installed Node a site should run on:
// its pinned version, the project's .nvmrc, or the global default.
func (a *App) NodeVersionDirFor(s config.Site) (string, error) {
	arg := a.nodeArgFor(s)
	full, err := nodever.FindInstalled(a.Paths, arg)
	if err != nil {
		return "", err
	}
	return a.Paths.NodeVersionDir(full), nil
}

func (a *App) nodeArgFor(s config.Site) string {
	if s.Node != "" {
		return s.Node
	}
	// From the repository: a regular file, bounded.
	if data, err := readBoundedFile(filepath.Join(s.Path, ".nvmrc"), maxNvmrc); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			return v
		}
	}
	return a.State.Config.GlobalNode
}

// ensureNodeFor resolves a site's Node version directory, DOWNLOADING
// the version when the project needs one that isn't installed yet — a
// pinned site must never fail just because its Node wasn't fetched.
func (a *App) ensureNodeFor(s config.Site) (string, error) {
	if dir, err := a.NodeVersionDirFor(s); err == nil {
		return dir, nil
	}
	arg := a.nodeArgFor(s)
	rel, err := nodever.Resolve(context.Background(), arg)
	if err != nil {
		return "", err
	}
	fmt.Printf("%s needs Node %s — installing it...\n", s.Name, rel.Version)
	if _, err := nodever.Install(context.Background(), a.Paths, rel); err != nil {
		return "", err
	}
	if a.State.Config.GlobalNode == "" {
		_ = a.ActivateNode(rel.Version)
	}
	return a.NodeVersionDirFor(s)
}

// EnsureDevServers brings up the dev server of every linked node site
// and returns their ports. A site that fails to start is reported but
// does not block the others — its host serves a clear 503 instead.
func (a *App) EnsureDevServers() map[string]int {
	ports := map[string]int{}
	for _, s := range a.State.Sites {
		if s.Kind != "node" || s.Mode == "build" || s.DevPaused {
			continue
		}
		// `mullion up` is setting the site up (its setup commands change
		// the dependencies): only that up starts its dev server.
		if a.upBlocked(s.Name) {
			continue
		}
		if devserver.Running(a.Paths, s.Name) == 0 {
			a.progress("Starting " + s.Name + "'s dev server (a first start installs its dependencies)…")
		}
		nodeDir, err := a.ensureNodeFor(s)
		if err != nil {
			fmt.Printf("warning: %s: %v\n", s.Name, err)
			continue
		}
		port, err := devserver.Ensure(a.Paths, s, a.State.Host(s), nodeDir)
		if err != nil {
			fmt.Printf("warning: %s: %v\n", s.Name, err)
			continue
		}
		ports[s.Name] = port
	}
	return ports
}

// UseGlobalNode switches the node/current junction (and therefore the
// `node`/`npm` on PATH) to the given installed full version.
func (a *App) UseGlobalNode(fullVersion string) error {
	if err := junction.Set(a.Paths.CurrentNode(), a.Paths.NodeVersionDir(fullVersion)); err != nil {
		return err
	}
	a.State.Config.GlobalNode = fullVersion
	return nil
}

// ActivateNode makes a version the default: junction, saved state, the
// node/npm/npx shims, and the PATH block.
func (a *App) ActivateNode(fullVersion string) error {
	if err := a.UseGlobalNode(fullVersion); err != nil {
		return err
	}
	if err := a.State.Save(); err != nil {
		return err
	}
	if err := WriteNodeShims(a.Paths.BinDir()); err != nil {
		fmt.Println("note: could not write the node shims -", err)
	}
	return EnsureUserPath(a.Paths.BinDir(), a.Paths.CurrentPhp())
}

// ApplyDisabledForTests makes Apply only save the state. The test
// packages that reach Apply through the panel or the CLI set it in their
// TestMain: Apply edits the real hosts file (an administrator prompt) and
// the global Caddy whatever HOME says.
var ApplyDisabledForTests bool

// applyIfEnabled is Apply(), skipped in favor of a plain state save when
// skipApply is set (this package's own tests over a sandbox Paths.Home —
// see the field's doc comment). Every call site that reconciles the
// machine after a backup/restore/uninstall goes through this instead of
// Apply() directly, so a test never touches the real hosts file or the
// global Caddy admin API.
func (a *App) applyIfEnabled() error {
	if a.skipApply {
		return a.State.Save()
	}
	return a.Apply()
}

// Apply converges everything after a state change: config files, hosts
// entries, php-cgi processes, and Caddy — started if any site needs
// serving, merely reloaded otherwise.
func (a *App) Apply() error {
	if err := a.State.Save(); err != nil {
		return err
	}
	if ApplyDisabledForTests {
		return nil // a test: never the real hosts file, Caddy or servers
	}
	devPorts := a.EnsureDevServers()
	frankenPorts := a.EnsureFrankenServers()
	if err := a.WriteCaddyfile(devPorts, frankenPorts); err != nil {
		return err
	}
	// The remaining steps are independent: one failing (a declined
	// hosts-file prompt, a MySQL hiccup) must not leave Caddy serving a
	// STALE config — every step runs, the first error is reported.
	var firstErr error
	keep := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// The agent wakes node sites' dev servers and hosts the wildcard
	// DNS server.
	if a.needsAgent() {
		a.progress("Starting the Mullion agent…")
		keep(agent.Ensure(a.Paths))
	}
	a.progress(hostsProgressLine())
	keep(hosts.Sync(a.Hostnames()))
	a.progress("Starting PHP and the databases…")
	// "Catch PHP mail()" covers versions installed since it was turned
	// on; a worker whose php.ini changed is restarted by Ensure below.
	a.stopFcgiForIni()
	fcgi.RestartForWatch(a.Paths, a.NeededVersions())
	for _, v := range a.NeededVersions() {
		keep(fcgi.Ensure(a.Paths, v))
	}
	// Self-heal MySQL, Postgres and MongoDB too: any mullion command
	// brings a configured server back if it died — unless the user
	// stopped it on purpose (shouldSelfHeal), in which case an explicit
	// stop must stick until they start it again.
	if v := a.State.Config.MySQL; shouldSelfHeal(v, a.State.Config.MySQLStopped) {
		if err := mysql.EnsureInitialized(a.Paths, v); err != nil {
			keep(err)
		} else {
			keep(mysql.Start(a.Paths, v))
		}
	}
	if v := a.State.Config.Postgres; shouldSelfHeal(v, a.State.Config.PostgresStopped) {
		if err := postgres.EnsureInitialized(a.Paths, v); err != nil {
			keep(err)
		} else {
			keep(postgres.Start(a.Paths, v))
		}
	}
	if v := a.State.Config.Mongo; shouldSelfHeal(v, a.State.Config.MongoStopped) {
		if err := mongodb.EnsureInitialized(a.Paths, v); err != nil {
			keep(err)
		} else {
			keep(mongodb.Start(a.Paths, v))
		}
	}
	// SQL Server is started but not waited for: its container (or
	// Windows service) takes a while to accept logins, and nothing in
	// Apply needs it to.
	if shouldSelfHeal(a.State.Config.MSSQL, a.State.Config.MSSQLStopped) && !mssql.Running() {
		keep(mssql.Ensure(a.Paths))
	}
	a.healMail()
	a.healRedis()
	a.progress("Reloading Caddy…")
	if len(a.State.Sites) > 0 || a.mailSiteActive() {
		if err := caddy.EnsureInstalled(context.Background(), a.Paths); err != nil {
			keep(err)
		} else {
			keep(caddy.Start(a.Paths))
		}
	} else {
		keep(caddy.Reload(a.Paths))
	}
	return firstErr
}

// hostsProgressLine is Apply's status line for the hosts-file step: when
// a site was added or removed the write needs administrator rights, and
// the prompt for them can open where the user doesn't look — Windows
// shows a UAC request from a background process as a flashing taskbar
// button, and the macOS dialog can land behind the panel window.
func hostsProgressLine() string {
	if runtime.GOOS == "windows" {
		return "Updating the hosts file — if a UAC prompt is flashing in the taskbar, accept it…"
	}
	return "Updating the hosts file — if an administrator prompt opened (maybe behind this window), approve it…"
}

// SwitchDatabase installs (if needed) and activates a database version —
// MySQL or MariaDB — optionally migrating the current user databases
// into it via dump/restore (the on-disk format is not portable across
// versions or flavors). Returns the backup directory when a migration
// dump was taken ("" otherwise).
func SwitchDatabase(ctx context.Context, a *App, version string, migrate bool) (string, error) {
	if err := mysql.Install(ctx, a.Paths, version); err != nil {
		return "", err
	}
	// The download took minutes: read what others saved meanwhile (the
	// caller's state must be saved already).
	if err := a.reloadState(); err != nil {
		return "", err
	}

	prev := a.State.Config.MySQL
	switching := prev != "" && prev != version
	backupDir, dumpFile := "", ""

	if switching && migrate && mysql.DataInitialized(a.Paths) {
		if !mysql.Running() {
			fmt.Printf("Starting %s to export your databases...\n", mysql.Label(prev))
			if err := mysql.Start(a.Paths, prev); err != nil {
				return "", fmt.Errorf("the old server (%s) could not start to export databases: %w", mysql.Label(prev), err)
			}
		}
		dbs, err := mysql.UserDatabases(a.Paths, prev)
		if err != nil {
			return "", err
		}
		if len(dbs) > 0 {
			backupDir = filepath.Join(a.Paths.BackupsDir(),
				time.Now().Format("2006-01-02_150405")+"-migrate-"+prev)
			fmt.Printf("Exporting %d database(s) to %s\n", len(dbs), backupDir)
			if err := mysql.BackupTo(a.Paths, prev, dbs, backupDir); err != nil {
				return "", err
			}
			dumpFile = filepath.Join(backupDir, "all-databases.sql")
		}
	}

	if switching && mysql.Running() {
		fmt.Printf("Stopping %s...\n", mysql.Label(prev))
		if err := mysql.Stop(a.Paths, prev); err != nil {
			return backupDir, err
		}
	}
	if switching && mysql.DataInitialized(a.Paths) {
		backup := a.Paths.MysqlDataDir() + "-" + prev + "-backup"
		os.RemoveAll(backup)
		// mysqld can hold its files for a moment even after the port
		// closes — retry instead of failing the whole switch.
		var renameErr error
		for i := 0; i < 20; i++ {
			if renameErr = os.Rename(a.Paths.MysqlDataDir(), backup); renameErr == nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if renameErr != nil {
			return backupDir, fmt.Errorf("moving old data directory aside: %w", renameErr)
		}
		fmt.Println("Old data directory kept at", backup)
	}

	// The export and the stop can take minutes too.
	if err := a.reloadState(); err != nil {
		return backupDir, err
	}
	a.State.Config.MySQL = version
	if err := a.State.Save(); err != nil {
		return backupDir, err
	}
	if err := mysql.EnsureInitialized(a.Paths, version); err != nil {
		return backupDir, err
	}
	if err := mysql.Start(a.Paths, version); err != nil {
		return backupDir, err
	}

	if dumpFile != "" {
		fmt.Printf("Restoring your databases into %s...\n", mysql.Label(version))
		if err := mysql.RestoreFile(a.Paths, version, dumpFile); err != nil {
			return backupDir, fmt.Errorf("%w\nThe dump is kept at %s — import it with: mullion mysql restore \"%s\"", err, backupDir, backupDir)
		}
		fmt.Println("Databases migrated. Backup kept at", backupDir)
	}
	return backupDir, nil
}

// RestartPhp bounces one version's php-cgi worker so php.ini changes
// (like toggled extensions) take effect immediately.
func (a *App) RestartPhp(version string) error {
	if err := fcgi.StopVersion(a.Paths, version); err != nil {
		return err
	}
	for _, v := range a.NeededVersions() {
		if v == version {
			return fcgi.Ensure(a.Paths, v)
		}
	}
	return nil
}

// UseGlobal switches the `current` junction (and therefore the `php` on
// PATH) to the given installed full version.
func (a *App) UseGlobal(fullVersion string) error {
	if err := junction.Set(a.Paths.CurrentPhp(), a.Paths.PhpVersionDir(fullVersion)); err != nil {
		return err
	}
	a.State.Config.GlobalPHP = fullVersion
	return nil
}

// ActiveVersion reads which version the junction points at ("" if none).
func (a *App) ActiveVersion() string {
	return a.State.Config.GlobalPHP
}

// DetectProjectKind classifies a project directory: PHP wins when there
// is any index.php/artisan/composer.json (mixed Laravel+Vite projects
// are served as PHP — Vite runs alongside); otherwise a package.json
// means a frontend project served by a managed dev server.
func DetectProjectKind(dir string) string {
	for _, marker := range []string{
		"index.php",
		filepath.Join("public", "index.php"),
		"artisan",
		"composer.json",
	} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return "php"
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "package.json")); err == nil {
		return "node"
	}
	return "php"
}

// ResolveBuildDir picks the production build directory to serve for a
// --build (static) site.
func ResolveBuildDir(dir, override string) (string, error) {
	if override != "" {
		if _, err := os.Stat(filepath.Join(dir, override, "index.html")); err != nil {
			return "", fmt.Errorf("%s has no index.html — build the project first, or pass the right --dir", filepath.Join(dir, override))
		}
		return override, nil
	}
	for _, c := range []string{"dist", "build", "out", filepath.Join(".output", "public")} {
		if _, err := os.Stat(filepath.Join(dir, c, "index.html")); err == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("no build output found (looked for dist/, build/, out/, .output/public) — run your build first, or pass --dir <folder>")
}

// usesVite reports whether a project runs on Vite (directly or through
// a Vite-based framework — node_modules/vite covers both).
// needsHostRewrite reports dev servers that reject a Host they don't
// know: Vite, and webpack-dev-server (Vue CLI / Vue 2, Create React App,
// Angular, plain webpack) — whose "Invalid Host header" check ignores
// every env var on Vue CLI. Both always accept localhost, so the proxy
// sends that instead.
func needsHostRewrite(dir string) bool {
	if usesVite(dir) {
		return true
	}
	for _, m := range []string{"webpack-dev-server", filepath.Join("@vue", "cli-service"), "react-scripts", filepath.Join("@angular-devkit", "build-angular")} {
		if _, err := os.Stat(filepath.Join(dir, "node_modules", m)); err == nil {
			return true
		}
	}
	return false
}

func usesVite(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "vite")); err == nil {
		return true
	}
	for _, c := range []string{"vite.config.js", "vite.config.ts", "vite.config.mjs", "vite.config.mts"} {
		if _, err := os.Stat(filepath.Join(dir, c)); err == nil {
			return true
		}
	}
	return false
}

// EnsureBuildOutput returns the directory holding the project's
// production build, RUNNING the build first (with the right Node) when
// none exists yet — switching a domain to build mode should never ask
// the user to go build things by hand.
func (a *App) EnsureBuildOutput(path, override string) (string, error) {
	if dir, err := ResolveBuildDir(path, override); err == nil {
		return dir, nil
	}
	nodeDir, err := a.NodeVersionDirFor(config.Site{Path: path})
	if err != nil {
		return "", err
	}
	if err := devserver.RunBuild(a.Paths, path, nodeDir); err != nil {
		return "", err
	}
	return ResolveBuildDir(path, override)
}
