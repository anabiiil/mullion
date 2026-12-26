package app

// `mullion init`: writing a mullion.yml from a site's current state in
// Mullion, so a teammate's `mullion up` makes the same setup.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"pm/internal/config"
	"pm/internal/mailpit"
	"pm/internal/nodever"
	"pm/internal/phpver"
	"pm/internal/projectfile"
	"pm/internal/redis"
)

// ExportOptions tunes ExportProjectFileWith.
type ExportOptions struct {
	// KeepSecrets writes the workers whose command or name looks like it
	// carries a secret (the user confirmed); by default they are left
	// out with a note.
	KeepSecrets bool
}

// secretRes are what a worker that carries a secret tends to look like.
var secretRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(pass(word|wd)?|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|auth)\s*[=:]\s*\S`),
	regexp.MustCompile(`(?i)--(pass(word)?|secret|token|api-key|key)[= ]\S`),
	regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s/:@]+:[^\s/@]+@`), // user:password@ in a URL
	regexp.MustCompile(`\b(sk|pk|rk)_(live|test)_[A-Za-z0-9]{8,}|\bgh[pousr]_[A-Za-z0-9]{20,}|\bAKIA[0-9A-Z]{16}\b|\bxox[abp]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\b[A-Fa-f0-9]{32,}\b|\b[A-Za-z0-9+/_-]{40,}={0,2}`), // long keys
}

