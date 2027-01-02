package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"
	"openholm.com/core/auth"
	"openholm.com/core/brand"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/settings"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

type manifestOut struct {
	Site struct {
		ID              int64    `json:"id"`
		Name            string   `json:"name"`
		DefaultLocale   string   `json:"defaultLocale"`
		Hosts           []string `json:"hosts"`
		TimeZone        string   `json:"timeZone"`
		EditorListItems int      `json:"editorListItems"`
		URLMode         string   `json:"urlMode"`
		EditLocales     []string `json:"editLocales"`
		ReadyNotice     bool     `json:"readyNotice"`
	} `json:"site"`
	Brand *struct {
		Logo, LogoDark *struct{ ID, Version string }
		LogoHasName    bool `json:"logoHasName"`
		Tokens         *struct{ Light, Dark map[string]string }
	} `json:"brand"`
	Permissions []string `json:"permissions"`
	Sections    []struct {
		ID, Label, Area string
		Groups          []struct{ ID, Label string } `json:"groups"`
		Items           []struct {
			ID, Label, Route, Group, Icon string
			Badge                         *struct {
				Count        int
				Label, Route string
			} `json:"badge"`
		}
	} `json:"sections"`
	MenuSlots   []struct{ Slot, Label string } `json:"menuSlots"`
	Collections map[string]struct {
		Label      string          `json:"label"`
		Kind       string          `json:"kind"`
		TitleField string          `json:"titleField"`
		DescField  string          `json:"descriptionField"`
		FixedSlugs []string        `json:"fixedSlugs"`
		Fields     json.RawMessage `json:"fields"`
		Blocks     map[string]struct {
			Label  string
			Schema json.RawMessage
		} `json:"blocks"`
		Starters []struct {
			ID, Label string
			Blocks    json.RawMessage
		} `json:"starters"`
		Patterns []struct {
			ID, Label, Description string
			Blocks                 json.RawMessage
		} `json:"patterns"`
		ListFields []string        `json:"listFields"`
		Perms      map[string]bool `json:"perms"`
	} `json:"collections"`
}

// items flattens the menu to "section/id" strings.
func (m manifestOut) items() string {
	var out []string
	for _, s := range m.Sections {
		for _, i := range s.Items {
			out = append(out, s.ID+"/"+i.ID)
		}
	}
	return strings.Join(out, ",")
}

func (c *collEnv) manifest(who string) manifestOut {
	c.t.Helper()
	rec := c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, withCookie(c.cookies[who]))
	if rec.Code != 200 {
		c.t.Fatalf("manifest for %s = %d %s", who, rec.Code, rec.Body)
	}
	var m manifestOut
	decode(c.t, rec, &m)
	return m
}

func TestManifestFiltered(t *testing.T) {
	c := newCollEnv(t)

	m := c.manifest("author")
	if m.Site.ID != c.s1.ID || m.Site.Name != c.s1.Name || m.Site.DefaultLocale != "en" || len(m.Site.Hosts) != 1 || m.Site.Hosts[0] != "one.localhost" {
		t.Errorf("site = %+v", m.Site)
	}
	if got := m.items(); got != "content/pages.page,media/media,workspace/sites,workspace/tokens" {
		t.Errorf("author items = %s", got)
	}
	if m.Sections[0].Label != "Content" || m.Sections[0].Items[0].Label != "Pages" || m.Sections[0].Items[0].Route != "/c/pages.page" {
		t.Errorf("sections = %+v", m.Sections)
	}
	if strings.Join(m.Permissions, ",") != "pages.create,pages.edit.own,media.upload" {
		t.Errorf("author permissions = %v", m.Permissions)
	}
	pg, ok := m.Collections["pages.page"]
	if !ok {
		t.Fatalf("collections = %+v", m.Collections)
	}
	want := map[string]bool{"create": true, "edit": false, "editOwn": true, "publish": false, "delete": false}
	for k, v := range want {
		if got, ok := pg.Perms[k]; !ok || got != v {
			t.Errorf("author perms[%s] = %v (present %v), want %v", k, got, ok, v)
		}
	}
	if pg.Label != "Pages" || pg.TitleField != "title" || len(pg.FixedSlugs) != 1 || pg.FixedSlugs[0] != "home" ||
		!strings.Contains(string(pg.Fields), `"properties"`) || pg.Blocks["hero"].Label != "Hero" || string(pg.Blocks["hero"].Schema) != `{"type":"object"}` ||
		pg.Blocks["pricing"].Label != "Pricing" {
		t.Errorf("collection = %+v", pg)
	}

	if got := c.manifest("editor").items(); got != "content/pages.page,media/media,site.look/menus,workspace/sites,workspace/tokens" {
		t.Errorf("editor items = %s", got)
	}
	if p := c.manifest("editor").Collections["pages.page"].Perms; !p["edit"] || !p["publish"] || !p["delete"] || p["editOwn"] {
		t.Errorf("editor perms = %v", p)
	}

	// A person who manages users sees People (and Sites, as everybody) but no content and no Media (no media permission);
	// the collection is not listed.
	cl := c.manifest("clerk")
	if got := cl.items(); got != "site.access/people,workspace/sites,workspace/tokens" || len(cl.Collections) != 0 {
		t.Errorf("clerk items = %s, collections = %v", got, cl.Collections)
	}

	// The owner sees roles, Domain and the owner-only Analytics settings too, and every permission.
	ow := c.manifest("owner")
	if got := ow.items(); got != "content/pages.page,media/media,site.general/domain,site.look/menus,site.look/site.site_branding,site.search/site.analytics,site.access/people,workspace/sites,workspace/roles,workspace/tokens,workspace/jobs,workspace/site.branding" {
		t.Errorf("owner items = %s", got)
	}
	// Sections come in the order of the core's list, each with its area.
	var gotSecs []string
	for _, sec := range ow.Sections {
		gotSecs = append(gotSecs, sec.ID+":"+sec.Label+":"+sec.Area)
	}
	if got, want := strings.Join(gotSecs, ","), "content:Content:main,media:Media:main,site.general:General:site,site.look:Look:site,site.search:Search:site,site.access:Access:site,workspace:Workspace:workspace"; got != want {
		t.Errorf("owner sections = %s, want %s", got, want)
	}
	if ow.Sections[2].Items[0].Route != "/settings/domain" || ow.Sections[3].Items[0].Route != "/menus" || ow.Sections[6].Items[1].Route != "/settings/roles" {
		t.Errorf("owner settings = %+v", ow.Sections)
	}
	if len(ow.MenuSlots) != 2 || ow.MenuSlots[0].Slot != "header" || ow.MenuSlots[1].Label != "Footer" {
		t.Errorf("menu slots = %+v, want the site theme's", ow.MenuSlots)
	}
	if len(ow.Permissions) != len(collPerms) {
		t.Errorf("owner permissions = %v", ow.Permissions)
	}
}

