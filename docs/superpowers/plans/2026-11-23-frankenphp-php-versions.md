# FrankenPHP PHP Versions & Default Server Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Install, update and uninstall FrankenPHP builds by PHP branch (8.2–8.6), choose one per site, and set a global default server for newly linked PHP sites.

**Architecture:**
- A GitHub Actions workflow in `anabiiil/frankenphp-builds` builds FrankenPHP per PHP branch for mac-arm64 and windows-x64, and publishes them as release assets.
- Mullion's `internal/frankenphp` gains a build catalog read from that repo. Install folders become build ids (`v1.14.0-php8.4.27`).
- `internal/app` becomes branch-aware.
- The UI gets:
  - a FrankenPHP card on the PHP page
  - a per-build select in project Settings
  - a default-server select in global Settings

**Tech Stack:** Go (module `pm`, cobra), vanilla JS in `internal/ui/*.html|js`, GitHub Actions (macos-15, windows-latest), upstream `php/frankenphp` `build-static.sh` and `windows.yaml`.

**Spec:** `docs/superpowers/specs/2026-11-23-frankenphp-php-versions-design.md`

## Global Constraints

- PHP branches offered: 8.2, 8.3, 8.4, 8.5, 8.6. Only those that actually built for the platform are offered.
- Platforms: darwin/arm64 and windows/amd64. Intel Mac keeps the error "FrankenPHP has no build for Intel Macs — keep this site on PHP-FPM".
- Builds repo: `anabiiil/frankenphp-builds` (public, already created). Release tag = upstream tag (`v1.14.0`).
  - Mac asset: `frankenphp-mac-arm64-php<x.y.z>`.
  - Windows asset: `frankenphp-windows-x86_64-php<x.y.z>.zip`, a flat zip with `frankenphp.exe` at the root, like upstream.
- Every download is verified against the GitHub asset `digest` (`sha256:`). No digest → refuse.
- Build id = `<tag>-php<x.y.z>`. Legacy id = `<tag>` (v2.6.0 installs). Ids are validated so they can never be a path.
- Never cross PHP branches silently. Never change an existing site's server unasked.
- Default server applies only to user-linked PHP sites (UI link, `mullion link`). It never applies to tool sites. A failure leaves the site on PHP-FPM, and linking still succeeds.
- Nothing installs system tools on the user's Mac. Sandbox-only tests: never touch real HOME, `~/.mullion`, or real projects.
- Commits without Claude attribution. No push of mullion, and no release, until the user says so. The builds repo may be pushed to: the user approved creating it and auto-publishing.

## Review Focus

- **Legacy installs from v2.6.0** (`~/.mullion/frankenphp/v1.14.0`, sites pinned to `v1.14.0`): they must still list (branch from cached php-version), run, and update into `v1.14.0-php8.6.x`. Test: `TestLegacyTagListedAndUpdated` (Task 3).
- **Uninstalling a build a site uses** is refused, and the error names the sites. Test: `TestUninstallFrankenRefusedWhileUsed` (Task 3).
- **GitHub unreachable or rate-limited** when the PHP page loads: the card still shows installed builds, with an error line instead of the available list. Test: `TestFrankenBuildsOfflineStillListsInstalled` (Task 3).
- **A branch with no build for this platform** (for example 8.2 on Windows): a clear error listing the available branches. Test: `TestSetSiteServerMissingBranch` (Task 3).
- **Linking with default=FrankenPHP while offline:** the site is linked on PHP-FPM, and a message is returned. Test: `TestLinkDefaultFrankenFallsBack` (Task 4).

---

### Task 1: Builds repo workflow and trial build

**Files** (in a clone of `anabiiil/frankenphp-builds` under the scratchpad, pushed to GitHub):
- Create: `.github/workflows/build.yml`, `README.md`

**Interfaces:**
- Produces: GitHub releases shaped as in Global Constraints. Task 2 parses those asset names.

