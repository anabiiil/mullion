package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"pm/internal/caddy"
	"pm/internal/config"
	"pm/internal/frankenphp"
)

// The FrankenPHP hooks that download or start and stop real processes:
// variables, so this package's tests swap in fakes and never spawn one.
var (
	ensureFranken    = frankenphp.Ensure
	stopFranken      = frankenphp.Stop
	availableFranken = frankenphp.Available
	installFranken   = frankenphp.Install
)

// frankenServer is the config value of a site on FrankenPHP.
const frankenServer = "frankenphp"

// errOctaneMissing is worker mode's refusal without Laravel Octane.
var errOctaneMissing = errors.New("worker mode needs Laravel Octane — run: composer require laravel/octane")

// SetSiteServer switches a PHP site between the shared php-fpm ("" or
// "fpm") and its own FrankenPHP server ("frankenphp"), worker mode
// (Laravel Octane) included.
//
// FrankenPHP embeds its own PHP, so the build is picked by PHP branch
// ("8.4"): branch, or else the build the site already runs, or else the
// branch of the site's PHP. The newest installed build of the branch is
// used, and the published one is installed when there is none. Choosing
// another branch for a site on FrankenPHP stops its server and keeps its
// port.
func (a *App) SetSiteServer(ctx context.Context, name, server, branch string, worker bool, progress func(string)) error {
	site := a.State.FindSite(name)
	if site == nil {
		return fmt.Errorf("no site named %q", name)
	}
	if !site.IsPHP() {
		return fmt.Errorf("only PHP sites can run on FrankenPHP")
	}
	switch strings.ToLower(strings.TrimSpace(server)) {
	case "", "fpm", "php-fpm":
		if worker {
			return fmt.Errorf("worker mode is a FrankenPHP option — run: mullion server %s frankenphp --worker", site.Name)
		}
		if strings.TrimSpace(branch) != "" {
			return fmt.Errorf("--php picks a FrankenPHP build — php-fpm sites use: mullion isolate")
		}
		stopFranken(a.Paths, site.Name)
		site.Server = ""
		site.Franken = nil
		return a.applyIfEnabled()
	case frankenServer:
	default:
		return errors.New("server must be fpm or frankenphp")
	}
	if worker && !octaneInstalled(site.Path) {
		return errOctaneMissing
	}

	current := site.OnFranken() && site.Franken != nil && site.Franken.Tag != "" && site.Franken.Port > 0
	if branch == "" && current {
		site.Franken.Worker = worker // keep the pinned build and the port
		return a.applyIfEnabled()
	}
	if branch == "" {
		branch = frankenphp.Branch(a.SiteVersion(*site))
		if branch == "" {
			return fmt.Errorf("%s has no PHP version — choose one: mullion server %s frankenphp --php 8.4", site.Name, site.Name)
		}
	}
	branch, err := normalizeBranch(branch)
	if err != nil {
		return err
	}
	if current && a.frankenBranchOf(site.Franken.Tag) == branch {
		site.Franken.Worker = worker
		return a.applyIfEnabled()
	}
	id, err := a.InstallFrankenBranch(ctx, branch, progress)
	if err != nil {
		return err
	}
	if current {
		stopFranken(a.Paths, site.Name) // it restarts on the new build
		site.Franken.Tag, site.Franken.Worker = id, worker
		return a.applyIfEnabled()
	}
	site.Server = frankenServer
	site.Franken = &config.Franken{
		Tag:    id,
		Worker: worker,
		Port:   a.assignFrankenPort(site.Name),
	}
	return a.applyIfEnabled()
}

// SetDefaultServer sets what newly linked PHP sites run on: "" or "fpm"
// ("php-fpm") for the shared php-fpm, "frankenphp" for their own
// FrankenPHP server. Sites linked already keep theirs.
func (a *App) SetDefaultServer(server string) error {
	switch strings.ToLower(strings.TrimSpace(server)) {
	case "", "fpm", "php-fpm":
		a.State.Config.DefaultServer = ""
	case frankenServer:
		a.State.Config.DefaultServer = frankenServer
	default:
		return errors.New("server must be fpm or frankenphp")
	}
	return a.State.Save()
}

