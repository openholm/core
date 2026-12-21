package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/adminapi"
	"openholm.com/core/config"
	"openholm.com/core/events"
	"openholm.com/core/module"
)

// switchParts are content, pages and seo of moduleParts, and the theme "sample" that needs seo (as openholm.com/themes'
// starter does), with its own "hello" page and a menu slot "promo" the default theme lacks.
func switchParts(t *testing.T) []module.Module {
	return append(moduleParts(t)[:3:3], testTheme(t, "sample", map[string]string{
		"theme.json": `{"id":"sample","name":"Sample","version":"0.2.0","description":"A sample theme",
			"requires":{"modules":{"seo":">=0.1.0"}},"menus":[{"slot":"header","label":"Header"},{"slot":"promo","label":"Promo"}]}`,
		"templates/hello.html": `{{define "hello"}}<p>sample layout</p>{{end}}`,
	}))
}

type themeOut struct {
	ID, Name, Version, Description string
	MissingModules                 []string
}

type themeState struct {
	Current  themeOut
	Themes   []themeOut
	Settings *adminapi.SettingsGroupOut
}

func (e *adminEnv) theme(siteID int64) themeState {
	e.t.Helper()
	rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/theme", siteID), nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET theme = %d %s", rec.Code, rec.Body)
	}
	var out themeState
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestThemeSwitch(t *testing.T) {
	// A module's "hello" page, which the sample theme draws its own way.
	tpl := regMod{"tpl", func(r module.Registrar) {
		r.Templates(fstest.MapFS{"hello.html": {Data: []byte(`{{define "hello"}}<p>module hello</p>{{end}}`)}})
	}}
	e := newAdminEnv(t, append(switchParts(t), tpl)...)
	d := createSite(t, e.a, "d.localhost", "default")
	var got []events.Event
	for _, name := range []string{events.ThemeSwitched, events.SiteChanged} {
		e.a.events.Subscribe(name, 0, func(_ context.Context, ev events.Event) { got = append(got, ev) })
	}
	for range 2 {
		if rec := get(e.a, "d.localhost", "/about"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "module hello") {
			t.Fatalf("GET /about on default = %d %s", rec.Code, rec.Body)
		}
	}
	if e.a.cache.Len() == 0 {
		t.Fatal("/about is not in the render cache")
	}

	st := e.theme(d.ID)
	if st.Current.ID != "default" || st.Current.Name != "Default" || st.Current.Version == "" {
		t.Errorf("current = %+v", st.Current)
	}
	var ids []string
	for _, th := range st.Themes {
		ids = append(ids, th.ID)
		if th.ID == "sample" && (th.Version != "0.2.0" || th.Description != "A sample theme" || len(th.MissingModules) != 0) {
			t.Errorf("sample = %+v", th)
		}
	}
	if !slices.Contains(ids, "default") || !slices.Contains(ids, "sample") || !slices.Contains(ids, "t") {
		t.Errorf("themes = %v", ids)
	}

	rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/theme", d.ID), map[string]any{"theme": "sample"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT theme = %d %s", rec.Code, rec.Body)
	}
	// At once, without a restart: the cached page is gone.
	if rec := get(e.a, "d.localhost", "/about"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "sample layout") {
		t.Fatalf("GET /about after the switch = %d %s", rec.Code, rec.Body)
	}
	if cur := e.theme(d.ID).Current.ID; cur != "sample" {
		t.Errorf("current after the switch = %q", cur)
	}
	want := []events.Event{{Name: events.ThemeSwitched, SiteID: d.ID}, {Name: events.SiteChanged, SiteID: d.ID}}
	if !slices.Equal(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}

	// The same theme again changes nothing; an unknown one is refused; editors may not switch.
	got = nil
	if rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/theme", d.ID), map[string]any{"theme": "sample"}); rec.Code != 200 || len(got) != 0 {
		t.Errorf("same theme = %d, events %+v", rec.Code, got)
	}
	problemAt(t, e.do("owner", "PUT", fmt.Sprintf("/sites/%d/theme", d.ID), map[string]any{"theme": "nope"}), 422, "/theme", "no such theme")
	wantCode(t, e.do("editor", "GET", fmt.Sprintf("/sites/%d/theme", e.s.ID), nil), 403, "forbidden")
	wantCode(t, e.do("editor", "PUT", fmt.Sprintf("/sites/%d/theme", e.s.ID), map[string]any{"theme": "sample"}), 403, "forbidden")
}