// The collection lists the active theme's starters for its own content type only; a theme with none
// gives an empty list, not null.
func TestManifestStarters(t *testing.T) {
	c := newCollEnv(t)
	st := c.manifest("editor").Collections["pages.page"].Starters
	if len(st) != 1 || st[0].ID != "landing" || st[0].Label != "Landing page" || string(st[0].Blocks) != `[{"type":"hero","data":{"title":"T"}}]` {
		t.Errorf("starters = %+v, want the pages.page starter of theme default only", st)
	}

	// A theme with none (or no lookup at all) gives [], not null, so the admin needs no null check.
	for name, d := range map[string]Deps{"no lookup": {}, "no starters": {Starters: func(string) []theme.Starter { return nil }}} {
		out, err := json.Marshal(d.startersFor("default", "pages.page"))
		if err != nil || string(out) != "[]" {
			t.Errorf("%s: starters = %s (%v), want []", name, out, err)
		}
	}
}

// A collection gets the theme's patterns whose every block type it offers; patterns ride as declared.
func TestManifestPatternsFiltered(t *testing.T) {
	c := newCollEnvFull(t, collPerms, nil, func(_ *bun.DB, d *Deps) {
		d.Patterns = func(themeID string) []theme.Pattern {
			if themeID != "default" {
				return nil
			}
			return []theme.Pattern{
				{ID: "a", Label: "A", Description: "Hero only", Blocks: json.RawMessage(`[{"type":"hero","data":{}}]`)},
				{ID: "b", Label: "B", Blocks: json.RawMessage(`[{"type":"hero"},{"type":"faq"}]`)},
				{ID: "c", Label: "C", Blocks: json.RawMessage(`[{"type":"pricing"}]`)},
			}
		}
	}, module.CollectionDef{Type: "blog.author", Label: "Authors", Section: "content", Perms: module.CollectionPerms{Edit: "pages.edit"}, Impl: newFakeColl()})
	m := c.manifest("editor")
	ps := m.Collections["pages.page"].Patterns
	if len(ps) != 2 || ps[0].ID != "a" || ps[1].ID != "c" || ps[0].Description != "Hero only" || string(ps[0].Blocks) != `[{"type":"hero","data":{}}]` {
		t.Errorf("pages patterns = %+v, want a and c", ps)
	}
	if ps := m.Collections["blog.author"].Patterns; ps == nil || len(ps) != 0 {
		t.Errorf("author patterns = %+v, want [] (no blocks)", ps)
	}
}

// The type's meta description field reaches the admin as declared; a type that names none sends "".
func TestManifestDescriptionField(t *testing.T) {
	if got := newCollEnv(t).manifest("editor").Collections["pages.page"].DescField; got != "" {
		t.Errorf("descriptionField = %q, want empty", got)
	}
	c := newCollEnvWith(t, func(d *module.CollectionDef) { d.DescriptionField = "summary" })
	if got := c.manifest("editor").Collections["pages.page"].DescField; got != "summary" {
		t.Errorf("descriptionField = %q, want summary", got)
	}
}

// Media is in the menu of whoever may upload or manage files; its badge counts the files used without alt text and
// opens the library filtered to them. No such file: no badge.
func TestManifestMediaBadge(t *testing.T) {
	c := newLibEnv(t)
	media := func(who string) (route string, badge string) {
		t.Helper()
		for _, s := range c.manifest(who).Sections {
			for _, it := range s.Items {
				if it.ID == "media" {
					if it.Badge != nil {
						badge = fmt.Sprintf("%d %s %s", it.Badge.Count, it.Badge.Label, it.Badge.Route)
					}
					return s.ID + " " + it.Label + " " + it.Route, badge
				}
			}
		}
		t.Fatalf("%s: no media item", who)
		return "", ""
	}
	if route, badge := media("author"); route != "media Media /media" || badge != "" {
		t.Errorf("author media = %q badge %q, want no badge", route, badge)
	}
	a, b := c.named("a.png", "image"), c.named("b.png", "image")
	c.useIn(a, "p1", "en", "/fields/cover", true)
	c.useIn(b, "p1", "en", "/blocks/0/data/image", true)
	c.useIn(b, "p2", "uk", "/fields/cover", false)
	for _, who := range []string{"author", "editor"} {
		if _, badge := media(who); badge != "2 media.lib.missingAlt /media?missingAlt=1" {
			t.Errorf("%s badge = %q", who, badge)
		}
	}

	// Numbers that cannot be read leave the badge out; the menu still comes.
	c.exec(`DROP TABLE core_media_uses`)
	if route, badge := media("author"); route != "media Media /media" || badge != "" {
		t.Errorf("without stats: media = %q badge %q", route, badge)
	}
}

func TestManifestNoRole(t *testing.T) {
	c := newCollEnv(t)
	for _, who := range []string{"nobody", "other"} {
		rec := c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, withCookie(c.cookies[who]))
		wantProblem(t, rec, 403, "forbidden")
	}
	wantProblem(t, c.do("GET", "/sites/99/manifest", nil, withCookie(c.cookies["owner"])), 404, "not_found")
	wantProblem(t, c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil), 401, "unauthenticated")
}

// The settings groups a person may edit are menu items of their own, each in the section its group names: General
// and Contact, Languages and Domain in site.general, Analytics in site.search, People in site.access, the workspace
// items last; the owner-only Analytics group is hidden from everybody else.
func TestManifestSettingsItems(t *testing.T) {
	s := newSettingsEnv(t)
	// A theme's settings group is shown in the Theme section, not as an item of its own.
	if err := s.store.Define(module.SettingsGroup{ID: "theme_default", Label: "Default", Perm: settings.PermSettings,
		Schema: json.RawMessage(`{"type":"object"}`)}); err != nil {
		t.Fatal(err)
	}
	settingsItems := func(c *http.Cookie) string {
		t.Helper()
		rec := s.do("GET", fmt.Sprintf("/sites/%d/manifest", s.s1.ID), nil, withCookie(c))
		if rec.Code != 200 {
			t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
		}
		var m manifestOut
		decode(t, rec, &m)
		var out []string
		for _, sec := range m.Sections {
			if sec.Area == "main" {
				continue
			}
			for _, i := range sec.Items {
				out = append(out, i.ID+"="+i.Route)
			}
		}
		return strings.Join(out, ",")
	}
	want := "site.general=/settings/site/general,site.contact=/settings/site/contact,languages=/settings/languages,domain=/settings/domain," +
		"site.site_branding=/settings/site/site_branding,site.analytics=/settings/site/analytics,people=/settings/people," +
		"sites=/settings/sites,roles=/settings/roles,tokens=/settings/tokens,jobs=/settings/jobs,site.branding=/settings/site/branding"
	if got := settingsItems(s.owner); got != want {
		t.Errorf("owner settings items =\n%s\nwant\n%s", got, want)
	}
	want = "site.general=/settings/site/general,site.contact=/settings/site/contact," +
		"languages=/settings/languages,people=/settings/people,sites=/settings/sites,tokens=/settings/tokens"
	if got := settingsItems(s.admin); got != want {
		t.Errorf("admin settings items =\n%s\nwant\n%s (no Analytics, Domain, Roles, Jobs)", got, want)
	}
	if got := settingsItems(s.editor); got != "sites=/settings/sites,tokens=/settings/tokens" {
		t.Errorf("editor settings items = %s", got)
	}
}

