package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// newMediaCollEnv is newCollEnv whose pages have a cover (light/dark pair), an attachment (a PDF) and image blocks.
func newMediaCollEnv(t *testing.T) *collEnv {
	t.Helper()
	return newCollEnvWith(t, mediaFields)
}

// mediaFields gives pages a cover (light/dark pair), an attachment (a PDF) and image blocks.
func mediaFields(d *module.CollectionDef) {
	d.Fields = json.RawMessage(`{"type": "object", "properties": {"title": {"type": "string"},
		"cover": ` + media.Field(media.FieldOpts{Types: []string{"image", "svg"}, Pair: true, Title: "Cover"}) + `,
		"attachment": ` + media.Field(media.FieldOpts{Types: []string{"pdf"}}) + `}}`)
	// The blocks exist on theme "default" (the test sites' theme, the only one without Deps.Themes).
	d.Blocks = func(theme string) map[string]module.BlockSchema {
		if theme != "default" {
			return nil
		}
		return map[string]module.BlockSchema{"image": {Label: "Image", Schema: json.RawMessage(
			`{"type": "object", "properties": {"image": ` + media.Field(media.FieldOpts{}) + `}}`)},
			"paragraph": {Label: "Paragraph", Schema: json.RawMessage(`{"type": "object", "properties": {"spans": {"type": "array"}}}`)}}
	}
}

func (c *collEnv) file(siteID int64, kind string) media.Item {
	c.t.Helper()
	mime := map[string]string{media.KindImage: "image/png", media.KindSVG: "image/svg+xml", media.KindPDF: "application/pdf"}[kind]
	return c.addMedia(siteID, "f", kind, mime, []byte(fmt.Sprintf("%s-%d-%d", kind, siteID, fileSeq.Add(1))))
}

// fileSeq makes every test file's bytes distinct.
var fileSeq atomic.Int64

func mediaVal(pid, alt string) map[string]any { return map[string]any{"id": pid, "alt": alt} }

func imageBlock(pid, alt string) map[string]any {
	return map[string]any{"id": "b1", "type": "image", "data": map[string]any{"image": mediaVal(pid, alt)}}
}

func raw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// issuesOf reads the issues of the entry an answer carries.
func issuesOf(t *testing.T, body []byte) []IssueOut {
	t.Helper()
	var out EntryOut
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Issues
}