func TestThemeSwitchNeedsModule(t *testing.T) {
	e := newAdminEnv(t, switchParts(t)...)
	d := createSite(t, e.a, "d.localhost", "default")
	e.switchModule(d.ID, "seo", false)

	for _, th := range e.theme(d.ID).Themes {
		if th.ID == "sample" && !slices.Equal(th.MissingModules, []string{"seo"}) {
			t.Errorf("sample missing = %v, want [seo]", th.MissingModules)
		}
	}
	rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/theme", d.ID), map[string]any{"theme": "sample"})
	var p struct {
		Code    string
		Modules []string
	}
	json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != http.StatusUnprocessableEntity || p.Code != "modules_off" || !slices.Equal(p.Modules, []string{"seo"}) {
		t.Fatalf("PUT sample with seo off = %d %s", rec.Code, rec.Body)
	}
	if cur := e.theme(d.ID).Current.ID; cur != "default" {
		t.Fatalf("refused switch changed the theme to %q", cur)
	}

	// "Enable seo and switch".
	rec = e.do("owner", "PUT", fmt.Sprintf("/sites/%d/theme", d.ID), map[string]any{"theme": "sample", "enableModules": []string{"seo"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT sample enabling seo = %d %s", rec.Code, rec.Body)
	}
	if r := e.modules(d.ID)["seo"]; !r.Enabled || r.LockedBy == nil || r.LockedBy.Name != "Sample" {
		t.Errorf("seo = %+v, want on and locked by Sample", r)
	}
	if cur := e.theme(d.ID).Current.ID; cur != "sample" {
		t.Errorf("current = %q", cur)
	}
}

// Switching off a module that is already off answers as done, even when something needs it (a theme set
// from the CLI while the module was off).
func TestModuleOffAgainWhileLocked(t *testing.T) {
	e := newAdminEnv(t, switchParts(t)...)
	s := createSite(t, e.a, "s.localhost", "sample")
	if err := e.a.sites.SetModule(context.Background(), s.ID, "seo", false, 0); err != nil {
		t.Fatal(err)
	}
	rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/modules/seo", s.ID), map[string]bool{"enabled": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT seo off again = %d %s", rec.Code, rec.Body)
	}
}

// themedColl is a collection over fixed entries (by id), each read whole by Get.
type themedColl struct {
	stubColl
	entries []module.Entry
}

func (c themedColl) List(_ context.Context, siteID int64, locale string) ([]module.Entry, error) {
	var out []module.Entry
	for _, e := range c.entries {
		if e.SiteID == siteID && e.Locale == locale {
			out = append(out, module.Entry{ID: e.ID, DocID: e.DocID, Locale: e.Locale, Status: e.Status})
		}
	}
	return out, nil
}

func (c themedColl) Get(_ context.Context, siteID int64, id string) (module.Entry, error) {
	for _, e := range c.entries {
		if e.SiteID == siteID && e.ID == id {
			return e, nil
		}
	}
	return module.Entry{}, module.ErrEntryNotFound
}

