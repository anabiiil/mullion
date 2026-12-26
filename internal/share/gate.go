// Package share publishes one local site through a Cloudflare quick
// tunnel for a limited time, behind a password:
//
//	internet → Cloudflare → cloudflared → Gate (127.0.0.1) → Mullion's Caddy → site
//
// The Gate is a reverse proxy for exactly one host. It asks for the
// password (a signed cookie afterwards), lets a few exact webhook paths
// through without it, rewrites the site's own URLs to the public ones,
// and refuses everything once the share's time is over. Serve runs the
// whole life of one share: the gate, the cloudflared child and the state
// file other Mullion processes read.
package share

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"pm/internal/caddy"
)

// Options describe one share.
type Options struct {
	Site     string // Mullion's site name ("shop")
	SiteHost string // the host Caddy serves it on ("shop.test")
	Secure   bool   // the site is HTTPS (Caddy's local CA)
	// Upstream is the loopback host:port of Mullion's Caddy
	// ("127.0.0.1:443"). The gate always dials it, whatever a request
	// says, and sends Host/SNI = SiteHost.
	Upstream string
	Password string   // 8 characters or more
	Open     []string // exact paths or "/prefix/*" that skip the password
	Expires  time.Time
	// HideDotFiles answers 404 for any path with a segment that starts
	// with a dot (.env, .git), except /.well-known/: for sites Caddy
	// serves from disk. Not for dev servers (Vite serves
	// /node_modules/.vite/…).
	HideDotFiles bool
}

// MinPasswordLen is the shortest password a share accepts.
const MinPasswordLen = 8

const (
	// reservedPrefix holds the gate's own pages; it shadows the same
	// path on the site, which is why the name is unlikely.
	reservedPrefix = "/__mullion_share"
	loginPath      = reservedPrefix + "/login"
)

// Gate is the password-checking reverse proxy of one share.
type Gate struct {
	opts       Options
	open       openPaths
	key        []byte   // HMAC key for the cookie, random per share
	pwSum      [32]byte // SHA-256 of the password, compared in constant time
	proxy      *httputil.ReverseProxy
	limit      *limiter
	siteOrigin string // "https://shop.test"

	now       func() time.Time
	failDelay time.Duration // pause before answering a wrong password
	logf      func(format string, args ...any)

	mu           sync.Mutex
	public       string // public host, "" until SetPublicURL
	publicOrigin string // its scheme://host
	expires      time.Time
	done         chan struct{}
	ended        bool
	hijacked     map[net.Conn]struct{}
}

var hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// validHost reports whether h is a plain lowercase DNS name.
func validHost(h string) bool { return len(h) <= 253 && hostRe.MatchString(h) }

// NewGate checks the options and builds the gate. For an HTTPS site the
// upstream certificate is verified against Mullion's local CA root
// (caddy.RootCertPath), never skipped.
func NewGate(o Options) (*Gate, error) {
	o.SiteHost = strings.ToLower(strings.TrimSpace(o.SiteHost))
	switch {
	case o.Site == "":
		return nil, errors.New("share: no site name")
	case !validHost(o.SiteHost):
		return nil, fmt.Errorf("share: %q is not a host name", o.SiteHost)
	case utf8.RuneCountInString(o.Password) < MinPasswordLen:
		return nil, fmt.Errorf("the password must have at least %d characters", MinPasswordLen)
	case len(o.Password) > 1024:
		return nil, errors.New("the password is too long")
	case !o.Expires.After(time.Now()):
		return nil, errors.New("share: the end time has passed")
	case o.Expires.After(time.Now().Add(MaxDuration + time.Minute)):
		return nil, fmt.Errorf("a share can run for at most %s", MaxDuration)
	}
	if err := checkLoopback(o.Upstream); err != nil {
		return nil, err
	}
	open, err := parseOpenPaths(o.Open)
	if err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	scheme := "http"
	tlsConf := (*tls.Config)(nil)
	if o.Secure {
		scheme = "https"
		pem, err := os.ReadFile(caddy.RootCertPath())
		if err != nil {
			return nil, fmt.Errorf("reading Mullion's local CA certificate: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificate in %s", caddy.RootCertPath())
		}
		tlsConf = &tls.Config{RootCAs: pool, ServerName: o.SiteHost, MinVersion: tls.VersionTLS12}
	}
	g := &Gate{
		opts:       o,
		open:       open,
		key:        key,
		pwSum:      sha256.Sum256([]byte(o.Password)),
		limit:      newLimiter(),
		siteOrigin: scheme + "://" + o.SiteHost,
		now:        time.Now,
		failDelay:  time.Second,
		logf:       log.Printf,
		expires:    o.Expires.Round(0), // wall clock only: see expired
		done:       make(chan struct{}),
		hijacked:   map[net.Conn]struct{}{},
	}
	upstream := o.Upstream
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy: nil, // never an HTTP(S)_PROXY from the environment
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", upstream)
		},
		TLSClientConfig:     tlsConf,
		DisableCompression:  true, // or Go adds gzip and undoes it behind our back
		ForceAttemptHTTP2:   false,
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	g.proxy = &httputil.ReverseProxy{
		Rewrite:        g.rewriteRequest,
		Transport:      transport,
		ModifyResponse: g.modifyResponse,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if !errors.Is(err, context.Canceled) {
				g.logf("share: %s %q: %q", r.Method, r.URL.Path, err.Error())
			}
			writePlain(w, http.StatusBadGateway, "The shared site is not responding.")
		},
		ErrorLog: log.New(logWriter{g}, "", 0),
	}
	return g, nil
}

