package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/adminapi"
	"openholm.com/core/events"
	"openholm.com/core/module"
)

// siteMod is a module with requirements whose Register runs fn.
type siteMod struct {
	name     string
	requires map[string]string
	fn       func(r module.Registrar)
}

func (m siteMod) Info() module.Info {
	return module.Info{Name: m.name, Version: "0.1.0", Description: "The " + m.name + " module", Requires: m.requires}
}

func (m siteMod) Register(r module.Registrar) error {
	if m.fn != nil {
		m.fn(r)
	}
	return nil
}

type redirectsIn struct {
	Site int64 `path:"site"`
}

type redirectsOut struct{ Body []string }

// moduleParts are content, pages (a collection, public routes and a fallback, needs content), seo (a menu item, a
// settings group, an API operation and a public route, needs content) and the theme "sample" that needs pages.
func moduleParts(t *testing.T) []module.Module {
	return []module.Module{
		siteMod{name: "content"},
		siteMod{name: "pages", requires: map[string]string{"content": ">=0.1.0"}, fn: func(r module.Registrar) {
			r.Permission(module.Permission{ID: "pages.edit", Label: "Edit pages", Group: "Pages", Defaults: []string{"editor"}})
			r.Collection(pagesDef(module.CollectionPerms{Edit: "pages.edit"}))
			rd := r.Renderer()
			r.PublicRoute("GET", "/", func(w http.ResponseWriter, req *http.Request) { rd.Render(w, req, 200, "hello", "home") })
			r.PublicRoute("GET", "/about", func(w http.ResponseWriter, req *http.Request) { rd.Render(w, req, 200, "hello", "about") })
			r.Fallback(10, func(w http.ResponseWriter, req *http.Request) bool {
				if req.URL.Path != "/old-about" {
					return false
				}
				http.Redirect(w, req, "/about", http.StatusMovedPermanently)
				return true
			})
		}},
		siteMod{name: "seo", requires: map[string]string{"content": ">=0.1.0", "admin-sdk": "^0.1"}, fn: func(r module.Registrar) {
			r.Permission(module.Permission{ID: "seo.redirects", Label: "Manage redirects", Group: "Site", Defaults: []string{"editor"}})
			r.AdminExtension(viteDist(), "src/index.tsx")
			r.AdminMenu(module.MenuItem{Section: module.SectionSiteGeneral, ID: "redirects", Label: "Redirects", Route: "/x/seo/redirects", Screen: "redirects", Perm: "seo.redirects", Order: 6})
			r.Settings(module.SettingsGroup{ID: "seo", Label: "SEO defaults", Perm: "seo.redirects", Order: 25,
				Schema: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}}}`)})
			r.API(func(api huma.API) {
				adminapi.Register(api, adminapi.Access{SitePerm: "seo.redirects"}, huma.Operation{
					OperationID: "redirects-list", Method: http.MethodGet, Path: "/sites/{site}/redirects",
				}, func(context.Context, *redirectsIn) (*redirectsOut, error) {
					return &redirectsOut{Body: []string{}}, nil
				})
			})
			r.PublicRoute("GET", "/robots.txt", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("User-agent: *\n")) })
		}},
		testTheme(t, "sample", map[string]string{
			"theme.json": `{"id":"sample","name":"Sample","version":"0.1.0","requires":{"modules":{"pages":">=0.1.0"},"optional":{"seo":">=0.1.0"}}}`,
		}),
	}
}

// switchModule turns a module on or off on a site through the admin API, as the owner.
func (e *adminEnv) switchModule(siteID int64, name string, on bool) {
	e.t.Helper()
	rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/modules/%s", siteID, name), map[string]bool{"enabled": on})
	if rec.Code != http.StatusOK {
		e.t.Fatalf("PUT module %s = %d %s", name, rec.Code, rec.Body)
	}
}

// manifestItems are the menu item ids of the manifest of a site, and its collection types.
// manifestExtensions are the modules whose admin extension the site's manifest lists.
func (e *adminEnv) manifestExtensions(siteID int64) []string {
	e.t.Helper()
	rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/manifest", siteID), nil)
	var m adminapi.Manifest
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		e.t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(m.Extensions))
}

func (e *adminEnv) manifestItems(siteID int64) ([]string, []string) {
	e.t.Helper()
	rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/manifest", siteID), nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	var m adminapi.Manifest
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		e.t.Fatal(err)
	}
	var items, colls []string
	for _, s := range m.Sections {
		for _, it := range s.Items {
			items = append(items, it.ID)
		}
	}
	for typ := range m.Collections {
		colls = append(colls, typ)
	}
	return items, colls
}

func wantCode(t *testing.T, rec interface{ Result() *http.Response }, status int, code string) {
	t.Helper()
	res := rec.Result()
	var p apiProblem
	json.NewDecoder(res.Body).Decode(&p)
	if res.StatusCode != status || p.Code != code {
		t.Fatalf("answer = %d %q, want %d %q", res.StatusCode, p.Code, status, code)
	}
}

func TestModuleOffGatesAdmin(t *testing.T) {
	e := newAdminEnv(t, moduleParts(t)...)
	two := createSite(t, e.a, "two.localhost", "t")
	e.switchModule(e.s.ID, "seo", false)
	e.switchModule(e.s.ID, "pages", false)

	items, colls := e.manifestItems(e.s.ID)
	for _, gone := range []string{"redirects", "site.seo", "pages.page"} {
		if slices.Contains(items, gone) {
			t.Errorf("site 1 menu has %q: %v", gone, items)
		}
	}
	if len(colls) != 0 {
		t.Errorf("site 1 collections = %v, want none", colls)
	}
	if !slices.Contains(items, "modules") {
		t.Errorf("site 1 menu lacks the Modules item: %v", items)
	}
	// The module's admin extension is not loaded where it is off: its screens and widgets fall away there.
	if got := e.manifestExtensions(e.s.ID); len(got) != 0 {
		t.Errorf("site 1 extensions = %v, want none", got)
	}
	if got := e.manifestExtensions(two.ID); !slices.Equal(got, []string{"seo"}) {
		t.Errorf("site 2 extensions = %v, want seo", got)
	}
	items, colls = e.manifestItems(two.ID)
	for _, there := range []string{"redirects", "site.seo", "pages.page"} {
		if !slices.Contains(items, there) {
			t.Errorf("site 2 menu lacks %q: %v", there, items)
		}
	}
	if !slices.Equal(colls, []string{"pages.page"}) {
		t.Errorf("site 2 collections = %v", colls)
	}

	// The module's operations, its settings group and its collection answer 404 on site 1 only.
	wantCode(t, e.do("owner", "GET", fmt.Sprintf("/sites/%d/redirects", e.s.ID), nil), 404, "module_off")
	if rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/redirects", two.ID), nil); rec.Code != 200 {
		t.Errorf("site 2 redirects = %d %s", rec.Code, rec.Body)
	}
	wantCode(t, e.do("owner", "PUT", fmt.Sprintf("/sites/%d/settings/seo", e.s.ID), map[string]string{"title": "x"}), 404, "module_off")
	if rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/settings/seo", two.ID), map[string]string{"title": "x"}); rec.Code != 200 {
		t.Errorf("site 2 settings put = %d %s", rec.Code, rec.Body)
	}
	rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/settings", e.s.ID), nil)
	if strings.Contains(rec.Body.String(), `"id":"seo"`) {
		t.Errorf("site 1 settings list has seo: %s", rec.Body)
	}
	wantCode(t, e.do("owner", "GET", fmt.Sprintf("/sites/%d/collections/pages.page/entries", e.s.ID), nil), 404, "module_off")
	if rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/collections/pages.page/entries", two.ID), nil); rec.Code != 200 {
		t.Errorf("site 2 pages = %d %s", rec.Code, rec.Body)
	}

	// On again: all back.
	e.switchModule(e.s.ID, "seo", true)
	if items, _ := e.manifestItems(e.s.ID); !slices.Contains(items, "redirects") || !slices.Contains(items, "site.seo") {
		t.Errorf("seo on again: menu = %v", items)
	}
	if got := e.manifestExtensions(e.s.ID); !slices.Equal(got, []string{"seo"}) {
		t.Errorf("seo on again: extensions = %v", got)
	}
	if rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/redirects", e.s.ID), nil); rec.Code != 200 {
		t.Errorf("seo on again: redirects = %d %s", rec.Code, rec.Body)
	}
}

func TestModuleOffGatesPublic(t *testing.T) {
	e := newAdminEnv(t, moduleParts(t)...)
	createSite(t, e.a, "two.localhost", "t")
	d := createSite(t, e.a, "d.localhost", "default")
	e.switchModule(e.s.ID, "pages", false)
	e.switchModule(e.s.ID, "seo", false)
	e.switchModule(d.ID, "pages", false)

	for path, want := range map[string]int{"/about": 404, "/old-about": 404, "/robots.txt": 404} {
		if rec := get(e.a, "t.localhost", path); rec.Code != want {
			t.Errorf("site 1 %s = %d, want %d", path, rec.Code, want)
		}
	}
	for path, want := range map[string]int{"/about": 200, "/old-about": 301, "/robots.txt": 200} {
		if rec := get(e.a, "two.localhost", path); rec.Code != want {
			t.Errorf("site 2 %s = %d, want %d", path, rec.Code, want)
		}
	}
	// The default theme with pages off: / is the empty page, other paths 404.
	rec := get(e.a, "d.localhost", "/")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "This site has no content yet") {
		t.Errorf("default site / = %d %s", rec.Code, rec.Body)
	}
	if rec := get(e.a, "d.localhost", "/about"); rec.Code != 404 {
		t.Errorf("default site /about = %d", rec.Code)
	}
}

// Review Focus 2: a page the render cache kept for a module must not be served once the module is off.
func TestDisabledModuleSkipsCachedRoute(t *testing.T) {
	e := newAdminEnv(t, moduleParts(t)...)
	var got []events.Event
	e.a.events.Subscribe("module.*", 0, func(_ context.Context, ev events.Event) { got = append(got, ev) })
	for range 2 {
		if rec := get(e.a, "t.localhost", "/about"); rec.Code != 200 {
			t.Fatalf("GET /about = %d", rec.Code)
		}
	}
	if e.a.cache.Len() == 0 {
		t.Fatal("/about is not in the render cache")
	}
	e.switchModule(e.s.ID, "pages", false)
	if rec := get(e.a, "t.localhost", "/about"); rec.Code != 404 {
		t.Fatalf("pages off: GET /about = %d %s, want 404", rec.Code, rec.Body)
	}
	e.switchModule(e.s.ID, "pages", true)
	if rec := get(e.a, "t.localhost", "/about"); rec.Code != 200 {
		t.Fatalf("pages on again: GET /about = %d, want 200", rec.Code)
	}
	want := []events.Event{
		{Name: events.ModuleDisabled, SiteID: e.s.ID, Module: "pages"},
		{Name: events.ModuleEnabled, SiteID: e.s.ID, Module: "pages"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
}

type moduleRow struct {
	Name, Version, Description string
	Enabled                    bool
	LockedBy                   *struct{ Kind, Name string }
}

func (e *adminEnv) modules(siteID int64) map[string]moduleRow {
	e.t.Helper()
	rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/modules", siteID), nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("modules = %d %s", rec.Code, rec.Body)
	}
	var rows []moduleRow
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		e.t.Fatal(err)
	}
	out := map[string]moduleRow{}
	for _, r := range rows {
		out[r.Name] = r
	}
	return out
}

func TestModuleLocks(t *testing.T) {
	e := newAdminEnv(t, moduleParts(t)...)
	s := createSite(t, e.a, "s.localhost", "sample")

	rows := e.modules(s.ID)
	if r := rows["pages"]; !r.Enabled || r.Version != "0.1.0" || r.Description != "The pages module" ||
		r.LockedBy == nil || r.LockedBy.Kind != "theme" || r.LockedBy.Name != "Sample" {
		t.Errorf("pages = %+v, want locked by theme Sample", r)
	}
	if r := rows["content"]; r.LockedBy == nil || r.LockedBy.Kind != "module" || r.LockedBy.Name != "pages" {
		t.Errorf("content = %+v, want locked by pages", r)
	}
	if r := rows["seo"]; r.LockedBy != nil {
		t.Errorf("seo = %+v, want free", r)
	}

	// A locked module refuses to switch off and says why.
	rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/modules/pages", s.ID), map[string]bool{"enabled": false})
	var p struct {
		Code     string
		LockedBy struct{ Kind, Name string }
	}
	json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != http.StatusConflict || p.Code != "module_locked" || p.LockedBy.Kind != "theme" || p.LockedBy.Name != "Sample" {
		t.Fatalf("PUT pages off = %d %s", rec.Code, rec.Body)
	}
	wantCode(t, e.do("owner", "PUT", fmt.Sprintf("/sites/%d/modules/content", s.ID), map[string]bool{"enabled": false}), 409, "module_locked")

	// On the theme "t" nothing needs pages: once pages and seo are off, content is free.
	if r := e.modules(e.s.ID)["pages"]; r.LockedBy != nil {
		t.Errorf("pages on theme t = %+v, want free", r)
	}
	e.switchModule(e.s.ID, "seo", false)
	e.switchModule(e.s.ID, "pages", false)
	if r := e.modules(e.s.ID)["content"]; r.LockedBy != nil {
		t.Errorf("content with pages and seo off = %+v, want free", r)
	}
	e.switchModule(e.s.ID, "content", false)
	// Switching pages on again switches on what it needs.
	e.switchModule(e.s.ID, "pages", true)
	if r := e.modules(e.s.ID)["content"]; !r.Enabled {
		t.Errorf("pages on: content = %+v, want on", r)
	}

	// Unknown module; and only modules.manage may switch.
	wantCode(t, e.do("owner", "PUT", fmt.Sprintf("/sites/%d/modules/nope", e.s.ID), map[string]bool{"enabled": false}), 404, "not_found")
	wantCode(t, e.do("editor", "GET", fmt.Sprintf("/sites/%d/modules", e.s.ID), nil), 403, "forbidden")
}

// formsMod needs seo, which needs content: a chain of three.
var formsMod = siteMod{name: "forms", requires: map[string]string{"seo": ">=0.1.0"}}

func TestModuleOffWhenRequirementOff(t *testing.T) {
	e := newAdminEnv(t, append(moduleParts(t), formsMod)...)
	ctx := context.Background()
	// A raw switch written directly: the state of a site when a module joined the build while its requirement was off.
	if err := e.a.sites.SetModule(ctx, e.s.ID, "content", false, 0); err != nil {
		t.Fatal(err)
	}
	rows := e.modules(e.s.ID)
	for _, name := range []string{"content", "pages", "seo", "forms"} {
		if rows[name].Enabled {
			t.Errorf("%s = on, want off (content is off)", name)
		}
	}
	items, colls := e.manifestItems(e.s.ID)
	for _, gone := range []string{"redirects", "site.seo", "pages.page"} {
		if slices.Contains(items, gone) {
			t.Errorf("menu has %q: %v", gone, items)
		}
	}
	if len(colls) != 0 {
		t.Errorf("collections = %v, want none", colls)
	}
	wantCode(t, e.do("owner", "GET", fmt.Sprintf("/sites/%d/redirects", e.s.ID), nil), 404, "module_off")
	if rec := get(e.a, "t.localhost", "/robots.txt"); rec.Code != 404 {
		t.Errorf("GET /robots.txt = %d, want 404", rec.Code)
	}
	if rec := get(e.a, "t.localhost", "/about"); rec.Code != 404 {
		t.Errorf("GET /about = %d, want 404", rec.Code)
	}
	h := &viewHelpers{app: e.a, ctx: ctx, siteID: e.s.ID}
	if h.ModuleOn("seo") {
		t.Error(".ModuleOn seo = true, want false")
	}
	if on, err := e.a.moduleOn(ctx, e.s.ID, "forms"); err != nil || on {
		t.Errorf("moduleOn forms = %v, %v, want false", on, err)
	}
	if on, err := e.a.moduleOn(ctx, e.s.ID, "nope"); err != nil || on {
		t.Errorf("moduleOn nope = %v, %v, want false", on, err)
	}

	// Switching forms on switches on seo and content and stores rows for them.
	e.switchModule(e.s.ID, "forms", true)
	rows = e.modules(e.s.ID)
	for _, name := range []string{"content", "pages", "seo", "forms"} {
		if !rows[name].Enabled {
			t.Errorf("forms on: %s = off, want on", name)
		}
	}
	for _, name := range []string{"forms", "seo", "content"} {
		if on, err := e.a.sites.ModuleOn(ctx, e.s.ID, name); err != nil || !on {
			t.Errorf("forms on: stored switch of %s = %v, %v, want on", name, on, err)
		}
	}
	if rec := get(e.a, "t.localhost", "/robots.txt"); rec.Code != 200 {
		t.Errorf("GET /robots.txt = %d, want 200", rec.Code)
	}
}

func TestSwitchOffEffectivelyOffModuleSticks(t *testing.T) {
	e := newAdminEnv(t, moduleParts(t)...)
	ctx := context.Background()
	var got []string
	e.a.events.Subscribe("module.*", 0, func(_ context.Context, ev events.Event) { got = append(got, ev.Name+":"+ev.Module) })
	if err := e.a.sites.SetModule(ctx, e.s.ID, "content", false, 0); err != nil {
		t.Fatal(err)
	}
	if e.modules(e.s.ID)["seo"].Enabled {
		t.Fatal("seo = on, want off (content is off)")
	}
	// seo has no row: switching it off stores the off and announces nothing.
	e.switchModule(e.s.ID, "seo", false)
	if len(got) != 0 {
		t.Errorf("events = %v, want none", got)
	}
	if on, err := e.a.sites.ModuleOn(ctx, e.s.ID, "seo"); err != nil || on {
		t.Errorf("stored seo = %v, %v, want off", on, err)
	}
	e.switchModule(e.s.ID, "content", true)
	rows := e.modules(e.s.ID)
	if rows["seo"].Enabled || !rows["pages"].Enabled || !rows["content"].Enabled {
		t.Errorf("content on: seo=%v pages=%v content=%v, want off, on, on", rows["seo"].Enabled, rows["pages"].Enabled, rows["content"].Enabled)
	}
	if want := []string{"module.enabled:content"}; !slices.Equal(got, want) {
		t.Errorf("events = %v, want %v", got, want)
	}
}

func TestSwitchThemeSeesEffectiveState(t *testing.T) {
	e := newAdminEnv(t, moduleParts(t)...)
	ctx := context.Background()
	// Theme "sample" needs pages, which has no row but needs content, which is off.
	if err := e.a.sites.SetModule(ctx, e.s.ID, "content", false, 0); err != nil {
		t.Fatal(err)
	}
	err := e.a.SwitchTheme(ctx, e.s.ID, "sample", nil, 0)
	var off *adminapi.ModulesOffError
	if !errors.As(err, &off) || !slices.Equal(off.Modules, []string{"pages"}) {
		t.Fatalf("SwitchTheme = %v, want ModulesOffError [pages]", err)
	}
	if err := e.a.SwitchTheme(ctx, e.s.ID, "sample", []string{"pages"}, 0); err != nil {
		t.Fatal(err)
	}
	rows := e.modules(e.s.ID)
	if !rows["pages"].Enabled || !rows["content"].Enabled {
		t.Errorf("pages=%v content=%v, want both on", rows["pages"].Enabled, rows["content"].Enabled)
	}
	if s, err := e.a.sites.ByID(ctx, e.s.ID); err != nil || s.Theme != "sample" {
		t.Errorf("theme = %q, %v, want sample", s.Theme, err)
	}
}

func TestStartEnablesThemeRequires(t *testing.T) {
	e := newAdminEnv(t, moduleParts(t)...)
	ctx := context.Background()
	s := createSite(t, e.a, "s.localhost", "sample") // sample requires pages
	// Raw switches a theme update or a CLI switch left behind: on s pages and content off; on e.s (theme "t")
	// content off, seo without a row.
	for _, id := range []int64{s.ID, e.s.ID} {
		if err := e.a.sites.SetModule(ctx, id, "content", false, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.a.sites.SetModule(ctx, s.ID, "pages", false, 0); err != nil {
		t.Fatal(err)
	}
	// The theme's optional seo does not count: stored off on s, it stays off.
	if err := e.a.sites.SetModule(ctx, s.ID, "seo", false, 0); err != nil {
		t.Fatal(err)
	}
	var evs []string
	e.a.events.Subscribe("module.*", 0, func(_ context.Context, ev events.Event) {
		if ev.SiteID == s.ID {
			evs = append(evs, ev.Name+":"+ev.Module)
		}
	})
	logs := quietLogs(t)
	if err := e.a.fixSiteModules(ctx); err != nil {
		t.Fatal(err)
	}
	if want := []string{"module.enabled:content", "module.enabled:pages"}; !slices.Equal(evs, want) {
		t.Errorf("events on s = %v, want %v", evs, want)
	}
	for _, c := range []struct {
		site int64
		name string
		want bool
	}{
		{s.ID, "content", true}, {s.ID, "pages", true}, {s.ID, "seo", false},
		{e.s.ID, "content", false}, {e.s.ID, "pages", false}, {e.s.ID, "seo", false},
	} {
		if on, err := e.a.moduleOn(ctx, c.site, c.name); err != nil || on != c.want {
			t.Errorf("site %d %s = %v, %v, want %v", c.site, c.name, on, err, c.want)
		}
	}
	got := logs.String()
	for _, want := range []string{
		fmt.Sprintf(`msg="module switched on for the site's theme" site=%d theme=sample module=content`, s.ID),
		fmt.Sprintf(`msg="module switched on for the site's theme" site=%d theme=sample module=pages`, s.ID),
		fmt.Sprintf(`msg="module off: a module it needs is off" site=%d module=seo needs=content`, e.s.ID),
		fmt.Sprintf(`msg="module off: a module it needs is off" site=%d module=pages needs=content`, e.s.ID),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("logs lack %s\n%s", want, got)
		}
	}
	if strings.Contains(got, fmt.Sprintf("site=%d theme=sample module=seo", s.ID)) {
		t.Errorf("seo is optional, it must not be switched on:\n%s", got)
	}
	logs.Reset()
	if err := e.a.fixSiteModules(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), "switched on") {
		t.Errorf("second run switched on again:\n%s", logs)
	}
}

func TestSiteThemeEnablesRequires(t *testing.T) {
	e := newAdminEnv(t, moduleParts(t)...)
	ctx := context.Background()
	for _, name := range []string{"pages", "content"} {
		if err := e.a.sites.SetModule(ctx, e.s.ID, name, false, 0); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	e.a.stdout = &out
	if err := e.a.siteTheme(ctx, []string{"--site", fmt.Sprint(e.s.ID), "--theme", "sample"}); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("site %[1]d: module content on\nsite %[1]d: module pages on\nsite %[1]d: theme sample\n", e.s.ID)
	if out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
	if on, err := e.a.moduleOn(ctx, e.s.ID, "pages"); err != nil || !on {
		t.Errorf("pages = %v, %v, want on", on, err)
	}
}

func TestCoreRequirementIsNoModule(t *testing.T) {
	mods := append(moduleParts(t), siteMod{name: "extra", requires: map[string]string{"core": "^0.1", "content": ">=0.1.0"}})
	e := newAdminEnv(t, mods...)
	ctx := context.Background()
	if on, err := e.a.moduleOn(ctx, e.s.ID, "extra"); err != nil || !on {
		t.Fatalf("extra = %v, %v, want on", on, err)
	}
	logs := quietLogs(t)
	if err := e.a.fixSiteModules(ctx); err != nil {
		t.Fatal(err)
	}
	if logs.Len() != 0 {
		t.Errorf("start logged for a module that needs the core:\n%s", logs)
	}
	// Off with content, back on with it.
	if err := e.a.sites.SetModule(ctx, e.s.ID, "content", false, 0); err != nil {
		t.Fatal(err)
	}
	if on, err := e.a.moduleOn(ctx, e.s.ID, "extra"); err != nil || on {
		t.Errorf("content off: extra = %v, %v, want off", on, err)
	}
	e.switchModule(e.s.ID, "extra", true)
	if on, err := e.a.moduleOn(ctx, e.s.ID, "extra"); err != nil || !on {
		t.Errorf("switched on: extra = %v, %v, want on", on, err)
	}
	logs.Reset()
	if err := e.a.fixSiteModules(ctx); err != nil {
		t.Fatal(err)
	}
	if logs.Len() != 0 {
		t.Errorf("start logged:\n%s", logs)
	}
}
