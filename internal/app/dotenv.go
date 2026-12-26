package app

// Creating a project's .env for `mullion up`: copied from the project's
// .env.example (which comes from a cloned repository, so it is read only
// when it is a regular file inside the project), with the connection
// values for this machine set in place. An existing .env is never
// written. Reading .env files reuses the Redis switch's parser
// (redis.ParseEnv), so what is written here reads back the same there.

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Limits for reading the project's own files: most are a few KB; a real
// composer.lock passes 1 MB; .nvmrc holds one version.
const (
	maxProjectText  = 1 << 20
	maxComposerLock = 20 << 20
	maxNvmrc        = 1 << 10
)

// envPlainRe is what a .env value may hold without quotes, for Laravel's
// dotenv and the others alike.
var envPlainRe = regexp.MustCompile(`^[A-Za-z0-9_./:@+=,-]+$`)

// envQuote renders a value for a KEY=value line so that it reads back as
// itself: bare when it is plain, in single quotes (taken literally, no
// ${VAR} expansion) when it has no single quote, else in double quotes
// with \ and " escaped. Control characters and line breaks are refused:
// they would end the line or hide part of it.
func envQuote(v string) (string, error) {
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("a .env value can't hold the control character U+%04X", r)
		}
	}
	switch {
	case v == "":
		return "", nil
	case envPlainRe.MatchString(v):
		return v, nil
	case !strings.Contains(v, "'"):
		return "'" + v + "'", nil
	case strings.Contains(v, "${"):
		return "", errors.New("a .env value with both ' and ${ can't be written safely")
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`, nil
}

// envLineKey is the key a .env line assigns ("" for comments, blank lines
// and anything else), with or without "export ".
func envLineKey(line string) string {
	l := strings.TrimSpace(strings.TrimRight(line, "\r"))
	if l == "" || strings.HasPrefix(l, "#") {
		return ""
	}
	l = strings.TrimPrefix(l, "export ")
	key, _, ok := strings.Cut(l, "=")
	key = strings.TrimSpace(key)
	if !ok || key == "" || strings.ContainsAny(key, " \t") {
		return ""
	}
	return key
}

// setEnvValues sets each key of want in a .env text: the key's last
// assignment (the one that wins) is replaced in place, keeping an
// "export "; keys the text lacks are appended under one comment. Every
// other line, comments included, is kept as it is.
func setEnvValues(text string, want [][2]string) (string, error) {
	lines := strings.Split(text, "\n")
	last := map[string]int{}
	for i, line := range lines {
		if k := envLineKey(line); k != "" {
			last[k] = i
		}
	}
	var added []string
	for _, kv := range want {
		q, err := envQuote(kv[1])
		if err != nil {
			return "", fmt.Errorf("%s: %w", kv[0], err)
		}
		line := kv[0] + "=" + q
		if i, ok := last[kv[0]]; ok {
			if strings.HasPrefix(strings.TrimSpace(lines[i]), "export ") {
				line = "export " + line
			}
			lines[i] = line
			continue
		}
		added = append(added, line)
	}
	out := strings.Join(lines, "\n")
	if len(added) > 0 {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		if out != "" && !strings.HasSuffix(out, "\n\n") {
			out += "\n"
		}
		out += "# Added by Mullion\n" + strings.Join(added, "\n") + "\n"
	}
	return out, nil
}

// insideDir reports whether path is dir or below it (both resolved
// already).
func insideDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// resolveInProject resolves rel under the project folder dir, symlinks
// included, and refuses a result outside the (resolved) folder.
func resolveInProject(dir, rel string) (string, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(filepath.Join(dir, rel))
	if err != nil {
		return "", err
	}
	if !insideDir(real, root) {
		return "", fmt.Errorf("%s is a link to a place outside the project", filepath.ToSlash(rel))
	}
	return real, nil
}

// readEnvExample reads the project's .env.example: a regular file inside
// the project (a link to one inside is fine), at most 1 MB. The error is
// os.ErrNotExist (test with os.IsNotExist) when there is none.
func readEnvExample(dir string) ([]byte, error) {
	return readProjectText(dir, ".env.example", maxProjectText)
}

// readProjectText reads one of the project's own files (.env,
// .env.example, composer.json): it must be a regular file inside the
// project — a link to another place, a device (/dev/zero) or a pipe is
// refused — and at most limit bytes. The error is os.ErrNotExist when
// the file isn't there.
func readProjectText(dir, name string, limit int64) ([]byte, error) {
	if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
		return nil, err
	}
	real, err := resolveInProject(dir, name)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%s is a link to nothing", name)
		}
		return nil, err
	}
	// Checked before opening: opening a pipe would wait for a writer.
	if st, err := os.Stat(real); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	f, err := os.Open(real)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d KB", name, limit>>10)
	}
	return data, nil
}

// readBoundedFile reads a regular file (links followed, as they always
// were for .nvmrc and composer.lock in a monorepo) of at most limit
// bytes; a pipe or device is refused before it is opened.
func readBoundedFile(path string, limit int64) ([]byte, error) {
	if st, err := os.Stat(path); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d KB", filepath.Base(path), limit>>10)
	}
	return data, nil
}

// envPresent reports whether the project has a .env in any form — a
// dangling link counts: it is never written through.
func envPresent(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".env"))
	return err == nil
}

// createEnvFile writes a new .env readable by the user only. It fails
// when anything named .env exists already (O_EXCL does not follow a
// link), so an existing file is never replaced.
func createEnvFile(dir string, data []byte) error {
	path := filepath.Join(dir, ".env")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("a .env appeared meanwhile; it is left as it is")
		}
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// newAppKey is a Laravel APP_KEY, as `php artisan key:generate` makes it
// for the default cipher (AES-256-CBC): 32 random bytes, base64.
func newAppKey() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	return "base64:" + base64.StdEncoding.EncodeToString(b)
}
