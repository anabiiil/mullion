package share

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testPW     = "correct-horse"
	testPublic = "abc-def.trycloudflare.com"
)

// upstream is a fake Caddy: it records what reached it and answers with
// handler (default: a small HTML page that links to itself).
type upstream struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []*http.Request
}

func (u *upstream) last(t *testing.T) *http.Request {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.reqs) == 0 {
		t.Fatal("nothing reached the upstream")
	}
	return u.reqs[len(u.reqs)-1]
}

func (u *upstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.reqs)
}

func newUpstream(t *testing.T, h http.HandlerFunc) *upstream {
	t.Helper()
	u := &upstream{}
	if h == nil {
		h = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<a href="https://shop.test/next">next</a>`)
		}
	}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.reqs = append(u.reqs, r.Clone(r.Context()))
		u.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(u.Close)
	return u
}

func newTestGate(t *testing.T, u *upstream, mod func(*Options)) *Gate {
	t.Helper()
	o := Options{
		Site:     "shop",
		SiteHost: "shop.test",
		Upstream: strings.TrimPrefix(u.URL, "http://"),
		Password: testPW,
		Expires:  time.Now().Add(time.Hour),
	}
	if mod != nil {
		mod(&o)
	}
	g, err := NewGate(o)
	if err != nil {
		t.Fatal(err)
	}
	g.failDelay = 0
	g.logf = t.Logf
	g.SetPublicURL("https://" + testPublic)
	return g
}

// serve runs one request through the gate as if cloudflared sent it.
func serve(g *Gate, r *http.Request) *httptest.ResponseRecorder {
	if r.RemoteAddr == "" || r.RemoteAddr == "192.0.2.1:1234" {
		r.RemoteAddr = "127.0.0.1:40000"
	}
	if r.Host == "" || r.Host == "example.com" {
		r.Host = testPublic
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	return w
}

func loginReq(pw, next string) *http.Request {
	form := url.Values{"password": {pw}, "next": {next}}
	r := httptest.NewRequest("POST", loginPath, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://"+testPublic)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Sec-Fetch-Dest", "document")
	return r
}

var (
	actionRe = regexp.MustCompile(`<form method="post" action="([^"]*)"`)
	nextRe   = regexp.MustCompile(`name="next" value="([^"]*)"`)
)

// browserLogin does what a browser does: load a protected page, read the
// form, and submit it with the Origin and Referer the Fetch standard
// prescribes under the page's Referrer-Policy (a non-CORS POST from a
// page with "no-referrer" carries "Origin: null" and no Referer).
func browserLogin(t *testing.T, g *Gate, page, pw string) *httptest.ResponseRecorder {
	t.Helper()
	w := get(g, page, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("GET %s: %d", page, w.Code)
	}
	am, nm := actionRe.FindStringSubmatch(w.Body.String()), nextRe.FindStringSubmatch(w.Body.String())
	if am == nil || nm == nil {
		t.Fatalf("no login form in %s", w.Body)
	}
	pageURL := "https://" + testPublic + page
	origin, referer := "https://"+testPublic, pageURL
	switch strings.TrimSpace(strings.ToLower(w.Header().Get("Referrer-Policy"))) {
	case "no-referrer":
		origin, referer = "null", ""
	case "origin", "strict-origin", "origin-when-cross-origin":
		referer = "https://" + testPublic + "/"
	case "", "same-origin", "strict-origin-when-cross-origin", "no-referrer-when-downgrade", "unsafe-url":
	default:
		t.Fatalf("unmodelled Referrer-Policy %q", w.Header().Get("Referrer-Policy"))
	}
	form := url.Values{"password": {pw}, "next": {html.UnescapeString(nm[1])}}
	r := httptest.NewRequest("POST", html.UnescapeString(am[1]), strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	if referer != "" {
		r.Header.Set("Referer", referer)
	}
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Sec-Fetch-User", "?1")
	r.Header.Set("Sec-Fetch-Dest", "document")
	r.Header.Set("Upgrade-Insecure-Requests", "1")
	return serve(g, r)
}

// login returns the gate's cookie as a Cookie header value, logging in
// the way a browser does.
func login(t *testing.T, g *Gate) string {
	t.Helper()
	w := browserLogin(t, g, "/", testPW)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			return c.Name + "=" + c.Value
		}
	}
	t.Fatal("login set no cookie")
	return ""
}

func get(g *Gate, path, cookie string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	return serve(g, r)
}

