# FrankenPHP PHP versions and a default server — design

Date: 2026-11-23. Follows v2.6.0, which added per-site FrankenPHP.

## Intent

A site on FrankenPHP runs on the PHP built into the FrankenPHP binary. Today that is whatever the newest official release ships (v1.14.0 = PHP 8.6). The user wants to run FrankenPHP with an older PHP (say 8.3) for a project that needs it. They also want to manage FrankenPHP builds like PHP versions: install, update and uninstall them from the UI. And they want a global setting for the default server of new sites, with PHP-FPM staying the default.

## Goals

- Installable FrankenPHP builds for PHP 8.2, 8.3, 8.4, 8.5 and 8.6 on Apple Silicon Macs. Windows x64 gets the same where a build succeeds.
- A FrankenPHP card on the PHP page. It lists installed builds as "PHP 8.4 · FrankenPHP v1.14.0", installs a build by PHP branch, offers an update when there is a newer FrankenPHP tag or PHP patch for that branch, and uninstalls (refused while a site uses the build).
- Per-site choice of build. The project Settings "Server" select offers PHP-FPM and one entry per installed build ("FrankenPHP · PHP 8.4"), plus "Install another FrankenPHP…", which goes to the PHP page card.
- A global setting, "Default server for new sites": PHP-FPM (default) or FrankenPHP. It applies only to PHP sites the user links (UI link and `mullion link`), never to existing sites or to Mullion's own tool sites (phpMyAdmin, Adminer, phpRedisAdmin, mongo-express).
- CLI parity:
  - `mullion frankenphp list|install <branch>|update [<branch>]|uninstall <id>`
  - `mullion server <site> frankenphp [--php 8.4] [--worker]`

## Non-goals

- Building FrankenPHP on the user's machine.
- Intel Mac builds. The existing "keep this site on PHP-FPM" message stays.
- PHP below 8.2. FrankenPHP doesn't support it.
- Per-build php.ini or extension management. Builds keep the extensions of the official static build.

## Anti-goals

- Anything that installs tools on the user's system (Homebrew, autoconf, cmake…). The user had such tools removed before.
- Changing which server an existing site uses without the user asking.
- Unverified downloads. Every asset is checked against its GitHub SHA-256 digest, as today.

## Constraints

- Every official FrankenPHP release bundles a single PHP version: 1.14 → 8.6, 1.13.x → 8.5.
- The official mac build script (`build-static.sh`) brew-installs packages, and static-php-cli needs autoconf, cmake and others. So building must happen in CI.
- The official Windows workflow builds against the newest ZTS PHP from windows.php.net. Older branches need that step filtered to the branch. Whether 8.2–8.4 build there is unknown until tried.
- Must work on Mac and Windows. Mullion releases stay manual: no push or release without the user's go-ahead. The builds repo is different: the user chose to let its weekly runs publish on their own, because a new build reaches a machine only when someone clicks Update or Install.

## Approaches considered

1. **CI builds in the user's GitHub (chosen).** A workflow builds FrankenPHP for each PHP branch on GitHub's macOS arm64 and Windows runners and publishes the binaries as release assets. Mullion downloads them like the official ones. Installs take seconds, nothing gets installed on the machine, and Actions are free on public repos.
2. **Local build on the Mac.** Rejected. It needs Homebrew build tools and takes 20–40 minutes per version.
3. **Official builds only.** Rejected. That gives only 8.6 and 8.5.

## Design

### Build repository and workflow

- **Where:** a new public repo, `anabiiil/frankenphp-builds`. Not the mullion repo: its `v*` tags drive Mullion's own release, self-update and brew/scoop jobs.
- **When it runs:** manual dispatch, plus a weekly schedule.
  - Each run checks the newest stable `php/frankenphp` tag and the newest patch of each PHP branch, 8.2 through 8.6.
  - It builds only the combinations that aren't published yet.
