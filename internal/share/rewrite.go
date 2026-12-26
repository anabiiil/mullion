package share

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// rewriter turns the site's own absolute URLs (https://shop.test/…, as
// the app prints them) into the public ones. Only an origin counts: the
// host must follow a scheme ("https://", "http://", "wss://", "ws://", in
// plain, JSON-escaped "\/\/" or URL-encoded "%3A%2F%2F" form) or a
// protocol-relative "//", and must not continue as a longer host name
// (shop.test.evil.com, shop.testing) or name another port (a Vite dev
// server on :5173). http becomes https: the public side is https only.
type rewriter struct {
	host []byte // the site's host, "shop.test"
	to   string // the public host, "" = rewrite nothing
}

func newRewriter(siteHost, publicHost string) rewriter {
	return rewriter{host: []byte(strings.ToLower(siteHost)), to: publicHost}
}

// prefixes are tried longest first; each maps to its public spelling.
var prefixes = []struct{ from, to string }{
	{`https:\/\/`, `https:\/\/`},
	{`http:\/\/`, `https:\/\/`},
	{`wss:\/\/`, `wss:\/\/`},
	{`ws:\/\/`, `wss:\/\/`},
	{`https%3a%2f%2f`, `https%3A%2F%2F`},
	{`http%3a%2f%2f`, `https%3A%2F%2F`},
	{`https://`, `https://`},
	{`http://`, `https://`},
	{`wss://`, `wss://`},
	{`ws://`, `wss://`},
	{`\/\/`, `\/\/`},
	{`//`, `//`},
}

// bytes returns b with every site origin replaced (b itself when there is
// nothing to replace).
func (rw rewriter) bytes(b []byte) []byte {
	if rw.to == "" || len(rw.host) == 0 {
		return b
	}
	var out []byte
	last, pos := 0, 0
	for {
		i := bytes.Index(b[pos:], rw.host)
		if i < 0 {
			break
		}
		i += pos
		end, ok := hostEnd(b, i+len(rw.host))
		pos = i + len(rw.host)
		if !ok {
			continue
		}
		from, to := "", ""
		for _, p := range prefixes {
			if i >= len(p.from) && strings.EqualFold(string(b[i-len(p.from):i]), p.from) {
				from, to = p.from, p.to
				break
			}
		}
		if from == "" {
			continue
		}
		if out == nil {
			out = make([]byte, 0, len(b)+len(b)/8)
		}
		out = append(out, b[last:i-len(from)]...)
		out = append(out, to...)
		out = append(out, rw.to...)
		last, pos = end, end
	}
	if out == nil {
		return b
	}
	return append(out, b[last:]...)
}

// str is bytes for a header value.
func (rw rewriter) str(s string) string { return string(rw.bytes([]byte(s))) }

// hostEnd checks what follows the host at j: the end, or a byte that
// can't continue a host name. A default port (":443", ":80") is dropped
// along with the host; any other port, or a longer name, is not ours.
func hostEnd(b []byte, j int) (int, bool) {
	if j == len(b) {
		return j, true
	}
	switch c := b[j]; {
	case isHostByte(c):
		return 0, false
	case c == '.':
		// "shop.test." ending a sentence is ours; "shop.test.evil" isn't.
		if j+1 < len(b) && isHostByte(b[j+1]) {
			return 0, false
		}
		return j, true
	case c == ':':
		for _, port := range []string{":443", ":80"} {
			k := j + len(port)
			if bytes.HasPrefix(b[j:], []byte(port)) && (k == len(b) || !isDigit(b[k])) {
				return k, true
			}
		}
		if j+1 < len(b) && isDigit(b[j+1]) {
			return 0, false
		}
		return j, true
	}
	return j, true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHostByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || isDigit(c) || c == '-' || c == '_'
}

// rewritableType reports whether a response of this Content-Type is text
// the site's URLs may appear in. Server-Sent Events are a stream, never
// buffered.
func rewritableType(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	switch {
	case mt == "text/event-stream":
		return false
	case strings.HasPrefix(mt, "text/"):
		return true
	case strings.HasSuffix(mt, "+json"), strings.HasSuffix(mt, "+xml"):
		return true
	}
	switch mt {
	case "application/json", "application/javascript", "application/x-javascript",
		"application/ecmascript", "application/xml":
		return true
	}
	return false
}

// rewriteBody buffers a text body of up to maxRewrite bytes and rewrites
// it, fixing Content-Length and weakening the ETag. A gzip body (from an
// upstream that compresses whatever it is asked) is unpacked and sent
// plain. A larger body, or one that doesn't unpack, streams through
// untouched.
func (g *Gate) rewriteBody(res *http.Response, rw rewriter, gz bool) error {
	if res.ContentLength > g.maxRewrite {
		return nil
	}
	orig := res.Body
	raw, err := io.ReadAll(io.LimitReader(orig, g.maxRewrite+1))
	if err != nil {
		orig.Close()
		return err
	}
	if int64(len(raw)) > g.maxRewrite {
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(raw), orig), orig}
		return nil
	}
	orig.Close()
	plain := raw
	if gz {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err == nil {
			plain, err = io.ReadAll(io.LimitReader(zr, g.maxRewrite+1))
		}
		if err != nil || int64(len(plain)) > g.maxRewrite {
			res.Body = io.NopCloser(bytes.NewReader(raw))
			return nil
		}
	}
	out := rw.bytes(plain)
	h := res.Header
	if gz || !bytes.Equal(out, raw) {
		h.Del("Content-Encoding")
		h.Del("Accept-Ranges")
		h.Del("Content-Md5")
		h.Del("Digest")
		h.Del("Repr-Digest")
		h.Del("Content-Digest")
		weakenETag(h)
	}
	res.Body = io.NopCloser(bytes.NewReader(out))
	res.ContentLength = int64(len(out))
	h.Set("Content-Length", strconv.Itoa(len(out)))
	res.TransferEncoding = nil
	return nil
}