// ApplyDefaultServer puts a site the user has just linked on the default
// server. It only does something when that is FrankenPHP and the site is
// PHP. Linking must not fail over it: when FrankenPHP cannot be set up
// (no build for the site's PHP, offline, an Intel Mac) the site stays on
// php-fpm and the note says why; it is "" when nothing needs saying.
//
// The caller applies afterwards, as it does for any new site, so the
// switch only saves the state here.
func (a *App) ApplyDefaultServer(ctx context.Context, name string, progress func(string)) (note string) {
	if a.State.Config.DefaultServer != frankenServer {
		return ""
	}
	site := a.State.FindSite(name)
	if site == nil || !site.IsPHP() {
		return ""
	}
	prev := a.skipApply
	a.skipApply = true
	defer func() { a.skipApply = prev }()
	if err := a.SetSiteServer(ctx, name, frankenServer, "", false, progress); err != nil {
		return "kept on PHP-FPM: " + err.Error()
	}
	return ""
}

// normalizeBranch accepts "8.4" (or a full "8.4.27") and returns the
// branch, refusing anything else.
func normalizeBranch(b string) (string, error) {
	b = strings.TrimSpace(b)
	if full := frankenphp.Branch(b); full != "" {
		return full, nil
	}
	if frankenphp.Branch(b+".0") == b {
		return b, nil
	}
	return "", fmt.Errorf("%q is not a PHP version like 8.4", b)
}

// frankenBranchOf is the PHP branch of an installed build ("" when it
// is not installed or its PHP is unknown).
func (a *App) frankenBranchOf(id string) string {
	for _, b := range frankenphp.InstalledBuilds(a.Paths) {
		if b.ID == id {
			return b.Branch
		}
	}
	return ""
}

// bestFranken is the newest installed build of each PHP branch: the
// higher PHP patch, then the higher tag, then a per-PHP folder over a
// legacy one.
func bestFranken(builds []frankenphp.InstalledBuild) map[string]frankenphp.InstalledBuild {
	best := map[string]frankenphp.InstalledBuild{}
	for _, b := range builds {
		if b.Branch == "" {
			continue
		}
		cur, ok := best[b.Branch]
		if !ok || frankenphp.NewerBuild(b.Tag, b.PHP, cur.Tag, cur.PHP) ||
			(b.PHP == cur.PHP && b.Tag == cur.Tag && cur.ID == cur.Tag && b.ID != b.Tag) {
			best[b.Branch] = b
		}
	}
	return best
}

// frankenUpdate reports whether the published build rel replaces the
// installed build cur of the same branch: a higher PHP patch or tag, or
// the same build for a legacy folder (named by tag only), which moves it
// into the per-PHP scheme.
func frankenUpdate(cur frankenphp.InstalledBuild, rel frankenphp.Release) bool {
	if rel.ID == "" || rel.ID == cur.ID {
		return false
	}
	if frankenphp.NewerBuild(rel.Tag, rel.PHP, cur.Tag, cur.PHP) {
		return true
	}
	return cur.ID == cur.Tag && rel.PHP == cur.PHP && rel.Tag == cur.Tag
}

// releaseForBranch is the published build of a branch, if any.
func releaseForBranch(rels []frankenphp.Release, branch string) (frankenphp.Release, bool) {
	for _, r := range rels {
		if frankenphp.Branch(r.PHP) == branch {
			return r, true
		}
	}
	return frankenphp.Release{}, false
}

