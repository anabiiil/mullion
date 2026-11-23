package frankenphp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"pm/internal/pmdir"
)

func useBuildsAPI(t *testing.T, url string) {
	t.Helper()
	old := BuildsAPI
	BuildsAPI = url
	t.Cleanup(func() { BuildsAPI = old })
}

func buildRelease(tag string, assets ...string) fakeRelease {
	r := fakeRelease{Tag: tag}
	for _, name := range assets {
		digest := "sha256:" + strings.Repeat("a", 64)
		if strings.HasPrefix(name, "nodigest:") {
			name, digest = strings.TrimPrefix(name, "nodigest:"), ""
		}
		r.Assets = append(r.Assets, fakeAsset{Name: name, URL: "/dl/" + tag + "/" + name, Size: 64, Digest: digest})
	}
	return r
}

func TestAvailablePicksNewestPerBranch(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]fakeRelease{
			buildRelease("v1.13.2", "frankenphp-mac-arm64-php8.4.26", "frankenphp-windows-x86_64-php8.4.26.zip"),
			buildRelease("v1.14.0",
				"frankenphp-mac-arm64-php8.4.27", "frankenphp-windows-x86_64-php8.4.27.zip",
				"frankenphp-mac-arm64-php8.3.30", "frankenphp-windows-x86_64-php8.3.30.zip",
				"nodigest:frankenphp-mac-arm64-php8.5.0", "nodigest:frankenphp-windows-x86_64-php8.5.0.zip",
				"frankenphp-mac-arm64", "frankenphp-linux-x86_64-php8.2.1"),
			{Tag: "v1.15.0-rc1", Prerelease: true, Assets: buildRelease("v1.15.0-rc1", "frankenphp-mac-arm64-php8.4.99").Assets},
		})
	})
	useBuildsAPI(t, srv.URL)

	wantAsset := func(tag, name string) Asset {
		return Asset{Name: name, URL: "/dl/" + tag + "/" + name, Size: 64, Digest: "sha256:" + strings.Repeat("a", 64)}
	}
	got, err := available(context.Background(), "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	want := []Release{
		{Tag: "v1.14.0", ID: "v1.14.0-php8.4.27", PHP: "8.4.27", Asset: wantAsset("v1.14.0", "frankenphp-mac-arm64-php8.4.27")},
		{Tag: "v1.14.0", ID: "v1.14.0-php8.3.30", PHP: "8.3.30", Asset: wantAsset("v1.14.0", "frankenphp-mac-arm64-php8.3.30")},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("darwin: got %+v, want %+v", got, want)
	}

	got, err = available(context.Background(), "windows", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "v1.14.0-php8.4.27" || got[0].Asset.Name != "frankenphp-windows-x86_64-php8.4.27.zip" ||
		got[1].ID != "v1.14.0-php8.3.30" || got[1].Asset.Name != "frankenphp-windows-x86_64-php8.3.30.zip" {
		t.Fatalf("windows: got %+v", got)
	}
}

func TestAvailableTieBreaksAndOrders(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]fakeRelease{
			buildRelease("v1.14.1", "frankenphp-mac-arm64-php8.4.27", "frankenphp-mac-arm64-php8.10.0"),
			buildRelease("v1.14.10", "frankenphp-mac-arm64-php8.4.27"),
			buildRelease("v1.14.2", "frankenphp-mac-arm64-php8.4.27", "frankenphp-mac-arm64-php8.9.1"),
			buildRelease("v1.14.0", "frankenphp-mac-arm64-php8.4.9"),
		})
	})
	useBuildsAPI(t, srv.URL)
	got, err := available(context.Background(), "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	if want := "v1.14.1-php8.10.0,v1.14.2-php8.9.1,v1.14.10-php8.4.27"; strings.Join(ids, ",") != want {
		t.Fatalf("got %s, want %s", strings.Join(ids, ","), want)
	}
}

func TestAvailableErrors(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "rate limited", 403) })
	useBuildsAPI(t, srv.URL)
	if _, err := available(context.Background(), "darwin", "arm64"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("want an HTTP 403 error, got %v", err)
	}
	if _, err := available(context.Background(), "darwin", "amd64"); err == nil || !strings.Contains(err.Error(), "Intel Macs") {
		t.Fatalf("want the Intel Mac error, got %v", err)
	}
	if _, err := available(context.Background(), "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("want the unsupported platform error, got %v", err)
	}

	empty := serve(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]fakeRelease{buildRelease("v1.14.0", "frankenphp-windows-x86_64-php8.4.27.zip")})
	})
	useBuildsAPI(t, empty.URL)
	if _, err := available(context.Background(), "darwin", "arm64"); err == nil {
		t.Fatal("expected an error when no build matches the platform")
	}
}

func TestBranchAndBuildID(t *testing.T) {
	for in, want := range map[string]string{"8.4.27": "8.4", "8.10.0": "8.10", "8.4": "", "": "", "x.y.z": ""} {
		if got := Branch(in); got != want {
			t.Errorf("Branch(%q) = %q, want %q", in, got, want)
		}
	}
	if got := BuildID("v1.14.0", "8.4.27"); got != "v1.14.0-php8.4.27" {
		t.Errorf("BuildID = %q", got)
	}
	if got := BuildID("v1.14.0", ""); got != "v1.14.0" {
		t.Errorf("BuildID without php = %q", got)
	}
}

