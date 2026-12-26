// Package pmdir resolves every filesystem path the tool owns under its
// install root: C:\Mullion — visible and easy to find, like other dev
// stacks — with backups next to it in C:\Mullion-Backups so they
// survive an uninstall.
package pmdir

import (
	"os"
	"path/filepath"
	"runtime"
)

type Paths struct {
	Home string
	// Backups overrides where backups go (the user's choice in
	// Settings); "" = the default next to Home.
	Backups string
}

func New() (Paths, error) {
	if runtime.GOOS != "windows" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Paths{}, err
		}
		return Paths{Home: filepath.Join(home, ".mullion")}, nil
	}
	drive := os.Getenv("SystemDrive")
	if drive == "" {
		drive = "C:"
	}
	return Paths{Home: drive + `\Mullion`}, nil
}

// BackupsDir lives OUTSIDE Home on purpose: `mullion uninstall` wipes
// Home, and a backup that dies with the thing it backs up is no backup.
func (p Paths) BackupsDir() string {
	if p.Backups != "" {
		return p.Backups
	}
	return p.Home + "-Backups"
}

func (p Paths) BinDir() string                  { return filepath.Join(p.Home, "bin") }
func (p Paths) CaddyExe() string                { return filepath.Join(p.BinDir(), exeName("caddy")) }
func (p Paths) PhpDir() string                  { return filepath.Join(p.Home, "php") }
func (p Paths) PhpVersionDir(v string) string   { return filepath.Join(p.PhpDir(), v) }
func (p Paths) CurrentPhp() string              { return filepath.Join(p.PhpDir(), "current") }
func (p Paths) MysqlDir() string                { return filepath.Join(p.Home, "mysql") }
func (p Paths) MysqlVersionDir(v string) string { return filepath.Join(p.MysqlDir(), v) }
func (p Paths) MysqlDataDir() string            { return filepath.Join(p.MysqlDir(), "data") }
func (p Paths) MysqlIni() string                { return filepath.Join(p.MysqlDir(), "my.ini") }
func (p Paths) PhpMyAdminDir() string           { return filepath.Join(p.Home, "phpmyadmin") }
func (p Paths) AdminerDir() string              { return filepath.Join(p.Home, "adminer") }
func (p Paths) MssqlDir() string                { return filepath.Join(p.Home, "mssql") }
func (p Paths) FrankenDir() string              { return filepath.Join(p.Home, "frankenphp") }
func (p Paths) MailpitDir() string              { return filepath.Join(p.Home, "mailpit") }
func (p Paths) RedisDir() string                { return filepath.Join(p.Home, "redis") }
func (p Paths) RedisAdminDir() string           { return filepath.Join(p.Home, "phpredisadmin") }
func (p Paths) NodeDir() string                 { return filepath.Join(p.Home, "node") }
func (p Paths) NodeVersionDir(v string) string  { return filepath.Join(p.NodeDir(), v) }
func (p Paths) CurrentNode() string             { return filepath.Join(p.NodeDir(), "current") }
func (p Paths) VersionFile() string             { return filepath.Join(p.Home, "version") }
func (p Paths) ConfigFile() string              { return filepath.Join(p.Home, "config.json") }
func (p Paths) SitesFile() string               { return filepath.Join(p.Home, "sites.json") }
func (p Paths) Caddyfile() string               { return filepath.Join(p.Home, "Caddyfile") }
func (p Paths) LogsDir() string                 { return filepath.Join(p.Home, "logs") }
func (p Paths) PidsDir() string                 { return filepath.Join(p.Home, "pids") }
func (p Paths) TmpDir() string                  { return filepath.Join(p.Home, "tmp") }

// CloudflaredDir holds the downloaded cloudflared, its empty config and
// the HOME it runs with (so the user's ~/.cloudflared is never read).
func (p Paths) CloudflaredDir() string { return filepath.Join(p.Home, "cloudflared") }

// SharesDir holds one state file per shared site (0700, files 0600).
func (p Paths) SharesDir() string { return filepath.Join(p.Home, "shares") }

// WatchDir holds the live watcher's files: the PHP prepend and one
// folder of events per watched site.
func (p Paths) WatchDir() string { return filepath.Join(p.Home, "watch") }

// WatchSiteDir is one site's watcher folder (events*.jsonl, config.json).
func (p Paths) WatchSiteDir(site string) string { return filepath.Join(p.WatchDir(), site) }

// EnsureLayout creates every directory the tool needs.
func (p Paths) EnsureLayout() error {
	for _, dir := range []string{p.Home, p.BinDir(), p.PhpDir(), p.LogsDir(), p.PidsDir(), p.TmpDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// ExeName appends the platform's executable suffix (".exe" on Windows).
func ExeName(base string) string { return exeName(base) }