// InstallFrankenBranch makes sure a FrankenPHP build of a PHP branch is
// installed and returns its id: the newest installed one, or else the
// published one, downloaded now.
func (a *App) InstallFrankenBranch(ctx context.Context, branch string, progress func(string)) (string, error) {
	branch, err := normalizeBranch(branch)
	if err != nil {
		return "", err
	}
	installed := frankenphp.InstalledBuilds(a.Paths)
	if b, ok := bestFranken(installed)[branch]; ok {
		return b.ID, nil
	}
	rels, err := availableFranken(ctx)
	if err != nil {
		return "", err
	}
	rel, ok := releaseForBranch(rels, branch)
	if !ok {
		set := map[string]bool{}
		for _, b := range installed {
			if b.Branch != "" {
				set[b.Branch] = true
			}
		}
		for _, r := range rels {
			if br := frankenphp.Branch(r.PHP); br != "" {
				set[br] = true
			}
		}
		list := "none"
		if len(set) > 0 {
			list = strings.Join(sortBranches(set), ", ")
		}
		return "", fmt.Errorf("no FrankenPHP build for PHP %s on this computer — available: %s", branch, list)
	}
	if err := a.installFrankenRelease(ctx, rel, progress); err != nil {
		return "", err
	}
	return rel.ID, nil
}

// installFrankenRelease downloads a build. Nothing should run a build
// that isn't installed, but a leftover would hold the folder Install
// replaces (Windows locks the exe), so its sites are stopped first.
func (a *App) installFrankenRelease(ctx context.Context, rel frankenphp.Release, progress func(string)) error {
	for _, s := range a.State.Sites {
		if s.OnFranken() && s.Franken != nil && s.Franken.Tag == rel.ID {
			stopFranken(a.Paths, s.Name)
		}
	}
	if err := installFranken(ctx, a.Paths, rel, progress); err != nil {
		return err
	}
	for _, id := range frankenphp.Installed(a.Paths) {
		if id == rel.ID {
			return nil
		}
	}
	return fmt.Errorf("FrankenPHP %s did not install", rel.ID)
}

// sortBranches lists a set of PHP branches, highest first.
func sortBranches(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for b := range set {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		return frankenphp.NewerBuild("v0.0.0", out[i]+".0", "v0.0.0", out[j]+".0")
	})
	return out
}

// assignFrankenPort picks a free FrankenPHP port for a site. Worker mode
// also binds port+1000 (Octane's admin port), so both must be free.
func (a *App) assignFrankenPort(name string) int {
	used := a.usedFrankenPorts(name)
	for {
		p := frankenphp.AssignPort(used)
		if !used[p+1000] {
			return p
		}
		used[p] = true
	}
}

// usedFrankenPorts is every port another site holds: dev-server ports
// and other FrankenPHP servers' ports and worker admin ports (+1000).
func (a *App) usedFrankenPorts(except string) map[int]bool {
	used := map[int]bool{}
	for _, s := range a.State.Sites {
		if s.DevPort > 0 {
			used[s.DevPort] = true
		}
		if s.Franken != nil && s.Franken.Port > 0 && !strings.EqualFold(s.Name, except) {
			used[s.Franken.Port] = true
			used[s.Franken.Port+1000] = true
		}
	}
	return used
}

