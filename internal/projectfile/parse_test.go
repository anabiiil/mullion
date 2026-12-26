package projectfile

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

const specExample = `version: 1
name: shop                # default: the folder's name
type: php                 # php | node | static; default: detected
php: "8.4"                # a branch or a full version
node: "22"
server: octane            # fpm | frankenphp | octane
octane:
  workers: 2
  watch: true
https: true
domains: [api, "*"]       # subdomains of the site
build_dir: dist           # static sites
database:
  engine: mysql           # mysql | postgres | mongodb | sqlserver
  version: "8.4"
  name: shop
services: [redis, mail]
workers:
  - name: Queue
    command: php artisan queue:work
    autostart: true
setup:                    # run once, in order, by ` + "`mullion up`" + `
  - composer install
  - npm ci
  - php artisan migrate
`

func ptr[T any](v T) *T { return &v }

func TestParseSpecExample(t *testing.T) {
	got, err := Parse([]byte(specExample))
	if err != nil {
		t.Fatal(err)
	}
	want := &File{
		Version: 1, Name: "shop", Type: "php", PHP: "8.4", Node: "22", Server: "octane",
		Octane:   &Octane{Workers: 2, Watch: ptr(true)},
		HTTPS:    ptr(true),
		Domains:  []string{"api", "*"},
		BuildDir: "dist",
		Database: &Database{Engine: "mysql", Version: "8.4", Name: "shop"},
		Services: []string{"redis", "mail"},
		Workers:  []Worker{{Name: "Queue", Command: "php artisan queue:work", AutoStart: true}},
		Setup:    []string{"composer install", "npm ci", "php artisan migrate"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestParseMinimal(t *testing.T) {
	f, err := Parse([]byte("version: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f, &File{Version: 1}) {
		t.Fatalf("got %+v", f)
	}
}

func TestParseVersionsKeepTheirText(t *testing.T) {
	// Unquoted, YAML reads 8.10 as the float 8.1; a version is text.
	src := "version: 1\nphp: 8.10\nnode: 22\ndatabase:\n  engine: mysql\n  version: 8.10\n"
	f, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if f.PHP != "8.10" || f.Node != "22" || f.Database.Version != "8.10" {
		t.Fatalf("php=%q node=%q db=%q", f.PHP, f.Node, f.Database.Version)
	}
	for _, v := range []string{"8.4", `"8.4"`, "8.4.27", "'8.4'", "8.40", "7.4.0"} {
		f, err := Parse([]byte("version: 1\nphp: " + v + "\n"))
		if err != nil {
			t.Errorf("php: %s: %v", v, err)
			continue
		}
		if f.PHP != strings.Trim(v, `"'`) {
			t.Errorf("php: %s read as %q", v, f.PHP)
		}
	}
}

func TestParseDatabaseNamesFollowTheEngine(t *testing.T) {
	for _, c := range []struct{ engine, name string }{
		{"mysql", "my-shop"}, {"mysql", strings.Repeat("a", 64)}, {"mongodb", "my-shop"},
		{"postgres", "my_shop"}, {"postgres", strings.Repeat("a", 63)}, {"sqlserver", "My-Db$1"}, {"sqlserver", "_x"},
	} {
		src := "version: 1\ndatabase:\n  engine: " + c.engine + "\n  name: \"" + c.name + "\"\n"
		if _, err := Parse([]byte(src)); err != nil {
			t.Errorf("%s %q: %v", c.engine, c.name, err)
		}
	}
}

func TestParseNodeAndStaticSitesMayCarryAnyKey(t *testing.T) {
	// The spec's own example mixes a PHP pin, a node version and build_dir.
	for _, src := range []string{
		"version: 1\ntype: node\nphp: \"8.4\"\nnode: \"22\"\nbuild_dir: dist\n",
		"version: 1\ntype: static\nserver: fpm\n",
	} {
		if _, err := Parse([]byte(src)); err != nil {
			t.Errorf("%q: %v", src, err)
		}
	}
}

func TestParseNullMeansAbsent(t *testing.T) {
	f, err := Parse([]byte("version: 1\nname:\nphp: ~\noctane:\nservices:\nworkers: null\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f, &File{Version: 1}) {
		t.Fatalf("got %+v", f)
	}
}

func TestParseAliasToScalar(t *testing.T) {
	f, err := Parse([]byte("version: 1\nphp: &v \"8.4\"\nnode: *v\n"))
	if err != nil {
		t.Fatal(err)
	}
	if f.PHP != "8.4" || f.Node != "8.4" {
		t.Fatalf("got %+v", f)
	}
}

func TestParseCRLF(t *testing.T) {
	src := strings.ReplaceAll("version: 1\nname: shop\nsetup:\n  - composer install\n  - npm ci\n", "\n", "\r\n")
	f, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "shop" || !reflect.DeepEqual(f.Setup, []string{"composer install", "npm ci"}) {
		t.Fatalf("got %+v", f)
	}
}

type errCase struct {
	name string
	src  string
	line int    // 0 = not checked
	want string // substring of the message
}

func TestParseErrors(t *testing.T) {
	cases := []errCase{
		{"empty file", "", 0, "empty"},
		{"comments only", "# nothing\n", 0, "empty"},
		{"root is a list", "- a\n", 1, "mapping"},
		{"root is a scalar", "hello\n", 1, "mapping"},
		{"syntax error", "version: 1\nname: [a\n", 0, "line"},
		{"version missing", "name: shop\n", 0, "version"},
		{"version zero", "version: 0\n", 1, "version 0 is not valid"},
		{"version text", "version: \"1\"\n", 1, "whole number"},
		{"version word", "version: x\n", 1, "whole number"},
		{"custom tag on a key", "version: 1\n!!python/name:os.system name: x\n", 2, "tag"},
		{"version float", "version: 1.5\n", 1, "version"},
		{"version negative", "version: -1\n", 1, "version"},
		{"version hex", "version: 0x1\n", 1, "version"},
		{"unknown key", "version: 1\nname: shop\nsever: octane\n", 3, `unknown key "sever"`},
		{"unknown key lists allowed", "version: 1\nfoo: 1\n", 2, "allowed:"},
		{"duplicate key", "version: 1\nphp: \"8.4\"\nname: a\nphp: \"8.3\"\n", 4, `duplicate key "php"`},
		{"duplicate key names first line", "version: 1\nphp: \"8.4\"\nphp: \"8.3\"\n", 3, "line 2"},
		{"merge key", "version: 1\n<<: {name: a}\n", 2, "merge"},
		{"non-scalar key", "version: 1\n? [a]\n: b\n", 2, "key"},
		{"custom tag", "version: 1\nname: !!python/object:os.system x\n", 2, "tag"},
		{"binary tag", "version: 1\nsetup:\n  - !!binary ZWNobyBoaQ==\n", 3, "tag"},
		{"two documents", "version: 1\n---\nversion: 1\n", 3, "one"},
		{"type bad", "version: 1\ntype: ruby\n", 2, `type "ruby"`},
		{"type allowed list", "version: 1\ntype: ruby\n", 2, "php, node or static"},
		{"server bad", "version: 1\nserver: apache\n", 2, `server "apache"`},
		{"php word", "version: 1\nphp: latest\n", 2, "php"},
		{"php patch x", "version: 1\nphp: 8.4.x\n", 2, "php"},
		{"php four parts", "version: 1\nphp: 8.4.1.2\n", 2, "php"},
		{"php exponent", "version: 1\nphp: 1e3\n", 2, "php"},
		{"php list", "version: 1\nphp: [8.4]\n", 2, "php"},
		{"node bad", "version: 1\nnode: lts\n", 2, "node"},
		{"name uppercase", "version: 1\nname: Shop\n", 2, "name"},
		{"name underscore", "version: 1\nname: my_shop\n", 2, "name"},
		{"name dotted", "version: 1\nname: a.b\n", 2, "name"},
		{"name too long", "version: 1\nname: " + strings.Repeat("a", 64) + "\n", 2, "name"},
		{"https text", "version: 1\nhttps: yes\n", 2, "true or false"},
		{"https string", "version: 1\nhttps: \"true\"\n", 2, "true or false"},
		{"octane without server", "version: 1\noctane:\n  workers: 2\n", 2, "server: octane"},
		{"octane with fpm", "version: 1\nserver: fpm\noctane:\n  workers: 2\n", 3, "server: octane"},
		{"octane with frankenphp", "version: 1\nserver: frankenphp\noctane: {watch: true}\n", 3, "server: octane"},
		{"octane workers zero", "version: 1\nserver: octane\noctane:\n  workers: 0\n", 4, "1 to 64"},
		{"octane workers 65", "version: 1\nserver: octane\noctane:\n  workers: 65\n", 4, "1 to 64"},
		{"octane workers text", "version: 1\nserver: octane\noctane:\n  workers: auto\n", 4, "number"},
		{"octane workers float", "version: 1\nserver: octane\noctane:\n  workers: 2.5\n", 4, "number"},
		{"octane unknown key", "version: 1\nserver: octane\noctane:\n  wacht: true\n", 4, `unknown key "wacht"`},
		{"octane not a map", "version: 1\nserver: octane\noctane: yes\n", 3, "mapping"},
		{"domain bad label", "version: 1\ndomains: [api, a_b]\n", 2, "a_b"},
		{"domain uppercase", "version: 1\ndomains: [API]\n", 2, "api"},
		{"domain with host", "version: 1\ndomains: ['*.api']\n", 2, "*.api"},
		{"domain empty", "version: 1\ndomains: ['']\n", 2, "domains"},
		{"domain duplicate", "version: 1\ndomains:\n  - api\n  - api\n", 4, "twice"},
		{"domains not a list", "version: 1\ndomains: api\n", 2, "list"},
		{"domain too long", "version: 1\ndomains: [" + strings.Repeat("a", 64) + "]\n", 2, "domains"},
		{"build_dir absolute", "version: 1\nbuild_dir: /var/www\n", 2, "build_dir"},
		{"build_dir parent", "version: 1\nbuild_dir: ../x\n", 2, "build_dir"},
		{"build_dir dotdot inside", "version: 1\nbuild_dir: a/../b\n", 2, "build_dir"},
		{"build_dir dot", "version: 1\nbuild_dir: .\n", 2, "build_dir"},
		{"build_dir dot slash", "version: 1\nbuild_dir: ./dist\n", 2, "build_dir"},
		{"build_dir double slash", "version: 1\nbuild_dir: a//b\n", 2, "build_dir"},
		{"build_dir trailing slash", "version: 1\nbuild_dir: dist/\n", 2, "build_dir"},
		{"build_dir backslash", "version: 1\nbuild_dir: 'a\\b'\n", 2, "forward slashes"},
		{"build_dir drive", "version: 1\nbuild_dir: 'C:\\x'\n", 2, "build_dir"},
		{"build_dir device nul", "version: 1\nbuild_dir: nul\n", 2, "reserved device name"},
		{"build_dir device con ext", "version: 1\nbuild_dir: web/CON.txt\n", 2, "reserved device name"},
		{"build_dir device com1", "version: 1\nbuild_dir: com1\n", 2, "reserved device name"},
		{"build_dir device lpt9", "version: 1\nbuild_dir: a/lpt9\n", 2, "reserved device name"},
		{"build_dir drive relative", "version: 1\nbuild_dir: 'C:x'\n", 2, "build_dir"},
		{"build_dir unc", "version: 1\nbuild_dir: '//host/share'\n", 2, "build_dir"},
		{"database no engine", "version: 1\ndatabase:\n  name: shop\n", 2, "engine"},
		{"database bad engine", "version: 1\ndatabase:\n  engine: oracle\n", 3, `engine "oracle"`},
		{"database engine list", "version: 1\ndatabase:\n  engine: oracle\n", 3, "mysql, postgres, mongodb or sqlserver"},
		{"database name quote", "version: 1\ndatabase:\n  engine: mysql\n  name: \"a`b\"\n", 4, "database name"},
		{"postgres name dash", "version: 1\ndatabase:\n  engine: postgres\n  name: my-db\n", 4, "database name"},
		{"postgres name 64", "version: 1\ndatabase:\n  engine: postgres\n  name: " + strings.Repeat("a", 64) + "\n", 4, "up to 63"},
		{"mongodb name dot", "version: 1\ndatabase:\n  engine: mongodb\n  name: a.b\n", 4, "database name"},
		{"sqlserver name digit first", "version: 1\ndatabase:\n  engine: sqlserver\n  name: 1db\n", 4, "database name"},
		{"unknown engine name", "version: 1\ndatabase:\n  engine: oracle\n  name: \"a b\"\n", 0, "engine"},
		{"database name too long", "version: 1\ndatabase:\n  engine: mysql\n  name: " + strings.Repeat("a", 65) + "\n", 4, "database name"},
		{"database version bad", "version: 1\ndatabase:\n  engine: mysql\n  version: latest\n", 4, "version"},
		{"database password", "version: 1\ndatabase:\n  engine: mysql\n  password: x\n", 4, `unknown key "password"`},
		{"database list", "version: 1\ndatabase: [mysql]\n", 2, "mapping"},
		{"service bad", "version: 1\nservices: [redis, memcached]\n", 2, `"memcached"`},
		{"service duplicate", "version: 1\nservices: [redis, redis]\n", 2, "twice"},
		{"services not a list", "version: 1\nservices: redis\n", 2, "list"},
		{"worker not a map", "version: 1\nworkers:\n  - php artisan queue:work\n", 3, "mapping"},
		{"worker no name", "version: 1\nworkers:\n  - command: x\n", 3, "name"},
		{"worker no command", "version: 1\nworkers:\n  - name: Queue\n", 3, "command"},
		{"worker unknown key", "version: 1\nworkers:\n  - name: Q\n    command: x\n    cmd: y\n", 5, `unknown key "cmd"`},
		{"worker duplicate names", "version: 1\nworkers:\n  - name: Q\n    command: x\n  - name: Q\n    command: y\n", 5, "twice"},
		{"worker duplicate names case", "version: 1\nworkers:\n  - name: Q\n    command: x\n  - name: q\n    command: y\n", 5, "twice"},
		{"worker autostart text", "version: 1\nworkers:\n  - name: Q\n    command: x\n    autostart: on\n", 5, "true or false"},
		{"worker name padded", "version: 1\nworkers:\n  - name: \" Q\"\n    command: x\n", 3, "start or end"},
		{"worker command padded", "version: 1\nworkers:\n  - name: Q\n    command: \"x \"\n", 4, "start or end"},
		{"worker names equal after trim", "version: 1\nworkers:\n  - name: Q\n    command: x\n  - name: \"Q \"\n    command: y\n", 5, "start or end"},
		{"worker command empty", "version: 1\nworkers:\n  - name: Q\n    command: \"  \"\n", 4, "command"},
		{"setup not a list", "version: 1\nsetup: composer install\n", 2, "list"},
		{"setup empty entry", "version: 1\nsetup:\n  - composer install\n  - ''\n", 4, "setup"},
		{"setup null entry", "version: 1\nsetup:\n  - composer install\n  -\n", 4, "setup"},
		{"setup nested list", "version: 1\nsetup:\n  - [a, b]\n", 3, "setup"},
		{"setup block scalar", "version: 1\nsetup:\n  - |\n    a\n    b\n", 3, "one line"},
		{"setup folded", "version: 1\nsetup:\n  - >\n    a\n    b\n", 3, "`>-`"},
		{"setup literal one line", "version: 1\nsetup:\n  - |\n    npm ci\n", 3, "`|-`"},
		{"worker command block", "version: 1\nworkers:\n  - name: Q\n    command: >\n      php artisan queue:work\n", 4, "`>-`"},
		{"setup newline escape", "version: 1\nsetup:\n  - \"a\\nb\"\n", 3, "one line"},
		{"setup ESC", "version: 1\nsetup:\n  - \"echo \\e[2J\"\n", 3, "U+001B"},
		{"setup ESC hex", "version: 1\nsetup:\n  - \"echo \\x1b[8m\"\n", 3, "control character"},
		{"setup CR", "version: 1\nsetup:\n  - \"echo ok\\rrm -rf x\"\n", 3, "U+000D"},
		{"setup tab", "version: 1\nsetup:\n  - \"echo\\thi\"\n", 3, "U+0009"},
		{"setup NUL", "version: 1\nsetup:\n  - \"a\\0b\"\n", 3, "U+0000"},
		{"setup DEL", "version: 1\nsetup:\n  - \"a\\x7fb\"\n", 3, "U+007F"},
		{"setup C1", "version: 1\nsetup:\n  - \"a\\u009bb\"\n", 3, "U+009B"},
		{"setup bidi RLO", "version: 1\nsetup:\n  - \"echo \\u202Eab\"\n", 3, "U+202E"},
		{"setup bidi LRE", "version: 1\nsetup:\n  - \"echo \\u202Aab\"\n", 3, "U+202A"},
		{"setup bidi PDF", "version: 1\nsetup:\n  - \"echo \\u202Cab\"\n", 3, "U+202C"},
		{"setup bidi isolate LRI", "version: 1\nsetup:\n  - \"echo \\u2066ab\"\n", 3, "U+2066"},
		{"setup bidi isolate PDI", "version: 1\nsetup:\n  - \"echo \\u2069ab\"\n", 3, "U+2069"},
		{"setup LRM", "version: 1\nsetup:\n  - \"echo \\u200Eab\"\n", 3, "U+200E"},
		{"setup zero width", "version: 1\nsetup:\n  - \"echo \\u200Bab\"\n", 3, "U+200B"},
		{"setup BOM inside", "version: 1\nsetup:\n  - \"echo \\uFEFFab\"\n", 3, "U+FEFF"},
		{"setup line separator", "version: 1\nsetup:\n  - \"echo \\u2028ab\"\n", 3, "U+2028"},
		{"setup too long", "version: 1\nsetup:\n  - " + strings.Repeat("a", 4097) + "\n", 3, "4096"},
		{"worker command ESC", "version: 1\nworkers:\n  - name: Q\n    command: \"x\\e[0m\"\n", 4, "control character"},
		{"worker command newline", "version: 1\nworkers:\n  - name: Q\n    command: \"x\\ny\"\n", 4, "one line"},
		{"worker name ESC", "version: 1\nworkers:\n  - name: \"Q\\e[2K\"\n    command: x\n", 3, "control character"},
		{"worker name tab", "version: 1\nworkers:\n  - name: \"Q\\tR\"\n    command: x\n", 3, "control character"},
		{"worker name too long", "version: 1\nworkers:\n  - name: " + strings.Repeat("a", 201) + "\n    command: x\n", 3, "name"},
		{"name ESC", "version: 1\nname: \"a\\eb\"\n", 2, "control character"},
		{"build_dir ESC", "version: 1\nbuild_dir: \"a\\eb\"\n", 2, "control character"},
		{"domain bidi", "version: 1\ndomains: [\"a\\u202Eb\"]\n", 2, "U+202E"},
		{"database name ESC", "version: 1\ndatabase:\n  engine: mysql\n  name: \"a\\eb\"\n", 4, "control character"},
		{"too many setup commands", "version: 1\nsetup:\n" + strings.Repeat("  - a\n", 101), 0, "100"},
		{"too many workers", "version: 1\nworkers:\n" + manyWorkers(51), 0, "50"},
		{"too many domains", "version: 1\ndomains:\n" + manyDomains(101), 0, "100"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.src))
			expectError(t, err, c.line, c.want)
		})
	}
}

func manyWorkers(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString("  - name: w" + strings.Repeat("x", i) + "\n    command: a\n")
	}
	return b.String()
}

func manyDomains(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString("  - d" + strings.Repeat("x", i) + "\n")
	}
	return b.String()
}

func expectError(t *testing.T, err error, line int, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want an error mentioning %q, got none", want)
	}
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("error is %T, want *ParseError: %v", err, err)
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not mention %q", err.Error(), want)
	}
	if line > 0 {
		found := false
		for _, p := range pe.Problems {
			if p.Line == line {
				found = true
			}
		}
		if !found {
			t.Errorf("no problem on line %d: %v", line, err)
		}
		if !strings.Contains(err.Error(), "line "+itoa(line)) {
			t.Errorf("error does not say line %d: %q", line, err.Error())
		}
	}
	assertPrintable(t, err.Error(), true)
}

func itoa(n int) string {
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

func TestParseNewerVersion(t *testing.T) {
	// A newer file can legitimately carry keys this Mullion does not know;
	// only the version problem is worth reporting.
	_, err := Parse([]byte("version: 2\nbrand_new_key: 1\nphp: nonsense\n"))
	if !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("errors.Is(ErrNewerVersion) false for %v", err)
	}
	expectError(t, err, 1, "needs a newer Mullion")
	if strings.Contains(err.Error(), "brand_new_key") {
		t.Errorf("reports unknown keys of a newer file: %v", err)
	}
	if _, err := Parse([]byte("version: 1\nphp: nonsense\n")); errors.Is(err, ErrNewerVersion) {
		t.Errorf("ErrNewerVersion on a version 1 file")
	}
	// Even when the rest is not a valid mapping of this version.
	if _, err := Parse([]byte("name: x\nversion: 99\n")); !errors.Is(err, ErrNewerVersion) {
		t.Errorf("version listed second: %v", err)
	}
}

