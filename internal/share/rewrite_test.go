package share

import "testing"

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
