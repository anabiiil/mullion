package app

// Site changes that a share must not outlive (its public link points at
// the site's host, scheme and folder), one method per action so the CLI,
// the panel and the tray end the share the same way.

import (
	"fmt"

	"pm/internal/config"
	"pm/internal/devserver"
	"pm/internal/frankenphp"
)

// UnlinkSite stops serving a site: its share, dev server and FrankenPHP
// server end, and the machine converges.
func (a *App) UnlinkSite(name string) error {
	site := a.State.FindSite(name)
	if site == nil {
		return fmt.Errorf("no site named %q", name)
	}
	name = site.Name
	if err := a.CheckNotSettingUp(name, "unlink it"); err != nil {
		return err
	}
	if !a.State.RemoveSite(name) {
		return fmt.Errorf("no site named %q", name)
	}
	_ = a.StopShare(name)
	devserver.Stop(a.Paths, name)
	frankenphp.Stop(a.Paths, name)
	return a.applyIfEnabled()
}

// RenameSite gives a site a new name (and domain). Its share ends: the
// link points at the old host. Servers keyed by the old name are stopped
// and come back under the new one.
func (a *App) RenameSite(oldName, newName string) (config.Site, error) {
	site := a.State.FindSite(oldName)
	if site == nil {
		return config.Site{}, fmt.Errorf("no site named %q", oldName)
	}
	old := site.Name
	if err := a.CheckNotSettingUp(old, "rename it"); err != nil {
		return config.Site{}, err
	}
	_ = a.StopShare(old)
	if site.Kind == "node" {
		devserver.Stop(a.Paths, old)
	}
	if err := a.State.RenameSite(oldName, newName); err != nil {
		return config.Site{}, err
	}
	// Its FrankenPHP server's files are keyed by name, and the old
	// process still holds the port the renamed site gets.
	frankenphp.Stop(a.Paths, old)
	if err := a.applyIfEnabled(); err != nil {
		return config.Site{}, err
	}
	if s := a.State.FindSite(config.Slugify(newName)); s != nil {
		return *s, nil
	}
	return config.Site{}, nil
}

// SetSiteSecure turns HTTPS on or off for a site and reports whether that
// changed anything. A change ends the site's share: its gate talks to the
// old port and scheme.
func (a *App) SetSiteSecure(name string, on bool) (bool, error) {
	site := a.State.FindSite(name)
	if site == nil {
		return false, fmt.Errorf("no site named %q", name)
	}
	if site.Secure == on {
		return false, nil
	}
	site.Secure = on
	_ = a.StopShare(site.Name)
	return true, a.applyIfEnabled()
}
