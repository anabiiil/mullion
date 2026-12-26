package share

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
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

// bytes returns b with every site origin replaced.
func (rw rewriter) bytes(b []byte) []byte {
	if rw.to == "" || len(rw.host) == 0 {
		return b
	}
	out, _ := rw.process(b, true)
	return out
}

// str is bytes for a header value.
func (rw rewriter) str(s string) string { return string(rw.bytes([]byte(s))) }

// process rewrites what it can of buf, a window of a stream. It returns
// the output and how many bytes of buf it consumed; the rest (a possible
// match that more bytes could complete or rule out) must be passed again
// with what follows. At eof everything is consumed. Only a suffix that
// could still start a match is held back, so text that can't contain one
// passes straight through.
func (rw rewriter) process(buf []byte, eof bool) ([]byte, int) {
	if rw.to == "" || len(rw.host) == 0 {
		return buf, len(buf)
	}
	lower := asciiLower(buf)
	hold := len(buf)
	if !eof {
		hold = rw.holdFrom(lower)
	}
	var out []byte
	last, pos := 0, 0
	for {
		i := bytes.Index(lower[pos:], rw.host)
		if i < 0 {
			break
		}
		i += pos
		pos = i + len(rw.host)
		from, to := "", ""
		for _, p := range prefixes {
			if i >= len(p.from) && string(lower[i-len(p.from):i]) == p.from {
				from, to = p.from, p.to
				break
			}
		}
		if from == "" || i-len(from) < last {
			continue
		}
		end, ok, more := hostEnd(lower, i+len(rw.host), eof)
		if more || i-len(from) >= hold {
			break // held back for the next round
		}
		if !ok {
			continue
		}
		if out == nil {
			out = make([]byte, 0, len(buf)+64)
		}
		out = append(out, buf[last:i-len(from)]...)
		out = append(out, to...)
		out = append(out, rw.to...)
		last, pos = end, end
	}
	upTo := max(hold, last)
	if out == nil && last == 0 {
		return buf[:upTo], upTo
	}
	return append(out, buf[last:upTo]...), upTo
}

// holdFrom is where the first possible but undecided match in the tail
// of lower starts (len(lower) when there is none): a proper prefix of
// "<scheme prefix><host>", or a whole one whose end needs more bytes.
func (rw rewriter) holdFrom(lower []byte) int {
	window := maxPrefix + len(rw.host) + 8
	for q := max(0, len(lower)-window); q < len(lower); q++ {
		s := lower[q:]
		for _, p := range prefixes {
			pat := p.from + string(rw.host)
			if len(s) < len(pat) {
				if pat[:len(s)] == string(s) {
					return q
				}
			} else if string(s[:len(pat)]) == pat {
				if _, _, more := hostEnd(lower, q+len(pat), false); more {
					return q
				}
			}
		}
	}
	return len(lower)
}

var maxPrefix = func() int {
	n := 0
	for _, p := range prefixes {
		n = max(n, len(p.from))
	}
	return n
}()

func asciiLower(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return out
}

// hostEnd checks what follows the host at j (in a lowercased buffer): the
// end, or a byte that can't continue a host name. A default port (":443",
// ":80", or URL-encoded "%3a443") is dropped along with the host; any
// other port, or a longer name, is not ours. more reports that the bytes
// after j don't decide it yet (only when not at eof).
func hostEnd(b []byte, j int, eof bool) (end int, ok, more bool) {
	if j == len(b) {
		return j, eof, !eof
	}
	switch c := b[j]; {
	case isHostByte(c):
		return 0, false, false
	case c == '.':
		// "shop.test." ending a sentence is ours; "shop.test.evil" isn't.
		if j+1 == len(b) {
			return j, eof, !eof
		}
		return j, !isHostByte(b[j+1]), false
	case c == ':':
		return portEnd(b, j, j+1, eof)
	case c == '%':
		const enc = "%3a"
		if n := len(b) - j; n < len(enc) && string(b[j:]) == enc[:n] {
			return j, eof, !eof
		}
		if bytes.HasPrefix(b[j:], []byte(enc)) {
			return portEnd(b, j, j+len(enc), eof)
		}
	}
	return j, true, false
}

