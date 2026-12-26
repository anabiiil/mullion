package projectfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	if _, err := Find(dir); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty dir: %v", err)
	}
	write(t, filepath.Join(dir, "mullion.yaml"), "version: 1\n")
	p, err := Find(dir)
	if err != nil || filepath.Base(p) != "mullion.yaml" || filepath.Dir(p) != dir {
		t.Fatalf("yaml: %q %v", p, err)
	}
	write(t, filepath.Join(dir, "mullion.yml"), "version: 1\n")
	_, err = Find(dir)
	if err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "mullion.yml") || !strings.Contains(err.Error(), "mullion.yaml") {
		t.Fatalf("both: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "mullion.yaml")); err != nil {
		t.Fatal(err)
	}
	p, err = Find(dir)
	if err != nil || filepath.Base(p) != "mullion.yml" {
		t.Fatalf("yml: %q %v", p, err)
	}
}

func TestFindRefusesNonRegular(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "mullion.yml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(dir); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("directory named mullion.yml: %v", err)
	}
}

func TestFindSymlinks(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	outside := filepath.Join(root, "elsewhere")
	for _, d := range []string{dir, filepath.Join(dir, "docs"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(dir, "docs", "real.yml"), "version: 1\nname: inside\n")
	write(t, filepath.Join(outside, "evil.yml"), "version: 1\nname: outside\n")

	link := filepath.Join(dir, "mullion.yml")
	if err := os.Symlink(filepath.Join("docs", "real.yml"), link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("no symlink privilege")
		}
		t.Fatal(err)
	}
	f, raw, err := Load(dir)
	if err != nil || f.Name != "inside" || len(raw) == 0 {
		t.Fatalf("symlink inside the project: %+v %v", f, err)
	}

	os.Remove(link)
	if err := os.Symlink(filepath.Join(outside, "evil.yml"), link); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(dir); err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("symlink leaving the project: %v", err)
	}
	if f, _, err := Load(dir); err == nil || f != nil {
		t.Fatalf("Load followed a symlink out: %+v %v", f, err)
	}

	os.Remove(link)
	if err := os.Symlink(filepath.Join(dir, "gone.yml"), link); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(dir); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("dangling symlink: %v", err)
	}

	// Names that come from the repository must not reach the terminal raw:
	// a link whose target spells an escape sequence.
	os.Remove(link)
	hostile := filepath.Join(dir, "gone\x1b[2J\u202e.yml")
	if err := os.Symlink(hostile, link); err != nil {
		t.Fatal(err)
	}
	_, err = Find(dir)
	if err == nil {
		t.Fatal("dangling hostile link accepted")
	}
	assertPrintable(t, err.Error(), false)
	os.Remove(link)
	evil := filepath.Join(outside, "evil\x1b[2J\u202e.yml")
	if runtime.GOOS == "windows" {
		evil = filepath.Join(outside, "evil\u202e.yml") // file names can't hold control characters there
	}
	if err := os.Symlink(evil, link); err != nil {
		t.Fatal(err)
	}
	write(t, evil, "version: 1\n")
	_, err = Find(dir)
	if err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("hostile link out of the project: %v", err)
	}
	assertPrintable(t, err.Error(), false)
}

func TestFindSymlinkedProjectDirIsFine(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(real, "mullion.yml"), "version: 1\n")
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("no symlink privilege")
		}
		t.Fatal(err)
	}
	if _, _, err := Load(link); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if f, raw, err := Load(dir); !errors.Is(err, ErrNotFound) || f != nil || raw != nil {
		t.Fatalf("none: %+v %q %v", f, raw, err)
	}
	src := "version: 1\nname: shop\n"
	write(t, filepath.Join(dir, "mullion.yml"), src)
	f, raw, err := Load(dir)
	if err != nil || f.Name != "shop" || string(raw) != src {
		t.Fatalf("%+v %q %v", f, raw, err)
	}
}

func TestLoadErrorNamesTheFile(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "mullion.yaml"), "version: 1\nbogus: 1\n")
	f, raw, err := Load(dir)
	if err == nil || f != nil {
		t.Fatalf("%+v %v", f, err)
	}
	if !strings.Contains(err.Error(), "mullion.yaml") || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("error %q", err)
	}
	if string(raw) != "version: 1\nbogus: 1\n" {
		t.Fatalf("raw bytes not returned with a parse error: %q", raw)
	}
}

func TestLoadSizeLimit(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "mullion.yml"), "version: 1\n# "+strings.Repeat("x", MaxSize)+"\n")
	_, _, err := Load(dir)
	expectError(t, err, 0, "256 KB")
}

// assertPrintable fails when s carries a character the file itself may
// not contain (a newline is fine when multiline is set).
func assertPrintable(t *testing.T, s string, multiline bool) {
	t.Helper()
	for _, r := range s {
		if r == '\n' && multiline {
			continue
		}
		if classify(r) != allowed {
			t.Errorf("text carries %U: %q", r, s)
			return
		}
	}
}
