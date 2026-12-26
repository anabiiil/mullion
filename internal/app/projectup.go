package app

// `mullion up`: applying a project's mullion.yml to this machine.
//
// The file comes from a cloned repository, so it is untrusted input.
// PlanUp only reads (the machine's state, the project's files, and the
// engines' database lists when they run): it starts nothing and touches
// no network, so the panel can call it whenever the card is shown.
// RunUp applies exactly the plan the user saw — the file captured with
// it, not a re-read one — in the spec's order: runtimes, the site,
// database, services, .env, setup commands, then the server and the
// workers, so nothing that needs vendor/ or node_modules/ starts before
// the setup commands have made them.
//
// Installs and setup commands take minutes while the panel, the agent
// and other commands save the state, so RunUp reloads the state from
// disk after each slow step and changes only its own fields.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"pm/internal/adminer"
	"pm/internal/caddy"
	"pm/internal/config"
	"pm/internal/devserver"
	"pm/internal/frankenphp"
	"pm/internal/mailpit"
	"pm/internal/mongodb"
	"pm/internal/mssql"
	"pm/internal/mysql"
	"pm/internal/nodever"
	"pm/internal/phpver"
	"pm/internal/postgres"
	"pm/internal/projectfile"
	"pm/internal/redis"
	"pm/internal/redisadmin"
	"pm/internal/workers"
)

// UpOptions tunes PlanUp.
type UpOptions struct {
	// Name is the site name to link a folder under that isn't linked yet
	// ("" = the file's name, else the folder's).
	Name string
	// SkipSetup leaves the setup commands out; ForceSetup runs them even
	// when this list ran already.
	SkipSetup, ForceSetup bool
	// Site plans for this linked site (the panel's card), which must be
	// linked to the folder; "" finds the folder's site.
	Site string
}

// UpStep is one change the plan makes, in order.
type UpStep struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
}

// UpCommand is one command from the file the plan would run or hand to
// the worker supervisor: shown in full before the question.
type UpCommand struct {
	Kind      string `json:"kind"`           // "setup", "worker" or "dev" (what the dev server runs)
	Name      string `json:"name,omitempty"` // a worker's name; for "dev", what runs the command
	Command   string `json:"command"`
	AutoStart bool   `json:"autoStart,omitempty"`
}

// UpPlan is what `mullion up` would do. Steps and Commands are empty when
// the machine already matches the file; Notes explain what is kept as it
// is. Hash covers the file's bytes and the whole plan: the panel's Apply
// sends it back, and a plan that changed meanwhile is shown again instead
// of being run.
type UpPlan struct {
	Site     string      `json:"site"`
	Dir      string      `json:"dir"`
	File     string      `json:"file"`
	Steps    []UpStep    `json:"steps"`
	Commands []UpCommand `json:"commands"`
	Notes    []string    `json:"notes"`
	Hash     string      `json:"hash"`

	f    *projectfile.File
	work upWork
	opt  UpOptions
}

// PlanChangedError is RunUp's refusal when the plan made again under the
// "up running" record differs from the one shown: Plan is the new one, to
// show and approve.
type PlanChangedError struct{ Plan *UpPlan }

func (e *PlanChangedError) Error() string {
	return "the plan changed since it was shown (the file or this machine changed) — review the new plan"
}

// PrepareLinkedSite makes a Node site linked from a folder with a
// mullion.yml wait for `mullion up`: its dev server stays paused (no
// dependency install starts under up's setup commands), and the mark
// says Mullion paused it, so up starts it after setup; a visit wakes it
// like any sleeping site.
func PrepareLinkedSite(s *config.Site) {
	if s.Kind == "node" && HasProjectFile(s.Path) {
		s.DevPaused = true
		s.UpMark = &config.UpMark{PausedDev: true}
	}
}

// Empty reports whether there is nothing to do.
func (p *UpPlan) Empty() bool { return len(p.Steps) == 0 && len(p.Commands) == 0 }

// upWork is what RunUp does, decided by PlanUp.
type upWork struct {
	newSite  bool
	kind     string
	buildDir string // "" = leave it

	installPHP      string // a selector to install ("" = none)
	pinPHP          string // a selector to pin the site to ("" = leave it)
	installNode     string // a selector, or "lts" when none is installed
	pinNode         string
	installComposer bool

	secure  *bool
	aliases []string // nil = leave them

	db *upDB

	services []upServiceWork

	env     bool     // create .env from .env.example
	envKeys []string // the keys it sets (for the step's detail)

	setup    bool
	pauseDev bool // a running node site's dev server is paused for setup
	finish   bool // the last up stopped before the end: Apply again

	server         string // "", "fpm", "frankenphp", "octane" or "default"
	octaneWorkers  int
	octaneWatch    bool
	startDevServer bool

	addWorkers    []projectfile.Worker
	updateWorkers []upWorkerChange
	removeWorkers []string // ids
}

type upDB struct {
	engine           string
	name             string
	install, start   bool
	create           bool
	installVersion   string
	keepInstalledMsg string
}

type upServiceWork struct {
	name           string
	install, start bool
}

type upWorkerChange struct {
	id string
	w  projectfile.Worker
}

// Seams: the slow or machine-changing steps, replaced by tests.
var (
	nodeResolve     = nodever.Resolve
	nodeInstall     = nodever.Install
	composerInstall = func(ctx context.Context, a *App) error {
		_, err := a.InstallComposer(ctx, "")
		return err
	}
	// upApply converges the machine (hosts, Caddy, servers).
	upApply = func(a *App) error { return a.applyIfEnabled() }
	// upTrustCA puts Caddy's local CA in the trust store after HTTPS was
	// turned on, as `mullion secure` does.
	upTrustCA = func(a *App) error { return caddy.TrustCA(a.Paths) }
	// upRunCommand runs one setup command in the project with the site's
	// environment, streaming its output; it returns the exit code.
	// There is no time limit (an import may take an hour): Ctrl+C and the
	// panel's Stop cancel ctx, which kills the command and its children.
	upRunCommand = func(ctx context.Context, a *App, site, command string, out io.Writer) (int, error) {
		cmd, err := a.ProjectCommandCmd(site, command, false)
		if err != nil {
			return -1, err
		}
		return runProjectCmdFor(ctx, cmd, command, func(p []byte) { out.Write(p) }, 0)
	}
	// upServer puts the site on its server: "fpm", "frankenphp",
	// "octane" (with workers and watch) or "default".
	upServer = func(ctx context.Context, a *App, name, server string, workers int, watch bool, progress func(string)) error {
		switch server {
		case "octane":
			return a.EnableOctane(ctx, name, workers, watch, progress)
		case "default":
			if note := a.ApplyDefaultServer(ctx, name, progress); note != "" {
				progress("Note: " + note)
			}
			return upApply(a)
		}
		return a.SetSiteServer(ctx, name, server, "", false, progress)
	}
	// upStartWorker starts a worker the file added with autostart.
	upStartWorker = workers.Start
	// upActivateNode makes the first Node the default (junction, shims
	// and the PATH block in the user's shell profile).
	upActivateNode = func(a *App, version string) error { return a.ActivateNode(version) }
	// upStopDev stops a site's dev server (paused for the setup commands).
	upStopDev = devserver.Stop
	// upServerUp checks that the site's own server (dev selects the dev
	// server) is running after up started it: Apply only warns.
	upServerUp = serverUp
	// upWorkerUp reports whether a worker runs.
	upWorkerUp = func(a *App, s config.Site, w config.Worker) bool { return workers.Running(a.Paths, s.Name, w.ID) }
	// upForeignMySQL names another MySQL server holding Mullion's port
	// ("" when the port is free or Mullion's own server holds it).
	upForeignMySQL = ForeignMySQL
)