// nestedColl is a bare type of the editor's permissions.
func nestedColl(typ string, order int, tweak func(*module.CollectionDef)) module.CollectionDef {
	def := module.CollectionDef{
		Type: typ, Label: typ, Section: "content", Order: order, TitleField: "title",
		Perms: module.CollectionPerms{Edit: "pages.edit"},
	}
	if tweak != nil {
		tweak(&def)
	}
	return def
}

func (m manifestOut) item(id string) (route, group string, ok bool) {
	for _, s := range m.Sections {
		for _, i := range s.Items {
			if i.ID == id {
				return i.Route, i.Group, true
			}
		}
	}
	return "", "", false
}

func TestManifestCollectionModuleGroup(t *testing.T) {
	c := newCollEnvFull(t, collPerms, nil, func(_ *bun.DB, d *Deps) {
		d.PanelGroups = func() []module.PanelGroup { return []module.PanelGroup{{ID: "y", Label: "Y", Order: 15}} }
	},
		nestedColl("y.post", 20, func(d *module.CollectionDef) { d.Group = "y" }),
		nestedColl("y.cat", 21, func(d *module.CollectionDef) { d.Group, d.Route, d.Kind = "y", "/t/y.cat", "taxonomy" }),
	)
	m := c.manifest("editor")
	if got, want := m.items(), "content/pages.page,content/y.post,content/y.cat,media/media,site.look/menus,workspace/sites,workspace/tokens"; got != want {
		t.Errorf("items = %s, want %s", got, want)
	}
	for id, want := range map[string]string{"pages.page": "types", "y.post": "y", "y.cat": "y"} {
		if _, group, _ := m.item(id); group != want {
			t.Errorf("%s group = %q, want %q", id, group, want)
		}
	}
	if route, _, _ := m.item("y.cat"); route != "/t/y.cat" || m.Collections["y.cat"].Kind != "taxonomy" {
		t.Errorf("y.cat route %q kind %q", route, m.Collections["y.cat"].Kind)
	}
	for _, s := range m.Sections {
		got := fmt.Sprint(s.Groups)
		if s.ID == "content" && got != "[{y Y}]" || s.ID != "content" && len(s.Groups) != 0 {
			t.Errorf("section %s groups = %s", s.ID, got)
		}
	}
}

// A declared group whose items are all hidden (here: their module is off on the site) is not listed.
func TestManifestModuleGroupHiddenWhenEmpty(t *testing.T) {
	c := newCollEnvFull(t, collPerms, nil, func(_ *bun.DB, d *Deps) {
		d.PanelGroups = func() []module.PanelGroup { return []module.PanelGroup{{ID: "y", Label: "Y", Order: 15}} }
		d.ModuleOf = func(kind, id string) string {
			if kind == OwnedCollection && strings.HasPrefix(id, "y.") {
				return "y"
			}
			return ""
		}
		d.ModuleOn = func(_ context.Context, _ int64, m string) (bool, error) { return m != "y", nil }
	},
		nestedColl("y.post", 20, func(d *module.CollectionDef) { d.Group = "y" }),
	)
	m := c.manifest("editor")
	if got, want := m.items(), "content/pages.page,media/media,site.look/menus,workspace/sites,workspace/tokens"; got != want {
		t.Errorf("items = %s, want %s", got, want)
	}
	for _, s := range m.Sections {
		if len(s.Groups) != 0 {
			t.Errorf("section %s groups = %v, want none", s.ID, s.Groups)
		}
	}
	rec := c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, withCookie(c.cookies["editor"]))
	if strings.Contains(rec.Body.String(), `"groups"`) {
		t.Errorf("groups present: %s", rec.Body)
	}
}

// A group whose declaring module is off on the site is not listed, and the items of other modules that name it (a
// vocabulary taxonomy registers for blog) fall back to types.
func TestManifestGroupOfModuleOff(t *testing.T) {
	c := newCollEnvFull(t, collPerms, nil, func(_ *bun.DB, d *Deps) {
		d.PanelGroups = func() []module.PanelGroup { return []module.PanelGroup{{ID: "y", Label: "Y", Order: 15}} }
		d.ModuleOf = func(kind, id string) string {
			switch {
			case kind == OwnedGroup && id == "y":
				return "y"
			case kind == OwnedCollection && id == "y.cat":
				return "tax"
			}
			return ""
		}
		d.ModuleOn = func(_ context.Context, _ int64, m string) (bool, error) { return m != "y", nil }
	},
		nestedColl("y.cat", 21, func(d *module.CollectionDef) { d.Group = "y" }),
	)
	m := c.manifest("editor")
	if _, group, ok := m.item("y.cat"); !ok || group != "types" {
		t.Errorf("y.cat group = %q (found %v), want types", group, ok)
	}
	for _, s := range m.Sections {
		if len(s.Groups) != 0 {
			t.Errorf("section %s groups = %v, want none", s.ID, s.Groups)
		}
	}
}

// An item naming a group menuFor was not given shows in types.
func TestMenuForUnlistedGroupIsTypes(t *testing.T) {
	items := []module.MenuItem{{Section: "content", ID: "x", Label: "X", Group: "gone"}}
	got := menuFor(items, nil, map[string]bool{}, auth.User{})
	if len(got) != 1 || got[0].Items[0].Group != "types" || len(got[0].Groups) != 0 {
		t.Errorf("menu = %+v, want x in types, no groups", got)
	}
}

