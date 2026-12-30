// Package site models sites and resolves the current site from the request host.
package site

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// URLMode says where the default language lives in a site's addresses.
type URLMode string

const (
	// URLUnprefixed serves the default language at the root ("/about") and the others behind their prefix ("/uk/about").
	URLUnprefixed URLMode = "unprefixed"
	// URLPrefixed puts every language, the default one too, behind its prefix ("/en/about", "/uk/about").
	URLPrefixed URLMode = "prefixed"
)

// Valid reports whether m is one of the two modes.
func (m URLMode) Valid() bool { return m == URLUnprefixed || m == URLPrefixed }

// Site is one served website.
type Site struct {
	ID            int64
	Name          string
	DefaultLocale string     // e.g. "en"
	Theme         string     // theme id, e.g. "default"
	Host          string     // a host of the site: the one looked up, else the primary one
	PrimaryHost   string     // the host absolute URLs use; other hosts redirect to it
	Locales       []Locale   // the site's languages in their order, the default included
	URLMode       URLMode    // always set by the store: URLUnprefixed or URLPrefixed
	Test          *ThemeTest // nil: none
}

// CreateInput describes a new site with its first host.
// URLMode "" means URLUnprefixed.
type CreateInput struct {
	Name, Host, DefaultLocale, Theme string
	URLMode                          URLMode
}

var (
	ErrNotFound  = errors.New("site not found")
	ErrHostTaken = errors.New("host already belongs to a site")
	// ErrAdminHost and ErrUnknownTheme are the app's refusals of a new site; their text completes
	// "host %q is …" and "theme %q is …".
	ErrAdminHost    = errors.New("the admin host")
	ErrUnknownTheme = errors.New("not installed")
	ErrInvalidHost  = errors.New("not a host name (like blog.example.com)")
	// ErrInvalidURLMode refuses a URL mode other than unprefixed or prefixed.
	ErrInvalidURLMode = errors.New("URL mode is unprefixed or prefixed")
	// ErrNoSuchHost, ErrLastHost and ErrPrimaryHost refuse a host change; their text completes "%q is …".
	ErrNoSuchHost  = errors.New("not a host of the site")
	ErrLastHost    = errors.New("the last host of the site and cannot be removed")
	ErrPrimaryHost = errors.New("the primary host; make another host primary first")
)

// hostName is a DNS host name in lower case: dot-separated labels of letters, digits and inner hyphens.
var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// IsHostName reports whether h, trimmed, any case, with one trailing dot allowed, is a plain host name: no
// scheme, port, path, spaces or wildcard.
func IsHostName(h string) bool {
	h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
	return len(h) <= 253 && hostName.MatchString(h)
}

// CleanHost turns a host a person typed into its stored form: trimmed, lower case, without one trailing dot and
// without the default port :443 or :80. Another port, or what is not a plain host name, is ErrInvalidHost.
func CleanHost(raw string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.LastIndexByte(h, ':'); i >= 0 {
		if p := h[i+1:]; p != "443" && p != "80" {
			return "", fmt.Errorf("host %q is %w", strings.TrimSpace(raw), ErrInvalidHost)
		}
		h = h[:i]
	}
	h = strings.TrimSuffix(h, ".")
	// Checked as is, not through IsHostName, which would trim again: the answer must be clean (idempotent).
	if len(h) > 253 || !hostName.MatchString(h) {
		return "", fmt.Errorf("host %q is %w", strings.TrimSpace(raw), ErrInvalidHost)
	}
	return h, nil
}

// NormalizeHost lower-cases h, strips ":port" and one trailing ".".
func NormalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if strings.HasPrefix(h, "[") { // bracketed IPv6: keep the literal, drop what follows "]"
		if i := strings.Index(h, "]"); i >= 0 {
			h = h[:i+1]
		}
	} else if i := strings.IndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	return strings.TrimSuffix(h, ".")
}

// IsDevHost reports whether h is localhost or a *.localhost name, which are served over plain http.
func IsDevHost(h string) bool {
	h = NormalizeHost(h)
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

// AdminURL builds an absolute link on the admin host: https, or http for a dev host.
// pathAndQuery starts with "/".
func AdminURL(host, pathAndQuery string) string { return Origin(host, "") + pathAndQuery }

// Origin is the browser origin of host: https://host, or http://host[:devPort] for a dev host.
// devPort is ignored for other hosts.
func Origin(host, devPort string) string {
	host = strings.TrimSpace(host)
	if !IsDevHost(host) {
		return "https://" + host
	}
	if devPort != "" {
		host += ":" + devPort
	}
	return "http://" + host
}

type ctxKey struct{}

// WithSite returns ctx carrying s.
func WithSite(ctx context.Context, s Site) context.Context {
	return context.WithValue(ctx, ctxKey{}, s)
}

// FromContext returns the site stored by WithSite.
func FromContext(ctx context.Context) (Site, bool) {
	s, ok := ctx.Value(ctxKey{}).(Site)
	return s, ok
}