// serverUp is upServerUp: the site's FrankenPHP or dev server is running,
// else an error with the last lines of its log.
func serverUp(a *App, s config.Site, dev bool) error {
	if dev {
		if devserver.Running(a.Paths, s.Name) > 0 {
			return nil
		}
		return fmt.Errorf("%s's dev server did not start — last log lines:\n%s", s.Name, devserver.LogTail(a.Paths, s.Name))
	}
	if frankenphp.Running(a.Paths, s.Name) {
		return nil
	}
	return fmt.Errorf("%s's FrankenPHP server did not start — last log lines:\n%s", s.Name, fileTail(frankenphp.LogPath(a.Paths, s.Name), 20))
}

// fileTail is the last n lines of a log (at most 64 KB are read).
func fileTail(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return "(no log)"
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 64<<10 {
		f.Seek(st.Size()-64<<10, io.SeekStart)
	}
	data, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// beforeSetupKey carries WithBeforeSetup's callback.
type beforeSetupKey struct{}

// WithBeforeSetup returns a context whose RunUp calls fn once, right
// before the first setup command (after every install): the panel lets
// other installs run from there on.
func WithBeforeSetup(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, beforeSetupKey{}, fn)
}

// BeforeSetup calls the context's WithBeforeSetup callback, if any.
func BeforeSetup(ctx context.Context) {
	if fn, ok := ctx.Value(beforeSetupKey{}).(func()); ok && fn != nil {
		fn()
	}
}

// upEngine is one database engine as `up` needs it.
type upEngine struct {
	label     string
	installed func(a *App) string
	running   func() bool
	databases func(a *App) ([]string, error)
	install   func(ctx context.Context, a *App, version string, progress func(string)) error
	start     func(a *App) error
	create    func(a *App, name string) error
	env       func(a *App, name string) [][2]string
	system    []string // names never used for a project
	// foreign names another server holding the engine's port ("" = none).
	foreign func(a *App) string
}

// upEngines are the engines by their mullion.yml name.
var upEngines = map[string]*upEngine{
	"mysql": {
		label:     "MySQL",
		installed: func(a *App) string { return a.State.Config.MySQL },
		running:   mysql.Running,
		databases: func(a *App) ([]string, error) { return mysql.UserDatabases(a.Paths, a.State.Config.MySQL) },
		install: func(ctx context.Context, a *App, version string, progress func(string)) error {
			v, err := mysql.ResolveVersionArg(ctx, version)
			if err != nil {
				return err
			}
			_, err = SwitchDatabase(ctx, a, v, false)
			return err
		},
		start: func(a *App) error {
			if err := mysql.EnsureInitialized(a.Paths, a.State.Config.MySQL); err != nil {
				return err
			}
			return a.StartMySQL()
		},
		create: func(a *App, name string) error { return mysql.CreateDatabase(a.Paths, a.State.Config.MySQL, name) },
		env: func(a *App, name string) [][2]string {
			return dbEnv("mysql", mysql.Port, name, "root", a.State.Config.MySQLPassword)
		},
		system:  []string{"mysql", "information_schema", "performance_schema", "sys"},
		foreign: func(a *App) string { return upForeignMySQL(a) },
	},
	"postgres": {
		label:     "PostgreSQL",
		installed: func(a *App) string { return a.State.Config.Postgres },
		running:   postgres.Running,
		databases: func(a *App) ([]string, error) { return postgres.UserDatabases(a.Paths, a.State.Config.Postgres) },
		install: func(ctx context.Context, a *App, version string, progress func(string)) error {
			_, err := a.InstallPostgres(ctx, version)
			return err
		},
		start:  func(a *App) error { return a.StartPostgres() },
		create: func(a *App, name string) error { return a.CreatePostgresDB(name) },
		env: func(a *App, name string) [][2]string {
			return dbEnv("pgsql", postgres.Port, name, postgres.Superuser, a.State.Config.PostgresPassword)
		},
		system: []string{"postgres", "template0", "template1"},
	},
	"mongodb": {
		label:     "MongoDB",
		installed: func(a *App) string { return a.State.Config.Mongo },
		running:   mongodb.Running,
		databases: func(a *App) ([]string, error) { return mongodb.UserDatabases(a.Paths) },
		install: func(ctx context.Context, a *App, version string, progress func(string)) error {
			_, err := a.InstallMongo(ctx, version)
			return err
		},
		start:  func(a *App) error { return a.StartMongo() },
		create: func(a *App, name string) error { return a.CreateMongoDB(name) },
		env: func(a *App, name string) [][2]string {
			return [][2]string{{"DB_CONNECTION", "mongodb"}, {"DB_HOST", "127.0.0.1"},
				{"DB_PORT", strconv.Itoa(mongodb.Port)}, {"DB_DATABASE", name}}
		},
		system: []string{"admin", "local", "config"},
	},
	"sqlserver": {
		label:     "SQL Server",
		installed: func(a *App) string { return a.State.Config.MSSQL },
		running:   mssql.Running,
		databases: func(a *App) ([]string, error) { return mssql.UserDatabases(a.Paths) },
		install: func(ctx context.Context, a *App, version string, progress func(string)) error {
			_, err := a.InstallMSSQL(ctx, progress)
			return err
		},
		start: func(a *App) error { return a.StartMSSQL() },
		create: func(a *App, name string) error {
			// CREATE DATABASE fails on an existing one: that is success.
			if dbs, err := mssql.UserDatabases(a.Paths); err == nil && containsFold(dbs, name) {
				return nil
			}
			err := mssql.CreateDatabase(a.Paths, name)
			if err != nil && strings.Contains(strings.ToLower(err.Error()), "already exists") {
				return nil
			}
			return err
		},
		env: func(a *App, name string) [][2]string {
			return dbEnv("sqlsrv", mssql.Port, name, "sa", a.State.Config.MSSQLPassword)
		},
		system: []string{"master", "model", "msdb", "tempdb"},
	},
}

func dbEnv(conn string, port int, name, user, password string) [][2]string {
	return [][2]string{{"DB_CONNECTION", conn}, {"DB_HOST", "127.0.0.1"}, {"DB_PORT", strconv.Itoa(port)},
		{"DB_DATABASE", name}, {"DB_USERNAME", user}, {"DB_PASSWORD", password}}
}

// upService is Redis or Mail as `up` needs it.
type upService struct {
	label     string
	installed func(a *App) string
	running   func() bool
	install   func(ctx context.Context, a *App, progress func(string)) error
	start     func(a *App) error
	env       func(a *App) [][2]string
}

var upServices = map[string]*upService{
	"redis": {
		label:     "Redis",
		installed: func(a *App) string { return a.State.Config.Redis },
		running:   redis.Running,
		install: func(ctx context.Context, a *App, progress func(string)) error {
			_, err := a.InstallRedis(ctx, redis.Progress(progress))
			return err
		},
		start: func(a *App) error { return a.StartRedis() },
		env: func(a *App) [][2]string {
			pw := redis.Password
			if pw == "" {
				pw = "null"
			}
			return [][2]string{{"REDIS_HOST", "127.0.0.1"}, {"REDIS_PORT", strconv.Itoa(redis.Port)}, {"REDIS_PASSWORD", pw}}
		},
	},
	"mail": {
		label:     "Mail",
		installed: func(a *App) string { return a.State.Config.Mailpit },
		running:   mailpit.Running,
		install: func(ctx context.Context, a *App, progress func(string)) error {
			_, err := a.InstallMail(ctx, nil)
			return err
		},
		start: func(a *App) error { return a.StartMail() },
		env: func(a *App) [][2]string {
			return [][2]string{{"MAIL_MAILER", "smtp"}, {"MAIL_HOST", "127.0.0.1"}, {"MAIL_PORT", strconv.Itoa(mailpit.SMTPPort)}}
		},
	},
}