func TestNewGateValidates(t *testing.T) {
	u := newUpstream(t, nil)
	base := func() Options {
		return Options{Site: "shop", SiteHost: "shop.test", Upstream: strings.TrimPrefix(u.URL, "http://"),
			Password: "12345678", Expires: time.Now().Add(time.Hour)}
	}
	if _, err := NewGate(base()); err != nil {
		t.Fatalf("8 characters must be enough: %v", err)
	}
	bad := map[string]func(*Options){
		"7-char password":    func(o *Options) { o.Password = "1234567" },
		"7-rune password":    func(o *Options) { o.Password = "ééééééé" },
		"remote upstream":    func(o *Options) { o.Upstream = "192.168.1.5:80" },
		"named upstream":     func(o *Options) { o.Upstream = "example.com:80" },
		"upstream sans port": func(o *Options) { o.Upstream = "127.0.0.1" },
		"no site host":       func(o *Options) { o.SiteHost = "" },
		"odd site host":      func(o *Options) { o.SiteHost = "shop.test/evil" },
		"no site":            func(o *Options) { o.Site = "" },
		"expired":            func(o *Options) { o.Expires = time.Now().Add(-time.Second) },
		"open everything":    func(o *Options) { o.Open = []string{"/*"} },
	}
	for name, mod := range bad {
		o := base()
		mod(&o)
		if _, err := NewGate(o); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLoginPageGuardsEverything(t *testing.T) {
	u := newUpstream(t, nil)
	g := newTestGate(t, u, nil)
	for _, p := range []string{"/", "/admin", "/api/users?x=1", "/stripe/webhook"} {
		w := get(g, p, "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status %d", p, w.Code)
		}
		body := w.Body.String()
		if !strings.Contains(body, "Shared from Mullion") || strings.Contains(body, "shop") {
			t.Fatalf("%s: login page must say Shared from Mullion and not name the site:\n%s", p, body)
		}
		if !strings.Contains(w.Header().Get("X-Robots-Tag"), "noindex") {
			t.Fatalf("%s: no X-Robots-Tag noindex", p)
		}
		if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%s: login page cacheable", p)
		}
		if w.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatalf("%s: login page frameable", p)
		}
	}
	if u.count() != 0 {
		t.Fatal("an unauthenticated request reached the site")
	}
	// The form posts back the page asked for, escaped.
	w := get(g, `/x?a="><script>`, "")
	if strings.Contains(w.Body.String(), `"><script>`) {
		t.Fatal("next not escaped")
	}
	// Other methods get no form, just 401.
	r := httptest.NewRequest("POST", "/api", strings.NewReader("{}"))
	if w := serve(g, r); w.Code != http.StatusUnauthorized || u.count() != 0 {
		t.Fatalf("POST without cookie: %d", w.Code)
	}
}

func TestLoginAsABrowser(t *testing.T) {
	g := newTestGate(t, newUpstream(t, nil), nil)
	w := browserLogin(t, g, "/orders?id=3", testPW)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/orders?id=3" {
		t.Fatalf("browser login: %d %q %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	if rp := get(g, "/", "").Header().Get("Referrer-Policy"); rp == "" || strings.Contains(rp, "no-referrer") {
		t.Fatalf("login page Referrer-Policy %q makes browsers post Origin: null", rp)
	}
	if w := browserLogin(t, g, "/", "wrong-password"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", w.Code)
	}
}

func TestLoginPathReadsNoBodyExceptPOST(t *testing.T) {
	g := newTestGate(t, newUpstream(t, nil), nil)
	for _, m := range []string{"GET", "PUT", "DELETE", "PATCH", "OPTIONS"} {
		body := &countingReader{}
		r := httptest.NewRequest(m, loginPath+"?next=/x", body)
		r.Header.Set("Content-Type", "multipart/form-data; boundary=zzz")
		w := serve(g, r)
		if body.n > 0 {
			t.Errorf("%s %s read %d body bytes", m, loginPath, body.n)
		}
		want := http.StatusMethodNotAllowed
		if m == "GET" {
			want = http.StatusOK
		}
		if w.Code != want {
			t.Errorf("%s: %d, want %d", m, w.Code, want)
		}
	}
	// POST bodies are capped before parsing.
	big := strings.NewReader("password=" + strings.Repeat("a", 64<<10))
	r := httptest.NewRequest("POST", loginPath, big)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://"+testPublic)
	if w := serve(g, r); w.Code != http.StatusRequestEntityTooLarge && w.Code != http.StatusBadRequest {
		t.Fatalf("oversized login: %d", w.Code)
	}
	r = httptest.NewRequest("POST", loginPath, strings.NewReader("--zzz\r\n"))
	r.Header.Set("Content-Type", "multipart/form-data; boundary=zzz")
	r.Header.Set("Origin", "https://"+testPublic)
	if w := serve(g, r); w.Code == http.StatusSeeOther {
		t.Fatal("multipart login accepted")
	}
}

