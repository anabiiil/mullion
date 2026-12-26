// Package testhome keeps a package's tests away from the developer's real
// home folder: Main points HOME and every other home-derived location
// (USERPROFILE, APPDATA, LOCALAPPDATA, SystemDrive, XDG_*) at a temporary
// folder for the whole test binary, and fails the run loudly when the
// real shell profiles changed while the tests ran (a change in
// ~/.mullion only warns: a running Mullion writes there by itself).
//
// Use it from a package's TestMain:
//
//	func TestMain(m *testing.M) { testhome.Main(m) }
package testhome

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// watched are the real files a test must never touch, relative to home.
var watched = []string{
	".zshrc", ".zprofile", ".profile", ".bash_profile", ".bashrc",
	".mullion", filepath.Join(".mullion", "config.json"), filepath.Join(".mullion", "sites.json"),
	filepath.Join(".mullion", "bin"),
}

// Main runs the tests with a temporary home and exits.
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	realHome, _ := os.UserHomeDir()
	paths := watchedPaths(realHome)
	before := stamps(paths)
	tmp, err := os.MkdirTemp("", "mullion-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "testhome:", err)
		return 1
	}
	defer os.RemoveAll(tmp)
	set := map[string]string{
		"HOME":            tmp,
		"USERPROFILE":     tmp,
		"XDG_DATA_HOME":   filepath.Join(tmp, ".local", "share"),
		"XDG_CONFIG_HOME": filepath.Join(tmp, ".config"),
	}
	if runtime.GOOS == "windows" {
		set["APPDATA"] = filepath.Join(tmp, "AppData", "Roaming")
		set["LOCALAPPDATA"] = filepath.Join(tmp, "AppData", "Local")
		set["SystemDrive"] = tmp // pmdir puts Mullion's home at %SystemDrive%\Mullion
	}
	for k, v := range set {
		os.MkdirAll(v, 0o755)
		os.Setenv(k, v)
	}
	if h, _ := os.UserHomeDir(); realHome != "" && h == realHome {
		fmt.Fprintln(os.Stderr, "testhome: the home folder still resolves to the real one:", h)
		return 1
	}
	code := m.Run()
	var changed []string
	after := stamps(paths)
	for p, t := range before {
		if !after[p].Equal(t) {
			changed = append(changed, p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			changed = append(changed, p)
		}
	}
	// A shell profile changed: a test reached the real home — fatal.
	// ~/.mullion only warns: a Mullion running on this machine (agent,
	// panel) writes there by itself.
	var fatal, warn []string
	for _, c := range changed {
		if strings.Contains(filepath.ToSlash(c), "/.mullion") || strings.Contains(filepath.ToSlash(c), `/Mullion`) {
			warn = append(warn, c)
		} else {
			fatal = append(fatal, c)
		}
	}
	if len(warn) > 0 {
		fmt.Fprintln(os.Stderr, "\ntesthome: warning: Mullion's real folder changed while the tests ran (the running Mullion may have saved it):")
		for _, c := range warn {
			fmt.Fprintln(os.Stderr, "testhome:   "+c)
		}
	}
	if len(fatal) > 0 {
		fmt.Fprintln(os.Stderr, "\n!!! testhome: the tests changed files in the REAL home folder:")
		for _, c := range fatal {
			fmt.Fprintln(os.Stderr, "!!!   "+c)
		}
		fmt.Fprintln(os.Stderr, "!!! A test resolved the real home instead of the temporary one. Find it and sandbox it.")
		if code == 0 {
			code = 1
		}
	}
	return code
}

// watchedPaths are the real files to watch: the shell profiles and
// ~/.mullion, and on Windows Mullion's %SystemDrive%\Mullion too.
func watchedPaths(home string) []string {
	var out []string
	if home != "" {
		for _, name := range watched {
			out = append(out, filepath.Join(home, name))
		}
	}
	if runtime.GOOS == "windows" {
		drive := os.Getenv("SystemDrive")
		if drive == "" {
			drive = "C:"
		}
		for _, name := range []string{"", "config.json", "sites.json"} {
			out = append(out, filepath.Join(drive+`\Mullion`, name))
		}
	}
	return out
}

// stamps are the modification times of the watched files that exist.
func stamps(paths []string) map[string]time.Time {
	out := map[string]time.Time{}
	for _, p := range paths {
		if st, err := os.Lstat(p); err == nil {
			out[p] = st.ModTime()
		}
	}
	return out
}