// pricingParts are switchParts whose pages collection holds entries of site 2 with blocks: the theme "sample"
// declares the block type "sample-pricing", every theme has "paragraph".
func pricingParts(t *testing.T) []module.Module {
	blocks := func(typs ...string) json.RawMessage {
		var bs []string
		for i, typ := range typs {
			bs = append(bs, fmt.Sprintf(`{"id":"b%05d","type":%q,"data":{}}`, i, typ))
		}
		return json.RawMessage("[" + strings.Join(bs, ",") + "]")
	}
	entry := func(id, doc, locale string, draft json.RawMessage, live json.RawMessage) module.Entry {
		e := module.Entry{ID: id, DocID: doc, SiteID: 2, Locale: locale, Status: "draft", Blocks: draft}
		if live != nil {
			e.Status, e.Live = "published", &module.LiveCopy{Blocks: live}
		}
		return e
	}
	coll := themedColl{entries: []module.Entry{
		entry("e1", "d1", "en", blocks("paragraph", "sample-pricing"), nil),
		entry("e1uk", "d1", "uk", blocks("sample-pricing"), nil), // the same document: counted once
		entry("e2", "d2", "en", blocks("paragraph"), blocks("sample-pricing")),
		entry("e3", "d3", "en", blocks("paragraph"), blocks("paragraph")),
		entry("e4", "d4", "en", blocks("gone"), nil), // a type no theme declares is not a theme block
	}}
	def := pagesDef(module.CollectionPerms{Edit: "pages.edit"})
	def.Impl = coll
	def.Blocks = func(theme string) map[string]module.BlockSchema {
		out := map[string]module.BlockSchema{"paragraph": {Label: "Paragraph"}}
		if theme == "sample" {
			out["sample-pricing"] = module.BlockSchema{Label: "Pricing"}
		}
		return out
	}
	parts := switchParts(t)
	parts[1] = siteMod{name: "pages", requires: map[string]string{"content": ">=0.1.0"}, fn: func(r module.Registrar) {
		r.Permission(module.Permission{ID: "pages.edit", Label: "Edit pages", Group: "Pages", Defaults: []string{"editor"}})
		r.Collection(def)
	}}
	return parts
}

func TestThemeImpact(t *testing.T) {
	e := newAdminEnv(t, pricingParts(t)...)
	s := createSite(t, e.a, "s.localhost", "sample")
	if s.ID != 2 {
		t.Fatalf("site id = %d, want 2", s.ID)
	}
	if err := e.a.sites.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	impact := func(to string) (int, []string) {
		t.Helper()
		rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/theme/impact?to=%s", s.ID, to), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("impact to %s = %d %s", to, rec.Code, rec.Body)
		}
		var out struct {
			PagesWithUnavailableBlocks int
			LostMenuSlots              []string
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.PagesWithUnavailableBlocks, out.LostMenuSlots
	}
	if n, lost := impact("default"); n != 2 || !slices.Equal(lost, []string{"promo"}) {
		t.Errorf("sample → default: pages %d, lost slots %v; want 2, [promo]", n, lost)
	}
	if n, lost := impact("sample"); n != 0 || len(lost) != 0 {
		t.Errorf("sample → sample: pages %d, lost slots %v", n, lost)
	}
	wantCode(t, e.do("owner", "GET", fmt.Sprintf("/sites/%d/theme/impact?to=nope", s.ID), nil), 404, "not_found")

	// On the default theme the editor gets the sample block types as unavailable, with the theme's name.
	if rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/theme", s.ID), map[string]any{"theme": "default"}); rec.Code != 200 {
		t.Fatalf("PUT default = %d %s", rec.Code, rec.Body)
	}
	rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/manifest", s.ID), nil)
	var m adminapi.Manifest
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	c := m.Collections["pages.page"]
	if _, ok := c.Blocks["sample-pricing"]; ok {
		t.Errorf("default site blocks = %v", c.Blocks)
	}
	want := map[string]adminapi.ManifestUnavailableBlock{"sample-pricing": {Theme: "sample", ThemeName: "Sample", Label: "Pricing"}}
	if fmt.Sprint(c.UnavailableBlocks) != fmt.Sprint(want) {
		t.Errorf("unavailable blocks = %+v, want %+v", c.UnavailableBlocks, want)
	}
}

