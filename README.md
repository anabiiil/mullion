<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/brand/mullion-logo-dark.svg">
    <img src="docs/assets/brand/mullion-logo.svg" alt="Mullion" width="264">
  </picture>
</p>

<p align="center">
  <strong>A zero-setup local development environment for Windows and macOS.</strong><br>
  PHP and Node projects on <code>.test</code> domains with trusted HTTPS, plus MySQL, PostgreSQL and MongoDB, all from one binary.
</p>

<p align="center">
  <a href="https://github.com/anabiiil/mullion/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/anabiiil/mullion?color=FF6B4A&label=release"></a>
  <img alt="Platforms: macOS and Windows" src="https://img.shields.io/badge/platforms-macOS%20%7C%20Windows-1C2333">
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/github/license/anabiiil/mullion?color=1C2333"></a>
</p>

<p align="center">
  <a href="https://anabiiil.github.io/mullion/"><b>Website &amp; docs</b></a> ·
  <a href="#install">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#command-reference">Commands</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

<p align="center">
  <img src="docs/assets/screenshots/hero.png" alt="The Mullion control panel showing linked sites as cards" width="900">
</p>

```
cd ~/code/shop       && mullion link   →  https://shop.test
cd ~/code/storefront && mullion link   →  https://storefront.test
```

For each project, Mullion picks the right PHP or Node version and serves
it on a `.test` domain with a padlock. It runs your frontend's dev server
for you and puts it to sleep when you stop using it. Commands, queue
workers, Git and a terminal for each project are all in one control panel.

## Why Mullion

- **One file, no dependencies.** You don't need Docker, a VM, Homebrew
  services or config files. `mullion setup` installs the whole stack into
  one folder (`~/.mullion` or `C:\Mullion`), and `mullion uninstall`
  removes it cleanly.
- **Backends and frontends are equal.** Laravel, Symfony and WordPress
  sit next to Nuxt, Next.js, Vue, React, Svelte and Astro. Each project
  gets its own domain and its own runtime version.
- **Opening the link starts the project.** Frontend dev servers start
  when you open their link and go to sleep when you're done.
- **Everything is visible.** You can see which process holds each port,
  which PHP and Node a folder gets and why, and run `mullion doctor` for
  a full diagnosis.

## Features

**Sites and domains**
- `mullion link` in any folder serves it at `https://<folder>.test`.
  Mullion detects the project type.
