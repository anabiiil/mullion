//go:build sharebrowser

package share

// A fixture for logging in with a real browser (manual):
//
//	go test -tags sharebrowser -run BrowserFixture -v ./internal/share/
//
// It serves a toy site behind the gate on http://localhost:<port> (a
// loopback origin browsers treat as secure, so the Secure __Host- cookie
// works) with the password testPW, for at most four minutes, and prints
// the URL. Touching the file it names ends it early.

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowserFixture(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><title>Toy fixture</title><h1>Toy fixture page</h1><p>path=%s</p><a id="self" href="https://shop.test/next">next</a>`, r.URL.Path)
		io.WriteString(w, "")
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	g, err := NewGate(Options{Site: "shop", SiteHost: "shop.test", Upstream: strings.TrimPrefix(u.URL, "http://"),
		Password: testPW, Expires: time.Now().Add(4 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	g.logf = t.Logf
	public := fmt.Sprintf("http://localhost:%d", port)
	g.SetPublicURL(public)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Logf("%s %s Origin=%q Sec-Fetch-Site=%q Referer=%q", r.Method, r.RequestURI, r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Referer"))
		g.ServeHTTP(w, r)
	})}
	go srv.Serve(l)
	defer srv.Close()
	stop := filepath.Join(os.TempDir(), fmt.Sprintf("share-browser-%d.stop", port))
	fmt.Printf("FIXTURE %s/orders?id=3 password=%s stopfile=%s\n", public, testPW, stop)
	for deadline := time.Now().Add(4 * time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if _, err := os.Stat(stop); err == nil {
			os.Remove(stop)
			return
		}
	}
}
