package projectfile

import (
	"regexp"
	"testing"
)

func TestCommandsHash(t *testing.T) {
	h := func(setup ...string) string { return (&File{Version: 1, Setup: setup}).CommandsHash() }
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(h("a")) {
		t.Fatalf("not a sha256 hex: %q", h("a"))
	}
	if h("a", "b") != h("a", "b") {
		t.Fatal("not deterministic")
	}
	for name, pair := range map[string][2]string{
		"order":           {h("a", "b"), h("b", "a")},
		"boundary":        {h("ab", "c"), h("a", "bc")},
		"split vs joined": {h("a", "b"), h("a\nb")},
		"extra entry":     {h("a"), h("a", "")},
		"none vs empty":   {h(), h("")},
		"content":         {h("composer install"), h("composer  install")},
	} {
		if pair[0] == pair[1] {
			t.Errorf("%s: hashes collide", name)
		}
	}
	// The hash covers the setup list only.
	a := &File{Version: 1, Setup: []string{"x"}}
	b := &File{Version: 1, Name: "other", PHP: "8.4", Workers: []Worker{{Name: "Q", Command: "z"}}, Setup: []string{"x"}}
	if a.CommandsHash() != b.CommandsHash() {
		t.Fatal("hash depends on more than the setup list")
	}
}