// The theme's settings are edited in the Theme section only: theme-get carries the active theme's group,
// settings-put saves it, and the generic settings list leaves every theme group out.
func TestThemeSettingsInThemeSection(t *testing.T) {
	e := newAdminEnv(t, switchParts(t)...)
	d := createSite(t, e.a, "d.localhost", "default")
	st := e.theme(d.ID)
	if st.Settings == nil || st.Settings.ID != "theme_default" || !strings.Contains(string(st.Settings.Schema), "accent") {
		t.Fatalf("settings = %+v", st.Settings)
	}
	rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/settings/theme_default", d.ID), map[string]string{"accent": "#5e43b5"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT theme settings = %d %s", rec.Code, rec.Body)
	}
	if v := string(e.theme(d.ID).Settings.Value); !strings.Contains(v, "#5e43b5") {
		t.Errorf("value after save = %s", v)
	}
	rec = e.do("owner", "GET", fmt.Sprintf("/sites/%d/settings", d.ID), nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"id":"theme_`) {
		t.Errorf("settings list = %d %s, want no theme groups", rec.Code, rec.Body)
	}
	// A theme without settings has none.
	if rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/theme", d.ID), map[string]any{"theme": "t"}); rec.Code != 200 {
		t.Fatalf("PUT t = %d %s", rec.Code, rec.Body)
	}
	if s := e.theme(d.ID).Settings; s != nil {
		t.Errorf("settings of t = %+v, want none", s)
	}
}

// signIn adds a person holding a role with perms on the site, signed in as who.
func (e *adminEnv) signIn(who string, siteID int64, perms ...string) {
	e.t.Helper()
	ctx := context.Background()
	r, err := e.a.auth.CreateRole(ctx, "Role of "+who, perms)
	if err != nil {
		e.t.Fatal(err)
	}
	u, err := e.a.auth.CreateUser(ctx, who+"@example.test", who, "correct horse battery staple", false)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.a.auth.SetSiteRole(ctx, u.ID, siteID, &r.ID); err != nil {
		e.t.Fatal(err)
	}
	if e.tokens[who], err = e.a.auth.NewSession(ctx, u.ID, "test", "127.0.0.1"); err != nil {
		e.t.Fatal(err)
	}
}

// A theme switch switches on only the modules the target theme requires that are off, and only for a caller
// who may also manage modules; a refusal writes nothing.
func TestThemeSwitchEnablesOnlyNeededModules(t *testing.T) {
	e := newAdminEnv(t, switchParts(t)...)
	d := createSite(t, e.a, "d.localhost", "default")
	e.switchModule(d.ID, "seo", false)
	e.switchModule(d.ID, "pages", false)
	put := func(who string, body map[string]any) *httptest.ResponseRecorder {
		return e.do(who, "PUT", fmt.Sprintf("/sites/%d/theme", d.ID), body)
	}
	unchanged := func(when string) {
		t.Helper()
		rows := e.modules(d.ID)
		if rows["seo"].Enabled || rows["pages"].Enabled {
			t.Errorf("%s: modules switched on: seo %v, pages %v", when, rows["seo"].Enabled, rows["pages"].Enabled)
		}
		if cur := e.theme(d.ID).Current.ID; cur != "default" {
			t.Errorf("%s: theme = %q", when, cur)
		}
	}
	notNeeded := func(rec *httptest.ResponseRecorder, want ...string) {
		t.Helper()
		var p struct {
			Code    string
			Modules []string
		}
		json.Unmarshal(rec.Body.Bytes(), &p)
		if rec.Code != http.StatusUnprocessableEntity || p.Code != "modules_not_needed" || !slices.Equal(p.Modules, want) {
			t.Errorf("answer = %d %s, want 422 modules_not_needed %v", rec.Code, rec.Body, want)
		}
	}

	// Same theme: nothing to switch on; a module not in the build, or one the theme does not require, is refused.
	notNeeded(put("owner", map[string]any{"theme": "default", "enableModules": []string{"forms"}}), "forms")
	notNeeded(put("owner", map[string]any{"theme": "default", "enableModules": []string{"seo"}}), "seo") // optional for default
	unchanged("same theme")
	// Target sample requires seo, not pages.
	notNeeded(put("owner", map[string]any{"theme": "sample", "enableModules": []string{"seo", "pages"}}), "pages")
	unchanged("not required")

	// themes.manage alone may switch themes, not modules.
	e.signIn("designer", d.ID, adminapi.PermThemes)
	wantCode(t, put("designer", map[string]any{"theme": "sample", "enableModules": []string{"seo"}}), 403, "forbidden")
	unchanged("designer")
	wantCode(t, put("designer", map[string]any{"theme": "sample"}), 422, "modules_off")

	// With modules.manage too: switched.
	e.signIn("admin", d.ID, adminapi.PermThemes, adminapi.PermModules)
	if rec := put("admin", map[string]any{"theme": "sample", "enableModules": []string{"seo"}}); rec.Code != http.StatusOK {
		t.Fatalf("admin = %d %s", rec.Code, rec.Body)
	}
	rows := e.modules(d.ID)
	if !rows["seo"].Enabled || rows["pages"].Enabled {
		t.Errorf("after the switch: seo %v, pages %v; want seo only", rows["seo"].Enabled, rows["pages"].Enabled)
	}
	if cur := e.theme(d.ID).Current.ID; cur != "sample" {
		t.Errorf("theme = %q", cur)
	}
}

