package app

// Site changes that a share must not outlive (its public link points at
// the site's host, scheme and folder, and was checked for what that
// folder held), one method per action so the CLI, the panel, the tray
// and `mullion up` end the share the same way: SiteServingChanged.

import (
	"fmt"

	"pm/internal/config"
	"pm/internal/devserver"
	"pm/internal/frankenphp"
)

// ShareEndedNote is what the CLI and the panel say when a change ended
// the site's public link.
const ShareEndedNote = "The public link was ended: share the site again to get a new one."

// SiteServingChanged ends the site's share, or a start of one, because
// what its link reaches changed (host, HTTPS, dev server or build,
// production-like mode, build folder). It reports whether there was one
// to end.
func (a *App) SiteServingChanged(name string) bool {
	name = config.Slugify(name)
	if name == "" {
		return false
	}
	had := a.siteShared(name)
	_ = a.StopShare(name)
	return had
}

// UnlinkSite stops serving a site: its share, dev server and FrankenPHP
// server end, and the machine converges. It reports whether a share was
// ended. A refused unlink ends nothing.
func (a *App) UnlinkSite(name string) (bool, error) {
	site := a.State.FindSite(name)
	if site == nil {
		return false, fmt.Errorf("no site named %q", name)
	}
	name = site.Name
	if err := a.CheckNotSettingUp(name, "unlink it"); err != nil {
		return false, err
	}
	if !a.State.RemoveSite(name) {
		return false, fmt.Errorf("no site named %q", name)
	}
	ended := a.SiteServingChanged(name)
	devserver.Stop(a.Paths, name)
	frankenphp.Stop(a.Paths, name)
	return ended, a.applyIfEnabled()
}

// RenameSite gives a site a new name (and domain). Its share ends: the
// link points at the old host. Servers keyed by the old name are stopped
// and come back under the new one. Only a rename that happens ends
// anything: a taken or invalid name leaves the share and servers alone.
func (a *App) RenameSite(oldName, newName string) (config.Site, bool, error) {
	site := a.State.FindSite(oldName)
	if site == nil {
		return config.Site{}, false, fmt.Errorf("no site named %q", oldName)
	}
	old, node := site.Name, site.Kind == "node"
	if err := a.CheckNotSettingUp(old, "rename it"); err != nil {
		return config.Site{}, false, err
	}
	if err := a.State.RenameSite(oldName, newName); err != nil {
		return config.Site{}, false, err
	}
	ended := a.SiteServingChanged(old)
	// The dev and FrankenPHP servers' files are keyed by name, and the
	// old processes still hold the ports the renamed site gets.
	if node {
		devserver.Stop(a.Paths, old)
	}
	frankenphp.Stop(a.Paths, old)
	if err := a.applyIfEnabled(); err != nil {
		return config.Site{}, ended, err
	}
	if s := a.State.FindSite(config.Slugify(newName)); s != nil {
		return *s, ended, nil
	}
	return config.Site{}, ended, nil
}

// SetSiteSecure turns HTTPS on or off for a site and converges. A change
// ends the site's share (its gate talks to the old port and scheme); the
// result says whether one was ended.
func (a *App) SetSiteSecure(name string, on bool) (bool, error) {
	site := a.State.FindSite(name)
	if site == nil {
		return false, fmt.Errorf("no site named %q", name)
	}
	if site.Secure == on {
		return false, nil
	}
	site.Secure = on
	ended := a.SiteServingChanged(site.Name)
	return ended, a.applyIfEnabled()
}

// SetSiteMode makes a frontend site serve its dev server ("dev") or its
// production build ("build", building it first when there is none). The
// caller converges (Apply) and reports. A change ends the site's share:
// the gate was set up, and the folder checked, for the other mode.
func (a *App) SetSiteMode(name, mode string) (bool, error) {
	site := a.State.FindSite(name)
	if site == nil {
		return false, fmt.Errorf("no site named %q", name)
	}
	if site.Kind != "node" {
		return false, fmt.Errorf("%s is not a frontend site", site.Name)
	}
	cur := site.Mode
	if cur == "" {
		cur = "dev"
	}
	switch mode {
	case "build":
		dir, err := a.EnsureBuildOutput(site.Path, site.BuildDir)
		if err != nil {
			return false, err
		}
		changed := cur != "build" || dir != site.BuildDir
		site.BuildDir = dir
		site.Mode = "build"
		devserver.Stop(a.Paths, site.Name)
		if !changed {
			return false, nil
		}
	case "dev":
		site.DevPaused = false
		if cur == "dev" {
			site.Mode = "dev"
			return false, nil
		}
		site.Mode = "dev"
	default:
		return false, fmt.Errorf("invalid mode %q", mode)
	}
	return a.SiteServingChanged(site.Name), nil
}
