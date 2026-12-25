package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// settingsTheme is a theme whose page "s" prints .Setting "theme.accent" and "theme.palette".
func settingsTheme(t *testing.T, id, accent string, register func(module.ThemeRegistrar) error) module.Theme {
	t.Helper()
	return testThemeReg(t, id, map[string]string{
		"theme.json": `{"id":"` + id + `","name":"` + strings.ToUpper(id) + `","version":"0.1.0","settings":{"type":"object",` +
			`"properties":{"accent":{"type":"string","title":"Accent","default":"` + accent + `"}}}}`,
		"templates/s.html": `{{define "s"}}{{.Setting "theme.accent"}}|{{.Setting "theme.palette"}}{{end}}`,
	}, register)
}

// pageMod serves the template "s" at /s.
func pageMod() module.Module {
	return regMod{"sp", func(r module.Registrar) {
		rd := r.Renderer()
		r.PublicRoute("GET", "/s", func(w http.ResponseWriter, req *http.Request) { rd.Render(w, req, 200, "s", nil) })
	}}
}

func TestThemeSettingsDefaultsAndDerive(t *testing.T) {
	derive := func(r module.ThemeRegistrar) error {
		r.DeriveSettings(func(v map[string]any) map[string]any {
			accent, _ := v["accent"].(string)
			v["accent"] = "changed by derive" // a derive must not change the stored values
			return map[string]any{"palette": "p" + accent}
		})
		return nil
	}
	a, _, _ := newApp(t, pageMod(), settingsTheme(t, "a", "#5E43B5", derive), settingsTheme(t, "b-x", "#000000", nil))
	s := createSite(t, a, "t.localhost", "a")
	ctx := context.Background()

	if body := get(a, "t.localhost", "/s").Body.String(); body != "#5E43B5|p#5E43B5" {
		t.Fatalf("defaults: %q", body)
	}
	put(t, a, s.ID, "theme_a", `{"accent":"#111111"}`)
	if body := get(a, "t.localhost", "/s").Body.String(); body != "#111111|p#111111" {
		t.Fatalf("saved: %q", body)
	}

	// Theme b-x has its own group and no derived values.
	if err := a.sites.SetTheme(ctx, s.ID, "b-x"); err != nil {
		t.Fatal(err)
	}
	a.cache.DropAll()
	if body := get(a, "t.localhost", "/s").Body.String(); body != "#000000|" {
		t.Fatalf("theme b-x: %q", body)
	}
	put(t, a, s.ID, "theme_b_x", `{"accent":"#222222"}`)

	// Back to a: its values are kept.
	if err := a.sites.SetTheme(ctx, s.ID, "a"); err != nil {
		t.Fatal(err)
	}
	a.cache.DropAll()
	if body := get(a, "t.localhost", "/s").Body.String(); body != "#111111|p#111111" {
		t.Fatalf("back to a: %q", body)
	}

	g, ok := a.settings.Group("theme_a")
	if !ok || g.Perm != "themes.manage" || g.Scope != module.ScopeSite || g.Label != "A" {
		t.Errorf("group = %+v, %v", g, ok)
	}
	if _, ok := a.settings.Group("theme_t"); ok {
		t.Error("a theme without settings has no group")
	}
}

func TestThemesManagePermission(t *testing.T) {
	a, _, _ := newApp(t)
	for _, p := range a.perms {
		if p.ID == "themes.manage" {
			if p.Label != "Change theme and its settings" || p.Group != "Site" || !slices.Equal(p.Defaults, []string{"site_owner"}) {
				t.Errorf("permission = %+v", p)
			}
			return
		}
	}
	t.Fatal("themes.manage is not registered")
}

func TestModuleSettingsGroupThemePrefixRefused(t *testing.T) {
	obj := json.RawMessage(`{"type":"object"}`)
	for _, id := range []string{"theme", "theme_x"} {
		_, err := New(t.Context(), testConfig(t), regMod{"m", func(r module.Registrar) {
			r.Settings(module.SettingsGroup{ID: id, Label: "X", Schema: obj})
		}})
		if err == nil || !strings.Contains(err.Error(), "reserved for themes") {
			t.Errorf("%s: err = %v", id, err)
		}
	}
}