func TestPublishRefusesMissingAlt(t *testing.T) {
	c := newMediaCollEnv(t)
	img, svg, pdf, dark := c.file(c.s1.ID, media.KindImage), c.file(c.s1.ID, media.KindSVG), c.file(c.s1.ID, media.KindPDF), c.file(c.s1.ID, media.KindImage)
	cover := mediaVal(svg.PID, "")
	cover["dark"] = map[string]any{"id": dark.PID}
	c.put(module.Entry{ID: "p1", DocID: "d1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft",
		Fields: raw(t, map[string]any{"title": "P", "cover": cover, "attachment": mediaVal(pdf.PID, "")}),
		Blocks: raw(t, []any{imageBlock(img.PID, "")})})
	ed := withCookie(c.cookies["editor"])

	// SVG needs alt too; a PDF and the dark version do not.
	want := []IssueOut{
		{Pointer: "/fields/cover/alt", Message: "Alt text en needed to publish"},
		{Pointer: "/blocks/0/data/image/alt", Message: "Alt text en needed to publish", Where: "Image (block 1)"},
	}
	rec := c.do("GET", c.path("/p1"), nil, ed)
	if got := issuesOf(t, rec.Body.Bytes()); !reflect.DeepEqual(got, want) {
		t.Fatalf("issues = %+v, want %+v", got, want)
	}
	c.events.take()
	p := wantProblem(t, c.do("POST", c.path("/p1/publish"), map[string]any{"version": "v1"}, ed), 422, "invalid_entry")
	wantLocation(t, p, "/blocks/0/data/image/alt")
	for _, e := range p.Errors {
		if e.Location == "/blocks/0/data/image/alt" && e.Message != "Alt text en needed to publish" {
			t.Errorf("message = %q", e.Message)
		}
	}
	if got, _ := c.fc.Get(context.Background(), c.s1.ID, "p1"); got.Live != nil {
		t.Error("published with a missing alt")
	}
	if got := c.events.take(); len(got) != 0 {
		t.Errorf("a refused publish announced %+v", got)
	}
	// A stale version is a conflict first.
	wantProblem(t, c.do("POST", c.path("/p1/publish"), map[string]any{"version": "old"}, ed), 409, "conflict")

	cover["alt"] = "Logo"
	rec = c.do("PUT", c.path("/p1"), map[string]any{"slug": "p1", "version": "v1",
		"fields": map[string]any{"title": "P", "cover": cover}, "blocks": []any{imageBlock(img.PID, "A photo")}}, ed)
	if rec.Code != 200 || len(issuesOf(t, rec.Body.Bytes())) != 0 {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	var out EntryOut
	decode(t, rec, &out)
	if rec := c.do("POST", c.path("/p1/publish"), map[string]any{"version": out.Version}, ed); rec.Code != 200 {
		t.Fatalf("publish with alts = %d %s", rec.Code, rec.Body)
	}
}

func TestFileDeletedIssue(t *testing.T) {
	c := newMediaCollEnv(t)
	trashed, dark := c.file(c.s1.ID, media.KindImage), c.file(c.s1.ID, media.KindImage)
	if _, err := c.db.ExecContext(context.Background(), `UPDATE core_media SET trashed_at = '2026-11-01T00:00:00Z' WHERE id IN (?, ?)`, trashed.ID, dark.ID); err != nil {
		t.Fatal(err)
	}
	cover := mediaVal(trashed.PID, "")
	cover["dark"] = map[string]any{"id": dark.PID}
	// A revision restored after its file was purged: the pid is nowhere.
	c.put(module.Entry{ID: "p1", DocID: "d1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft",
		Fields: raw(t, map[string]any{"cover": cover}), Blocks: raw(t, []any{imageBlock("0123456789ab", "Gone")})})
	ed := withCookie(c.cookies["editor"])
	want := []IssueOut{
		{Pointer: "/fields/cover", Message: "File deleted"},
		{Pointer: "/fields/cover/dark", Message: "File deleted"},
		{Pointer: "/blocks/0/data/image", Message: "File deleted", Where: "Image (block 1)"},
	}
	if got := issuesOf(t, c.do("GET", c.path("/p1"), nil, ed).Body.Bytes()); !reflect.DeepEqual(got, want) {
		t.Fatalf("issues = %+v, want %+v", got, want)
	}
	p := wantProblem(t, c.do("POST", c.path("/p1/publish"), map[string]any{"version": "v1"}, ed), 422, "invalid_entry")
	for _, w := range want {
		wantLocation(t, p, w.Pointer)
	}
}

// An inline link to a file (a span's mediaref, L4) needs no alt; a link to a file in the trash is "File deleted".
func TestMediarefFileDeletedIssue(t *testing.T) {
	c := newMediaCollEnv(t)
	live, trashed := c.file(c.s1.ID, media.KindImage), c.file(c.s1.ID, media.KindPDF)
	if _, err := c.db.ExecContext(context.Background(), `UPDATE core_media SET trashed_at = '2026-11-01T00:00:00Z' WHERE id = ?`, trashed.ID); err != nil {
		t.Fatal(err)
	}
	link := func(text, pid string) map[string]any {
		return map[string]any{"text": text, "mediaref": map[string]any{"id": pid}}
	}
	c.put(module.Entry{ID: "p1", DocID: "d1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft",
		Fields: raw(t, map[string]any{"title": "P"}),
		Blocks: raw(t, []any{map[string]any{"id": "b1", "type": "paragraph", "data": map[string]any{"spans": []any{
			link("photo", live.PID), map[string]any{"text": " and "}, link("CV", trashed.PID)}}}})})
	ed := withCookie(c.cookies["editor"])
	want := []IssueOut{{Pointer: "/blocks/0/data/spans/2/mediaref", Message: "File deleted", Where: "Paragraph (block 1)"}}
	if got := issuesOf(t, c.do("GET", c.path("/p1"), nil, ed).Body.Bytes()); !reflect.DeepEqual(got, want) {
		t.Fatalf("issues = %+v, want %+v", got, want)
	}
	p := wantProblem(t, c.do("POST", c.path("/p1/publish"), map[string]any{"version": "v1"}, ed), 422, "invalid_entry")
	wantLocation(t, p, want[0].Pointer)
}

func TestForeignPidRefused(t *testing.T) {
	c := newMediaCollEnv(t)
	own, foreign := c.file(c.s1.ID, media.KindImage), c.file(c.s2.ID, media.KindImage)
	ed := withCookie(c.cookies["editor"])
	body := map[string]any{"slug": "x", "fields": map[string]any{"cover": mediaVal(own.PID, "A")},
		"blocks": []any{imageBlock(foreign.PID, "B")}}
	p := wantProblem(t, c.do("POST", c.path(""), body, ed), 422, "invalid_entry")
	wantLocation(t, p, "/blocks/0/data/image/id")
	if len(c.fc.entries) != 0 {
		t.Fatal("a draft with another site's file was stored")
	}

	c.put(module.Entry{ID: "p1", DocID: "d1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft", Fields: raw(t, map[string]any{})})
	body["version"] = "v1"
	body["blocks"] = []any{}
	body["fields"] = map[string]any{"cover": mediaVal(foreign.PID, "A")}
	p = wantProblem(t, c.do("PUT", c.path("/p1"), body, ed), 422, "invalid_entry")
	wantLocation(t, p, "/fields/cover/id")
}

func TestForeignPidRefusedInSettings(t *testing.T) {
	s := newSettingsEnv(t)
	s2 := s.site("two.localhost")
	own := s.addMedia(s.s1.ID, "own.png", media.KindImage, "image/png", []byte("own"))
	foreign := s.addMedia(s2.ID, "foreign.png", media.KindImage, "image/png", []byte("foreign"))
	p := wantProblem(t, s.do("PUT", s.siteURL+"/general", map[string]any{"name": "One", "logo": mediaVal(foreign.PID, "Logo")},
		withCookie(s.owner)), 422, "invalid_settings")
	wantLocation(t, p, "/logo/id")
	if rec := s.do("PUT", s.siteURL+"/general", map[string]any{"name": "One", "logo": mediaVal(own.PID, "Logo")}, withCookie(s.owner)); rec.Code != 200 {
		t.Fatalf("own logo = %d %s", rec.Code, rec.Body)
	}
}

func setDefaultAlt(t *testing.T, c *collEnv, it media.Item, locale, alt string) {
	t.Helper()
	if _, err := c.db.ExecContext(context.Background(), `INSERT INTO core_media_text (media_id, locale, alt) VALUES (?, ?, ?)`, it.ID, locale, alt); err != nil {
		t.Fatal(err)
	}
}

// A translation copies the files with empty alt, then the files' default alt in its language fills them.
func TestTranslateFillsDefaultAlt(t *testing.T) {
	c := newMediaCollEnv(t)
	cat, dog := c.file(c.s1.ID, media.KindImage), c.file(c.s1.ID, media.KindImage)
	setDefaultAlt(t, c, cat, "uk", "Кіт")
	setDefaultAlt(t, c, cat, "en", "Cat")
	setDefaultAlt(t, c, dog, "en", "Dog") // none in uk
	c.put(module.Entry{ID: "src", DocID: "d1", SiteID: c.s1.ID, Locale: "en", Slug: "src", Status: "draft",
		Fields: raw(t, map[string]any{"title": "T", "cover": mediaVal(cat.PID, "A cat")}),
		Blocks: raw(t, []any{imageBlock(dog.PID, "A dog")})})
	ed := withCookie(c.cookies["editor"])
	c.events.take()
	rec := c.do("POST", c.path("/src/translations"), map[string]any{"locale": "uk", "mode": "copy"}, ed)
	if rec.Code != 201 {
		t.Fatalf("translate = %d %s", rec.Code, rec.Body)
	}
	var out EntryOut
	decode(t, rec, &out)
	wantFields := `{"cover":{"alt":"Кіт","id":"` + cat.PID + `"},"title":"T"}`
	wantBlocks := `[{"data":{"image":{"alt":"","id":"` + dog.PID + `"}},"id":"b1","type":"image"}]`
	if string(out.Fields) != wantFields || string(out.Blocks) != wantBlocks {
		t.Errorf("translation\n fields %s\n blocks %s\nwant %s\n      %s", out.Fields, out.Blocks, wantFields, wantBlocks)
	}
	if want := []IssueOut{{Pointer: "/blocks/0/data/image/alt", Message: "Alt text uk needed to publish", Where: "Image (block 1)"}}; !reflect.DeepEqual(out.Issues, want) {
		t.Errorf("issues = %+v, want %+v", out.Issues, want)
	}
	stored, _ := c.fc.Get(context.Background(), c.s1.ID, out.ID)
	if string(stored.Fields) != wantFields || stored.Version != out.Version {
		t.Errorf("stored %s %s, answered version %s", stored.Fields, stored.Version, out.Version)
	}
	want := []events.Event{{Name: events.ContentSaved, SiteID: c.s1.ID, Type: "pages.page", Doc: "d1", Entry: out.ID, Locale: "uk", Version: out.Version}}
	if got := c.events.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}

	// Someone changed the new entry first: the fill is skipped, the translation stands.
	c.fc.updateErr = module.ConflictError{}
	delete(c.fc.entries, out.ID)
	rec = c.do("POST", c.path("/src/translations"), map[string]any{"locale": "uk", "mode": "copy"}, ed)
	if rec.Code != 201 {
		t.Fatalf("translate with a conflict = %d %s", rec.Code, rec.Body)
	}
	if got := c.events.take(); len(got) != 1 || got[0].Name != events.ContentSaved {
		t.Errorf("events = %+v, want one content.saved", got)
	}
}

