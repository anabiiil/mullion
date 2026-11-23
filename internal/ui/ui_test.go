package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"pm/internal/app"
	"pm/internal/config"
	"pm/internal/frankenphp"
)

// The server choice answers a bad value at once — before any job (and
// so any FrankenPHP download) starts.
func TestSiteServerRejectsUnknownServer(t *testing.T) {
	home := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("SystemDrive", home)
	} else {
		t.Setenv("HOME", home)
	}
	a, err := app.New()
	if err != nil {
		t.Fatal(err)
	}
	a.State.AddSite(config.Site{Name: "shop", Path: t.TempDir(), Kind: "php"})
	if err := a.State.Save(); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(newMux("tok"))
	defer srv.Close()

	ok, msg := postJSON(t, srv, "/api/sites/server", map[string]any{"name": "shop", "server": "bogus"}, nil)
	if ok || !strings.Contains(msg, "server must be fpm or frankenphp") {
		t.Fatalf("bogus server: ok=%v error=%q, want the refusal", ok, msg)
	}
	ok, msg = postJSON(t, srv, "/api/sites/server", map[string]any{"name": "nope", "server": "frankenphp"}, nil)
	if ok || !strings.Contains(msg, `no site named "nope"`) {
		t.Fatalf("unknown site: ok=%v error=%q", ok, msg)
	}

	// A site on php-fpm reports so, with no FrankenPHP installed.
	var info struct {
		Server    string
		Installed []string
	}
	if ok, msg := postJSON(t, srv, "/api/sites/franken", map[string]string{"name": "shop"}, &info); !ok {
		t.Fatalf("/api/sites/franken: %s", msg)
	}
	if info.Server != "fpm" || info.Installed == nil || len(info.Installed) != 0 {
		t.Fatalf("franken info = %+v, want fpm and no installs", info)
	}
}

func TestTailLines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.log")
	if got := tailLines(p, 3); got != "" {
		t.Fatalf("missing file = %q", got)
	}
	if err := os.WriteFile(p, []byte("a\nb\nc\nd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := tailLines(p, 2); got != "c\nd" {
		t.Fatalf("tail 2 = %q", got)
	}
	if got := tailLines(p, 10); got != "a\nb\nc\nd" {
		t.Fatalf("tail 10 = %q", got)
	}
}

// frankenSandbox is a panel on a sandboxed home with the build list API
// pointed at a local server that publishes nothing (no network).
func frankenSandbox(t *testing.T) (*app.App, *httptest.Server) {
	t.Helper()
	home := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("SystemDrive", home)
	} else {
		t.Setenv("HOME", home)
	}
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(empty.Close)
	old := frankenphp.BuildsAPI
	frankenphp.BuildsAPI = empty.URL
	t.Cleanup(func() { frankenphp.BuildsAPI = old })
	a, err := app.New()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(newMux("tok"))
	t.Cleanup(srv.Close)
	return a, srv
}

// seedBuild fakes an installed FrankenPHP build (a binary that is never
// run and its php-version file).
func seedBuild(t *testing.T, a *app.App, id, php string) {
	t.Helper()
	bin := frankenphp.Binary(a.Paths, id)
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(bin), "php-version"), []byte(php+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFrankenBuildsEndpoint(t *testing.T) {
	a, srv := frankenSandbox(t)
	seedBuild(t, a, "v1.14.0-php8.4.27", "8.4.27")
	a.State.AddSite(config.Site{Name: "shop", Path: t.TempDir(), Kind: "php", Server: "frankenphp",
		Franken: &config.Franken{Tag: "v1.14.0-php8.4.27", Port: 9100}})
	if err := a.State.Save(); err != nil {
		t.Fatal(err)
	}

	var raw map[string]json.RawMessage
	if ok, msg := postJSON(t, srv, "/api/frankenphp/builds", map[string]string{}, &raw); !ok {
		t.Fatalf("builds: %s", msg)
	}
	for _, k := range []string{"installed", "available", "supported"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("response has no %q: %v", k, raw)
		}
	}
	var got struct {
		Installed []struct {
			ID     string
			PHP    string
			Branch string
			Sites  []string
		}
		Available []any
		Supported bool
	}
	if ok, msg := postJSON(t, srv, "/api/frankenphp/builds", map[string]string{}, &got); !ok {
		t.Fatalf("builds: %s", msg)
	}
	if len(got.Installed) != 1 || got.Installed[0].ID != "v1.14.0-php8.4.27" || got.Installed[0].Branch != "8.4" ||
		len(got.Installed[0].Sites) != 1 || got.Installed[0].Sites[0] != "shop" {
		t.Fatalf("installed = %+v", got.Installed)
	}
	if got.Available == nil {
		t.Error("available must be a list, not null")
	}
}

func TestUninstallEndpointRefusesUsed(t *testing.T) {
	a, srv := frankenSandbox(t)
	const id = "v1.14.0-php8.4.27"
	seedBuild(t, a, id, "8.4.27")
	a.State.AddSite(config.Site{Name: "shop", Path: t.TempDir(), Kind: "php", Server: "frankenphp",
		Franken: &config.Franken{Tag: id, Port: 9100}})
	if err := a.State.Save(); err != nil {
		t.Fatal(err)
	}

	ok, msg := postJSON(t, srv, "/api/frankenphp/uninstall", map[string]string{"id": id}, nil)
	if ok || !strings.Contains(msg, "is used by shop") {
		t.Fatalf("used build: ok=%v error=%q, want the refusal naming the site", ok, msg)
	}
	if len(frankenphp.Installed(a.Paths)) != 1 {
		t.Fatal("a refused uninstall removed the build")
	}
	if ok, _ := postJSON(t, srv, "/api/frankenphp/uninstall", map[string]string{"id": "../x"}, nil); ok {
		t.Error("a path as the id must be refused")
	}

	a.State.FindSite("shop").Server = ""
	a.State.FindSite("shop").Franken = nil
	if err := a.State.Save(); err != nil {
		t.Fatal(err)
	}
	if ok, msg := postJSON(t, srv, "/api/frankenphp/uninstall", map[string]string{"id": id}, nil); !ok {
		t.Fatalf("unused build: %s", msg)
	}
	if len(frankenphp.Installed(a.Paths)) != 0 {
		t.Error("build still installed")
	}
}

func TestDefaultServerEndpointRoundTrip(t *testing.T) {
	_, srv := frankenSandbox(t)
	var out struct{ Server string }
	if ok, msg := postJSON(t, srv, "/api/settings/default-server", map[string]string{}, &out); !ok || out.Server != "fpm" {
		t.Fatalf("default read: ok=%v %q server=%q, want fpm", ok, msg, out.Server)
	}
	if ok, msg := postJSON(t, srv, "/api/settings/default-server", map[string]string{"server": "frankenphp"}, &out); !ok || out.Server != "frankenphp" {
		t.Fatalf("set: ok=%v %q server=%q", ok, msg, out.Server)
	}
	if ok, _ := postJSON(t, srv, "/api/settings/default-server", map[string]string{}, &out); !ok || out.Server != "frankenphp" {
		t.Fatalf("read back = %q, want frankenphp", out.Server)
	}
	if ok, _ := postJSON(t, srv, "/api/settings/default-server", map[string]string{"server": "bogus"}, nil); ok {
		t.Error("a bogus server must be refused")
	}
	if ok, _ := postJSON(t, srv, "/api/settings/default-server", map[string]string{"server": "fpm"}, &out); !ok || out.Server != "fpm" {
		t.Fatalf("back to fpm = %q", out.Server)
	}
}
