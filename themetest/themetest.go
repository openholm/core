// Package themetest runs openholm theme check from a theme's Go tests:
//
//	func TestThemeCheck(t *testing.T) {
//		a, err := app.New(ctx, cfg, blocks.New(), content.New(), New()) // the theme's modules and the theme
//		…
//		themetest.Check(t, a, "my-theme")
//	}
package themetest

import (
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
