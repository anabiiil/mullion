package app

// The per-site "up running" record: a small file in the pids folder
// written before `mullion up` changes anything and removed when it ends,
// fails or is stopped. While it is live, the agent doesn't wake the
// site's dev server (it shows a "setting up" page), Apply leaves that dev
// server alone unless the App running up applies, and upgrades, PHP and
// Node removals and updates, unlink and rename refuse. A record whose
// process is gone (a crash, a reboot) or now runs another program is
// void.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"pm/internal/pmdir"
	"pm/internal/sysproc"
)

type upRecord struct {
	PID     int    `json:"pid"`
	Exe     string `json:"exe"` // the process's executable name
	Started int64  `json:"started"`
}

// upOwned are the sites whose up this process runs, per App.
var upOwned = struct {
	sync.Mutex
	m map[*App]map[string]bool
}{m: map[*App]map[string]bool{}}

func upRecordPath(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.PidsDir(), "up-"+strings.ToLower(site)+".json")
}

// selfExe is this process's executable name as the OS reports it.
func selfExe() string {
	if n := sysproc.ProcessName(os.Getpid()); n != "" {
		return n
	}
	exe, _ := os.Executable()
	return filepath.Base(exe)
}

func sameExe(a, b string) bool {
	norm := func(s string) string {
		s = strings.ToLower(filepath.Base(s))
		if runtime.GOOS == "windows" {
			s = strings.TrimSuffix(s, ".exe")
		}
		return s
	}
	x, y := norm(a), norm(b)
	if x == "" || y == "" {
		return false
	}
	// Linux's ps cuts names at 15 characters.
	if len(x) >= 15 || len(y) >= 15 {
		return strings.HasPrefix(x, y) || strings.HasPrefix(y, x)
	}
	return x == y
}

// readUpRecord returns the site's record when it is live.
func readUpRecord(paths pmdir.Paths, site string) (upRecord, bool) {
	var r upRecord
	data, err := os.ReadFile(upRecordPath(paths, site))
	if err != nil || json.Unmarshal(data, &r) != nil || r.PID <= 0 {
		return r, false
	}
	return r, sameExe(sysproc.ProcessName(r.PID), r.Exe)
}

// UpRunning reports whether `mullion up` is running for the site now (in
// any process).
func (a *App) UpRunning(site string) bool {
	_, live := readUpRecord(a.Paths, site)
	return live
}

// upBlocked reports whether a live up of another process, or of another
// App in this one, holds the site: then nothing else starts its dev
// server.
func (a *App) upBlocked(site string) bool {
	r, live := readUpRecord(a.Paths, site)
	if !live {
		return false
	}
	if r.PID != os.Getpid() {
		return true
	}
	upOwned.Lock()
	defer upOwned.Unlock()
	return !upOwned.m[a][strings.ToLower(site)]
}

// UpBusy names a site `mullion up` is running for ("" when none).
func UpBusy(paths pmdir.Paths) string {
	entries, _ := os.ReadDir(paths.PidsDir())
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "up-") && strings.HasSuffix(name, ".json") {
			site := strings.TrimSuffix(strings.TrimPrefix(name, "up-"), ".json")
			if _, live := readUpRecord(paths, site); live {
				return site
			}
		}
	}
	return ""
}

// errUpBusy is the refusal of a change that would disturb a running up.
func errUpBusy(site, what string) error {
	return fmt.Errorf("mullion up is setting up %s right now — %s after it has finished", site, what)
}

// beginUp writes the site's record for this App (refusing when another
// live up holds it).
func (a *App) beginUp(site string) error {
	if r, live := readUpRecord(a.Paths, site); live && !(r.PID == os.Getpid() && a.ownsUp(site)) {
		return fmt.Errorf("mullion up is already running for %s (process %d)", site, r.PID)
	}
	data, _ := json.Marshal(upRecord{PID: os.Getpid(), Exe: selfExe(), Started: time.Now().Unix()})
	if err := os.MkdirAll(a.Paths.PidsDir(), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(upRecordPath(a.Paths, site), data, 0o644); err != nil {
		return err
	}
	upOwned.Lock()
	if upOwned.m[a] == nil {
		upOwned.m[a] = map[string]bool{}
	}
	upOwned.m[a][strings.ToLower(site)] = true
	upOwned.Unlock()
	return nil
}

func (a *App) ownsUp(site string) bool {
	upOwned.Lock()
	defer upOwned.Unlock()
	return upOwned.m[a][strings.ToLower(site)]
}

// endUp removes the site's record.
func (a *App) endUp(site string) {
	if err := os.Remove(upRecordPath(a.Paths, site)); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Println("note: could not remove", upRecordPath(a.Paths, site)+":", err)
	}
	upOwned.Lock()
	delete(upOwned.m[a], strings.ToLower(site))
	if len(upOwned.m[a]) == 0 {
		delete(upOwned.m, a)
	}
	upOwned.Unlock()
}

// CheckNotSettingUp refuses a change to the site (unlink, rename) while
// `mullion up` sets it up.
func (a *App) CheckNotSettingUp(site, what string) error {
	if a.UpRunning(site) {
		return errUpBusy(site, what)
	}
	return nil
}