func TestParseReportsEveryProblemWithItsLine(t *testing.T) {
	_, err := Parse([]byte("version: 1\nphp: nope\nbogus: 1\nserver: apache\n"))
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatal(err)
	}
	lines := map[int]bool{}
	for _, p := range pe.Problems {
		lines[p.Line] = true
	}
	if !lines[3] || len(pe.Problems) != 1 {
		t.Fatalf("problems %+v", pe.Problems)
	}
	// Value rules wait until the structure is sound, then all show at once.
	_, err = Parse([]byte("version: 1\nphp: nope\nserver: apache\n"))
	if err == nil || !strings.Contains(err.Error(), "line 2") || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("want lines 2 and 3 in %v", err)
	}
}

func TestParseErrorEchoIsEscaped(t *testing.T) {
	_, err := Parse([]byte("version: 1\n\"na\\ee[2Jme\": x\n"))
	expectError(t, err, 2, "unknown key")
	_, err = Parse([]byte("version: 1\nphp: \"8.4\\e[2J\"\n"))
	expectError(t, err, 2, "php")
}

func TestParseSizeLimit(t *testing.T) {
	head := "version: 1\n# "
	atLimit := head + strings.Repeat("x", MaxSize-len(head)-1) + "\n"
	if len(atLimit) != MaxSize {
		t.Fatalf("test bug: %d", len(atLimit))
	}
	if _, err := Parse([]byte(atLimit)); err != nil {
		t.Fatalf("exactly %d bytes: %v", MaxSize, err)
	}
	_, err := Parse([]byte(atLimit + "x"))
	expectError(t, err, 0, "256 KB")
}

