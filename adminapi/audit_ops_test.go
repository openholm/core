package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/uptrace/bun"

	"openholm.com/core/auth"
	"openholm.com/core/media"
	"openholm.com/core/menus"
	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// liveFakeColl wraps fakeColl to implement module.LiveChecker for audit scope tests.
type liveFakeColl struct {
	*fakeColl
	liveIssues   map[string][]module.FieldError
	liveWarnings map[string][]module.FieldError
}

func (f *liveFakeColl) CheckLive(ctx context.Context, siteID int64, id string) ([]module.FieldError, []module.FieldError, bool, error) {
	e, err := f.Get(ctx, siteID, id)
	if err != nil {
		return nil, nil, false, err
	}
	if e.Live == nil {
		return nil, nil, false, nil
	}
	return f.liveIssues[id], f.liveWarnings[id], true, nil
}

func newAuditEnv(t *testing.T, extra ...module.CollectionDef) (*collEnv, *liveFakeColl) {
	t.Helper()
	var lfc *liveFakeColl
	c := newCollEnvFull(t, collPerms, func(d *module.CollectionDef) {
		mediaFields(d)
		// Add a ref field pointing to pages.page alongside mediaFields.
		d.Fields = json.RawMessage(`{"type": "object", "properties": {"title": {"type": "string"},
			"cover": ` + media.Field(media.FieldOpts{Types: []string{"image", "svg"}, Pair: true, Title: "Cover"}) + `,
			"related": {"type": "array", "items": {"type": "string"}, "x-openholm-widget": "ref", "x-openholm-ref": {"types": ["pages.page"], "max": 5}}}}`)
		lfc = &liveFakeColl{
			fakeColl:     d.Impl.(*fakeColl),
			liveIssues:   map[string][]module.FieldError{},
			liveWarnings: map[string][]module.FieldError{},
		}
		d.Impl = lfc
	}, func(b *bun.DB, d *Deps) {
		d.MenuSlots = func(string) []theme.MenuSlot {
			return []theme.MenuSlot{{Slot: "header", Label: "Header"}}
		}
	}, extra...)
	return c, lfc
}

func (c *collEnv) audit(who, query string) SiteAuditOut {
	c.t.Helper()
	rec := c.do("GET", fmt.Sprintf("/sites/%d/audit%s", c.s1.ID, query), nil, withCookie(c.cookies[who]))
	if rec.Code != http.StatusOK {
		c.t.Fatalf("GET audit%s = %d %s", query, rec.Code, rec.Body)
	}
	var out SiteAuditOut
	decode(c.t, rec, &out)
	return out
}

