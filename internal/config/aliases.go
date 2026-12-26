package config

import (
	"fmt"
	"regexp"
	"strings"
)

// WildcardAlias is the alias entry that serves every subdomain of a site.
const WildcardAlias = "*"

var dnsLabelRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidDNSLabel reports whether s is one lowercase DNS label: letters,
// digits and dashes, 1-63 characters, not starting or ending with a dash.
func ValidDNSLabel(s string) bool { return dnsLabelRE.MatchString(s) }

// NormalizeAlias validates one subdomain label for the site host (e.g.
// "shop.test") and returns its canonical form: lowercase, no surrounding
// dots, and — as a convenience — with a pasted ".<host>" suffix removed
// ("api.shop.test" -> "api"). Nested labels ("v1.api") are fine; the
// wildcard is exactly "*". With an empty host only the label rules apply.
func NormalizeAlias(label, host string) (string, error) {
	l := strings.Trim(strings.ToLower(strings.TrimSpace(label)), ".")
	if host != "" {
		l = strings.TrimSuffix(l, "."+strings.ToLower(host))
	}
	if l == WildcardAlias {
		return l, nil
	}
	if l == "" {
		return "", fmt.Errorf("empty subdomain")
	}
	for _, part := range strings.Split(l, ".") {
		if !ValidDNSLabel(part) {
			return "", fmt.Errorf("invalid subdomain %q (letters, digits and dashes per label, e.g. \"api\" or \"v1.api\"; or \"*\" for every subdomain)", label)
		}
	}
	if len(l)+1+len(host) > 253 {
		return "", fmt.Errorf("subdomain %q makes the hostname longer than 253 characters", label)
	}
	return l, nil
}