- [ ] **Step 1: Write `build.yml`**
  - Triggers:
    - `workflow_dispatch` with inputs `frankenphp` (tag, default empty = newest stable upstream) and `branches` (default `8.2 8.3 8.4 8.5 8.6`).
    - `schedule: cron '0 3 * * 1'`.
  - A `plan` job:
    - Resolve the upstream tag (`gh release view --repo php/frankenphp`).
    - For each branch, resolve the newest PHP patch:
      - Mac: from `https://www.php.net/releases/index.php?json&version=<branch>`.
      - Windows: from the newest `php-<x.y.z>(-N)?-Win32-vs\d+-x64.zip` of that branch in `https://downloads.php.net/~windows/releases/`.
    - Emit a matrix of (os, branch, phpVersion) whose asset is not yet in our release `<tag>`.
  - **Mac job (`macos-15`, `HOMEBREW_NO_AUTO_UPDATE=1`):**
    - Check out `php/frankenphp` at the tag.
    - Run upstream `.github/actions/setup-go`.
    - Run `PHP_VERSION=<x.y.z> FRANKENPHP_VERSION=<ver> ./build-static.sh`.
    - Run the sanity checks `version` and `php-cli -r "echo PHP_VERSION;"`. The output must equal `<x.y.z>`.
    - Rename to the asset name.
  - **Windows job:**
    - Copy upstream `windows.yaml`'s build steps at that tag.
    - Change "Download PHP" to filter links to `php-<branch>.`.
    - Zip flat, as upstream does.
  - **Publish step (each job):**
    - `gh release create <tag> --repo anabiiil/frankenphp-builds --title "FrankenPHP <tag>" --notes ...` if missing.
    - `gh release upload <tag> <asset> --clobber`.
    - `actions/attest` the asset.
    - `permissions: contents: write, id-token: write, attestations: write`.
  - `fail-fast: false`.

- [ ] **Step 2: Push, then dispatch a trial with `branches=8.3`**
  - Run: `gh workflow run build.yml --repo anabiiil/frankenphp-builds -f branches=8.3`, then `gh run watch`.
  - Expected: both jobs green, and the release `v1.14.0` has `frankenphp-mac-arm64-php8.3.*` and `frankenphp-windows-x86_64-php8.3.*.zip` with digests (`gh api repos/anabiiil/frankenphp-builds/releases/tags/v1.14.0 --jq '.assets[]|.name+" "+.digest'`).
  - If a platform fails for 8.3, read the log. Fix it if the cause is the workflow. If FrankenPHP itself doesn't support that branch at this tag, record it in the README and drop the branch from the default list.

- [ ] **Step 3: Download the mac asset into a fresh scratchpad dir and run `<bin> -v`**
  - Expected: `FrankenPHP v1.14.0 PHP 8.3.x`.

- [ ] **Step 4: Dispatch the full list, and verify that each successful branch's assets exist**
  - Record which (os, branch) failed in the README.

### Task 2: Build catalog in `internal/frankenphp`

**Files:**
- Modify: `internal/frankenphp/release.go`, `install.go`
- Create: `internal/frankenphp/builds.go`
- Test: `internal/frankenphp/builds_test.go`, and adjust existing tests

**Interfaces:**
- Produces:
  - `var BuildsAPI = "https://api.github.com/repos/anabiiil/frankenphp-builds/releases"`
  - `type Release struct { Tag, ID, PHP string; Asset Asset }`. `ID` is the folder name. `PHP` is the full version (`""` for a legacy official release).
  - `func Available(ctx context.Context) ([]Release, error)`: the newest build per PHP branch for this platform, sorted by branch descending. "Newest" means the higher PHP patch, then the higher tag.
  - `func Branch(php string) string`: `"8.4.27"` → `"8.4"`.
  - `func BuildID(tag, php string) string`: `"v1.14.0-php8.4.27"`.
  - `func validID(id string) bool`: accepts `vX.Y.Z` or `vX.Y.Z-phpA.B.C`. It replaces `validTag` in Install, Installed, Binary, CachedPHPVersion and Remove.
  - `type InstalledBuild struct { ID, Tag, PHP, Branch string }`. `func InstalledBuilds(paths pmdir.Paths) []InstalledBuild` sorts newest branch first. PHP comes from `CachedPHPVersion`, and Branch is `""` if unknown.
  - `Install(ctx, paths, rel Release, progress)`: uses `rel.ID` (falling back to `rel.Tag`) for the folder. Progress reads "Downloading FrankenPHP v1.14.0 (PHP 8.4.27, 64 MB)…".
  - Keep `Latest` and `Installed` working. `Installed` returns ids.

