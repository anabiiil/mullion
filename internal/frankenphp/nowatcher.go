package frankenphp

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pm/internal/pmdir"
)

// watcherMissingMsg is what a FrankenPHP built with its `nowatcher` tag
// says when a worker has a watch directive (watcher-skip.go in FrankenPHP:
// errWatcherNotEnabled). Caddy then fails to start, and the message ends
// up in the server's log.
const watcherMissingMsg = "watcher support is not enabled"

// watcherMissingReason is what WatchFallback reports.
const watcherMissingReason = "this FrankenPHP build has no file watcher (" + watcherMissingMsg +
	"), so the server runs without auto reload — use: mullion octane reload"

func noWatchFile(paths pmdir.Paths, site string) string {
	return filepath.Join(paths.PidsDir(), "franken-"+site+".nowatch")
}

// WatchFallback says why a running worker server was started without
// --watch although it was asked for: its FrankenPHP build has no file
// watcher. It is "" when the server runs as asked (or is not running).
func WatchFallback(paths pmdir.Paths, site string) string {
	if !Running(paths, site) {
		return ""
	}
	return readString(noWatchFile(paths, site))
}

func fileSize(path string) int64 {
	if st, err := os.Stat(path); err == nil {
		return st.Size()
	}
	return 0
}

// noWatcherInLog reports whether the log, from byte offset from on (this
// start's output), holds FrankenPHP's "no watcher" refusal.
func noWatcherInLog(path string, from int64) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	return err == nil && strings.Contains(strings.ToLower(string(data)), watcherMissingMsg)
}

func appendLog(path, msg string) {
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		fmt.Fprintf(f, "---- %s: %s ----\n", time.Now().Format(time.RFC3339), msg)
		f.Close()
	}
}