// countingReader is an endless body that counts what is read from it.
type countingReader struct{ n int }

func (c *countingReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	c.n += len(p)
	return len(p), nil
}

func TestLoginSetsHardenedCookie(t *testing.T) {
	g := newTestGate(t, newUpstream(t, nil), nil)
	if w := serve(g, loginReq("wrong-password", "/")); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", w.Code)
	} else if len(w.Result().Cookies()) != 0 {
		t.Fatal("wrong password set a cookie")
	}
	w := serve(g, loginReq(testPW, "/orders?id=3"))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/orders?id=3" {
		t.Fatalf("login: %d %q", w.Code, w.Header().Get("Location"))
	}
	sc := w.Header().Get("Set-Cookie")
	for _, want := range []string{cookieName + "=", "Path=/", "HttpOnly", "Secure", "SameSite=Lax"} {
		if !strings.Contains(sc, want) {
			t.Fatalf("cookie %q lacks %q", sc, want)
		}
	}
	if c := w.Result().Cookies()[0]; c.MaxAge < int((MaxDuration - time.Minute).Seconds()) {
		t.Fatalf("cookie lifetime %d s: a session cookie dies before a service worker does", c.MaxAge)
	}
	if strings.Contains(strings.ToLower(sc), "domain=") || !strings.HasPrefix(cookieName, "__Host-") {
		t.Fatalf("cookie must be host-only (__Host-): %q", sc)
	}
}

func TestLoginRefusesCrossSiteAndOpenRedirects(t *testing.T) {
	g := newTestGate(t, newUpstream(t, nil), nil)
	r := loginReq(testPW, "/")
	r.Header.Set("Origin", "https://evil.example")
	if w := serve(g, r); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin post: %d", w.Code)
	}
	r = loginReq(testPW, "/")
	r.Header.Del("Origin")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	if w := serve(g, r); w.Code != http.StatusForbidden {
		t.Fatalf("cross-site post: %d", w.Code)
	}
	r = loginReq(testPW, "/")
	r.Header.Set("Origin", "null")
	if w := serve(g, r); w.Code != http.StatusForbidden {
		t.Fatalf("null origin: %d", w.Code)
	}
	for _, next := range []string{"//evil.example/", `/\evil.example`, "https://evil.example/", "javascript:alert(1)",
		"/\t/evil.example", "\\\\evil", "", "evil", loginPath, "/%0d%0aSet-Cookie:x=y", "/a\r\nb"} {
		w := serve(g, loginReq(testPW, next))
		loc := w.Header().Get("Location")
		if w.Code != http.StatusSeeOther || (loc != "/" && loc != "/%0d%0aSet-Cookie:x=y") {
			t.Errorf("next=%q redirected to %q (%d)", next, loc, w.Code)
		}
	}
	// Until the public name is known there is no origin to check against:
	// fail closed.
	g2, err := NewGate(g.opts)
	if err != nil {
		t.Fatal(err)
	}
	if w := serve(g2, loginReq(testPW, "/")); w.Code == http.StatusSeeOther {
		t.Fatal("login accepted before the public URL was set")
	}
}

func TestLockOutCannotBeDodgedWithHeaders(t *testing.T) {
	g := newTestGate(t, newUpstream(t, nil), nil)
	attempt := func(pw, remote, cfip, xff string) int {
		r := loginReq(pw, "/")
		r.RemoteAddr = remote
		if cfip != "" {
			r.Header.Set("Cf-Connecting-Ip", cfip)
		}
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return serve(g, r).Code
	}
	for i := 0; i < maxFailures; i++ {
		if c := attempt("nope-nope", "127.0.0.1:1", "198.51.100.7", fmt.Sprintf("10.0.0.%d", i)); c != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d", i, c)
		}
	}
	// Locked: even the right password, whatever X-Forwarded-For says.
	if c := attempt(testPW, "127.0.0.1:2", "198.51.100.7", "10.9.9.9"); c != http.StatusTooManyRequests {
		t.Fatalf("locked client got %d", c)
	}
	// Another client is unaffected.
	if c := attempt(testPW, "127.0.0.1:3", "198.51.100.8", ""); c != http.StatusSeeOther {
		t.Fatalf("other client got %d", c)
	}
	// An IPv6 client can't rotate within its /64.
	for i := 0; i < maxFailures; i++ {
		attempt("nope-nope", "127.0.0.1:1", fmt.Sprintf("2001:db8:1:2::%x", i+1), "")
	}
	if c := attempt(testPW, "127.0.0.1:1", "2001:db8:1:2::ffff", ""); c != http.StatusTooManyRequests {
		t.Fatalf("rotating within a /64 got %d", c)
	}
	// Cf-Connecting-Ip is only believed from the local tunnel: from any
	// other address the address itself is the key.
	for i := 0; i < maxFailures; i++ {
		attempt("nope-nope", "203.0.113.9:5", fmt.Sprintf("198.51.100.%d", 100+i), "")
	}
	if c := attempt(testPW, "203.0.113.9:6", "198.51.100.200", ""); c != http.StatusTooManyRequests {
		t.Fatalf("spoofed Cf-Connecting-Ip from a non-local peer got %d", c)
	}
	// Garbage in the header shares one bucket instead of making new ones.
	if k1, k2 := g.clientKey(withHeader("Cf-Connecting-Ip", "1.2.3.4, 5.6.7.8")), g.clientKey(withHeader("Cf-Connecting-Ip", "junk")); k1 != k2 {
		t.Fatalf("unparseable Cf-Connecting-Ip made distinct keys %q %q", k1, k2)
	}
}

