package frankenphp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"pm/internal/archive"
	"pm/internal/pmdir"
	"pm/internal/proc"
)

// Install downloads rel into <FrankenDir>/<id> (rel.ID, or rel.Tag when
// it is empty), checking the asset's
// published SHA-256 while it streams. Everything happens in a fresh
// <FrankenDir>/.<id>-* folder (one per call, so concurrent installs
// don't clash) and is renamed into place only once verified, so an
// interrupted or corrupt download never looks installed. The embedded
// PHP version is cached next to the binary (see CachedPHPVersion).
//
// The Windows zip has frankenphp.exe at its root next to the PHP DLLs
// and ext/ folder, so it is extracted as is. The macOS asset is the bare
// binary.
//
// Callers must stop any running server for the build before reinstalling
// it: an existing <id> folder is replaced, and Windows locks a running
// frankenphp.exe.
func Install(ctx context.Context, paths pmdir.Paths, rel Release, progress func(string)) (err error) {
	id := rel.ID
	if id == "" {
		id = rel.Tag
	}
	if !validID(id) {
		return fmt.Errorf("unexpected FrankenPHP build %q", id)
	}
	tag := rel.Tag // for messages
	if tag == "" {
		tag, _, _ = parseID(id)
	}
	want, ok := strings.CutPrefix(rel.Asset.Digest, "sha256:")
	if !ok || want == "" {
		return fmt.Errorf("FrankenPHP %s has no published SHA-256, so the download cannot be verified", id)
	}
	if progress == nil {
		progress = func(string) {}
	}

	final := filepath.Join(paths.FrankenDir(), id)
	if err := os.MkdirAll(paths.FrankenDir(), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(paths.FrankenDir(), "."+id+"-*")
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil { // MkdirTemp makes it 0700
		os.RemoveAll(tmp)
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(tmp)
		}
	}()

	var details []string
	if rel.PHP != "" {
		details = append(details, "PHP "+rel.PHP)
	}
	if rel.Asset.Size > 0 {
		details = append(details, humanBytes(rel.Asset.Size))
	}
	if len(details) > 0 {
		progress(fmt.Sprintf("Downloading FrankenPHP %s (%s)…", tag, strings.Join(details, ", ")))
	} else {
		progress(fmt.Sprintf("Downloading FrankenPHP %s…", tag))
	}

	isZip := strings.HasSuffix(strings.ToLower(rel.Asset.Name), ".zip")
	dest := filepath.Join(tmp, pmdir.ExeName("frankenphp"))
	if isZip {
		dest = filepath.Join(tmp, "download.zip")
	}
	if err := download(ctx, rel.Asset.URL, dest, want); err != nil {
		return err
	}
	if isZip {
		progress("Unpacking FrankenPHP " + tag + "…")
		if err := archive.ExtractZip(dest, tmp); err != nil {
			return fmt.Errorf("unpacking FrankenPHP %s: %w", tag, err)
		}
		if err := os.Remove(dest); err != nil {
			return err
		}
	}
	bin := filepath.Join(tmp, pmdir.ExeName("frankenphp"))
	if st, serr := os.Stat(bin); serr != nil || st.IsDir() {
		return fmt.Errorf("the FrankenPHP %s download does not contain %s", tag, pmdir.ExeName("frankenphp"))
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		return err
	}
	// Best effort: without it the version is read on first use instead.
	if v, verr := PHPVersion(bin); verr == nil {
		_ = os.WriteFile(filepath.Join(tmp, phpVersionFile), []byte(v+"\n"), 0o644)
	}

	if err := os.RemoveAll(final); err != nil {
		return err
	}
	return os.Rename(tmp, final)
}

// download streams url into dest and checks its SHA-256 (hex).
func download(ctx context.Context, url, dest, wantSum string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("downloading FrankenPHP: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading FrankenPHP: HTTP %s", resp.Status)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("downloading FrankenPHP: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, wantSum) {
		return fmt.Errorf("checksum mismatch for the FrankenPHP download (got %s, want %s) — the download is corrupt or was tampered with", got, wantSum)
	}
	return nil
}

// Installed lists the installed build ids (see BuildID), newest tag
// first and, within a tag, the higher PHP first.
func Installed(paths pmdir.Paths) []string {
	entries, err := os.ReadDir(paths.FrankenDir())
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if !e.IsDir() || !validID(e.Name()) {
			continue
		}
		if st, err := os.Stat(Binary(paths, e.Name())); err != nil || st.IsDir() {
			continue
		}
		ids = append(ids, e.Name())
	}
	sort.Slice(ids, func(i, j int) bool { return newerID(ids[i], ids[j]) })
	return ids
}

// Binary is the path of the frankenphp executable of an installed build.
func Binary(paths pmdir.Paths, id string) string {
	return filepath.Join(paths.FrankenDir(), id, pmdir.ExeName("frankenphp"))
}

// phpVersionRe finds "PHP 8.6.0" in `frankenphp -v`'s line:
//
//	FrankenPHP v1.14.0 PHP 8.6.0 Caddy v2.11.9 h1:…
//
// The leading \b keeps "FrankenPHP" from matching.
var phpVersionRe = regexp.MustCompile(`\bPHP (\d+\.\d+\.\d+)`)

// PHPVersion asks a FrankenPHP binary which PHP it embeds. PHPRC and
// PHP_INI_SCAN_DIR are dropped: the binary honors them, and Mullion's
// own (set for the shared PHP) would make it load extensions built for
// another PHP.
func PHPVersion(bin string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-v")
	proc.HideConsole(cmd) // no console window flashing up on Windows
	cmd.Env = withoutPHPIni(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("running %s -v: %w", bin, err)
	}
	m := phpVersionRe.FindSubmatch(out)
	if m == nil {
		return "", fmt.Errorf("no PHP version in the output of %s -v: %q", bin, strings.TrimSpace(string(out)))
	}
	return string(m[1]), nil
}

// phpVersionFile caches PHPVersion in a build's folder.
const phpVersionFile = "php-version"

// CachedPHPVersion is the PHP an installed build embeds, read from the
// php-version file Install writes. Without one (an older install) it
// runs the binary once and writes the file.
func CachedPHPVersion(paths pmdir.Paths, id string) (string, error) {
	if !validID(id) {
		return "", fmt.Errorf("unexpected FrankenPHP build %q", id)
	}
	cache := filepath.Join(paths.FrankenDir(), id, phpVersionFile)
	if v := readString(cache); v != "" {
		return v, nil
	}
	v, err := PHPVersion(Binary(paths, id))
	if err != nil {
		return "", err
	}
	_ = os.WriteFile(cache, []byte(v+"\n"), 0o644)
	return v, nil
}

// Remove deletes an installed build's folder. Callers make sure no server
// runs it.
func Remove(paths pmdir.Paths, id string) error {
	if !validID(id) {
		return fmt.Errorf("unexpected FrankenPHP build %q", id)
	}
	return os.RemoveAll(filepath.Join(paths.FrankenDir(), id))
}

func withoutPHPIni(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(k, "PHPRC") || strings.EqualFold(k, "PHP_INI_SCAN_DIR") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// humanBytes matches the MB/GB formatting used elsewhere in Mullion's
// progress messages (internal/app.HumanBytes; not imported to keep this
// package free of that dependency).
func humanBytes(n int64) string {
	if n >= 1e9 {
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}
