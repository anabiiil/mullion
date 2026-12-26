package share

import (
	"strings"
	"testing"
)

func TestOpenPathRisk(t *testing.T) {
	for _, fw := range []string{"WordPress", "wordpress", "Drupal"} {
		if r := OpenPathRisk(fw); r == "" || !strings.Contains(r, "query") {
			t.Errorf("%s: %q", fw, r)
		}
	}
	if !strings.Contains(OpenPathRisk("WordPress"), "rest_route") {
		t.Error("the WordPress reason should name rest_route")
	}
	for _, fw := range []string{"Laravel", "Symfony", "", "Next.js", "PHP"} {
		if r := OpenPathRisk(fw); r != "" {
			t.Errorf("%s flagged: %q", fw, r)
		}
	}
}