// A draft saved through the API (a token, an MCP agent) gets each new use's default alt, as the admin
// picker gives it; an alt sent is kept, and a use the draft had already keeps the alt it was sent with (cleared on
// purpose stays cleared).
func TestSaveFillsDefaultAltIntoNewUses(t *testing.T) {
	c := newMediaCollEnv(t)
	cat, dog, owl := c.file(c.s1.ID, media.KindImage), c.file(c.s1.ID, media.KindImage), c.file(c.s1.ID, media.KindImage)
	setDefaultAlt(t, c, cat, "en", "Cat")
	setDefaultAlt(t, c, cat, "uk", "Кіт")
	setDefaultAlt(t, c, dog, "en", "Dog")
	setDefaultAlt(t, c, owl, "en", "Owl")
	ed := withCookie(c.cookies["editor"])

	// Create: an empty alt and a missing one are filled in the entry's language; an alt sent stays.
	noAlt := map[string]any{"id": dog.PID}
	body := map[string]any{"slug": "fresh", "fields": map[string]any{"title": "F", "cover": mediaVal(cat.PID, "")},
		"blocks": []any{map[string]any{"id": "b1", "type": "image", "data": map[string]any{"image": noAlt}},
			map[string]any{"id": "b2", "type": "image", "data": map[string]any{"image": mediaVal(owl.PID, "Mine")}}}}
	rec := c.do("POST", c.path(""), body, ed)
	if rec.Code != 201 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var out EntryOut
	decode(t, rec, &out)
	wantFields := `{"cover":{"alt":"Cat","id":"` + cat.PID + `"},"title":"F"}`
	wantBlocks := `[{"data":{"image":{"alt":"Dog","id":"` + dog.PID + `"}},"id":"b1","type":"image"},` +
		`{"data":{"image":{"alt":"Mine","id":"` + owl.PID + `"}},"id":"b2","type":"image"}]`
	if string(out.Fields) != wantFields || string(out.Blocks) != wantBlocks {
		t.Fatalf("created\n fields %s\n blocks %s\nwant %s\n      %s", out.Fields, out.Blocks, wantFields, wantBlocks)
	}
	if len(out.Issues) != 0 {
		t.Errorf("issues = %+v, want none", out.Issues)
	}

	// Update: the cover's alt cleared on purpose stays cleared (same file, same place); a new image block is filled.
	put := map[string]any{"slug": "fresh", "version": out.Version,
		"fields": map[string]any{"title": "F", "cover": mediaVal(cat.PID, "")},
		"blocks": []any{map[string]any{"id": "b1", "type": "image", "data": map[string]any{"image": mediaVal(dog.PID, "Dog")}},
			map[string]any{"id": "b3", "type": "image", "data": map[string]any{"image": mediaVal(cat.PID, "")}}}}
	rec = c.do("PUT", c.path("/"+out.ID), put, ed)
	if rec.Code != 200 {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	decode(t, rec, &out)
	wantFields = `{"cover":{"alt":"","id":"` + cat.PID + `"},"title":"F"}`
	wantBlocks = `[{"data":{"image":{"alt":"Dog","id":"` + dog.PID + `"}},"id":"b1","type":"image"},` +
		`{"data":{"image":{"alt":"Cat","id":"` + cat.PID + `"}},"id":"b3","type":"image"}]`
	if string(out.Fields) != wantFields || string(out.Blocks) != wantBlocks {
		t.Errorf("updated\n fields %s\n blocks %s\nwant %s\n      %s", out.Fields, out.Blocks, wantFields, wantBlocks)
	}

	// Another language takes that language's default alt.
	rec = c.do("POST", c.path("?locale=uk"), map[string]any{"slug": "fresh-uk",
		"fields": map[string]any{"title": "F", "cover": mediaVal(cat.PID, "")}}, ed)
	if rec.Code != 201 {
		t.Fatalf("create uk = %d %s", rec.Code, rec.Body)
	}
	decode(t, rec, &out)
	if want := `{"cover":{"alt":"Кіт","id":"` + cat.PID + `"},"title":"F"}`; string(out.Fields) != want {
		t.Errorf("uk fields %s, want %s", out.Fields, want)
	}
}

// A file inside a block of a type no longer offered raises no issue and does not stop publishing.
func TestUnknownBlockFileNoIssue(t *testing.T) {
	c := newMediaCollEnv(t)
	img := c.file(c.s1.ID, media.KindImage)
	c.put(module.Entry{ID: "p1", DocID: "d1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft",
		Fields: raw(t, map[string]any{"title": "P"}),
		Blocks: raw(t, []any{map[string]any{"id": "b1", "type": "gone", "data": map[string]any{
			"pic": mediaVal(img.PID, ""), "old": mediaVal("0123456789ab", "x")}}})})
	ed := withCookie(c.cookies["editor"])
	if got := issuesOf(t, c.do("GET", c.path("/p1"), nil, ed).Body.Bytes()); len(got) != 0 {
		t.Fatalf("issues = %+v, want none", got)
	}
	if rec := c.do("POST", c.path("/p1/publish"), map[string]any{"version": "v1"}, ed); rec.Code != 200 {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body)
	}
}