func withHeader(k, v string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set(k, v)
	return r
}

func TestGlobalLimitStopsRotatingClients(t *testing.T) {
	g := newTestGate(t, newUpstream(t, nil), nil)
	refused := false
	for i := 0; i < globalMax+5; i++ {
		r := loginReq("nope-nope", "/")
		r.Header.Set("Cf-Connecting-Ip", fmt.Sprintf("198.51.%d.%d", i/250, i%250+1))
		if serve(g, r).Code == http.StatusTooManyRequests {
			refused = true
		}
	}
	if !refused {
		t.Fatal("unlimited guesses from rotating addresses")
	}
	r := loginReq(testPW, "/")
	r.Header.Set("Cf-Connecting-Ip", "192.0.2.200")
	if w := serve(g, r); w.Code != http.StatusTooManyRequests {
		t.Fatalf("global limit not applied to a fresh address: %d", w.Code)
	}
}

func TestCookieForgeryAndOtherShares(t *testing.T) {
	u := newUpstream(t, nil)
	g := newTestGate(t, u, nil)
	other := newTestGate(t, u, nil)
	foreign := login(t, other)
	for _, c := range []string{foreign, cookieName + "=", cookieName + "=AAAA", cookieName + "=" + strings.Repeat("A", 64), "other=1"} {
		if w := get(g, "/", c); w.Code != http.StatusUnauthorized {
			t.Fatalf("cookie %q let us in: %d", c, w.Code)
		}
	}
	if u.count() != 0 {
		t.Fatal("forged cookie reached the site")
	}
}

