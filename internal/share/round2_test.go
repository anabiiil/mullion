package share

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// N1: the app learns the visitor's address from Cf-Connecting-Ip, set by
// the gate from its own parsed value, and only when that value is sound.
func TestCfConnectingIPReachesTheApp(t *testing.T) {
	u := newUpstream(t, nil)
	g := newTestGate(t, u, nil)
	c := login(t, g)
	cases := []struct {
		name   string
		remote string
		hdrs   [][2]string
		want   string
	}{
		{"one valid", "127.0.0.1:1", [][2]string{{"Cf-Connecting-Ip", "198.51.100.7"}}, "198.51.100.7"},
		{"ipv6", "127.0.0.1:1", [][2]string{{"Cf-Connecting-Ip", " 2001:db8::1 "}}, "2001:db8::1"},
		{"missing", "127.0.0.1:1", nil, ""},
		{"junk", "127.0.0.1:1", [][2]string{{"Cf-Connecting-Ip", "evil"}}, ""},
		{"list", "127.0.0.1:1", [][2]string{{"Cf-Connecting-Ip", "1.2.3.4, 5.6.7.8"}}, ""},
		{"repeated", "127.0.0.1:1", [][2]string{{"Cf-Connecting-Ip", "1.2.3.4"}, {"Cf-Connecting-Ip", "5.6.7.8"}}, ""},
		{"underscore spelling only", "127.0.0.1:1", [][2]string{{"CF_Connecting_IP", "1.2.3.4"}}, ""},
		{"underscore beside the real one", "127.0.0.1:1", [][2]string{{"Cf-Connecting-Ip", "1.2.3.4"}, {"CF_Connecting_IP", "5.6.7.8"}}, ""},
		{"not from the tunnel", "203.0.113.9:1", [][2]string{{"Cf-Connecting-Ip", "1.2.3.4"}}, ""},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("Cookie", c)
		for _, h := range tc.hdrs {
			r.Header[h[0]] = append(r.Header[h[0]], h[1]) // raw keys, as a client may send them
		}
		serve(g, r)
		got := u.last(t)
		if v := got.Header.Get("Cf-Connecting-Ip"); v != tc.want {
			t.Errorf("%s: app got Cf-Connecting-Ip %q, want %q", tc.name, v, tc.want)
		}
		for k := range got.Header {
			if strings.EqualFold(strings.ReplaceAll(k, "_", "-"), "cf-connecting-ip") && k != "Cf-Connecting-Ip" {
				t.Errorf("%s: %s passed through", tc.name, k)
			}
		}
	}
}

// N2: a body labelled gzip that isn't (or is empty) passes unchanged.
func TestMislabelledGzipPassesThrough(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		switch r.URL.Path {
		case "/redirect":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Location", "https://shop.test/next")
			w.WriteHeader(http.StatusFound)
		case "/plain":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "not gzip https://shop.test/")
		case "/real":
			w.Header().Set("Content-Type", "text/html")
			gz := gzip.NewWriter(w)
			io.WriteString(gz, "https://shop.test/")
			gz.Close()
		}
	})
	g := newTestGate(t, u, nil)
	c := login(t, g)
	if w := get(g, "/redirect", c); w.Code != http.StatusFound || w.Header().Get("Location") != "https://"+testPublic+"/next" {
		t.Fatalf("empty gzip redirect: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := get(g, "/plain", c); w.Code != http.StatusOK || w.Body.String() != "not gzip https://shop.test/" {
		t.Fatalf("mislabelled body: %d %q", w.Code, w.Body)
	}
	if w := get(g, "/real", c); w.Body.String() != "https://"+testPublic+"/" {
		t.Fatalf("real gzip: %q", w.Body)
	}
}

func TestAttachmentsPassUnrewritten(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", `attachment; filename="export.csv"`)
		w.Header().Set("Content-Length", "26")
		io.WriteString(w, "url\nhttps://shop.test/a\n\n\n")
	})
	g := newTestGate(t, u, nil)
	w := get(g, "/export", login(t, g))
	if w.Body.String() != "url\nhttps://shop.test/a\n\n\n" || w.Header().Get("Content-Length") != "26" {
		t.Fatalf("download changed: %q, length %q", w.Body, w.Header().Get("Content-Length"))
	}
}

// N4: each share starts its own log; the previous one is kept once.
func TestEachShareStartsAFreshLog(t *testing.T) {
	paths := testPaths(t)
	os.MkdirAll(paths.LogsDir(), 0o755)
	os.WriteFile(LogPath(paths, "shop"), bytes.Repeat([]byte("x"), maxLog+10), 0o600)
	f, w, err := openShareLog(paths, "shop")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, "new share\n")
	f.Close()
	if b, _ := os.ReadFile(LogPath(paths, "shop")); string(b) != "new share\n" {
		t.Fatalf("log after a new share starts: %d bytes", len(b))
	}
	if fi, err := os.Stat(LogPath(paths, "shop") + ".1"); err != nil || fi.Size() != maxLog+10 {
		t.Fatalf("previous log not kept: %v", err)
	}
	if fi, _ := os.Stat(LogPath(paths, "shop")); fi.Mode().Perm()&0o077 != 0 && filepath.Separator == '/' {
		t.Fatalf("log mode %v", fi.Mode().Perm())
	}
}

func TestOpenPathRiskYii(t *testing.T) {
	if r := OpenPathRisk("Yii"); !strings.Contains(r, "?r=") {
		t.Fatalf("Yii: %q", r)
	}
}
