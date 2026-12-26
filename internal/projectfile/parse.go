package projectfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"pm/internal/config"
)

// Problem is one thing wrong with the file. Line is 1-based; 0 means the
// problem is not tied to a line (the file as a whole, or a File that was
// built in code).
type Problem struct {
	Line int
	Msg  string
}

// ParseError lists what is wrong with a project file, each problem with
// its line, in line order. The messages are written for a developer in a
// terminal or the panel: what is wrong, where, and what is allowed. Text
// taken from the file is quoted and escaped, so a message can be printed
// as is.
type ParseError struct {
	File     string // "mullion.yml" unless Load found mullion.yaml
	Problems []Problem
	newer    bool
}

func (e *ParseError) name() string {
	if e.File == "" {
		return "mullion.yml"
	}
	return e.File
}

func (e *ParseError) Error() string {
	if len(e.Problems) == 1 {
		return e.name() + e.Problems[0].where() + ": " + clean(e.Problems[0].Msg)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s has %d problems:", e.name(), len(e.Problems))
	for _, p := range e.Problems {
		b.WriteString("\n  ")
		if p.Line > 0 {
			fmt.Fprintf(&b, "line %d: ", p.Line)
		}
		b.WriteString(clean(p.Msg))
	}
	return b.String()
}

func (p Problem) where() string {
	if p.Line > 0 {
		return " line " + strconv.Itoa(p.Line)
	}
	return ""
}

// Is makes errors.Is(err, ErrNewerVersion) work.
func (e *ParseError) Is(target error) bool { return target == ErrNewerVersion && e.newer }

const maxReported = 10

// Parse reads and validates a project file. The result is the file as
// written: unquoted versions such as 8.10 keep their text, and nothing is
// guessed or filled in.
func Parse(data []byte) (*File, error) { return parse(data, "") }

// Validate checks a File built in code with the same rules Parse applies
// (Parse calls it). The problems have no line numbers.
func (f *File) Validate() error {
	vp := validate(f)
	if len(vp) == 0 {
		return nil
	}
	pe := newParseError("", vp, nil)
	pe.newer = f.Version > CurrentVersion
	return pe
}

func newParseError(file string, vp []vproblem, lines map[string]int) *ParseError {
	pe := &ParseError{File: file}
	for _, p := range vp {
		pe.Problems = append(pe.Problems, Problem{Line: lineFor(lines, p.path), Msg: p.msg})
	}
	pe.finish()
	return pe
}

// finish orders the problems by line and caps the list.
func (e *ParseError) finish() {
	sort.SliceStable(e.Problems, func(i, j int) bool { return e.Problems[i].Line < e.Problems[j].Line })
	if len(e.Problems) > maxReported {
		more := len(e.Problems) - maxReported
		e.Problems = append(e.Problems[:maxReported], Problem{Msg: fmt.Sprintf("... and %d more", more)})
	}
}

// lineFor finds the line of the most specific known path:
// "workers[1].command" falls back to "workers[1]" and then "workers".
func lineFor(lines map[string]int, p string) int {
	for p != "" {
		if l, ok := lines[p]; ok {
			return l
		}
		cut := strings.LastIndexAny(p, ".[")
		if cut < 0 {
			break
		}
		p = p[:cut]
	}
	return 0
}

func parse(data []byte, file string) (f *File, err error) {
	fail := func(line int, format string, args ...any) (*File, error) {
		return nil, &ParseError{File: file, Problems: []Problem{{Line: line, Msg: fmt.Sprintf(format, args...)}}}
	}
	if len(data) > MaxSize {
		return fail(0, "the file is larger than %d KB, the limit for a project file", MaxSize/1024)
	}
	defer func() { // the YAML library must not be able to crash Mullion
		if r := recover(); r != nil {
			f, err = fail(0, "the YAML could not be read")
		}
	}()

	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return fail(0, "the file is empty; it needs at least `version: 1`")
		}
		return failYAML(file, data, err)
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		line := extra.Line
		if len(extra.Content) > 0 {
			line = extra.Content[0].Line
		}
		return fail(line, "only one YAML document is allowed; remove the extra `---` section")
	case !errors.Is(err, io.EOF):
		return failYAML(file, data, err)
	}
	if len(doc.Content) == 0 {
		return fail(0, "the file is empty; it needs at least `version: 1`")
	}

	d := &decoder{file: file, lines: map[string]int{}}
	f = d.root(doc.Content[0])
	if d.newer != nil {
		return nil, d.newer
	}
	if d.bomb != nil {
		return nil, &ParseError{File: file, Problems: []Problem{*d.bomb}}
	}
	if len(d.probs) == 0 {
		if vp := validate(f); len(vp) > 0 {
			pe := newParseError(file, vp, d.lines)
			return nil, pe
		}
		return f, nil
	}
	pe := &ParseError{File: file, Problems: d.probs}
	pe.finish()
	return nil, pe
}

