package mysql

import (
	"path"
	"strings"
	"testing"
)

// MySQL now ships four-part versions (8.4.13.1, 26.10.0.1). The page
// scraper, the series folder of the download URL and the version
// comparison must all handle them.
func TestNewestOnPageFourPartVersions(t *testing.T) {
	page := ""
	for _, v := range []string{"8.4.9", "8.4.13.1", "8.4.13", "26.10.0.1"} {
		page += `<a href="` + path.Base(downloadURLs(v)[0]) + `">x</a>` + "\n"
	}
	if got := newestOnPage(page, "8.4."); got != "8.4.13.1" {
		t.Fatalf("newest 8.4 = %q, want 8.4.13.1", got)
	}
	if got := newestOnPage(page, ""); got != "26.10.0.1" {
		t.Fatalf("newest overall = %q, want 26.10.0.1", got)
	}
}

func TestDownloadURLsSeriesFolder(t *testing.T) {
	for v, folder := range map[string]string{
		"8.4.13.1":  "/MySQL-8.4/",
		"8.4.9":     "/MySQL-8.4/",
		"26.10.0.1": "/MySQL-26.10/",
	} {
		if u := downloadURLs(v)[0]; !strings.Contains(u, folder) {
			t.Errorf("downloadURLs(%s)[0] = %s, want folder %s", v, u, folder)
		}
	}
}

func TestCompareAnyLength(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"8.4.13.1", "8.4.13", 1},
		{"8.4.13", "8.4.13.1", -1},
		{"8.4.13.1", "8.4.13.1", 0},
		{"26.10.0.1", "9.7.4", 1},
		{"8.4", "8.4.0", 0},
		{"8.0", "8.4", -1},
	}
	for _, c := range cases {
		if got := compare(c.a, c.b); got != c.want {
			t.Errorf("compare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestResolveFullFourPartVersionPassesThrough(t *testing.T) {
	got, err := ResolveVersionArg(t.Context(), "8.4.13.1")
	if err != nil || got != "8.4.13.1" {
		t.Fatalf("ResolveVersionArg(8.4.13.1) = %q, %v", got, err)
	}
}