func TestSiteAuditChecks(t *testing.T) {
	c, _ := newAuditEnv(t)
	ctx := context.Background()
	img := c.file(c.s1.ID, media.KindImage)

	// Published target page (clean).
	c.fc.put(module.Entry{
		ID: "p-live", DocID: "doc-live", SiteID: c.s1.ID, Locale: "en", Slug: "live", Status: "published",
		Fields: raw(t, map[string]any{"title": "Live"}),
		Blocks: raw(t, []any{}),
		Live:   &module.LiveCopy{Slug: "live", Fields: raw(t, map[string]any{"title": "Live"}), Blocks: raw(t, []any{})},
	})
	// Draft-only target page (not published).
	c.fc.put(module.Entry{
		ID: "p-draft", DocID: "doc-draft", SiteID: c.s1.ID, Locale: "en", Slug: "draft-target", Status: "draft",
		Fields: raw(t, map[string]any{"title": "Draft Target"}),
		Blocks: raw(t, []any{}),
	})
	// Entry with SEO warning, schema issue, theme warning, missing alt, deleted file, broken ref, broken docref, outdated translation.
	c.fc.put(module.Entry{
		ID: "p-bad", DocID: "doc-bad", SiteID: c.s1.ID, Locale: "en", Slug: "bad", Status: "draft",
		Fields: raw(t, map[string]any{
			"title":   "Bad",
			"cover":   mediaVal(img.PID, ""),
			"related": []string{"doc-live", "doc-draft", "doc-missing"},
		}),
		Blocks: raw(t, []any{
			imageBlock("000000000000", "Gone"),
			map[string]any{
				"id": "b2", "type": "paragraph",
				"data": map[string]any{"spans": []any{
					map[string]any{"text": "ok", "docref": map[string]any{"type": "pages.page", "doc": "doc-live"}},
					map[string]any{"text": "unpub", "docref": map[string]any{"type": "pages.page", "doc": "doc-draft"}},
					map[string]any{"text": "gone", "docref": map[string]any{"type": "pages.page", "doc": "doc-gone"}},
				}},
			},
		}),
		Issues: []module.FieldError{{Pointer: "/fields/title", Message: "required"}},
		Warnings: []module.FieldError{
			{Pointer: "/fields/description", Message: "No description", Advice: true, Kind: module.KindSEO},
			{Pointer: "/blocks/0", Message: "Block from theme other", Advice: false},
			{Pointer: "/blocks/1/data/doc", Message: "Global block not found", Advice: true, Kind: module.KindBrokenLink},
		},
		Outdated: true, SourceLocale: "uk", SourceVersion: 3,
	})

	// Menu with a live page (ok), a draft page (unpublished), a missing page (missing) and a hidden missing page (skipped).
	if err := c.menus.Save(ctx, c.s1.ID, "header", []menus.Item{
		{ID: -1, Kind: menus.KindPage, Type: "pages.page", Doc: "doc-live", Labels: map[string]string{"en": "Live"}},
		{ID: -2, Kind: menus.KindPage, Type: "pages.page", Doc: "doc-draft", Labels: map[string]string{"en": "Draft Link"}},
		{ID: -3, Kind: menus.KindPage, Type: "pages.page", Doc: "doc-missing", Labels: map[string]string{"en": "Gone Link"}},
		{ID: -4, Kind: menus.KindPage, Type: "pages.page", Doc: "doc-missing", Labels: map[string]string{"en": "Hidden"}, Hidden: true},
	}, c.users["owner"].ID); err != nil {
		t.Fatal(err)
	}

	out := c.audit("owner", "")
	if out.Scope != "draft" {
		t.Errorf("scope = %q, want draft", out.Scope)
	}
	if out.Summary.EntriesChecked != 3 {
		t.Errorf("entriesChecked = %d, want 3", out.Summary.EntriesChecked)
	}
	wantByKind := map[string]int{
		AuditKindSchema:              1,
		AuditKindMissingAlt:          1,
		AuditKindDeletedFile:         1,
		AuditKindSEO:                 1,
		AuditKindTheme:               1,
		AuditKindBrokenLink:          7, // 1 global + 2 ref + 2 docref + 2 menu items
		AuditKindOutdatedTranslation: 1,
	}
	for k, want := range wantByKind {
		if got := out.Summary.ByKind[k]; got != want {
			t.Errorf("byKind[%s] = %d, want %d (items: %+v)", k, got, want, out.Items)
		}
	}
	if out.Summary.Issues != 3 {
		t.Errorf("issues = %d, want 3", out.Summary.Issues)
	}
	if out.Summary.Warnings != 10 {
		t.Errorf("warnings = %d, want 10", out.Summary.Warnings)
	}

	// Verify menu findings distinguish unpublished vs missing.
	var menuMsgs []string
	for _, it := range out.Items {
		if it.Slot == "header" {
			menuMsgs = append(menuMsgs, it.Title+": "+it.Message)
		}
	}
	if len(menuMsgs) != 2 ||
		!strings.Contains(menuMsgs[0], "not published in en") ||
		!strings.Contains(menuMsgs[1], "missing or deleted") {
		t.Errorf("menu findings = %v", menuMsgs)
	}
}