var (
	yamlLineRE   = regexp.MustCompile(`line \d+`)
	yamlAnchorRE = regexp.MustCompile(`^unknown anchor '(.*)' referenced$`)
)

// failYAML turns a syntax error of the YAML library into a problem with
// the line where the text stops being valid.
func failYAML(file string, data []byte, err error) (*File, error) {
	line := yamlErrorLine(data, err)
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	msg = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(yamlLineRE.ReplaceAllString(msg, "")), ":"))
	if m := yamlAnchorRE.FindStringSubmatch(msg); m != nil {
		msg = fmt.Sprintf("*%s refers to an anchor that is not defined above it (write &name on the value first)", strings.Trim(show(m[1]), `"`))
	} else {
		msg = clean(msg)
	}
	switch {
	case strings.Contains(msg, "end of stream"):
		msg += " (a quote, list or block that starts near this line is never closed)"
	case strings.Contains(msg, "',' or ']'") || strings.Contains(msg, "',' or '}'"):
		msg += " (a [ ] list or { } mapping that starts near this line is never closed, or is missing a comma)"
	}
	return nil, &ParseError{File: file, Problems: []Problem{{Line: line, Msg: "not valid YAML: " + msg}}}
}

// firstYAMLError parses every document of data and returns the first
// syntax error, if any.
func firstYAMLError(data []byte) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var n yaml.Node
		if err := dec.Decode(&n); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func normYAMLError(err error) string { return yamlLineRE.ReplaceAllString(err.Error(), "line") }

