package config

import (
	"strings"
	"testing"
)

func TestNormalizeAlias(t *testing.T) {
	cases := []struct {
		in, host, want string
		wantErr        bool
	}{
		{"api", "shop.test", "api", false},
		{" API ", "shop.test", "api", false},
		{"v1.api", "shop.test", "v1.api", false},
		{"api.shop.test", "shop.test", "api", false},  // pasted full host
		{"api.shop.test", "", "api.shop.test", false}, // no host: nested labels
		{".api.", "shop.test", "api", false},
		{"*", "shop.test", "*", false},
		{"a-b-9", "shop.test", "a-b-9", false},
		{"", "shop.test", "", true},
		{"-api", "shop.test", "", true},
		{"api-", "shop.test", "", true},
		{"a_b", "shop.test", "", true},
		{"*.api", "shop.test", "", true},
		{"a..b", "shop.test", "", true},
		{"ünï", "shop.test", "", true},
		{strings.Repeat("a", 64), "shop.test", "", true},
	}
	for _, c := range cases {
		got, err := NormalizeAlias(c.in, c.host)
		if c.wantErr {
			if err == nil {
				t.Errorf("NormalizeAlias(%q): want error, got %q", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("NormalizeAlias(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func TestValidDNSLabel(t *testing.T) {
	for s, want := range map[string]bool{
		"shop": true, "a": true, "a-b": true, "9a": true,
		"": false, "-a": false, "a-": false, "A": false, "a.b": false, "a_b": false,
		strings.Repeat("a", 63): true, strings.Repeat("a", 64): false,
	} {
		if got := ValidDNSLabel(s); got != want {
			t.Errorf("ValidDNSLabel(%q) = %v, want %v", s, got, want)
		}
	}
}