- Trusted local HTTPS through [Caddy](https://caddyserver.com) and its
  local certificate authority.
- Subdomain aliases (`api.shop.test`) and wildcards (`*.shop.test`),
  which use Mullion's built-in DNS server.
- The Sites page shows every project as a card with its framework,
  version, Git branch, domains and status, with search, filters and
  pinning.

**A page for every project**
- **Commands**: artisan, `bin/console`, Composer and npm scripts, run with
  live output. You can mark favorites.
- **Workers**: queue workers, the scheduler, Horizon, Reverb, Messenger or
  any custom command. Mullion supervises them and restarts them if they
  crash.
- **Packages**: search Packagist and npm, then install or remove
  packages.
- **Git**: diff, stage, commit, pull, push, branches, history and stashes.
- **Cache**: the project's own keys in Mullion's Redis (found from its
  `.env` prefix), a value preview, delete, "flush this project's cache",
  a live command monitor, and a one-click `.env` switch to Redis.
- **Performance**: per-route timings and budgets from the Watch data,
  saved baselines, a production-readiness check, a built-in load test,
  production-like mode, worker memory and leak detection, and (macOS) a
  PHP profiler with flame graphs.
- **Terminal**, **Domains** and **Settings** tabs.

**Runtimes**
- PHP versions side by side, set globally or per project. Extension
  toggles, a php.ini editor, and Composer.
- Node versions set globally, per project, or from `.nvmrc`, with an npm
  version picker for each one.
- Managed dev servers with wake-on-demand, idle sleep, and a switch
  between dev and build.

**Databases**
- MySQL/MariaDB, PostgreSQL, MongoDB, SQL Server and Redis, each
  installed, started and stopped on its own.
- phpMyAdmin, pgAdmin 4, mongo-express, Adminer and phpRedisAdmin,
  already connected.
- Backups and restore, with a backup offered before anything destructive.

**Apps**
- **Mullion.app** on macOS: a native window with window tabs. On
  Windows, the panel opens in its own app window, with a tray icon.
- Light and dark themes.

<p align="center">
  <img src="docs/assets/screenshots/project-git.png" alt="A project's Git tab: staged and unstaged changes with a side-by-side diff" width="820">
</p>

## Install

Download the latest release from
**[Releases](https://github.com/anabiiil/mullion/releases/latest)**: a
single file with nothing else to install.

### macOS (Homebrew)

```bash
brew tap anabiiil/tap
brew trust anabiiil/tap   # newer Homebrew versions ask for this once for third-party taps
brew install mullion
mullion setup
```

Or run one command, without Homebrew:

```bash
curl -fsSL https://raw.githubusercontent.com/anabiiil/mullion/main/install.sh | sh
```

Or download `mullion-<version>-darwin-arm64.tar.gz` (Apple Silicon) or
`-darwin-amd64.tar.gz` (Intel) from Releases, then:

```bash
tar -xzf mullion-*-darwin-*.tar.gz
xattr -c ./mullion   # clear the quarantine flag Gatekeeper puts on downloads
./mullion setup
```

### Windows (Scoop)

Mullion installs through [Scoop](https://scoop.sh), a package manager for
Windows. Open **PowerShell** (a normal window, *not* "Run as
administrator") and check whether you already have it:

```powershell
scoop --version
```

**If it says `scoop` is not recognized**, install Scoop first, then close
PowerShell and open a new window:

```powershell
Set-ExecutionPolicy -ExecutionPolicy RemoteSigned -Scope CurrentUser
Invoke-RestMethod -Uri https://get.scoop.sh | Invoke-Expression
scoop install git
```

Scoop needs Git to add buckets, hence the last line. Then install
Mullion:

```powershell
scoop bucket add mullion https://github.com/anabiiil/scoop-bucket
scoop install mullion
mullion setup
```

Update later with `scoop update` followed by `scoop update mullion`.

<details>
<summary><b>Scoop problems and their fixes</b></summary>

| You see | Do this |
|---|---|
| `scoop : The term 'scoop' is not recognized` | Scoop isn't installed, or this window was open before it was. Install it as above, then open a **new** PowerShell window. |
| `running scripts is disabled on this system` | `Set-ExecutionPolicy -ExecutionPolicy RemoteSigned -Scope CurrentUser`, then retry. |
| `Running the installer as administrator is disabled by default` | You opened PowerShell as administrator. Open a normal window and run the installer again. (Only if your account must be an administrator: `iex "& {$(irm get.scoop.sh)} -RunAsAdmin"`.) |
| `Git is required for buckets` | `scoop install git`, then run `scoop bucket add …` again. |
| `bucket 'mullion' already exists` | It's already added — go on with `scoop install mullion`. |
| `Couldn't find manifest for 'mullion'` | The bucket is missing or stale: `scoop bucket add mullion https://github.com/anabiiil/scoop-bucket`, or `scoop update`, then install again. |
| `mullion : The term 'mullion' is not recognized` after installing | Open a new terminal so it picks up the updated `PATH`. |
| An old version after a release | `scoop update`, then `scoop update mullion`. |

</details>

Don't want Scoop? Download `mullion.exe` from Releases, double-click it, and answer
**Run setup now?** with Y. Windows SmartScreen may warn about the
unsigned exe the first time: click **More info → Run anyway**.

### Upgrading

When a new release is out, the control panel puts a coral dot on
**Settings** (it checks GitHub at most every 6 hours). **Settings → About &
updates** shows your version, how Mullion was installed and the latest
release, with an **Upgrade** button that shows the upgrade's output as it
runs. From a terminal:

```bash
mullion upgrade           # asks first, then upgrades
mullion upgrade --check   # only check: exit code 0 = up to date, 10 = update available
```

Mullion upgrades the way it was installed: `brew update` + `brew upgrade
anabiiil/tap/mullion` for Homebrew, `scoop update` + `scoop update mullion`
for Scoop, or, for a downloaded binary, it downloads the release, checks
its SHA-256 and swaps the executable in place. Afterwards the background
agent, the Windows tray icon and the open panel restart on the new version
(Mullion.app quits and reopens by itself), so sites blip for a moment.
If the upgrade fails, the panel shows the command to run by hand.

### What setup does

`mullion setup` installs the following:

- It creates the install folder: `~/.mullion` on macOS, `C:\Mullion` on
  Windows.
- It downloads Caddy and puts `mullion` on your `PATH`.
- It installs the latest PHP (made the default), Composer, and Node LTS
  with npm.
- It installs MySQL, running on `127.0.0.1:3306` as `root` with no
  password.
- It serves phpMyAdmin at `https://phpmyadmin.test`.
- On macOS it puts **Mullion.app** in `/Applications`; on Windows it adds
  a desktop shortcut.

It asks for your password (or one UAC prompt) once, to trust the local
certificate and to edit the hosts file. If it finds another stack
(Laragon, XAMPP, a Homebrew service), it offers to take over and imports
that stack's databases first. Every finished step is skipped on a re-run,
so running setup again is always safe. **Open a new terminal
afterwards.**

## Quick start

```bash
cd ~/code/shop          # a Laravel app: public/ is detected
mullion link            # → http://shop.test
mullion secure          # → https://shop.test

cd ~/code/storefront    # a Next.js / Vite / Nuxt app
mullion link --secure   # → https://storefront.test (dev server managed for you)
```

Open the control panel with **Mullion.app** (macOS) or with:

```bash
mullion ui
```

Useful next steps:

```bash
mullion isolate 8.2                 # pin this project to PHP 8.2
mullion node isolate 20             # pin its Node version (or use .nvmrc)
mullion alias shop add api          # api.shop.test
mullion worker add shop --name Queue --kind queue \
  --command "php artisan queue:work --tries=3" --autostart
mullion run shop -- php artisan migrate
mullion postgres install            # PostgreSQL 17, initialized and running
```

## Sites and the project page

The **Sites** page shows every linked project as a card. Each card has
the framework and major version (Laravel, Symfony, WordPress, Nuxt,
Next.js, Vue, React, Svelte, Astro, …), the language, the package
manager, the PHP or Node version, the Git branch, and every domain the
site answers on. You can search, filter by Frontend, Backend or Pinned,
pin favorites, hide projects you rarely need (they keep working, under the
Hidden filter), copy a path, or show a project in Finder or Explorer. Open
several projects as tabs, or pop one out into its own window.

<p align="center">
  <img src="docs/assets/screenshots/sites-dark.png" alt="The Sites page in dark mode" width="820">
</p>

Click a project's name to open its page:

| Tab | What it does |
|---|---|
| **Commands** | Artisan / `bin/console` commands, Composer and npm scripts, with quick actions and favorites. Runs them with live output, or in a terminal for interactive ones. |
| **Workers** | Background processes that Mullion supervises: queue workers, `schedule:work`, Horizon, Reverb, Messenger, anything custom. Autostart with the stack; after a crash, a restart with backoff (1s → 60s); logs in `~/.mullion/logs/`. |
| **Packages** | Search Packagist and the npm registry, then install (optionally as dev) or remove. |
| **Git** | See [Git](#git). |
| **Terminal** | A shell in the project folder with the project's PHP and Node. |
| **Watch** | What the site does while you use it, live: requests, logs and exceptions, `dump()` output, and for Laravel queries (N+1, slow, duplicates), jobs, cache, events, views, HTTP calls and a per-request timeline. See [Watching a site](#watching-a-site). |
| **Domains** | Add subdomain aliases and the `*` wildcard; frontend sites can also change their dev-server port here. |
| **Settings** | PHP or Node version for this site, the server (PHP-FPM or FrankenPHP, with Laravel Octane), dev/build mode, HTTPS, the project file (`mullion.yml`), rename, and unlink. |

<p align="center">
  <img src="docs/assets/screenshots/project-commands.png" alt="A project's Commands tab running php artisan migrate:status" width="820">
</p>

### Server: PHP-FPM, FrankenPHP and Laravel Octane

A PHP site runs on the shared PHP-FPM by default. **Settings → Server**
(or `mullion server <site> frankenphp`) gives a site its own
[FrankenPHP](https://frankenphp.dev) server instead, on the PHP version
you pick. For a **Laravel** project, the same card has the **Octane**
controls (`mullion octane`), which run the app in memory so requests skip
booting Laravel. Other PHP projects get no Octane controls there (unless
they already run Octane in worker mode).

- **Install Octane.** While `laravel/octane` is missing, the card has an
  *Install Octane* button, or says why it can't (its Laravel is older than
  Laravel 10, its PHP older than 8.1, or there is no `composer.json`). It
  asks first, because it edits `composer.json` and `composer.lock`, runs
  `composer require laravel/octane` with the PHP the site uses, shows
  Composer's output as it runs (with Stop while Composer works), and then
  turns worker mode on. On a PHP-FPM site the same button also switches
  the site to FrankenPHP, and the Server choice stays locked while it
  runs. If you change the server meanwhile, your choice stays and the card
  says Octane is installed. If Composer fails, its message is shown as it
  is; if only the server step fails, the message says Octane is installed.
  A page opened (or reloaded) during the install picks it up again.
- **Worker mode** is the toggle that starts the site with
  `artisan octane:frankenphp`. With Octane installed on a PHP-FPM site,
  the card offers *Turn on worker mode*, which switches the site to
  FrankenPHP. Worker mode keeps the app in memory between requests, so a
  static property or a singleton that holds the request or the user leaks
  into the next request: bind per-request state as `scoped`, not
  `singleton`.
- **Auto reload** (on by default) starts Octane with `--watch`, so code
  changes show up on their own. FrankenPHP's own watcher does it, with no
  Node or chokidar; the folders it watches come from the project's
  `config/octane.php`. It needs Octane 2.11.0 or newer and a FrankenPHP
  with the watcher; the toggle shows off, with the reason, when it can't
  work, and also while production-like mode is on (the saved setting is
  kept).
- **Workers** is how many workers Octane runs, from 1 to 64 (default 2,
  because Octane's `auto` is twice the CPU cores, a lot of memory on a
  laptop with many sites). Auto reload and the worker count are saved
  even while worker mode is off. Changing them restarts the site's server
  when worker mode is on; editing the count sends one request once you
  stop typing.
- **Reload** (or `mullion octane reload <site>`) restarts the workers
  through the site's own FrankenPHP admin endpoint on loopback, so the app
  boots again from the files on disk without the site going down.

### Watching a site

The **Watch** tab (or `mullion watch <site> on`) shows what a PHP site
does while you click through it. It is off until you turn it on, per
project, and nothing leaves your computer. It has three levels:

- **Requests & logs** need nothing from the project: requests come from
  Caddy's access log for the site, logs from `storage/logs/*.log`
  (`laravel.log` and the daily `laravel-YYYY-MM-DD.log`). Exceptions are
  grouped, with their stack trace; click any `file:line` to open it in
  your editor (VS Code, Cursor, PhpStorm, Zed or Sublime Text — pick one
  in the tab's settings, or let Mullion find it).
- **Dumps** sends `dump()` and `dd()` to the Dumps tab, instead of the
  page or as well as it.
- **Deep** (Laravel 10, 11 and 12) records queries, with N+1 (the same
  query 5+ times from one line), duplicate and slow (100 ms+) flags, jobs,
  cache, your app's events, views, `Http::` calls and log messages, and
  links them into a timeline per request. Click a request to see it.

Dumps and Deep work without a Composer package. Mullion loads a small
PHP file before the site's code with `auto_prepend_file`, which Caddy
passes as `PHP_VALUE` to PHP for this site only; php.ini doesn't change.
The file hooks into Laravel once the app exists. If anything in it
fails, it stays quiet rather than break the app. Queue workers on the
Workers tab and commands on the Commands tab load it too (through
`PHP_INI_SCAN_DIR`); running workers restart when you turn it on or off.
The Terminal tab's shells don't. On Windows, php-cgi ignores per-site
`PHP_VALUE`, so while any site is watched Mullion restarts php-cgi with
an extra ini scan dir that loads the file for every site; for sites
you're not watching it returns straight away. When the last site stops
watching, php-cgi restarts without it.

Events are written to `~/.mullion/watch/<site>/events.jsonl` (20 MB, then
rotated once). Passwords, tokens, API keys, cookies and authorization
headers are redacted. **Clear** empties the list; **Pause** stops it
scrolling.

```sh
mullion watch blog on                       # requests, logs, dumps and deep
mullion watch blog on --basic               # requests & logs only
mullion watch blog tail --type queries,exceptions
mullion watch blog off
```

#### Explaining slow queries

Every query in the Watch tab has an **Explain** button (highlighted on
slow, N+1 and duplicate queries). It shows why the query is slow and
what to change:

- **Findings**, most serious first, each with the why and a fix — full
  table scans, a missing or unused index, low selectivity, rows read
  versus rows returned, filesort and temporary tables, sorts or hashes
  spilling to disk, `LIKE '%term'`, functions around a column
  (`whereDate`, `LOWER(email)`), `OR` across different columns, a string
  column compared with a number, `SELECT *` on wide tables,
  `ORDER BY RAND()`, deep `OFFSET`s, correlated subqueries, and N+1 with
  the relation to eager-load.
- **Suggested indexes** as `CREATE INDEX` and as a Laravel migration
  (`$table->index([...])`), built from the WHERE's equality columns, then
  one range column, then the ORDER BY. No suggestion when an existing
  index already starts with those columns. On SQL Server the optimizer's
  own missing-index hint is used.
- **The plan** (MySQL/MariaDB's classic table, PostgreSQL's node tree,
  SQLite's query plan, SQL Server's operators), the indexes of the
  tables involved, and the raw JSON or XML.

Mullion connects with the project's `.env` (`DB_CONNECTION`, `DB_HOST`,
`DB_PORT`, `DB_DATABASE`, `DB_USERNAME`, `DB_PASSWORD`, `DB_URL`) and runs
the explain through the site's own PHP, so every driver and its quoting
work as in the app. A query recorded on another connection name is
explained with those same settings, and the panel says so. It only reads
plans: plain `EXPLAIN`, `EXPLAIN QUERY PLAN` and SQL Server's
`SHOWPLAN_XML` don't run the statement, and only `SELECT`, `UPDATE`,
`DELETE` and `INSERT … SELECT` are accepted. **Analyze (runs the query)**
is there for `SELECT`s only (MySQL 8.0.18+ `EXPLAIN ANALYZE`, MariaDB
`ANALYZE FORMAT=JSON`, PostgreSQL `EXPLAIN (ANALYZE, BUFFERS)`); it runs
in a read-only transaction that is rolled back, with a 15-second limit.
Bindings redacted when recorded are replaced with a neutral value, and
the panel notes the plan may differ slightly.

Turn on **Auto-explain slow queries** in the Queries tab to explain each
distinct slow query once per session and badge its rows with what's
wrong.

```sh
mullion watch blog explain "select * from posts where user_id = ?" --bindings '[42]'
mullion watch blog explain "select * from users order by created_at desc limit 20" --analyze
mullion watch blog explain "…" --json      # the whole result, for scripts
```

### Performance

The **Performance** tab (or `mullion perf <site> …`) answers "is this
fast, and is it ready for production?" Everything runs on your computer
against your local copy.

- **Routes.** Every request the Watch tab saw, grouped by route —
  Laravel's own route (`/posts/{post}`, with its name) when Deep is on,
  else the path with ids and UUIDs folded into `{id}`. Per route: count,
  average, p50/p95/p99, queries (average and max), query time, peak
  memory, error rate and N+1 requests, plus a sparkline of the recent
  durations; sort by any column. It covers about the last 5,000 requests.
  **Budgets** (p95 300 ms, 30 queries, 64 MB by default; change them per
  site) highlight the routes over them and say why. **Save baseline**
  keeps a snapshot; **Compare with baseline** shows what changed, with
  regressions (+20% or more) first. **Reset stats** starts the table
  over without touching the Watch tab's history. Needs Watch on (Deep
  for queries, memory and route names).
- **Profiler (macOS).** `mullion profile <site> on` (or Performance →
  Profiler) builds SPX for the site's PHP once and profiles that site's
  requests: on request, the next N, matching paths, or all. You get flame
  graphs and the slowest functions; `mullion profile <site> show latest`
  prints them in the terminal. Off by default and free when off. Not
  available on Windows yet.
- **Readiness.** **Check** audits the project and lists what to change,
  most serious first, each with why and the exact fix (a snippet, the
  ini lines or a command — **Run fix** runs safe ones in the Commands
  tab; **Simulate** only explains what a command like `artisan optimize`
  would freeze in development). It looks at `APP_DEBUG`, `APP_ENV`,
  `LOG_LEVEL`, `APP_KEY`, `QUEUE_CONNECTION=sync` and file/database/array
  session and cache drivers (judged from `.env.production` when the
  project has one — Mullion can't see your server — else as reminders
  from `.env`); whether `config:cache`/`route:cache` would work (`env()`
  outside `config/`, two routes with one name, closures, an app that
  doesn't boot); dev packages in `require` (Debugbar, Telescope
  without a gate…); Composer's autoloader settings; `Model::shouldBeStrict()`;
  OPcache (on, memory, `max_accelerated_files` versus the project's PHP
  file count, production settings); PHP end of life; the database schema
  through the `.env` connection, read-only (foreign keys and `*_id`
  columns without an index, tables without a primary key, big tables
  without a secondary index); the N+1 and slow queries Watch saw (with
  **Explain**); and an existing frontend build (JS/CSS size and gzip
  size, the largest chunks, unminified files, shipped source maps,
  images over 300 KB). **Ignore** hides a finding for this site.
- **Load test.** Built in — no tool to install. Pick the URL (or a route
  from the table), method, concurrency (1–200), a duration (5 s–2 min)
  or a request count, a warm-up, and optional headers or a session
  cookie copied from the browser. It streams requests per second,
  p50/p95/p99, min/max, status codes, errors and a latency histogram,
  and keeps every result, each compared with the previous one on the
  same URL. It only targets the site's own hosts (or its dev server on
  localhost), trusts Mullion's local certificate authority, keeps a
  sleeping dev server awake, and runs against your local database.
- **Production-like mode.** For PHP sites Caddy passes
  `APP_ENV=production` and `APP_DEBUG=false` to PHP (Laravel reads them
  before `.env`, which stays untouched; when the project has a
  `.env.production`, `APP_ENV` is left alone, since Laravel would load
  that file — production's settings — instead), OPcache stops checking
  file timestamps for the site (other sites on the same php-fpm keep
  theirs; on Windows, where one php-cgi serves all sites, OPcache is left
  as configured), fingerprinted `/build/assets` get a year-long
  `Cache-Control`, and optionally `php artisan optimize` caches config,
  routes, views and events. Frontend sites serve their production build,
  compressed, with long cache headers. A banner says it's on: code
  changes don't show until you turn it off (which undoes everything,
  `optimize:clear` included) or reset OPcache. Run a load test in both
  modes to see the difference.
- **Workers.** Memory and CPU of each running worker's process tree,
  measured every 10 seconds while the panel is open (the last hour is
  kept), with a sparkline on the Workers tab too, restarts, the last
  exit, and a **possible leak** warning when memory has climbed steadily
  for 10+ minutes without dropping. For Laravel queue workers it reads
  the worker's log: per job class, runs, failures, average and slowest
  time, and jobs that keep failing, with `queue:failed` and **Retry all
  failed** buttons.

```sh
mullion perf blog routes                 # the route table (--save <name>, --compare <name>)
mullion perf blog check                  # the readiness audit (--json, --all)
mullion perf blog load /posts -c 20 -d 30s -H "Cookie: laravel_session=…"
mullion perf blog prod on --optimize     # production-like mode; prod off undoes it
mullion perf blog workers                # worker memory, leaks, queue jobs
```

### Frontend dev servers

Link a project that has a `dev` script and Mullion runs it for you with
npm, pnpm or yarn, picked from the lockfile. It installs
dependencies on the first run and proxies the domain to the dev server,
with HMR and websockets working.

- **Wake on demand.** Opening the link of a stopped site shows a short
  *Starting…* page, then your app. If the server fails to start, the page
  shows the real error and the end of the log.
- **Idle sleep.** A site with no open tab sleeps after 2 minutes. A site
  with an idle open tab sleeps after 10 minutes; requests and code edits
  reset that clock. Change both (or turn sleeping off) in Settings →
  Frontend dev servers or with `mullion dev idle --no-tab 5m --with-tab
  30m` / `--never`; a site can have its own limits on its Settings tab
  (`mullion dev idle --site <name> …`).
- **Dev or build.** `mullion serve build` serves the last production
  build instead, and builds it if there isn't one yet.

### The project file: `mullion.yml`

A `mullion.yml` in the project says what it needs on a developer's
machine. Commit it; a teammate who clones the project runs `mullion up`
and gets the same setup.

```yaml
version: 1
name: shop                # default: the folder's name
php: "8.4"                # a branch or a full version
node: "22"
server: octane            # fpm | frankenphp | octane
octane:
  workers: 2
  watch: true
https: true
domains: [api, "*"]       # subdomains of the site
database:
  engine: mysql           # mysql | postgres | mongodb | sqlserver
  version: "8.4"
  name: shop
services: [redis, mail]
workers:
  - name: Queue
    command: php artisan queue:work
    autostart: true
setup:                    # run once, in order, by mullion up
  - composer install
  - npm ci
  - php artisan migrate
```

Every key but `version` is optional; `type` (php, node, static) and
`build_dir` (static sites) exist too. An unknown key is an error that
names it and its line. There is no password field: the file never
carries secrets.

**`mullion up`** (in the project or a subfolder) compares the file with
this machine and prints the plan, with every command the file would run
in full, then asks once. It installs the PHP and Node versions, links the
site (or updates its versions, HTTPS, domains and build folder), installs
and starts the database and creates it, installs and starts Redis and
Mail, creates `.env` from `.env.example` with this machine's `DB_*`,
`REDIS_*`, `MAIL_*` and `APP_URL` values (and a new `APP_KEY` for
Laravel), runs the setup commands with live output, and only then starts
FrankenPHP or Octane, the dev server and the workers. On a fresh clone
there is no `vendor/` or `node_modules/` yet, so nothing that needs them
starts before the setup commands are done.

- Run it again and it does nothing and asks nothing when nothing changed.
  The setup commands run once per list; a changed list is shown and asked
  for again (`--setup` runs it anyway, `--skip-setup` leaves it out).
- The file comes from a repository, so nothing in it runs on link, on
  opening the panel or from the agent. Worker commands enter Mullion only
  through an approved `up`; a later edit of the file does nothing until
  the next one. Without a terminal, `up` needs `--yes`. Hidden characters
  in commands are refused.
- It never fights the machine: Mullion runs one MySQL for all projects,
  so another installed version is kept (and said so); nothing is
  switched, uninstalled or dropped. An existing `.env` is never edited;
  its differences are listed.
- Workers from the file are marked: `up` updates them and removes the
  ones that left the file. Workers you added by hand are never touched;
  when one already runs the same command, the file's is not added beside
  it (the plan says so).
- The plan names what it replaces (`PHP 8.3.1 → 8.4.1`, `domains: api
  (removes admin)`), says when the project's database exists already
  (the setup commands then work on it), lists the values the new `.env`
  gets (passwords hidden), and shows what the dev server will run from
  `package.json` (`npm install`, `npm run dev` and the script's text).
- A Node site whose dev server already runs is paused while the setup
  commands change its dependencies, then started again. Setup commands
  have no time limit; Ctrl+C (or Stop in the panel) ends them and what
  they started.
- A step that fails stops the run; running `up` again continues and
  finishes what the stopped run left (only what that run did). After
  starting FrankenPHP, Octane, the dev server or workers, `up` checks
  that they really run and shows the log when they don't.
- While `up` runs, opening the site shows a "being set up" page instead
  of starting its dev server, and upgrading Mullion, updating or
  removing PHP and Node, and unlinking or renaming the site wait for it.

**`mullion init`** writes `mullion.yml` from a linked site's current
state: PHP branch, Node major, server, HTTPS, domains, workers, the
database and services its `.env` points at, and setup commands suggested
from the project. A worker that looks like it carries a secret is left
out unless you confirm. It never replaces a file without `--force`.

In the panel, **Settings → Project file** shows whether the site matches
its `mullion.yml`, lists the differences with an **Apply** button (the
same plan, every command in full, and if the file or the machine changed
since, the new plan instead of running), shows an invalid file's error
with its line, or offers **Create mullion.yml** with a preview. Linking a
folder that has a `mullion.yml` offers to review it; it is never applied
on its own (a Node site linked that way waits with its dev server paused
until Apply, or until you open it).

### Sharing a site

**Share** on the project page (or `mullion share` in the project folder)
puts the site on a temporary public link, for a client, a phone or a
webhook. It uses a Cloudflare quick tunnel, so no account is needed, and
Mullion keeps the password and the time limit on this machine:

1. Pick how long the link works (30 minutes, 1 hour, 4 or 8 hours; the
   CLI takes any `--for` up to 24 hours) and keep the generated password
   (16 characters) or type your own (8 or more).
2. The project page then shows the link, the password behind a
   **Reveal** button, a QR code of the link (not the password) for a
   phone, a countdown, **Copy**, **Extend** and **Stop**. The site card,
   its tab and the Overview page show that it is shared.

Visitors see a small "Shared from Mullion" login page that doesn't name
the site, type the password once, and then use the site normally. The
site's own links (`https://shop.test/...`) are rewritten to the public
address. The share ends at its time even if the laptop slept, and with
**Stop** on its card, `mullion share stop`, the panel's or tray's Stop
or `mullion stop`, unlinking or renaming the site, turning its HTTPS on
or off, switching a frontend site between dev server and build, turning
production-like mode on or off, a `mullion up` that changes its HTTPS or
build folder, changing the TLD, or uninstalling Mullion. The terminal
and the panel say "The public link was ended" when a change did that.
A share can't start while `mullion up` sets the site up. It does not come back
after the computer restarts (`mullion restart` keeps it running).

**Everything in the site's web root is shared**, not only the pages you
link to: every file Caddy would serve you, linked folders included.
Laravel sites serve `public/`, but a static site or a PHP site without
`public/index.php` serves the project folder itself. The share refuses
any path with a name starting with a dot (`.env`, `.git`) except
`/.well-known/`, and before starting Mullion lists the files in the web
root that are usually private (`.env`, `.git`, `*.sql`, `*.sqlite`,
keys, backups) and asks you to confirm (`--accept-exposed-files`).
Mullion's own folder and your home folder can't be shared, nor a web
root with a top-level link into Mullion's folder; a link leading out of
the project is pointed out. Cloudflare decrypts the traffic on its way
through, so it can see the pages and the password.

- **Webhooks:** list exact paths, or `/prefix/*`, that skip the password
  (`--open /stripe/webhook`). `/*` is refused. On WordPress, Drupal and
  Yii sites, which choose the page from the query string, an open path
  opens every public page, so Mullion asks you to confirm
  (`--accept-open-path-risk`).
- **Refused:** Mullion's own tools (phpMyAdmin, Adminer, phpRedisAdmin,
  mongo-express, pgAdmin): they are logged in to your databases.
- **Warned first:** `APP_DEBUG=true` in `.env` (error pages would show
  your code and configuration), Symfony's `APP_ENV=dev` and WordPress's
  `WP_DEBUG` display, a frontend site served by its dev server (which
  hands out the source), and a running Vite dev server on a Laravel site
  (`public/hot`), whose assets only load on this machine: run `npm run
  build` and stop the dev server first.
- **Limits:** Cloudflare's quick tunnels carry 200 requests at a time
  and no Server-Sent Events. The app sees the visitor's address in the
  `Cf-Connecting-Ip` header; any local program could send that header
  too, so use it for logs and rate limits, not as proof. The app's own
  logins and sessions still apply behind the password. Aliases
  (`api.shop.test`) aren't reachable through the link, and links to them
  aren't rewritten.
- **Your own password:** `--password=VALUE` sits in the command line,
  where your shell history and other users of the computer can read it
  until the link is ready; `--password` alone asks for it without
  showing it (or reads standard input).
- The first share downloads `cloudflared` (about 20 to 55 MB, checked
  against its published SHA-256) into `~/.mullion/cloudflared`. Your own
  `~/.cloudflared` is never read or written. The password is kept, in a
  file only you can read, only while the share runs.

```sh
mullion share                        # this folder's site, 1 hour, generated password
mullion share shop --for 4h --open /stripe/webhook
mullion share list                   # what is shared, until when
mullion share extend shop --by 1h    # at most 24 hours from now
mullion share stop shop              # or --all
```

## Terminal

The built-in terminal (xterm.js) has tabs and opens in the project folder
with the project's own PHP, Node and Composer first on `PATH`, even when
the project is pinned to a version other than the global one. As you
type, it suggests paths, commands, npm and Composer scripts, artisan
commands, and Git branches; Tab or Enter accepts a suggestion. In
Settings you choose where terminals open: the Terminal page, a separate
window, or the project page.

<p align="center">
  <img src="docs/assets/screenshots/terminal-dark.png" alt="The built-in terminal suggesting artisan commands" width="820">
</p>

### Mullion Terminal (optional)

[Mullion Terminal](https://github.com/anabiiil/mullion-terminal) is a
standalone terminal app with tabs, a folder sidebar, learned command
suggestions and open-in-editor buttons. On first launch the panel asks
which terminal you want; pick Mullion Terminal and it downloads and
installs it for you (about 100 MB). After that, the panel's Terminal
buttons open the project folder as a new tab in Mullion Terminal. Switch
back, install, or update it under Settings → Terminal. The Terminal tab
on a project's page always uses the built-in terminal, and commands the
panel types for you (Composer, artisan) still run there.

```bash
mullion terminal install   # install or update it, and make it your terminal
mullion terminal myapp     # open a site (or a folder) in it
```

It is built for Apple-silicon Macs and 64-bit Windows.

## Git

Every project has a Git tab. It covers:

- **Status and diff**: staged, unstaged and untracked files, a
  side-by-side diff, and stage/unstage/discard for single files or all of
  them.
- **Committing**: commit or amend, or "Commit & Push" in one step.
- **Syncing**: fetch, then pull by merge, rebase or fast-forward only.
  Push, publish a new branch, or push with `--force-with-lease`.
- **Branches, history and stashes**: create, switch and delete branches;
  browse history; manage stashes.
- **Conflicts**: a banner appears during a merge or rebase with
  conflicts, with the actions to continue or abort.

Pushing over SSH uses your normal Git and SSH setup (see
[FAQ](#faq--troubleshooting) if your key has a passphrase).

## Databases and backups

The Database page has a tab for each engine. Each engine installs,
starts and stops independently, and an engine you stopped stays stopped.

| Engine | Default | Admin tool | CLI |
|---|---|---|---|
| MySQL (or MariaDB) | 8.4 LTS on `127.0.0.1:3306`, user `root` | phpMyAdmin at `https://phpmyadmin.test` | `mullion mysql`, `mullion db`, `mullion mariadb` |
| PostgreSQL | 17 on `127.0.0.1:5432`, user `postgres` | pgAdmin 4 (a server is registered already) | `mullion postgres` (`pg`) |
| MongoDB | 8.0 on `127.0.0.1:27017` | mongo-express at `https://mongo.test` | `mullion mongo`, `mullion mongo-express` |
| SQL Server | 2025 Developer on `127.0.0.1,1433`, user `sa` | Adminer at `https://adminer.test` | `mullion mssql`, `mullion adminer` |

- **Backups.** The panel's **Back up now** button, or `mullion mysql
  backup`, `mullion postgres backup` and `mullion mongo backup`, write a
  timestamped folder. On macOS the default folder is `~/.mullion-Backups`, outside the install
  folder so it survives an uninstall; you can change it in Settings.
  Restore or delete backups from the panel, or use
  `mullion <engine> restore`.
- **Uninstalling** an engine offers a backup first. Switching MySQL
  versions migrates your databases automatically.

### SQL Server

Mullion installs Microsoft SQL Server 2025, Developer edition, which is
free for development and testing but not for production. Installing it
means accepting Microsoft's license terms.

- **macOS.** SQL Server has no Mac build, so Mullion runs Microsoft's
  official Linux container (`mcr.microsoft.com/mssql/server:2025-latest`)
  under [OrbStack](https://orbstack.dev). If OrbStack is missing, the SQL
  Server tab (or `mullion mssql orbstack install`) offers to install it.
  OrbStack's first launch opens its own setup window and may ask you to
  approve its helper. The data lives in the Docker volume
  `mullion-mssql`. On Apple Silicon the image runs through Rosetta, which
  works but isn't officially supported by Microsoft.
- **Windows.** A native named instance, `MULLION`, installed with
  Microsoft's setup (about 1.5 GB, one administrator prompt, 10–20
  minutes). It runs as the `MSSQL$MULLION` service on a fixed port.
- **Connecting.** Use login `sa` with the generated password (the panel
  has a copy button, or run `mullion mssql password --show`). The tab
  shows a ready-to-paste Laravel `.env` block (`DB_CONNECTION=sqlsrv`).
  PHP needs the SQL Server extension: use the tab's **Enable it now**
  button, or PHP → Extensions.
- **Backups** are `.bak` files, one per database. Use
  `mullion mssql backup` / `restore <file.bak|folder> [database]`, or
  the panel.

<p align="center">
  <img src="docs/assets/screenshots/database-postgres.png" alt="The PostgreSQL tab: server status and databases" width="820">
</p>

## Redis

The Database page's **Redis** tab (and `mullion redis`) runs a Redis
server for cache, sessions and queues on `127.0.0.1:6379`, no password.

- **Where it comes from.** On macOS `mullion redis install` downloads the
  latest stable source from `download.redis.io`, checks it against the
  SHA-256 published in [redis/redis-hashes](https://github.com/redis/redis-hashes),
  and builds just `redis-server` and `redis-cli` with the Xcode Command
  Line Tools (about a minute; no Homebrew, no TLS, no modules). If the
  tools are missing you are told to run `xcode-select --install`. Redis
  has no official Windows build, so on Windows Mullion downloads the
  portable MSYS2 build from
  [redis-windows/redis-windows](https://github.com/redis-windows/redis-windows)
  (compiled from the official sources; a plain zip, no installer, no
  service, no admin rights), checked against GitHub's SHA-256. Redis 8 is
  licensed RSALv2 / SSPLv1 / AGPLv3 at your choice.
- **Dev defaults** (`~/.mullion/redis/redis.conf`, rewritten on start):
  loopback only, 16 databases, RDB snapshots to `~/.mullion/redis/data/dump.rdb`
  within 5 minutes of a write and on every stop (no AOF), and
  `maxmemory 512mb` with `noeviction` — past the cap writes fail loudly
  instead of silently dropping queued jobs or sessions.
- **The tab** shows status, memory, keys per database, ops/sec and the
  hit rate, start/stop/restart, flush one database or all of them,
  backup and restore (`dump.rdb`, kept in the backups folder), and the
  Laravel `.env` block (`REDIS_CLIENT=phpredis`, `REDIS_HOST`,
  `REDIS_PORT`, `REDIS_PASSWORD=null`, `CACHE_STORE=redis` —
  `CACHE_DRIVER` on Laravel 10 and older — `SESSION_DRIVER=redis`,
  `QUEUE_CONNECTION=redis`). It warns when the global PHP lacks the
  `redis` extension (built into the macOS builds; on Windows one click
  fetches it from PECL).
- **phpRedisAdmin** at `https://redis.test` — a PHP web UI served by
  Mullion's PHP like Adminer, with its Predis dependency installed
  without Composer. Each database row's **Show** opens it there.
- **A project's Cache tab** reads the project's `.env` — `REDIS_HOST`,
  `REDIS_PORT`, `REDIS_DB`/`REDIS_CACHE_DB`, `REDIS_PREFIX`,
  `CACHE_PREFIX` and `APP_NAME` (Laravel's default prefixes are
  `<app_name>_database_` and `<app_name>_cache_`, or the dashed form a
  Laravel 12 published config uses) — and lists only that project's keys
  (SCAN with MATCH, never `KEYS *`) with type, TTL and size, a bounded
  value preview, delete, and **Flush this project's cache** (SCAN +
  UNLINK of the cache prefix only). **Live monitor** streams the
  project's commands (Redis MONITOR, filtered to its prefix and
  databases) and stops by itself after 1-30 minutes. **Use Redis in this
  project** shows the `.env` diff, lets you pick the lines, and saves the
  old file as `.env.mullion-backup` first.
- `mullion redis install|uninstall [--keep-data]|start|stop|restart|status|cli|flush [--db N]|backup|restore <file>|env|open`.
  Redis starts with the stack, stays stopped after `mullion redis stop`,
  shows in `mullion status`, `mullion doctor` and on the Ports page
  (`mullion port set redis <port>`).

## Mail

The **Mail** page runs [Mailpit](https://mailpit.axllent.org/) (MIT), a
local SMTP server that catches every email your apps send and keeps it in
an inbox instead of delivering it — a local Mailtrap. Install it from the
page or with `mullion mail install` (a ~10 MB download from Mailpit's
GitHub releases).

- **Connect your app.** SMTP on `127.0.0.1:1025`, no TLS, any username
  and password. `mullion mail env` (or the page's copy button) prints the
  Laravel `.env` block — `MAIL_MAILER=smtp`, `MAIL_HOST=127.0.0.1`,
  `MAIL_PORT=1025`, `MAIL_USERNAME=null`, `MAIL_PASSWORD=null`,
  `MAIL_SCHEME=null` (Laravel 11+) and `MAIL_ENCRYPTION=null` (Laravel
  10 and older). The page also has a nodemailer snippet and the plain
  SMTP settings.
- **Read mail** on the page (the newest 50 messages, refreshed every few
  seconds, with an unread count on the sidebar) or in Mailpit's own UI at
  `https://mail.test`. A message opens with its HTML (sandboxed), text,
  headers and source, plus Mailpit's **HTML compatibility** and **link**
  checks. Spam scoring needs a SpamAssassin server, which Mullion
  doesn't run.
- **Send a test email** from the page (HTML and/or text, attachments) or
  with `mullion mail send --to you@example.test --subject Hi --html
  mail.html --attach file.pdf`.
- **Catch PHP `mail()`.** The toggle (or `mullion mail catch-php on`)
  sets `sendmail_path` to Mailpit's `sendmail` in every installed PHP's
  php.ini — on Windows `SMTP`/`smtp_port` — including versions installed
  later. Turning it off restores the previous values.
- **Release to a real inbox (optional).** Set up a relay on the page
  (host, port, STARTTLS/TLS, login, an allowed-recipients pattern) and
  each message gets a **Release…** button that delivers that one message
  through it. Nothing ever goes out otherwise. The relay settings are
  stored in `~/.mullion/mailpit` with owner-only permissions.
- **Ports.** SMTP 1025 and inbox 8025 by default; move them on the Ports
  page or with `mullion port set mail-smtp|mail-ui <port>`.
- `mullion mail start|stop|restart|status|open|clear`, and `mullion mail
  uninstall [--keep-mail]`. Mail starts with the stack, stays stopped
  after `mullion mail stop`, and shows in `mullion status` and `mullion
  doctor`. Mailpit keeps up to 1,000 messages and drops the oldest.

## PHP and Node

- **PHP:**
  - `mullion php install 8.3`, `mullion use 8.4` for the global version,
    or `mullion isolate 7.4` for one project.
  - Each version runs its own FastCGI worker on its own port (8.3 → 9083).
  - **Patch updates** (security fixes): `mullion php install 8.4` always
    takes the newest 8.4.x. To move an installed version to the newest
    patch of its branch, run `mullion php update 8.4` (or `mullion php
    update` for every outdated version; `--keep-old` keeps the old patch;
    `--check` exits 10 when updates exist). `mullion php list` and the
    PHP page show `update: 8.4.x` (tagged *security* when php.net marked
    a release in between as one), and the sidebar's PHP item gets a dot.
    An update installs the new patch, copies the old php.ini over —
    extensions, OPcache, limits, Mail's `sendmail_path` — re-pointing the
    lines that reference the old version's folder (on macOS the LDAP and
    SQL Server modules are rebuilt for the new patch; on Windows PECL
    DLLs are carried over), checks the new PHP starts cleanly, then moves
    the global version, the sites pinned to the old patch and their
    workers over and removes the old patch. If anything fails before the
    switch, the old version is left exactly as it was. Typing a branch
    you already have at an older patch into the install box offers the
    update instead of a second install.
  - Extensions: Windows toggles any extension and downloads PECL ones
    (`mullion php ext get redis`). The macOS builds are static, from
    [static-php.dev](https://static-php.dev), with the common extensions
    compiled in; OPcache and APCu can be toggled.
  - On macOS the LDAP extension is built from source when a version is
    installed. This needs the Xcode Command Line Tools.
  - The php.ini editor covers memory limit, upload and post size,
    execution and input time, input vars, errors, timezone, and OPcache
    timestamps. Use it in the panel or with `mullion php ini set
    memory_limit 512M`.
  - **OPcache** card per version (and `mullion php opcache [v] [--on|--off]
    [--cli on|off] [--jit off|tracing|function] [--status] [--reset]`):
    on/off for sites and the CLI, JIT mode and buffer, memory, max files,
    timestamp validation and frequency, plus the live hit rate, memory
    and cached scripts read from that version's running php-fpm/php-cgi
    (not the CLI). New installs get OPcache on with
    `validate_timestamps=1`, `revalidate_freq=0` (edits show on the next
    reload) and JIT off. On Windows the `zend_extension=opcache` line is
    managed for you (PHP 8.5+ has OPcache built in). On macOS the static
    builds include extensions (swoole, opentelemetry) that make PHP turn
    the JIT off; the card says so.
- **Node:**
  - `mullion node install 22`, `mullion node use 22`, or
    `mullion node isolate 20`.
  - `node`, `npm` and `npx` resolve for each folder: the project's pinned
    version, then `.nvmrc`, then the default.
  - `mullion node which` explains why a folder gets its version.
  - `mullion node npm 10 22` changes the npm version inside a Node
    install.
  - Dev servers and project commands trust Mullion's local CA
    (`NODE_EXTRA_CA_CERTS`).

## Ports, SSL and wildcard DNS

The **Ports & SSL** page (`mullion ports`) lists every port Mullion uses,
whether it's listening, and which process holds it, and it flags
conflicts. From that page (or the CLI) you can:

- **Change ports**: move a database (`mullion port set postgres 5433`) or
  a dev server (`mullion port dev storefront 3005`), with conflict
  detection.
- **Manage certificates**: re-trust the local CA (`mullion ssl trust`),
  export it for Firefox, phones or VMs (`mullion ssl export ca.crt`), or
  switch every site to HTTPS (`mullion ssl all on`).
- **Turn on wildcard DNS** with `mullion dns on`. This is needed only for
  `*` aliases, because the hosts file can't do wildcards. On macOS it adds
  `/etc/resolver/<tld>`, which points at Mullion's DNS server on port
  53535. On Windows it adds an NRPT rule for `.<tld>`, which needs port
  53 free.

<p align="center">
  <img src="docs/assets/screenshots/ports-dark.png" alt="The Ports & SSL page in dark mode" width="820">
</p>

## Command reference

Run `mullion <command> --help` for flags and examples. The
[CLI reference](https://anabiiil.github.io/mullion/docs/cli.html) on the
website has the full help text.

| Command | What it does |
|---|---|
| `mullion setup` | First-time setup: PATH, Caddy, latest PHP + Composer + Node LTS + MySQL + phpMyAdmin |
| `mullion start` / `stop` / `restart` / `status` | Control the whole stack / show what's running |
| `mullion ui` | Open the control panel |
| `mullion app` | Install Mullion.app into Applications (macOS) |
| `mullion doctor` | Diagnose the whole stack (paste the output when reporting a problem) |
| `mullion upgrade` | Upgrade to the latest release (`--check` only checks; exit code 10 = update available) |
| `mullion link [name]` | Serve the current directory at `<name>.test` (`--secure`, `--php`, `--build`, `--dir`) |
| `mullion unlink` / `links` / `rename [old] <new>` | Remove, list or rename sites |
| `mullion up [--yes] [--dry-run] [--skip-setup] [--setup] [--name n]` | Set the project up as its `mullion.yml` says: prints the plan with every command in full, asks once, then applies it (see [The project file](#the-project-file-mullionyml)) |
| `mullion init [--force]` | Write `mullion.yml` from the site linked to this folder |
| `mullion share [site] [--for 1h] [--password[=…]] [--open /path] [--accept-open-path-risk] [--accept-exposed-files] [--no-qr]` | Share a site through a temporary, password-protected public link (see [Sharing a site](#sharing-a-site)) |
| `mullion share list` / `share extend [site] [--by 1h]` / `share stop [site] [--all]` | List shares, give one more time (24 hours from now at most), or end them |
| `mullion secure` / `unsecure [name]` | HTTPS with a locally-trusted certificate / back to HTTP |
| `mullion alias <site> add\|remove\|list [sub]` | Extra subdomains (`api.shop.test`), or `*` for all |
| `mullion dns on\|off\|status` | Wildcard DNS for `*.<tld>` |
| `mullion tld [tld]` | Show or change the domain suffix for all sites |
| `mullion serve dev\|build [name]` | Choose what a frontend domain serves |
| `mullion dev start\|stop\|restart [name]` | Control a site's managed dev server |
| `mullion dev idle [--no-tab 5m] [--with-tab 30m] [--never] [--site name]` | When idle dev servers go to sleep |
| `mullion run [site] -- <cmd…>` | Run a command in a site's folder with its PHP and Node |
| `mullion worker add\|list\|start\|stop\|restart\|logs\|remove` | Manage a site's background workers |
| `mullion watch <site> on\|off\|status\|tail\|clear` | The live watcher: requests, logs, dumps, queries… (`tail --type queries,logs`, `on --basic`) |
| `mullion perf <site> routes\|check\|load <path>\|prod on\|off\|workers` | Performance: route timings, readiness check, load test, production-like mode, worker health |
| `mullion pkg search\|list\|add\|remove` | Composer/npm packages for a linked site |
| `mullion php install\|list\|available\|uninstall` | Manage PHP versions |
| `mullion php update [<branch\|version>] [--keep-old] [--check]` | Update installed PHP to the newest patch of its branch, moving sites and settings over |
| `mullion server <site> [fpm\|frankenphp] [--php 8.4] [--worker]` / `server --default …` | Choose what runs a PHP site: the shared php-fpm or its own FrankenPHP server (`--worker` is Octane's worker mode) |
| `mullion frankenphp list\|install <php>\|update [<php>]\|uninstall <build>` | Manage the FrankenPHP builds, one per PHP version |
| `mullion octane [status\|install\|on\|off\|reload] [site]` | Laravel Octane on FrankenPHP. `status` (default) shows the state; `install` runs `composer require laravel/octane` and turns worker mode on; `on [--workers N] [--watch=false]` turns worker mode on (switching the site to FrankenPHP if needed); without flags it keeps the saved values (the first time: 2 workers, 1 to 64, and auto reload on), and a flag changes and saves that one; `off` turns it off and keeps the settings; `reload` restarts the workers without dropping the site. Without a site, the one linked to the current folder is used |
| `mullion use <v>` / `isolate <v>` / `unisolate` | Global PHP / pin one project / unpin |
| `mullion php ext list\|enable\|disable\|get` | PHP extensions (PECL downloads on Windows) |
| `mullion php ini [v]` / `php ini set <key> <value>` | Show or set curated php.ini settings |
| `mullion php opcache [v] [--on\|--off] [--cli on\|off] [--jit off\|tracing\|function] [--status] [--reset]` | OPcache settings and live status for a PHP version |
| `mullion composer install [v]` | Install or update Composer |
| `mullion node install\|use\|list\|available\|uninstall` | Manage Node versions |
| `mullion node isolate\|unisolate\|which` | Pin a project's Node / unpin / explain resolution |
| `mullion node npm <npm> [node]` | Change the npm bundled with a Node install |
| `mullion mysql install\|start\|stop\|password\|restore\|uninstall` | Manage MySQL |
| `mullion mariadb [v]` | Switch the database server to MariaDB |
| `mullion db list\|create\|drop` | MySQL databases |
| `mullion postgres install\|start\|stop\|status\|password\|backup\|restore\|uninstall` | Manage PostgreSQL (alias `pg`) |
| `mullion postgres db list\|create\|drop` | PostgreSQL databases |
| `mullion mongo install\|start\|stop\|status\|backup\|restore\|uninstall` | Manage MongoDB |
| `mullion mongo db list\|create\|drop` | MongoDB databases |
| `mullion mssql install\|start\|stop\|status\|password\|backup\|restore\|uninstall` | Manage SQL Server (`mssql orbstack install` on macOS) |
| `mullion mssql db list\|create\|drop` | SQL Server databases |
| `mullion adminer [install\|open\|uninstall]` | Adminer, SQL Server's web admin tool |
| `mullion backups` | List database backups |
| `mullion redis install\|start\|stop\|restart\|status\|cli\|flush\|backup\|restore\|env\|open\|uninstall` | Redis (and phpRedisAdmin at `https://redis.test`) |
| `mullion mail install\|start\|stop\|restart\|status\|open\|clear\|env\|send\|catch-php\|uninstall` | Mail: the local mail catcher (Mailpit) at `https://mail.test` |
| `mullion phpmyadmin [v]` / `pgadmin` / `mongo-express` | Install/open the admin tools (each has `uninstall`) |
| `mullion heidisql` | HeidiSQL desktop client (Windows) |
| `mullion ports` | Ports Mullion uses, who holds them, conflicts |
| `mullion port set <engine> <port>` / `port dev <site> <port>` | Move a database or a dev server to another port |
| `mullion ssl` / `ssl trust` / `ssl export <file>` / `ssl all on\|off` | The local certificate authority and HTTPS for all sites |
| `mullion autostart [on\|off]` | Start Mullion when you sign in |
| `mullion tray` | Windows notification-area icon |
| `mullion uninstall` | Remove everything (offers a database backup first; your projects are untouched) |

## Requirements

- **macOS** 12 or newer, on Apple Silicon or Intel. The Command Line
  Tools are needed only to build PHP's LDAP extension.
- **Windows** 10 or 11, 64-bit. Setup installs the Microsoft VC++ runtime
  if it's missing.
- Administrator rights once during setup, to edit the hosts file and
  trust the local certificate.

## Uninstall

```bash
mullion uninstall
```

This stops every service and removes the install folder, the hosts-file
entries, the `PATH` entries, the trusted root certificate, the autostart
entry and Mullion.app. First it offers to export every database to a
backup folder that is kept. **Your project folders are never touched.**
Then remove the package itself with `brew uninstall mullion` or
`scoop uninstall mullion` if you installed that way.

## FAQ & troubleshooting

**Something's off. Where do I start?**
Run `mullion doctor`. It checks the binary, ports and who owns them,
Caddy, PHP, Node, the databases, the wake agent and every site, and it
marks each problem with its fix. Paste the output when you open an issue.

**Why does linking a site ask for my password?**
New domains are written to the hosts file, inside a marked block that
Mullion manages. Writing there needs administrator rights. From a
terminal you get a `sudo` prompt; from the panel you get the system
password dialog on macOS or UAC on Windows.

**My browser says the certificate isn't trusted.**
Run `mullion ssl trust` (or use **Trust again** on the Ports & SSL page).
Firefox, phones and VMs keep their own trust stores: export the CA with
`mullion ssl export ~/mullion-ca.crt` and import it there.

**`php -v` or `node -v` shows a different version.**
Another install comes earlier on your `PATH`: Laragon or XAMPP on
Windows, nvm or Homebrew on macOS. `mullion use` and `mullion node use`
detect this and offer to fix it; then open a new terminal.
`mullion node which` explains exactly what resolves and why.

**A Vite or Next app shows the error page, or its port is taken.**
The error page shows the real reason and the end of the log. If the dev
server's port is taken, pick another one with `mullion port dev <site>
<port>` or from the Ports & SSL page. Mullion proxies the `.test` domain
to whatever port the server actually opened.

**`git push` from the panel fails for an SSH remote.**
The panel can't type a key passphrase for you. Add the key to your agent
once (`ssh-add --apple-use-keychain ~/.ssh/id_ed25519` on macOS, or run
the OpenSSH Authentication Agent service on Windows), or push once from
the built-in terminal, which can prompt you.

**Wildcard subdomains don't resolve.**
`*` aliases need `mullion dns on`. `mullion dns status` shows whether the
resolver hookup and the DNS server are in place. On Windows, port 53 must
be free.

## Contributing & building from source

Requirements: Go (see `go.mod`); on macOS, the Xcode Command Line Tools
for the app and brand assets.

```bash
go build -trimpath -o dist/mullion .                                        # this platform
GOOS=windows GOARCH=amd64 go build -trimpath -o dist/mullion.exe .          # Windows
go test ./...
```

- `bash macapp/build.sh` builds Mullion.app (a Swift/AppKit shell around
  the panel) as a universal binary and packages it for the Go binary to
  embed. Rebuild `mullion` afterwards so `mullion app` and setup can
  install it.
- `bash tools/brand/build.sh` regenerates every raster brand asset: the
  panel favicon, the Windows `.ico`, and the `.syso` resources (icons plus
  the version info from `versioninfo.json`, so bump that file with
  `internal/version` and rerun the script). It runs on Windows too; only
  the macOS app icon needs a Mac (Swift), and it is skipped elsewhere.
- The binary is deliberately not stripped (`-ldflags "-s -w"`), because
  stripped Go executables trip antivirus heuristics more often.
- The website lives in [`docs/`](docs/): plain HTML, CSS and JavaScript
  with no build step, served by GitHub Pages.

Issues and pull requests are welcome. Please include `mullion doctor`
output with bug reports.

## License

[MIT](LICENSE) © 2026 Abdelrahman Nabil

The binary also contains open-source Go modules (cobra, pflag, mousetrap,
go-yaml) and the Go standard library under their own licences; they are
reproduced in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md), which
also points to the licences of the panel's logos and terminal.