// yamlErrorLine finds the line of a YAML syntax error. The library's own
// line is not dependable (it is often one too low, comes from the wrong
// place, or is missing), so the line is found by the text itself: the
// first line whose end already makes the text fail with the same error.
// Shorter prefixes parse, or fail differently (a list that is merely not
// closed yet), so a binary search over whole-line prefixes is enough.
func yamlErrorLine(data []byte, full error) int {
	want := normYAMLError(full)
	var ends []int
	for i, c := range data {
		if c == '\n' {
			ends = append(ends, i+1)
		}
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		ends = append(ends, len(data))
	}
	if len(ends) == 0 {
		return 0
	}
	lo, hi := 1, len(ends)
	for lo < hi {
		mid := (lo + hi) / 2
		if err := firstYAMLError(data[:ends[mid-1]]); err != nil && normYAMLError(err) == want {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

// ---------------------------------------------------------------------
// Decoding: YAML nodes -> File, with the position of every value.

const maxVisits = 20000 // nodes looked at, aliases included: bounds alias bombs

type decoder struct {
	file   string
	probs  []Problem
	lines  map[string]int
	visits int
	bomb   *Problem // set when the alias budget ran out; reported alone
	newer  *ParseError
}

// maxProblems stops collecting once a hostile file has produced plenty.
const maxProblems = 100

func (d *decoder) add(line int, format string, args ...any) {
	if len(d.probs) >= maxProblems {
		return
	}
	d.probs = append(d.probs, Problem{Line: line, Msg: fmt.Sprintf(format, args...)})
}

// resolve follows an alias. Every visit counts against a budget, so a
// file of nested aliases cannot make the walk explode.
func (d *decoder) resolve(n *yaml.Node) *yaml.Node {
	d.visits++
	if d.visits > maxVisits {
		return nil
	}
	for hops := 0; n != nil && n.Kind == yaml.AliasNode; hops++ {
		if hops > 8 {
			d.visits = maxVisits + 1
			return nil
		}
		n = n.Alias
	}
	return n
}

func (d *decoder) tooBig(line int) {
	if d.bomb == nil {
		d.bomb = &Problem{Line: line, Msg: "the file uses YAML aliases (or repeats keys) so heavily that reading it would take too much work; write the values out"}
	}
}

// coreTags are the only tags a value may carry explicitly.
var coreTags = map[string]bool{"!!str": true, "!!int": true, "!!float": true, "!!bool": true, "!!null": true, "!!map": true, "!!seq": true}

func (d *decoder) badTag(n *yaml.Node, label string) bool {
	if n.Style&yaml.TaggedStyle != 0 && !coreTags[n.ShortTag()] {
		d.add(n.Line, "%s uses the YAML tag %s, which is not allowed; write plain values", label, show(n.Tag))
		return true
	}
	return false
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" }

func kindName(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "a mapping"
	case yaml.SequenceNode:
		return "a list"
	}
	return "text"
}

// text reads a scalar as written. present is false for an empty or null
// value (the key counts as not set).
func (d *decoder) text(n *yaml.Node, label string) (s string, present, ok bool) {
	line := n.Line
	n = d.resolve(n)
	if n == nil {
		d.tooBig(line)
		return "", false, false
	}
	if d.badTag(n, label) {
		return "", false, false
	}
	if n.Kind != yaml.ScalarNode {
		d.add(n.Line, "%s must be text, not %s", label, kindName(n))
		return "", false, false
	}
	if isNull(n) {
		return "", false, true
	}
	if n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 && strings.HasSuffix(n.Value, "\n") && !strings.Contains(strings.TrimSuffix(n.Value, "\n"), "\n") {
		d.add(n.Line, "%s is written as a | or > block, which ends with a line break; write `>-` or `|-` (no final line break), or put the text in quotes", label)
		return "", false, false
	}
	return n.Value, true, true
}

var digitsRE = regexp.MustCompile(`^[0-9]+$`)

var uintRE = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})$`)

// integer reads a plain whole number.
func (d *decoder) integer(n *yaml.Node, label, hint string) (v int, present, ok bool) {
	line := n.Line
	n = d.resolve(n)
	if n == nil {
		d.tooBig(line)
		return 0, false, false
	}
	if n.Kind == yaml.ScalarNode && isNull(n) {
		return 0, false, true
	}
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" || !uintRE.MatchString(n.Value) {
		d.add(n.Line, "%s must be a whole number%s", label, hint)
		return 0, false, false
	}
	v, _ = strconv.Atoi(n.Value)
	return v, true, true
}

// boolean reads true or false (not yes/no/on/off).
func (d *decoder) boolean(n *yaml.Node, label string) (*bool, bool) {
	line := n.Line
	n = d.resolve(n)
	if n == nil {
		d.tooBig(line)
		return nil, false
	}
	if n.Kind == yaml.ScalarNode && isNull(n) {
		return nil, true
	}
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool" {
		d.add(n.Line, "%s must be true or false", label)
		return nil, false
	}
	var b bool
	if err := n.Decode(&b); err != nil {
		d.add(n.Line, "%s must be true or false", label)
		return nil, false
	}
	return &b, true
}

// mapping walks a mapping's pairs, rejecting duplicate, merge and
// unknown keys. For each known key it calls fn with the key's path and
// the value node. Null values (key with nothing after it) are skipped.
func (d *decoder) mapping(n *yaml.Node, path, label string, allowed []string, fn func(key string, v *yaml.Node)) {
	line := n.Line
	n = d.resolve(n)
	if n == nil {
		d.tooBig(line)
		return
	}
	if d.badTag(n, label) {
		return
	}
	if n.Kind != yaml.MappingNode {
		d.add(n.Line, "%s must be a mapping of keys (%s), not %s", label, strings.Join(allowed, ", "), kindName(n))
		return
	}
	seen := map[string]int{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		kn, vn := n.Content[i], n.Content[i+1]
		if d.visits++; d.visits > maxVisits { // every pair counts, even an unknown key
			d.tooBig(kn.Line)
			return
		}
		if d.badTag(kn, "a key in "+label) {
			continue
		}
		if kn.Kind != yaml.ScalarNode || kn.ShortTag() == "!!merge" || kn.Tag == "!!merge" {
			if kn.Kind == yaml.ScalarNode {
				d.add(kn.Line, "YAML merge keys (<<) are not allowed in %s; write the keys out", label)
			} else {
				d.add(kn.Line, "a key in %s must be a plain word, not %s", label, kindName(kn))
			}
			continue
		}
		k := kn.Value
		if first, dup := seen[k]; dup {
			d.add(kn.Line, "duplicate key %s (first written on line %d)", show(k), first)
			continue
		}
		seen[k] = kn.Line
		known := false
		for _, a := range allowed {
			if a == k {
				known = true
			}
		}
		if !known {
			d.add(kn.Line, "unknown key %s (allowed: %s)", show(k), strings.Join(allowed, ", "))
			continue
		}
		p := k
		if path != "" {
			p = path + "." + k
		}
		d.lines[p] = kn.Line
		if r := d.resolve(vn); r != nil && isNull(r) {
			continue
		}
		fn(p, vn)
	}
}

// list returns a sequence's entries; the file's null means no entries.
func (d *decoder) list(n *yaml.Node, label string) ([]*yaml.Node, bool) {
	line := n.Line
	n = d.resolve(n)
	if n == nil {
		d.tooBig(line)
		return nil, false
	}
	if d.badTag(n, label) {
		return nil, false
	}
	if n.Kind != yaml.SequenceNode {
		d.add(n.Line, "%s must be a list, like [a, b] or one \"- item\" per line, not %s", label, kindName(n))
		return nil, false
	}
	return n.Content, true
}

var topKeys = []string{"version", "name", "type", "php", "node", "server", "octane", "https", "domains", "build_dir", "database", "services", "workers", "setup"}

func (d *decoder) root(n *yaml.Node) *File {
	n = d.resolve(n)
	if n == nil || (n.Kind == yaml.ScalarNode && isNull(n)) {
		d.add(0, "the file is empty; it needs at least `version: 1`")
		return nil
	}
	if n.Kind != yaml.MappingNode {
		d.add(n.Line, "the file must be a mapping of keys (version: 1, name: shop, ...), not %s", kindName(n))
		return nil
	}
	if d.checkNewer(n) {
		return nil
	}
	f := &File{}
	hasVersion := false
	d.mapping(n, "", "the file", topKeys, func(p string, v *yaml.Node) {
		switch p {
		case "version":
			if x, present, ok := d.integer(v, "version", " (this Mullion reads version 1, written without quotes)"); ok && present {
				if x == 0 {
					d.add(d.lines[p], "version 0 is not valid; this Mullion reads version %d (start the file with `version: 1`)", CurrentVersion)
				}
				f.Version, hasVersion = x, true
			}
		case "name":
			f.Name = d.str(v, "name")
		case "type":
			f.Type = d.str(v, "type")
		case "php":
			f.PHP = d.str(v, "php")
		case "node":
			f.Node = d.str(v, "node")
		case "server":
			f.Server = d.str(v, "server")
		case "octane":
			d.octane(v, f)
		case "https":
			if b, ok := d.boolean(v, "https"); ok {
				f.HTTPS = b
			}
		case "domains":
			f.Domains = d.strList(v, "domains", "domains entry")
		case "build_dir":
			f.BuildDir = d.str(v, "build_dir")
		case "database":
			d.database(v, f)
		case "services":
			f.Services = d.strList(v, "services", "services entry")
		case "workers":
			d.workers(v, f)
		case "setup":
			f.Setup = d.strList(v, "setup", "setup command")
		}
	})
	if !hasVersion && !d.hasProblemAt("version") {
		d.add(n.Line, "version is missing; start the file with `version: 1`")
	}
	return f
}

func (d *decoder) hasProblemAt(path string) bool {
	line, ok := d.lines[path]
	if !ok {
		return false
	}
	for _, p := range d.probs {
		if p.Line == line {
			return true
		}
	}
	return false
}

// checkNewer looks at the version first: a file written for a newer
// Mullion may use keys this one does not know, so only the version is
// worth reporting.
func (d *decoder) checkNewer(n *yaml.Node) bool {
	for i := 0; i+1 < len(n.Content); i += 2 {
		kn, vn := n.Content[i], n.Content[i+1]
		if kn.Kind != yaml.ScalarNode || kn.Value != "version" {
			continue
		}
		if vn.Kind == yaml.ScalarNode && vn.ShortTag() == "!!int" && digitsRE.MatchString(vn.Value) {
			if v, err := strconv.Atoi(vn.Value); err != nil || v > CurrentVersion {
				d.newer = &ParseError{File: d.file, newer: true, Problems: []Problem{{Line: kn.Line, Msg: fmt.Sprintf(
					"needs a newer Mullion: this file is version %s and this Mullion reads up to version %d (run `mullion upgrade`)",
					clean(vn.Value), CurrentVersion)}}}
				return true
			}
		}
	}
	return false
}

func (d *decoder) str(n *yaml.Node, label string) string {
	s, _, _ := d.text(n, label)
	return s
}

// strList reads a list of texts. A null entry becomes "", which
// validation reports as empty.
func (d *decoder) strList(n *yaml.Node, label, entry string) []string {
	items, ok := d.list(n, label)
	if !ok {
		return nil
	}
	var out []string
	for i, it := range items {
		d.lines[fmt.Sprintf("%s[%d]", label, i)] = it.Line
		s, _, _ := d.text(it, fmt.Sprintf("%s %d", entry, i+1))
		out = append(out, s) // on a bad entry s is "" and the problem is recorded
	}
	return out
}

func (d *decoder) octane(n *yaml.Node, f *File) {
	o := &Octane{}
	f.Octane = o
	d.mapping(n, "octane", "octane", []string{"workers", "watch"}, func(p string, v *yaml.Node) {
		switch p {
		case "octane.workers":
			if x, present, ok := d.integer(v, "octane workers", " from 1 to 64"); ok && present {
				if x < 1 || x > 64 {
					d.add(v.Line, "octane workers is %d; it must be a whole number from 1 to 64", x)
				}
				o.Workers = x
			}
		case "octane.watch":
			if b, ok := d.boolean(v, "octane watch"); ok {
				o.Watch = b
			}
		}
	})
}

func (d *decoder) database(n *yaml.Node, f *File) {
	db := &Database{}
	f.Database = db
	d.mapping(n, "database", "database", []string{"engine", "version", "name"}, func(p string, v *yaml.Node) {
		switch p {
		case "database.engine":
			db.Engine = d.str(v, "database engine")
		case "database.version":
			db.Version = d.str(v, "database version")
		case "database.name":
			db.Name = d.str(v, "database name")
		}
	})
}

func (d *decoder) workers(n *yaml.Node, f *File) {
	items, ok := d.list(n, "workers")
	if !ok {
		return
	}
	for i, it := range items {
		base := fmt.Sprintf("workers[%d]", i)
		d.lines[base] = it.Line
		w := Worker{}
		d.mapping(it, base, fmt.Sprintf("worker %d", i+1), []string{"name", "command", "autostart"}, func(p string, v *yaml.Node) {
			switch strings.TrimPrefix(p, base+".") {
			case "name":
				w.Name = d.str(v, fmt.Sprintf("worker %d name", i+1))
			case "command":
				w.Command = d.str(v, fmt.Sprintf("worker %d command", i+1))
			case "autostart":
				if b, ok := d.boolean(v, fmt.Sprintf("worker %d autostart", i+1)); ok && b != nil {
					w.AutoStart = *b
				}
			}
		})
		f.Workers = append(f.Workers, w)
	}
}

// ---------------------------------------------------------------------
// Validation: the rules for a File, shared by Parse and Validate.

type vproblem struct {
	path string // where the value was written, for the line lookup
	msg  string
}

var (
	versionRE = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,4}){0,2}$`)
	// Database names follow what each engine's own package accepts when it
	// creates a database (internal/mysql, postgres, mongodb, mssql), so a
	// name that is valid here is not refused later. An unknown engine is
	// reported on its own; the loosest rule applies meanwhile.
	dbNameRE = map[string]*regexp.Regexp{
		"mysql":     regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`),
		"postgres":  regexp.MustCompile(`^[A-Za-z0-9_]{1,63}$`),
		"mongodb":   regexp.MustCompile(`^[A-Za-z0-9_-]{1,63}$`),
		"sqlserver": regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_\-$@#]{0,127}$`),
	}
	dbNameAnyRE = regexp.MustCompile(`^[A-Za-z0-9_$@#-]{1,128}$`)
)