// mullionSiteNames are the names of Mullion's own sites (the Mail inbox
// and the admin tools): a project file can't link a project under one.
var mullionSiteNames = []string{mailpit.SiteName, redisadmin.SiteName, adminer.SiteName, mongoExpressSite, phpMyAdminSite, "pgadmin"}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// FindProjectDir walks up from dir to the nearest folder holding a
// mullion.yml or mullion.yaml (projectfile.ErrNotFound when none does).
func FindProjectDir(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		_, err := projectfile.Find(dir)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, projectfile.ErrNotFound) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", projectfile.ErrNotFound
		}
		dir = parent
	}
}

// ProjectFileServer is the server the folder's mullion.yml names ("" when
// it names none, or there is no valid file). Reading it runs nothing.
func ProjectFileServer(dir string) string {
	f, _, err := projectfile.Load(dir)
	if err != nil {
		return ""
	}
	return f.Server
}

// HasProjectFile reports whether the folder has a mullion.yml (valid or
// not), for the link's offer to apply it.
func HasProjectFile(dir string) bool {
	_, err := projectfile.Find(dir)
	return !errors.Is(err, projectfile.ErrNotFound)
}

// ProjectFileSite names the linked site the folder's mullion.yml
// describes ("" when the file can't be read or no site matches): the
// card of another site on the same folder (a --build twin) points at it.
func (a *App) ProjectFileSite(dir string) string {
	dir = filepath.Clean(dir)
	f, _, err := projectfile.Load(dir)
	if err != nil {
		return ""
	}
	want := f.Name
	if want == "" {
		want = config.Slugify(filepath.Base(dir))
	}
	if s := a.upSiteFor(dir, want, f.Type); s != nil {
		return s.Name
	}
	return ""
}

// upSiteFor is the site linked to dir, if any: by path, preferring the
// one named want, then one of the file's kind, then any but a --build
// twin (which shares the folder).
func (a *App) upSiteFor(dir, want, kind string) *config.Site {
	var hits []*config.Site
	for i := range a.State.Sites {
		if strings.EqualFold(filepath.Clean(a.State.Sites[i].Path), dir) {
			hits = append(hits, &a.State.Sites[i])
		}
	}
	if len(hits) == 0 {
		return nil
	}
	for _, s := range hits {
		if strings.EqualFold(s.Name, want) {
			return s
		}
	}
	for _, s := range hits {
		if kind != "" && siteKindOf(*s) == kind {
			return s
		}
	}
	for _, s := range hits {
		if s.Kind != "static" {
			return s
		}
	}
	return hits[0]
}

// workerKind guesses a file worker's kind from its command.
func workerKind(command string) string {
	c := strings.ToLower(command)
	switch {
	case strings.Contains(c, "queue:work"), strings.Contains(c, "queue:listen"), strings.Contains(c, "horizon"):
		return "queue"
	case strings.Contains(c, "schedule:work"):
		return "scheduler"
	}
	return "custom"
}

// versionCovers reports whether an installed version (8.4.3,
// mariadb-11.4.2, 17.6) is what a file's version (8.4, 17) asks for.
func versionCovers(want, installed string) bool {
	want = strings.ToLower(strings.TrimSpace(want))
	installed = strings.ToLower(strings.TrimSpace(installed))
	if strings.HasPrefix(want, "mariadb-") != strings.HasPrefix(installed, "mariadb-") {
		return false
	}
	want = strings.TrimPrefix(want, "mariadb-")
	installed = strings.TrimPrefix(installed, "mariadb-")
	return installed == want || strings.HasPrefix(installed, want+".")
}

// printable quotes text read from the project (an existing .env) for the
// terminal and the panel: control and invisible characters are escaped
// and it is cut to 80 characters.
func printable(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == 80 {
			b.WriteString("…")
			break
		}
		n++
		switch {
		case r == utf8.RuneError, unicode.IsControl(r), unicode.Is(unicode.Cf, r),
			unicode.IsSpace(r) && r != ' ', r == '"' || r == '\\':
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	return `"` + b.String() + `"`
}

// laravelProject reports whether dir holds a Laravel app.
func laravelProject(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "artisan"))
	return err == nil
}

// octaneRequired reports whether the project's composer.lock or
// composer.json has laravel/octane (the lock gets it from the json once
// the setup's composer install ran).
func octaneRequired(dir string) bool {
	if octaneInstalled(dir) {
		return true
	}
	data, err := readProjectText(dir, "composer.json", maxProjectText)
	if err != nil {
		return false
	}
	var m struct {
		Require    map[string]string `json:"require"`
		RequireDev map[string]string `json:"require-dev"`
	}
	if json.Unmarshal(data, &m) != nil {
		return false
	}
	_, a := m.Require["laravel/octane"]
	_, b := m.RequireDev["laravel/octane"]
	return a || b
}

// checkBuildDir refuses a build folder whose existing part resolves
// outside the project (a link out), whatever the file's text says.
func checkBuildDir(dir, rel string) error {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	p := filepath.Join(dir, filepath.FromSlash(rel))
	// The longest part that exists decides where it really points.
	for {
		if _, err := os.Lstat(p); err == nil {
			break
		}
		parent := filepath.Dir(p)
		if parent == p || len(parent) < len(dir) {
			return nil
		}
		p = parent
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return fmt.Errorf("build_dir %q can't be resolved: it is a broken link", rel)
	}
	if !insideDir(real, root) {
		return fmt.Errorf("build_dir %q leads outside the project (a link to another place)", rel)
	}
	return nil
}

// upEnvWant is the .env values `up` sets for this machine, in order.
func (a *App) upEnvWant(f *projectfile.File, siteName string, secure bool) [][2]string {
	scheme := "http"
	if secure {
		scheme = "https"
	}
	want := [][2]string{{"APP_URL", scheme + "://" + siteName + "." + a.State.Config.TLD}}
	if db := f.Database; db != nil {
		if e := upEngines[db.Engine]; e != nil {
			want = append(want, e.env(a, upDBName(f, siteName))...)
		}
	}
	for _, s := range f.Services {
		if svc := upServices[s]; svc != nil {
			want = append(want, svc.env(a)...)
		}
	}
	return want
}

// upDBName is the database the project uses: the file's name, else the
// site's with dashes as underscores (valid on every engine).
func upDBName(f *projectfile.File, siteName string) string {
	if f.Database != nil && f.Database.Name != "" {
		return f.Database.Name
	}
	return strings.ReplaceAll(siteName, "-", "_")
}

func isSecretKey(k string) bool {
	k = strings.ToUpper(k)
	return strings.Contains(k, "PASSWORD") || strings.Contains(k, "SECRET") || strings.Contains(k, "KEY") || strings.Contains(k, "TOKEN")
}