// A type's icon reaches the manifest item; a type without one has none.
func TestManifestItemIcon(t *testing.T) {
	c := newCollEnvExtra(t, collPerms, nil, nestedColl("y.post", 20, func(d *module.CollectionDef) { d.Icon = "newspaper" }))
	icons := map[string]string{}
	for _, s := range c.manifest("editor").Sections {
		for _, it := range s.Items {
			icons[it.ID] = it.Icon
		}
	}
	if icons["y.post"] != "newspaper" || icons["pages.page"] != "" {
		t.Errorf("icons = %v, want y.post newspaper, pages.page none", icons)
	}
}

func TestMenuForModuleGroups(t *testing.T) {
	items := []module.MenuItem{
		{Section: "content", ID: "a", Label: "A", Order: 10},
		{Section: "content", ID: "b.post", Label: "Posts", Order: 15, Group: "b"},
		{Section: "content", ID: "b.hidden", Label: "Hidden", Order: 16, Group: "b", Perm: "no.such"},
		{Section: "content", ID: "b.tags", Label: "Tags", Order: 17, Group: "b"},
		{Section: "content", ID: "z.x", Label: "X", Order: 5, Group: "z", Perm: "no.such"},
		{Section: "content", ID: "trash", Label: "Trash", Order: 95, Group: module.GroupFooter},
	}
	groups := []module.PanelGroup{{ID: "z", Label: "Z", Order: 20}, {ID: "b", Label: "B", Order: 15}}
	got := menuFor(items, groups, map[string]bool{}, auth.User{})
	var ids []string
	for _, s := range got {
		for _, i := range s.Items {
			ids = append(ids, s.ID+"/"+i.ID+">"+i.Group)
		}
	}
	if want := "content/a>types,content/b.post>b,content/b.tags>b,content/trash>footer"; strings.Join(ids, ",") != want {
		t.Errorf("menu = %v, want %s", ids, want)
	}
	if len(got) != 1 || fmt.Sprint(got[0].Groups) != "[{b B}]" {
		t.Errorf("groups = %+v, want [{b B}]", got)
	}
}

// Module groups come in Order, then ID; the fixed groups are never listed.
func TestMenuForGroupOrder(t *testing.T) {
	items := []module.MenuItem{
		{Section: "content", ID: "c1", Label: "C", Group: "c"},
		{Section: "content", ID: "a1", Label: "A", Group: "a"},
		{Section: "content", ID: "b1", Label: "B", Group: "b"},
		{Section: "content", ID: "w", Label: "W", Group: module.GroupWorkflow},
	}
	groups := []module.PanelGroup{{ID: "c", Label: "C", Order: 1}, {ID: "b", Label: "B", Order: 5}, {ID: "a", Label: "A", Order: 5}}
	got := menuFor(items, groups, map[string]bool{}, auth.User{})
	if len(got) != 1 || fmt.Sprint(got[0].Groups) != "[{c C} {a A} {b B}]" {
		t.Errorf("groups = %+v", got)
	}
}

func TestManifestTimeZoneAndListFields(t *testing.T) {
	c := newCollEnvWith(t, func(d *module.CollectionDef) { d.ListFields = []string{"tags", "author"} })
	m := c.manifest("editor")
	if m.Site.TimeZone != "UTC" {
		t.Errorf("default timeZone = %q, want UTC", m.Site.TimeZone)
	}
	if got := m.Collections["pages.page"].ListFields; !slices.Equal(got, []string{"tags", "author"}) {
		t.Errorf("listFields = %v", got)
	}
	general := fmt.Sprintf(`{"name":%q,"timeZone":"Europe/Kyiv"}`, c.s1.Name)
	if err := c.settings.Put(context.Background(), c.s1.ID, "general", json.RawMessage(general), 0); err != nil {
		t.Fatal(err)
	}
	if got := c.manifest("editor").Site.TimeZone; got != "Europe/Kyiv" {
		t.Errorf("timeZone = %q, want Europe/Kyiv", got)
	}
	// A type with no ListFields gives an empty list, never null.
	c2 := newCollEnv(t)
	rec := c2.do("GET", fmt.Sprintf("/sites/%d/manifest", c2.s1.ID), nil, withCookie(c2.cookies["editor"]))
	if !strings.Contains(rec.Body.String(), `"listFields":[]`) {
		t.Errorf("listFields not an empty list: %s", rec.Body)
	}
}

// The manifest carries general.editorListItems for the editor: 5 when unset, the stored value otherwise.
func TestManifestEditorListItems(t *testing.T) {
	c := newCollEnv(t)
	if got := c.manifest("editor").Site.EditorListItems; got != 5 {
		t.Errorf("default editorListItems = %d, want 5", got)
	}
	for _, n := range []int{0, 12} {
		general := fmt.Sprintf(`{"name":%q,"editorListItems":%d}`, c.s1.Name, n)
		if err := c.settings.Put(context.Background(), c.s1.ID, "general", json.RawMessage(general), 0); err != nil {
			t.Fatal(err)
		}
		if got := c.manifest("editor").Site.EditorListItems; got != n {
			t.Errorf("editorListItems = %d, want %d", got, n)
		}
	}
}

// The manifest tells the admin the site's URL mode.
func TestManifestURLMode(t *testing.T) {
	c := newCollEnv(t)
	if got := c.manifest("editor").Site.URLMode; got != "unprefixed" {
		t.Errorf("urlMode = %q, want unprefixed", got)
	}
	if err := c.sites.SetURLMode(context.Background(), c.s1.ID, site.URLPrefixed); err != nil {
		t.Fatal(err)
	}
	if got := c.manifest("editor").Site.URLMode; got != "prefixed" {
		t.Errorf("urlMode = %q, want prefixed", got)
	}
}

func TestManifestReadyNotice(t *testing.T) {
	// Neither channel configured.
	c := newCollEnv(t)
	if c.manifest("author").Site.ReadyNotice {
		t.Errorf("readyNotice = true with no channels, want false")
	}

	// Mail configured.
	cm := newCollEnvFull(t, collPerms, nil, func(_ *bun.DB, d *Deps) { d.Mailer = &fakeMailer{} })
	if !cm.manifest("author").Site.ReadyNotice {
		t.Errorf("readyNotice = false with mail configured, want true")
	}

	// Telegram bot configured, but no site chat id yet -> false; once set -> true.
	ct := newCollEnvFull(t, collPerms, nil, func(_ *bun.DB, d *Deps) { d.Telegram = &fakeTelegram{} })
	if ct.manifest("author").Site.ReadyNotice {
		t.Errorf("readyNotice = true with telegram bot but no chat id, want false")
	}
	general := fmt.Sprintf(`{"name":%q,"telegramChatId":"-100123"}`, ct.s1.Name)
	if err := ct.settings.Put(context.Background(), ct.s1.ID, "general", json.RawMessage(general), 0); err != nil {
		t.Fatal(err)
	}
	if !ct.manifest("author").Site.ReadyNotice {
		t.Errorf("readyNotice = false with telegram bot and chat id, want true")
	}
}