type logWriter struct{ g *Gate }

func (l logWriter) Write(p []byte) (int, error) {
	l.g.logf("%q", strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// checkLoopback accepts only a numeric loopback host:port.
func checkLoopback(hostport string) error {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil || port == "" {
		return fmt.Errorf("share: upstream %q is not host:port", hostport)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("share: upstream %q is not a loopback address", hostport)
	}
	return nil
}

// SetPublicURL records the tunnel's public URL ("https://x.trycloudflare.com").
// Until it is set the gate rewrites nothing and accepts no login: there
// is no origin to check a login against. Anything but an https URL with
// a plain host name is ignored.
//
// http://localhost:<port> and http://127.0.0.1:<port> are accepted too,
// for checking the gate with a real browser on this machine: browsers
// treat those origins as secure, so the Secure __Host- cookie works.
func (g *Gate) SetPublicURL(u string) {
	p, err := url.Parse(u)
	ok := err == nil && p.User == nil && p.Path == "" && p.RawQuery == "" && !p.ForceQuery && p.Fragment == ""
	switch {
	case ok && p.Scheme == "https" && validHost(p.Host):
	case ok && p.Scheme == "http" && (p.Hostname() == "localhost" || p.Hostname() == "127.0.0.1") && p.Port() != "":
	default:
		g.logf("share: ignoring public URL %q", u)
		return
	}
	g.mu.Lock()
	g.public, g.publicOrigin = p.Host, p.Scheme+"://"+p.Host
	g.mu.Unlock()
}

// publicOriginStr is the public scheme://host, "" until SetPublicURL.
func (g *Gate) publicOriginStr() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.publicOrigin
}

func (g *Gate) publicHost() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.public
}

// SetExpires moves the share's end (Extend). An ended share stays ended.
func (g *Gate) SetExpires(t time.Time) {
	g.mu.Lock()
	if !g.ended {
		g.expires = t.Round(0)
	}
	g.mu.Unlock()
}

func (g *Gate) expiresAt() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.expires
}

// Done is closed when the share has ended.
func (g *Gate) Done() <-chan struct{} { return g.done }

// expired reports whether the share's time is over, ending it if so.
// expires carries no monotonic reading, so the comparison is on the
// wall clock: a Mac that slept past the end refuses the very first
// request after waking, although Go's monotonic clock may not have
// counted the sleep.
func (g *Gate) expired() bool {
	g.mu.Lock()
	over := g.ended || !g.now().Before(g.expires)
	g.mu.Unlock()
	if over {
		g.end()
	}
	return over
}

// checkExpiry is expired for a ticker: it ends the share (closing
// WebSockets) without waiting for a request.
func (g *Gate) checkExpiry() bool { return g.expired() }

// Watch checks the expiry every interval until ctx ends or the share
// does. A short wall-clock tick rather than one long timer, for the same
// reason as expired.
func (g *Gate) Watch(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-g.done:
			return
		case <-t.C:
			g.checkExpiry()
		}
	}
}