// PlanUp works out what `mullion up` would change to make this machine
// match the project file in dir. It only reads.
func (a *App) PlanUp(dir string, opt UpOptions) (*UpPlan, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	dir = filepath.Clean(dir)
	path, err := projectfile.Find(dir)
	if err != nil {
		return nil, err
	}
	f, raw, err := projectfile.Load(dir)
	if err != nil {
		return nil, err
	}
	p := &UpPlan{Dir: dir, File: filepath.Base(path), f: f, opt: opt, Steps: []UpStep{}, Commands: []UpCommand{}, Notes: []string{}}
	w := &p.work
	step := func(id, title, detail string) {
		p.Steps = append(p.Steps, UpStep{ID: id, Title: title, Detail: detail})
	}
	note := func(format string, args ...any) { p.Notes = append(p.Notes, fmt.Sprintf(format, args...)) }

	// ── the site ────────────────────────────────────────────────
	want, wantFrom := "", "the file says"
	switch {
	case opt.Name != "":
		wantFrom = "--name says"
		want = config.Slugify(opt.Name)
		if !config.ValidDNSLabel(want) {
			return nil, fmt.Errorf("%q can't be a site name (letters, digits and dashes)", opt.Name)
		}
	case f.Name != "":
		want = f.Name
	default:
		want = config.Slugify(filepath.Base(dir))
		if !config.ValidDNSLabel(want) {
			return nil, errors.New("the folder's name can't be a site name: set name in the file or pass --name")
		}
	}
	var site *config.Site
	if opt.Site != "" {
		// The panel's card: this site, which must be the folder's.
		site = a.State.FindSite(opt.Site)
		if site == nil || !strings.EqualFold(filepath.Clean(site.Path), dir) {
			return nil, fmt.Errorf("%s is not linked to %s", opt.Site, dir)
		}
	} else {
		site = a.upSiteFor(dir, want, f.Type)
	}
	if site != nil {
		p.Site = site.Name
		w.kind = siteKindOf(*site)
		if site.Name != want && opt.Site == "" {
			note("This folder is linked as %s already; it keeps that name (%s %s).", site.Name, wantFrom, want)
		}
		if f.Type != "" && f.Type != w.kind {
			note("%s stays a %s site (the file says %s); unlink and run up again to change it.", site.Name, w.kind, f.Type)
		}
	} else {
		if other := a.State.FindSite(want); other != nil {
			return nil, fmt.Errorf("the name %s belongs to another folder (%s) — choose another name with --name", want, other.Path)
		}
		if containsFold(mullionSiteNames, want) {
			return nil, fmt.Errorf("%s.%s is one of Mullion's own sites — choose another name with --name", want, a.State.Config.TLD)
		}
		p.Site, w.newSite = want, true
		w.kind = f.Type
		if w.kind == "" {
			w.kind = DetectProjectKind(dir)
		}
	}
	cur := config.Site{Name: p.Site, Path: dir, Kind: w.kind}
	if site != nil {
		cur = *site
	}
	// A site the last up changed but did not finish carries its mark,
	// which says what that up did: only that is acted on again.
	mark := cur.UpMark
	created := w.newSite || mark != nil && mark.Created

	// Build folder: inside the project, whatever links it goes through.
	if f.BuildDir != "" {
		if err := checkBuildDir(dir, f.BuildDir); err != nil {
			return nil, err
		}
		if w.kind == "static" || w.kind == "node" {
			if filepath.ToSlash(cur.BuildDir) != f.BuildDir {
				w.buildDir = filepath.FromSlash(f.BuildDir)
			}
		} else {
			note("build_dir is only used by static and Node sites; %s is a PHP site.", p.Site)
		}
	}
	if w.newSite && w.kind == "static" && f.BuildDir == "" {
		bd, err := ResolveBuildDir(dir, "")
		if err != nil {
			return nil, fmt.Errorf("a static site needs its build folder: set build_dir in the file (%v)", err)
		}
		w.buildDir = bd
	}

	// Whether the setup commands will run decides the tools they need.
	approved := site != nil && len(f.Setup) > 0 && site.SetupHash == f.CommandsHash()
	setupRuns := len(f.Setup) > 0 && !opt.SkipSetup && (!approved || opt.ForceSetup)

	// ── runtimes ────────────────────────────────────────────────
	siteDetail := []string{}
	if f.PHP != "" {
		sel, err := phpver.ParseSelector(f.PHP)
		if err != nil {
			return nil, err
		}
		installed, ierr := phpver.FindInstalled(a.Paths, sel)
		if ierr != nil {
			w.installPHP = f.PHP
			detail := ""
			if a.State.Config.GlobalPHP == "" {
				detail = "it becomes the default PHP (the first one installed)"
			}
			step("php", "Install PHP "+f.PHP, detail)
		}
		if v := a.SiteVersion(cur); v == "" || !sel.Matches(v) {
			w.pinPHP = f.PHP
			label := f.PHP
			if ierr == nil {
				label = installed
			}
			if v != "" {
				label = v + " → " + label
			}
			siteDetail = append(siteDetail, "PHP "+label)
		}
	} else if w.kind == "php" && a.SiteVersion(cur) == "" {
		return nil, errors.New("no PHP is installed yet: run `mullion setup` first, or name a php version in the file")
	}
	nodeVersions, _ := nodever.Installed(a.Paths)
	if f.Node != "" {
		if _, err := nodever.ParseSelector(f.Node); err != nil {
			return nil, err
		}
		installed, ierr := nodever.FindInstalled(a.Paths, f.Node)
		if ierr != nil {
			w.installNode = f.Node
			step("node", "Install Node "+f.Node, nodeDefaultNote(a, len(nodeVersions) == 0))
		}
		sel, _ := nodever.ParseSelector(f.Node)
		curNode, cerr := nodever.FindInstalled(a.Paths, a.nodeArgFor(cur))
		if cerr != nil || !sel.Matches(curNode) {
			w.pinNode = f.Node
			label := f.Node
			if ierr == nil {
				label = installed
			}
			if cerr == nil {
				label = curNode + " → " + label
			}
			siteDetail = append(siteDetail, "Node "+label)
		}
	} else if len(nodeVersions) == 0 && (w.kind == "node" || setupRuns && fileExists(filepath.Join(dir, "package.json"))) {
		w.installNode = "lts"
		d := "the project has a package.json and no Node is installed"
		if n := nodeDefaultNote(a, true); n != "" {
			d += "; " + n
		}
		step("node", "Install Node (the LTS release)", d)
	}
	if setupRuns && !fileExists(composerShimPath(a.Paths)) && setupUses(f.Setup, "composer") {
		w.installComposer = true
		step("composer", "Install Composer", "the setup commands use it")
	}

	// ── link or update ─────────────────────────────────────────
	if f.HTTPS != nil && *f.HTTPS != cur.Secure {
		w.secure = f.HTTPS
		if *f.HTTPS {
			siteDetail = append(siteDetail, "HTTPS on")
		} else {
			siteDetail = append(siteDetail, "HTTPS off")
		}
	}
	if f.Domains != nil {
		norm, err := normalizeAliases(f.Domains, a.State.Host(cur))
		if err != nil {
			return nil, err
		}
		have := append([]string(nil), cur.Aliases...)
		sort.Strings(have)
		if strings.Join(norm, ",") != strings.Join(have, ",") {
			w.aliases = norm
			d := "domains: " + strings.Join(norm, ", ")
			if len(norm) == 0 {
				d = "domains: none"
			}
			var gone []string
			for _, h := range have {
				if !containsFold(norm, h) {
					gone = append(gone, h)
				}
			}
			if len(gone) > 0 {
				d += " (removes " + strings.Join(gone, ", ") + ")"
			}
			siteDetail = append(siteDetail, d)
		}
		if containsFold(norm, "*") && !a.State.Config.WildcardDNS {
			note("The * domain needs wildcard DNS to resolve: turn it on with `mullion dns on`.")
		}
	}
	if w.buildDir != "" && !w.newSite {
		siteDetail = append(siteDetail, "build folder "+filepath.ToSlash(w.buildDir))
	}
	if !w.newSite && (w.secure != nil || w.buildDir != "") && a.siteShared(p.Site) {
		siteDetail = append(siteDetail, "ends its public link (the share)")
	}
	host := p.Site + "." + a.State.Config.TLD
	if w.newSite {
		d := []string{w.kind + " site"}
		if w.kind == "php" {
			d = append(d, "on PHP-FPM until the setup commands are done")
		}
		if w.kind == "node" {
			d = append(d, "its dev server waits until the setup commands are done")
		}
		if w.buildDir != "" {
			d = append(d, "build folder "+filepath.ToSlash(w.buildDir))
		}
		step("link", "Link "+dir+" as "+host, strings.Join(append(d, siteDetail...), "; "))
	} else if len(siteDetail) > 0 {
		step("site", "Update "+p.Site, strings.Join(siteDetail, "; "))
	}
	if mark != nil && !w.newSite {
		w.finish = true
		step("finish", "Finish setting up "+p.Site, "Mullion left it unfinished: the last mullion up stopped before the end, or the site waits for this file")
	}

	// ── database ───────────────────────────────────────────────
	if db := f.Database; db != nil {
		e := upEngines[db.Engine]
		if e == nil {
			return nil, fmt.Errorf("unknown database engine %q", db.Engine)
		}
		name := upDBName(f, p.Site)
		if containsFold(e.system, name) {
			return nil, fmt.Errorf("%s is one of %s's own databases; name the project's database in the file", name, e.label)
		}
		d := &upDB{engine: db.Engine, name: name}
		installed := e.installed(a)
		switch {
		case installed == "":
			// MySQL's installer takes a branch (8.4) or a full version.
			if db.Engine == "mysql" && db.Version != "" && !strings.Contains(db.Version, ".") {
				return nil, fmt.Errorf("database version %q: write MySQL's version as a branch like 8.4 or a full version", db.Version)
			}
			d.install, d.create, d.installVersion = true, true, db.Version
			v := db.Version
			if v != "" {
				v = " " + v
			}
			step("db-install", "Install "+e.label+v, "")
		case db.Version != "" && !versionCovers(db.Version, installed):
			note("%s %s is installed; it is kept for all projects (the file asks for %s).", e.label, installed, db.Version)
		}
		if e.foreign != nil && e.running() {
			if other := e.foreign(a); other != "" {
				how := "run `mullion mysql start` in a terminal, which offers to back it up before taking over"
				if installed == "" {
					how = "run `mullion mysql install`, then `mullion mysql start` in a terminal, which offers to back it up before taking over"
				}
				return nil, fmt.Errorf("another %s server (%s) is holding its port — Mullion won't use it: %s", e.label, other, how)
			}
		}
		exists := false
		if installed != "" {
			if !e.running() {
				d.start, d.create = true, true
				step("db-start", "Start "+e.label, "")
			} else if dbs, err := e.databases(a); err != nil {
				d.create = true
				step("db-create", "Create the database "+name, "if it doesn't exist; otherwise the existing one is used (the list could not be read: "+printable(err.Error())+")")
			} else if !containsFold(dbs, name) {
				d.create = true
				step("db-create", "Create the database "+name, "")
			} else {
				exists = true
			}
		}
		if d.create && (d.install || d.start) {
			step("db-create", "Create the database "+name, "if it doesn't exist; otherwise the existing one is used")
		}
		if exists && (w.newSite || !envPresent(dir)) {
			note("The database %s exists already in %s: this project will use it, and its setup commands can change its data.", name, e.label)
		}
		if d.install || d.start || d.create {
			w.db = d
		}
	}

	// ── services ───────────────────────────────────────────────
	for _, s := range f.Services {
		svc := upServices[s]
		if svc == nil {
			continue
		}
		sw := upServiceWork{name: s}
		if svc.installed(a) == "" {
			sw.install = true
			step("service-"+s, "Install and start "+svc.label, "")
		} else if !svc.running() {
			sw.start = true
			step("service-"+s, "Start "+svc.label, "")
		}
		if sw.install || sw.start {
			w.services = append(w.services, sw)
		}
	}

	// ── .env ───────────────────────────────────────────────────
	secure := cur.Secure
	if w.secure != nil {
		secure = *w.secure
	}
	envWant := a.upEnvWant(f, p.Site, secure)
	if !envPresent(dir) {
		data, err := readEnvExample(dir)
		switch {
		case err == nil:
			w.env = true
			for _, kv := range envWant {
				if isSecretKey(kv[0]) {
					w.envKeys = append(w.envKeys, kv[0]+" (not shown)")
				} else {
					w.envKeys = append(w.envKeys, kv[0]+"="+kv[1])
				}
			}
			if laravelProject(dir) && strings.TrimSpace(redis.ParseEnv(string(data))["APP_KEY"]) == "" {
				w.envKeys = append(w.envKeys, "APP_KEY (new)")
			}
			step("env", "Create .env from .env.example", "sets "+strings.Join(w.envKeys, ", "))
		case !os.IsNotExist(err):
			note("No .env is created: %s.", printable(err.Error()))
		}
	} else {
		data, err := readProjectText(dir, ".env", maxProjectText)
		if err != nil {
			note("Your .env is left as it is; it can't be compared: %s.", printable(err.Error()))
		} else {
			have := redis.ParseEnv(string(data))
			var diffs []string
			for _, kv := range envWant {
				v, ok := have[kv[0]]
				switch {
				case ok && v == kv[1]:
				case isSecretKey(kv[0]):
					diffs = append(diffs, kv[0]+" differs")
				case !ok:
					diffs = append(diffs, kv[0]+" is missing (here: "+printable(kv[1])+")")
				default:
					diffs = append(diffs, kv[0]+" is "+printable(v)+" (here: "+printable(kv[1])+")")
				}
			}
			if len(diffs) > 0 {
				note("Your .env is left as it is; it differs from this machine: %s.", strings.Join(diffs, "; "))
			}
		}
	}

	// ── setup commands ─────────────────────────────────────────
	if len(f.Setup) > 0 {
		switch {
		case opt.SkipSetup:
			if !approved {
				note("The setup commands are skipped (--skip-setup).")
			}
		case setupRuns:
			w.setup = true
			// A node site linked first runs its dev server (which installs
			// dependencies too): paused while the setup commands run.
			if w.kind == "node" && !w.newSite && cur.Mode != "build" {
				w.pauseDev = true
				step("dev-pause", "Pause the dev server", "the setup commands change its dependencies")
			}
			detail := ""
			if site != nil && site.SetupHash != "" && !approved {
				detail = "the list changed since it last ran"
			}
			step("setup", fmt.Sprintf("Run %d setup command(s) in the project", len(f.Setup)), detail)
			for _, c := range f.Setup {
				p.Commands = append(p.Commands, UpCommand{Kind: "setup", Command: c})
			}
		}
	}

	// ── the server and the dev server ──────────────────────────
	if w.kind == "php" {
		onFranken := cur.OnFranken() && cur.Franken != nil
		switch f.Server {
		case "fpm":
			if onFranken {
				w.server = "fpm"
				step("server", "Switch "+p.Site+" to PHP-FPM", "")
			}
		case "frankenphp":
			if !onFranken || cur.Franken.Worker {
				w.server = "frankenphp"
				step("server", "Run "+p.Site+" on FrankenPHP", "after the setup commands")
			}
		case "octane":
			if !octaneRequired(dir) {
				return nil, errors.New("server: octane needs laravel/octane, which neither composer.lock nor composer.json has — add it (mullion octane install) or change the server")
			}
			fr := config.Franken{}
			if onFranken {
				fr = *cur.Franken
			}
			w.octaneWorkers, w.octaneWatch = fr.WorkerCount(), fr.AutoReload()
			if f.Octane != nil && f.Octane.Workers > 0 {
				w.octaneWorkers = f.Octane.Workers
			}
			if f.Octane != nil && f.Octane.Watch != nil {
				w.octaneWatch = *f.Octane.Watch
			}
			if !onFranken || !fr.Worker || fr.WorkerCount() != w.octaneWorkers || fr.AutoReload() != w.octaneWatch {
				w.server = "octane"
				watch := "auto reload on"
				if !w.octaneWatch {
					watch = "auto reload off"
				}
				step("server", "Run "+p.Site+" on Laravel Octane (FrankenPHP)",
					fmt.Sprintf("%d workers, %s; after the setup commands", w.octaneWorkers, watch))
			}
		case "":
			if created && !onFranken && a.State.Config.DefaultServer == frankenServer {
				w.server = "default"
				step("server", "Run "+p.Site+" on FrankenPHP (your default server)", "after the setup commands")
			}
		}
	} else if f.Server != "" {
		note("server is for PHP sites; %s is a %s site.", p.Site, w.kind)
	}
	if w.kind == "node" && cur.Mode != "build" && (w.newSite || w.pauseDev || mark != nil && (mark.Created || mark.PausedDev) && cur.DevPaused) {
		w.startDevServer = true
		step("dev", "Start the dev server", "after the setup commands")
		// What it runs comes from the repository too: shown in full (read
		// the way the dev server reads it), escaped like the file's own
		// commands, and hashed. What can't be shown isn't run.
		data, err := devserver.ReadPackageJSON(dir)
		if err != nil {
			return nil, fmt.Errorf("the dev server can't be shown: %s", printable(err.Error()))
		}
		pm, script, chain, err := devserver.Runner(dir, data)
		if err != nil {
			return nil, fmt.Errorf("the dev server can't start: %s", printable(err.Error()))
		}
		if !fileExists(filepath.Join(dir, "node_modules")) {
			p.Commands = append(p.Commands, UpCommand{Kind: "dev", Name: "when node_modules is missing", Command: pm + " install"})
		}
		for _, sc := range chain {
			name := pm + " run " + script
			if sc.Name != script {
				name = projectfile.Escape(sc.Name) + ", which " + pm + " run " + script + " runs too"
			}
			p.Commands = append(p.Commands, UpCommand{Kind: "dev", Name: name, Command: projectfile.Escape(sc.Text)})
		}
		if f.Node == "" && cur.Node == "" {
			if arg := a.nodeArgFor(cur); arg != "" && arg != a.State.Config.GlobalNode {
				if _, err := nodever.FindInstalled(a.Paths, arg); err != nil {
					note("The project's .nvmrc asks for Node %s: it is downloaded when the dev server starts.", printable(arg))
				}
			}
		}
	}

	// ── workers ────────────────────────────────────────────────
	inFile := map[string]bool{}
	for _, fw := range f.Workers {
		inFile[strings.ToLower(fw.Name)] = true
		// The file's worker is the marked one of the same name. A worker
		// added by hand is never touched: one with the same command makes
		// the file's redundant, so it is not added beside it.
		var marked, same *config.Worker
		for i := range cur.Workers {
			cw := &cur.Workers[i]
			switch {
			case cw.FromFile && marked == nil && strings.EqualFold(cw.Name, fw.Name):
				marked = cw
			case !cw.FromFile && cw.Command == fw.Command && same == nil:
				same = cw
			}
		}
		cmd := UpCommand{Kind: "worker", Name: fw.Name, Command: fw.Command, AutoStart: fw.AutoStart}
		switch {
		case marked != nil:
			if marked.Command != fw.Command || marked.AutoStart != fw.AutoStart {
				w.updateWorkers = append(w.updateWorkers, upWorkerChange{id: marked.ID, w: fw})
				step("worker", "Update worker "+fw.Name, "")
				p.Commands = append(p.Commands, cmd)
			}
		case same != nil:
			note("Worker %q from the file is not added: your worker %q runs the same command (it is left as it is).", fw.Name, same.Name)
		default:
			w.addWorkers = append(w.addWorkers, fw)
			auto := ""
			if fw.AutoStart {
				auto = "starts with the stack"
			}
			step("worker", "Add worker "+fw.Name, auto)
			p.Commands = append(p.Commands, cmd)
		}
	}
	for _, cw := range cur.Workers {
		if cw.FromFile && !inFile[strings.ToLower(cw.Name)] {
			w.removeWorkers = append(w.removeWorkers, cw.ID)
			step("worker", "Remove worker "+cw.Name, "it left mullion.yml")
		}
	}

	p.Hash = upHash(raw, p)
	return p, nil
}