func TestManifestEditLocales(t *testing.T) {
	c := newCollEnv(t)
	if err := c.auth.SetSiteLocales(context.Background(), c.users["editor"].ID, c.s1.ID, []string{"en"}); err != nil {
		t.Fatal(err)
	}
	if got := c.manifest("editor").Site.EditLocales; len(got) != 1 || got[0] != "en" {
		t.Errorf("scoped editor editLocales = %v, want [en]", got)
	}
	if got := c.manifest("author").Site.EditLocales; got == nil || len(got) != 0 {
		t.Errorf("unscoped author editLocales = %#v, want []", got)
	}
	if got := c.manifest("owner").Site.EditLocales; got == nil || len(got) != 0 {
		t.Errorf("owner editLocales = %#v, want []", got)
	}
}

func TestManifestMediaHiddenWithoutMediaPerms(t *testing.T) {
	c := newCollEnvPerms(t, collPerms, nil)
	if _, err := c.auth.CreateRole(context.Background(), "Language editor", []string{"pages.edit"}); err != nil {
		t.Fatal(err)
	}
	tr := c.env.user("tr@site.test", false)
	id := c.env.roleIDByName("Language editor")
	if err := c.auth.SetSiteRole(context.Background(), tr.ID, c.s1.ID, &id); err != nil {
		t.Fatal(err)
	}
	c.cookies["tr"] = c.env.signIn("tr@site.test", goodPw)
	if got := c.manifest("tr").items(); got != "content/pages.page,workspace/sites,workspace/tokens" {
		t.Errorf("scoped-language editor items = %s, want no media", got)
	}
	if got := c.manifest("editor").items(); !strings.Contains(got, "media/media") {
		t.Errorf("editor items = %s, want media", got)
	}
	if got := c.manifest("owner").items(); !strings.Contains(got, "media/media") {
		t.Errorf("owner items = %s, want media", got)
	}
}

// Content items carry their group (types by default, Scheduled in workflow, Trash in the footer); items of the other
// sections carry none.
func TestManifestGroups(t *testing.T) {
	items := []module.MenuItem{
		{Section: module.SectionContent, ID: "pages.page", Label: "Pages", Route: "/c/pages.page", Order: 10},
		scheduledItem, trashItem,
		{Section: module.SectionMedia, ID: "media", Label: "Media", Route: "/media", Order: 50},
		{Section: module.SectionSiteLook, ID: "menus", Label: "Menus", Route: "/menus", Order: 15},
	}
	var got []string
	for _, s := range menuFor(items, nil, map[string]bool{}, auth.User{}) {
		for _, it := range s.Items {
			got = append(got, s.ID+"/"+it.ID+":"+it.Group)
		}
	}
	if want := "content/pages.page:types,content/scheduled:workflow,content/trash:footer,media/media:,site.look/menus:"; strings.Join(got, ",") != want {
		t.Errorf("groups = %s, want %s", strings.Join(got, ","), want)
	}
	if !IsGroup(module.SectionContent, module.GroupWorkflow) || IsGroup(module.SectionContent, "saved") || IsGroup(module.SectionSiteGeneral, module.GroupTypes) {
		t.Error("IsGroup: want only types, workflow and footer in content")
	}
}

// The pages collection lands in the types group of the manifest.
func TestManifestCollectionGroup(t *testing.T) {
	c := newCollEnv(t)
	m := c.manifest("owner")
	if m.Sections[0].ID != "content" || m.Sections[0].Items[0].Group != "types" {
		t.Errorf("content = %+v, want pages in types", m.Sections[0])
	}
	if m.Sections[1].ID != "media" || m.Sections[1].Items[0].Group != "" {
		t.Errorf("media = %+v, want no group", m.Sections[1])
	}
}

// A block type's icon and slash group reach the admin; a block without them sends neither key.
func TestManifestBlockIconGroup(t *testing.T) {
	c := newCollEnvWith(t, func(d *module.CollectionDef) {
		d.Blocks = func(string) map[string]module.BlockSchema {
			return map[string]module.BlockSchema{
				"hero": {Label: "Hero", Icon: "panel-top", Group: "sections"},
				"x":    {Label: "X"},
			}
		}
	})
	rec := c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, withCookie(c.cookies["editor"]))
	if rec.Code != 200 {
		t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	var m struct {
		Collections map[string]struct {
			Blocks map[string]map[string]json.RawMessage `json:"blocks"`
		} `json:"collections"`
	}
	decode(t, rec, &m)
	blocks := m.Collections["pages.page"].Blocks
	if string(blocks["hero"]["icon"]) != `"panel-top"` || string(blocks["hero"]["group"]) != `"sections"` {
		t.Errorf("hero = %s, want icon panel-top, group sections", blocks["hero"])
	}
	if _, ok := blocks["x"]["icon"]; ok {
		t.Errorf("x has icon: %s", blocks["x"])
	}
	if _, ok := blocks["x"]["group"]; ok {
		t.Errorf("x has group: %s", blocks["x"])
	}
}

// Theme texts sits in Site look after Theme, for themes.manage only.
func TestManifestTextsItem(t *testing.T) {
	s := newGrantEnv(t)
	items := func(c *http.Cookie) []string {
		t.Helper()
		rec := s.do("GET", fmt.Sprintf("/sites/%d/manifest", s.s1.ID), nil, withCookie(c))
		if rec.Code != 200 {
			t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
		}
		var m manifestOut
		decode(t, rec, &m)
		var out []string
		for _, sec := range m.Sections {
			for _, i := range sec.Items {
				out = append(out, i.ID+"="+i.Route)
			}
		}
		return out
	}
	got := strings.Join(items(s.owner), ",")
	if !strings.Contains(got, "theme=/settings/theme,texts=/settings/texts,") {
		t.Errorf("owner items = %s, want texts right after theme", got)
	}
	if got := strings.Join(items(s.editor), ","); strings.Contains(got, "texts=") {
		t.Errorf("editor items = %s, want no texts", got)
	}
}

