package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"openholm.com/core/adminapi"
	"openholm.com/core/auth"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

func themeImpactOf(t *testing.T, e *adminEnv, who string, s site.Site, to string) adminapi.ThemeImpact {
	t.Helper()
	rec := e.do(who, "GET", fmt.Sprintf("/sites/%d/theme/impact?to=%s", s.ID, to), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("impact to %s = %d %s", to, rec.Code, rec.Body)
	}
	var out adminapi.ThemeImpact
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantPages(t *testing.T, what string, got, want []adminapi.ImpactPage) {
	t.Helper()
	if got == nil {
		t.Errorf("%s = null, want a list", what)
	}
	if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
		t.Errorf("%s = %+v, want %+v", what, got, want)
	}
}

// impactParts are pricingParts with titles and more ways to hold a block: twice on one page, and in the draft and the
// live copy with different types.
func impactParts(t *testing.T) []module.Module {
	parts := pricingParts(t)
	coll := themedColl{entries: []module.Entry{
		{ID: "e1", DocID: "d1", SiteID: 2, Locale: "en", Title: "Home", Blocks: json.RawMessage(`[{"type":"paragraph"}]`)},
		{ID: "e2", DocID: "d2", SiteID: 2, Locale: "en", Title: "Services",
			Blocks: json.RawMessage(`[{"type":"sample-pricing"},{"type":"paragraph"},{"type":"sample-pricing"}]`),
			Live:   &module.LiveCopy{Blocks: json.RawMessage(`[{"type":"sample-pricing"},{"type":"sample-video"}]`)}},
		{ID: "e1uk", DocID: "d1", SiteID: 2, Locale: "uk", Title: "Головна", Blocks: json.RawMessage(`[{"type":"sample-pricing"}]`)},
		{ID: "e2uk", DocID: "d2", SiteID: 2, Locale: "uk", Fields: json.RawMessage(`{"title":"Послуги"}`), Blocks: json.RawMessage(`[{"type":"sample-video"}]`)},
	}}
	def := pagesDef(module.CollectionPerms{Edit: "pages.edit"})
	def.Impl, def.TitleField = coll, "title"
	def.Blocks = func(theme string) map[string]module.BlockSchema {
		out := map[string]module.BlockSchema{"paragraph": {Label: "Paragraph"}}
		if theme == "sample" {
			out["sample-pricing"] = module.BlockSchema{Label: "Pricing"}
			out["sample-video"] = module.BlockSchema{Label: "Video"}
		}
		return out
	}
	parts[1] = siteMod{name: "pages", requires: map[string]string{"content": ">=0.1.0"}, fn: func(r module.Registrar) {
		r.Permission(module.Permission{ID: "pages.edit", Label: "Edit pages", Group: "Pages", Defaults: []string{"editor"}})
		r.Collection(def)
	}}
	return parts
}