// UpdateFranken installs, for each installed PHP branch (or only
// branch), the published build when it is newer than the installed one,
// and moves that branch's FrankenPHP sites onto it (their servers
// restart on the next Apply). Sites of the branch pinned to an older
// build than the branch's best — also when nothing new is published —
// move too. Then the builds of those branches no site uses any more are
// deleted. It returns the ids of the builds installed now.
func (a *App) UpdateFranken(ctx context.Context, branch string, progress func(string)) ([]string, error) {
	installed := frankenphp.InstalledBuilds(a.Paths)
	best := bestFranken(installed)
	var branches []string
	if branch != "" {
		b, err := normalizeBranch(branch)
		if err != nil {
			return nil, err
		}
		if _, ok := best[b]; !ok {
			return nil, fmt.Errorf("FrankenPHP for PHP %s is not installed — run: mullion frankenphp install %s", b, b)
		}
		branches = []string{b}
	} else {
		set := map[string]bool{}
		for b := range best {
			set[b] = true
		}
		branches = sortBranches(set)
	}
	if len(branches) == 0 {
		return []string{}, nil
	}
	rels, err := availableFranken(ctx)
	if err != nil {
		return nil, err
	}
	branchOf := map[string]string{}
	for _, b := range installed {
		branchOf[b.ID] = b.Branch
	}
	ids := []string{}  // builds installed now
	keep := []string{} // the build each moved branch ends on
	changed := false
	for _, b := range branches {
		target := best[b].ID
		if rel, ok := releaseForBranch(rels, b); ok && frankenUpdate(best[b], rel) {
			if err := a.installFrankenRelease(ctx, rel, progress); err != nil {
				if changed { // keep the branches already moved
					if aerr := a.applyIfEnabled(); aerr == nil {
						a.pruneFranken(keep)
					}
				}
				return ids, err
			}
			ids = append(ids, rel.ID)
			target = rel.ID
		}
		// Sites of the branch on an older build than its best — an
		// update, or a legacy folder left beside the per-PHP one — move.
		moved := target != best[b].ID // a build was installed
		for i := range a.State.Sites {
			s := &a.State.Sites[i]
			if s.Franken == nil || s.Franken.Tag == target || branchOf[s.Franken.Tag] != b {
				continue
			}
			stopFranken(a.Paths, s.Name)
			s.Franken.Tag = target
			moved = true
		}
		if moved {
			keep = append(keep, target)
			changed = true
		}
	}
	if !changed {
		return ids, nil
	}
	if err := a.applyIfEnabled(); err != nil {
		return ids, err
	}
	a.pruneFranken(keep)
	return ids, nil
}

// usesFranken is the one answer to "does this site use build id": its
// pin says so, whatever its server field holds.
func usesFranken(s config.Site, id string) bool {
	return s.Franken != nil && s.Franken.Tag == id
}

// pruneFranken deletes the installed builds of the branches of keep (the
// builds just installed) that no site is pinned to. Each is about 200 MB.
// Other branches are left alone.
func (a *App) pruneFranken(keep []string) {
	used := map[string]bool{}
	for _, id := range keep {
		used[id] = true
	}
	builds := frankenphp.InstalledBuilds(a.Paths)
	for _, b := range builds {
		for _, s := range a.State.Sites {
			if usesFranken(s, b.ID) {
				used[b.ID] = true
			}
		}
	}
	updated := map[string]bool{}
	for _, b := range builds {
		if used[b.ID] && b.Branch != "" {
			for _, id := range keep {
				if b.ID == id {
					updated[b.Branch] = true
				}
			}
		}
	}
	for _, b := range builds {
		if used[b.ID] || !updated[b.Branch] {
			continue
		}
		if err := frankenphp.Remove(a.Paths, b.ID); err != nil {
			fmt.Printf("warning: could not delete FrankenPHP %s: %v\n", b.ID, err)
		}
	}
}

// UninstallFranken deletes an installed build no site runs on.
func (a *App) UninstallFranken(id string) error {
	found := false
	for _, have := range frankenphp.Installed(a.Paths) {
		found = found || have == id
	}
	if !found {
		return fmt.Errorf("FrankenPHP %s is not installed", id)
	}
	var users []string
	for _, s := range a.State.Sites {
		if usesFranken(s, id) {
			users = append(users, s.Name)
		}
	}
	if len(users) > 0 {
		return fmt.Errorf("FrankenPHP %s is used by %s — switch them first", id, strings.Join(users, ", "))
	}
	return frankenphp.Remove(a.Paths, id)
}