// portEnd reads the digits of a port starting at k (its separator at j).
func portEnd(b []byte, j, k int, eof bool) (int, bool, bool) {
	d := k
	for d < len(b) && isDigit(b[d]) {
		d++
	}
	if d == len(b) && !eof {
		return 0, false, true
	}
	switch string(b[k:d]) {
	case "":
		return j, true, false
	case "443", "80":
		return d, true, false
	}
	return 0, false, false
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHostByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || isDigit(c) || c == '-' || c == '_'
}

// rewriteReader streams a body through the rewriter: memory stays at one
// read plus a held-back possible match, whatever the body's size, and
// each read is passed on as soon as it is rewritten.
type rewriteReader struct {
	src   io.Reader
	close func() error
	rw    rewriter
	buf   []byte
	out   []byte
	chunk []byte
	eof   bool
	err   error
}

func newRewriteReader(body io.ReadCloser, rw rewriter) *rewriteReader {
	return &rewriteReader{src: body, close: body.Close, rw: rw, chunk: make([]byte, 32<<10)}
}

func (r *rewriteReader) Read(p []byte) (int, error) {
	for len(r.out) == 0 {
		if r.eof {
			return 0, r.err
		}
		n, err := r.src.Read(r.chunk)
		r.buf = append(r.buf, r.chunk[:n]...)
		if err != nil {
			r.eof, r.err = true, err
		}
		out, k := r.rw.process(r.buf, r.eof)
		r.out = append(r.out[:0], out...)
		r.buf = append(r.buf[:0], r.buf[k:]...)
	}
	n := copy(p, r.out)
	r.out = r.out[n:]
	return n, nil
}

func (r *rewriteReader) Close() error { return r.close() }

// rewriteCSP maps bare host sources ("connect-src shop.test") in a
// Content-Security-Policy to the public host; scheme sources were
// already rewritten as URLs.
func rewriteCSP(csp, siteHost, public string) string {
	directives := strings.Split(csp, ";")
	for i, d := range directives {
		f := strings.Fields(d)
		changed := false
		for k, tok := range f {
			t := strings.ToLower(tok)
			if t == siteHost || t == siteHost+":443" || t == siteHost+":80" {
				f[k], changed = public, true
			}
		}
		if changed {
			lead := ""
			if i > 0 {
				lead = " "
			}
			directives[i] = lead + strings.Join(f, " ")
		}
	}
	return strings.Join(directives, ";")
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

// streamBody rewrites a text body as it streams (see rewriteReader). A
// gzip body, from an upstream that compresses whatever it is asked, is
// unpacked on the way. The length is unknown, so it goes out chunked.
func streamBody(res *http.Response, rw rewriter, gz bool) error {
	body := res.Body
	if gz {
		zr, err := gzip.NewReader(body)
		if err != nil {
			body.Close()
			return err
		}
		orig := body
		body = struct {
			io.Reader
			io.Closer
		}{zr, closerFunc(func() error { zr.Close(); return orig.Close() })}
	}
	res.Body = newRewriteReader(body, rw)
	res.ContentLength = -1
	h := res.Header
	for _, k := range []string{"Content-Length", "Content-Encoding", "Accept-Ranges", "Content-Md5", "Digest", "Repr-Digest", "Content-Digest"} {
		h.Del(k)
	}
	weakenETag(h)
	return nil
}

// peekGzip reports whether res's body starts with a gzip header, keeping
// the peeked bytes in the body either way.
func peekGzip(res *http.Response) bool {
	br := bufio.NewReader(res.Body)
	magic, _ := br.Peek(2)
	res.Body = struct {
		io.Reader
		io.Closer
	}{br, res.Body}
	return len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }
