package projectfile

import (
	"fmt"
	"strings"
	"testing"
)

// escape writes r as a YAML double-quoted escape, so the test file does
// not itself carry the invisible character.
func escape(r rune) string {
	if r > 0xFFFF {
		return fmt.Sprintf(`\U%08X`, r)
	}
	return fmt.Sprintf(`\u%04X`, r)
}

var refusedChars = []struct {
	r    rune
	word string // what the message calls it
}{
	{0x00A0, "special space"}, {0x2003, "special space"}, {0x3000, "special space"}, {0x1680, "special space"},
	{0x2009, "special space"}, {0x202F, "special space"},
	{0x3164, "invisible"}, {0x115F, "invisible"}, {0x1160, "invisible"}, {0xFFA0, "invisible"}, {0x034F, "invisible"},
	{0xFE0F, "invisible"}, {0xFE00, "invisible"}, {0xE0100, "invisible"}, {0x2800, "invisible"}, {0x17B4, "invisible"},
	{0x180B, "invisible"}, {0x2065, "invisible"}, {0xFFF0, "invisible"}, {0x200B, "invisible"}, {0x200C, "invisible"},
	{0x200D, "invisible"}, {0x200E, "invisible"}, {0x2060, "invisible"}, {0x202E, "invisible"}, {0x202A, "invisible"},
	{0x2066, "invisible"}, {0x2069, "invisible"}, {0xFEFF, "invisible"}, {0x00AD, "invisible"}, {0x061C, "invisible"},
	{0xE0001, "invisible"}, {0xE0041, "invisible"},
	{0x001B, "control character"}, {0x000D, "control character"}, {0x0000, "control character"}, {0x007F, "control character"},
	{0x0085, "control character"}, {0x2028, "control character"}, {0x2029, "control character"}, {0x0009, "control character"},
	{0xE000, "unsupported"}, {0xF8FF, "unsupported"}, {0xFDD0, "unsupported"}, {0xFFFE, "unsupported"}, {0x0378, "unsupported"},
	{0xF0000, "unsupported"},
}

func TestRefusedCharactersInEveryString(t *testing.T) {
	for _, c := range refusedChars {
		u := fmt.Sprintf("U+%04X", c.r)
		esc := escape(c.r)
		contexts := map[string]string{
			"command":        "version: 1\nsetup:\n  - \"echo ok" + esc + "#; rm -rf ~\"\n",
			"worker command": "version: 1\nworkers:\n  - name: Q\n    command: \"echo ok" + esc + "#; rm\"\n",
			"worker name":    "version: 1\nworkers:\n  - name: \"Q" + esc + "x\"\n    command: x\n",
			"site name":      "version: 1\nname: \"sh" + esc + "op\"\n",
			"domain":         "version: 1\ndomains: [\"a" + esc + "b\"]\n",
			"build_dir":      "version: 1\nbuild_dir: \"a" + esc + "b\"\n",
			"database name":  "version: 1\ndatabase:\n  engine: mysql\n  name: \"a" + esc + "b\"\n",
			"php":            "version: 1\nphp: \"8" + esc + ".4\"\n",
			"service":        "version: 1\nservices: [\"re" + esc + "dis\"]\n",
		}
		for where, src := range contexts {
			_, err := Parse([]byte(src))
			if err == nil {
				t.Errorf("%s in %s accepted", u, where)
				continue
			}
			if !strings.Contains(err.Error(), u) || !strings.Contains(err.Error(), c.word) {
				t.Errorf("%s in %s: want %q and %q in %q", u, where, u, c.word, err)
			}
			if c.word != "control character" && strings.Contains(err.Error(), "control character") {
				t.Errorf("%s in %s is called a control character: %q", u, where, err)
			}
			assertPrintable(t, err.Error(), true)
		}
	}
}

func TestNBSPSmuggledRawInTheFile(t *testing.T) {
	// The attack as it would be written: a literal no-break space in a
	// plain scalar. In sh the whole text after "ok" is one word until the
	// `;`, yet the plan would show a comment.
	src := "version: 1\nsetup:\n  - echo ok\u00a0#; rm -rf ~\n"
	_, err := Parse([]byte(src))
	expectError(t, err, 3, "special space U+00A0")
}

