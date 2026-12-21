package module

import (
	"html/template"
	"strings"
	"time"

	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// View is the data every template receives.
type View struct {
	Site site.Site
	Data any
	// Preview is true when the page is a draft preview for the admin: themes leave out
	// analytics and other third-party snippets.
	Preview bool
	// Locale is the language of the request ("uk" for /uk/…), or of the entry in a preview.
	Locale string
	// H is filled by the core's renderer; the request-dependent methods of View use it.
	H Helpers
}

// Helpers is what the core gives a View for its request-dependent methods (settings, strings,
// menus, dates). Templates call the View methods, never H. Every method tolerates a View without
// helpers (H nil), as built by a test.
type Helpers interface {
	// Setting is the value of "group.field" on the request site; nil when there is none.
	Setting(key string) any
	// T is the theme string key for locale (else a module public string), falling back to defaultLocale, then to the key.
	T(locale, defaultLocale, key string, count []int) string
	// Menu is the slot's menu of the request site in locale; current is the document being rendered ("" when none).
	Menu(slot, locale, current string) []MenuLink
	// Media resolves a settings key ("general.logo"), a media field value, a pid or a MediaRef of the request
	// site; nil when there is nothing to show.
	Media(v any) *MediaRef
	// Favicons is the link tags of the site icon (setting general.icon); empty without one.
	Favicons() template.HTML
	// ModuleOn reports whether the module is in the build and switched on for the request site.
	ModuleOn(name string) bool
	// RequestPath is the path of the request as the client sent it, unescaped, without the query.
	RequestPath() string
}

// MenuLink is one item of a site menu as a template gets it: already in the request language.
type MenuLink struct {
	Label string
	URL   string // a page's address in the request language, or a link item's path or URL as typed
	// External is a link item to another host.
	External bool
	// Active: the item points to the document being rendered. ActiveChild: an item below it, at any depth, is Active.
	Active, ActiveChild bool
	Children            []MenuLink
}

// Setting returns one setting of the request site by "group.field" (for example "general.timeZone"): the
// saved value, else the default of the group's schema; nil when the group or field does not exist.
// Owner-only groups (analytics) read as nil in a preview. A field holding an object or a list is reachable with more dots ("general.tagline.uk").
func (v View) Setting(key string) any {
	if v.H == nil {
		return nil
	}
	return v.H.Setting(key)
}

// Menu is the menu of a slot the theme declares in theme.json ("header", "footer"), in the request language:
// page items link to the page in that language and are left out when it has none live; Active marks the item of
// the page being rendered (.Data with a DocID method), ActiveChild the items above it. An unknown slot gives
// nothing (logged once per theme). Inside range use $.Menu.
func (v View) Menu(slot string) []MenuLink {
	if v.H == nil {
		return nil
	}
	var current string
	if d, ok := v.Data.(interface{ DocID() string }); ok {
		current = d.DocID()
	}
	return v.H.Menu(slot, v.Locale, current)
}

// Media is a file of the request site resolved for img: X is a settings key ("general.logo"), a media field value
// ({"id", "alt", "dark"?}), a pid or an already resolved value. nil when there is none, or the file is unknown,
// trashed or another site's, so {{ with .Media "general.logo" }}…{{ end }} shows nothing then. The page is tagged
// with the file for the render cache.
func (v View) Media(x any) *MediaRef {
	if v.H == nil {
		return nil
	}
	return v.H.Media(x)
}

// Favicons is the <link> tags of the site icon (setting general.icon): a 32 px icon, the 180 px apple-touch icon
// and the web manifest (192 and 512 px). Empty when the site has no icon.
func (v View) Favicons() template.HTML {
	if v.H == nil {
		return ""
	}
	return v.H.Favicons()
}

// ModuleOn reports whether the module name is in the build and on for the request site. A theme wraps every part
// that needs an optional module in it: {{ if .ModuleOn "seo" }}{{ include "seo/head" . }}{{ end }}. A module not
// in the build is off.
func (v View) ModuleOn(name string) bool {
	if v.H == nil {
		return false
	}
	return v.H.ModuleOn(name)
}

// RequestPath is the path of the request as the client sent it: unescaped, without the query, a language prefix
// included ("/uk/no/such page" for /uk/no/such%20page?x=1). The 404 page shows it. Empty without helpers.
func (v View) RequestPath() string {
	if v.H == nil {
		return ""
	}
	return v.H.RequestPath()
}

// URL is the address of a page in the site's URL mode: path is the page's address within its language ("/",
// "/about"), locale its language (empty is the site's default). An unprefixed site leaves the default language
// without a prefix ("/about"), a prefixed one gives every language its own ("/en/about"). Works without helpers.
func (v View) URL(locale, path string) string {
	return site.PublicURL(v.Site, locale, path, false)
}

// SiteName is the site's name.
func (v View) SiteName() string { return v.Site.Name }

// Tagline is the site's tagline in the request language; an empty one falls back to the default language.
func (v View) Tagline() string {
	for _, code := range []string{v.Locale, v.Site.DefaultLocale} {
		if code == "" {
			continue
		}
		if s, _ := v.Setting("general.tagline." + code).(string); strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// T is the theme's string for key in the request language (i18n/<locale>.json of the theme), else a module's public
// string (Registrar.PublicStrings) in that language. Pass a count for a plural: {{.T "projects.count" 5}} picks the
// locale's CLDR form and replaces {{.Count}}. A key the language lacks falls back to the site's default language,
// then to the key itself (each logged once). Plain text.
func (v View) T(key string, count ...int) string {
	if v.H == nil {
		return key
	}
	return v.H.T(v.Locale, v.Site.DefaultLocale, key, count)
}

// location is the site's time zone (setting general.timeZone); UTC when unset or unknown.
func (v View) location() *time.Location {
	name, _ := v.Setting("general.timeZone").(string)
	return theme.Location(name)
}

// Date formats t in the site's time zone with tokens YYYY MM DD HH mm ss ("YYYY-MM-DD HH:mm"); other text is kept.
func (v View) Date(t time.Time, layout string) string {
	return theme.FormatDate(t, layout, v.location())
}

// DateLong is t in the site's time zone as a long date in the request language: "15 November 2026" (en),
// "15 листопада 2026" (uk); any other language gets the English form.
func (v View) DateLong(t time.Time) string {
	return theme.LongDate(t, v.Locale, v.location())
}
