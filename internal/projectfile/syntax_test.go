package projectfile

import (
	"errors"
	"strings"
	"testing"
)

// The YAML library's own line numbers are often one too low, come from
// the wrong place, or are missing. Each case states the line a person
// would point at: the line where the text stops being valid.
func TestSyntaxErrorLines(t *testing.T) {
	cases := []struct {
		name string
		src  string
		line int
		want string
	}{
		{"list item dedented wrongly", "version: 1\nname: a\nsetup:\n  - a\n - b\n", 5, "not valid YAML"},
		{"list item after mapping key", "version: 1\nname: a\n- x\n", 3, "not valid YAML"},
		{"text after a quoted scalar", "version: 1\nsetup:\n  - \"a\" b\n", 3, "not valid YAML"},
		{"misaligned key in a worker", "version: 1\nworkers:\n  - name: q\n    command: a\n   autostart: true\n", 5, "not valid YAML"},
		{"extra closing bracket", "version: 1\nsetup: [a]]\n", 2, "not valid YAML"},
		{"tab indentation", "version: 1\nname: a\n\tphp: 8\n", 3, "tab"},
		{"unknown anchor", "version: 1\nphp: *nope", 2, "*nope"},
		{"unknown anchor on a later line", "version: 1\nname: a\nphp: *nope\nnode: 22\n", 3, "not defined"},
		{"unclosed list", "version: 1\nname: [a\n", 2, "starts near this line"},
		{"unclosed list with more lines: reported where the list starts", "version: 1\nname: [a\nphp: 8\nnode: 22\n", 2, "starts near this line"},
		{"unclosed quote", "version: 1\nname: \"abc\nphp: 8\n", 2, "never closed"},
		{"tab at the start of a key (no trailing newline)", "version: 1\n\tname: x", 2, "tab"},
		{"colon in a plain value", "version: 1\nname: a: b\n", 2, "not valid YAML"},
		{"first line", "name: [a\n", 1, "starts near this line"},
		{"error in a second document", "version: 1\n---\nname: [a\n", 3, "starts near this line"},
		{"bad escape", "version: 1\nname: \"a\\qb\"\n", 2, "not valid YAML"},
		{"windows line endings", "version: 1\r\nname: a\r\n- x\r\n", 3, "not valid YAML"},
		{"long file, error late", "version: 1\nsetup:\n" + strings.Repeat("  - a\n", 3000) + " - b\n", 3003, "not valid YAML"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.src))
			expectError(t, err, c.line, c.want)
			var pe *ParseError
			if errors.As(err, &pe) && len(pe.Problems) != 1 {
				t.Errorf("want one problem, got %+v", pe.Problems)
			}
			if err != nil && strings.Contains(err.Error(), "line "+itoa(c.line+1)) {
				t.Errorf("also names line %d: %v", c.line+1, err)
			}
		})
	}
}

func TestSyntaxErrorAnchorNameIsShortened(t *testing.T) {
	_, err := Parse([]byte("version: 1\nphp: *" + strings.Repeat("a", 5000) + "\n"))
	expectError(t, err, 2, "not defined")
	if len(err.Error()) > 300 {
		t.Errorf("error is %d bytes long", len(err.Error()))
	}
}

func TestOneAccurateMessage(t *testing.T) {
	for src, want := range map[string]string{
		"version: 0\n":     "version 0 is not valid",
		"version: \"x\"\n": "whole number",
		"version: \"1\"\n": "without quotes",
		"version: -1\n":    "whole number",
		"version: [1]\n":   "whole number",
	} {
		_, err := Parse([]byte(src))
		var pe *ParseError
		if !errors.As(err, &pe) || len(pe.Problems) != 1 || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want one problem about %q, got %v", src, want, err)
		}
	}
}

func TestBuildDirBackslashHint(t *testing.T) {
	for _, c := range []struct{ in, suggests string }{
		{`a\b`, `"a/b"`},
		{`web\dist`, `"web/dist"`},
		{`C:\x`, ""},  // "C:/x" is refused too
		{`..\x`, ""},  // so is "../x"
		{`nul\x`, ""}, // and a device name
		{`\abs`, ""},  // "/abs" is absolute
		{`a\\b`, ""},  // "a//b" is not clean
	} {
		_, err := Parse([]byte("version: 1\nbuild_dir: '" + c.in + "'\n"))
		if err == nil || !strings.Contains(err.Error(), "forward slashes") {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if c.suggests != "" && !strings.Contains(err.Error(), "like "+c.suggests) {
			t.Errorf("%q: no suggestion %s in %v", c.in, c.suggests, err)
		}
		if c.suggests == "" && strings.Contains(err.Error(), "like \""+strings.ReplaceAll(c.in, `\`, "/")+"\"") {
			t.Errorf("%q: suggests a path that is refused: %v", c.in, err)
		}
	}
}
