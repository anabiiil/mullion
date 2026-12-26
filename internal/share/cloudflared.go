package share

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"pm/internal/archive"
	"pm/internal/pmdir"
)

// releasesAPI is cloudflared's latest GitHub release. A variable so
// tests can point it at an httptest server.
var releasesAPI = "https://api.github.com/repos/cloudflare/cloudflared/releases/latest"

var httpClient = &http.Client{Timeout: 15 * time.Minute}

// maxDownload caps the download (cloudflared is ~40 MB).
const maxDownload = 300 << 20

// cloudflaredAsset is the release file for a platform.
func cloudflaredAsset(goos, goarch string) (string, error) {
	switch {
	case goos == "darwin" && (goarch == "arm64" || goarch == "amd64"):
		return "cloudflared-darwin-" + goarch + ".tgz", nil
	case goos == "windows" && goarch == "amd64":
		return "cloudflared-windows-amd64.exe", nil
	}
	return "", fmt.Errorf("sharing is not available on %s/%s: cloudflared has no build Mullion can use", goos, goarch)
}

func cloudflaredPath(paths pmdir.Paths, goos string) string {
	name := "cloudflared"
	if goos == "windows" {
		name += ".exe"
	}
	return filepath.Join(paths.CloudflaredDir(), name)
}

// EnsureCloudflared returns Mullion's own cloudflared, downloading it on
// first use from Cloudflare's GitHub releases into <Home>/cloudflared.
// The download is checked against the SHA-256 digest GitHub publishes
// for the asset before it is unpacked, and is renamed into place only
// once verified, so a broken or tampered download never looks installed.
// When the binary is there already, no network call is made.
func EnsureCloudflared(ctx context.Context, paths pmdir.Paths, progress func(string)) (string, error) {
	return ensureCloudflared(ctx, paths, runtime.GOOS, runtime.GOARCH, progress)
}

func ensureCloudflared(ctx context.Context, paths pmdir.Paths, goos, goarch string, progress func(string)) (exe string, err error) {
	final := cloudflaredPath(paths, goos)
	if st, err := os.Stat(final); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		return final, nil
	}
	if progress == nil {
		progress = func(string) {}
	}
	want, err := cloudflaredAsset(goos, goarch)
	if err != nil {
		return "", err
	}
	progress("Looking up the latest cloudflared…")
	rel, err := latestRelease(ctx)
	if err != nil {
		return "", err
	}
	var asset *ghAsset
	for i := range rel.Assets {
		if rel.Assets[i].Name == want {
			asset = &rel.Assets[i]
		}
	}
	if asset == nil {
		return "", fmt.Errorf("cloudflared %s has no %s download", rel.Tag, want)
	}
	sum, ok := strings.CutPrefix(asset.Digest, "sha256:")
	if !ok || len(sum) != 64 {
		return "", fmt.Errorf("cloudflared %s has no published SHA-256, so the download cannot be verified", rel.Tag)
	}

	dir := paths.CloudflaredDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, ".download-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)

	progress(fmt.Sprintf("Downloading cloudflared %s (%.1f MB)…", rel.Tag, float64(asset.Size)/1e6))
	dl := filepath.Join(tmp, want)
	if err := download(ctx, asset.URL, dl, sum); err != nil {
		return "", err
	}
	bin := dl
	if strings.HasSuffix(want, ".tgz") {
		out := filepath.Join(tmp, "x")
		if err := archive.ExtractTarGz(dl, out); err != nil {
			return "", fmt.Errorf("unpacking cloudflared: %w", err)
		}
		bin = filepath.Join(out, "cloudflared")
	}
	if st, err := os.Lstat(bin); err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("the cloudflared %s download does not contain the program", rel.Tag)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(bin, final); err != nil {
		// Another share installed it meanwhile (Windows refuses to
		// replace a running exe): use that one.
		if st, serr := os.Stat(final); serr == nil && st.Mode().IsRegular() {
			return final, nil
		}
		return "", err
	}
	_ = os.WriteFile(filepath.Join(dir, "version"), []byte(rel.Tag+"\n"), 0o644)
	return final, nil
}

type ghAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

type ghRelease struct {
	Tag    string    `json:"tag_name"`
	Assets []ghAsset `json:"assets"`
}

func latestRelease(ctx context.Context) (ghRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesAPI, nil)
	if err != nil {
		return ghRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return ghRelease{}, fmt.Errorf("checking for cloudflared releases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ghRelease{}, fmt.Errorf("checking for cloudflared releases: HTTP %s", resp.Status)
	}
	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return ghRelease{}, fmt.Errorf("reading the cloudflared release: %w", err)
	}
	return rel, nil
}

// download streams url into dest and checks its SHA-256 (hex).
func download(ctx context.Context, url, dest, wantSum string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("downloading cloudflared: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading cloudflared: HTTP %s", resp.Status)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxDownload+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxDownload {
		err = errors.New("the download is larger than expected")
	}
	if err != nil {
		return fmt.Errorf("downloading cloudflared: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, wantSum) {
		return fmt.Errorf("checksum mismatch for the cloudflared download (got %s, want %s) — the download is corrupt or was tampered with", got, wantSum)
	}
	return nil
}
