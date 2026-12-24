package firehose

import (
	"net/url"
	"regexp"
	"strings"
)

// Per-feed host rewriting for feeds that emit another site's hostname in
// item links and GUIDs. A key matches itself and its subdomains; matching
// is case-insensitive; only the host component is replaced. When several
// keys match, the longest (most specific) wins. Strings that don't parse as
// URLs with a host are returned unchanged.

// Credentials in an address that is not a valid URL. A mistyped password can
// hold any character, so an unparseable address is cut to its last "@".
var (
	addressScheme = `(?i)^(https?:/*|[a-z][a-z0-9+.-]*:/+|[a-z]*//+|/+)?`
	looseUserInfo = regexp.MustCompile(addressScheme + `[^/?#]*@`)
	anyUserInfo   = regexp.MustCompile(addressScheme + `.*@`)
)

// PublicURL is a feed address fit to publish or log: without any user name and
// password it carries.
func PublicURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return anyUserInfo.ReplaceAllString(raw, "$1")
	}
	if u.User != nil {
		u.User = nil
		return u.String()
	}
	if u.Host == "" && u.Scheme != "file" {
		return looseUserInfo.ReplaceAllString(raw, "$1")
	}
	return raw
}

// RewriteHost applies host-rewrite rules to a URL string. Unmatched or
// unparseable input is returned as-is.
func RewriteHost(raw string, rules map[string]string) string {
	if len(rules) == 0 || raw == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	var match, target string
	for from, to := range rules {
		from = strings.ToLower(from)
		if len(from) > len(match) && (host == from || strings.HasSuffix(host, "."+from)) {
			match, target = from, to
		}
	}
	if match == "" {
		return raw
	}
	if p := u.Port(); p != "" {
		target += ":" + p
	}
	u.Host = target
	return u.String()
}
