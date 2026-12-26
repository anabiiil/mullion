package share

import (
	"strings"
	"testing"
)

func TestParseOpenPathsRefusesUnsafePatterns(t *testing.T) {
	for _, bad := range []string{
		"", "*", "/*", "stripe/webhook", "/stripe/../admin", "/stripe//webhook",
		`/stripe\webhook`, "/stripe/%2e%2e", "/a/*/b", "/a*", "/stripe/webhook?x=1",
		"/stripe/webhook#x", "/stripe/./webhook", "/stripe/webhook//", "/a\x00b", "/a b", "/hooks/*/",
		loginPath, loginPath + "/*", "/__mullion_share/*",
	} {
		if _, err := parseOpenPaths([]string{bad}); err == nil {
			t.Errorf("parseOpenPaths(%q) accepted an unsafe pattern", bad)
		}
	}
	got, err := parseOpenPaths([]string{"/stripe/webhook", "/hooks/*", " /github "})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].path != "/stripe/webhook" || got[1].path != "/hooks" || !got[1].prefix || got[2].path != "/github" {
		t.Fatalf("parsed %#v", got)
	}
}

func TestOpenPathMatching(t *testing.T) {
	open, err := parseOpenPaths([]string{"/stripe/webhook", "/hooks/*", "/wc/stripe/"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		raw  string
		want string // forwarded path, "" = not open
	}{
		{"/stripe/webhook", "/stripe/webhook"},
		{"/stripe/webhook?id=1", "/stripe/webhook"},
		{"/hooks/github", "/hooks/github"},
		{"/hooks/a/b", "/hooks/a/b"},
		{"/hooks", ""},       // the prefix itself is not under it
		{"/hooksevil/x", ""}, // segment boundary
		{"/stripe/webhooks", ""},
		{"/stripe/webhook/", ""}, // exact: the slash is part of the path
		{"/hooks/x/", "/hooks/x/"},
		{"/hooks/", ""},
		{"/wc/stripe/", "/wc/stripe/"},
		{"/wc/stripe", ""},
		{"/hooks/x//", ""},
		{"/stripe/webhook/../../admin", ""},
		{"/hooks/../admin", ""},
		{"/stripe%2fwebhook", ""},
		{"/stripe/webhook%2f..%2f..%2fadmin", ""},
		{"/stripe%2F..%2Fadmin", ""},
		{"/hooks/%2e%2e/admin", ""},
		{"/hooks/%2E%2E/admin", ""},
		{"/hooks/%252e%252e/admin", ""}, // double encoding: any % refuses
		{`/hooks/..\admin`, ""},
		{"/hooks/%5c..%5cadmin", ""},
		{"//hooks/x", ""},
		{"/hooks//x", ""},
		{"/hooks/./x", ""},
		{"/hooks/x/.", ""},
		{"/HOOKS/x", ""},
		{"http://evil/hooks/x", ""}, // absolute-form request target
		{"*", ""},
		{"", ""},
	}
	for _, c := range cases {
		got := open.match(c.raw)
		if got != c.want {
			t.Errorf("match(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestOpenPathsEmptyByDefault(t *testing.T) {
	open, err := parseOpenPaths(nil)
	if err != nil || len(open) != 0 {
		t.Fatalf("got %v, %v", open, err)
	}
	if open.match("/anything") != "" {
		t.Fatal("no open paths must open nothing")
	}
	if !strings.HasPrefix(loginPath, "/") {
		t.Fatal("loginPath must be absolute")
	}
}