func TestParseAliasBomb(t *testing.T) {
	var b strings.Builder
	b.WriteString("version: 1\nsetup:\n  - &a x\n")
	b.WriteString("x0: &l0 [&a1 x, *a1, *a1, *a1, *a1, *a1, *a1, *a1, *a1]\n")
	for i := 1; i < 12; i++ {
		prev := "l" + itoa(i-1)
		b.WriteString("x" + itoa(i) + ": &l" + itoa(i) + " [*" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + ", *" + prev + "]\n")
	}
	_, err := Parse([]byte(b.String()))
	if err == nil {
		t.Fatal("bomb accepted")
	}
	// Also as a value that is wanted to be a list.
	src := "version: 1\nsetup: &s [a, b]\nservices: *s\n"
	if _, err := Parse([]byte(src)); err == nil {
		t.Fatal("services: *s accepted")
	}
	// A big mapping aliased many times is cut off by the work budget.
	var big strings.Builder
	big.WriteString("version: 1\ndatabase: &big {engine: mysql")
	for i := 0; i < 1000; i++ {
		big.WriteString(", k" + itoa(i) + ": 1")
	}
	big.WriteString("}\nworkers: [")
	for i := 0; i < 5000; i++ {
		big.WriteString("*big, ")
	}
	big.WriteString("*big]\n")
	start := time.Now()
	_, err = Parse([]byte(big.String()))
	if err == nil || !strings.Contains(err.Error(), "alias") {
		t.Fatalf("aliased big mapping: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
	// Many aliases of a mapping are bounded by the entry caps.
	src = "version: 1\nworkers:\n  - &w {name: a, command: b}\n"
	for i := 0; i < 200; i++ {
		src += "  - *w\n"
	}
	_, err = Parse([]byte(src))
	if err == nil {
		t.Fatal("aliased workers accepted")
	}
}

func TestValidateHandBuiltFile(t *testing.T) {
	f := &File{Version: 1, Setup: []string{"a\x1b[2Jb"}}
	err := f.Validate()
	if err == nil || !strings.Contains(err.Error(), "setup") {
		t.Fatalf("got %v", err)
	}
	if err := (&File{}).Validate(); err == nil {
		t.Fatal("version 0 valid")
	}
	if err := (&File{Version: 7}).Validate(); !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("version 7 built in code: %v", err)
	}
	if err := (&File{Version: 1, Octane: &Octane{}}).Validate(); err == nil {
		t.Fatal("octane without server valid")
	}
	if err := (&File{Version: 1, Server: "octane", Octane: &Octane{Workers: 64}}).Validate(); err != nil {
		t.Fatal(err)
	}
}
