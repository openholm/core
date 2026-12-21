package module

import (
	"html/template"

	"openholm.com/core/site"
	"strings"
	"testing"
	"time"
)

// fakeHelpers answers Setting from a map and T from a fixed function.
type fakeHelpers struct {
	settings map[string]any
	t        func(locale, def, key string, count []int) string
	menu     func(slot, locale, current string) []MenuLink
	on       map[string]bool
}

func (f fakeHelpers) Menu(slot, locale, current string) []MenuLink {
	return f.menu(slot, locale, current)
}

func (f fakeHelpers) Setting(k string) any      { return f.settings[k] }
func (f fakeHelpers) Media(any) *MediaRef       { return nil }
func (f fakeHelpers) Favicons() template.HTML   { return "" }
func (f fakeHelpers) ModuleOn(name string) bool { return f.on[name] }
func (f fakeHelpers) RequestPath() string       { return "/fake" }
func (f fakeHelpers) T(locale, def, key string, count []int) string {
	return f.t(locale, def, key, count)
}

func TestDateTimeZone(t *testing.T) {
	ts := time.Date(2026, 11, 15, 23, 30, 0, 0, time.UTC)
	utc := View{H: fakeHelpers{}}
	if got := utc.Date(ts, "YYYY-MM-DD HH:mm"); got != "2026-11-15 23:30" {
		t.Errorf("default zone = %q", got)
	}
	kyiv := View{H: fakeHelpers{settings: map[string]any{"general.timeZone": "Europe/Kyiv"}}}
	if got := kyiv.Date(ts, "YYYY-MM-DD HH:mm"); got != "2026-11-16 01:30" {
		t.Errorf("Europe/Kyiv = %q", got)
	}
	// The long form also moves across midnight and uses the request locale.
	kyiv.Locale = "uk"
	if got := kyiv.DateLong(ts); got != "16 листопада 2026" {
		t.Errorf("long = %q", got)
	}
	bad := View{H: fakeHelpers{settings: map[string]any{"general.timeZone": "Nope/Zone"}}}
	if got := bad.Date(ts, "HH:mm"); got != "23:30" {
		t.Errorf("bad zone = %q, want UTC", got)
	}
}

func TestViewModuleOn(t *testing.T) {
	if (View{}).ModuleOn("seo") {
		t.Error("a View without helpers has every module off")
	}
	v := View{H: fakeHelpers{on: map[string]bool{"seo": true}}}
	if !v.ModuleOn("seo") || v.ModuleOn("forms") {
		t.Error("ModuleOn does not ask the helpers")
	}
}

func TestViewDatesWithoutHelpers(t *testing.T) {
	ts := time.Date(2026, 11, 15, 1, 2, 3, 0, time.UTC)
	v := View{}
	if v.Date(ts, "HH:mm") != "01:02" || v.DateLong(ts) != "15 November 2026" {
		t.Error("a View without helpers formats in UTC, en")
	}
}

func TestViewTPassesLocales(t *testing.T) {
	var gl, gd, gk string
	var gc []int
	v := View{Locale: "uk", Site: site.Site{DefaultLocale: "en"}, H: fakeHelpers{t: func(l, d, k string, c []int) string {
		gl, gd, gk, gc = l, d, k, c
		return "x"
	}}}
	if v.T("a.b", 5) != "x" || gl != "uk" || gd != "en" || gk != "a.b" || len(gc) != 1 || gc[0] != 5 {
		t.Errorf("got %q %q %q %v", gl, gd, gk, gc)
	}
	if got := (View{}).T("k"); got != "k" {
		t.Errorf("no helpers: %q, want the key", got)
	}
}

type docView struct{ id string }

func (d docView) DocID() string { return d.id }

func TestMenuPassesLocaleAndDocument(t *testing.T) {
	var got []string
	h := fakeHelpers{menu: func(slot, locale, current string) []MenuLink {
		got = append(got, slot+"|"+locale+"|"+current)
		return []MenuLink{{Label: "x"}}
	}}
	if l := (View{Locale: "uk", Data: docView{"d1"}, H: h}).Menu("header"); len(l) != 1 {
		t.Errorf("links = %+v", l)
	}
	(View{Locale: "en", Data: &docView{"d2"}, H: h}).Menu("footer")
	(View{Locale: "en", Data: "no document", H: h}).Menu("footer")
	if want := "header|uk|d1,footer|en|d2,footer|en|"; strings.Join(got, ",") != want {
		t.Errorf("calls = %v, want %s", got, want)
	}
	if l := (View{}).Menu("header"); l != nil {
		t.Errorf("without helpers = %+v", l)
	}
}

// URL builds a page address in the site's URL mode and works without helpers.
func TestViewURL(t *testing.T) {
	unprefixed := View{Site: site.Site{DefaultLocale: "en"}}
	prefixed := View{Site: site.Site{DefaultLocale: "en", URLMode: site.URLPrefixed}}
	for _, c := range []struct {
		name         string
		v            View
		locale, path string
		want         string
	}{
		{"unprefixed default", unprefixed, "en", "/", "/"},
		{"unprefixed other", unprefixed, "uk", "/", "/uk/"},
		{"unprefixed page", unprefixed, "uk", "/about", "/uk/about"},
		{"prefixed default", prefixed, "en", "/", "/en/"},
		{"prefixed other", prefixed, "uk", "/", "/uk/"},
		{"prefixed empty locale is the default", prefixed, "", "/about", "/en/about"},
	} {
		if got := c.v.URL(c.locale, c.path); got != c.want {
			t.Errorf("%s: URL(%q, %q) = %q, want %q", c.name, c.locale, c.path, got, c.want)
		}
	}
}