func TestSiteAuditScopeDraftLiveBoth(t *testing.T) {
	c, lfc := newAuditEnv(t)
	img := c.file(c.s1.ID, media.KindImage)

	// Pure draft with an SEO warning.
	c.fc.put(module.Entry{
		ID: "only-draft", DocID: "d1", SiteID: c.s1.ID, Locale: "en", Slug: "only-draft", Status: "draft",
		Fields:   raw(t, map[string]any{"title": "Draft"}),
		Blocks:   raw(t, []any{}),
		Warnings: []module.FieldError{{Pointer: "/fields/description", Message: "Draft SEO", Advice: true, Kind: module.KindSEO}},
	})
	// Published unchanged entry with an SEO warning (identical draft & live).
	unchangedFields := raw(t, map[string]any{"title": "Same"})
	c.fc.put(module.Entry{
		ID: "same", DocID: "d2", SiteID: c.s1.ID, Locale: "en", Slug: "same", Status: "published",
		Fields:   unchangedFields,
		Blocks:   raw(t, []any{}),
		Live:     &module.LiveCopy{Slug: "same", Fields: unchangedFields, Blocks: raw(t, []any{})},
		Warnings: []module.FieldError{{Pointer: "/fields/description", Message: "Same SEO", Advice: true, Kind: module.KindSEO}},
	})
	// Published changed entry: draft fixed SEO & alt, live still has SEO warning and missing alt.
	draftFields := raw(t, map[string]any{"title": "Fixed", "cover": mediaVal(img.PID, "Has alt")})
	liveFields := raw(t, map[string]any{"title": "Old Live", "cover": mediaVal(img.PID, "")})
	c.fc.put(module.Entry{
		ID: "changed", DocID: "d3", SiteID: c.s1.ID, Locale: "en", Slug: "changed", Status: "published", Changed: true,
		Fields: draftFields,
		Blocks: raw(t, []any{}),
		Live:   &module.LiveCopy{Slug: "changed", Fields: liveFields, Blocks: raw(t, []any{})},
	})
	lfc.liveWarnings["changed"] = []module.FieldError{{Pointer: "/fields/seo/title", Message: "Live title long", Advice: true, Kind: module.KindSEO}}

	// scope=draft: sees only-draft + same (2 SEO warnings), does not see live-only issues on changed.
	draft := c.audit("owner", "?scope=draft")
	if draft.Summary.EntriesChecked != 3 || draft.Total != 2 {
		t.Errorf("draft: checked=%d total=%d items=%+v", draft.Summary.EntriesChecked, draft.Total, draft.Items)
	}

	// scope=live: skips only-draft; checks same (copy=live) + changed (live SEO warning + live missing alt).
	live := c.audit("owner", "?scope=live")
	if live.Summary.EntriesChecked != 2 || live.Total != 3 {
		t.Errorf("live: checked=%d total=%d items=%+v", live.Summary.EntriesChecked, live.Total, live.Items)
	}
	for _, it := range live.Items {
		if it.Copy != "live" {
			t.Errorf("live scope item has copy=%q: %+v", it.Copy, it)
		}
	}

	// scope=both: sees only-draft (draft), same (draft once, not duplicated), changed (live SEO + live alt).
	both := c.audit("owner", "?scope=both")
	if both.Summary.EntriesChecked != 3 || both.Total != 4 {
		t.Errorf("both: checked=%d total=%d items=%+v", both.Summary.EntriesChecked, both.Total, both.Items)
	}
}

func TestSiteAuditPaginationAndFilters(t *testing.T) {
	c, _ := newAuditEnv(t)
	for i := range 5 {
		id := fmt.Sprintf("p%d", i)
		c.fc.put(module.Entry{
			ID: id, DocID: id, SiteID: c.s1.ID, Locale: "en", Slug: id, Status: "draft",
			Fields: raw(t, map[string]any{"title": id}),
			Blocks: raw(t, []any{}),
			Warnings: []module.FieldError{
				{Pointer: "/fields/description", Message: "No desc", Advice: true, Kind: module.KindSEO},
				{Pointer: "/blocks/0", Message: "Theme", Advice: false},
			},
		})
	}

	// Filter by kind=seo: summary still counts all 10 findings, total is 5, paged with limit=2.
	p1 := c.audit("owner", "?kind=seo&limit=2&offset=0")
	if p1.Summary.Warnings != 10 || p1.Total != 5 || len(p1.Items) != 2 || !p1.HasMore {
		t.Errorf("page 1 = %+v", p1)
	}
	p2 := c.audit("owner", "?kind=seo&limit=2&offset=4")
	if p2.Total != 5 || len(p2.Items) != 1 || p2.HasMore {
		t.Errorf("page 3 = %+v", p2)
	}
	pEmpty := c.audit("owner", "?kind=seo&limit=2&offset=10")
	if pEmpty.Total != 5 || len(pEmpty.Items) != 0 || pEmpty.HasMore {
		t.Errorf("past end = %+v", pEmpty)
	}
}

