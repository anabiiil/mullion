# Octane, `mullion.yml` and site sharing — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task.

**Goal:** Comfortable Octane development, a project file teammates can apply with `mullion up`, and password-protected temporary public links.

**Architecture:** Octane extends `internal/app/franken.go` and `internal/frankenphp`. The project file is a pure parser/planner package plus an applier in `internal/app`. Sharing is a new `internal/share` package run by one hidden process per share.

**Tech Stack:** Go (CGO_ENABLED=0), cobra, `go.yaml.in/yaml/v3`, vanilla JS panel, cloudflared quick tunnels.

**Spec:** `docs/superpowers/specs/2026-12-26-octane-projectfile-share-design.md`. It is the authority; read the section for your task in full.

## Global Constraints

- macOS and Windows both. `go vet ./... && go test ./...` and `GOOS=windows go vet ./...` green after every task.
- Tests and manual checks never touch the real `~/.mullion`, `/etc/hosts`, `~/.cloudflared`, the user's sites, or their running databases (MariaDB 3306, Redis 6379), Caddy (80/443/2019) or Mullion agent. Use `t.TempDir()`, a sandbox HOME, other ports and the packages' existing seams.
- Never run the installed `mullion`, and never install system packages. Delete whatever you download for testing.
- Existing classic FrankenPHP sites must not be restarted by an upgrade: their config hash stays byte-identical.
- Reuse the panel's existing helpers (`call`, `jobResult`, `confirmBox`, `promptBox`, cards, buttons, toggles). Escape every value put in HTML with `esc`.
- Slow work in the panel runs as a job (`jobs.startInstall` or the existing job classes), never inside the request.
- CHANGELOG bullets under `## Unreleased`; README section and command reference for each feature.
- Commits: plain messages, no attribution lines. No push.

## Review Focus

1. A fresh clone with no `vendor/`, `node_modules/` or `.env` runs `mullion up` and ends working, without a 2-minute stall. (Task 4)
2. A `mullion.yml` that tries to hide or smuggle a command: control characters, a changed file between preview and Apply, a later `git pull` that edits a worker. (Tasks 3, 4)
3. A laptop that slept past the share's end: the first request afterwards is refused. (Task 5)
4. A path like `/stripe/webhook/../../admin` or `/stripe%2f..%2fadmin` doesn't bypass the password. (Task 5)
5. The gate process is killed hard: the public tunnel goes with it or is swept within a minute. (Tasks 5, 6)

---

### Task 1: Octane backend and CLI

**Files:** `internal/config/config.go`, `internal/frankenphp/server.go`, `internal/app/franken.go`, new `internal/app/octane.go`, `cmd/franken.go`, new `cmd/octane.go`, tests beside each.

**Interfaces — produces:**
- `config.Franken`: `Workers int` (`json:"workers,omitempty"`, 0 = `DefaultOctaneWorkers`), `NoWatch bool` (`json:"noWatch,omitempty"`). `const DefaultOctaneWorkers = 2`, `MaxOctaneWorkers = 64`.
- `frankenphp.Run`: `Workers int`, `Watch bool`. In worker mode argv gains `--workers=N`, and `--watch` when `Watch`. `frankenphp.Reload(paths, site string, port int) error`: restarts the workers through `http://127.0.0.1:<port+1000>`; the server's pid must stay the same.
- `app.OctaneInfo{Installed bool, Version string, Laravel string, Watch bool, WatchSupported bool, WatchNote string, Workers int, CanInstall bool, InstallNote string}` as `FrankenInfo.Octane` (json `octane`); keep `octaneInstalled`.
- `(a *App) SetOctane(name string, workers int, watch bool) error` — validates 1–64, saves, applies.
- `(a *App) InstallOctane(ctx, name string, onOutput func([]byte)) error` — `composer require laravel/octane` through `InstallPackage`'s path, with the site's PHP.
- `(a *App) ReloadOctane(name string) error`.
- CLI from the spec.