- [ ] **Step 1: Write failing tests** with an httptest server standing in for `BuildsAPI`:
  - `TestAvailablePicksNewestPerBranch`:
    - Assets: `-php8.4.26`/`v1.13.2`, `-php8.4.27`/`v1.14.0`, `-php8.3.30`/`v1.14.0`, and an asset without a digest (skipped).
    - Expect `[{ID:"v1.14.0-php8.4.27"…},{ID:"v1.14.0-php8.3.30"…}]` on darwin/arm64.
    - Windows picks the `.zip` names.
  - `TestValidID`:
    - Valid: `v1.14.0`, `v1.14.0-php8.4.27`.
    - Invalid: `v1.14.0-php8.4`, `../x`, `v1.14.0-php8.4.27/..`.
  - `TestInstalledBuildsMixesLegacy`: a folder `v1.14.0` with php-version `8.6.0` and a folder `v1.14.0-php8.4.27` → branches `8.6` and `8.4`.
  - `TestInstallUsesID`: the folder `v1.14.0-php8.4.27` is created and the digest is checked (reuse the existing install test helpers).

- [ ] **Step 2: Run** `go test ./internal/frankenphp/`. Expect FAIL (undefined).

- [ ] **Step 3: Implement.** Asset regexps:
  - `^frankenphp-mac-arm64-php(\d+\.\d+\.\d+)$`
  - `^frankenphp-windows-x86_64-php(\d+\.\d+\.\d+)\.zip$`
  - Use `assetName`'s platform check for the Intel and unsupported errors.

- [ ] **Step 4: Run** `go test ./internal/frankenphp/ && gofmt -l internal/`. Expect PASS and no files.

- [ ] **Step 5: Commit**: "FrankenPHP: build catalog per PHP branch from anabiiil/frankenphp-builds".

### Task 3: Branch-aware app operations

**Files:**
- Modify: `internal/app/franken.go`, `cmd/franken.go`
- Test: `internal/app/franken_test.go`

**Interfaces:**
- Consumes: Task 2.
- Swappable vars: `availableFranken = frankenphp.Available`, `installFranken`, `ensureFranken`, `stopFranken`.
- Produces:
  - `SetSiteServer(ctx, name, server, branch string, worker bool, progress func(string)) error`.
    - With `branch == ""`:
      - keep the current build;
      - else use `Branch(a.SiteVersion(site))`.
    - Resolve to the newest installed build of that branch, else install `Available`'s build for it.
    - If neither exists, return `fmt.Errorf("no FrankenPHP build for PHP %s on this computer — available: %s", branch, list)`.
    - A branch different from the site's current build switches build (stop, retag, keep port).
  - `InstallFrankenBranch(ctx, branch string, progress) (id string, err error)`.
  - `UpdateFranken(ctx, branch string, progress) ([]string, error)`.
    - For each installed branch (or just `branch`), install the newer `Available` build if there is one, and move that branch's sites to it.
    - Then prune unused builds of updated branches only.
    - Returns the new ids.
  - `UninstallFranken(id string) error`. While a site uses the build it refuses with `"FrankenPHP <id> is used by <a, b> — switch them first"`.
  - `type FrankenBuild struct { ID, Tag, PHP, Branch string; Sites []string; Update string }` (json camelCase), plus:
    ```go
    type FrankenBuilds struct {
        Installed []FrankenBuild
        Available []struct{ Branch, PHP, Tag, ID string }
        Error     string
        Supported bool
    }
    ```
    `func (a *App) FrankenBuilds(ctx) FrankenBuilds`.
  - `FrankenInfo` gains `Branch string`.
  - CLI:
    - `mullion frankenphp list` (installed and available)
    - `mullion frankenphp install <branch>`
    - `mullion frankenphp update [<branch>]`
    - `mullion frankenphp uninstall <id>`
    - `mullion server <site> frankenphp --php <branch>`

