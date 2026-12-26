# Changelog

All notable changes to Mullion. Versions follow [semantic versioning](https://semver.org).

## 2.8.0 — 2026-12-26

### Added

- **Hide projects on the Sites page.** The eye button on a card (or its
  ⋯ menu) moves a project out of the list and into the new Hidden
  filter, where you can bring it back. A hidden project keeps working:
  only the list changes.
- **Frontend projects come first** on the Sites page, with the backend
  ones below them.

- **Real logos for your projects and databases.** Each project shows the
  logo of the framework it uses (Laravel, Symfony, WordPress, Next.js,
  Nuxt, Vue, React, Angular and the rest) instead of a letter or a rough
  drawing, on the Sites page, in the project tabs and on the project
  page. MySQL, MariaDB, PostgreSQL, MongoDB, SQL Server and Redis carry
  their own logos on the Database page, the Overview and the Ports list;
  phpMyAdmin and Adminer sites, PHP, Node, Caddy and FrankenPHP have
  theirs too. They work offline, in light and dark, and the sources and
  licences are listed in `internal/ui/logos/LICENSES.md`.

- **Laravel Octane that is comfortable to develop with.** On a Laravel
  project's Settings → Server card (other PHP projects get no Octane
  controls there unless they already run it):
  - **Auto reload**, on by default: Octane starts with `--watch`, so code
    changes show up without a restart (FrankenPHP's own watcher, no Node
    needed). It needs Octane 2.11.0 or newer; the toggle shows off with
    the reason when that isn't the case, and while production-like mode
    is on (the saved setting is kept).
  - **Workers**: how many Octane workers a site runs, 1 to 64, default 2.
    Both settings are saved while worker mode is off.
  - **Reload** restarts the workers through the site's own FrankenPHP
    admin endpoint, so the app boots again from disk without the site
    going down. Saving the settings and Reload run as jobs.
  - **Install Octane**: while `laravel/octane` is missing, a button (also
    on a PHP-FPM site, where it switches the site to FrankenPHP) runs
    `composer require laravel/octane` with the site's PHP after asking,
    since it edits `composer.json`, shows Composer's output live and turns
    worker mode on, or says why the project can't take it. The server
    choice is locked while it runs; a server changed meanwhile is left as
    it is; Stop works until Composer is done; a reloaded page follows the
    running install. When Octane is installed but the site is on PHP-FPM,
    *Turn on worker mode* switches it.
  - A short note on what worker mode keeps in memory: keep requests and
    users out of static properties and singletons.
- **`mullion octane [status|install|on|off|reload] [site]`** does the
  same from the terminal. `on` keeps the saved worker count and auto
  reload unless given `--workers N` or `--watch=false` (the first time:
  2 workers, auto reload on). `mullion server <site>` shows the worker
  count and auto reload. Existing sites in worker mode restart once after
  the upgrade, because they now start with `--workers` and `--watch`;
  classic FrankenPHP and PHP-FPM sites are not restarted. **Their worker
  count drops:** they used to start without `--workers`, so Octane ran
  twice as many workers as the computer has CPU cores; they now run 2.
  Set the number you want with `mullion octane on --workers N` (or
  Settings → Server → Workers).

- **`mullion.yml`: a project file teammates apply with `mullion up`.**
  The file says which PHP, Node, server (PHP-FPM, FrankenPHP or Octane),
  HTTPS, domains, database, Redis and Mail, workers and setup commands a
  project needs. `mullion up` compares it with the machine, prints the
  plan with every command in full, asks once, then installs and links in
  order: runtimes, the site, the database (created if missing), the
  services, `.env` from `.env.example` with this machine's values, the
  setup commands, and only then the server, the dev server and the
  workers, so a fresh clone without `vendor/` or `node_modules/` starts
  cleanly. A second run does nothing; setup commands run once per list;
  an installed MySQL of another version is kept; an existing `.env` is
  never edited. Without a terminal it needs `--yes`.
- **`mullion init`** writes the file from a linked site (secret-looking
  workers are left out unless you confirm; never over an existing file
  without `--force`).
- **Settings → Project file** in the panel: in sync, the differences with
  Apply (the plan with every command; a file or machine that changed
  since shows the new plan instead of running), an invalid file's error
  and line, or Create mullion.yml with a preview. Linking a folder with a
  `mullion.yml` offers to review it, and the default server isn't
  applied to a site whose file names one.
- **`up` shows everything it touches.** The plan names the settings it
  replaces, an existing database the project will use, the values the
  new `.env` gets (passwords hidden) and what the dev server runs from
  `package.json`. A running dev server is paused while the setup
  commands run; setup commands have no time limit (Ctrl+C or Stop ends
  them); a run that stops is finished by the next; a server that didn't
  start fails the run with its log. Workers you added by hand are never
  changed by `up`. While `up` sets a site up, opening it shows a "being
  set up" page instead of starting its dev server, and upgrades, PHP and
  Node removals and updates, unlink and rename wait for it. A Node site
  linked from a folder with `mullion.yml` waits with its dev server
  paused until the file is applied or the site is opened. If the plan
  changed between the question and the start, `up` shows the new one and
  asks again. Closing the panel stops the commands its jobs run.
