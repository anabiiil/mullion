package share

import "strings"

// Open paths are matched on the path only, and the query is forwarded
// untouched. Some applications pick the page from the query string
// regardless of the path, so on those one open path opens every public
// page. The gate deliberately doesn't filter queries: Go and PHP parse
// odd queries differently, so a filter could be dodged. The decision
// belongs where the share is set up: refuse open paths on such sites
// unless the user confirms after reading the reason.

const (
	wordPressRisk = "WordPress chooses the page from query variables such as ?rest_route=, ?p= and ?page_id= " +
		"whatever the path is, so an open path lets anyone read every public page and REST endpoint " +
		"without the share's password (WordPress's own login still applies). Share without open paths, " +
		"or accept that the site's public content is open."
	drupalRisk = "Drupal can route by the ?q= query variable whatever the path is, so an open path may let " +
		"anyone reach other pages without the share's password (Drupal's own login still applies). " +
		"Share without open paths, or accept that the site's public pages are open."
	yiiRisk = "Yii chooses the page from the ?r= query variable (controller/action) whatever the path is, " +
		"unless pretty URLs are on, so an open path may let anyone reach other pages without the share's " +
		"password (the app's own login still applies). Share without open paths, or accept that its public " +
		"pages are open."
)

// OpenPathRisk explains why open paths are risky for a framework (as
// internal/detect names it), or returns "" when nothing is known
// against them.
func OpenPathRisk(framework string) string {
	switch strings.ToLower(strings.TrimSpace(framework)) {
	case "wordpress":
		return wordPressRisk
	case "drupal":
		return drupalRisk
	case "yii":
		return yiiRisk
	}
	return ""
}
