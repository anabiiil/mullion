package share

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// cookieName is the gate's session cookie. The __Host- prefix makes the
// browser insist on Secure, Path=/ and no Domain, so a sibling
// *.trycloudflare.com site can't plant or overwrite it.
const cookieName = "__Host-mullion-share"

const cookieContext = "mullion-share-v1"

// newCookieValue is a random nonce plus its HMAC under the share's key
// (random per share, so a cookie is worth nothing to any other share,
// and nothing at all once the share ends). It carries no expiry: the
// share's own end is checked on every request, and Extend keeps people
// logged in.
func (g *Gate) newCookieValue() string {
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(append(nonce, g.mac(nonce)...))
}

func (g *Gate) mac(nonce []byte) []byte {
	m := hmac.New(sha256.New, g.key)
	m.Write([]byte(cookieContext + "\x00" + g.opts.Site + "\x00"))
	m.Write(nonce)
	return m.Sum(nil)
}

// authorized reports whether r carries a valid gate cookie.
func (g *Gate) authorized(r *http.Request) bool {
	for _, c := range r.Cookies() {
		if c.Name != cookieName {
			continue
		}
		b, err := base64.RawURLEncoding.DecodeString(c.Value)
		if err != nil || len(b) != 16+sha256.Size {
			continue
		}
		if hmac.Equal(b[16:], g.mac(b[:16])) {
			return true
		}
	}
	return false
}

// checkPassword compares hashes in constant time, so neither the
// content nor the length of the password leaks through timing.
func (g *Gate) checkPassword(pw string) bool {
	sum := sha256.Sum256([]byte(pw))
	return subtle.ConstantTimeCompare(sum[:], g.pwSum[:]) == 1
}

// clientIP is the visitor's address: Cf-Connecting-Ip (set by
// Cloudflare's edge, which overwrites any value a client sends) when the
// request came from the local tunnel and the header is one valid
// address; otherwise the peer address. The gate listens on loopback
// only, so a loopback peer is cloudflared or another local program,
// which could reach Caddy directly anyway.
func (g *Gate) clientIP(r *http.Request) string {
	if ip, ok := tunnelClientIP(r); ok {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(host)
	if peer == nil {
		return "127.0.0.1"
	}
	return peer.String()
}

// tunnelClientIP is the visitor's address from Cf-Connecting-Ip, when the
// request came from a loopback peer (the tunnel) and the header is
// exactly one valid address under its proper name. Repeated, listed,
// unparseable or oddly spelled (CF_Connecting_IP) values count as none,
// so a direct local client isn't credited with a made-up address.
func tunnelClientIP(r *http.Request) (string, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if peer := net.ParseIP(host); peer == nil || !peer.IsLoopback() {
		return "", false
	}
	for k := range r.Header {
		if k != "Cf-Connecting-Ip" && strings.EqualFold(strings.ReplaceAll(k, "_", "-"), "cf-connecting-ip") {
			return "", false
		}
	}
	vs := r.Header.Values("Cf-Connecting-Ip")
	if len(vs) != 1 {
		return "", false
	}
	ip := net.ParseIP(strings.TrimSpace(vs[0]))
	if ip == nil {
		return "", false
	}
	return ip.String(), true
}

// clientKey is the lock-out bucket: the address, or its /64 for IPv6
// (one subscriber usually holds a whole /64).
func (g *Gate) clientKey(r *http.Request) string {
	ip := net.ParseIP(g.clientIP(r))
	if ip == nil {
		return "unknown"
	}
	if ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return ip.String()
}

// handleLogin serves the form (GET, HEAD) and checks a password (POST).
// No other method is answered, and no body is read except a POST's,
// capped before anything parses it.
func (g *Gate) handleLogin(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		g.loginForm(w, r, http.StatusOK, "")
		return
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writePlain(w, http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	pub := g.publicOriginStr()
	if pub == "" {
		writePlain(w, http.StatusServiceUnavailable, "The share is starting. Try again in a moment.")
		return
	}
	if !sameOrigin(r, pub) {
		writePlain(w, http.StatusForbidden, "This form can only be sent from its own page.")
		return
	}
	if ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); !strings.EqualFold(strings.TrimSpace(ct), "application/x-www-form-urlencoded") {
		writePlain(w, http.StatusUnsupportedMediaType, "Bad request.")
		return
	}
	if err := r.ParseForm(); err != nil {
		writePlain(w, http.StatusBadRequest, "Bad request.")
		return
	}
	next := safeNext(r.PostForm.Get("next"))
	key := g.clientKey(r)
	now := g.now()
	release, ok := g.limit.begin(key, now)
	if !ok {
		g.loginForm(w, r, http.StatusTooManyRequests, "Too many attempts. Try again later.")
		return
	}
	defer release()
	if !g.checkPassword(r.PostForm.Get("password")) {
		if g.failDelay > 0 {
			time.Sleep(g.failDelay)
		}
		g.loginForm(w, r, http.StatusUnauthorized, "Wrong password.")
		return
	}
	g.limit.succeed(key)
	// A lifetime rather than a session cookie: a site's service worker
	// outlives the browser session and would otherwise keep serving its
	// cached shell (login page included) to a visitor without the
	// cookie. The share's own end is enforced on every request anyway.
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    g.newCookieValue(),
		MaxAge:   int(MaxDuration.Seconds()),
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", next)
	w.WriteHeader(http.StatusSeeOther)
}

// sameOrigin refuses cross-site posts: a browser says where a form came
// from in Sec-Fetch-Site and Origin. A client that sends neither (curl)
// is no CSRF risk. "Origin: null" (an opaque origin: a sandboxed frame,
// a data: URL) is refused; the login page's Referrer-Policy is
// same-origin so that its own form never sends null.
func sameOrigin(r *http.Request, public string) bool {
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != public {
		return false
	}
	return true
}

// safeNext keeps only a local absolute path (and query) to go back to
// after logging in, never another site: no "//host", "/\host", scheme,
// backslash or control character.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, `\`) {
		return "/"
	}
	for _, c := range next {
		if c < 0x20 || c == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Path == loginPath {
		return "/"
	}
	return next
}

var loginTmpl = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>Shared from Mullion</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;font:16px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;background:#f4f4f5;color:#18181b}
form{background:#fff;padding:32px;border-radius:12px;box-shadow:0 1px 3px rgba(0,0,0,.1);width:min(320px,90vw)}
h1{font-size:18px;margin:0 0 4px}p{margin:0 0 16px;color:#52525b;font-size:14px}
input{box-sizing:border-box;width:100%;padding:10px;border:1px solid #d4d4d8;border-radius:8px;font:inherit}
button{margin-top:12px;width:100%;padding:10px;border:0;border-radius:8px;background:#18181b;color:#fff;font:inherit;cursor:pointer}
.err{color:#b91c1c}
@media (prefers-color-scheme:dark){body{background:#18181b;color:#f4f4f5}form{background:#27272a}p{color:#a1a1aa}input{background:#18181b;color:#f4f4f5;border-color:#3f3f46}button{background:#f4f4f5;color:#18181b}}
</style></head>
<body><form method="post" action="{{.Action}}">
<h1>Shared from Mullion</h1>
<p>This site is password protected.</p>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
<input type="password" name="password" placeholder="Password" autocomplete="current-password" autofocus required>
<input type="hidden" name="next" value="{{.Next}}">
<button type="submit">Open</button>
</form></body></html>
`))

// loginForm answers a request without a valid cookie. Only GET (and
// HEAD) get the form; other methods a bare status, so an API client
// isn't handed HTML.
func (g *Gate) loginForm(w http.ResponseWriter, r *http.Request, code int, msg string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.URL.Path != loginPath {
		writePlain(w, code, "This shared site needs its password.")
		return
	}
	next := r.RequestURI
	if r.URL.Path == loginPath {
		// Never r.FormValue: on a GET with a multipart body that would
		// read and spool the body.
		if r.Method == http.MethodPost {
			next = r.PostForm.Get("next")
		} else {
			next = r.URL.Query().Get("next")
		}
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Cloudflare-CDN-Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	// Not no-referrer: under it a browser posts the form with
	// "Origin: null", which sameOrigin must refuse.
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(code)
	if r.Method == http.MethodHead {
		return
	}
	_ = loginTmpl.Execute(w, struct{ Action, Next, Error string }{loginPath, safeNext(next), msg})
}

// Guessing limits: per client, maxFailures wrong passwords within
// failWindow lock that client out for lockFor; across all clients, more
// than globalMax failures in a minute stop every login until the minute
// is over (rotating addresses doesn't help; visitors who already have
// the cookie keep working). Each attempt is counted as a failure when it
// starts, before the password check and its delay, and refunded if it
// succeeds, so a burst gets no more guesses than a patient attacker. At
// most maxInflight attempts wait at once, so the delay can't pile up
// goroutines.
const (
	maxFailures = 5
	failWindow  = 15 * time.Minute
	lockFor     = 15 * time.Minute
	globalMax   = 60
	maxKeys     = 4096
	maxInflight = 16
)

type bucket struct {
	failures int
	first    time.Time
	locked   time.Time // locked until
}

type limiter struct {
	mu          sync.Mutex
	clients     map[string]*bucket
	globalStart time.Time
	globalFails int
	inflight    int
}

func newLimiter() *limiter { return &limiter{clients: map[string]*bucket{}} }

// begin admits one attempt, counting it as a failure up front, or
// refuses it while the client is locked out, the global limit is
// reached or too many attempts are waiting.
func (l *limiter) begin(key string, now time.Time) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.globalStart) >= time.Minute {
		l.globalStart, l.globalFails = now, 0
	}
	if l.globalFails >= globalMax || l.inflight >= maxInflight {
		return nil, false
	}
	b := l.bucket(key, now)
	if now.Before(b.locked) {
		return nil, false
	}
	if now.Sub(b.first) > failWindow {
		b.failures, b.first = 0, now
	}
	if b.failures >= maxFailures {
		b.locked = now.Add(lockFor)
		b.failures, b.first = 0, now
		return nil, false
	}
	b.failures++
	l.globalFails++
	if b.failures >= maxFailures {
		b.locked = now.Add(lockFor) // this was the last allowed guess
		b.failures, b.first = 0, now
	}
	l.inflight++
	return func() {
		l.mu.Lock()
		l.inflight--
		l.mu.Unlock()
	}, true
}

// bucket finds or makes key's bucket; past maxKeys clients share one.
func (l *limiter) bucket(key string, now time.Time) *bucket {
	if b := l.clients[key]; b != nil {
		return b
	}
	if len(l.clients) >= maxKeys {
		l.prune(now)
	}
	if len(l.clients) >= maxKeys {
		key = "overflow"
		if b := l.clients[key]; b != nil {
			return b
		}
	}
	b := &bucket{first: now}
	l.clients[key] = b
	return b
}

// succeed refunds the attempt begin counted and forgets the client.
func (l *limiter) succeed(key string) {
	l.mu.Lock()
	if l.globalFails > 0 {
		l.globalFails--
	}
	delete(l.clients, key)
	l.mu.Unlock()
}

// prune forgets clients that are neither locked nor recently failing.
func (l *limiter) prune(now time.Time) {
	for k, b := range l.clients {
		if now.After(b.locked) && now.Sub(b.first) > failWindow {
			delete(l.clients, k)
		}
	}
}
