package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"pm/internal/share"
)

func TestShareHelpStatesTheLimits(t *testing.T) {
	for _, want := range []string{"200 requests", "Server-Sent Events", "Cf-Connecting-Ip", "sessions still apply",
		"reachable", "through Cloudflare", "~/.cloudflared is never", "--accept-open-path-risk"} {
		if !strings.Contains(shareCmd.Long, want) {
			t.Errorf("share help lacks %q", want)
		}
	}
	for _, f := range []string{"for", "password", "open", "accept-open-path-risk", "no-qr"} {
		if shareCmd.Flags().Lookup(f) == nil {
			t.Errorf("no --%s flag", f)
		}
	}
	if !shareServeCmd.Hidden {
		t.Error("share-serve must be hidden")
	}
	names := map[string]bool{}
	for _, c := range shareCmd.Commands() {
		names[c.Name()] = true
	}
	for _, n := range []string{"list", "stop", "extend"} {
		if !names[n] {
			t.Errorf("no `share %s`", n)
		}
	}
}

func TestLeftOf(t *testing.T) {
	for _, c := range []struct {
		mins int
		want string
	}{{0, "less than a minute left"}, {42, "42m left"}, {60, "1h left"}, {95, "1h 35m left"}} {
		if got := leftOf(timeIn(c.mins)); got != c.want {
			t.Errorf("%d min: %q, want %q", c.mins, got, c.want)
		}
	}
}

func timeIn(mins int) time.Time {
	return time.Now().Add(time.Duration(mins)*time.Minute + 10*time.Second)
}

func TestShareHelpCorrections(t *testing.T) {
	for _, want := range []string{"Cloudflare decrypts", "Everything in the site's web root", "linked folders", "Aliases",
		"HTTPS", "computer restarts", "--password=", "other users of this computer", "--accept-exposed-files", "--site"} {
		if !strings.Contains(shareCmd.Long, want) {
			t.Errorf("share help lacks %q", want)
		}
	}
	if shareCmd.Flags().Lookup("site") == nil || shareCmd.Flags().Lookup("accept-exposed-files") == nil {
		t.Error("missing --site or --accept-exposed-files")
	}
	if shareCmd.Flags().Lookup("password").NoOptDefVal != "-" {
		t.Error("--password without a value must read the password")
	}
}

// --password - (or without a value) reads the password from standard
// input when it isn't a terminal: it never sits in the command line.
func TestReadSharePasswordFromStdin(t *testing.T) {
	r, w, _ := os.Pipe()
	w.WriteString("from-stdin-pw-1\nignored\n")
	w.Close()
	got, err := readSharePassword(r)
	if err != nil || got != "from-stdin-pw-1" {
		t.Fatalf("got %q, %v", got, err)
	}
	r2, w2, _ := os.Pipe()
	w2.Close()
	if _, err := readSharePassword(r2); err == nil {
		t.Fatal("empty input accepted")
	}
}

// The agent's sweep ends a share whose gate is gone, at start-up and on
// every round (the password doesn't stay on disk after a power cut).
func TestAgentSweepEndsDeadShares(t *testing.T) {
	a := mustApp()
	os.MkdirAll(a.Paths.SharesDir(), 0o700)
	data, _ := json.Marshal(share.State{Site: "shop", PID: 999_999_0, Password: "left-behind", Status: share.StatusReady, Expires: time.Now().Add(time.Hour)})
	p := filepath.Join(a.Paths.SharesDir(), "shop.json")
	os.WriteFile(p, data, 0o600)
	sweepOnce(a.Paths)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("the dead share's state (and password) is still there")
	}
}

// Uninstall ends shares before it deletes Mullion's folder (a gate
// running from a mullion outside ~/.mullion would otherwise keep the
// tunnel up). doUninstall can't run in a test, so the order is checked
// in its source.
func TestUninstallStopsSharesBeforeDeleting(t *testing.T) {
	src, err := os.ReadFile("uninstall.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	stop, kill, del := strings.Index(s, "a.StopAllShares()"), strings.Index(s, "processesUnder(a.Paths.Home, \"\")"), strings.Index(s, "os.RemoveAll(filepath.Join(a.Paths.Home")
	if stop < 0 || kill < 0 || del < 0 || !(stop < kill && kill < del) {
		t.Fatalf("order: StopAllShares %d, kill loop %d, delete %d", stop, kill, del)
	}
	for _, f := range []string{"service.go", "tray.go"} {
		b, _ := os.ReadFile(f)
		if !strings.Contains(string(b), "StopAllShares()") {
			t.Errorf("%s doesn't end shares when it stops the stack", f)
		}
	}
}

// `mullion share stop` during a start (before any state file exists)
// cancels it instead of saying nothing is shared.
func TestShareStopCancelsAStart(t *testing.T) {
	a := mustApp()
	os.MkdirAll(a.Paths.SharesDir(), 0o700)
	mark := filepath.Join(a.Paths.SharesDir(), "shop.starting")
	os.WriteFile(mark, []byte(`{"pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
	msg, err := stopShareNamed(a, "shop")
	if err != nil || !strings.Contains(msg, "Cancelled") {
		t.Fatalf("%q %v", msg, err)
	}
	if _, err := os.Stat(mark); !os.IsNotExist(err) {
		t.Fatal("the start wasn't cancelled")
	}
	if msg, _ := stopShareNamed(a, "shop"); !strings.Contains(msg, "not shared") {
		t.Fatalf("%q", msg)
	}
}