// end closes Done and every hijacked (WebSocket) connection, once.
func (g *Gate) end() {
	g.mu.Lock()
	if g.ended {
		g.mu.Unlock()
		return
	}
	g.ended = true
	conns := make([]net.Conn, 0, len(g.hijacked))
	for c := range g.hijacked {
		conns = append(conns, c)
	}
	g.mu.Unlock()
	close(g.done)
	for _, c := range conns {
		c.Close()
	}
}

// ServeHTTP is the whole policy: expired → 410 everywhere; the login
// page; open paths; a valid cookie; otherwise the login form.
func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if g.expired() {
		w.Header().Set("Connection", "close")
		writePlain(w, http.StatusGone, "This share has ended.")
		return
	}
	if r.URL.Path == loginPath || r.RequestURI == loginPath {
		g.handleLogin(w, r)
		return
	}
	if g.opts.HideDotFiles && dotPath(r) {
		writePlain(w, http.StatusNotFound, "Not found.")
		return
	}
	if fwd := g.open.match(r.RequestURI); fwd != "" {
		g.forward(w, r, fwd)
		return
	}
	if g.authorized(r) {
		g.forward(w, r, "")
		return
	}
	g.loginForm(w, r, http.StatusUnauthorized, "")
}

// dotPath reports whether the request's path names a dot file or folder
// in any spelling: both the decoded path and the raw target are split on
// slashes and backslashes (and the raw one also on encoded ones), and a
// segment starting with "." or "%2e" counts. Only a leading
// "/.well-known/" segment is allowed. This is a filter for the common
// leaks (.env, .git, .htpasswd), not a sandbox: files without a dot,
// such as db.sqlite, are the owner's to keep out of the web root.
func dotPath(r *http.Request) bool {
	raw, _, _ := strings.Cut(r.RequestURI, "?")
	for i, p := range []string{r.URL.Path, raw} {
		if i == 1 {
			p = strings.NewReplacer("%2f", "/", "%2F", "/", "%5c", "/", "%5C", "/").Replace(p)
		}
		segs := strings.FieldsFunc(p, func(c rune) bool { return c == '/' || c == '\\' })
		for j, s := range segs {
			if j == 0 && s == ".well-known" && len(segs) > 1 && !strings.HasPrefix(segs[1], ".") {
				continue
			}
			if strings.HasPrefix(s, ".") || len(s) >= 3 && strings.EqualFold(s[:3], "%2e") {
				return true
			}
		}
	}
	return false
}

type forcedPathKey struct{}

// forward proxies r to the site; a non-empty path replaces the request's
// (an open path is forwarded exactly as matched).
func (g *Gate) forward(w http.ResponseWriter, r *http.Request, path string) {
	if path != "" {
		r = r.WithContext(context.WithValue(r.Context(), forcedPathKey{}, path))
	}
	if isUpgrade(r) {
		w = &hijackTracker{ResponseWriter: w, g: g}
	}
	g.proxy.ServeHTTP(w, r)
}

func isUpgrade(r *http.Request) bool {
	for _, v := range r.Header.Values("Connection") {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), "upgrade") {
				return true
			}
		}
	}
	return false
}

// hijackTracker records the connection a WebSocket upgrade takes over,
// so end can close it: http.Server.Close doesn't close hijacked ones.
type hijackTracker struct {
	http.ResponseWriter
	g *Gate
}

func (h *hijackTracker) Unwrap() http.ResponseWriter { return h.ResponseWriter }