**Must hold (each with a test):**
- The hash for a non-worker site equals today's value (pin a literal computed from the current code before changing it); for worker sites, changing workers or watch changes it.
- `--watch` only when the locked octane version is ≥ 2.11.0 and production-like mode is off. `composer.lock` versions may carry a leading `v`; `dev-…` versions count as supported.
- Install notes: no `composer.json`/not Laravel → can't; Laravel < 10 or site PHP < 8.1 → can't, with the reason. (Octane has FrankenPHP support from 2.3, which needs Laravel 10.10+ and PHP 8.1+.)
- Turning worker mode off and on keeps the count and the watch setting. Switching to FPM clears them, as it clears `Franken` today.

**Prove live, in a sandbox:** create a temporary Laravel project (Composer from a copy of the installed phar or a fresh download, sandbox COMPOSER_HOME) with `laravel/octane`, copy (not move) the installed FrankenPHP binary from `~/.mullion/frankenphp/v1.14.0/`, and drive `frankenphp.Ensure` on a free port. Show: 2 workers; editing a route file changes the response with no restart and the same pid; `Reload` works with watch off; the pid is unchanged. `internal/app/franken_real_test.go` shows how a real run is gated. Delete the project afterwards.

### Task 2: Octane in the panel

**Files:** `internal/ui/ui.go`, `internal/ui/project.js`, `internal/ui/project.css`, README, CHANGELOG, tests in `internal/ui`.

**Consumes:** Task 1. **Produces:** `/api/sites/octane/set {name, workers, watch}`, `/api/sites/octane/install {name}` (job with live output, then turns worker mode on), `/api/sites/octane/reload {name}`.

- With Octane missing: an **Install Octane** button (confirm first; say it edits `composer.json`), or the reason it can't.
- With it installed: worker toggle, Auto reload toggle (disabled with its note when unsupported), worker count, **Reload** button, and the one-paragraph memory hint from the spec with the `static`/`singleton`/`scoped` advice.
- Look at it in both themes in a sandboxed panel.

### Task 3: `internal/projectfile`

**Files:** new `internal/projectfile/{file.go,parse.go,export.go,hash.go}` and tests; `go.mod`, `go.sum`.

**Produces:**
- `type File struct` for the spec's keys (Go names `Version, Name, Type, PHP, Node, Server, Octane *Octane, HTTPS *bool, Domains, BuildDir, Database *Database, Services, Workers []Worker, Setup []string`).
- `Find(dir string) (path string, err error)` — `ErrNotFound`, error when both names exist; refuses a symlink that leaves the project.
- `Parse(data []byte) (*File, error)`, `Load(dir string) (*File, []byte, error)`.
- `(f *File) Marshal() ([]byte, error)` — readable output in the spec's key order, versions quoted.
- `(f *File) CommandsHash() string` — over the setup list only, length-prefixed.
- `Validate` runs inside `Parse`.

**Must hold:** errors carry the line; unknown keys and duplicate keys rejected; `version: 2` → "needs a newer Mullion"; `php: 8.4` and `php: 8.10` unquoted are read as written, not as floats; control characters (incl. ESC, CR, bidi overrides U+202A–202E, U+2066–2069) rejected in every string, newline too in commands; domain labels follow the rules `SetSiteAliases` uses; `build_dir` relative and clean; worker names unique; 256 KB limit; alias bombs bounded; `octane:` with a server other than octane is an error; round trip Parse(Marshal(f)) == f.

### Task 4: `mullion up`, `mullion init` and the panel card

**Files:** new `internal/app/projectup.go`, `internal/app/projectinit.go`, `internal/app/dotenv.go` (or reuse the existing `.env` helpers if there are any), `cmd/up.go`, `internal/config/config.go`, `internal/ui/project.go`, `internal/ui/project.js`, `internal/ui/index.html` (link flow), README, CHANGELOG, tests.

**Consumes:** Tasks 1, 3.

**Produces:**
- `config.Worker.FromFile bool` (`fromFile`), `config.Site.SetupHash string` (`setupHash`).
- `(a *App) PlanUp(dir string, opt UpOptions) (*UpPlan, error)` — reads only. `UpPlan{Site, Dir, Steps []UpStep, Commands []UpCommand, Notes []string, Hash string}`; `UpStep{ID, Title, Detail string}`. The hash covers the file's bytes and the whole plan.
- `(a *App) RunUp(ctx, plan *UpPlan, out io.Writer, progress func(string)) error`, in the spec's order.
- `UpOptions{Name string, SkipSetup, ForceSetup bool}`.
- `(a *App) ExportProjectFile(name string) (*projectfile.File, []string /*notes*/, error)`.
- Panel: `/api/project/file/{status,preview,create,plan,apply}`; `apply` takes the hash and answers with the new plan when it differs.

