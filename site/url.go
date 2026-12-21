package site

import "cmp"

// PublicURL is the one builder of public addresses: path is the address of a page within its
// language ("/", "/about"); a language other than the default gets its prefix ("/uk/", "/uk/about"), and on a
// URLPrefixed site the default language gets its prefix too ("/en/", "/en/about").
// absolute puts the origin of the site's primary host in front (https, http for a dev host).
// An empty locale is the default language.
func PublicURL(s Site, locale, path string, absolute bool) string {
	if path == "" {
		path = "/"
	}
	if s.URLMode == URLPrefixed {
		path = "/" + cmp.Or(locale, s.DefaultLocale) + path
	} else if locale != "" && locale != s.DefaultLocale {
		path = "/" + locale + path
	}
	if absolute {
		return Origin(cmp.Or(s.PrimaryHost, s.Host), "") + path
	}
	return path
}
