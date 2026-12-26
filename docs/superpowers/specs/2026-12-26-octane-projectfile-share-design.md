# Octane, `mullion.yml` and site sharing — design

Date: 2026-12-26. Follows v2.7.0. The user approved the features in chat and asked for them to be built overnight without further questions, so choices marked "call" are mine and open to change.

## Intent

Make Mullion a complete development environment, for a team as well as one person:

1. **Octane** that is comfortable to develop with, not only to run.
2. **`mullion.yml`**: a file in the project that says which PHP, Node, server, database, workers and domains it needs. A teammate clones the project, runs `mullion up`, and has the same setup.
3. **Sharing** a site through a temporary public link (Cloudflare quick tunnel) for a client, a phone or webhooks. It must have a password and close by itself after a time.

All three work on macOS and Windows, from the panel and the terminal.

## Anti-goals

- Running commands from a freshly cloned repository without the user seeing them first.
- A share that outlives its time, works without its password, or exposes anything but the one site.
- Changing a project's own files without being asked, or a teammate's global database/PHP choice.
- Installing system packages. Mullion downloads only its own runtimes, into its own folder, checked against published hashes.

---

## 1. Octane

Today a FrankenPHP site has a "Worker mode (Octane)" toggle, disabled with only a tooltip while `laravel/octane` is missing. Mullion starts `artisan octane:frankenphp` with its own Caddyfile. Code edits don't show until the server restarts.

- **Auto reload.** New per-site setting, on by default: Octane is started with `--watch`. FrankenPHP's own watcher does the rest (no Node, no chokidar); the watched paths come from the project's `config/octane.php`.
  - Production-like mode turns it off while active.
  - Octane uses FrankenPHP's native watcher only since **2.11.0**. Older versions start a Node/chokidar watcher that dies when it is missing, so with an older version in `composer.lock` Mullion starts without `--watch` and says which version is needed.
  - The worker count and the watch flag are part of what decides a restart, but only for worker-mode sites: an existing classic FrankenPHP site must not be restarted by the upgrade.
