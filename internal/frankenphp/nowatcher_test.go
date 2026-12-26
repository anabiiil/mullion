//go:build !windows

package frankenphp

import (
	"os"
	"strings"
	"testing"
	"time"
)

// FrankenPHP built with the nowatcher tag refuses a worker that has a
// watch directive with this error (watcher-skip.go in FrankenPHP:
// errWatcherNotEnabled), and Caddy fails to start.
const noWatcherMsg = "watcher support is not enabled"

// fakeNoWatcher is fakeFranken as a build without the watcher: given
// --watch it prints the error and does `onWatch` (exit 1, or hang).
func fakeNoWatcher(onWatch string) string {
	check := `echo "args: $*"
for a in "$@"; do
  if [ "$a" = "--watch" ]; then
    echo "Error: loading new config: provision frankenphp: ` + noWatcherMsg + `" >&2
    ` + onWatch + `
  fi
done
`
	return strings.Replace(fakeFranken, "echo \"args: $*\"\n", check, 1)
}

func workerRun(t *testing.T, script string) (Run, func() int) {
	t.Helper()
	paths, r := setup(t, script)
	r.Worker = true
	r.PHPCLI = []string{r.Bin, "php-cli"}
	r.Workers = 2
	r.Watch = true
	starts := func() int { return strings.Count(readLog(paths, "blog"), "args: php-cli artisan") }
	return r, starts
}

func TestEnsureFallsBackWithoutWatcher(t *testing.T) {
	r, starts := workerRun(t, fakeNoWatcher("exit 1"))
	if _, err := Ensure(r); err != nil {
		t.Fatalf("a build without the watcher must still come up: %v", err)
	}
	log := readLog(r.Paths, "blog")
	if starts() != 2 {
		t.Fatalf("started %d times, want 2 (with --watch, then without):\n%s", starts(), log)
	}
	last := log[strings.LastIndex(log, "args:"):]
	last = last[:strings.Index(last, "\n")]
	if strings.Contains(last, "--watch") || !strings.Contains(last, "--workers=2") {
		t.Errorf("second start = %q, want --workers=2 and no --watch", last)
	}
	if !strings.Contains(log, "mullion: this FrankenPHP has no file watcher") || !strings.Contains(log, "without --watch") {
		t.Errorf("the log doesn't say why --watch was dropped:\n%s", log)
	}
	if !accepts(r.Site.Port) || !Running(r.Paths, "blog") {
		t.Fatal("the site is not up")
	}
	if why := WatchFallback(r.Paths, "blog"); !strings.Contains(why, noWatcherMsg) {
		t.Errorf("WatchFallback = %q", why)
	}

	// What was asked for is what is recorded: asking again leaves it alone.
	pid := pidOf(t, r.Paths, "blog")
	if _, err := Ensure(r); err != nil {
		t.Fatal(err)
	}
	if got := pidOf(t, r.Paths, "blog"); got != pid || starts() != 2 {
		t.Fatalf("a second Ensure restarted the fallback server (pid %d -> %d, %d starts)", pid, got, starts())
	}

	// Asking for no watcher is a change like any other, and clears the note.
	r.Watch = false
	if _, err := Ensure(r); err != nil {
		t.Fatal(err)
	}
	if got := pidOf(t, r.Paths, "blog"); got == pid {
		t.Error("turning the watcher off did not restart the server")
	}
	if why := WatchFallback(r.Paths, "blog"); why != "" {
		t.Errorf("WatchFallback = %q after asking for no watcher", why)
	}
}

func TestEnsureFallsBackWhenTheServerHangs(t *testing.T) {
	old := readyTimeout
	readyTimeout = 1500 * time.Millisecond
	t.Cleanup(func() { readyTimeout = old })
	r, starts := workerRun(t, fakeNoWatcher("exec sleep 60"))
	if _, err := Ensure(r); err != nil {
		t.Fatal(err)
	}
	if starts() != 2 || !accepts(r.Site.Port) || WatchFallback(r.Paths, "blog") == "" {
		t.Errorf("starts=%d up=%v note=%q", starts(), accepts(r.Site.Port), WatchFallback(r.Paths, "blog"))
	}
}

func TestEnsureOtherFailuresDoNotFallBack(t *testing.T) {
	// Fails for another reason: one attempt, the error as before.
	r, starts := workerRun(t, "#!/bin/sh\necho \"args: $*\"\necho 'boom' >&2\nexit 1\n")
	if _, err := Ensure(r); err == nil {
		t.Fatal("a failing server started")
	}
	if starts() != 1 {
		t.Errorf("started %d times, want 1", starts())
	}
	if WatchFallback(r.Paths, "blog") != "" {
		t.Error("a fallback was recorded")
	}

	// The watcher message with no --watch asked for: nothing to drop.
	r, starts = workerRun(t, "#!/bin/sh\necho \"args: $*\"\necho 'Error: "+noWatcherMsg+"' >&2\nexit 1\n")
	r.Watch = false
	if _, err := Ensure(r); err == nil {
		t.Fatal("a failing server started")
	}
	if starts() != 1 {
		t.Errorf("without --watch: started %d times, want 1", starts())
	}

	// An old failure in the log is not this one's.
	r, starts = workerRun(t, "#!/bin/sh\necho \"args: $*\"\necho 'boom' >&2\nexit 1\n")
	os.WriteFile(LogPath(r.Paths, "blog"), []byte("Error: "+noWatcherMsg+"\n"), 0o644)
	if _, err := Ensure(r); err == nil {
		t.Fatal("a failing server started")
	}
	if starts() != 1 {
		t.Errorf("stale log line: started %d times, want 1", starts())
	}
}

func TestStopClearsWatchFallback(t *testing.T) {
	r, _ := workerRun(t, fakeNoWatcher("exit 1"))
	if _, err := Ensure(r); err != nil {
		t.Fatal(err)
	}
	Stop(r.Paths, "blog")
	if why := WatchFallback(r.Paths, "blog"); why != "" {
		t.Errorf("WatchFallback = %q after Stop", why)
	}
}