// The Theme section holds the site's languages: a themes.manage-only role (no site.settings, so no locales-list)
// still edits the per-language theme fields.
func TestThemeStateHasLocales(t *testing.T) {
	e := newAdminEnv(t, switchParts(t)...)
	d := createSite(t, e.a, "d.localhost", "default")
	e.signIn("designer", d.ID, adminapi.PermThemes)
	rec := e.do("designer", "GET", fmt.Sprintf("/sites/%d/theme", d.ID), nil)
	var st struct {
		Locales []struct {
			Code   string
			Hidden bool
		}
	}
	json.Unmarshal(rec.Body.Bytes(), &st)
	if rec.Code != http.StatusOK || len(st.Locales) == 0 || st.Locales[0].Code != d.DefaultLocale {
		t.Errorf("GET theme as designer = %d %s, want the site's languages", rec.Code, rec.Body)
	}
}

// Two copies on one database: copy B has the site's module switches cached when copy A switches seo off. B's theme
// switch reads the switches anew under the switch lock, so the sample theme, which needs seo, is refused at once,
// before B polled the change log.
func TestThemeSwitchReadsSwitchesFresh(t *testing.T) {
	quietLogs(t)
	ctx := context.Background()
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
	a := openApp(t, cfg, t0, switchParts(t)...)
	b := openApp(t, cfg, t0, switchParts(t)...)
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	d := createSite(t, a, "d.localhost", "default")
	if on, err := b.moduleOn(ctx, d.ID, "seo"); err != nil || !on {
		t.Fatalf("seo on B = %v, %v; want on", on, err)
	}
	if err := a.SetModule(ctx, d.ID, "seo", false, 0); err != nil {
		t.Fatal(err)
	}
	var off *adminapi.ModulesOffError
	if err := b.SwitchTheme(ctx, d.ID, "sample", nil, 0); !errors.As(err, &off) || !slices.Equal(off.Modules, []string{"seo"}) {
		t.Fatalf("switch on B after seo went off on A = %v, want modules off [seo]", err)
	}
	// And B's module switch sees A's theme: seo is needed by sample once A switched to it.
	if err := a.SwitchTheme(ctx, d.ID, "sample", []string{"seo"}, 0); err != nil {
		t.Fatal(err)
	}
	var locked *adminapi.LockedError
	if err := b.SetModule(ctx, d.ID, "seo", false, 0); !errors.As(err, &locked) {
		t.Fatalf("seo off on B while A's theme needs it = %v, want locked", err)
	}
}