- **First step (feasibility):** one trial dispatch building v1.14.0 with PHP 8.3 on Mac and Windows, before the rest is built around it. Any branch that won't build at the newest tag is left out of the matrix (or built at the newest tag that supports it) and isn't offered. That doesn't block the other branches.
- **Mac job (macos-15):** check out `php/frankenphp` at the tag, then run `PHP_VERSION=<x.y.z> FRANKENPHP_VERSION=<ver> ./build-static.sh`. This reuses the upstream script and its default extension set. Then run the upstream sanity checks: `version`, `php-cli -r`.
- **Windows job:** a copy of upstream `windows.yaml` with the PHP download filtered to the branch. If a branch fails on Windows, that job fails alone and the others still publish.
- **Release naming:** one release per FrankenPHP tag, tagged `v1.14.0` (same as upstream). Assets are named `frankenphp-mac-arm64-php8.4.27` and `frankenphp-windows-x86_64-php8.4.27.zip`, the same shapes as upstream, suffixed with the full PHP version. A new PHP patch adds assets to the existing release.
- **Verification:** GitHub fills each asset's `digest`, which Mullion requires. The workflow also attaches a build-provenance attestation (`actions/attest`) for anyone who wants to check by hand. Mullion doesn't verify attestations (builder's call: it would need sigstore code, and the trust root is the user's own repo either way).
- **Extensions:** the upstream default set (bcmath, ctype, curl, dom, gd, intl, mbstring, mysql/pgsql/sqlite PDO, redis, zip and the rest). It's close to what Mullion's static-php.dev PHP already ships. Nothing custom.

### Mullion: the build catalog

- A **build** is identified by its FrankenPHP tag and full PHP version. Its install folder under `FrankenDir` is `<tag>-php<x.y.z>`, for example `v1.14.0-php8.4.27`. The existing plain `<tag>` folders (official builds) stay valid. Their PHP version comes from the cached `php-version` file. Identifier validation must still forbid anything path-like.
- **Available builds** = the official latest release (its PHP read from the release notes is not reliable, so the catalog marks it as "bundled" and learns its PHP on install) plus every asset in `anabiiil/frankenphp-builds` releases matching this platform.
  - For each PHP branch, offer the newest (FrankenPHP tag, PHP patch) pair.
  - The builder may decide to always prefer our repo for every branch, including 8.6, if that's simpler. Official builds are then only kept as already installed.
- **Install branch:** resolve the newest build for that branch, then download, verify, extract and cache `php-version`, as `Install` does today.
- **Update branch:** install the newest build for the branch. Move every site on an older build of that branch to it (stop, retag, Apply). Then prune builds no site uses, as `UpdateFranken` does now but scoped to the branch.
- **Uninstall:** refused while any site is pinned to the build. The error names the sites.

### Per-site

- `config.Franken.Tag` holds the build id (`v1.14.0` or `v1.14.0-php8.4.27`).
- `SetSiteServer` gains a branch argument, which is optional:
  - With a branch: use the newest installed build of that branch, installing it first if missing.
  - Without one: keep the current build, else use the site's effective PHP branch (`site.PHP`, or the global PHP when the site follows it), installing that branch's build if needed.
  - **Never cross branches silently.** If no build exists for that branch (for example PHP 8.1, or Windows without that branch), the call fails with a message naming the branches that are available. The UI always passes an explicit branch from the select.
- The project Settings hint keeps saying which PHP Artisan and Composer use. A mismatch between the build's PHP branch and the site's PHP version gets a gentle warning line.

### Default server setting

- `Config.DefaultServer string` (`""` = php-fpm, `"frankenphp"`). It is a select on the global Settings page.
- On link of a PHP site with the default set to FrankenPHP, the site is linked as usual, then switched through the same path as `SetSiteServer(name, "frankenphp", branch="")`.
- If that switch fails (no build for its PHP branch, Intel Mac, offline), the site stays on PHP-FPM, and the link result says why. Linking must never fail because of it.

## Left to the builder

- Exact API shapes and the JS structure of the FrankenPHP card. Follow the PHP Versions card and the existing jobs/progress pattern for long installs.
- How the weekly workflow detects "already published": the release assets list is enough.
- Whether the workflow lives as one file with a matrix or as reusable mac/windows jobs.