func TestProxySetsUpstreamItselfAndCleansHeaders(t *testing.T) {
	u := newUpstream(t, nil)
	g := newTestGate(t, u, nil)
	c := login(t, g)
	r := httptest.NewRequest("GET", "http://evil.example/path?q=1", nil)
	r.Host = "evil.example"
	r.Header.Set("Cookie", "a=1; "+c+"; b=2")
	r.Header.Set("X-Forwarded-For", "6.6.6.6")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	r.Header.Set("X-Forwarded-Proto", "gopher")
	r.Header.Set("X-Forwarded-Prefix", "/evil")
	r.Header.Set("Forwarded", "for=6.6.6.6")
	r.Header.Set("X-Real-Ip", "6.6.6.6")
	r.Header.Set("X-Original-Url", "/admin")
	r.Header.Set("X-Rewrite-Url", "/admin")
	r.Header.Set("Cf-Connecting-Ip", "198.51.100.7")
	r.Header.Set("Cf-Visitor", `{"scheme":"https"}`)
	r.Header.Set("Connection", "X-Secret")
	r.Header.Set("X-Secret", "hop")
	r.Header.Set("Authorization", "Bearer app-token")
	r.Header.Set("Accept-Encoding", "gzip, br")
	r.Header.Set("Origin", "https://"+testPublic)
	r.Header.Set("Referer", "https://"+testPublic+"/cart")
	r.RemoteAddr = "127.0.0.1:1"
	w := serve(g, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	got := u.last(t)
	if got.Host != "shop.test" {
		t.Errorf("upstream Host %q", got.Host)
	}
	if got.URL.Path != "/path" || got.URL.RawQuery != "q=1" {
		t.Errorf("upstream URL %v", got.URL)
	}
	if ck := got.Header.Get("Cookie"); ck != "a=1; b=2" {
		t.Errorf("upstream Cookie %q", ck)
	}
	want := map[string]string{
		"X-Forwarded-For": "198.51.100.7", "X-Forwarded-Host": "shop.test", "X-Forwarded-Proto": "http",
		"X-Forwarded-Prefix": "", "Forwarded": "", "X-Real-Ip": "", "X-Original-Url": "", "X-Rewrite-Url": "",
		"Cf-Connecting-Ip": "198.51.100.7", "Cf-Visitor": "", "X-Secret": "", "Authorization": "Bearer app-token",
		"Accept-Encoding": "", "Origin": "http://shop.test", "Referer": "http://shop.test/cart",
	}
	for k, v := range want {
		if got.Header.Get(k) != v {
			t.Errorf("upstream %s = %q, want %q", k, got.Header.Get(k), v)
		}
	}
	r = httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Cookie", c)
	r.Header.Set("Cf-Connecting-Ip", "junk")
	serve(g, r)
	if xff := u.last(t).Header.Get("X-Forwarded-For"); xff != "127.0.0.1" {
		t.Errorf("X-Forwarded-For without a usable Cf-Connecting-Ip: %q", xff)
	}
	if vals := got.Header.Values("X-Forwarded-For"); len(vals) != 1 {
		t.Errorf("X-Forwarded-For values %q", vals)
	}
	// A foreign Origin passes untouched, so the app's CSRF checks still see it.
	r = httptest.NewRequest("POST", "/x", nil)
	r.Header.Set("Cookie", c)
	r.Header.Set("Origin", "https://evil.example")
	serve(g, r)
	if o := u.last(t).Header.Get("Origin"); o != "https://evil.example" {
		t.Errorf("foreign Origin became %q", o)
	}
}

func TestOpenPathsSkipPasswordExactlyAsForwarded(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	g := newTestGate(t, u, func(o *Options) { o.Open = []string{"/stripe/webhook", "/hooks/*"} })
	for _, p := range []string{"/stripe/webhook", "/hooks/github?x=1"} {
		r := httptest.NewRequest("POST", p, strings.NewReader("{}"))
		r.Header.Set("Cookie", "keep=1; "+cookieName+"=x")
		if w := serve(g, r); w.Code != http.StatusOK {
			t.Fatalf("%s: %d", p, w.Code)
		}
		got := u.last(t)
		want, _, _ := strings.Cut(p, "?")
		if got.URL.Path != want || got.URL.RawPath != "" || got.Header.Get("Cookie") != "keep=1" {
			t.Fatalf("%s forwarded as %q raw %q cookie %q", p, got.URL.Path, got.URL.RawPath, got.Header.Get("Cookie"))
		}
	}
	n := u.count()
	for _, p := range []string{"/stripe/webhook/../../admin", "/stripe%2f..%2fadmin", "/stripe/webhook%2F..%2Fadmin",
		"/hooks/%2e%2e/admin", "/hooks/..%5cadmin", "//hooks/x", "/hooks/./x", "/hooks", "/stripe/webhook/x"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RequestURI = p
		r.URL, _ = url.ParseRequestURI(p)
		if w := serve(g, r); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d (should need the password)", p, w.Code)
		}
	}
	if u.count() != n {
		t.Fatal("a non-open path reached the site without the password")
	}
}

func TestExpiryRefusesEverythingWithWallClock(t *testing.T) {
	u := newUpstream(t, nil)
	g := newTestGate(t, u, func(o *Options) { o.Open = []string{"/hook"} })
	c := login(t, g)
	if strings.Contains(g.expiresAt().String(), "m=") {
		t.Fatal("expiry keeps a monotonic reading: a Mac that slept would serve late")
	}
	g.SetExpires(time.Now().Add(2 * time.Hour))
	if strings.Contains(g.expiresAt().String(), "m=") {
		t.Fatal("SetExpires keeps a monotonic reading")
	}
	if w := get(g, "/", c); w.Code != http.StatusOK {
		t.Fatalf("before expiry: %d", w.Code)
	}
	// The wall clock jumps past the end, as after a sleep.
	jump := time.Now().Add(3 * time.Hour)
	g.now = func() time.Time { return jump }
	n := u.count()
	for _, r := range []*http.Request{
		httptest.NewRequest("GET", "/", nil), httptest.NewRequest("POST", "/hook", nil),
		httptest.NewRequest("GET", loginPath, nil), loginReq(testPW, "/"),
	} {
		r.Header.Set("Cookie", c)
		if w := serve(g, r); w.Code != http.StatusGone {
			t.Errorf("%s %s after expiry: %d", r.Method, r.URL.Path, w.Code)
		}
	}
	if u.count() != n {
		t.Fatal("an expired share reached the site")
	}
	select {
	case <-g.Done():
	default:
		t.Fatal("Done not closed on expiry")
	}
	// No coming back.
	g.SetExpires(jump.Add(time.Hour))
	if w := get(g, "/", c); w.Code != http.StatusGone {
		t.Fatalf("revived after expiry: %d", w.Code)
	}
}