func TestThemeImpactNamesPagesAndBlocks(t *testing.T) {
	e := newAdminEnv(t, impactParts(t)...)
	s := createSite(t, e.a, "s.localhost", "sample")
	if err := e.a.sites.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	got := themeImpactOf(t, e, "owner", s, "default")
	if got.PagesWithUnavailableBlocks != 2 || got.BlockPagesRestricted != 0 {
		t.Errorf("count = %d, restricted %d; want 2, 0", got.PagesWithUnavailableBlocks, got.BlockPagesRestricted)
	}
	page := func(doc, entry, locale, title string, live bool, items ...string) adminapi.ImpactPage {
		return adminapi.ImpactPage{Type: "pages.page", Doc: doc, Entry: entry, Locale: locale, Title: title, Items: items, LiveOnly: live}
	}
	wantPages(t, "blockPages", got.BlockPages, []adminapi.ImpactPage{
		page("d1", "e1uk", "uk", "Головна", false, "Pricing"),
		page("d2", "e2", "en", "Services", false, "Pricing"),
		page("d2", "e2", "en", "Services", true, "Video"),
		page("d2", "e2uk", "uk", "Послуги", false, "Video"),
	})
	wantPages(t, "hiddenErrorPages", got.HiddenErrorPages, nil)

	// A role that may switch the theme but not view pages learns how many, never which.
	ctx := context.Background()
	role, err := e.a.auth.CreateRole(ctx, "Designer", []string{adminapi.PermThemes})
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.a.auth.CreateUser(ctx, "designer@example.test", "designer", "correct horse battery staple", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.a.auth.SetSiteRole(ctx, u.ID, s.ID, &role.ID); err != nil {
		t.Fatal(err)
	}
	if e.tokens["designer"], err = e.a.auth.NewSession(ctx, u.ID, "test", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	got = themeImpactOf(t, e, "designer", s, "default")
	if got.PagesWithUnavailableBlocks != 2 || got.BlockPagesRestricted != 2 {
		t.Errorf("designer: count = %d, restricted %d; want 2, 2", got.PagesWithUnavailableBlocks, got.BlockPagesRestricted)
	}
	wantPages(t, "designer: blockPages", got.BlockPages, nil)
}

func TestThemeImpactNamesHiddenErrors(t *testing.T) {
	e := newAdminEnv(t, supportsParts(t)...)
	s := createSite(t, e.a, "s.localhost", "sample")
	got := themeImpactOf(t, e, "owner", s, "default")
	wantPages(t, "hiddenErrorPages", got.HiddenErrorPages, []adminapi.ImpactPage{
		{Type: "pages.page", Doc: "d4", Entry: "e4", Locale: "en", Items: []string{"summary"}},
		{Type: "pages.page", Doc: "d5", Entry: "e5", Locale: "en", Items: []string{"Paragraph (block 1)"}},
	})
	// A module block the new theme does not render is named as well.
	d := themeImpactOf(t, e, "owner", s, "sample")
	wantPages(t, "blockPages", d.BlockPages, []adminapi.ImpactPage{
		{Type: "pages.page", Doc: "d1", Entry: "e1", Locale: "en", Items: []string{"Hero"}},
		{Type: "pages.page", Doc: "d6", Entry: "e6", Locale: "en", Items: []string{"Hero"}},
	})
}

func TestMCPThemeImpactNamesPages(t *testing.T) {
	e := newAdminEnv(t, supportsParts(t)...)
	s := createSite(t, e.a, "s.localhost", "sample")
	cs := mcpSession(t, e, e.pat("owner", auth.NewAccessToken{AllSites: true, MaySettings: true}))
	got := callOK[adminapi.ThemeImpact](t, cs, "theme_impact", map[string]any{"site": s.ID, "theme": "default"})
	if len(got.BlockPages) != 1 || got.BlockPages[0].Entry != "e3" || !got.BlockPages[0].LiveOnly ||
		strings.Join(got.BlockPages[0].Items, ",") != "Pricing" || len(got.HiddenErrorPages) != 2 {
		t.Errorf("theme_impact = %+v", got)
	}
}

// A value the current theme hides and another shows stays listed for that theme once a test makes its schema error an
// issue of the page; an error the current theme shows as well is not one the switch brings.
func TestImpactKeepsHiddenErrors(t *testing.T) {
	bad := func(pointers ...string) (out []module.FieldError) {
		for _, p := range pointers {
			out = append(out, module.FieldError{Pointer: p, Message: "bad"})
		}
		return out
	}
	paragraph := json.RawMessage(`[{"type":"paragraph","data":{}}]`)
	hero := json.RawMessage(`[{"type":"hero","data":{}}]`)
	entry := func(id, doc string, blocks json.RawMessage) module.Entry {
		return module.Entry{ID: id, DocID: doc, SiteID: 2, Locale: "en", Status: "draft", Blocks: blocks}
	}
	entries := []module.Entry{entry("e1", "d1", paragraph), entry("e2", "d2", paragraph), entry("e3", "d3", hero),
		entry("e4", "d4", paragraph)}
	hidden := [][]module.FieldError{bad("/fields/summary"), bad("/blocks/0/data/note"), bad("/blocks/0/data/title"),
		nil}
	for i := range entries {
		entries[i].Warnings = hidden[i]
	}
	entries[3].Issues = bad("/fields/intro", "/blocks/0/data/text") // the current theme shows both
	parts := supportsParts(t)
	def := pagesDef(module.CollectionPerms{Edit: "pages.edit"})
	def.Impl, def.TitleField = themedColl{entries: entries}, "title"
	def.Fields = json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"},` +
		`"summary":{"type":"string"},"intro":{"type":"string"}}}`)
	def.Blocks = func(string) map[string]module.BlockSchema {
		return map[string]module.BlockSchema{
			"paragraph": {Label: "Paragraph", Schema: json.RawMessage(
				`{"type":"object","properties":{"text":{"type":"string"},"note":{"type":"string"}}}`)},
			"hero": {Label: "Hero", Schema: json.RawMessage(
				`{"type":"object","properties":{"title":{"type":"string"}}}`)},
		}
	}
	parts[1] = siteMod{name: "pages", requires: map[string]string{"content": ">=0.1.0"}, fn: func(r module.Registrar) {
		r.Permission(module.Permission{ID: "pages.edit", Label: "Edit pages", Group: "Pages",
			Defaults: []string{"editor"}})
		r.Collection(def)
	}}
	e := newAdminEnv(t, parts...)
	s := createSite(t, e.a, "s.localhost", "sample")
	ctx := context.Background()
	page := func(doc, id string, items ...string) adminapi.ImpactPage {
		return adminapi.ImpactPage{Type: "pages.page", Doc: doc, Entry: id, Locale: "en", Items: items}
	}
	want := []adminapi.ImpactPage{page("d1", "e1", "summary"), page("d2", "e2", "Paragraph (block 1)"),
		page("d3", "e3", "Hero (block 1)")}
	check := func(what string) {
		t.Helper()
		got := themeImpactOf(t, e, "owner", s, "default")
		wantPages(t, what+": hiddenErrorPages", got.HiddenErrorPages, want)
		if got.PagesWithHiddenErrors != 3 {
			t.Errorf("%s: count = %d, want 3", what, got.PagesWithHiddenErrors)
		}
	}
	check("without a test")
	if err := e.a.SaveThemeTest(ctx, s.ID, "x", []site.Arm{{Theme: "default", Share: 10}}, 0); err != nil {
		t.Fatal(err)
	}
	// A tested theme shows the values: their errors are issues of the page now.
	for i := range hidden {
		entries[i].Issues, entries[i].Warnings = append(entries[i].Issues, hidden[i]...), nil
	}
	check("draft")
	if err := e.a.StartThemeTest(ctx, s.ID, nil, 0); err != nil {
		t.Fatal(err)
	}
	check("running")
}

// A text for one theme (a block's themes) is listed for the theme it is written for and for no other.
func TestImpactNamesAThemeText(t *testing.T) {
	text := func(id, doc, theme string) module.Entry {
		return module.Entry{ID: id, DocID: doc, SiteID: 2, Locale: "en", Status: "draft",
			Blocks:   json.RawMessage(`[{"type":"hero","data":{}}]`),
			Warnings: []module.FieldError{{Pointer: "/blocks/0/themes/" + theme + "/title", Message: "bad"}}}
	}
	parts := supportsParts(t)
	def := pagesDef(module.CollectionPerms{Edit: "pages.edit"})
	def.Impl, def.TitleField = themedColl{entries: []module.Entry{text("e1", "d1", "default")}}, "title"
	def.Fields = json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}}}`)
	def.Blocks = func(string) map[string]module.BlockSchema {
		return map[string]module.BlockSchema{"hero": {Label: "Hero", Schema: json.RawMessage(
			`{"type":"object","properties":{"title":{"type":"string"}}}`)}}
	}
	parts[1] = siteMod{name: "pages", requires: map[string]string{"content": ">=0.1.0"}, fn: func(r module.Registrar) {
		r.Permission(module.Permission{ID: "pages.edit", Label: "Edit pages", Group: "Pages",
			Defaults: []string{"editor"}})
		r.Collection(def)
	}}
	parts = append(parts, testTheme(t, "third", map[string]string{
		"theme.json": `{"id":"third","name":"Third","version":"0.1.0"}`}))
	e := newAdminEnv(t, parts...)
	s := createSite(t, e.a, "s.localhost", "sample")
	wantPages(t, "to the text's theme", themeImpactOf(t, e, "owner", s, "default").HiddenErrorPages,
		[]adminapi.ImpactPage{{Type: "pages.page", Doc: "d1", Entry: "e1", Locale: "en", Items: []string{"Hero (block 1)"}}})
	wantPages(t, "to another theme", themeImpactOf(t, e, "owner", s, "third").HiddenErrorPages, nil)
}