- [ ] **Step 1: Write failing tests.** Use fakes, a sandbox `pmdir.Paths`, and `t.TempDir` for HOME.
  - `TestSetSiteServerUsesSitePHPBranch`: global PHP is 8.3.30, and Available has 8.3 and 8.6 → the site gets the `-php8.3.x` id.
  - `TestSetSiteServerMissingBranch`: the site is on 8.1 → the error contains "no FrankenPHP build for PHP 8.1" and the available list. The site stays fpm.
  - `TestSetSiteServerSwitchBranchKeepsPort`.
  - `TestUpdateFrankenPerBranch`:
    - Before: 8.4.26 installed and used, and 8.3 installed.
    - Available: 8.4.27.
    - Result: the site moves to the new build, the old 8.4 build is removed, and the 8.3 build is untouched.
  - `TestLegacyTagListedAndUpdated`: the legacy `v1.14.0` with php-version 8.6.0, used by a site. Updating 8.6 moves the site to `v1.14.0-php8.6.1` and removes the legacy folder.
  - `TestUninstallFrankenRefusedWhileUsed`.
  - `TestFrankenBuildsOfflineStillListsInstalled`: `availableFranken` returns an error → `Installed` is filled and `Error` is set.

- [ ] **Step 2: Run** `go test ./internal/app/ -run Franken`. Expect FAIL.

- [ ] **Step 3: Implement.** Update `/api/sites/server` and `cmd` callers to the new `SetSiteServer` signature, passing `""` for now in UI code. `go build ./...` must pass.

- [ ] **Step 4: Run** `go test ./... && go vet ./... && gofmt -l .`. Expect PASS and no files.

- [ ] **Step 5: Commit**: "FrankenPHP: per-branch install, update, uninstall and site switching".

### Task 4: Default server setting and link hook

**Files:**
- Modify: `internal/config/config.go` (`Config.DefaultServer string \`json:"defaultServer,omitempty"\``)
- Modify: `internal/app/franken.go` (`func (a *App) ApplyDefaultServer(ctx, name string, progress) (note string)`)
- Modify: `internal/ui/ui.go` link handler, `cmd/link.go`, `cmd/franken.go` (`mullion server --default [fpm|frankenphp]`, which prints the current default with no value)
- Test: `internal/app/franken_test.go`, `internal/ui/link_test.go`

**Interfaces:**
- Produces:
  - `ApplyDefaultServer`:
    - Returns `""` when the default is fpm or the site isn't PHP.
    - Otherwise it calls `SetSiteServer(ctx, name, "frankenphp", "", false, progress)`.
    - On error it returns `"kept on PHP-FPM: <err>"` and leaves the site on fpm. It never returns an error.
  - `func (a *App) SetDefaultServer(server string) error`: accepts `""`, `fpm`, `php-fpm`, `frankenphp`, and stores `""` or `"frankenphp"`.
  - API:
    - `POST /api/settings/default-server {server}` → `{server}`.
    - `GET` (empty body) returns the current value.

- [ ] **Step 1: Write failing tests**
  - `TestLinkDefaultFrankenFallsBack`: the default is frankenphp and `availableFranken` errors → the site is on fpm and the note starts with "kept on PHP-FPM".
  - `TestLinkDefaultFrankenUsesSiteBranch`.
  - `TestDefaultServerNotAppliedToToolSites`: `ApplyDefaultServer` isn't called from phpmyadmin, adminer, redisadmin or mongoexpress `AddSite` paths. This is asserted by calling the phpMyAdmin link path in a sandbox and checking `Server == ""`.
  - `TestSetDefaultServerValidates`.

- [ ] **Step 2: Run** them. Expect FAIL.

- [ ] **Step 3: Implement.**
  - **UI link:** run `ApplyDefaultServer` inside the existing background apply job before Apply. The job's result includes the note.
  - **CLI link:** call it after `AddSite` and before `Apply`, and print the note if there is one.