func TestRewriteThroughGate(t *testing.T) {
	page := `<a href="https://shop.test/a">a</a><script>var u="https:\/\/shop.test\/api"</script>`
	want := `<a href="https://` + testPublic + `/a">a</a><script>var u="https:\/\/` + testPublic + `\/api"</script>`
	routes := map[string]http.HandlerFunc{
		"/split": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("ETag", `"v1"`)
			for i := 0; i < len(page); i++ { // one byte per chunk
				w.Write([]byte{page[i]})
				w.(http.Flusher).Flush()
			}
		},
		"/len": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Length", fmt.Sprint(len(page)))
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Accept-Ranges", "bytes")
			io.WriteString(w, page)
		},
		"/gzip": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Accept-Encoding") != "" {
				t.Errorf("gate asked for an encoding: %q", r.Header.Get("Accept-Encoding"))
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "gzip") // regardless of what was asked
			gz := gzip.NewWriter(w)
			io.WriteString(gz, page)
			gz.Close()
		},
		"/br": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Encoding", "br")
			io.WriteString(w, "https://shop.test/")
		},
		"/png": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, "https://shop.test/")
		},
		"/big": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			io.WriteString(w, "https://shop.test/"+strings.Repeat("x", 200))
		},
		"/range": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Range", "bytes 0-17/100")
			w.WriteHeader(http.StatusPartialContent)
			io.WriteString(w, "https://shop.test/")
		},
		"/redirect": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "http://shop.test/login?next=https%3A%2F%2Fshop.test%2Fx")
			w.Header().Add("Set-Cookie", "laravel_session=abc; Domain=shop.test; Path=/; HttpOnly")
			w.Header().Add("Set-Cookie", "xsrf=1; path=/; domain=.shop.test; secure")
			w.Header().Set("Alt-Svc", `h3=":443"`)
			w.Header().Set("Cache-Control", "public, max-age=60")
			w.Header().Set("Content-Security-Policy", "connect-src 'self' wss://shop.test")
			w.WriteHeader(http.StatusFound)
		},
	}
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { routes[r.URL.Path](w, r) })
	g := newTestGate(t, u, nil)
	c := login(t, g)

	for _, p := range []string{"/split", "/len", "/gzip"} {
		w := get(g, p, c)
		if w.Body.String() != want {
			t.Errorf("%s body:\n got %s\nwant %s", p, w.Body, want)
		}
		if cl := w.Header().Get("Content-Length"); cl != "" {
			t.Errorf("%s Content-Length %q on a rewritten (streamed) body", p, cl)
		}
		if ce := w.Header().Get("Content-Encoding"); ce != "" {
			t.Errorf("%s still says Content-Encoding %q", p, ce)
		}
		if et := w.Header().Get("ETag"); et != "" && !strings.HasPrefix(et, "W/") {
			t.Errorf("%s strong ETag %q on a changed body", p, et)
		}
		if w.Header().Get("Accept-Ranges") != "" {
			t.Errorf("%s offers ranges on a rewritten body", p)
		}
	}
	// HEAD: no body, and no Content-Length that would be wrong for GET.
	r := httptest.NewRequest("HEAD", "/len", nil)
	r.Header.Set("Cookie", c)
	w := serve(g, r)
	if w.Body.Len() != 0 || w.Header().Get("Content-Length") == fmt.Sprint(len(page)) {
		t.Errorf("HEAD: body %d bytes, Content-Length %q", w.Body.Len(), w.Header().Get("Content-Length"))
	}
	if et := w.Header().Get("ETag"); et != `W/"v1"` {
		t.Errorf("HEAD ETag %q", et)
	}
	// Untouched: other encodings, binaries and partial bodies.
	for _, p := range []string{"/br", "/png", "/range"} {
		if w := get(g, p, c); w.Body.String() != "https://shop.test/" {
			t.Errorf("%s was rewritten: %s", p, w.Body)
		}
	}
	if w := get(g, "/big", c); w.Body.String() != "https://"+testPublic+"/"+strings.Repeat("x", 200) {
		t.Errorf("/big not rewritten (%d bytes)", w.Body.Len())
	}
	// Headers.
	w = get(g, "/redirect", c)
	if loc := w.Header().Get("Location"); loc != "https://"+testPublic+"/login?next=https%3A%2F%2F"+testPublic+"%2Fx" {
		t.Errorf("Location %q", loc)
	}
	for _, sc := range w.Header().Values("Set-Cookie") {
		if strings.Contains(strings.ToLower(sc), "domain") {
			t.Errorf("Set-Cookie keeps a Domain: %q", sc)
		}
	}
	if len(w.Header().Values("Set-Cookie")) != 2 {
		t.Errorf("Set-Cookie lost: %q", w.Header().Values("Set-Cookie"))
	}
	if w.Header().Get("Alt-Svc") != "" {
		t.Error("Alt-Svc from Caddy passed through")
	}
	if cc := w.Header().Get("Cache-Control"); strings.Contains(cc, "public") || !strings.Contains(cc, "private") {
		t.Errorf("Cache-Control %q lets Cloudflare cache a password-protected page", cc)
	}
	if w.Header().Get("Cloudflare-CDN-Cache-Control") != "no-store" {
		t.Error("no Cloudflare-CDN-Cache-Control: no-store")
	}
	if csp := w.Header().Get("Content-Security-Policy"); csp != "connect-src 'self' wss://"+testPublic {
		t.Errorf("CSP %q", csp)
	}
}