**Must hold (each with a test):** everything under "Rules" in the spec's section 2, and:
- The fresh-clone fixture: no server or dev server is started before the setup commands finish.
- A second `PlanUp` after a successful run has no steps and no commands.
- `.env` is created with mode 0600 from `.env.example`, keeps its other lines and comments, and is never touched when present.
- An engine already installed in another version is kept, with a note.
- No terminal and no `--yes` → refuses, having printed the plan.
- Loops that wait on installs use the existing install functions; tests replace them through function variables.

### Task 5: `internal/share` — gate, tunnel, process

**Files:** new `internal/share/{gate.go,rewrite.go,openpaths.go,login.go,cloudflared.go,state.go,serve.go,proc_windows.go,proc_other.go}` and tests.

**Produces:**
- `type Options struct { Site, SiteHost string; Secure bool; Upstream string /* loopback host:port of Caddy */; Password string; Open []string; Expires time.Time }`.
- `NewGate(Options) (*Gate, error)`; `(*Gate) ServeHTTP`; `(*Gate) SetPublicURL(string)`; `(*Gate) SetExpires(time.Time)`.
- `EnsureCloudflared(ctx, paths, progress) (exe string, err error)` — verified against the release's digest; follow `internal/frankenphp/install.go`.
- `Serve(ctx, paths, Options) error` — the whole life of one share.
- `State` files in `<Home>/shares/`, 0600 in a 0700 folder: `Load`, `List`, `Stop(paths, site)`, `Extend(paths, site, until)`, `Sweep(paths)`.

**Must hold (each with a test):** everything in the spec's section 3 "How it works", using a fake upstream and a fake `cloudflared` script. Load the security-and-hardening skill first. In particular: upstream host never from the request; hop-by-hop and incoming `X-Forwarded-*` headers replaced by the gate's own; the gate's cookie stripped upstream; signing key random per share; login form resistant to cross-site posts and open redirects; the 8-character minimum; lock-out can't be reset by rotating a spoofed header (the gate only trusts `Cf-Connecting-Ip` from its own tunnel; the global limit covers the rest); expired → 410 on every path including open ones; the rewrite handles split buffers, `\/`-escaped URLs, `http`→`https` scheme, gzip-only upstreams and HEAD; WebSocket upgrade works and is cut on expiry; pid files checked against the process name before any kill.

### Task 6: Share in the app, CLI, agent and panel

**Files:** new `internal/app/share.go`, `cmd/share.go`, `internal/ui/share.go`, `internal/ui/vendor/` or a small Go QR encoder of our own (no network), `internal/ui/project.js`, `internal/ui/index.html`, `cmd/agent.go`, `cmd/service.go`, `cmd/uninstall.go`, `cmd/link.go`, README, CHANGELOG, tests.

**Consumes:** Task 5.

**Produces:** `(a *App) StartShare(ctx, ShareInput) (ShareView, error)`, `Shares()`, `StopShare`, `ExtendShare`, `ShareWarnings(site) []string`, `ErrToolSite`; `/api/share/{info,start,stop,extend,list}`; the CLI from the spec; hidden `mullion share-serve`.

- The password reaches `share-serve` by stdin or environment, never argv.
- Tool sites refused by what they are (folder under Mullion's home, or the known tool names), not by name alone.
- The agent sweeps every minute. `stop`, unlink, rename and uninstall end shares.
- **Live check:** a fixture site only, served by a separate test server in the sandbox (never the user's Caddy or sites), shared for under two minutes: login, wrong password, open path, link rewriting, expiry, and killing the gate. Delete `cloudflared` afterwards.

### Task 7: Final review, verification and install

Whole-branch review on the strongest model plus a separate security review of Tasks 3–6; one fix wave. Then the controller: visual pass, back up the installed binary, install locally, check that the user's sites still answer, clean up.
