// Package projectfile reads, validates and writes a project's mullion.yml.
//
// The file comes from a cloned repository, so everything in it is
// untrusted input. The package is pure: it touches no network, no
// ~/.mullion and starts no process; it only reads the project's own file
// (Find, Load). Applying the file to the machine is another package's job.
package projectfile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// CurrentVersion is the newest file format this Mullion reads.
const CurrentVersion = 1

// MaxSize is the largest file Parse and Load accept, in bytes (256 KB).
const MaxSize = 256 * 1024

// Limits that keep a hostile file from producing an absurd plan.
const (
	MaxSetup    = 100
	MaxWorkers  = 50
	MaxDomains  = 100
	MaxCommand  = 4096 // bytes per command
	maxNameLen  = 200  // worker names (Mullion uses the command when no name is given)
	maxBuildDir = 200
)

// Allowed values, in the order they are listed in error messages.
var (
	Types          = []string{"php", "node", "static"}
	Servers        = []string{"fpm", "frankenphp", "octane"}
	Engines        = []string{"mysql", "postgres", "mongodb", "sqlserver"}
	ServiceChoices = []string{"redis", "mail"}
)

// File is the content of a mullion.yml. The zero value of a field means
// "not set": the applier then keeps the project's current value or the
// default. Pointers distinguish "false" from "not set". A nil and an
// empty list mean the same; Parse always returns nil for an empty one, so
// compare files made in code after dropping empty lists.
type File struct {
	Version  int
	Name     string // site name, a DNS label; default: the folder's name
	Type     string // php | node | static
	PHP      string // a branch ("8.4") or a full version ("8.4.27")
	Node     string // "22" or "22.11.0"
	Server   string // fpm | frankenphp | octane
	Octane   *Octane
	HTTPS    *bool
	Domains  []string // subdomains of the site; "*" is every subdomain
	BuildDir string   // relative, clean, forward slashes
	Database *Database
	Services []string // redis, mail
	Workers  []Worker
	Setup    []string // run once, in order, by `mullion up`
}

// Octane holds the settings that only apply with server: octane.
type Octane struct {
	Workers int   // 0 = not set (Mullion's default); else 1 to 64
	Watch   *bool // nil = not set (on by default)
}

// Database names the engine a project needs. There is no password field
// on purpose: the file never carries secrets.
type Database struct {
	Engine  string // mysql | postgres | mongodb | sqlserver
	Version string
	Name    string
}

// Worker is a long-running background command for the site.
type Worker struct {
	Name      string
	Command   string
	AutoStart bool
}

// ErrNotFound means the folder has neither mullion.yml nor mullion.yaml.
var ErrNotFound = errors.New("no mullion.yml in this folder")

// ErrNewerVersion means the file's version is newer than this Mullion
// reads. Test for it with errors.Is on a Parse or Load error.
var ErrNewerVersion = errors.New("the project file needs a newer Mullion")

// fileNames are the accepted names; having both is an error.
var fileNames = [...]string{"mullion.yml", "mullion.yaml"}

// safeError is an error about the file system whose text may carry
// names taken from the repository (a symlink's target); the text is made
// printable, the cause is kept for errors.Is and errors.As.
type safeError struct {
	msg string
	err error
}

func (e *safeError) Error() string { return e.msg }
func (e *safeError) Unwrap() error { return e.err }

func fsErr(cause error, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if cause != nil {
		msg += ": " + cause.Error()
	}
	return &safeError{msg: clean(msg), err: cause}
}

// Find returns the path of dir's project file. It returns ErrNotFound
// when there is none, an error when both mullion.yml and mullion.yaml
// exist, and an error when the file is a symlink that leaves the project
// folder or is not a regular file.
func Find(dir string) (string, error) {
	path, _, err := find(dir)
	return path, err
}

// find also returns the resolved location, which Load reads, so a link
// swapped after the check is not followed.
func find(dir string) (path, real string, err error) {
	var found []string
	for _, n := range fileNames {
		p := filepath.Join(dir, n)
		if _, err := os.Lstat(p); err == nil {
			found = append(found, p)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", "", fsErr(err, "cannot look for %s", n)
		}
	}
	switch len(found) {
	case 0:
		return "", "", ErrNotFound
	case 2:
		return "", "", fsErr(nil, "both mullion.yml and mullion.yaml exist in %s; keep one of them", dir)
	}
	path = found[0]
	real, err = resolveInside(dir, path)
	if err != nil {
		return "", "", err
	}
	return path, real, nil
}

// resolveInside resolves symlinks and checks that the file is a regular
// file inside the project folder.
func resolveInside(dir, path string) (string, error) {
	name := filepath.Base(path)
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fsErr(err, "cannot read the project folder %s", dir)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fsErr(err, "%s is a link to something that does not exist or cannot be followed", name)
	}
	rel, err := filepath.Rel(realDir, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fsErr(nil, "%s is a link to a file outside the project folder (%s); copy the file into the project instead", name, show(real))
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", fsErr(err, "cannot read %s", name)
	}
	if !fi.Mode().IsRegular() {
		return "", fsErr(nil, "%s is not a regular file", name)
	}
	return real, nil
}

// Load finds, reads and parses dir's project file. It returns the file
// and the exact bytes that were read (what a plan hashes and what an
// editor shows). When the content is invalid it returns a *ParseError
// that names the file and lines, and still returns the bytes. When the
// file is missing the error is ErrNotFound.
func Load(dir string) (*File, []byte, error) {
	path, real, err := find(dir)
	if err != nil {
		return nil, nil, err
	}
	name := filepath.Base(path)
	fh, err := os.Open(real)
	if err != nil {
		return nil, nil, fsErr(err, "cannot read %s", name)
	}
	defer fh.Close()
	if fi, err := fh.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, nil, fsErr(nil, "%s is not a regular file", name)
	}
	data, err := io.ReadAll(io.LimitReader(fh, MaxSize+1))
	if err != nil {
		return nil, nil, fsErr(err, "cannot read %s", name)
	}
	f, err := parse(data, name)
	if err != nil {
		if len(data) > MaxSize {
			data = nil
		}
		return nil, data, err
	}
	return f, data, nil
}