- Starting or installing a database, Redis or Mail no longer overwrites
  settings saved meanwhile by the panel or another command (the state is
  read again after the slow step). Listing MySQL databases gives up
  after 10 seconds instead of hanging.

- **Share a site through a temporary public link.** **Share** on the
  project page, or `mullion share [site] [--for 1h] [--password …]
  [--open /path]`, publishes one site through a Cloudflare quick tunnel
  (no account) behind a password, for 30 minutes to 8 hours in the panel
  and up to 24 hours from the terminal. The page shows the link, the
  password behind a reveal, a QR code of the link, a countdown, Copy,
  Extend and Stop; the site card, its tab and the Overview show active
  shares. `mullion share list`, `share extend` and `share stop` do the
  same from the terminal.
  - Webhook paths can skip the password (`--open`, exact or `/prefix/*`;
    `/*` is refused); on WordPress, Drupal and Yii sites that needs an
    explicit confirmation, because they route by query string.
  - Mullion's own tool sites (phpMyAdmin, Adminer, phpRedisAdmin,
    mongo-express, pgAdmin) can't be shared. `APP_DEBUG=true` and a
    running Vite dev server are pointed out before starting.
  - The share runs in its own background process, so closing the panel
    or the terminal doesn't end it; its password reaches that process on
    standard input only. It ends at its time, with Stop, `mullion stop`,
    unlink, rename, a TLD change or uninstall, and the background agent
    cleans up any share whose process died within a minute.
  - The first share downloads `cloudflared` into `~/.mullion/cloudflared`
    (checked against its SHA-256); `~/.cloudflared` is never touched.
  - Everything in the web root is shared. Paths with a name starting with
    a dot (`.env`, `.git`) are refused, files usually kept private in the
    web root (`*.sql`, `*.sqlite`, keys, backups) need a confirmation that
    names them, and Mullion's own folder or your home folder can't be
    shared. Cloudflare decrypts the traffic on its way through.
  - Anything that changes what a shared site serves ends its share:
    HTTPS on or off, rename, unlink, switching between dev server and
    build, production-like mode, and a `mullion up` that changes HTTPS or
    the build folder (its plan says so). The terminal and the panel say
    "The public link was ended". The panel's and tray's Stop end shares
    too; a share can't start while `mullion up` runs on the site; a
    second start of the same site is refused, and Stop also cancels a
    share that is still starting.

- **Third-party notices.** `THIRD_PARTY_NOTICES.md` holds the licences of
  the Go modules built into `mullion` (cobra, pflag, mousetrap, go-yaml
  with its NOTICE) and of the Go standard library, and points to the
  licences of the panel's logos and terminal.

### Fixed

- **Windows: upgrading from the panel failed with "The process cannot
  access the file because it is being used by another process".** Right
  after Mullion runs the downloaded mullion.exe once to check it,
  Windows Defender keeps the file open for a few seconds while it scans
  it. Replacing the exe now waits for that instead of giving up.

## 2.7.0 — 2026-12-02

### Added

- **FrankenPHP with the PHP version you choose (8.2–8.6).** The PHP
  page has a FrankenPHP card: install a build per PHP version, update it
  when a newer FrankenPHP or PHP patch is out, and uninstall builds no
  site uses. Each site picks its build in Settings → Server
  ("FrankenPHP · PHP 8.4"), or with `mullion server <site> frankenphp
  --php 8.4`. A site switched without naming a version gets the build of
  its own PHP version, never another one. From the terminal:
  `mullion frankenphp list | install <version> | update [<version>] |
  uninstall <build>`. The builds come from
  [anabiiil/frankenphp-builds](https://github.com/anabiiil/frankenphp-builds),
  made from the official FrankenPHP sources. Every download is checked
  against its published SHA-256. Apple Silicon Macs get PHP 8.2–8.6.
  Windows gets 8.4–8.6, because FrankenPHP doesn't build against PHP
  8.2/8.3 there.
- **Default server for new sites** in Settings → PHP sites (or
  `mullion server --default frankenphp`). It applies to PHP sites you
  link from then on, and existing sites keep their server. If
  FrankenPHP can't be set up for a new site, the site is linked on
  PHP-FPM and Mullion says why.

### Fixed

- **pnpm dev servers (Nuxt…) seen as "did not open a port within 2
  minutes"** although they were running. pnpm starts the script in a
  process group of its own, which Mullion didn't look in. Every Apply
  waited the full 2 minutes, which also delayed waking other sites, and
  stopping left the server running.
- **Windows: a terminal window stayed open while the panel ran** when
  Mullion was opened from its shortcut on Windows 11, where Windows
  Terminal can't be hidden. The panel now runs as its own windowless
  process and the console closes. Reading FrankenPHP's PHP version no
  longer flashes a console window either.
- **MySQL wouldn't install: "could not find a downloadable MySQL 8.4
  release".** MySQL now numbers releases with four parts (8.4.13.1, and
  26.10.0.1 for the newest branch), which Mullion didn't recognise.
  `8.4`, `latest` and the default install now find them, and four-part
  versions can be typed in full. A brief error page from mysql.com is
  retried instead of failing the install.