func looksSecret(s string) bool {
	for _, re := range secretRes {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// ExportProjectFile describes a site as a mullion.yml, leaving out the
// workers that look like they carry a secret. Notes say what was left
// out and why.
func (a *App) ExportProjectFile(name string) (*projectfile.File, []string, error) {
	f, notes, _, err := a.ExportProjectFileWith(name, ExportOptions{})
	return f, notes, err
}

// ExportProjectFileWith is ExportProjectFile with options. secrets names
// the workers left out because they look like they carry a secret (with
// KeepSecrets they are written, and secrets still names them).
func (a *App) ExportProjectFileWith(name string, opt ExportOptions) (f *projectfile.File, notes, secrets []string, err error) {
	site := a.State.FindSite(name)
	if site == nil {
		return nil, nil, nil, fmt.Errorf("no site named %q", name)
	}
	s := *site
	dir := s.Path
	f = &projectfile.File{Version: projectfile.CurrentVersion}
	note := func(format string, args ...any) { notes = append(notes, fmt.Sprintf(format, args...)) }
	// try keeps a value only when the file stays valid with it, so one
	// odd value never stops the export.
	try := func(what string, set func(), unset func()) {
		set()
		if err := f.Validate(); err != nil {
			unset()
			note("%s is left out: %v", what, err)
		}
	}

	try("the name", func() { f.Name = s.Name }, func() { f.Name = "" })
	kind := siteKindOf(s)
	try("the type", func() { f.Type = kind }, func() { f.Type = "" })
	if kind == "php" {
		if br := phpver.Branch(a.SiteVersion(s)); br != "" {
			try("the PHP version", func() { f.PHP = br }, func() { f.PHP = "" })
		}
	}
	if kind == "node" || fileExists(filepath.Join(dir, "package.json")) {
		if full, err := nodever.FindInstalled(a.Paths, a.nodeArgFor(s)); err == nil {
			if major, _, ok := strings.Cut(full, "."); ok {
				try("the Node version", func() { f.Node = major }, func() { f.Node = "" })
			}
		}
	}
	if kind == "php" {
		server := "fpm"
		if s.OnFranken() && s.Franken != nil {
			server = "frankenphp"
			if s.Franken.Worker {
				server = "octane"
			}
		}
		try("the server", func() { f.Server = server }, func() { f.Server = "" })
		if server == "octane" {
			o := &projectfile.Octane{Workers: s.Franken.WorkerCount()}
			if !s.Franken.AutoReload() {
				off := false
				o.Watch = &off
			}
			try("the Octane settings", func() { f.Octane = o }, func() { f.Octane = nil })
		}
	}
	secure := s.Secure
	f.HTTPS = &secure
	if len(s.Aliases) > 0 {
		aliases := append([]string(nil), s.Aliases...)
		try("the domains", func() { f.Domains = aliases }, func() { f.Domains = nil })
	}
	if (kind == "static" || kind == "node") && s.BuildDir != "" {
		bd := filepath.ToSlash(s.BuildDir)
		try("the build folder", func() { f.BuildDir = bd }, func() { f.BuildDir = "" })
	}

	// The database and services, from what the project's .env points at.
	env := map[string]string{}
	if data, err := readProjectText(dir, ".env", maxProjectText); err == nil {
		env = redis.ParseEnv(string(data))
	}
	if db := a.exportDatabase(env); db != nil {
		try("the database", func() { f.Database = db }, func() { f.Database = nil })
	}
	local := func(h string) bool { return h == "127.0.0.1" || h == "localhost" || h == "::1" }
	var services []string
	if a.State.Config.Redis != "" && local(env["REDIS_HOST"]) && (env["REDIS_PORT"] == fmt.Sprint(redis.Port) || env["REDIS_PORT"] == "" && redis.Port == redis.DefaultPort) {
		services = append(services, "redis")
	}
	if a.State.Config.Mailpit != "" && local(env["MAIL_HOST"]) && env["MAIL_PORT"] == fmt.Sprint(mailpit.SMTPPort) {
		services = append(services, "mail")
	}
	if len(services) > 0 {
		f.Services = services
	}

	// Workers: names made valid and unique; a command the file can't hold
	// or one that looks like it carries a secret is left out.
	var taken []string
	for _, w := range s.Workers {
		label := w.Name
		if label == "" {
			label = w.Command
		}
		wname := projectfile.WorkerName(label, taken)
		shown := projectfile.WorkerName(label, nil)
		probe := projectfile.File{Version: 1, Workers: []projectfile.Worker{{Name: "w", Command: w.Command}}}
		if err := probe.Validate(); err != nil {
			note("Worker %q is left out: its command can't be written in the file (%v).", shown, err)
			continue
		}
		if looksSecret(w.Command) || looksSecret(w.Name) {
			secrets = append(secrets, shown)
			if !opt.KeepSecrets {
				note("Worker %q is left out: its command looks like it carries a secret.", shown)
				continue
			}
		}
		if wname != label {
			note("Worker %q is written as %q (names in the file are unique and plain text); it is renamed on this machine too.", shown, wname)
		}
		taken = append(taken, wname)
		f.Workers = append(f.Workers, projectfile.Worker{Name: wname, Command: w.Command, AutoStart: w.AutoStart})
	}
	if err := f.Validate(); err != nil {
		return nil, notes, secrets, err
	}

	// Suggested setup, from what the project has.
	var setup []string
	if fileExists(filepath.Join(dir, "composer.json")) {
		setup = append(setup, "composer install")
	}
	if fileExists(filepath.Join(dir, "package.json")) {
		switch detectNodePM(dir) {
		case "pnpm":
			setup = append(setup, "pnpm install --frozen-lockfile")
		case "yarn":
			setup = append(setup, "yarn install --frozen-lockfile")
		case "bun":
			setup = append(setup, "bun install")
		default:
			if fileExists(filepath.Join(dir, "package-lock.json")) {
				setup = append(setup, "npm ci")
			} else {
				setup = append(setup, "npm install")
			}
		}
	}
	if laravelProject(dir) {
		setup = append(setup, "php artisan migrate")
	}
	if len(setup) > 0 {
		f.Setup = setup
	}
	return f, notes, secrets, f.Validate()
}

// exportDatabase is the database the .env points at, when it is one of
// Mullion's engines on this machine.
func (a *App) exportDatabase(env map[string]string) *projectfile.Database {
	engine, installed := "", ""
	switch strings.ToLower(env["DB_CONNECTION"]) {
	case "mysql", "mariadb":
		engine, installed = "mysql", a.State.Config.MySQL
	case "pgsql", "postgres":
		engine, installed = "postgres", a.State.Config.Postgres
	case "mongodb":
		engine, installed = "mongodb", a.State.Config.Mongo
	case "sqlsrv":
		engine, installed = "sqlserver", a.State.Config.MSSQL
	default:
		return nil
	}
	db := &projectfile.Database{Engine: engine, Name: env["DB_DATABASE"]}
	// The branch Mullion runs ("8.4", "17"), when the file can say it.
	if v := installed; v != "" && !strings.HasPrefix(v, "mariadb-") {
		parts := strings.Split(v, ".")
		if engine == "postgres" || engine == "sqlserver" {
			parts = parts[:1]
		} else if len(parts) > 2 {
			parts = parts[:2]
		}
		db.Version = strings.Join(parts, ".")
	}
	probe := projectfile.File{Version: 1, Database: &projectfile.Database{Engine: engine, Version: db.Version}}
	if probe.Validate() != nil {
		db.Version = ""
	}
	return db
}

// ErrProjectFileExists is InitProjectFile's refusal to overwrite.
var ErrProjectFileExists = errors.New("the project has a mullion.yml already (use --force to replace it)")

// InitProjectFile writes the site's mullion.yml (ExportProjectFileWith)
// into its folder and returns the path, the file's text and the notes.
// It never replaces an existing file without force. The site's current
// state is what the file describes, so its workers are marked as coming
// from the file and its setup list counts as done here: a `mullion up`
// right after has nothing to do.
func (a *App) InitProjectFile(name string, opt ExportOptions, force bool) (path string, data []byte, notes []string, err error) {
	f, notes, _, err := a.ExportProjectFileWith(name, opt)
	if err != nil {
		return "", nil, notes, err
	}
	data, err = f.Marshal()
	if err != nil {
		return "", nil, notes, err
	}
	site := a.State.FindSite(name)
	dir := site.Path
	path = filepath.Join(dir, "mullion.yml")
	if existing, ferr := projectfile.Find(dir); ferr == nil || !errors.Is(ferr, projectfile.ErrNotFound) {
		if !force {
			return "", nil, notes, ErrProjectFileExists
		}
		if ferr == nil {
			path = existing
		}
	}
	// A temporary file renamed over the target: a link named mullion.yml
	// is replaced, never written through.
	tmp, err := os.CreateTemp(dir, ".mullion.yml.*.tmp")
	if err != nil {
		return "", nil, notes, err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", nil, notes, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return "", nil, notes, err
	}
	_ = os.Chmod(tmp.Name(), 0o644)
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return "", nil, notes, err
	}

	if err := a.reloadState(); err != nil {
		return path, data, notes, err
	}
	if s := a.State.FindSite(name); s != nil {
		markExported(s, f)
		if err := a.State.Save(); err != nil {
			return path, data, notes, err
		}
	}
	return path, data, notes, nil
}

// markExported marks the workers the file now lists and records its
// setup list as done.
func markExported(s *config.Site, f *projectfile.File) {
	if len(f.Setup) > 0 {
		s.SetupHash = f.CommandsHash()
	}
	used := map[int]bool{}
	for _, fw := range f.Workers {
		for i := range s.Workers {
			if !used[i] && s.Workers[i].Command == fw.Command {
				used[i] = true
				s.Workers[i].Name, s.Workers[i].FromFile = fw.Name, true
				break
			}
		}
	}
}