func (h *hijackTracker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, brw, err := http.NewResponseController(h.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	tc := &trackedConn{Conn: c, g: h.g}
	h.g.mu.Lock()
	ended := h.g.ended
	if !ended {
		h.g.hijacked[tc] = struct{}{}
	}
	h.g.mu.Unlock()
	if ended {
		c.Close()
		return nil, nil, errors.New("share ended")
	}
	return tc, brw, nil
}

// trackedConn forgets itself when closed, so a long share doesn't keep
// every WebSocket it ever carried.
type trackedConn struct {
	net.Conn
	g    *Gate
	once sync.Once
}

// CloseWrite keeps a half-close working through the wrapper.
func (c *trackedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return c.Conn.Close()
}

func (c *trackedConn) Close() error {
	c.once.Do(func() {
		c.g.mu.Lock()
		delete(c.g.hijacked, c)
		c.g.mu.Unlock()
	})
	return c.Conn.Close()
}

// hopHeaders are removed from every forwarded request on top of what
// ReverseProxy drops itself: anything a client could use to make the app
// believe another host, address, scheme or URL.
var dropRequestHeaders = []string{"Forwarded", "X-Real-Ip", "X-Original-Url", "X-Rewrite-Url",
	"X-Client-Ip", "True-Client-Ip", "Cdn-Loop", "Accept-Encoding"}

// rewriteRequest builds the upstream request. The upstream address and
// Host come from Options only.
func (g *Gate) rewriteRequest(pr *httputil.ProxyRequest) {
	out := pr.Out
	scheme := "http"
	if g.opts.Secure {
		scheme = "https"
	}
	out.URL.Scheme = scheme
	out.URL.Host = g.opts.Upstream
	out.URL.User = nil
	out.Host = g.opts.SiteHost
	// Exactly as received: ReverseProxy would otherwise drop the parts
	// of a query Go doesn't parse (";", a stray "%"). The gate decides
	// nothing from the query.
	out.URL.RawQuery = pr.In.URL.RawQuery
	if p, ok := pr.In.Context().Value(forcedPathKey{}).(string); ok {
		// The matched string, byte for byte (RawPath too, or Go
		// re-encodes characters such as "(" and "'"; a webhook signed
		// over its URL would then fail).
		out.URL.Path, out.URL.RawPath = p, p
	}
	for k := range out.Header {
		lk := strings.ReplaceAll(strings.ToLower(k), "_", "-")
		if strings.HasPrefix(lk, "x-forwarded-") || strings.HasPrefix(lk, "cf-") ||
			lk == "x-real-ip" || lk == "x-original-url" || lk == "x-rewrite-url" {
			delete(out.Header, k)
		}
	}
	for _, k := range dropRequestHeaders {
		out.Header.Del(k)
	}
	stripGateCookie(out.Header)
	if pub := g.publicOriginStr(); pub != "" {
		for _, k := range []string{"Origin", "Referer"} {
			if v := out.Header.Get(k); v != "" {
				out.Header.Set(k, toSiteOrigin(v, pub, g.siteOrigin))
			}
		}
	}
	// How an app learns the visitor: Caddy replaces X-Forwarded-For
	// from an untrusted peer, but passes this one on. Any local program
	// can send it too, so it is a hint for logs and rate limits, not
	// proof of identity.
	if ip, ok := tunnelClientIP(pr.In); ok {
		out.Header.Set("Cf-Connecting-Ip", ip)
	}
	out.Header.Set("X-Forwarded-For", g.clientIP(pr.In))
	out.Header.Set("X-Forwarded-Host", g.opts.SiteHost)
	out.Header.Set("X-Forwarded-Proto", scheme)
}

// toSiteOrigin maps a URL on the public origin back to the site's, so
// the app's own Origin/Referer checks (CSRF, WebSocket origins) see
// itself. Anything else passes unchanged.
func toSiteOrigin(v, public, site string) string {
	if v == public {
		return site
	}
	if rest, ok := strings.CutPrefix(v, public); ok && strings.HasPrefix(rest, "/") {
		return site + rest
	}
	return v
}

// stripGateCookie removes the gate's cookie and keeps the others as sent.
func stripGateCookie(h http.Header) {
	vals := h.Values("Cookie")
	if len(vals) == 0 {
		return
	}
	var keep []string
	for _, v := range vals {
		for _, part := range strings.Split(v, ";") {
			name, _, _ := strings.Cut(strings.TrimSpace(part), "=")
			if strings.TrimSpace(part) == "" || strings.TrimSpace(name) == cookieName {
				continue
			}
			keep = append(keep, strings.TrimSpace(part))
		}
	}
	h.Del("Cookie")
	if len(keep) > 0 {
		h.Set("Cookie", strings.Join(keep, "; "))
	}
}

// rewriteHeaders carry URLs of the site.
var rewriteHeaders = []string{"Location", "Content-Location", "Link", "Refresh",
	"Content-Security-Policy", "Content-Security-Policy-Report-Only",
	"Access-Control-Allow-Origin", "X-Inertia-Location"}

// modifyResponse rewrites the site's origin in headers and text bodies
// and keeps Cloudflare from caching anything behind the password.
func (g *Gate) modifyResponse(res *http.Response) error {
	h := res.Header
	h.Del("Alt-Svc") // about Caddy's own listener, not the public one
	h.Set("Cache-Control", privateCacheControl(h.Get("Cache-Control")))
	h.Set("Cloudflare-CDN-Cache-Control", "no-store")
	if sc := h.Values("Set-Cookie"); len(sc) > 0 {
		h.Del("Set-Cookie")
		for _, c := range sc {
			name, _, _ := strings.Cut(c, "=")
			if strings.TrimSpace(name) == cookieName {
				continue // the site can't replace or clear the gate's cookie
			}
			h.Add("Set-Cookie", dropCookieDomain(c))
		}
	}
	if csd := h.Values("Clear-Site-Data"); len(csd) > 0 {
		h.Del("Clear-Site-Data")
		if v := keepGateCookie(csd); v != "" {
			h.Set("Clear-Site-Data", v)
		}
	}
	pub := g.publicHost()
	if pub == "" {
		return nil
	}
	rw := newRewriter(g.opts.SiteHost, pub)
	for _, k := range rewriteHeaders {
		if vs := h.Values(k); len(vs) > 0 {
			h.Del(k)
			for _, v := range vs {
				v = rw.str(v)
				if strings.HasPrefix(k, "Content-Security-Policy") {
					v = rewriteCSP(v, g.opts.SiteHost, pub)
				}
				h.Add(k, v)
			}
		}
	}
	if res.StatusCode == http.StatusNotModified {
		weakenETag(h)
		return nil
	}
	if res.StatusCode == http.StatusSwitchingProtocols || res.StatusCode == http.StatusPartialContent ||
		res.StatusCode == http.StatusNoContent || !rewritableType(h.Get("Content-Type")) {
		return nil
	}
	// A download (a CSV export) is the site's data, passed as it is.
	if cd := strings.ToLower(strings.TrimSpace(h.Get("Content-Disposition"))); strings.HasPrefix(cd, "attachment") {
		return nil
	}
	enc := strings.ToLower(strings.TrimSpace(h.Get("Content-Encoding")))
	if enc != "" && enc != "identity" && enc != "gzip" {
		return nil
	}
	if enc == "gzip" && !peekGzip(res) {
		return nil // empty, or not gzip at all: pass it on unchanged
	}
	if res.Request != nil && res.Request.Method == http.MethodHead {
		// The rewritten length isn't known without the body.
		h.Del("Content-Length")
		res.ContentLength = -1
		weakenETag(h)
		return nil
	}
	return streamBody(res, rw, enc == "gzip")
}

// privateCacheControl makes a response cacheable by the browser only.
func privateCacheControl(cc string) string {
	var parts []string
	private := false
	for _, p := range strings.Split(cc, ",") {
		p = strings.TrimSpace(p)
		name, _, _ := strings.Cut(strings.ToLower(p), "=")
		switch name {
		case "", "public", "s-maxage", "proxy-revalidate":
			continue
		case "private", "no-store":
			private = true
		}
		parts = append(parts, p)
	}
	if !private {
		parts = append([]string{"private"}, parts...)
	}
	return strings.Join(parts, ", ")
}

// dropCookieDomain removes the Domain attribute: the browser would
// refuse "Domain=shop.test" on the public host, and a host-only cookie
// is what the site meant.
func dropCookieDomain(c string) string {
	parts := strings.Split(c, ";")
	out := parts[:1]
	for _, p := range parts[1:] {
		name, _, _ := strings.Cut(strings.TrimSpace(p), "=")
		if strings.EqualFold(strings.TrimSpace(name), "domain") {
			continue
		}
		out = append(out, p)
	}
	return strings.Join(out, ";")
}

// keepGateCookie drops "cookies" from Clear-Site-Data (a site's logout
// would otherwise log the visitor out of the share too) and spells "*"
// out without it. The site's own cookies are normally expired by its
// Set-Cookie headers as well.
func keepGateCookie(vals []string) string {
	var out []string
	for _, v := range vals {
		for _, d := range strings.Split(v, ",") {
			d = strings.TrimSpace(d)
			switch strings.Trim(d, `"`) {
			case "cookies", "":
			case "*":
				out = append(out, `"cache"`, `"storage"`, `"executionContexts"`)
			default:
				out = append(out, d)
			}
		}
	}
	return strings.Join(out, ", ")
}

func weakenETag(h http.Header) {
	if et := h.Get("ETag"); et != "" && !strings.HasPrefix(et, "W/") {
		h.Set("ETag", "W/"+et)
	}
}

func writePlain(w http.ResponseWriter, code int, msg string) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Cloudflare-CDN-Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	fmt.Fprintln(w, msg)
}