// A block of kind global is offered whatever the theme's supports list, and carries its kind; other module blocks the
// supports leave out stay unsupported.
func TestManifestGlobalKindAlwaysOffered(t *testing.T) {
	def := module.CollectionDef{Type: "pages.page", Blocks: func(string) map[string]module.BlockSchema {
		return map[string]module.BlockSchema{
			"hero":   {Label: "Hero", Schema: json.RawMessage(`{"type":"object"}`)},
			"quote":  {Label: "Quote", Schema: json.RawMessage(`{"type":"object"}`)},
			"global": {Label: "Global block", Schema: json.RawMessage(`{"type":"object"}`), Kind: module.BlockKindGlobal},
		}
	}}
	sup := &theme.Supports{Blocks: map[string]theme.FieldList{"hero": {All: true}}}
	c := manifestCollection(def, "t", sup, map[string]bool{})
	if b, ok := c.Blocks["global"]; !ok || b.Kind != "global" {
		t.Errorf("global = %+v (%v), want offered with kind global", b, ok)
	}
	if _, ok := c.UnsupportedBlocks["global"]; ok {
		t.Error("global is listed as unsupported")
	}
	if _, ok := c.UnsupportedBlocks["quote"]; !ok {
		t.Error("quote is not unsupported")
	}
	if b := c.Blocks["hero"]; b.Kind != "" {
		t.Errorf("hero kind = %q, want empty", b.Kind)
	}
	out, err := json.Marshal(c.Blocks["hero"])
	if err != nil || strings.Contains(string(out), `"kind"`) {
		t.Errorf("hero = %s (%v), want no kind key", out, err)
	}
}

// siteBrandManifest is the manifest of site id as the owner.
func (c *collEnv) siteBrandManifest(id int64) manifestOut {
	c.t.Helper()
	rec := c.do("GET", fmt.Sprintf("/sites/%d/manifest", id), nil, withCookie(c.cookies["owner"]))
	if rec.Code != 200 {
		c.t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	var m manifestOut
	decode(c.t, rec, &m)
	return m
}

func (c *collEnv) saveSiteBrand(id int64, v map[string]any) {
	c.t.Helper()
	raw, _ := json.Marshal(v)
	if err := c.settings.Put(context.Background(), id, settings.SiteBrandingGroup, raw, 0); err != nil {
		c.t.Fatalf("save site branding %s: %v", raw, err)
	}
}

func TestManifestSiteBrand(t *testing.T) {
	c := newCollEnv(t)
	if m := c.siteBrandManifest(c.s1.ID); m.Brand != nil {
		t.Errorf("brand with nothing set = %+v", m.Brand)
	}
	logo := c.named("logo.png", media.KindImage)
	c.saveSiteBrand(c.s1.ID, map[string]any{"logo": map[string]any{"id": logo.PID}, "logoHasName": true, "accent": "#1d3557"})

	b := c.siteBrandManifest(c.s1.ID).Brand
	if b == nil || b.Logo == nil || b.Logo.ID != logo.PID || b.Logo.Version != logo.Version() || b.LogoDark != nil || !b.LogoHasName {
		t.Fatalf("brand = %+v", b)
	}
	want, _ := brand.Derive("#1d3557", "")
	if b.Tokens == nil || !maps.Equal(b.Tokens.Light, want.Light) || !maps.Equal(b.Tokens.Dark, want.Dark) {
		t.Errorf("tokens = %+v, want %+v", b.Tokens, want)
	}
	// The override belongs to its site.
	if m := c.siteBrandManifest(c.s2.ID); m.Brand != nil {
		t.Errorf("other site's brand = %+v", m.Brand)
	}
}

// A site that sets only its dark accent keeps the installation's light accent: "not set" means the installation's.
func TestManifestSiteBrandDarkOnly(t *testing.T) {
	c := newCollEnv(t)
	raw, _ := json.Marshal(map[string]any{"accent": "#1d3557"})
	if err := c.settings.Put(context.Background(), 0, settings.BrandingGroup, raw, 0); err != nil {
		t.Fatal(err)
	}
	c.saveSiteBrand(c.s1.ID, map[string]any{"accentDark": "#4cc3cb"})
	b := c.siteBrandManifest(c.s1.ID).Brand
	want, _ := brand.Derive("#1d3557", "#4cc3cb")
	if b == nil || b.Tokens == nil || !maps.Equal(b.Tokens.Light, want.Light) || !maps.Equal(b.Tokens.Dark, want.Dark) {
		t.Fatalf("tokens = %+v, want %+v", b, want)
	}
	// With no installation accent the light set is the default one, as before.
	raw, _ = json.Marshal(map[string]any{})
	if err := c.settings.Put(context.Background(), 0, settings.BrandingGroup, raw, 0); err != nil {
		t.Fatal(err)
	}
	b = c.siteBrandManifest(c.s1.ID).Brand
	want, _ = brand.Derive("", "#4cc3cb")
	if b == nil || b.Tokens == nil || !maps.Equal(b.Tokens.Light, want.Light) || !maps.Equal(b.Tokens.Dark, want.Dark) {
		t.Fatalf("tokens without installation accent = %+v, want %+v", b, want)
	}
}

func TestManifestSiteBrandTrashedLogo(t *testing.T) {
	c := newCollEnv(t)
	logo := c.named("logo.png", media.KindImage)
	c.saveSiteBrand(c.s1.ID, map[string]any{"logo": map[string]any{"id": logo.PID}, "logoHasName": true, "accent": "#1d3557"})
	if _, _, err := c.media.Trash(context.Background(), c.s1.ID, logo.PID); err != nil {
		t.Fatal(err)
	}
	b := c.siteBrandManifest(c.s1.ID).Brand
	if b == nil || b.Logo != nil || b.LogoDark != nil || b.Tokens == nil {
		t.Errorf("brand = %+v, want the tokens only", b)
	}
	if b != nil && b.LogoHasName {
		t.Error("logoHasName counts without a logo")
	}
	// Nothing left but a trashed logo: the site changes nothing.
	c.saveSiteBrand(c.s1.ID, map[string]any{"logo": map[string]any{"id": logo.PID}})
	if m := c.siteBrandManifest(c.s1.ID); m.Brand != nil {
		t.Errorf("brand with a trashed logo only = %+v", m.Brand)
	}
}

// The manifest lists the admin extensions of the modules on for the site, and a menu item's screen.
func TestManifestExtensions(t *testing.T) {
	c := newCollEnvFull(t, collPerms, nil, func(_ *bun.DB, d *Deps) {
		d.Menu = func() []module.MenuItem {
			return []module.MenuItem{
				{Section: module.SectionSiteGeneral, ID: "redirects", Label: "Redirects", Route: "/x/seo/redirects", Screen: "redirects"},
				{Section: module.SectionSiteGeneral, ID: "shop", Label: "Shop", Route: "/x/shop", Screen: "home"},
			}
		}
		d.Extensions = func() map[string]ManifestExtension {
			return map[string]ManifestExtension{
				"seo":  {Entry: "/assets/ext/seo/assets/index-1.js", CSS: []string{"/assets/ext/seo/assets/index-1.css"}},
				"shop": {Entry: "/assets/ext/shop/assets/index-2.js", CSS: []string{}},
			}
		}
		d.ModuleOf = func(kind, id string) string {
			switch {
			case kind == OwnedMenu && id == "site.general/redirects":
				return "seo"
			case kind == OwnedMenu && id == "site.general/shop":
				return "shop"
			}
			return ""
		}
		d.ModuleOn = func(_ context.Context, _ int64, m string) (bool, error) { return m != "shop", nil }
	})
	rec := c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, withCookie(c.cookies["editor"]))
	if rec.Code != 200 {
		t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	var m struct {
		Sections []struct {
			Items []struct {
				ID     string  `json:"id"`
				Screen *string `json:"screen"`
			} `json:"items"`
		} `json:"sections"`
		Extensions map[string]struct {
			Entry string   `json:"entry"`
			CSS   []string `json:"css"`
		} `json:"extensions"`
	}
	decode(t, rec, &m)
	if len(m.Extensions) != 1 || m.Extensions["seo"].Entry != "/assets/ext/seo/assets/index-1.js" ||
		len(m.Extensions["seo"].CSS) != 1 {
		t.Errorf("extensions = %+v, want seo only", m.Extensions)
	}
	screens := map[string]string{}
	for _, s := range m.Sections {
		for _, it := range s.Items {
			if it.Screen != nil {
				screens[it.ID] = *it.Screen
			}
		}
	}
	if len(screens) != 1 || screens["redirects"] != "redirects" {
		t.Errorf("screens = %v, want redirects only (shop's module is off; core items have none)", screens)
	}

	// Without extensions the field is an empty object, not null.
	c = newCollEnvFull(t, collPerms, nil, nil)
	rec = c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, withCookie(c.cookies["editor"]))
	if !strings.Contains(rec.Body.String(), `"extensions":{}`) {
		t.Errorf("manifest without extensions: %s", rec.Body)
	}
}