type validator struct{ probs []vproblem }

func (v *validator) add(path, format string, args ...any) {
	v.probs = append(v.probs, vproblem{path, fmt.Sprintf(format, args...)})
}

func validate(f *File) []vproblem {
	v := &validator{}
	if f == nil {
		v.add("", "the file is empty; it needs at least `version: 1`")
		return v.probs
	}
	switch {
	case f.Version == 0:
		v.add("version", "version is missing; start the file with `version: 1`")
	case f.Version > CurrentVersion:
		v.add("version", "needs a newer Mullion: this file is version %d and this Mullion reads up to version %d (run `mullion upgrade`)", f.Version, CurrentVersion)
	case f.Version != CurrentVersion:
		v.add("version", "version %d is not valid; this Mullion reads version %d", f.Version, CurrentVersion)
	}

	if v.plain("name", "name", f.Name) && f.Name != "" && !config.ValidDNSLabel(f.Name) {
		v.add("name", "name %s is not a valid site name; use lowercase letters, digits and dashes (at most 63, not starting or ending with a dash), like \"my-shop\"", show(f.Name))
	}
	v.oneOf("type", "type", f.Type, Types)
	v.oneOf("server", "server", f.Server, Servers)
	v.version("php", "php", f.PHP)
	v.version("node", "node", f.Node)

	if f.Octane != nil {
		if f.Server != "octane" {
			have := "no server is set"
			if f.Server != "" {
				have = "the server is " + show(f.Server)
			}
			v.add("octane", "octane settings only apply with server: octane (%s); add `server: octane` or remove the octane block", have)
		}
		if w := f.Octane.Workers; w != 0 && (w < 1 || w > 64) {
			v.add("octane.workers", "octane workers is %d; it must be a whole number from 1 to 64", w)
		}
	}

	v.domains(f.Domains)
	v.buildDir(f.BuildDir)
	if db := f.Database; db != nil {
		v.database(db)
	}
	v.services(f.Services)
	v.workers(f.Workers)
	v.setup(f.Setup)
	return v.probs
}

