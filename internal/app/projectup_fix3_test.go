package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"pm/internal/config"
	"pm/internal/sysproc"
)

// R1: a node site linked from a folder with mullion.yml waits paused, and
// up treats that pause as Mullion's: Apply starts the dev server even
// with no setup commands to run.
func TestLinkedNodeSiteWaitsForUp(t *testing.T) {
	b := newUpBox(t)
	if err := os.MkdirAll(b.a.Paths.NodeVersionDir("22.1.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "front")
	writeFiles(t, dir, map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`, "mullion.yml": "version: 1\n"})
	s := config.Site{Name: "front", Path: dir, Kind: "node"}
	PrepareLinkedSite(&s)
	if !s.DevPaused || s.UpMark == nil || !s.UpMark.PausedDev {
		t.Fatalf("linked site = %+v", s)
	}
	plain := config.Site{Name: "x", Path: t.TempDir(), Kind: "node"}
	PrepareLinkedSite(&plain)
	if plain.DevPaused || plain.UpMark != nil {
		t.Errorf("a site without a file waits too: %+v", plain)
	}
	b.a.State.AddSite(s)
	if err := b.a.State.Save(); err != nil {
		t.Fatal(err)
	}
	p := b.plan(dir, UpOptions{})
	if stepByID(p, "dev") == nil {
		t.Fatalf("steps = %s", stepIDs(p))
	}
	if _, err := b.run(p); err != nil {
		t.Fatal(err)
	}
	if got := b.disk().FindSite("front"); got.DevPaused || got.UpMark != nil {
		t.Errorf("after up: %+v", got)
	}
}

// R2: the record's process must have started when the record says.
func TestUpRecordChecksTheStartTime(t *testing.T) {
	b := newUpBox(t)
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Skip(err)
	}
	defer child.Process.Kill()
	time.Sleep(100 * time.Millisecond)
	pid := child.Process.Pid
	start, ok := sysproc.ProcessStart(pid)
	if !ok {
		t.Fatal("no start time")
	}
	name := sysproc.ProcessName(pid)
	write := func(started time.Time) {
		data, _ := json.Marshal(upRecord{PID: pid, Exe: name, Started: started.Unix()})
		os.MkdirAll(b.a.Paths.PidsDir(), 0o755)
		if err := os.WriteFile(upRecordPath(b.a.Paths, "front"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(start)
	if !b.a.UpRunning("front") {
		t.Error("a live record is void")
	}
	write(start.Add(-time.Hour)) // the pid was reused since
	if b.a.UpRunning("front") {
		t.Error("a reused pid counts")
	}
	// Refusals name the pid and the record.
	write(start)
	err := b.a.CheckNotSettingUp("front", "unlink it")
	if err == nil || !strings.Contains(err.Error(), upRecordPath(b.a.Paths, "front")) || !strings.Contains(err.Error(), "process") {
		t.Errorf("refusal = %v", err)
	}
}

// R3: two ups at the same moment: exactly one gets the record.
func TestUpRecordIsExclusive(t *testing.T) {
	b := newUpBox(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := &App{Paths: b.a.Paths}
			if a.beginUp("shop") == nil {
				mu.Lock()
				wins++
				mu.Unlock()
				t.Cleanup(func() { a.endUp("shop") })
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Errorf("%d ups got the record", wins)
	}
}

// R4: a record of this process that no App owns is void.
func TestOwnUnownedRecordIsVoid(t *testing.T) {
	b := newUpBox(t)
	start, _ := sysproc.ProcessStart(os.Getpid())
	data, _ := json.Marshal(upRecord{PID: os.Getpid(), Exe: selfExe(), Started: start.Unix()})
	os.MkdirAll(b.a.Paths.PidsDir(), 0o755)
	if err := os.WriteFile(upRecordPath(b.a.Paths, "shop"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if b.a.UpRunning("shop") {
		t.Error("an orphaned record of this process counts")
	}
	if err := b.a.beginUp("shop"); err != nil {
		t.Errorf("an orphaned record blocks up: %v", err)
	}
	b.a.endUp("shop")
}