// A block of another compiled theme is read by its own schema (exact uses) but raises no publish issue: the site
// does not render it.
func TestRefsAcrossThemes(t *testing.T) {
	def := module.CollectionDef{Fields: json.RawMessage(`{"type":"object"}`),
		Blocks: func(theme string) map[string]module.BlockSchema {
			bs := map[string]module.BlockSchema{"image": {Label: "Image", Schema: json.RawMessage(
				`{"type": "object", "properties": {"image": ` + media.Field(media.FieldOpts{}) + `}}`)}}
			if theme == "b" {
				bs["b-pic"] = module.BlockSchema{Label: "Picture", Schema: json.RawMessage(
					`{"type": "object", "properties": {"pic": ` + media.Field(media.FieldOpts{}) + `}}`)}
			}
			return bs
		}}
	themes := func() []theme.Manifest { return []theme.Manifest{{ID: "default"}, {ID: "b"}} }
	c := collCall{d: Deps{Themes: themes}, def: def, site: site.Site{Theme: "default"}}
	blocks := raw(t, []any{imageBlock("0123456789ab", ""),
		map[string]any{"id": "b2", "type": "b-pic", "data": map[string]any{"pic": map[string]any{"id": "ba9876543210", "alt": "", "focus": "c"}}}})

	refs := c.refs(nil, blocks)
	if len(refs) != 2 || refs[1].Path != "/blocks/1/data/pic" || refs[0].Loose || refs[1].Loose {
		t.Fatalf("refs = %+v", refs)
	}
	issue := c.issueRefs(nil, blocks)
	if len(issue) != 2 || issue[0].Loose || !issue[1].Loose {
		t.Errorf("issue refs = %+v, want the b-pic use loose on a default site", issue)
	}
	c.site.Theme = "b"
	if issue := c.issueRefs(nil, blocks); issue[1].Loose {
		t.Errorf("on a b site the b-pic use raises issues: %+v", issue)
	}
	if got := fieldLabel(def, c.d.themeIDs("default"), nil, blocks, "/blocks/1/data/pic"); got != "Picture" {
		t.Errorf("label = %q", got)
	}
}

