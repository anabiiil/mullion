//go:build sharecaddy

package app

// go test -tags sharecaddy -run RealCaddy ./internal/app with
// MULLION_TEST_CADDY=<a copy of a caddy binary>: a real Caddy, on spare
// high ports with its admin API off, serves a site from Mullion's own
// generated Caddyfile, and a real gate sits in front of it, as in a
// share. It checks a page over HTTP and HTTPS (the gate verifying the
// sandbox's local CA), that dot files never reach Caddy, and what a
// gate left on HTTP sees once the site turns HTTPS (why such a change
// ends the share). It never touches the running Caddy, its ports or the
// system trust store (skip_install_trust).

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"pm/internal/caddy"
	"pm/internal/share"
)

func freeTCPPort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestRealCaddyBehindTheGate(t *testing.T) {
	bin := os.Getenv("MULLION_TEST_CADDY")
	if bin == "" {
		t.Skip("set MULLION_TEST_CADDY to a copy of a caddy binary")
	}
	dir := t.TempDir()
	site := filepath.Join(dir, "site")
	os.MkdirAll(filepath.Join(site, ".git"), 0o755)
	os.WriteFile(filepath.Join(site, "page.html"), []byte(`<a href="https://fix.test/next">fixture page</a>`), 0o644)
	os.WriteFile(filepath.Join(site, ".env"), []byte("DB_PASSWORD=s3cret\n"), 0o644)
	os.WriteFile(filepath.Join(site, ".git", "config"), []byte("[remote]\n"), 0o644)
	httpPort, httpsPort := freeTCPPort(t), freeTCPPort(t)
	logs := filepath.Join(dir, "logs")
	os.MkdirAll(logs, 0o755)

	run := func(secure bool) func() {
		conf := caddy.Generate([]caddy.SiteConf{{Name: "fix", Host: "fix.test", Kind: "static", Root: site, Secure: secure}}, logs)
		conf = strings.Replace(conf, "admin 127.0.0.1:2019", fmt.Sprintf("admin off\n\tskip_install_trust\n\thttp_port %d\n\thttps_port %d", httpPort, httpsPort), 1)
		if !strings.Contains(conf, "admin off") {
			t.Fatal("could not move Caddy off the admin port")
		}
		cf := filepath.Join(dir, "Caddyfile")
		os.WriteFile(cf, []byte(conf), 0o600)
		cmd := exec.Command(bin, "run", "--config", cf, "--adapter", "caddyfile")
		cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "XDG_DATA_HOME=" + os.Getenv("XDG_DATA_HOME"), "XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"), "PATH=/usr/bin:/bin"}
		out, _ := os.Create(filepath.Join(dir, "caddy.log"))
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		port := httpPort
		if secure {
			port = httpsPort
		}
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			if c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
				c.Close()
				if !secure {
					break
				}
				if _, err := os.Stat(caddy.RootCertPath()); err == nil {
					break
				}
			}
			if time.Now().After(end) {
				log, _ := os.ReadFile(filepath.Join(dir, "caddy.log"))
				t.Fatalf("caddy didn't come up:\n%s", log)
			}
		}
		done := false
		stop := func() {
			if !done {
				done = true
				cmd.Process.Kill()
				cmd.Wait()
				out.Close()
			}
		}
		t.Cleanup(stop)
		return stop
	}

	gateFor := func(secure bool) (*httptest.Server, func(path string) (int, string)) {
		up := "127.0.0.1:" + strconv.Itoa(httpPort)
		if secure {
			up = "127.0.0.1:" + strconv.Itoa(httpsPort)
		}
		g, err := share.NewGate(share.Options{Site: "fix", SiteHost: "fix.test", Secure: secure, Upstream: up,
			Password: "fixture-pass-1", Open: []string{"/page.html"}, Expires: time.Now().Add(time.Hour), HideDotFiles: true})
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(g)
		g.SetPublicURL(srv.URL)
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		return srv, func(path string) (int, string) {
			resp, err := client.Get(srv.URL + path)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, resp.Header.Get("Location") + string(b)
		}
	}

	// HTTP site.
	stop := run(false)
	srv, get := gateFor(false)
	if code, body := get("/page.html"); code != 200 || !strings.Contains(body, strings.TrimPrefix(srv.URL, "http://")+"/next") {
		t.Fatalf("HTTP page: %d %q", code, body)
	}
	for _, p := range []string{"/.env", "/.git/config", "/%2eenv"} {
		if code, body := get(p); code != 404 || strings.Contains(body, "s3cret") {
			t.Fatalf("HTTP %s: %d %q", p, code, body)
		}
	}
	// The same site turned HTTPS under the HTTP gate: Caddy redirects,
	// and the gate maps that redirect to its own public address, so the
	// page would redirect to itself. That is why SetSiteSecure ends the
	// share (TestSiteChangesEndTheirShare).
	stop()
	stop = run(true)
	code, loc := get("/page.html")
	t.Logf("HTTP gate after the site turned HTTPS: %d -> %q", code, loc)
	if code < 300 || code >= 400 {
		t.Fatalf("expected Caddy's redirect, got %d", code)
	}
	srv.Close()

	// HTTPS site, gate verifying the sandbox's local CA.
	srv2, get2 := gateFor(true)
	defer srv2.Close()
	if code, body := get2("/page.html"); code != 200 || !strings.Contains(body, strings.TrimPrefix(srv2.URL, "http://")+"/next") {
		t.Fatalf("HTTPS page: %d %q", code, body)
	}
	if code, _ := get2("/.env"); code != 404 {
		t.Fatalf("HTTPS /.env: %d", code)
	}
	stop()
	// Back to HTTP under the HTTPS gate: nothing answers TLS any more.
	run(false)
	code, _ = get2("/page.html")
	t.Logf("HTTPS gate after the site turned HTTP: %d", code)
	if code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d", code)
	}
}