// FrankenBuild is an installed FrankenPHP build, the sites on it and,
// when a newer one of its branch is published, that build's id.
type FrankenBuild struct {
	ID     string   `json:"id"`
	Tag    string   `json:"tag"`
	PHP    string   `json:"php"`
	Branch string   `json:"branch"`
	Sites  []string `json:"sites"`
	Update string   `json:"update,omitempty"`
}

// FrankenRelease is a published build: the newest of its PHP branch.
type FrankenRelease struct {
	Branch string `json:"branch"`
	PHP    string `json:"php"`
	Tag    string `json:"tag"`
	ID     string `json:"id"`
}

// FrankenBuilds is what is installed and what can be installed. Error
// is the release lookup's failure (installed builds are still listed);
// Supported is false only on a platform without FrankenPHP builds.
type FrankenBuilds struct {
	Installed []FrankenBuild   `json:"installed"`
	Available []FrankenRelease `json:"available"`
	Error     string           `json:"error,omitempty"`
	Supported bool             `json:"supported"`
}

// FrankenBuilds lists the installed builds and the published ones.
func (a *App) FrankenBuilds(ctx context.Context) FrankenBuilds {
	out := FrankenBuilds{Installed: []FrankenBuild{}, Available: []FrankenRelease{}, Supported: true}
	rels, err := availableFranken(ctx)
	if err != nil {
		out.Error = err.Error()
		out.Supported = !errors.Is(err, frankenphp.ErrUnsupported)
	}
	for _, r := range rels {
		out.Available = append(out.Available, FrankenRelease{Branch: frankenphp.Branch(r.PHP), PHP: r.PHP, Tag: r.Tag, ID: r.ID})
	}
	installed := frankenphp.InstalledBuilds(a.Paths)
	best := bestFranken(installed)
	for _, b := range installed {
		fb := FrankenBuild{ID: b.ID, Tag: b.Tag, PHP: b.PHP, Branch: b.Branch, Sites: []string{}}
		for _, s := range a.State.Sites {
			if s.OnFranken() && s.Franken != nil && s.Franken.Tag == b.ID {
				fb.Sites = append(fb.Sites, s.Name)
			}
		}
		if rel, ok := releaseForBranch(rels, b.Branch); ok && b.Branch != "" && rel.ID != b.ID &&
			frankenUpdate(best[b.Branch], rel) {
			fb.Update = rel.ID
		}
		out.Installed = append(out.Installed, fb)
	}
	return out
}

// frankenSiteConf is the site's FrankenPHP server configuration: what
// php_fastcgi sites get in Mullion's main Caddyfile (watcher prepend,
// production-like env and OPcache) goes into the site's own instead.
func (a *App) frankenSiteConf(s config.Site) frankenphp.SiteConf {
	c := frankenphp.SiteConf{
		Name:          s.Name,
		Root:          caddy.DocRoot(s.Path),
		Secure:        s.Secure,
		FreezeOpcache: s.ProdMode(),
	}
	if s.Franken != nil {
		c.Port = s.Franken.Port
	}
	if w := a.watchCaddyConf(s); w != nil {
		c.Prepend, c.WatchDir = w.Prepend, w.Dir
	}
	if p := a.prodCaddyConf(s); p != nil {
		c.Env = p.Env
	}
	return c
}