// setupUses reports whether any setup command runs tool, wherever it
// stands in the command (`cd api && composer install`).
func setupUses(cmds []string, tool string) bool {
	for _, c := range cmds {
		words := strings.FieldsFunc(c, func(r rune) bool {
			return unicode.IsSpace(r) || strings.ContainsRune("&|;()<>`$\"'", r)
		})
		for _, w := range words {
			if strings.EqualFold(w, tool) {
				return true
			}
		}
	}
	return false
}

// nodeDefaultNote says what installing the first Node changes besides
// installing it.
func nodeDefaultNote(a *App, first bool) string {
	if !first || a.State.Config.GlobalNode != "" {
		return ""
	}
	return "it becomes the default Node, and Mullion's PATH block is added to your shell profile"
}

// upHash covers the file's bytes and the plan shown, each part tagged
// and length-prefixed.
func upHash(raw []byte, p *UpPlan) string {
	h := sha256.New()
	put := func(b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	h.Write([]byte("mullion-up-v1\x00"))
	put(raw)
	shown, _ := json.Marshal(struct {
		Site, Dir, File string
		Steps           []UpStep
		Commands        []UpCommand
		Notes           []string
	}{p.Site, p.Dir, p.File, p.Steps, p.Commands, p.Notes})
	put(shown)
	return hex.EncodeToString(h.Sum(nil))
}

// upSite finds the plan's site in the current state (nil when unlinked
// meanwhile).
func (a *App) upSite(p *UpPlan) *config.Site {
	if s := a.State.FindSite(p.Site); s != nil && strings.EqualFold(filepath.Clean(s.Path), p.Dir) {
		return s
	}
	return nil
}

// RunUp applies a plan from PlanUp, in order, printing what it does and
// the setup commands' output to out; progress gets a short line before
// each step. It stops at the first failure: running up again continues.
// The caller's state must be saved: RunUp reads it from disk again.
func (a *App) RunUp(ctx context.Context, p *UpPlan, out io.Writer, progress func(string)) error {
	if p == nil || p.f == nil {
		return errors.New("no plan to run")
	}
	// The "up running" record keeps the agent, other Applies and runtime
	// removals away from the site until up ends, however it ends.
	if err := a.beginUp(p.Site); err != nil {
		return err
	}
	defer a.endUp(p.Site)
	// Planned again under the record: what runs is what was shown, or
	// nothing (another up or the panel may have changed the machine).
	if err := a.reloadState(); err != nil {
		return err
	}
	again, err := a.PlanUp(p.Dir, p.opt)
	if err != nil {
		return err
	}
	if again.Hash != p.Hash {
		return &PlanChangedError{Plan: again}
	}
	stopped := false // the dev server was stopped: re-point the domain on failure
	err = a.runUp(ctx, p, out, progress, &stopped)
	if err != nil && stopped && a.reloadState() == nil {
		a.Progress = progress
		_ = upApply(a)
	}
	return err
}

func (a *App) runUp(ctx context.Context, p *UpPlan, out io.Writer, progress func(string), stopped *bool) error {
	if out == nil {
		out = io.Discard
	}
	say := func(s string) {
		fmt.Fprintln(out, "→ "+s)
		if progress != nil {
			progress(s)
		}
	}
	if progress == nil {
		progress = func(string) {}
	}
	w := p.work
	f := p.f
	reload := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return a.reloadState()
	}
	site := func() (*config.Site, error) {
		if s := a.upSite(p); s != nil {
			return s, nil
		}
		return nil, fmt.Errorf("%s is no longer linked to %s", p.Site, p.Dir)
	}
	if err := reload(); err != nil {
		return err
	}
	// An existing site is marked before the first change, so a run that
	// stops is finished by the next one.
	if s := a.upSite(p); s != nil && s.UpMark == nil && !p.Empty() {
		s.UpMark = &config.UpMark{}
		if err := a.State.Save(); err != nil {
			return err
		}
	}

	// 1. Runtimes.
	if w.installPHP != "" {
		sel, _ := phpver.ParseSelector(w.installPHP)
		if _, err := phpver.FindInstalled(a.Paths, sel); err != nil {
			say("Installing PHP " + w.installPHP + "…")
			rel, err := phpResolve(ctx, sel)
			if err != nil {
				return err
			}
			if _, err := phpInstall(ctx, a.Paths, rel); err != nil {
				return err
			}
			if err := reload(); err != nil {
				return err
			}
			if a.State.Config.GlobalPHP == "" {
				if err := a.UseGlobal(rel.Version); err != nil {
					return err
				}
				if err := a.State.Save(); err != nil {
					return err
				}
			}
		}
	}
	if w.installNode != "" {
		if _, err := nodever.FindInstalled(a.Paths, w.installNode); err != nil || w.installNode == "lts" {
			if vs, _ := nodever.Installed(a.Paths); w.installNode != "lts" || len(vs) == 0 {
				say("Installing Node " + w.installNode + "…")
				rel, err := nodeResolve(ctx, w.installNode)
				if err != nil {
					return err
				}
				if _, err := nodeInstall(ctx, a.Paths, rel); err != nil {
					return err
				}
				if err := reload(); err != nil {
					return err
				}
				if a.State.Config.GlobalNode == "" {
					if err := upActivateNode(a, rel.Version); err != nil {
						return err
					}
				}
			}
		}
	}
	if w.installComposer && !fileExists(composerShimPath(a.Paths)) {
		say("Installing Composer…")
		if err := composerInstall(ctx, a); err != nil {
			return err
		}
		if err := reload(); err != nil {
			return err
		}
	}

	// 2. Link or update the site.
	if w.newSite {
		if s := a.upSite(p); s == nil {
			if other := a.State.FindSite(p.Site); other != nil {
				return fmt.Errorf("the name %s was taken meanwhile by %s — run up again", p.Site, other.Path)
			}
			say("Linking " + p.Dir + " as " + p.Site + "." + a.State.Config.TLD + "…")
			ns := config.Site{Name: p.Site, Path: p.Dir, Kind: w.kind, BuildDir: w.buildDir, UpMark: &config.UpMark{Created: true}}
			if w.kind == "node" {
				ns.DevPort = devserver.AssignPort(a.State.Sites)
				ns.DevPaused = true // until the setup commands are done
			}
			a.State.AddSite(ns)
		}
	}
	s, err := site()
	if err != nil {
		return err
	}
	changed := w.newSite
	turnedSecure := false
	if w.pinPHP != "" {
		sel, _ := phpver.ParseSelector(w.pinPHP)
		full, err := phpver.FindInstalled(a.Paths, sel)
		if err != nil {
			return err
		}
		if !sel.Matches(a.SiteVersion(*s)) {
			s.PHP, changed = full, true
		}
	}
	if w.pinNode != "" {
		full, err := nodever.FindInstalled(a.Paths, w.pinNode)
		if err != nil {
			return err
		}
		if s.Node != full {
			s.Node, changed = full, true
			if s.Kind == "node" {
				devserver.Stop(a.Paths, s.Name) // it restarts on the new Node
			}
		}
	}
	servingChanged := false
	if w.secure != nil && s.Secure != *w.secure {
		s.Secure, changed = *w.secure, true
		turnedSecure = *w.secure
		servingChanged = true
	}
	if w.aliases != nil {
		s.Aliases, changed = w.aliases, true
	}
	if w.buildDir != "" && s.BuildDir != w.buildDir {
		if err := checkBuildDir(p.Dir, filepath.ToSlash(w.buildDir)); err != nil {
			return err
		}
		s.BuildDir, changed = w.buildDir, true
		servingChanged = true
	}
	// A share of the site would keep the old scheme, or serve a folder
	// that was never checked: it ends.
	if servingChanged && !w.newSite && a.SiteServingChanged(p.Site) {
		say(ShareEndedNote)
	}
	if w.finish {
		// The last up stopped before the end: Apply (and trust) again.
		changed, turnedSecure = true, s.Secure
	}
	if changed {
		if !w.newSite && !w.finish {
			say("Updating " + p.Site + "…")
		} else if w.finish {
			say("Finishing " + p.Site + "…")
		}
		if err := a.State.Save(); err != nil {
			return err
		}
		a.Progress = progress
		if err := upApply(a); err != nil {
			return err
		}
		if turnedSecure {
			if err := upTrustCA(a); err != nil {
				fmt.Fprintln(out, "note:", err)
			}
		}
	}

	// 3. Database.
	if d := w.db; d != nil {
		e := upEngines[d.engine]
		if err := reload(); err != nil {
			return err
		}
		if d.install && e.installed(a) == "" {
			v := d.installVersion
			if v != "" {
				v = " " + v
			}
			say("Installing " + e.label + v + "…")
			if err := e.install(ctx, a, d.installVersion, progress); err != nil {
				return err
			}
			if err := reload(); err != nil {
				return err
			}
		}
		if e.installed(a) == "" {
			return fmt.Errorf("%s is not installed", e.label)
		}
		// Checked again right before use: another server may have taken
		// the port since the plan (then Start returns at once).
		if e.foreign != nil && e.running() {
			if other := e.foreign(a); other != "" {
				return fmt.Errorf("another %s server (%s) is holding its port — Mullion won't use it", e.label, other)
			}
		}
		if !e.running() {
			say("Starting " + e.label + "…")
			if err := e.start(a); err != nil {
				return err
			}
			if err := reload(); err != nil {
				return err
			}
		}
		if d.create {
			say("Creating the database " + d.name + " (if it doesn't exist)…")
			if err := e.create(a, d.name); err != nil {
				return err
			}
		}
	}

	// 4. Services.
	for _, sw := range w.services {
		svc := upServices[sw.name]
		if err := reload(); err != nil {
			return err
		}
		if svc.installed(a) == "" {
			say("Installing " + svc.label + "…")
			if err := svc.install(ctx, a, progress); err != nil {
				return err
			}
			if err := reload(); err != nil {
				return err
			}
		}
		if !svc.running() {
			say("Starting " + svc.label + "…")
			if err := svc.start(a); err != nil {
				return err
			}
		}
	}

	// 5. .env, created once from .env.example; never edited after.
	if w.env && !envPresent(p.Dir) {
		if err := reload(); err != nil {
			return err
		}
		s, err := site()
		if err != nil {
			return err
		}
		data, err := readEnvExample(p.Dir)
		if err != nil {
			return fmt.Errorf("creating .env: %w", err)
		}
		values := a.upEnvWant(f, s.Name, s.Secure)
		if laravelProject(p.Dir) && strings.TrimSpace(redis.ParseEnv(string(data))["APP_KEY"]) == "" {
			values = append(values, [2]string{"APP_KEY", newAppKey()})
		}
		text, err := setEnvValues(string(data), values)
		if err != nil {
			return fmt.Errorf("creating .env: %w", err)
		}
		say("Creating .env from .env.example…")
		if err := createEnvFile(p.Dir, []byte(text)); err != nil {
			return fmt.Errorf("creating .env: %w", err)
		}
	}

	// 6. Setup commands, in order, stopping at the first failure.
	if w.setup {
		// The dev server is paused first (saved) and stopped, and the
		// domain re-pointed; the agent won't wake it while the "up
		// running" record exists. Step 7 starts it again.
		restore := func() {}
		if w.pauseDev {
			if err := reload(); err != nil {
				return err
			}
			s, err := site()
			if err != nil {
				return err
			}
			say("Pausing the dev server for the setup commands…")
			wasPaused := s.DevPaused
			if s.UpMark == nil {
				s.UpMark = &config.UpMark{}
			}
			prevPaused := s.UpMark.PausedDev
			if !wasPaused {
				s.UpMark.PausedDev = true
			}
			s.DevPaused = true
			if err := a.State.Save(); err != nil {
				return err
			}
			upStopDev(a.Paths, s.Name)
			*stopped = true
			a.Progress = progress
			if err := upApply(a); err != nil {
				return err
			}
			// When no setup command got to run, the user's earlier state
			// comes back.
			restore = func() {
				if wasPaused || a.reloadState() != nil {
					return
				}
				if s := a.upSite(p); s != nil {
					s.DevPaused = false
					if s.UpMark != nil {
						s.UpMark.PausedDev = prevPaused
					}
					if a.State.Save() == nil {
						a.Progress = progress
						_ = upApply(a)
					}
				}
			}
		}
		if err := ctx.Err(); err != nil {
			restore()
			return err
		}
		BeforeSetup(ctx)
		for i, c := range f.Setup {
			if err := ctx.Err(); err != nil {
				return err
			}
			say(fmt.Sprintf("Setup %d/%d: %s", i+1, len(f.Setup), c))
			code, err := upRunCommand(ctx, a, p.Site, c, out)
			if err != nil {
				return fmt.Errorf("setup command %d (%s): %w", i+1, c, err)
			}
			if code != 0 {
				return fmt.Errorf("setup command %d failed with exit code %d: %s — fix it and run mullion up again", i+1, code, c)
			}
		}
		if err := reload(); err != nil {
			return err
		}
		s, err := site()
		if err != nil {
			return err
		}
		s.SetupHash = f.CommandsHash()
		if err := a.State.Save(); err != nil {
			return err
		}
	}

	// 7. The server, and the dev server.
	checkedServer, checkedDev := false, false
	if w.server != "" {
		if err := reload(); err != nil {
			return err
		}
		if _, err := site(); err != nil {
			return err
		}
		if (w.server == "octane" || w.server == "frankenphp") && laravelProject(p.Dir) && !fileExists(filepath.Join(p.Dir, "vendor", "autoload.php")) {
			return fmt.Errorf("vendor/ is missing, so %s can't start yet: run composer install (or add it to setup in the file), then mullion up again", w.server)
		}
		switch w.server {
		case "octane":
			say(fmt.Sprintf("Starting Laravel Octane (%d workers)…", w.octaneWorkers))
		case "fpm":
			say("Switching to PHP-FPM…")
		default:
			say("Starting FrankenPHP…")
		}
		if err := upServer(ctx, a, p.Site, w.server, w.octaneWorkers, w.octaneWatch, progress); err != nil {
			return err
		}
		// Apply only warns when a server doesn't come up: check this
		// site's own (other sites' warnings don't fail the run).
		if err := reload(); err != nil {
			return err
		}
		if s, err := site(); err != nil {
			return err
		} else if s.OnFranken() {
			if err := upServerUp(a, *s, false); err != nil {
				return err
			}
			checkedServer = true
		}
	}
	if w.startDevServer {
		if err := reload(); err != nil {
			return err
		}
		s, err := site()
		if err != nil {
			return err
		}
		// Started and checked whatever DevPaused says now: a visit may
		// have cleared it meanwhile.
		say("Starting the dev server…")
		s.DevPaused = false
		if err := a.State.Save(); err != nil {
			return err
		}
		a.Progress = progress
		if err := upApply(a); err != nil {
			return err
		}
		if err := reload(); err != nil {
			return err
		}
		s, err = site()
		if err != nil {
			return err
		}
		if err := upServerUp(a, *s, true); err != nil {
			return err
		}
		checkedDev = true
	}

	// 8. Workers, now that the project can run them.
	if len(w.addWorkers)+len(w.updateWorkers)+len(w.removeWorkers) > 0 {
		if err := reload(); err != nil {
			return err
		}
		if err := a.upWorkers(p, say); err != nil {
			return err
		}
		// Starting workers took a while: read the state again before the
		// Apply saves it.
		if err := reload(); err != nil {
			return err
		}
		a.Progress = progress
		if err := upApply(a); err != nil { // the supervisor (agent) runs them
			return err
		}
	}

	// The last check — the site's server, dev server and workers really
	// run — then the mark goes.
	if err := a.reloadState(); err != nil {
		return err
	}
	s, err = site()
	if err != nil {
		return err
	}
	if w.finish || w.server != "" || w.startDevServer || len(w.addWorkers)+len(w.updateWorkers) > 0 {
		if err := a.upCheckSite(*s, !checkedServer, !checkedDev); err != nil {
			return err
		}
		if err := a.reloadState(); err != nil {
			return err
		}
		if s, err = site(); err != nil {
			return err
		}
	}
	if s.UpMark != nil {
		s.UpMark = nil
		return a.State.Save()
	}
	return nil
}

