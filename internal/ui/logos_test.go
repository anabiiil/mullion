package ui

import (
	"encoding/json"
	"encoding/xml"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// noLogo lists the detect icons that are drawn as a glyph instead of a
// logo: static and unknown are not products, and Slim's logo is in
// neither icon set Mullion takes logos from (see logos/LICENSES.md).
var noLogo = map[string]bool{"static": true, "unknown": true, "slim": true}

// detectIcons returns every Icon value internal/detect can produce, read
// from its source: Icon: "x" fields, info.Icon = "x" assignments and the
// third column of the phpFrameworks and nodeFrameworks tables. Reading
// the source means a new framework added there is checked here too.
func detectIcons(t *testing.T) []string {
	t.Helper()
	dir := filepath.Join("..", "detect")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	str := func(e ast.Expr) (string, bool) {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(lit.Value)
		return s, err == nil
	}
	seen := map[string]bool{}
	fset := token.NewFileSet()
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.KeyValueExpr: // Info{Icon: "x"}
				if id, ok := n.Key.(*ast.Ident); ok && id.Name == "Icon" {
					if s, ok := str(n.Value); ok {
						seen[s] = true
					}
				}
			case *ast.AssignStmt: // info.Icon = "x"
				for i, l := range n.Lhs {
					if sel, ok := l.(*ast.SelectorExpr); ok && sel.Sel.Name == "Icon" && i < len(n.Rhs) {
						if s, ok := str(n.Rhs[i]); ok {
							seen[s] = true
						}
					}
				}
			case *ast.ValueSpec: // the framework tables: {"pkg", "Name", "icon"}
				for _, id := range n.Names {
					if id.Name != "phpFrameworks" && id.Name != "nodeFrameworks" {
						continue
					}
					for _, v := range n.Values {
						cl, ok := v.(*ast.CompositeLit)
						if !ok {
							continue
						}
						for _, el := range cl.Elts {
							row, ok := el.(*ast.CompositeLit)
							if !ok || len(row.Elts) < 3 {
								continue
							}
							if s, ok := str(row.Elts[2]); ok {
								seen[s] = true
							}
						}
					}
				}
			}
			return true
		})
	}
	var out []string
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func TestEveryDetectIconHasALogo(t *testing.T) {
	icons := detectIcons(t)
	// A parse that found next to nothing would make this test pass for
	// the wrong reason.
	if len(icons) < 25 {
		t.Fatalf("found only %d detect icons (%v); has internal/detect changed shape?", len(icons), icons)
	}
	cat := logoCatalog()
	for _, icon := range icons {
		_, has := cat[icon]
		switch {
		case noLogo[icon] && has:
			t.Errorf("icon %q has a logo now; take it off the noLogo list", icon)
		case !noLogo[icon] && !has:
			t.Errorf("detect can return icon %q but there is no logos/%s.svg (or alias); add the logo, or list it in noLogo with the reason", icon, icon)
		}
	}
	// The fallback glyphs live in one table, in logos.js, for both pages.
	js, err := os.ReadFile("logos.js")
	if err != nil {
		t.Fatal(err)
	}
	for icon := range noLogo {
		if !regexp.MustCompile(`\b` + icon + `:\s*\[`).Match(js) {
			t.Errorf("logos.js has no fallback glyph for %q", icon)
		}
	}
	for _, file := range []string{"index.html", "project.js"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if regexp.MustCompile(`\b(slim|static|unknown):\s*\[`).Match(b) {
			t.Errorf("%s defines its own fallback glyphs; use MullionLogos.glyph", file)
		}
	}
}

// index.html must survive logos.js failing to load (a 404, a broken
// build): it defines a stand-in right after the script tag.
func TestIndexGuardsAgainstMissingLogosJS(t *testing.T) {
	html, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(html), `<script src="/logos.js"></script>`)
	if i < 0 {
		t.Fatal("index.html does not load /logos.js")
	}
	rest := string(html[i:])
	stub := strings.Index(rest, "window.MullionLogos = window.MullionLogos ||")
	first := strings.Index(rest, "const token =")
	if stub < 0 || (first >= 0 && stub > first) {
		t.Error("index.html needs a stand-in MullionLogos before its main script")
	}
	// The stand-in must offer every function the panel calls.
	for _, fn := range []string{"has", "img", "engine", "site", "glyph", "set", "fill"} {
		if !regexp.MustCompile(`\b` + fn + `[:(]`).MatchString(rest[stub : stub+400]) {
			t.Errorf("stand-in lacks %s", fn)
		}
	}
}

func TestEngineAndToolLogosExist(t *testing.T) {
	cat := logoCatalog()
	for _, key := range []string{"mysql", "mariadb", "postgres", "mongo", "mssql", "redis", "phpmyadmin", "adminer", "caddy", "frankenphp", "php", "node"} {
		if _, ok := cat[key]; !ok {
			t.Errorf("no logo for %q", key)
		}
	}
	// Every static [data-logo="key"] in the panel must resolve.
	html, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`data-logo="([a-z0-9-]+)"`).FindAllSubmatch(html, -1) {
		if _, ok := cat[string(m[1])]; !ok {
			t.Errorf("index.html asks for logo %q, which does not exist", m[1])
		}
	}
	for alias, target := range logoAlias {
		if _, err := fs.Stat(logoAssets, "logos/"+target+".svg"); err != nil {
			t.Errorf("alias %q points at %q, which has no file", alias, target)
		}
	}
}