// EnsureFrankenServers brings up the FrankenPHP server of every site on
// FrankenPHP and returns their ports. A site that fails to start is
// reported but does not block the others — its host serves a clear 503
// instead. Servers of sites no longer on FrankenPHP (unlinked, renamed,
// switched back to php-fpm) are stopped.
func (a *App) EnsureFrankenServers() map[string]int {
	ports := map[string]int{}
	keep := map[string]bool{}
	for _, s := range a.State.Sites {
		if s.OnFranken() {
			keep[strings.ToLower(s.Name)] = true
		}
	}
	for _, name := range frankenphp.Sites(a.Paths) {
		if !keep[strings.ToLower(name)] {
			stopFranken(a.Paths, name)
		}
	}
	for _, s := range a.State.Sites {
		if !s.OnFranken() {
			continue
		}
		if s.Franken == nil || s.Franken.Tag == "" || s.Franken.Port <= 0 {
			fmt.Printf("warning: %s: no FrankenPHP release or port set — run: mullion server %s frankenphp\n", s.Name, s.Name)
			continue
		}
		bin := frankenphp.Binary(a.Paths, s.Franken.Tag)
		if st, err := os.Stat(bin); err != nil || st.IsDir() {
			fmt.Printf("warning: %s: FrankenPHP %s is not installed — run: mullion server %s frankenphp --php <version>\n", s.Name, s.Franken.Tag, s.Name)
			continue
		}
		if !frankenphp.Running(a.Paths, s.Name) {
			a.progress("Starting " + s.Name + "'s FrankenPHP server…")
		}
		port, err := ensureFranken(frankenphp.Run{
			Paths:      a.Paths,
			Bin:        bin,
			Site:       a.frankenSiteConf(s),
			ProjectDir: s.Path,
			Worker:     s.Franken.Worker,
		})
		if err != nil {
			fmt.Printf("warning: %s: %v\n", s.Name, err)
			continue
		}
		ports[s.Name] = port
	}
	return ports
}

// octaneInstalled reports whether the project's composer.lock lists
// laravel/octane.
func octaneInstalled(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "composer.lock"))
	if err != nil {
		return false
	}
	var lock struct {
		Packages    []struct{ Name string } `json:"packages"`
		PackagesDev []struct{ Name string } `json:"packages-dev"`
	}
	if json.Unmarshal(data, &lock) != nil {
		return false
	}
	for _, p := range append(lock.Packages, lock.PackagesDev...) {
		if strings.EqualFold(p.Name, "laravel/octane") {
			return true
		}
	}
	return false
}

// FrankenInfo is a site's server choice and its FrankenPHP state.
type FrankenInfo struct {
	// Server is "fpm" or "frankenphp".
	Server          string   `json:"server"`
	Worker          bool     `json:"worker"`
	OctaneInstalled bool     `json:"octaneInstalled"`
	Running         bool     `json:"running"`
	Tag             string   `json:"tag,omitempty"`
	PHPVersion      string   `json:"phpVersion,omitempty"`
	Branch          string   `json:"branch,omitempty"`
	Log             string   `json:"log,omitempty"`
	Installed       []string `json:"installed"`
	Port            int      `json:"port,omitempty"`
}

// FrankenInfo describes which server runs a site and, on FrankenPHP,
// the server's release, embedded PHP, port and log.
func (a *App) FrankenInfo(name string) (FrankenInfo, error) {
	site := a.State.FindSite(name)
	if site == nil {
		return FrankenInfo{}, fmt.Errorf("no site named %q", name)
	}
	info := FrankenInfo{
		Server:          "fpm",
		OctaneInstalled: octaneInstalled(site.Path),
		Installed:       frankenphp.Installed(a.Paths),
	}
	if info.Installed == nil {
		info.Installed = []string{}
	}
	if !site.OnFranken() {
		return info, nil
	}
	info.Server = frankenServer
	info.Running = frankenphp.Running(a.Paths, site.Name)
	info.Log = frankenphp.LogPath(a.Paths, site.Name)
	if f := site.Franken; f != nil {
		info.Worker, info.Tag, info.Port = f.Worker, f.Tag, f.Port
		if f.Tag != "" {
			bin := frankenphp.Binary(a.Paths, f.Tag)
			if _, err := os.Stat(bin); err == nil {
				// Cached at install: a panel load doesn't run the binary.
				info.PHPVersion, _ = frankenphp.CachedPHPVersion(a.Paths, f.Tag)
				info.Branch = frankenphp.Branch(info.PHPVersion)
			}
		}
	}
	return info, nil
}