// A problem in a block is named as the editor names it: the block's label on the site's theme, another compiled
// theme's, or its type, with its place; a field's problem has no place.
func TestWhereInNamesBlocks(t *testing.T) {
	def := module.CollectionDef{Fields: json.RawMessage(`{"type":"object"}`),
		Blocks: func(theme string) map[string]module.BlockSchema {
			bs := map[string]module.BlockSchema{"gallery": {Label: "Gallery", Schema: json.RawMessage(`{"type":"object"}`)}}
			if theme == "b" {
				bs["b-pic"] = module.BlockSchema{Label: "Picture", Schema: json.RawMessage(`{"type":"object"}`)}
			}
			return bs
		}}
	themes := func() []theme.Manifest { return []theme.Manifest{{ID: "default"}, {ID: "b"}} }
	c := collCall{d: Deps{Themes: themes}, def: def, site: site.Site{Theme: "default"}}
	e := module.Entry{Blocks: raw(t, []any{
		map[string]any{"id": "a", "type": "gallery", "data": map[string]any{}},
		map[string]any{"id": "b", "type": "b-pic", "data": map[string]any{}},
		map[string]any{"id": "c", "type": "gone", "data": map[string]any{}},
	})}
	where := c.whereIn(e)
	for pointer, want := range map[string]string{
		"/blocks/0/data/items": "Gallery (block 1)",
		"/blocks/1":            "Picture (block 2)",
		"/blocks/2/type":       "gone (block 3)",
		"/blocks/9/data":       "",
		"/fields/tags":         "",
		"/blocksx/0":           "",
	} {
		if got := where(pointer); got != want {
			t.Errorf("where(%q) = %q, want %q", pointer, got, want)
		}
	}
	got := c.issuesOut(e, []module.FieldError{{Pointer: "/blocks/0/data/items", Message: "Images: add at least one"}})
	if len(got) != 1 || got[0].Where != "Gallery (block 1)" || got[0].Message != "Images: add at least one" {
		t.Errorf("issuesOut = %+v", got)
	}
}

