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