func TestThemeRegistrarMisuse(t *testing.T) {
	prep := func(context.Context, map[string]any) (map[string]any, error) { return nil, nil }
	derive := func(map[string]any) map[string]any { return nil }
	files := map[string]string{
		"blocks/pricing.schema.json": `{"label":"Pricing","schema":{"type":"object"}}`,
		"blocks/pricing.html":        `{{define "block/pricing"}}<p>p</p>{{end}}`,
	}
	for name, c := range map[string]struct {
		reg  func(r module.ThemeRegistrar)
		want string
	}{
		"nil prepare":   {func(r module.ThemeRegistrar) { r.PrepareBlock("pricing", nil) }, `PrepareBlock "pricing" called with a nil func`},
		"empty type":    {func(r module.ThemeRegistrar) { r.PrepareBlock("", prep) }, `PrepareBlock called with an empty block type`},
		"twice":         {func(r module.ThemeRegistrar) { r.PrepareBlock("pricing", prep); r.PrepareBlock("pricing", prep) }, `PrepareBlock "pricing" called twice`},
		"unknown block": {func(r module.ThemeRegistrar) { r.PrepareBlock("faq", prep) }, `PrepareBlock "faq": the theme has no block "faq"`},
		"nil derive":    {func(r module.ThemeRegistrar) { r.DeriveSettings(nil) }, `DeriveSettings called with a nil func`},
		"derive twice":  {func(r module.ThemeRegistrar) { r.DeriveSettings(derive); r.DeriveSettings(derive) }, `DeriveSettings called twice`},
	} {
		th := testThemeReg(t, "p", files, func(r module.ThemeRegistrar) error { c.reg(r); return nil })
		_, err := New(context.Background(), themeCfg(t), th)
		if err == nil || !strings.Contains(err.Error(), `theme "p": `+c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}

func TestThemeBlocksReachModules(t *testing.T) {
	prep := func(_ context.Context, d map[string]any) (map[string]any, error) { d["cols"] = 3; return d, nil }
	a := testThemeReg(t, "a", map[string]string{
		"blocks/pricing.schema.json": `{"label":"Pricing","schema":{"type":"object"}}`,
		"blocks/pricing.html":        `{{define "block/pricing"}}<p>p</p>{{end}}`,
		"blocks/faq.schema.json":     `{"label":"FAQ","schema":{"type":"object"}}`,
		"blocks/faq.html":            `{{define "block/faq"}}<p>f</p>{{end}}`,
	}, func(r module.ThemeRegistrar) error { r.PrepareBlock("pricing", prep); return nil })
	var during, ready []module.ThemeBlockSet
	mod := regMod{"m", func(r module.Registrar) {
		during = r.ThemeBlocks()
		r.Ready(func() error { ready = r.ThemeBlocks(); return nil })
	}}
	if _, err := New(context.Background(), themeCfg(t), mod, a); err != nil {
		t.Fatal(err)
	}
	if during != nil {
		t.Errorf("during Register: %+v, want nil", during)
	}
	if len(ready) != 1 || ready[0].Theme != "a" || len(ready[0].Blocks) != 2 {
		t.Fatalf("ready = %+v", ready)
	}
	faq, pricing := ready[0].Blocks[0], ready[0].Blocks[1]
	if faq.Type != "faq" || faq.Label != "FAQ" || faq.Prepare != nil || pricing.Type != "pricing" || pricing.Prepare == nil {
		t.Fatalf("blocks = %+v", ready[0].Blocks)
	}
	if d, _ := pricing.Prepare(context.Background(), map[string]any{}); d["cols"] != 3 {
		t.Errorf("prepare = %v", d)
	}
}

func TestReadyErrorStopsStart(t *testing.T) {
	ran := 0
	mods := []module.Module{
		regMod{"m1", func(r module.Registrar) { r.Ready(func() error { ran++; return errors.New("boom") }) }},
		regMod{"m2", func(r module.Registrar) { r.Ready(nil) }},
	}
	_, err := New(context.Background(), themeCfg(t), mods[:1]...)
	if err == nil || err.Error() != `module "m1": boom` || ran != 1 {
		t.Fatalf("err = %v, ran %d", err, ran)
	}
	if _, err := New(context.Background(), themeCfg(t), mods[1]); err == nil || !strings.Contains(err.Error(), "Ready called with a nil func") {
		t.Fatalf("nil Ready: %v", err)
	}
}

func TestStartersLoaded(t *testing.T) {
	a, _, _ := newApp(t)
	d := a.themes()["default"]
	if d == nil {
		t.Fatal("no default theme")
	}
	var landing *theme.Starter
	for _, s := range d.Starters() {
		if s.ID == "landing" {
			landing = &s
		}
	}
	if landing == nil || landing.Type != "pages.page" || landing.Label == "" {
		t.Fatalf("starters = %+v", d.Starters())
	}
	var bs []struct {
		Type string         `json:"type"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(landing.Blocks, &bs); err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, b := range bs {
		types = append(types, b.Type)
	}
	if got := strings.Join(types, ","); got != "hero,paragraph,listing" {
		t.Errorf("blocks = %s", got)
	}
}