func TestSiteAuditAccessAndLocaleScope(t *testing.T) {
	secretColl := newFakeColl()
	secretDef := module.CollectionDef{
		Type: "secret.item", Label: "Secret", Section: "content", Order: 20, TitleField: "title",
		Fields: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}}}`),
		Perms:  module.CollectionPerms{Edit: "users.manage"},
		Impl:   secretColl,
	}
	c, _ := newAuditEnv(t, secretDef)
	ctx := context.Background()
	if err := c.sites.AddLocale(ctx, c.s1.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	// Limit editor to "en" on s1.
	if err := c.auth.SetSiteLocales(ctx, c.users["editor"].ID, c.s1.ID, []string{"en"}); err != nil {
		t.Fatal(err)
	}

	c.fc.put(module.Entry{
		ID: "p-en", DocID: "d1", SiteID: c.s1.ID, Locale: "en", Slug: "a", Status: "draft",
		Fields:   raw(t, map[string]any{"title": "EN"}),
		Blocks:   raw(t, []any{}),
		Warnings: []module.FieldError{{Pointer: "/fields/description", Message: "EN desc", Advice: true, Kind: module.KindSEO}},
	})
	c.fc.put(module.Entry{
		ID: "p-uk", DocID: "d1", SiteID: c.s1.ID, Locale: "uk", Slug: "a-uk", Status: "draft",
		Fields:   raw(t, map[string]any{"title": "UK"}),
		Blocks:   raw(t, []any{}),
		Warnings: []module.FieldError{{Pointer: "/fields/description", Message: "UK desc", Advice: true, Kind: module.KindSEO}},
	})
	secretColl.put(module.Entry{
		ID: "s-en", DocID: "sd1", SiteID: c.s1.ID, Locale: "en", Slug: "sec", Status: "draft",
		Fields:   raw(t, map[string]any{"title": "Top Secret"}),
		Blocks:   raw(t, []any{}),
		Warnings: []module.FieldError{{Pointer: "/fields/description", Message: "Secret desc", Advice: true, Kind: module.KindSEO}},
	})

	// Editor with access token: sees only "en", skips secret.item and counts it in restrictedCollections.
	_, tok, err := c.auth.CreateAccessToken(ctx, auth.NewAccessToken{
		UserID: c.users["editor"].ID, Name: "audit-bot", Sites: []int64{c.s1.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	bearer := withHeader("Authorization", "Bearer "+tok)
	rec := c.do("GET", fmt.Sprintf("/sites/%d/audit", c.s1.ID), nil, bearer)
	if rec.Code != http.StatusOK {
		t.Fatalf("token audit = %d %s", rec.Code, rec.Body)
	}
	var out SiteAuditOut
	decode(c.t, rec, &out)
	if !slices.Equal(out.Locales, []string{"en"}) {
		t.Errorf("locales = %v, want [en]", out.Locales)
	}
	if out.Summary.RestrictedCollections != 1 || out.Total != 1 || out.Items[0].EntryID != "p-en" {
		t.Errorf("editor audit = %+v", out)
	}

	// Explicit locale outside SiteLocales -> 403 locale_scope.
	wantProblem(t, c.do("GET", fmt.Sprintf("/sites/%d/audit?locale=uk", c.s1.ID), nil, bearer), http.StatusForbidden, "locale_scope")
	// Explicit type without permission -> 403 forbidden.
	wantProblem(t, c.do("GET", fmt.Sprintf("/sites/%d/audit?type=secret.item", c.s1.ID), nil, bearer), http.StatusForbidden, "forbidden")
	// Token limited to s1 cannot audit s2 -> 403.
	if rec := c.do("GET", fmt.Sprintf("/sites/%d/audit", c.s2.ID), nil, bearer); rec.Code != http.StatusForbidden {
		t.Errorf("audit s2 with s1 token = %d %s, want 403", rec.Code, rec.Body)
	}

	// Owner sees both locales and both collections.
	owner := c.audit("owner", "")
	if !slices.Equal(owner.Locales, []string{"en", "uk"}) || owner.Summary.RestrictedCollections != 0 || owner.Total != 3 {
		t.Errorf("owner audit = %+v", owner)
	}
}