func TestValidID(t *testing.T) {
	for _, id := range []string{"v1.14.0", "v1.14.0-php8.4.27", "v1.9.10-php8.10.0"} {
		if !validID(id) {
			t.Errorf("%q should be valid", id)
		}
	}
	for _, id := range []string{"v1.14.0-php8.4", "../x", "v1.14.0-php8.4.27/..", "", "v1.14.0-php", "v1.14.0-php8.4.27-x", "v1.14.0-8.4.27", "v1.14.0-php8.4.x", "1.14.0-php8.4.27"} {
		if validID(id) {
			t.Errorf("%q should be invalid", id)
		}
	}
}

func installFake(t *testing.T, paths pmdir.Paths, id, phpVersion string) {
	t.Helper()
	dir := filepath.Join(paths.FrankenDir(), id)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, pmdir.ExeName("frankenphp")), []byte("x"), 0o755)
	if phpVersion != "" {
		os.WriteFile(filepath.Join(dir, phpVersionFile), []byte(phpVersion+"\n"), 0o644)
	}
}

func TestInstalledBuildsMixesLegacy(t *testing.T) {
	paths := testPaths(t)
	installFake(t, paths, "v1.14.0", "8.6.0")
	installFake(t, paths, "v1.14.0-php8.4.27", "8.4.27")
	installFake(t, paths, "v1.13.2-php8.5.2", "8.5.2")
	installFake(t, paths, "v1.14.0-php8.5.3", "8.5.3")
	got := InstalledBuilds(paths)
	want := []InstalledBuild{
		{ID: "v1.14.0", Tag: "v1.14.0", PHP: "8.6.0", Branch: "8.6"},
		{ID: "v1.14.0-php8.5.3", Tag: "v1.14.0", PHP: "8.5.3", Branch: "8.5"},
		{ID: "v1.13.2-php8.5.2", Tag: "v1.13.2", PHP: "8.5.2", Branch: "8.5"},
		{ID: "v1.14.0-php8.4.27", Tag: "v1.14.0", PHP: "8.4.27", Branch: "8.4"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] got %+v, want %+v", i, got[i], want[i])
		}
	}
	want2 := "v1.14.0-php8.5.3,v1.14.0-php8.4.27,v1.14.0,v1.13.2-php8.5.2"
	if ids := strings.Join(Installed(paths), ","); ids != want2 {
		t.Errorf("Installed = %s, want %s", ids, want2)
	}
}

func TestInstalledBuildsUnknownPHP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the fake binary")
	}
	paths := testPaths(t)
	installFake(t, paths, "v1.12.0", "") // legacy, binary "x" cannot report a version
	got := InstalledBuilds(paths)
	if len(got) != 1 || got[0].ID != "v1.12.0" || got[0].PHP != "" || got[0].Branch != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestInstallUsesID(t *testing.T) {
	body := []byte("#!/bin/sh\necho fake\n")
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
	paths := testPaths(t)
	rel := Release{Tag: "v1.14.0", ID: "v1.14.0-php8.4.27", PHP: "8.4.27",
		Asset: Asset{Name: "frankenphp-mac-arm64-php8.4.27", URL: srv.URL, Size: 64_000_000, Digest: sum([]byte("something else"))}}

	err := Install(context.Background(), paths, rel, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("want a checksum error, got %v", err)
	}
	if entries, _ := os.ReadDir(paths.FrankenDir()); len(entries) != 0 {
		t.Fatalf("a failed install left %d entries behind", len(entries))
	}

	rel.Asset.Digest = sum(body)
	var msgs []string
	if err := Install(context.Background(), paths, rel, func(s string) { msgs = append(msgs, s) }); err != nil {
		t.Fatal(err)
	}
	if want := "Downloading FrankenPHP v1.14.0 (PHP 8.4.27, 64.0 MB)…"; len(msgs) == 0 || msgs[0] != want {
		t.Fatalf("progress = %q, want first %q", msgs, want)
	}
	if want := filepath.Join(paths.FrankenDir(), "v1.14.0-php8.4.27", pmdir.ExeName("frankenphp")); Binary(paths, rel.ID) != want {
		t.Fatalf("Binary = %q", Binary(paths, rel.ID))
	}
	if _, err := os.Stat(Binary(paths, rel.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(paths.FrankenDir(), "v1.14.0")); err == nil {
		t.Fatal("the build must not land in the bare tag folder")
	}
	if got := Installed(paths); len(got) != 1 || got[0] != "v1.14.0-php8.4.27" {
		t.Fatalf("Installed = %v", got)
	}
	if err := Install(context.Background(), paths, Release{Tag: "v1.14.0", ID: "../evil", Asset: rel.Asset}, nil); err == nil {
		t.Fatal("an unsafe id must be rejected")
	}
	if err := Remove(paths, rel.ID); err != nil || len(Installed(paths)) != 0 {
		t.Fatalf("Remove by id: %v, %v", err, Installed(paths))
	}
}

// The app tells "this platform has no build" apart from a network error.
func TestUnsupportedPlatformIsErrUnsupported(t *testing.T) {
	for _, p := range [][2]string{{"darwin", "amd64"}, {"linux", "amd64"}} {
		_, err := available(context.Background(), p[0], p[1])
		if !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s/%s: err = %v, want ErrUnsupported", p[0], p[1], err)
		}
	}
	if _, err := available(context.Background(), "darwin", "amd64"); err == nil ||
		err.Error() != "FrankenPHP has no build for Intel Macs — keep this site on PHP-FPM" {
		t.Errorf("Intel message changed: %v", err)
	}
}

func TestNewerBuildExported(t *testing.T) {
	if !NewerBuild("v1.14.0", "8.4.27", "v1.15.0", "8.4.26") || NewerBuild("v1.14.0", "8.4.26", "v1.14.0", "8.4.26") {
		t.Error("NewerBuild ordering")
	}
}