// upCheckSite checks that a site's own servers and its autostart workers
// from the file run, starting a missing worker once.
func (a *App) upCheckSite(s config.Site, server, dev bool) error {
	if server && s.OnFranken() {
		if err := upServerUp(a, s, false); err != nil {
			return err
		}
	}
	if dev && s.Kind == "node" && s.Mode != "build" && !s.DevPaused {
		if err := upServerUp(a, s, true); err != nil {
			return err
		}
	}
	var env []string
	for _, wk := range s.Workers {
		if !wk.FromFile || !wk.AutoStart || wk.Paused || upWorkerUp(a, s, wk) {
			continue
		}
		if env == nil {
			env = a.SiteEnv(s)
		}
		if err := upStartWorker(a.Paths, s, wk, env); err != nil || !upWorkerUp(a, s, wk) {
			if err == nil {
				err = errors.New("it is not running")
			}
			return fmt.Errorf("worker %q did not start: %v — see its log: mullion worker logs %s", wk.Name, err, s.Name)
		}
	}
	return nil
}

// upWorkers adds, updates and removes the file's workers. Workers added
// by hand are never touched.
func (a *App) upWorkers(p *UpPlan, say func(string)) error {
	w := p.work
	s := a.upSite(p)
	if s == nil {
		return fmt.Errorf("%s is no longer linked to %s", p.Site, p.Dir)
	}
	idx := func(id string) int {
		for i := range s.Workers {
			if s.Workers[i].ID == id {
				return i
			}
		}
		return -1
	}
	var restart []config.Worker
	for _, ch := range w.updateWorkers {
		i := idx(ch.id)
		if i < 0 {
			continue
		}
		say("Updating worker " + ch.w.Name + "…")
		old := s.Workers[i]
		s.Workers[i].Command, s.Workers[i].AutoStart, s.Workers[i].FromFile = ch.w.Command, ch.w.AutoStart, true
		if old.Command != ch.w.Command && workers.Running(a.Paths, s.Name, old.ID) {
			restart = append(restart, s.Workers[i])
		}
	}
	var started []config.Worker
	for _, fw := range w.addWorkers {
		say("Adding worker " + fw.Name + "…")
		nw := config.Worker{Name: fw.Name, Kind: workerKind(fw.Command), Command: fw.Command, AutoStart: fw.AutoStart, FromFile: true}
		if err := normalizeWorker(&nw); err != nil {
			return err
		}
		nw.ID = newWorkerID(s, nw.Name)
		s.Workers = append(s.Workers, nw)
		if nw.AutoStart {
			started = append(started, nw)
		}
	}
	var gone []string
	for _, id := range w.removeWorkers {
		if i := idx(id); i >= 0 && s.Workers[i].FromFile {
			say("Removing worker " + s.Workers[i].Name + "…")
			s.Workers = append(s.Workers[:i], s.Workers[i+1:]...)
			gone = append(gone, id)
		}
	}
	// Saved first: a removed worker must be out of the config before it
	// is stopped, or the supervisor would start it again.
	if err := a.State.Save(); err != nil {
		return err
	}
	site := *s
	for _, id := range gone {
		if err := workers.Forget(a.Paths, site.Name, id); err != nil {
			return err
		}
	}
	env := a.SiteEnv(site)
	for _, wk := range restart {
		if err := workers.Stop(a.Paths, site.Name, wk.ID); err != nil {
			return err
		}
		if err := upStartWorker(a.Paths, site, wk, env); err != nil {
			return err
		}
	}
	for _, wk := range started {
		if err := upStartWorker(a.Paths, site, wk, env); err != nil {
			return err
		}
	}
	return nil
}