// The logos are shown as <img>, where scripts and external loads are
// already inert, but they are also served as files in their own right
// — so keep every one free of anything active.
func TestLogoSVGsAreInert(t *testing.T) {
	files, err := fs.ReadDir(logoAssets, "logos")
	if err != nil {
		t.Fatal(err)
	}
	var total int
	var svgs int
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".svg") {
			continue
		}
		svgs++
		if !logoFileRe.MatchString(f.Name()) {
			t.Errorf("%s: name must match %s", f.Name(), logoFileRe)
		}
		data, err := logoAssets.ReadFile("logos/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		total += len(data)
		checkInertSVG(t, f.Name(), data)
	}
	if svgs < 30 {
		t.Errorf("only %d logos embedded; expected the full set", svgs)
	}
	// "Keep the total size sensible": the whole set stays well under 150 KB.
	if total > 150_000 {
		t.Errorf("logos total %d bytes, over the 150000 budget", total)
	}
}

var urlOutside = regexp.MustCompile(`(?i)url\(\s*['"]?[^#'"\s)]`)

func checkInertSVG(t *testing.T, name string, data []byte) {
	t.Helper()
	bad := func(format string, args ...any) { t.Errorf(name+": "+format, args...) }
	lower := strings.ToLower(string(data))
	for _, s := range []string{"<script", "javascript:", "<!entity", "<!doctype", "<?xml-stylesheet", "@import", "data:text/html"} {
		if strings.Contains(lower, s) {
			bad("contains %q", s)
		}
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	sawRoot := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			bad("not well-formed XML: %v", err)
			return
		}
		if cd, ok := tok.(xml.CharData); ok {
			// <style> text: no @import, no url() to anything but a local #id.
			if urlOutside.Match(cd) || strings.Contains(strings.ToLower(string(cd)), "@import") {
				bad("character data references something external: %.60q", string(cd))
			}
			continue
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !sawRoot {
			sawRoot = true
			if el.Name.Local != "svg" {
				bad("root element is %q, want svg", el.Name.Local)
			}
			hasBox := false
			for _, a := range el.Attr {
				if a.Name.Local == "viewBox" {
					hasBox = true
				}
			}
			if !hasBox {
				bad("root has no viewBox")
			}
		}
		switch strings.ToLower(el.Name.Local) {
		case "script", "foreignobject", "iframe", "embed", "object", "image", "a", "audio", "video", "animate", "set", "animatemotion", "animatetransform":
			bad("element <%s> is not allowed", el.Name.Local)
		}
		for _, a := range el.Attr {
			n := strings.ToLower(a.Name.Local)
			v := strings.TrimSpace(a.Value)
			if strings.HasPrefix(n, "on") {
				bad("event handler attribute %q", a.Name.Local)
			}
			if n == "href" && !strings.HasPrefix(v, "#") {
				bad("external href %q", v)
			}
			// fill="url(#a)" and style="fill:url(#a)" are fine; url() of
			// anything but a local #id is an external load.
			if urlOutside.MatchString(v) {
				bad("attribute %q references %q", a.Name.Local, v)
			}
		}
	}
	if !sawRoot {
		bad("empty file")
	}
}

func TestLogoRoutes(t *testing.T) {
	srv := httptest.NewServer(newMux("tok"))
	defer srv.Close()
	get := func(path string) (*http.Response, string) {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	resp, body := get("/logos/php.svg")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/svg+xml" || !strings.HasPrefix(body, "<svg") {
		t.Fatalf("/logos/php.svg: %d %q %.40q", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("svg response lacks nosniff")
	}
	for _, p := range []string{"/logos/nope.svg", "/logos/LICENSES.md", "/logos/../ui.go", "/logos/", "/logos/php.svg/x", "/logos/%2e%2e/ui.go"} {
		if resp, _ := get(p); resp.StatusCode != 404 {
			t.Errorf("GET %s = %d, want 404", p, resp.StatusCode)
		}
	}

	resp, js := get("/logos.js")
	if resp.StatusCode != 200 || !strings.HasPrefix(js, "window.MullionLogoData = {") {
		t.Fatalf("/logos.js: %d %.60q", resp.StatusCode, js)
	}
	if !strings.Contains(js, "window.MullionLogos") {
		t.Error("/logos.js lacks the helper")
	}
	// The catalogue part is valid JSON and has the engines.
	cat := js[len("window.MullionLogoData = "):strings.Index(js, ";\n")]
	var parsed map[string]logoEntry
	if err := json.Unmarshal([]byte(cat), &parsed); err != nil {
		t.Fatalf("catalogue is not JSON: %v", err)
	}
	if parsed["mariadb"].File != "mariadb" || parsed["sveltekit"].File != "svelte" {
		t.Errorf("catalogue = %v", parsed)
	}
}