- [ ] **Step 4: Run** `go test ./... && gofmt -l .`. Expect PASS.

- [ ] **Step 5: Commit**: "Default server setting for newly linked PHP sites".

### Task 5: UI — FrankenPHP card, per-site build select, Settings default

**Files:**
- Modify:
  - `internal/ui/ui.go` (`registerFranken`)
  - `internal/ui/index.html` (PHP page card after the Versions card; Settings card "PHP sites")
  - `internal/ui/project.js` (`renderSettings` Server row, `paintFranken`, `setServer`)
- Test: `internal/ui/ui_test.go`

**Interfaces:**
- Consumes: Tasks 3 and 4.
- API:
  - `/api/frankenphp/builds` → `FrankenBuilds`.
  - `/api/frankenphp/install {branch}` → job.
  - `/api/frankenphp/update {branch}` → job (`branch` empty = all).
  - `/api/frankenphp/uninstall {id}`.
  - `/api/sites/server {name, server, branch, worker}`.
  - Remove `/api/frankenphp/latest`. The card's `Update` field replaces it.
- **PHP page card "FrankenPHP":**
  - A row with a select of available branches not yet installed ("PHP 8.3 · FrankenPHP v1.14.0") and an **Install** button.
  - A table of installed builds:
    - mono "PHP 8.4.27 · FrankenPHP v1.14.0"
    - a badge with the sites using it
    - an "Update to …" button when `update` is set
    - **Uninstall** (danger, confirmModal) or a muted "used by N sites".
  - On an unsupported platform the card body shows the Intel message only.
  - If there's an `error`, a muted line under the table.
- **Project Settings Server select:**
  - Options: `PHP-FPM (default)`, one `FrankenPHP · PHP <branch>` option per installed branch, and `Install another FrankenPHP…`. The last one navigates to the PHP page and scrolls to the card.
  - The value encodes `frankenphp:<branch>`.
  - The sub-line keeps the worker, log and running status. Replace the "Update FrankenPHP" button with the card's update for that build.
  - When the build branch differs from `Branch(site PHP)`, add the hint "FrankenPHP runs PHP X; Artisan and Composer use PHP Y."
- **Settings page card "PHP sites":** a select "Default server for new sites": `PHP-FPM` / `FrankenPHP`, with the hint "Applies to sites you link from now on. Existing sites keep their server."
- **Link toast:** if the job result has a note, show it.

- [ ] **Step 1: Write failing Go tests** for the endpoints:
  - `TestFrankenBuildsEndpoint`: shape includes `installed`, `available`, `supported`.
  - `TestUninstallEndpointRefusesUsed`.
  - `TestDefaultServerEndpointRoundTrip`.

- [ ] **Step 2: Run** them. Expect FAIL.

- [ ] **Step 3: Implement the endpoints, HTML and JS.** Follow the PHP Versions card markup (`section.card > .card-head + .card-body`, `table`, `runJob`/`act`, `confirmModal`). For the project page, follow the existing `jobResult` flow.

- [ ] **Step 4: Run** `go test ./internal/ui/ && node --check` on the extracted index.html script if the existing tests do so. Expect PASS.

- [ ] **Step 5: Verify in the real app**
  - Build into the Cellar, restart the agent and the app (see the local install memory).
  - Open the app's PHP page in the built-in browser and check the card. Install branch 8.3. Do not switch any real site.
  - Check the Settings select.
  - Uninstall the test build afterwards.

- [ ] **Step 6: Commit**: "UI: FrankenPHP builds card, per-site PHP branch, default server setting".

### Task 6: Changelog and docs

- [ ] Add a `## Unreleased` section to `CHANGELOG.md`:
  - "FrankenPHP with PHP 8.2–8.6: install builds per PHP version from the PHP page, choose one per site."
  - "Default server for new sites in Settings."
  - Windows branch availability, as Task 1 recorded it.
- [ ] Update `mullion server` and `mullion frankenphp` help text.
- [ ] Commit: "Changelog: FrankenPHP PHP versions".