func TestWebSocketPassesAndIsCutOnExpiry(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || r.Header.Get("Origin") != "http://shop.test" {
			http.Error(w, "no upgrade", http.StatusBadRequest)
			return
		}
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		brw.Flush()
		io.Copy(conn, brw) // echo
	})
	g := newTestGate(t, u, nil)
	c := login(t, g)
	srv := httptest.NewServer(g)
	defer srv.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET /app HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nOrigin: https://%s\r\nCookie: %s\r\n\r\n", testPublic, testPublic, c)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %v %v", resp, err)
	}
	conn.Write([]byte("ping"))
	buf := make([]byte, 4)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo: %q %v", buf, err)
	}
	jump := time.Now().Add(2 * time.Hour)
	g.now = func() time.Time { return jump }
	g.checkExpiry()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := br.ReadByte(); err == nil {
		t.Fatal("WebSocket still open after expiry")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("WebSocket not closed on expiry (read timed out)")
	}
}

func TestUpstreamErrorsAreGeneric(t *testing.T) {
	u := newUpstream(t, nil)
	g := newTestGate(t, u, nil)
	c := login(t, g)
	u.Close()
	w := get(g, "/", c)
	if w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), "127.0.0.1") || strings.Contains(w.Body.String(), "dial") {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
}

var _ = bytes.Equal

// Attempts are counted before the slow part, so a burst gets no more
// guesses than a patient attacker.
func TestBurstsCannotExceedTheLimits(t *testing.T) {
	g := newTestGate(t, newUpstream(t, nil), nil)
	g.failDelay = 30 * time.Millisecond
	burst := func(n int, ip func(i int) string) (tried int) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				r := loginReq("nope-nope", "/")
				r.Header.Set("Cf-Connecting-Ip", ip(i))
				if serve(g, r).Code == http.StatusUnauthorized {
					mu.Lock()
					tried++
					mu.Unlock()
				}
			}(i)
		}
		wg.Wait()
		return tried
	}
	if n := burst(40, func(int) string { return "198.51.100.7" }); n > maxFailures {
		t.Fatalf("one address got %d guesses in a burst (limit %d)", n, maxFailures)
	}
	total := maxFailures
	for round := 0; round < 4; round++ {
		total += burst(40, func(i int) string { return fmt.Sprintf("203.0.%d.%d", round, i+1) })
	}
	if total > globalMax+2 {
		t.Fatalf("%d guesses within a minute from rotating addresses (global limit %d)", total, globalMax)
	}
}

func TestQueryAndOpenPathForwardedByteForByte(t *testing.T) {
	var seen string
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { seen = r.RequestURI })
	g := newTestGate(t, u, func(o *Options) { o.Open = []string{"/hooks/*", "/wc-api/stripe/"} })
	c := login(t, g)
	for _, target := range []string{"/s?z=1&q=100%&a=1;b=2&c", "/p?x=%zz&y=a+b"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RequestURI, r.URL = target, mustURL(target)
		r.Header.Set("Cookie", c)
		serve(g, r)
		if seen != target {
			t.Errorf("forwarded %q as %q", target, seen)
		}
	}
	for _, target := range []string{"/hooks/a(b)'c!", "/hooks/x/", "/wc-api/stripe/", "/hooks/a;b?q=1;2"} {
		r := httptest.NewRequest("POST", "/", nil)
		r.RequestURI, r.URL = target, mustURL(target)
		if w := serve(g, r); w.Code != http.StatusOK || seen != target {
			t.Errorf("open %q: %d, forwarded as %q", target, w.Code, seen)
		}
	}
}

