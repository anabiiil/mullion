package share

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestRewriteOrigins(t *testing.T) {
	rw := newRewriter("shop.test", "abc-def.trycloudflare.com")
	cases := []struct{ in, want string }{
		{`<a href="https://shop.test/cart">`, `<a href="https://abc-def.trycloudflare.com/cart">`},
		{`<a href="http://shop.test/cart">`, `<a href="https://abc-def.trycloudflare.com/cart">`},
		{`HTTP://shop.test/`, `https://abc-def.trycloudflare.com/`},
		{`{"url":"https:\/\/shop.test\/api"}`, `{"url":"https:\/\/abc-def.trycloudflare.com\/api"}`},
		{`{"url":"http:\/\/shop.test\/api"}`, `{"url":"https:\/\/abc-def.trycloudflare.com\/api"}`},
		{`wss://shop.test/app`, `wss://abc-def.trycloudflare.com/app`},
		{`ws://shop.test/app`, `wss://abc-def.trycloudflare.com/app`},
		{`src="//shop.test/a.js"`, `src="//abc-def.trycloudflare.com/a.js"`},
		{`?next=https%3A%2F%2Fshop.test%2Fx`, `?next=https%3A%2F%2Fabc-def.trycloudflare.com%2Fx`},
		{`?next=http%3a%2f%2fshop.test%2fx`, `?next=https%3A%2F%2Fabc-def.trycloudflare.com%2fx`},
		{`https://shop.test`, `https://abc-def.trycloudflare.com`},
		{`see https://shop.test.`, `see https://abc-def.trycloudflare.com.`},
		{`https://shop.test:443/x`, `https://abc-def.trycloudflare.com/x`},
		{`http://shop.test:80/x`, `https://abc-def.trycloudflare.com/x`},
		{`url(https://shop.test/a.png) url('http://shop.test/b.png')`, `url(https://abc-def.trycloudflare.com/a.png) url('https://abc-def.trycloudflare.com/b.png')`},
		// Left alone: other hosts that merely start with the site's name,
		// other ports (a Vite server), and the bare name.
		{`https://shop.test.evil.com/`, `https://shop.test.evil.com/`},
		{`https://shop.testing/`, `https://shop.testing/`},
		{`https://shop.test-x/`, `https://shop.test-x/`},
		{`https://shop.test_x/`, `https://shop.test_x/`},
		{`http://shop.test:5173/@vite`, `http://shop.test:5173/@vite`},
		{`https://myshop.test/`, `https://myshop.test/`},
		{`"domain":"shop.test"`, `"domain":"shop.test"`},
		{`https://sub.shop.test/`, `https://sub.shop.test/`},
		{`https://Shop.Test/x`, `https://abc-def.trycloudflare.com/x`},
		{`HTTPS://SHOP.TEST/x`, `https://abc-def.trycloudflare.com/x`},
		{`https%3A%2F%2Fshop.test%3A5173%2F`, `https%3A%2F%2Fshop.test%3A5173%2F`},
		{`https%3A%2F%2Fshop.test%3a443%2F`, `https%3A%2F%2Fabc-def.trycloudflare.com%2F`},
		{`a https://shop.test`, `a https://abc-def.trycloudflare.com`},
	}
	for _, c := range cases {
		if got := string(rw.bytes([]byte(c.in))); got != c.want {
			t.Errorf("rewrite(%s)\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestRewriteNoTargetIsIdentity(t *testing.T) {
	rw := newRewriter("shop.test", "")
	in := []byte("https://shop.test/")
	if got := rw.bytes(in); string(got) != string(in) {
		t.Fatalf("got %s", got)
	}
}

func TestRewritableType(t *testing.T) {
	yes := []string{"text/html; charset=utf-8", "text/css", "text/javascript", "application/javascript",
		"application/json", "application/ld+json", "application/vnd.api+json", "application/xml",
		"text/xml", "image/svg+xml", "application/manifest+json", "text/plain", "TEXT/HTML"}
	no := []string{"", "image/png", "application/octet-stream", "text/event-stream", "video/mp4",
		"application/pdf", "font/woff2", "application/zip"}
	for _, ct := range yes {
		if !rewritableType(ct) {
			t.Errorf("%q should be rewritable", ct)
		}
	}
	for _, ct := range no {
		if rewritableType(ct) {
			t.Errorf("%q should not be rewritable", ct)
		}
	}
}

// chunked feeds s to the streaming rewriter in pieces of n bytes.
func chunked(rw rewriter, s string, n int) string {
	r := newRewriteReader(io.NopCloser(iotest.OneByteReader(strings.NewReader(s))), rw)
	if n > 1 {
		r = newRewriteReader(io.NopCloser(&pieces{s: s, n: n}), rw)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return "ERR " + err.Error()
	}
	return string(out)
}

type pieces struct {
	s string
	n int
}

func (p *pieces) Read(b []byte) (int, error) {
	if p.s == "" {
		return 0, io.EOF
	}
	k := min(p.n, len(p.s), len(b))
	copy(b, p.s[:k])
	p.s = p.s[k:]
	return k, nil
}

func TestStreamingRewriteMatchesWholeAtEverySplit(t *testing.T) {
	rw := newRewriter("shop.test", "abc-def.trycloudflare.com")
	var all []string
	for _, in := range []string{
		`<a href="https://shop.test/cart">`, `{"u":"https:\/\/shop.test\/api"}`, `x//shop.test/a`,
		`?n=https%3A%2F%2Fshop.test%3a443%2F`, `https://shop.test.evil.com/ https://shop.test:443/ http://shop.test:5173/`,
		`https://shop.test`, `ws://shop.test.`, `https://Shop.Test:80`, strings.Repeat("https://shop.test/", 50),
		`https:/` + `/shop.tes`, `https://shop.te` + `st/`,
	} {
		all = append(all, in)
	}
	for _, in := range all {
		want := string(rw.bytes([]byte(in)))
		for n := 1; n <= len(in)+1; n++ {
			if got := chunked(rw, in, n); got != want {
				t.Fatalf("%q in pieces of %d:\n got %s\nwant %s", in, n, got, want)
			}
		}
	}
}

func TestStreamingRewriteHoldsBackOnlyAPossibleMatch(t *testing.T) {
	rw := newRewriter("shop.test", "pub.trycloudflare.com")
	for _, c := range []struct{ in, emit string }{
		{"first chunk", "first chunk"},
		{"see https://sho", "see "},
		{"see https:", "see "},
		{"a /", "a "},
		{"<p>done</p>\n", "<p>done</p>\n"},
		{"x https://shop.test", "x "}, // a port or longer name may follow
		{"x https://shop.test/a", "x https://pub.trycloudflare.com/a"},
	} {
		out, k := rw.process([]byte(c.in), false)
		if string(out) != c.emit {
			t.Errorf("%q: emitted %q, want %q (kept %q)", c.in, out, c.emit, c.in[k:])
		}
	}
}

func TestStreamingRewriteHasNoSizeCap(t *testing.T) {
	rw := newRewriter("shop.test", "pub.trycloudflare.com")
	in := strings.Repeat("x", 12<<20) + "https://shop.test/end"
	out, _ := io.ReadAll(newRewriteReader(io.NopCloser(strings.NewReader(in)), rw))
	if !bytes.HasSuffix(out, []byte("https://pub.trycloudflare.com/end")) || len(out) != len(in)+len("pub.trycloudflare.com")-len("shop.test") {
		t.Fatalf("12 MB body: %d bytes, tail %q", len(out), out[len(out)-40:])
	}
}

func TestCSPBareHosts(t *testing.T) {
	got := rewriteCSP("default-src 'self'; connect-src shop.test SHOP.test:443 wss://shop.test shop.test.evil.com; img-src *.shop.test", "shop.test", "pub.trycloudflare.com")
	want := "default-src 'self'; connect-src pub.trycloudflare.com pub.trycloudflare.com wss://shop.test shop.test.evil.com; img-src *.shop.test"
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}
