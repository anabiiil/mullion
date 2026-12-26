package share

import (
	"fmt"
	"path"
	"strings"
)

// openPath is one entry of Options.Open: an exact path, or (prefix) every
// path below "<path>/".
type openPath struct {
	path   string
	prefix bool
}

type openPaths []openPath

// parseOpenPaths validates the paths that skip the password (webhooks).
// Only plain, already clean absolute paths are accepted: no "..", "//",
// ".", backslash, percent-encoding, query, fragment, space or control
// character (one trailing slash is allowed and matched exactly), and
// "/*" (everything) is refused, as is anything under the
// gate's own reserved prefix.
func parseOpenPaths(list []string) (openPaths, error) {
	var out openPaths
	for _, raw := range list {
		p := strings.TrimSpace(raw)
		o := openPath{path: p}
		if rest, ok := strings.CutSuffix(p, "/*"); ok {
			o = openPath{path: rest, prefix: true}
		}
		if o.path == "" || o.path == "/" {
			return nil, fmt.Errorf("open path %q would open the whole site; name exact paths or /prefix/*", raw)
		}
		if !plainPath(o.path) || !cleanPath(o.path) || o.prefix && strings.HasSuffix(o.path, "/") {
			return nil, fmt.Errorf("open path %q is not a plain path: use an exact path such as /stripe/webhook, or /prefix/*", raw)
		}
		if o.path == reservedPrefix || strings.HasPrefix(o.path, reservedPrefix+"/") {
			return nil, fmt.Errorf("open path %q is reserved by Mullion", raw)
		}
		out = append(out, o)
	}
	return out, nil
}

// cleanPath reports whether p is already clean, allowing one trailing
// slash (some webhooks end in one: /wc-api/stripe/), which is then part
// of the path and matched exactly.
func cleanPath(p string) bool {
	core := strings.TrimSuffix(p, "/")
	return core != "" && path.Clean(core) == core
}

// plainPath reports whether p is an absolute path of safe characters
// only. '*' is refused too: a wildcard is only allowed as the "/*" suffix
// parseOpenPaths strips.
func plainPath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.Contains(p, "//") || strings.Contains(p, "..") {
		return false
	}
	for _, c := range []byte(p) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("/-._~!$&'()+,;=:@", c) >= 0:
		default:
			return false // %, \, ?, #, *, space, control and non-ASCII bytes
		}
	}
	return true
}

// match reports the path to forward when the raw request target (the
// RequestURI exactly as received) is open, or "" when it is not. The
// raw form decides: a target whose path contains "..", "//", a "."
// segment, a backslash or any percent-encoding (%2f, %2e, %5c, and
// double-encoded forms) never counts as open, so no decoding by Caddy or
// the app can turn an open path into another one. The caller forwards
// the returned path, which is the exact string that matched.
func (o openPaths) match(requestURI string) string {
	if len(o) == 0 {
		return ""
	}
	p, _, _ := strings.Cut(requestURI, "?")
	if !plainPath(p) || !cleanPath(p) {
		return ""
	}
	for _, e := range o {
		if p == e.path && !e.prefix {
			return p
		}
		if e.prefix && strings.HasPrefix(p, e.path+"/") && len(p) > len(e.path)+1 {
			return p
		}
	}
	return ""
}