// abManifestEnv is the API with the themes "default" (named A), "b" and "c": A supports the module block hero with its
// title; B hero with title and lead, quote, the field intro, and has the block card of its own; neither supports video
// or uses hero's sub or the field summary. c's block gone is of no tested theme.
func abManifestEnv(t *testing.T) *collEnv {
	t.Helper()
	list := func(names ...string) theme.FieldList { return theme.FieldList{Names: names} }
	a := &theme.Supports{Blocks: map[string]theme.FieldList{"hero": list("title")},
		Types: map[string]theme.FieldList{"pages.page": list()}}
	b := &theme.Supports{Blocks: map[string]theme.FieldList{"hero": list("title", "lead"), "quote": list("text")},
		Types: map[string]theme.FieldList{"pages.page": list("intro")}}
	object := func(props ...string) json.RawMessage {
		for i, p := range props {
			props[i] = `"` + p + `":{"type":"string"}`
		}
		return json.RawMessage(`{"type":"object","properties":{` + strings.Join(props, ",") + `}}`)
	}
	return newCollEnvFull(t, collPerms, func(def *module.CollectionDef) {
		def.Fields = object("title", "intro", "summary")
		def.Blocks = func(th string) map[string]module.BlockSchema {
			out := map[string]module.BlockSchema{
				"hero":  {Label: "Hero", Schema: object("title", "lead", "sub")},
				"quote": {Label: "Quote", Schema: object("text")},
				"video": {Label: "Video"},
			}
			switch th {
			case "b":
				out["card"] = module.BlockSchema{Label: "Card", Schema: object("text")}
			case "c":
				out["gone"] = module.BlockSchema{Label: "Gone"}
			}
			return out
		}
	}, func(_ *bun.DB, d *Deps) {
		d.Starters = func(id string) []theme.Starter {
			return []theme.Starter{{ID: "start-" + id, Type: "pages.page", Blocks: json.RawMessage(`[]`)}}
		}
		d.Patterns = func(id string) []theme.Pattern {
			return []theme.Pattern{{ID: "pattern-" + id, Blocks: json.RawMessage(`[{"type":"hero"}]`)}}
		}
		d.Themes = func() []theme.Manifest {
			return []theme.Manifest{{ID: "b", Name: "B", Supports: b}, {ID: "c"},
				{ID: "default", Name: "A", Supports: a}}
		}
		d.MenuSlots = func(id string) []theme.MenuSlot {
			switch id {
			case "default":
				return []theme.MenuSlot{{Slot: "header", Label: "Header"}}
			case "b":
				return []theme.MenuSlot{{Slot: "header", Label: "Top"}, {Slot: "promo", Label: "Promo"}}
			}
			return nil
		}
	})
}

// abTest saves (and with running also starts) a test of site one with the theme b.
func (c *collEnv) abTest(running bool) {
	c.t.Helper()
	ctx := context.Background()
	if err := c.sites.SaveTest(ctx, c.s1.ID, "x", []site.Arm{{Theme: "b", Share: 10}}, 0); err != nil {
		c.t.Fatal(err)
	}
	if running {
		if err := c.sites.StartTest(ctx, c.s1.ID, time.Now(), 0); err != nil {
			c.t.Fatal(err)
		}
	}
}

func (c *collEnv) rawManifest() (string, Manifest) {
	c.t.Helper()
	rec := c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, withCookie(c.cookies["editor"]))
	if rec.Code != 200 {
		c.t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	var m Manifest
	decode(c.t, rec, &m)
	return rec.Body.String(), m
}

