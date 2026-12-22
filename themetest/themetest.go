// Package themetest runs openholm theme check from a theme's Go tests:
//
//	func TestThemeCheck(t *testing.T) {
//		a, err := app.New(ctx, cfg, blocks.New(), content.New(), New()) // the theme's modules and the theme
//		…
//		themetest.Check(t, a, "my-theme")
//	}
package themetest

import (
	"encoding/json"
	"html"
	"regexp"
	"strconv"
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
	pageMark  = regexp.MustCompile(`<meta name="robots" content="noindex"><meta name="referrer" content="no-referrer">|<script src="/_openholm/bridge\.js[^>]*></script>`)
	divTag    = regexp.MustCompile(`<div\b[^>]*>|</div>`)
)

// StripMarks takes out of page what the preview adds: the field attributes, the wrappers of blocks, and the core's two
// head tags and script. What is left of a block's preview must be its public markup, byte for byte.
func StripMarks(page string) string {
	page = pageMark.ReplaceAllString(page, "")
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

// CheckMarks fails t unless preview without its marks is public, public has none, and every mark names a value in one
// of data (the blocks' data and the entry's fields as stored). It returns the marks.
func CheckMarks(t testing.TB, public, preview string, data ...json.RawMessage) []string {
	t.Helper()
	if len(Marks(public)) > 0 || strings.Contains(public, "data-openholm-block") {
		t.Errorf("the public markup is marked:\n%s", public)
	}
	if got := StripMarks(preview); got != public {
		t.Errorf("the preview differs from the public markup by more than its marks:\npreview %s\npublic  %s", got, public)
	}
	marks := Marks(preview)
	for _, mark := range marks {
		found := false
		for _, raw := range data {
			var v any
			found = found || json.Unmarshal(raw, &v) == nil && has(v, strings.Split(mark, "/")[1:])
		}
		if !found {
			t.Errorf("the mark %q names no stored value", mark)
		}
	}
	return marks
}

// has reports whether v holds a value at the steps of a JSON pointer.
func has(v any, steps []string) bool {
	for _, step := range steps {
		step = strings.NewReplacer("~1", "/", "~0", "~").Replace(step)
		switch t := v.(type) {
		case map[string]any:
			c, ok := t[step]
			if !ok {
				return false
			}
			v = c
		case []any:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || i >= len(t) {
				return false
			}
			v = t[i]
		default:
			return false
		}
	}
	return true
}