- **The Database page now shows an "Install MySQL 8.4 LTS" button**
  when MySQL isn't installed, instead of only a "Switch to" field.
- **502 when coming back to a sleeping frontend site**: the dev server
  was stopped before the domain switched to the "Starting…" page.

## 2.6.0 — 2026-11-22

### Added

- **Run a PHP site on FrankenPHP.** Pick the server per site in the
  project page's Settings → Server, or with `mullion server <site>
  frankenphp`: the site gets its own FrankenPHP process (installed on
  first use; `mullion frankenphp update` moves every site to the latest
  release) and Mullion's Caddy proxies to it. Worker mode for Laravel
  Octane keeps the app booted between requests
  (`mullion server <site> frankenphp --worker`; needs
  `laravel/octane` in the project). The PHP version is the one built
  into the FrankenPHP binary, not one of your installed versions, and
  its extensions are the ones that binary ships with.

### Fixed

- **yarn/pnpm dev servers whose package manager can't start**: when the
  dependencies are installed, Mullion now runs the script with npm
  instead of failing, and the `<pm> --version` preflight can no longer
  hang on Windows.
- **Why a dev server failed to start** is now written to its log and
  shown in the project page's panel, instead of only on the agent's
  console.

## 2.5.1 — 2026-11-22

### Fixed

- **yarn/pnpm dev servers that died silently** (seen on Windows): corepack
  can no longer wait on a hidden download prompt, Mullion runs
  `<pm> --version` before starting the dev server so a download or
  version problem shows as a clear error, and the dev-server log now
  records how the server exited.

## 2.5.0 — 2026-10-28

### Added

- **PHP profiler: flame graphs for a site's requests (macOS).** The
  project page's Performance → Profiler tab (and `mullion profile <site>
  on|off|status|list|show|clear`) records where PHP requests spend their
  time with [SPX](https://github.com/NoiseByNorthwest/php-spx) 0.4.22
  (GPLv3 — built on your Mac from source, never shipped by Mullion; about
  a minute the first time per PHP version, with the Xcode Command Line
  Tools). spx.so is loaded disabled, which costs nothing; turning a site
  on passes its SPX settings through Caddy for that site only (other
  sites on the same php-fpm are explicitly kept off). Profile only when
  asked (SPX's control panel for your browser session, or
  `?SPX_ENABLED=1&SPX_KEY=…` on any URL), the next N requests, requests
  matching a path (`/api`, `/orders/*`), or every request. Each profile
  shows its request, wall time, memory and call count, a zoomable,
  searchable flame graph and the top functions by self and inclusive
  time, with a link to SPX's own viewer; the newest 100 profiles (at most
  256 MB) per site are kept. `mullion php update` rebuilds SPX for the new
  patch when the old one had it. Not available on Windows yet: SPX has no
  Windows build.

- **Performance tab on the project page** (and `mullion perf <site>
  routes|check|load|prod|workers`). **Routes**: per-route count,
  average, p50/p95/p99, queries, query time, peak memory, error rate and
  N+1 from the Watch data (Laravel's route names with Deep on), with
  per-site budgets, saved baselines and a regressions-first comparison.
  **Readiness**: a production-readiness audit — debug/env/log settings,
  config and route cache readiness, dev packages in `require`, Composer
  autoloader, strict models, OPcache, PHP end of life, database indexes
  and primary keys (read-only, through the `.env` connection), the N+1
  and slow queries Watch saw, and the frontend build — each finding with
  the why, the exact fix, Run fix/Simulate and Ignore. **Load test**: a
  built-in load tester against the site's own hosts with live RPS,
  percentiles, status codes and a latency histogram, results kept and
  compared with the previous run. **Production-like mode**: APP_ENV and
  APP_DEBUG passed by Caddy (the .env stays as it is), OPcache
  timestamps frozen for the site, optional `artisan optimize`, long
  cache headers for fingerprinted assets; frontend sites serve their
  build. **Workers**: memory/CPU of each worker sampled every 10 s, leak
  detection, restarts, and per-job timings and repeated failures from
  queue workers' logs.
- Watch: the request event now carries its query count and total query
  time (kept even past the 3,000-events-per-request cap).

### Fixed

- Explain: SQL Server on Windows failed with "An unsupported attribute
  was designated on the PDO object" (pdo_sqlsrv rejects
  `PDO::ATTR_TIMEOUT`).

## 2.4.0 — 2026-10-28

### Added

- **EXPLAIN in the Watch tab: why a query is slow, and how to fix it.**
  Every query row (in Queries and in a request's timeline) has an
  **Explain** button — prominent on slow, N+1 and duplicate ones. It
  reads the database's plan with the site's own PHP, using the
  project's `.env` connection (MySQL, MariaDB, PostgreSQL, SQLite, SQL
  Server), and turns it into plain-language findings with a severity, the
  why and a concrete fix: full table scans, no usable index or an index
  the planner skips, low selectivity, rows read ≫ rows returned,
  filesort / temporary tables / sorts and hashes spilling to disk,
  `LIKE '%x'`, functions around indexed columns (`whereDate`,
  `LOWER(email)`), `OR` across columns, string columns compared with
  numbers, `SELECT *` on wide tables, `ORDER BY RAND()`, deep `OFFSET`
  pagination, correlated subqueries, and N+1 with a guess at the relation
  to eager-load (`->with('posts')`). Where an index helps it suggests one
  (equality columns, then a range, then ORDER BY) as `CREATE INDEX` and a
  Laravel migration, both copyable — unless an existing index already
  covers it; on SQL Server the optimizer's own missing-index hint is
  used. The panel shows the plan (MySQL's classic table, PostgreSQL's
  node tree with costs, SQL Server's operators), the tables' indexes and
  the raw JSON/XML. Only plans are read: **Analyze** (SELECT only, on
  request) runs the query in a read-only transaction that is rolled back
  to measure real rows and time. **Auto-explain slow queries** (off by
  default) explains each distinct slow query once and badges its rows
  ("full scan", "filesort", "no index"…). Also
  `mullion watch <site> explain "<sql>" [--bindings '[...]'] [--analyze]`.

### Changed

- **The project page's tab bar is one row** that scrolls sideways (mouse
  wheel too) instead of wrapping onto two lines, and Packages and Git
  now sit next to Settings at the end.

### Fixed

- **"Invalid Host header" on webpack-dev-server projects** (Vue CLI /
  Vue 2, Create React App, Angular, plain webpack): Mullion's proxy now
  sends them a `localhost` Host, as it already did for Vite.

## 2.3.1 — 2026-10-26

### Fixed

- **Windows: `npm run dev` from your own terminal failed** with
  "`<project>\mullion.exe` is not recognized" whenever a script ran a
  package binary (ncp, vite…). The node/npm/npx/corepack shims found
  `mullion.exe` through `%~dp0`, which cmd.exe expands to the current
  folder when npm runs them; they (and the composer shim) now use
  absolute paths, and upgrading rewrites existing shims.
- **Windows: opening a frontend site no longer pops a console window**
  running `npm run dev`. The dev server now runs in an invisible
  console, so npm and everything it starts stay in the background.

## 2.3.0 — 2026-10-22

### Added

- **PHP patch updates.** `mullion php update [8.4] [--keep-old]
  [--check]` and an **Update to 8.4.x** button per version on the PHP
  page (plus **Update all**, **Check for updates**, and a dot on the
  sidebar's PHP item) move an installed version to the newest patch of
  its branch — e.g. for a security release, which is tagged as such when
  php.net marks one. The new patch is installed the normal way (on
  macOS LDAP and pdo_dblib are rebuilt for it), the old php.ini is
  carried over with every path into the old version's folder re-pointed
  (shared modules, the CA bundle), Windows PECL DLLs are carried over,
  and the new PHP must start cleanly before the global version, pinned
  sites, their workers and the `current` link switch to it. The old
  patch is removed afterwards unless kept. A failure before the switch
  leaves the old version untouched. Checks are cached for 6 hours and
  are skipped quietly when offline.
- `mullion php list` shows `(update: 8.4.x)` next to outdated versions.

### Changed

- The PHP page's install picker lists branches with the patch they
  install ("8.4 → 8.4.27"), and installing a branch you already have at
  an older patch offers the update instead of a second, parallel
  install. `mullion php install 8.4` asks the same in a terminal.

## 2.2.0 — 2026-10-21

### Added

- **Redis.** A new Redis tab on the Database page (and `mullion redis`).
  On macOS it builds the latest stable Redis from the official,
  checksum-verified source with the Xcode Command Line Tools; on Windows
  it downloads the portable redis-windows build. It runs on
  `127.0.0.1:6379` (changeable on the Ports page) with RDB snapshots,
  a 512 MB cap and dev-friendly defaults, starts with the stack, and the
  tab shows memory, keys per database, ops/sec and hit rate, with flush,
  backup/restore of `dump.rdb`, and the Laravel `.env` block. `mullion
  status`, `doctor` and `uninstall` know about it.
- **phpRedisAdmin** at `https://redis.test`, opened from the Redis tab
  (or `mullion redis open`), on any database.
- **A Cache tab on the project page**: the project's own Redis keys
  (from its `.env` prefixes), value previews, delete, flush the project's
  cache by prefix, a live command monitor, and "Use Redis in this
  project", which edits `.env` after showing the diff (the old file is
  kept as `.env.mullion-backup`).
- **OPcache controls.** The PHP page has an OPcache card per version:
  on/off for sites and the CLI, JIT mode and buffer, memory, max files
  and timestamp validation, a Reset button, and the live hit rate,
  memory and cached scripts from that version's php-fpm/php-cgi.
  `mullion php opcache` does the same from the command line. New PHP
  installs get `revalidate_freq=0` so edits show immediately.

- **Microsoft SQL Server.** A new SQL Server tab on the Database page
  (and `mullion mssql`) installs SQL Server 2025 Developer edition. On
  macOS it runs as Microsoft's official container under OrbStack. If
  OrbStack is missing, the tab offers to install it. On Windows it is a
  native `MULLION` instance. It listens on `127.0.0.1:1433` (changeable
  on the Ports page) with the `sa` login and a generated password. The
  tab can start and stop the server, create and drop databases, and back
  up and restore `.bak` files. It also shows a Laravel `.env` block, and
  can enable PHP's SQL Server extension when it's missing. `mullion
  doctor` checks OrbStack or the Windows service.
- **Adminer**, SQL Server's admin tool, served at `https://adminer.test`
  and opened on the SQL Server login (`mullion adminer`).
- **Upgrade Mullion from the panel or `mullion upgrade`.** Settings has a
  new About & updates section: your version, how Mullion was installed
  (Homebrew, Scoop or direct download), the latest release with a
  "What's new" link, and an Upgrade button that shows the upgrade's
  output live. The panel checks for a new release at most every 6 hours
  and marks Settings with a dot when there is one. Homebrew installs run
  `brew upgrade anabiiil/tap/mullion`, Scoop installs `scoop update
  mullion`, and downloaded binaries fetch the release, verify its SHA-256
  and swap the executable. The agent, the Windows tray and the panel
  (Mullion.app included) then restart on the new version.
  `mullion upgrade --check` exits with 10 when an update is available.
- **Pick the charset and collation when creating a database.** The
  Database page's create forms now offer MySQL/MariaDB character set and
  collation, PostgreSQL encoding and locale, and SQL Server collation,
  listed from the server itself (common ones first). "Set as default"
  remembers your choice per engine, and "Reset" goes back to the
  default. The database lists show each database's charset and
  collation. On the command line: `mullion db create --charset
  --collation`, `mullion postgres db create --encoding --locale` and
  `mullion mssql db create --collation`. MongoDB has nothing to pick, it
  always stores UTF-8.
- **Show a database in its admin tool.** Every database row has a Show
  button, and clicking a database's name does the same. MySQL opens
  phpMyAdmin on that database, MongoDB opens mongo-express on it, and SQL
  Server opens Adminer on it. If the tool isn't installed yet, it's set
  up first. PostgreSQL offers pgAdmin, which has no way to open a given
  database, or Adminer on that database when your PHP has the `pgsql`
  extension.
- **Mail: a local mail server for testing.** A new Mail page (and
  `mullion mail`) installs [Mailpit](https://mailpit.axllent.org/), which
  catches every email your apps send on `127.0.0.1:1025` and shows it in
  an inbox — on the page (newest 50 messages, auto-refreshing, with an
  unread count on the sidebar) and at `https://mail.test`. The page has
  copy-ready Laravel `.env`, nodemailer and SMTP settings; a "Send test
  email" form with HTML, text and attachments (`mullion mail send`);
  message previews with headers, source, and Mailpit's HTML and link
  checks; "Delete all"; and an Upgrade button when Mailpit has a new
  release. "Catch PHP mail()" points every PHP version's php.ini at
  Mailpit (`sendmail_path`, or `SMTP`/`smtp_port` on Windows) and
  restores the old values when turned off. An optional relay lets you
  release a chosen message to a real inbox; nothing goes out otherwise.
  Its ports (1025/8025) are on the Ports page, and Mail starts with the
  stack and shows in `mullion status` and `mullion doctor`.
- **Choose when idle dev servers sleep.** Settings → Frontend dev
  servers sets how long a dev server may sit idle with no tab open
  (default 2 minutes) and with a tab open (default 10 minutes), or
  turns sleeping off. A site can override it on its Settings tab. On the
  command line: `mullion dev idle --no-tab 5m --with-tab 30m`, `--never`,
  `--site <name>`. Changes apply without restarting anything.
- **A Watch tab on the project page** (and `mullion watch <site>`): what
  a PHP site does while you use it, live, with nothing added to the
  project. Off by default; data stays on this computer.
  - *Requests & logs*: every request from Caddy's access log (status,
    time, size; slow ones highlighted; filters; headers and query on
    click), `storage/logs/*.log` as it's written (multi-line entries,
    colored by level), and exceptions grouped with their stack trace —
    any `path:line` opens in VS Code, Cursor, PhpStorm, Zed or Sublime.
  - *Dumps*: `dump()` and `dd()` show in Mullion instead of (or as well
    as) the page.
  - *Deep* (Laravel 10–12): queries with N+1, duplicate and slow flags
    and the line that ran them, jobs (including those run by Mullion's
    queue workers), cache hits and misses, app events, views, HTTP client
    calls, and a timeline per request.
  Dumps and Deep load a small PHP file before the site's code through a
  per-site `PHP_VALUE` from Caddy — no Composer package, no php.ini
  change. Secrets in headers, query strings and SQL bindings are
  redacted. A dot on the project's tab flags new exceptions.

- **Clear the Watch tab.** A Clear menu (with the data size beside it)
  clears one view, everything (old lines don't come back after a reload),
  or everything plus the project's `storage/logs` files.
  `mullion watch <site> clear [--logs]`.
- **Choose where setup exports an existing MySQL server's databases.**
  When `mullion setup` imports from another MySQL (Laragon, XAMPP…), it
  asks where to save the export (or takes `--backup-dir`), checks the
  folder is writable and has room, and also checks there's room for the
  imported data. Large imports (10 GB+) now export each database once
  instead of twice, restore database by database (a failed one doesn't
  stop the rest, and the retry command is printed), and run faster.
  The panel's backup-location setting uses the same checks.

### Changed

- **The top bar's admin-tool button follows the Database page's engine
  tab**: phpMyAdmin (and HeidiSQL) for MySQL, pgAdmin for PostgreSQL,
  mongo-express for MongoDB and Adminer for SQL Server. It shows only on
  the Database page.

### Fixed

- **Adding a project no longer hangs on "Linking…".** The site is saved
  and the panel answers at once; the slow setup (dev servers, the hosts
  file's admin prompt, Caddy reload) continues in the background with
  live status, and the page always leaves the busy state.
- **Caddy reloads are bounded**: a reload gives up after 30 seconds, and
  open connections get a 10-second grace period instead of holding it.
- **The Watch tab no longer jumps to the top** of the page when you click
  in it or a new exception arrives.

## 2.1.1 — 2026-10-02

### Fixed

- **The project page shows only your chosen terminal's button**: "Mullion
  Terminal" when Mullion Terminal is your terminal, "Terminal here" when
  it's the built-in one, instead of both. The project's Terminal tab stays
  either way, and pages already open update as soon as you switch in
  Settings → Terminal.

## 2.1.0 — 2026-10-02

Mullion Terminal as your terminal, project tabs on the Sites page, and a
round of Windows fixes: Mullion now recognizes its own servers after
setup, `mullion restart` no longer breaks MySQL, and the Windows icon
matches the app icon.

### Added

- **Mullion Terminal.** The panel can use the standalone Mullion Terminal
  app as your terminal. A first-run dialog asks which terminal you want
  and installs Mullion Terminal if you pick it. Settings → Terminal
  switches between the two and installs or updates the app. Terminal
  buttons then open the project folder as a new tab there; a project
  page's own Terminal tab stays built-in and gains an "Open in Mullion
  Terminal" button. New CLI commands: `mullion terminal [path|site]` and
  `mullion terminal install`.
- **Project tabs live on the Sites page.** Open projects show as tabs
  next to a fixed "All" tab, and the separate "Projects" sidebar entry is
  gone. Clicking "Sites" in the sidebar closes every project tab.

### Changed

- **Windows icon.** The exe, taskbar, tray and panel window use the app
  icon's look (a midnight tile with the coral mark) instead of the bare
  coral square. Explorer's Properties now shows the right version.
- **Faster Ports page on Windows.** Port owners are read straight from
  Windows instead of one PowerShell call per port (about 7s → 0.3s).

### Fixed

- **Windows: Mullion treated its own servers as foreign.** Setup runs as
  administrator, so the servers it started did too, and Windows hides
  their paths from normal programs. `mullion doctor` reported a "FOREIGN
  caddy" and a foreign MySQL, the panel's Start MySQL refused, and the
  Ports page listed Mullion's own ports as conflicts. Mullion now
  recognizes them, and setup hands the servers back to your normal
  session when it finishes, so restart, the panel and the tray can
  manage them.
- **`mullion restart` could leave MySQL stopped** ("ibdata1 must be
  writable"): it started the new server while the old one was still
  closing its data files. Stopping MySQL now waits for it to exit.
- **Choosing Mullion Terminal could be forgotten**, sending the sidebar's
  Terminal back to the built-in page: two settings saved at once
  overwrote each other.
- **`mullion link` after a declined UAC prompt** said "already links"
  instead of retrying the hosts file update. Linking the same folder
  again now retries, in the CLI and the panel.
- **Composer showed as "not installed"** on the PHP page when the panel
  was started from Git Bash or Windows Terminal (colored version output).
- Windows paths in the generated Caddyfile no longer have doubled
  backslashes.
- Settings showed "—" for free space before the first backup existed,
  and "Show in Finder" on Windows when opened first. The Sites page says
  php-cgi (FastCGI) on Windows instead of php-fpm.

## 2.0.0 — 2026-09-25

The biggest release so far: a new identity, a native macOS app, a page for
every project (commands, workers, packages, Git, terminal, domains), a
built-in terminal, PostgreSQL and MongoDB next to MySQL, backups, and a
Ports & SSL page.

### Highlights

- **New look.** New logo and app icon, and a redesigned "Midnight + coral"
  control panel with a dark mode and in-app dialogs in place of browser
  pop-ups.
- **Mullion.app on macOS.** Setup puts a native app in `/Applications`
  (`mullion app` reinstalls it). It uses real windows, and those windows
  merge into macOS window tabs. On Windows the panel opens in its own app
  window.
- **Sites as cards.** Mullion detects each project's framework and
  language. The page has search, filters, pinning, and project tabs.
- **A page for every project**, with Commands, Workers, Packages, Git,
  Terminal, Domains and Settings tabs.
- **A built-in terminal** with tabs and suggestions as you type. Each
  project's own PHP and Node versions are on `PATH`.
- **PostgreSQL and MongoDB**, alongside MySQL/MariaDB, each with its own
  admin tool (pgAdmin 4 and mongo-express). Also new: backups and restore.
- **Ports & SSL.** Shows every port Mullion uses and who holds it. You can
  change ports, manage the local certificate authority, and turn on
  wildcard DNS.

### Added

- **Sites page**
  - Cards detect the framework (Laravel, Symfony, WordPress, Drupal,
    CodeIgniter, Yii, CakePHP, Slim, Nuxt, Next.js, SvelteKit, Astro,
    Angular, Remix, Vue, React, Svelte, Vite, …) with its major version,
    the language, and the package manager.
  - Search by name, domain, path or framework; filter by Backend, Frontend
    or Pinned; pin sites to the top.
  - Copy path and Show in Finder/Explorer from each card. Cards also show
    the Git branch and a count of changes.
  - Project tabs keep several projects open side by side. A project can
    also open in its own window.
- **Project page**
  - **Commands** — artisan (Laravel), `bin/console` (Symfony), Composer
    and npm scripts. Commands run with live output, and you can mark
    favorites. Quick actions cover the common tasks.
  - **Workers** — supervised queue workers, the scheduler
    (`schedule:work`, no cron needed), Horizon, Reverb, Symfony Messenger,
    or any custom command.
    - A worker can start with the stack (autostart).
    - Crashed workers restart with backoff (1s, 2s, 4s… capped at a
      minute). After 5 crashes within 2 minutes a worker is marked
      crash-looping and retries stop.
    - Each worker has a log in `~/.mullion/logs`.
  - **Packages** — search Packagist and the npm registry, then install or
    remove packages. Both can go in as dev dependencies.
  - **Git**
    - Status, stage/unstage, discard, and a side-by-side diff.
    - Commit, amend, and "Commit & Push".
    - Fetch, then pull by merge, rebase or fast-forward only.
    - Push, publish a new branch, or push with `--force-with-lease`.
    - Branches (create, switch, delete), history, and stashes.
    - A banner appears during a merge or rebase with conflicts.
  - **Domains** — subdomain aliases (`api.shop.test`) and a wildcard
    (`*.shop.test`).
  - **Terminal** and **Settings** tabs.
- **Terminal** (xterm.js)
  - Tabs.
  - Suggestions for paths, commands, npm and Composer scripts, artisan commands
    and Git branches; Tab or Enter accepts one.
  - The project's own PHP, Node and Composer are first on `PATH`.
  - Opens on the Terminal page, in a separate window, or on the project
    page, as chosen in Settings.
- **Databases**
  - Tabs for MySQL, PostgreSQL and MongoDB. Each engine installs, starts
    and stops on its own, and a stopped engine stays stopped.
  - Create and drop databases.
  - Backups: back up now, restore, delete, and choose a backup folder.
  - Uninstalling an engine offers a backup first.
  - Admin tools (phpMyAdmin, pgAdmin 4, mongo-express) sit in the top bar
    and can be uninstalled.
- **PHP**
  - Extension toggles: all extensions on Windows; OPcache and APCu on
    macOS, where builds are static.
  - A php.ini editor for the common settings (memory and upload limits,
    execution time, errors, timezone, OPcache timestamps).
  - On macOS, the LDAP extension is built automatically when a version is
    installed. This needs the Command Line Tools.
  - Uninstall a version, and install or update Composer.
- **Node** — choose the npm version for each Node install, uninstall
  versions, and view diagnostics.
- **Ports & SSL**
  - Every port Mullion uses and which process holds it.
  - Move database or dev-server ports, with conflict detection.
  - Trust or export the local CA, and turn HTTPS on or off for every site.
  - Wildcard DNS: a built-in DNS server plus `/etc/resolver` (macOS) or an
    NRPT rule (Windows).
- **Settings** — change the TLD, choose where terminals open, set the
  backup folder, and run diagnostics (doctor).
- **New commands:** `postgres` (`pg`), `mongo`, `pgadmin`, `mongo-express`,
  `phpmyadmin uninstall`, `backups`, `alias`, `dns`, `ports`, `port set`,
  `port dev`, `ssl` (`trust`, `export`, `all`), `worker`, `run`, `pkg`,
  `php ini`, `app`.

### Changed

- Rebranded panel, app icon, Windows `.exe` icon and favicon.
- Panel preferences (theme, open project tabs, terminal placement, favorite
  commands, …) are now stored in `config.json` under `ui` instead of the
  browser's storage.
- The sidebar has new pages: Sites (backend and frontend together),
  Terminal, and Ports & SSL. The old separate Backend and Frontend pages
  are gone.
- Managed dev servers and a project's commands now trust Mullion's local
  CA (`NODE_EXTRA_CA_CERTS`), so server-side calls to other
  `https://*.test` sites work.

### Fixed

- New domains added from the panel or the wake agent work right away.
  Background processes were mistaken for an interactive terminal, so the
  hosts-file update asked for a `sudo` password that nobody could type.
  Mullion now detects a real terminal and otherwise shows the system
  password dialog.
- Stopped the bursts of 502 errors on Vite pages that load many modules
  at once (`max_conns_per_host` on the dev-server proxy).
- Config files are written atomically, so a crash in the middle of a
  write can no longer corrupt `config.json` or `sites.json`.
- Stopping a database engine now sticks: Mullion no longer restarts an
  engine you stopped on purpose.

### Notes for upgrading

- Run `mullion setup` once after upgrading (it's idempotent). On macOS
  this installs Mullion.app into `/Applications`.
- Panel preferences start fresh once. They now live in `~/.mullion/config.json`
  (`C:\Mullion\config.json` on Windows) instead of the browser's storage.
  The reason: the panel runs on a random `127.0.0.1` port each launch, so
  anything the browser saved for one launch was lost on the next.
- Wildcard aliases (`*.site.test`) need `mullion dns on` once, which asks
  for administrator rights. Named aliases (`api.site.test`) keep using the
  hosts file.
- Existing sites, PHP/Node versions and MySQL data carry over unchanged.

## 1.x (August 2026)

- **1.7.0 – 1.7.3**
  - Wake-on-demand dev servers: opening a stopped frontend site starts it,
    with a live "Starting…" page.
  - Idle sleep: after 2 minutes with no tab open, or 10 minutes with an
    idle tab.
  - Startup failures show their real cause on the page.
  - Reliability fixes for the wake agent and Caddy reloads.
- **1.6.0**
  - Redesigned panel: sidebar pages (Overview, Backend, Frontend, PHP,
    Node, Database) and light/dark themes.
  - Rename sites from the panel and with `mullion rename`.
- **1.5.0 – 1.5.10**
  - Start, stop and restart each dev server.
  - Switch a domain between dev and build (`mullion serve`), with an
    automatic build when there is none yet.
  - Added `mullion doctor` and `mullion node which`.
  - Replacing another MySQL always offers a backup first.
  - Vite host fixes, and many self-healing fixes.
- **1.4.0 – 1.4.1** — Node.js support:
  - Version manager, per-project versions through `.nvmrc`-aware shims.
  - Managed dev servers behind `.test` domains.
  - `--build` links that serve a production build.
- **1.3.0**
  - MySQL root password and database management.
  - Automatic fixes for PHP versions shadowing Mullion's on `PATH`.
- **1.2.0 – 1.2.4**
  - macOS support: static-php builds, php-fpm, launchd, `/etc/hosts`.
  - Homebrew tap, Scoop bucket, and an install script.
- **1.1.0**
  - Windows tray icon, PECL extensions, and in-place self-update.
  - Fixes for large backups.
- **1.0.0**
  - First release: a PHP version manager and local dev server for Windows.
  - Caddy, `.test` domains, HTTPS, MySQL and phpMyAdmin.