// plain reports whether s is free of control characters, adding a
// problem when it is not. Tabs are not allowed in plain values.
func (v *validator) plain(path, label, s string) bool {
	if msg := badText(s, false); msg != "" {
		v.add(path, "%s %s", label, msg)
		return false
	}
	return true
}

func (v *validator) oneOf(path, label, s string, allowed []string) {
	if !v.plain(path, label, s) || s == "" {
		return
	}
	for _, a := range allowed {
		if s == a {
			return
		}
	}
	v.add(path, "%s %s is not supported; use %s", label, show(s), orList(allowed))
}

func (v *validator) version(path, label, s string) {
	if !v.plain(path, label, s) || s == "" {
		return
	}
	if !versionRE.MatchString(s) {
		v.add(path, "%s %s is not a version; write a branch like \"8.4\" or a full version like \"8.4.27\"", label, show(s))
	}
}

func (v *validator) domains(ds []string) {
	if len(ds) > MaxDomains {
		v.add("domains", "domains lists %d entries; the limit is %d", len(ds), MaxDomains)
		return
	}
	seen := map[string]bool{}
	for i, d := range ds {
		path := fmt.Sprintf("domains[%d]", i)
		label := fmt.Sprintf("domains entry %d", i+1)
		if !v.plain(path, label, d) {
			continue
		}
		norm, err := config.NormalizeAlias(d, "")
		switch {
		case err != nil:
			v.add(path, "%s: %s", label, clean(err.Error()))
		case norm != d:
			v.add(path, "%s %s should be written %s", label, show(d), show(norm))
		case seen[d]:
			v.add(path, "domains lists %s twice", show(d))
		}
		seen[d] = true
	}
}

