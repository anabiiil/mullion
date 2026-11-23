package frankenphp

import (
	"context"
	"fmt"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"pm/internal/pmdir"
)

// BuildsAPI lists the per-PHP-version FrankenPHP builds Mullion publishes
// (github.com/anabiiil/frankenphp-builds). Each release carries the
// upstream tag and one asset per PHP version and platform. A variable so
// tests can point it at an httptest server.
var BuildsAPI = "https://api.github.com/repos/anabiiil/frankenphp-builds/releases"

// Per-PHP asset names. The Windows zip is laid out like the upstream one,
// frankenphp.exe at its root.
var (
	macBuildRe = regexp.MustCompile(`^frankenphp-mac-arm64-php(\d+\.\d+\.\d+)$`)
	winBuildRe = regexp.MustCompile(`^frankenphp-windows-x86_64-php(\d+\.\d+\.\d+)\.zip$`)
)

// buildAssetRe is the per-PHP asset pattern for a platform. It reuses
// assetName's check so unsupported platforms fail with the same errors.
func buildAssetRe(goos, goarch string) (*regexp.Regexp, error) {
	if _, err := assetName(goos, goarch); err != nil {
		return nil, err
	}
	if goos == "windows" {
		return winBuildRe, nil
	}
	return macBuildRe, nil
}

// Available is the newest build of each PHP branch for this platform,
// highest branch first.
func Available(ctx context.Context) ([]Release, error) {
	return available(ctx, runtime.GOOS, runtime.GOARCH)
}

func available(ctx context.Context, goos, goarch string) ([]Release, error) {
	re, err := buildAssetRe(goos, goarch)
	if err != nil {
		return nil, err
	}
	api := BuildsAPI
	// A build is published per PHP branch and upstream tag, so the default
	// page of 30 releases could hide whole branches.
	if !strings.Contains(api, "?") {
		api += "?per_page=100"
	}
	list, err := fetchReleases(ctx, api)
	if err != nil {
		return nil, err
	}
	best := map[string]Release{} // by PHP branch
	for _, r := range list {
		if r.Prerelease || r.Draft || !validTag(r.Tag) {
			continue
		}
		for _, a := range r.Assets {
			m := re.FindStringSubmatch(a.Name)
			if m == nil || !strings.HasPrefix(a.Digest, "sha256:") {
				continue
			}
			cand := Release{
				Tag: r.Tag, ID: BuildID(r.Tag, m[1]), PHP: m[1],
				Asset: Asset{Name: a.Name, URL: a.URL, Size: a.Size, Digest: a.Digest},
			}
			branch := Branch(m[1])
			if cur, ok := best[branch]; !ok || newerBuild(cand.Tag, cand.PHP, cur.Tag, cur.PHP) {
				best[branch] = cand
			}
		}
	}
	if len(best) == 0 {
		return nil, fmt.Errorf("no FrankenPHP build is published for %s/%s", goos, goarch)
	}
	out := make([]Release, 0, len(best))
	for _, r := range best {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return newerBranch(Branch(out[i].PHP), Branch(out[j].PHP)) })
	return out, nil
}

// Branch is the PHP branch of a full version: "8.4.27" is "8.4". It is
// empty for anything that is not X.Y.Z.
func Branch(php string) string {
	if _, ok := parseDotted(php); !ok {
		return ""
	}
	i := strings.LastIndex(php, ".")
	return php[:i]
}

// BuildID is the install folder of a build: "v1.14.0-php8.4.27". Without
// a PHP version (an official release) it is the tag.
func BuildID(tag, php string) string {
	if php == "" {
		return tag
	}
	return tag + "-php" + php
}

// parseID splits an install id into its tag and PHP version (empty for an
// official release).
func parseID(id string) (tag, php string, ok bool) {
	tag, php, hasPHP := strings.Cut(id, "-php")
	if !validTag(tag) {
		return "", "", false
	}
	if hasPHP {
		if _, ok := parseDotted(php); !ok {
			return "", "", false
		}
	}
	return tag, php, true
}

// validID accepts "vX.Y.Z" or "vX.Y.Z-phpA.B.C" so an id can never be a
// path.
func validID(id string) bool {
	_, _, ok := parseID(id)
	return ok
}

// newerBuild reports whether (tagA, phpA) is a better build than (tagB,
// phpB): the higher PHP patch wins, then the higher tag.
func newerBuild(tagA, phpA, tagB, phpB string) bool {
	if c := cmpDotted(phpA, phpB); c != 0 {
		return c > 0
	}
	return newerTag(tagA, tagB)
}

// NewerBuild reports whether the build (tagA, phpA) is newer than (tagB,
// phpB): the higher PHP patch wins, then the higher tag.
func NewerBuild(tagA, phpA, tagB, phpB string) bool {
	return newerBuild(tagA, phpA, tagB, phpB)
}

// newerID orders install ids: the higher tag first, then the higher PHP
// (an official release, with no PHP in its id, last).
func newerID(a, b string) bool {
	ta, pa, _ := parseID(a)
	tb, pb, _ := parseID(b)
	if ta != tb {
		return newerTag(ta, tb)
	}
	return cmpDotted(pa, pb) > 0
}

// newerBranch orders PHP branches ("8.10" after "8.9"); an unknown branch
// sorts last.
func newerBranch(a, b string) bool {
	if a == "" || b == "" {
		return a != "" && b == ""
	}
	return cmpDotted(a+".0", b+".0") > 0
}

// cmpDotted compares two X.Y.Z versions numerically; an empty or invalid
// one is lower than any valid one.
func cmpDotted(a, b string) int {
	va, oka := parseDotted(a)
	vb, okb := parseDotted(b)
	switch {
	case !oka && !okb:
		return 0
	case !oka:
		return -1
	case !okb:
		return 1
	}
	for k := range va {
		if va[k] != vb[k] {
			if va[k] > vb[k] {
				return 1
			}
			return -1
		}
	}
	return 0
}

// InstalledBuild describes an install folder.
type InstalledBuild struct {
	ID     string // folder name, see BuildID
	Tag    string // "v1.14.0"
	PHP    string // "8.4.27"; empty when it cannot be determined
	Branch string // "8.4"; empty when PHP is unknown
}

// InstalledBuilds lists the installed builds, newest PHP branch first and,
// within one, the higher tag. PHP comes from the build's php-version file
// (CachedPHPVersion).
func InstalledBuilds(paths pmdir.Paths) []InstalledBuild {
	var out []InstalledBuild
	for _, id := range Installed(paths) {
		tag, idPHP, _ := parseID(id)
		b := InstalledBuild{ID: id, Tag: tag}
		if php, err := CachedPHPVersion(paths, id); err == nil {
			b.PHP = php
		} else {
			b.PHP = idPHP // the id of a per-PHP build already names it
		}
		b.Branch = Branch(b.PHP)
		out = append(out, b)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Branch != out[j].Branch {
			return newerBranch(out[i].Branch, out[j].Branch)
		}
		if out[i].Tag != out[j].Tag {
			return newerTag(out[i].Tag, out[j].Tag)
		}
		return cmpDotted(out[i].PHP, out[j].PHP) > 0
	})
	return out
}