func TestManifestOfATest(t *testing.T) {
	c := abManifestEnv(t)
	before, m := c.rawManifest()
	if want := []ManifestTheme{{ID: "default", Name: "A"}}; !slices.Equal(m.Site.Themes, want) {
		t.Errorf("themes without a test = %+v", m.Site.Themes)
	}
	if strings.Contains(before, "onlyIn") {
		t.Errorf("onlyIn without a test: %s", before)
	}
	unused := func(schema json.RawMessage) string {
		var s struct {
			Properties map[string]map[string]any `json:"properties"`
		}
		if err := json.Unmarshal(schema, &s); err != nil {
			t.Fatal(err)
		}
		var out []string
		for name, p := range s.Properties {
			if p[module.UnusedMark] == true {
				out = append(out, name)
			}
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}

	for _, running := range []bool{false, true} {
		c.abTest(running)
		_, m := c.rawManifest()
		want := []ManifestTheme{{ID: "default", Name: "A"}, {ID: "b", Name: "B"}}
		if !slices.Equal(m.Site.Themes, want) {
			t.Errorf("running %v: themes = %+v", running, m.Site.Themes)
		}
		pg := m.Collections["pages.page"]
		if got := slices.Sorted(maps.Keys(pg.Blocks)); !slices.Equal(got, []string{"card", "hero", "quote"}) {
			t.Fatalf("running %v: blocks = %v", running, got)
		}
		for typ, want := range map[string]string{"hero": "", "quote": "B", "card": "B"} {
			if got := strings.Join(pg.Blocks[typ].OnlyIn, ","); got != want {
				t.Errorf("running %v: %s onlyIn = %q, want %q", running, typ, got, want)
			}
		}
		if got := unused(pg.Blocks["hero"].Schema); got != "sub" {
			t.Errorf("running %v: unused hero props = %q, want sub", running, got)
		}
		if got := unused(pg.Fields); got != "summary" {
			t.Errorf("running %v: unused fields = %q, want summary", running, got)
		}
		if got := slices.Sorted(maps.Keys(pg.UnsupportedBlocks)); !slices.Equal(got, []string{"video"}) {
			t.Errorf("running %v: unsupported = %v", running, got)
		}
		if got := slices.Sorted(maps.Keys(pg.UnavailableBlocks)); !slices.Equal(got, []string{"gone"}) {
			t.Errorf("running %v: unavailable = %v", running, got)
		}
		if len(pg.Starters) != 1 || pg.Starters[0].ID != "start-default" {
			t.Errorf("running %v: starters = %+v, want the first theme's", running, pg.Starters)
		}
		if len(pg.Patterns) != 1 || pg.Patterns[0].ID != "pattern-default" {
			t.Errorf("running %v: patterns = %+v, want the first theme's", running, pg.Patterns)
		}
	}

	if err := c.sites.DeleteTest(context.Background(), c.s1.ID); err != nil {
		t.Fatal(err)
	}
	if after, _ := c.rawManifest(); after != before {
		t.Errorf("manifest after the test =\n%s\nbefore\n%s", after, before)
	}
}

// While a test runs a block says which of its theme texts each theme does not use, and a theme's own type that it
// takes none.
func TestManifestUnusedByTheme(t *testing.T) {
	list := func(names ...string) theme.FieldList { return theme.FieldList{Names: names} }
	a := &theme.Supports{Blocks: map[string]theme.FieldList{"hero": list("title")}}
	b := &theme.Supports{Blocks: map[string]theme.FieldList{"hero": list("title", "lead"), "quote": list()}}
	const text = `{"type":"string","x-openholm-text":true}`
	hero := json.RawMessage(`{"type":"object","properties":{"title":` + text + `,"lead":` + text +
		`,"eyebrow":{"type":"string","x-openholm-theme-text":true},"note":{"type":"string"}}}`)
	quote := json.RawMessage(`{"type":"object","properties":{"by":` + text + `}}`)
	c := newCollEnvFull(t, collPerms, func(def *module.CollectionDef) {
		def.Blocks = func(th string) map[string]module.BlockSchema {
			out := map[string]module.BlockSchema{"hero": {Label: "Hero", Schema: hero}, "quote": {Label: "Quote", Schema: quote}}
			if th == "b" {
				out["card"] = module.BlockSchema{Label: "Card", Schema: quote}
			}
			return out
		}
	}, func(_ *bun.DB, d *Deps) {
		d.Themes = func() []theme.Manifest {
			return []theme.Manifest{{ID: "b", Name: "B", Supports: b}, {ID: "default", Name: "A", Supports: a}}
		}
	})
	_, m := c.rawManifest()
	blocks := m.Collections["pages.page"].Blocks
	if blocks["hero"].UnusedBy != nil {
		t.Errorf("unusedBy without a test = %v", blocks["hero"].UnusedBy)
	}
	c.abTest(false)
	_, m = c.rawManifest()
	blocks = m.Collections["pages.page"].Blocks
	for typ, want := range map[string]map[string][]string{
		"hero":  {"default": {"eyebrow", "lead"}, "b": {"eyebrow"}},
		"quote": {"default": {"by"}, "b": {"by"}},
	} {
		if got := blocks[typ].UnusedBy; !maps.EqualFunc(got, want, slices.Equal[[]string]) {
			t.Errorf("%s unusedBy = %v, want %v", typ, got, want)
		}
	}
	if !blocks["card"].ThemeOwn || blocks["hero"].ThemeOwn {
		t.Errorf("themeOwn: card %v, hero %v", blocks["card"].ThemeOwn, blocks["hero"].ThemeOwn)
	}
}

// A theme of the test the build lacks is not listed: the preview could not show it.
func TestManifestThemesSkipMissing(t *testing.T) {
	c := abManifestEnv(t)
	arms := []site.Arm{{Theme: "gone", Share: 10}, {Theme: "b", Share: 10}}
	if err := c.sites.SaveTest(context.Background(), c.s1.ID, "x", arms, 0); err != nil {
		t.Fatal(err)
	}
	_, m := c.rawManifest()
	want := []ManifestTheme{{ID: "default", Name: "A"}, {ID: "b", Name: "B"}}
	if !slices.Equal(m.Site.Themes, want) {
		t.Errorf("themes = %+v, want %+v", m.Site.Themes, want)
	}
}

func TestMenuSlotsOfATest(t *testing.T) {
	c := abManifestEnv(t)
	editor := withCookie(c.cookies["editor"])
	put := func() int {
		item := map[string]any{"id": -1, "kind": "link", "url": "/x", "labels": map[string]string{"en": "X"}}
		path := fmt.Sprintf("/sites/%d/menus/promo", c.s1.ID)
		return c.do("PUT", path, map[string]any{"items": []any{item}}, editor).Code
	}
	if code := put(); code != 404 {
		t.Errorf("promo without a test = %d, want 404", code)
	}
	c.abTest(false)
	_, m := c.rawManifest()
	want := []ManifestMenuSlot{{Slot: "header", Label: "Header"}, {Slot: "promo", Label: "Promo"}}
	if !slices.Equal(m.MenuSlots, want) {
		t.Errorf("menu slots = %+v, want %+v", m.MenuSlots, want)
	}
	if code := put(); code != 200 {
		t.Errorf("promo in a test = %d", code)
	}
	if _, m := c.rawManifest(); len(m.OrphanedMenus) != 0 {
		t.Errorf("orphaned = %v", m.OrphanedMenus)
	}
}
