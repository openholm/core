// Package themetest runs openholm theme check from a theme's Go tests:
//
//	func TestThemeCheck(t *testing.T) {
//		a, err := app.New(ctx, cfg, blocks.New(), content.New(), New()) // the theme's modules and the theme
//		…
//		themetest.Check(t, a, "my-theme")
//	}
package themetest

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"openholm.com/core/app"
)

// Check runs theme check for theme id on a, built with the theme's modules: each error fails t, each warning is
// logged. A theme a does not have fails t.
func Check(t testing.TB, a *app.App, id string) {
	t.Helper()
	findings, err := a.ThemeFindings(id)
	if err != nil {
		t.Errorf("%v", err)
		return
	}
	for _, f := range findings {
		if f.Warn {
			t.Logf("%s", f)
		} else {
			t.Errorf("%s", f)
		}
	}
}

var (
	fieldMark = regexp.MustCompile(` data-openholm-field="([^"]*)"`)
	divTag    = regexp.MustCompile(`<div\b[^>]*>|</div>`)
)

// StripMarks takes the preview's marks out of page: the field attributes and the wrappers of blocks. What is left of
// a block's preview must be its public markup, byte for byte.
func StripMarks(page string) string {
	page = fieldMark.ReplaceAllString(page, "")
	var b strings.Builder
	var wrappers []bool // the open divs: is it a wrapper
	last := 0
	for _, at := range divTag.FindAllStringIndex(page, -1) {
		tag, wrapper := page[at[0]:at[1]], false
		if tag != "</div>" {
			wrapper = strings.HasPrefix(tag, "<div data-openholm-block=")
			wrappers = append(wrappers, wrapper)
		} else if n := len(wrappers); n > 0 {
			wrapper, wrappers = wrappers[n-1], wrappers[:n-1]
		}
		if wrapper {
			b.WriteString(page[last:at[0]])
			last = at[1]
		}
	}
	b.WriteString(page[last:])
	return b.String()
}

// Marks lists the fields page marks, in its order: JSON pointers into the block's data or the entry's fields.
func Marks(page string) []string {
	var out []string
	for _, m := range fieldMark.FindAllStringSubmatch(page, -1) {
		out = append(out, html.UnescapeString(m[1]))
	}
	return out
}