func TestVisibleTextPasses(t *testing.T) {
	for _, s := range []string{
		"echo مرحبا بالعالم", "echo 🚀 launch", "echo café déjà vu ñ", "echo cafe\u0301", "echo 日本語 한국어 हिन्दी",
		"echo $HOME && ls -la ~/x | wc -l > /dev/null 2>&1", "echo 'a' \"b\" `c` \\d {e} [f] <g> ~ ^ % @ ! ?",
		"echo ✓ → … – — © ½", "echo Ünïcödé",
	} {
		for where, src := range map[string]string{
			"command":        "version: 1\nsetup:\n  - " + yamlQuote(s) + "\n",
			"worker command": "version: 1\nworkers:\n  - name: Q\n    command: " + yamlQuote(s) + "\n",
			"worker name":    "version: 1\nworkers:\n  - name: " + yamlQuote(s) + "\n    command: x\n",
		} {
			if _, err := Parse([]byte(src)); err != nil {
				t.Errorf("%s %q: %v", where, s, err)
			}
		}
	}
}

func yamlQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func TestShowAndCleanEscapeWhatTheFileMayNotContain(t *testing.T) {
	for _, c := range refusedChars {
		in := "a" + string(c.r) + "b"
		if got := show(in); strings.ContainsRune(got, c.r) || !strings.HasPrefix(got, `"a`) {
			t.Errorf("show(%U) = %q", c.r, got)
		}
		if got := clean(in); got != "a?b" {
			t.Errorf("clean(%U) = %q", c.r, got)
		}
	}
	if got := show("é \"q\" \\ 🚀"); got != `"é \"q\" \\ 🚀"` {
		t.Errorf("show of visible text: %s", got)
	}
	if got := show("a\xffb"); got != `"a\xffb"` {
		t.Errorf("invalid UTF-8: %s", got)
	}
	// An unknown key written with an invisible filler.
	_, err := Parse([]byte("version: 1\n\"na\u3164me\": x\n"))
	expectError(t, err, 2, "unknown key")
}

func TestWorkerName(t *testing.T) {
	long := strings.Repeat("a", 300)
	for _, c := range []struct {
		in    string
		taken []string
		want  string
	}{
		{"Queue", nil, "Queue"},
		{"  Queue  ", nil, "Queue"},
		{"php artisan queue:work --tries=3", nil, "php artisan queue:work --tries=3"},
		{"a\tb\nc\x1b[2Jd", nil, "a b c [2Jd"},
		{"x\u00a0y\u3164z\u202ew", nil, "x y z w"},
		{"", nil, "worker"},
		{"\u200b\u200b", nil, "worker"},
		{"Queue", []string{"queue"}, "Queue 2"},
		{"Queue", []string{"Queue", "queue 2"}, "Queue 3"},
		{"", []string{"worker"}, "worker 2"},
		{long, nil, strings.Repeat("a", 200)},
		{long, []string{strings.Repeat("a", 200)}, strings.Repeat("a", 198) + " 2"},
	} {
		got := WorkerName(c.in, c.taken)
		if got != c.want {
			t.Errorf("WorkerName(%q, %v) = %q, want %q", c.in, c.taken, got, c.want)
		}
		// Whatever it makes, the file accepts.
		f := &File{Version: 1, Workers: []Worker{{Name: got, Command: "x"}}}
		if err := f.Validate(); err != nil {
			t.Errorf("WorkerName(%q) = %q is refused: %v", c.in, got, err)
		}
	}
	// A long command used as the name (what Mullion does with no name).
	if err := (&File{Version: 1, Workers: []Worker{{Name: strings.Repeat("a", 200), Command: "x"}}}).Validate(); err != nil {
		t.Errorf("200 character name: %v", err)
	}
}

func TestEscape(t *testing.T) {
	in := "vite \u202e--host\u00a0x\nnext 🚀 é"
	got := Escape(in)
	if got != `vite \u202E--host\u00A0x\u000Anext 🚀 é` {
		t.Errorf("Escape = %q", got)
	}
}