func mustURL(s string) *url.URL {
	u, err := url.ParseRequestURI(s)
	if err != nil {
		panic(err)
	}
	return u
}

func TestSiteCannotTouchTheGateCookie(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", cookieName+"=evil; Path=/; Secure")
		w.Header().Add("Set-Cookie", " "+cookieName+" =evil2; Path=/")
		w.Header().Add("Set-Cookie", "app=1; Path=/")
		w.Header().Set("Clear-Site-Data", `"cache", "cookies", "storage"`)
	})
	g := newTestGate(t, u, nil)
	w := get(g, "/logout", login(t, g))
	sc := w.Header().Values("Set-Cookie")
	if len(sc) != 1 || !strings.HasPrefix(sc[0], "app=1") {
		t.Fatalf("Set-Cookie %q", sc)
	}
	if csd := w.Header().Get("Clear-Site-Data"); strings.Contains(csd, "cookies") || !strings.Contains(csd, "storage") {
		t.Fatalf("Clear-Site-Data %q", csd)
	}
	u2 := newUpstream(t, func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Clear-Site-Data", `"*"`) })
	g2 := newTestGate(t, u2, nil)
	if csd := get(g2, "/", login(t, g2)).Header().Get("Clear-Site-Data"); strings.Contains(csd, "*") || strings.Contains(csd, "cookies") {
		t.Fatalf("Clear-Site-Data * became %q", csd)
	}
	// A spaced name still counts as the gate's cookie and isn't forwarded.
	c := login(t, g)
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Cookie", "a=1; "+strings.Replace(c, "=", " =", 1))
	serve(g, r)
	if ck := u.last(t).Header.Get("Cookie"); ck != "a=1" {
		t.Fatalf("forwarded Cookie %q", ck)
	}
}

func TestClosedWebSocketsAreForgotten(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		brw.Flush()
		conn.Close()
	})
	g := newTestGate(t, u, nil)
	c := login(t, g)
	srv := httptest.NewServer(g)
	defer srv.Close()
	for i := 0; i < 20; i++ {
		conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "GET /ws HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nCookie: %s\r\n\r\n", c)
		io.Copy(io.Discard, conn)
		conn.Close()
	}
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		g.mu.Lock()
		n := len(g.hijacked)
		g.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d closed WebSockets still tracked", n)
		}
	}
}

func TestShareLengthCapped(t *testing.T) {
	u := newUpstream(t, nil)
	_, err := NewGate(Options{Site: "shop", SiteHost: "shop.test", Upstream: strings.TrimPrefix(u.URL, "http://"),
		Password: testPW, Expires: time.Now().Add(MaxDuration + time.Hour)})
	if err == nil {
		t.Fatal("a share longer than MaxDuration was accepted")
	}
}

func TestLogLinesCannotBeForged(t *testing.T) {
	u := newUpstream(t, nil)
	g := newTestGate(t, u, nil)
	var lines []string
	g.logf = func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	c := login(t, g)
	u.Close()
	r := httptest.NewRequest("GET", "/a%0a2026/12/26%20forged", nil)
	r.Header.Set("Cookie", c)
	serve(g, r)
	for _, l := range lines {
		if strings.Contains(l, "\n") {
			t.Fatalf("log line with a newline: %q", l)
		}
	}
	if len(lines) == 0 {
		t.Fatal("nothing logged")
	}
}

// Streamed HTML must reach the visitor while the site is still writing.
func TestStreamedTextArrivesPromptly(t *testing.T) {
	release := make(chan struct{})
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", r.URL.Query().Get("ct"))
		io.WriteString(w, "<p>first chunk https://shop.test/a</p>\n")
		w.(http.Flusher).Flush()
		<-release
		io.WriteString(w, "<p>second</p>")
	})
	defer close(release)
	g := newTestGate(t, u, nil)
	c := login(t, g)
	srv := httptest.NewServer(g)
	defer srv.Close()
	for _, ct := range []string{"text/html", "text/plain", "application/json"} {
		req, _ := http.NewRequest("GET", srv.URL+"/stream?ct="+url.QueryEscape(ct), nil)
		req.Header.Set("Cookie", c)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got := make(chan string, 1)
		go func() {
			b := make([]byte, 200)
			n, _ := io.ReadAtLeast(resp.Body, b, len("<p>first chunk https://"+testPublic+"/a</p>\n"))
			got <- string(b[:n])
		}()
		select {
		case s := <-got:
			if s != "<p>first chunk https://"+testPublic+"/a</p>\n" {
				t.Errorf("%s: first part %q", ct, s)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("%s: the first chunk didn't arrive while the site was still writing", ct)
		}
		resp.Body.Close()
	}
}