- **Workers.** New per-site count, default 2 (call: Octane's `auto` is twice the CPU cores, too much memory for a laptop with many sites). Range 1–64.
- **Reload now.** A button and `mullion octane reload <site>`. It reloads the workers through the site's own FrankenPHP admin endpoint on loopback, without dropping the site.
- **Install Octane.** When it is missing, the card shows an Install button instead of a dead toggle. It runs `composer require laravel/octane` in the project with the PHP the site uses, as the Packages tab does, then turns worker mode on. The button asks first, because it edits `composer.json`.
- **Compatibility note** before installing: the project isn't Laravel, or its Laravel or PHP is older than any Octane version that supports FrankenPHP. Composer has the last word; its error is shown as is.
- **Short help** in the card: worker mode keeps the app in memory, so static properties and singletons holding a request or user leak between requests.
- **CLI:** `mullion octane [status|install|on|off|reload] [site]`, `on --workers N --watch=false`.

## 2. `mullion.yml`

### The file

```yaml
version: 1
name: shop                # default: the folder's name
type: php                 # php | node | static; default: detected
php: "8.4"                # a branch or a full version
node: "22"
server: octane            # fpm | frankenphp | octane
octane:
  workers: 2
  watch: true
https: true
domains: [api, "*"]       # subdomains of the site
build_dir: dist           # static sites
database:
  engine: mysql           # mysql | postgres | mongodb | sqlserver
  version: "8.4"
  name: shop
services: [redis, mail]
workers:
  - name: Queue
    command: php artisan queue:work
    autostart: true
setup:                    # run once, in order, by `mullion up`
  - composer install
  - npm ci
  - php artisan migrate
```

- Every key is optional except `version`. An unknown key is an error that names it and the line, so typos don't pass silently. A `version` above 1 says to upgrade Mullion.
- `mullion.yaml` is accepted too. Both present is an error.
- No secrets: there is no password field, and exports never write one.
- Size limit 256 KB. YAML aliases/anchors that expand are bounded.

### `mullion up [--yes] [--dry-run] [--skip-setup]`

Run in the project (or a subfolder of it). It works out a **plan** by comparing the file with what this machine has, prints it, asks once, then applies it:

1. Install the missing PHP and Node versions.
2. Link the site, or update the linked one: runtime versions, HTTPS, domains, build folder. A new site starts on plain PHP-FPM; a new Node site's dev server stays paused. On a fresh clone there is no `vendor/` or `node_modules/` yet, and starting Octane or a dev server then would fail and hold everything up for minutes.
3. Database: install the engine if it is missing, start it if stopped, create the database if it doesn't exist.
4. Services: install and start Redis or Mail.
5. `.env`: when it is missing and `.env.example` exists, copy it and set the connection values (`DB_*`, `REDIS_*`, `MAIL_*`, `APP_URL`) for this machine. An existing `.env` is never edited; differences are listed.
   For Laravel, generate `APP_KEY` when the new file has none (after the setup commands that install Composer packages).
6. Setup commands, in order, live output, stopping at the first failure.
7. The server (`frankenphp`, `octane`), and un-pausing the dev server.
8. Workers from the file.

Rules:

- **Idempotent.** A second run with nothing to do changes nothing and asks nothing.
- **Setup runs once** per content: Mullion remembers the hash of the approved command list for the site and skips it afterwards. A changed list is shown and asked for again. `mullion up --setup` forces it.
- **Trust.** The file comes from a repository, so it is untrusted input. Every command it would run (setup and workers) is printed in full before the question. Nothing in the file runs on link, on opening the panel, or from the agent. Worker commands enter Mullion's config only through an approved `up`; a later edit of the file has no effect until the next approved `up`. `--yes` is the user's explicit consent for scripts. With no terminal and no `--yes`, it refuses.
- **Control characters** in names and commands are rejected, so the terminal can't be made to hide part of a command.
- **Never fights the machine.** Mullion runs one MySQL version for all projects: when another version is installed, `up` keeps it and says so. It never switches engines, uninstalls or drops anything.
- **Name collision.** When the name belongs to another folder, `up` stops and suggests `--name`.
- **Paths.** `build_dir` must stay inside the project (no absolute path, `..`, or symlink out).
- **Workers.** Workers that came from the file are marked. `up` updates those and removes marked ones that left the file. Workers the user added by hand are never touched; when one runs the same command as a file worker, the file's is not added (a note says so).
- **Everything shown.** The plan names what a setting replaces, an existing database the project will use, the non-secret values of a new `.env`, and what the dev server runs (`<pm> install` when node_modules is missing, `<pm> run dev` and the script's text); these enter the hash. A node site's dev server is paused (stopped, domain re-pointed) for the setup commands and started and checked after them. What package.json scripts run (pre and post included) is escaped with the file's character rule; a dev server that can't be shown stops the plan. Setup commands started by `up` have no time limit (Ctrl+C and Stop end them with their children).
- **What was approved is what runs.** The panel's Apply sends back the hash of the plan the user saw; if the file or the machine changed since, it shows the new plan instead of running. The terminal applies the plan it printed, not a re-read file.
- A step that fails stops the run with a clear message; running `up` again continues. A site `up` changes carries a saved mark from before the first change until the final check (its server, dev server and autostart workers really run); the mark records what that `up` did (linked the site, paused its dev server), and the next run finishes only that (Apply, HTTPS trust, the default server for a site it linked, un-pausing what it paused or created), never the user's older choices. A server, dev server or worker that doesn't come up fails the run with its log.
- **Up running.** While `up` runs, a per-site record (pid, checked against the running program; void after a crash or reboot) keeps the agent from waking the site's dev server (it shows a "setting up" page), keeps other Applies and the idle check away from it, and makes upgrade, PHP update and uninstall, Node uninstall, unlink and rename refuse. Ctrl+C, SIGTERM, SIGHUP and the panel's Stop end the setup command with its whole process group.

### `mullion init [--force]`

Writes `mullion.yml` from the project's current state in Mullion: PHP branch (not the patch), Node major, server, domains, workers, the database engine and name from `.env`, Redis and mail when `.env` points at Mullion's. `setup` is suggested from what the project has: `composer install`, the lockfile's Node install command, `php artisan migrate`. Never overwrites without `--force`.

A worker command or value that looks like it carries a secret is written as is only if the user confirms; otherwise it's left out with a note.

### Panel

A "Project file" card in the project's Settings:

- **No file:** "Create mullion.yml", with a preview.
- **File present:** in sync, or the list of differences with an **Apply** button. Apply shows the same plan with every command in full, and asks.
- **Invalid file:** the error with its line.
- Linking a folder that has a `mullion.yml` offers to apply it. It never applies it silently. A Node site linked that way waits with its dev server paused (no dependency install starts under the setup commands); Apply starts it after setup, or the first visit wakes it.
- `up` plans again once it holds the site's "up running" record (created exclusively) and runs only if that plan is the one shown; otherwise the terminal shows the new plan and asks again, and the panel answers that the plan changed. Closing the panel cancels its running jobs and their commands.

## 3. Sharing

### What the user sees

- **Share** button on the project page. It asks for the duration (30 minutes, 1 hour default, 4 hours, 8 hours) and shows a generated password that can be changed (8 characters or more).
- Then: the public link, the password, a QR code for the phone, a countdown, **Copy**, **Extend** and **Stop**. A badge on the site while it's shared, and a line on the Overview page listing every active share.
- **Open paths for webhooks:** a list of exact paths or `/prefix/*` that skip the password, since Stripe can't type one. Empty by default. `/*` is refused.
- **CLI:** `mullion share [site] [--for 1h] [--password …] [--open /stripe/webhook]`, `mullion share list`, `mullion share stop [site]`. The share command returns after printing the link.

### How it works

```
internet → Cloudflare → cloudflared → Mullion's gate (127.0.0.1, random port) → Mullion's Caddy → site
```

- One background process per share, `mullion share-serve` (hidden command). It owns the gate and the `cloudflared` child, so closing the panel doesn't stop the share, and there is one place that ends it.
- **The gate** is a Go reverse proxy to Mullion's Caddy for exactly one host. It sets the upstream host itself and never takes it from the request.
  - **Password:** a small login page, then a signed `HttpOnly; Secure; SameSite=Lax` cookie bound to this share. Not HTTP Basic: apps use the `Authorization` header themselves. The gate's cookie is removed before the request reaches the app, and the app can't set or clear it. The login page uses `Referrer-Policy: same-origin`: under `no-referrer` browsers post the form with `Origin: null`, which the gate refuses. The password reaches `share-serve` on stdin, never in its arguments or environment; cloudflared gets only a minimal allowlisted environment.
  - **Guessing:** constant-time comparison, a delay, and lock-out by client address (`Cf-Connecting-Ip`, IPv6 by /64; 5 failures lock out for 15 minutes). A global limit of 60 failures a minute also applies. Attempts are counted before the delay, so a burst gets no extra guesses. Someone with many addresses can pause new logins; visitors who already have the cookie keep working.
  - The login page says "Shared from Mullion", carries `X-Robots-Tag: noindex`, and doesn't reveal the site's name.
  - **Visitor address:** the app gets it in `Cf-Connecting-Ip` (set by the gate from the tunnel's single valid value; Mullion's Caddy passes that header on, while it replaces `X-Forwarded-For`). Any local program could send the header too, so it is a hint for logs and rate limits, not proof of identity.
- **Open paths** are matched on exactly the path that is forwarded: the request path is cleaned first, and a request whose raw path contains `..`, `//`, a backslash or an encoded slash/dot (`%2f`, `%5c`, `%2e`) never counts as open (nor does any other percent-encoding). One trailing slash is allowed and matched exactly. The query is forwarded untouched and not inspected, so on sites that route by query string (WordPress's `?rest_route=`, `?p=`) one open path opens the public pages: the share command refuses open paths there unless the user confirms (`share.OpenPathRisk`).
  - **Expiry** is checked on every request, not only by a timer, so a laptop that slept doesn't serve late. On expiry open connections are closed and the process exits.
- **Links inside the site.** Apps print `https://shop.test/...`. The gate rewrites the site's own origin to the public one in `Location`, cookie `Domain`, and bare hosts in `Content-Security-Policy`, and text bodies (HTML, CSS, JS, JSON, XML, including JSON's `\/` and URL-encoded origins). Bodies are rewritten as they stream, with constant memory and no size limit: only a possible partial match is held back, so streamed pages arrive as they are written. Binary, partial (206), br/zstd and download (`Content-Disposition: attachment`) responses pass untouched. The gate asks the site for an uncompressed response (and unpacks gzip from a site that compresses anyway); rewritten responses go out chunked with a weak `ETag`. The public origin is not mapped back in request bodies or queries (a `redirect_to` field comes back with the public host), and rewriting can break `integrity` and CSP hashes on pages that contain the site's URL. WebSockets pass through.
- **`cloudflared`:** downloaded on first use from Cloudflare's GitHub releases into `~/.mullion/cloudflared`, checked against GitHub's SHA-256 digest, like FrankenPHP. Started as a quick tunnel (no account), with `--no-autoupdate`, and with Mullion's own empty config file, because quick tunnels refuse to start when the user has a `config.yml`. The user's `~/.cloudflared` is never read or written. (Checked on 2026-12-26 with cloudflared 2026.12.2: it starts with an empty `--config` even when the user has a `config.yml`; the public name is read from `http://127.0.0.1:<metrics>/quicktunnel` and readiness from `/ready`.) Before the share shows as ready, the new name is looked up over DNS-over-HTTPS (1.1.1.1) until it resolves, at most 30 s, and never through the system resolver first: macOS caches a lookup made before the record exists as missing, and the user's browser would hit it.
- **No orphan tunnels.** A `cloudflared` that outlived its gate would point the internet at a local port another program may later open. It is tied to the gate process (a job object on Windows; on macOS its own process group, killed on every exit path), and the agent and every `mullion share` command sweep shares whose gate is gone or whose time is over.
- **State** in `~/.mullion/shares/<site>.json`, mode 0600: the pid, URL, expiry and open paths. The password is kept only as long as the share lives, so the panel can show it again.
- `mullion stop`, unlinking, renaming, and uninstalling Mullion end the share. A share does not come back after a reboot.

### Limits to refuse or explain

- **Refused:** Mullion's own tool sites (phpMyAdmin, Adminer, phpRedisAdmin, mongo-express, …). They are logged in to the databases.
- **Warned** before starting:
  - `APP_DEBUG=true`: error pages show code and configuration to visitors.
  - A Vite dev server running for a Laravel site (`public/hot`): its assets load from this machine only. Offer to say "run the build first".
- Quick tunnels allow 200 requests at a time and don't carry Server-Sent Events. Both are Cloudflare's limits, stated in the dialog's help.
- The dialog says the site becomes reachable from the internet through Cloudflare.

## Constraints

- Go, `CGO_ENABLED=0`. One new dependency is acceptable for YAML (`go.yaml.in/yaml/v3`). The QR code is drawn without a network call.
- `go test ./...` on macOS and `GOOS=windows go vet ./...` stay green. Tests never touch the real `~/.mullion`, hosts file, databases or sites.
- The panel keeps its look: existing cards, buttons, jobs and dialogs are reused.

## Approaches considered

- **Octane reload.** FrankenPHP's native watcher (chosen); a watcher of Mullion's own (more code for the same result); restarting the server on change (drops requests).
- **Project file.** YAML with explicit approval (chosen); applying automatically on link (runs a stranger's commands); a `composer.json`/`package.json` section (splits the setup between two files, and static sites have neither).
- **Sharing.** Cloudflare quick tunnel with Mullion's gate (chosen: no account, password and expiry enforced locally); Cloudflare Access (needs an account and a domain); ngrok (needs an account); exposing the site on the local network only (doesn't cover clients or webhooks).