func (v *validator) buildDir(s string) {
	if !v.plain("build_dir", "build_dir", s) || s == "" {
		return
	}
	if msg := buildDirIssue(s); msg != "" {
		v.add("build_dir", "%s", msg)
	}
}

// buildDirIssue says what is wrong with a build folder, or returns "".
func buildDirIssue(s string) string {
	switch {
	case strings.Contains(s, `\`):
		msg := fmt.Sprintf("build_dir %s uses backslashes; write it with forward slashes", show(s))
		if alt := strings.ReplaceAll(s, `\`, "/"); buildDirIssue(alt) == "" {
			msg += fmt.Sprintf(", like %s", show(alt))
		} else {
			msg += ", as a folder inside the project like \"dist\" or \"web/dist\""
		}
		return msg
	case strings.HasPrefix(s, "/") || strings.Contains(s, ":"):
		return fmt.Sprintf("build_dir %s must be a folder inside the project, written relative to it, like \"dist\" (no leading /, no drive letter)", show(s))
	case strings.ContainsAny(s, "<>\"|?*"):
		return fmt.Sprintf("build_dir %s contains characters that are not allowed in a folder name (< > \" | ? *)", show(s))
	case len(s) > maxBuildDir:
		return fmt.Sprintf("build_dir is %d characters long; the limit is %d", len(s), maxBuildDir)
	}
	bad := path.Clean(s) != s || s == "."
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			bad = true
		}
		if windowsDevice(seg) {
			return fmt.Sprintf("build_dir %s uses %s, a reserved device name on Windows; pick another folder name", show(s), show(seg))
		}
	}
	if bad {
		return fmt.Sprintf("build_dir %s must stay inside the project and be written plainly: no .., ./, //, trailing / or trailing dots; like \"dist\" or \"web/dist\"", show(s))
	}
	return ""
}

// windowsDevice reports whether a path segment is a reserved Windows
// device name (CON, NUL, COM1 ..., with or without an extension).
func windowsDevice(seg string) bool {
	base := seg
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	r := []rune(base)
	if len(r) == 4 && (string(r[:3]) == "COM" || string(r[:3]) == "LPT") {
		return (r[3] >= '0' && r[3] <= '9') || r[3] == '\u00b9' || r[3] == '\u00b2' || r[3] == '\u00b3'
	}
	return false
}

func (v *validator) database(db *Database) {
	if !v.plain("database.engine", "database engine", db.Engine) {
		return
	}
	if db.Engine == "" {
		v.add("database", "database needs an engine: %s", orList(Engines))
	} else {
		v.oneOf("database.engine", "database engine", db.Engine, Engines)
	}
	v.version("database.version", "database version", db.Version)
	if v.plain("database.name", "database name", db.Name) && db.Name != "" {
		re, known := dbNameRE[db.Engine]
		if !known {
			re = dbNameAnyRE
		}
		if !re.MatchString(db.Name) {
			v.add("database.name", "database name %s is not allowed for %s; use %s", show(db.Name), engineLabel(db.Engine), dbNameHelp[db.Engine])
		}
	}
}

var dbNameHelp = map[string]string{
	"mysql":     "letters, digits, underscores and dashes, up to 64 characters",
	"postgres":  "letters, digits and underscores, up to 63 characters",
	"mongodb":   "letters, digits, underscores and dashes, up to 63 characters",
	"sqlserver": "a letter or underscore, then letters, digits and _ - $ @ #, up to 128 characters",
	"":          "letters, digits, underscores and dashes",
}

func engineLabel(e string) string {
	if e == "" {
		return "a database"
	}
	return e
}

func (v *validator) services(ss []string) {
	seen := map[string]bool{}
	for i, s := range ss {
		path := fmt.Sprintf("services[%d]", i)
		label := fmt.Sprintf("services entry %d", i+1)
		if !v.plain(path, label, s) {
			continue
		}
		ok := false
		for _, a := range ServiceChoices {
			ok = ok || a == s
		}
		switch {
		case !ok:
			v.add(path, "service %s is not available; use %s", show(s), orList(ServiceChoices))
		case seen[s]:
			v.add(path, "services lists %s twice", show(s))
		}
		seen[s] = true
	}
}

func (v *validator) workers(ws []Worker) {
	if len(ws) > MaxWorkers {
		v.add("workers", "workers lists %d entries; the limit is %d", len(ws), MaxWorkers)
		return
	}
	names := map[string]int{}
	for i, w := range ws {
		base := fmt.Sprintf("workers[%d]", i)
		nameLabel := fmt.Sprintf("worker %d name", i+1)
		if v.plain(base+".name", nameLabel, w.Name) {
			switch {
			case strings.TrimSpace(w.Name) == "":
				v.add(base+".name", "worker %d needs a name", i+1)
			case w.Name != strings.TrimSpace(w.Name):
				v.add(base+".name", "%s has spaces at the start or end; Mullion trims them, so remove them", nameLabel)
			case utf8.RuneCountInString(w.Name) > maxNameLen:
				v.add(base+".name", "%s is %d characters long; the limit is %d", nameLabel, utf8.RuneCountInString(w.Name), maxNameLen)
			default:
				key := strings.ToLower(w.Name)
				if first, dup := names[key]; dup {
					v.add(base+".name", "worker name %s is used twice (workers %d and %d); names must be unique", show(w.Name), first, i+1)
				}
				names[key] = i + 1
			}
		}
		v.command(base+".command", fmt.Sprintf("worker %d command", i+1), w.Command, true)
	}
}

func (v *validator) setup(cs []string) {
	if len(cs) > MaxSetup {
		v.add("setup", "setup lists %d commands; the limit is %d", len(cs), MaxSetup)
		return
	}
	for i, c := range cs {
		v.command(fmt.Sprintf("setup[%d]", i), fmt.Sprintf("setup command %d", i+1), c, false)
	}
}

// command checks a line of shell: one line of plain text, which a person
// can read in full in the plan before approving it.
// With trimmed set the command must not start or end with a space, since
// Mullion trims a worker's command and the file should say what is stored.
func (v *validator) command(path, label, c string, trimmed bool) {
	if msg := badText(c, true); msg != "" {
		v.add(path, "%s %s", label, msg)
		return
	}
	switch {
	case strings.TrimSpace(c) == "":
		v.add(path, "%s is empty", label)
	case trimmed && c != strings.TrimSpace(c):
		v.add(path, "%s has spaces at the start or end; Mullion trims them, so remove them", label)
	case len(c) > MaxCommand:
		v.add(path, "%s is %d bytes long; the limit is %d", label, len(c), MaxCommand)
	}
}