// A file in a field hidden by its condition (x-openholm-visible-when) raises no issue: the author cannot see it.
func TestHiddenFieldFileNoIssue(t *testing.T) {
	when := `"x-openholm-visible-when": {"field": "kind", "equals": "image"}, `
	field := strings.Replace(media.Field(media.FieldOpts{}), "{", "{"+when, 1)
	schema := json.RawMessage(`{"type": "object", "properties": {"title": {"type": "string"}, "kind": {"type": "string"}, "picture": ` + field + `}}`)
	c := newCollEnvWith(t, func(d *module.CollectionDef) {
		d.Fields = schema
		d.Blocks = func(string) map[string]module.BlockSchema {
			return map[string]module.BlockSchema{"clip": {Label: "Clip", Schema: schema}}
		}
	})
	img := c.file(c.s1.ID, media.KindImage)
	ed := withCookie(c.cookies["editor"])
	for _, kind := range []string{"video", "image"} {
		data := map[string]any{"title": "P", "kind": kind, "picture": mediaVal(img.PID, "")}
		c.put(module.Entry{ID: kind, DocID: "d-" + kind, SiteID: c.s1.ID, Locale: "en", Slug: kind, Status: "draft",
			Fields: raw(t, data), Blocks: raw(t, []any{map[string]any{"id": "b1", "type": "clip", "data": data}})})
		issues, code := 0, 200
		if kind == "image" {
			issues, code = 2, 422
		}
		if got := issuesOf(t, c.do("GET", c.path("/"+kind), nil, ed).Body.Bytes()); len(got) != issues {
			t.Errorf("%s: issues = %+v, want %d", kind, got, issues)
		}
		if rec := c.do("POST", c.path("/"+kind+"/publish"), map[string]any{"version": "v1"}, ed); rec.Code != code {
			t.Errorf("%s: publish = %d %s, want %d", kind, rec.Code, rec.Body, code)
		}
	}
}
