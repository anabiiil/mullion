package projectfile

import (
	"reflect"
	"strings"
	"testing"
)

func TestMarshalSpecOrderAndQuotedVersions(t *testing.T) {
	f, err := Parse([]byte(specExample))
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	want := `version: 1
name: shop
type: php
php: "8.4"
node: "22"
server: octane
octane:
  workers: 2
  watch: true
https: true
domains: [api, "*"]
build_dir: dist
database:
  engine: mysql
  version: "8.4"
  name: shop
services: [redis, mail]
workers:
  - name: Queue
    command: php artisan queue:work
    autostart: true
setup:
  - composer install
  - npm ci
  - php artisan migrate
`
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestMarshalOmitsEmpty(t *testing.T) {
	got, err := (&File{Version: 1}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "version: 1\n" {
		t.Fatalf("got %q", got)
	}
	got, err = (&File{Version: 1, HTTPS: ptr(false), Workers: []Worker{{Name: "A", Command: "b"}}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "https: false") || strings.Contains(string(got), "autostart") {
		t.Fatalf("got %q", got)
	}
}

func TestMarshalRefusesInvalid(t *testing.T) {
	if _, err := (&File{Version: 1, Setup: []string{"x\ny"}}).Marshal(); err == nil {
		t.Fatal("marshalled a multi-line command")
	}
	if _, err := (&File{}).Marshal(); err == nil {
		t.Fatal("marshalled version 0")
	}
}

func TestRoundTrip(t *testing.T) {
	nasty := []string{
		`echo "a: b" # not a comment`,
		`echo 'it''s'`,
		`*`, `&anchor x`, `!tag x`, `- dash`, `? q`, `[a, b]`, `{a: b}`, `@at`, "`tick`", `%percent`,
		`true`, `null`, `~`, `123`, `1.5`, `0x10`, `yes`, `no`, `on`, `off`, `---`, `...`,
		` leading space`, `trailing space `,
		`déjà vu ünï 日本語`, `a #b`, `a: b`, `key: value`, `"quoted"`, `'single'`, `\backslash`, `$HOME && rm -rf "$x"`,
		"php artisan queue:work --tries=3 --sleep=1",
	}
	f := &File{
		Version: 1, Name: "shop-2", Type: "php", PHP: "8.10", Node: "22.11.0", Server: "octane",
		Octane:   &Octane{Workers: 64, Watch: ptr(false)},
		HTTPS:    ptr(false),
		Domains:  []string{"*", "api", "v1.api", "a-b"},
		BuildDir: "web/dist",
		Database: &Database{Engine: "postgres", Version: "17", Name: "shop_db"},
		Services: []string{"mail", "redis"},
		Setup:    nasty,
	}
	for i, c := range nasty {
		// Mullion trims worker names and commands, so the file may not carry the padding.
		f.Workers = append(f.Workers, Worker{Name: "w" + itoa(i+1) + " " + strings.TrimSpace(c), Command: strings.TrimSpace(c), AutoStart: i%2 == 0})
	}
	data, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if !reflect.DeepEqual(got, f) {
		t.Fatalf("round trip changed the file\nfile: %s\ngot  %+v\nwant %+v", data, got, f)
	}
	// And the output is stable.
	again, err := got.Marshal()
	if err != nil || string(again) != string(data) {
		t.Fatalf("second marshal differs: %v\n%s\n---\n%s", err, data, again)
	}
}

func TestRoundTripEmptyCollections(t *testing.T) {
	// Present-but-empty collections parse to nil so they equal what Marshal
	// (which leaves them out) reads back.
	f, err := Parse([]byte("version: 1\ndomains: []\nservices: []\nworkers: []\nsetup: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	g, err := Parse(data)
	if err != nil || !reflect.DeepEqual(f, g) {
		t.Fatalf("%v %+v %+v", err, f, g)
	}
	// An empty octane block (all defaults) survives.
	f, err = Parse([]byte("version: 1\nserver: octane\noctane: {}\n"))
	if err != nil || f.Octane == nil {
		t.Fatalf("%v %+v", err, f)
	}
	data, _ = f.Marshal()
	g, err = Parse(data)
	if err != nil || !reflect.DeepEqual(f, g) {
		t.Fatalf("%v %+v %+v\n%s", err, f, g, data)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(specExample))
	f.Add([]byte("version: 1\nphp: 8.10\n"))
	f.Add([]byte("version: 1\nsetup:\n  - \"a\\e[2J\"\n"))
	f.Add([]byte("version: 2\n"))
	f.Add([]byte("a: &a [*a]\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := Parse(data)
		if err != nil {
			assertPrintable(t, err.Error(), true)
			return
		}
		out, err := got.Marshal()
		if err != nil {
			t.Fatalf("parsed file does not marshal: %v\n%q", err, data)
		}
		back, err := Parse(out)
		if err != nil || !reflect.DeepEqual(got, back) {
			t.Fatalf("round trip: %v\nin:  %q\nout: %q\n%+v\n%+v", err, data, out, got, back)
		}
	})
}
