package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"openholm.com/core/adminapi"
	"openholm.com/core/auth"
	"openholm.com/core/module"
)

// supportsParts are switchParts whose theme "sample" declares supports: the module block paragraph with its field
// text only (hero is not supported), and of pages.page the field intro (summary is not used). Site 2's entries: d1
// holds a hero, d2 a paragraph, d3's live copy a sample-pricing.
func supportsParts(t *testing.T) []module.Module {
	blocks := func(typs ...string) json.RawMessage {
		var bs []string
		for i, typ := range typs {
			bs = append(bs, fmt.Sprintf(`{"id":"b%05d","type":%q,"data":{}}`, i, typ))
		}
		return json.RawMessage("[" + strings.Join(bs, ",") + "]")
	}
	entry := func(id, doc string, draft, live json.RawMessage) module.Entry {
		e := module.Entry{ID: id, DocID: doc, SiteID: 2, Locale: "en", Status: "draft", Blocks: draft}
		if live != nil {
			e.Status, e.Live = "published", &module.LiveCopy{Blocks: live}
		}
		return e
	}
	coll := themedColl{entries: []module.Entry{
		entry("e1", "d1", blocks("hero"), nil),
		entry("e2", "d2", blocks("paragraph"), nil),
		entry("e3", "d3", blocks("paragraph"), blocks("sample-pricing")),
		// Values sample hides, with schema errors (warnings there): d4's summary, d5's paragraph note. d6's warning is
		// the "not shown" note of its hero, not a schema error.
		withWarn(entry("e4", "d4", blocks("paragraph"), nil), "/fields/summary"),
		withWarn(entry("e5", "d5", blocks("paragraph"), nil), "/blocks/0/data/note"),
		withWarn(entry("e6", "d6", blocks("hero"), nil), "/blocks/0"),
	}}
	def := pagesDef(module.CollectionPerms{Edit: "pages.edit"})
	def.Impl, def.TitleField = coll, "title"
	def.Fields = json.RawMessage(`{"type":"object","required":["title"],"properties":{"title":{"type":"string"},"summary":{"type":"string"},"intro":{"type":"string"}}}`)
	def.Blocks = func(theme string) map[string]module.BlockSchema {
		out := map[string]module.BlockSchema{
			"paragraph": {Label: "Paragraph", Schema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"},"note":{"type":"string"}}}`)},
			"hero":      {Label: "Hero", Schema: json.RawMessage(`{"type":"object"}`)},
		}
		if theme == "sample" {
			out["sample-pricing"] = module.BlockSchema{Label: "Pricing", Schema: json.RawMessage(`{"type":"object"}`)}
		}
		return out
	}
	parts := switchParts(t)
	parts[1] = siteMod{name: "pages", requires: map[string]string{"content": ">=0.1.0"}, fn: func(r module.Registrar) {
		r.Permission(module.Permission{ID: "pages.edit", Label: "Edit pages", Group: "Pages", Defaults: []string{"editor"}})
		r.Collection(def)
	}}
	parts[3] = testTheme(t, "sample", map[string]string{
		"theme.json": `{"id":"sample","name":"Sample","version":"0.2.0","requires":{"modules":{"seo":">=0.1.0"}},
			"supports":{"blocks":{"paragraph":["text"]},"types":{"pages.page":["intro"]}}}`,
		"blocks/sample-pricing.schema.json": `{"label":"Pricing","schema":{"type":"object"}}`,
		"blocks/sample-pricing.html":        `{{define "block/sample-pricing"}}<p>p</p>{{end}}`,
	})
	return parts
}

// withWarn is e with a warning at each pointer.
func withWarn(e module.Entry, pointers ...string) module.Entry {
	for _, p := range pointers {
		e.Warnings = append(e.Warnings, module.FieldError{Pointer: p, Message: "bad"})
	}
	return e
}

func manifestOf(t *testing.T, e *adminEnv, siteID int64) adminapi.Manifest {
	t.Helper()
	rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/manifest", siteID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	var m adminapi.Manifest
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// unusedProps are the root properties of schema marked x-openholm-unused, sorted.
func unusedProps(t *testing.T, schema json.RawMessage) []string {
	t.Helper()
	var s struct {
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(schema, &s); err != nil {
		t.Fatal(err)
	}
	var out []string
	for name, p := range s.Properties {
		if p["x-openholm-unused"] == true {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func TestManifestSupports(t *testing.T) {
	e := newAdminEnv(t, supportsParts(t)...)
	s := createSite(t, e.a, "s.localhost", "sample")
	c := manifestOf(t, e, s.ID).Collections["pages.page"]
	if got := slices.Sorted(maps.Keys(c.Blocks)); !slices.Equal(got, []string{"paragraph", "sample-pricing"}) {
		t.Errorf("blocks = %v, want paragraph and the theme's own", got)
	}
	if want := (adminapi.ManifestUnsupportedBlock{Label: "Hero"}); len(c.UnsupportedBlocks) != 1 || c.UnsupportedBlocks["hero"] != want {
		t.Errorf("unsupportedBlocks = %+v, want hero", c.UnsupportedBlocks)
	}
	if got := unusedProps(t, c.Fields); !slices.Equal(got, []string{"summary"}) {
		t.Errorf("unused fields = %v, want [summary]", got)
	}
	if got := unusedProps(t, c.Blocks["paragraph"].Schema); !slices.Equal(got, []string{"note"}) {
		t.Errorf("unused paragraph fields = %v, want [note]", got)
	}
	if len(c.UnavailableBlocks) != 0 {
		t.Errorf("unavailableBlocks = %+v, want none", c.UnavailableBlocks)
	}
}

// A theme without supports (the core default) gets the manifest as before: every module block, nothing marked, and a
// module block that another theme does not support is never taken for that theme's block.
func TestManifestNoSupportsUnchanged(t *testing.T) {
	e := newAdminEnv(t, supportsParts(t)...)
	s := createSite(t, e.a, "s.localhost", "default")
	c := manifestOf(t, e, s.ID).Collections["pages.page"]
	if got := slices.Sorted(maps.Keys(c.Blocks)); !slices.Equal(got, []string{"hero", "paragraph"}) {
		t.Errorf("blocks = %v", got)
	}
	if len(c.UnsupportedBlocks) != 0 {
		t.Errorf("unsupportedBlocks = %+v, want none", c.UnsupportedBlocks)
	}
	if strings.Contains(string(c.Fields), "x-openholm-unused") || strings.Contains(string(c.Blocks["paragraph"].Schema), "x-openholm-unused") {
		t.Errorf("marked without supports: fields %s, paragraph %s", c.Fields, c.Blocks["paragraph"].Schema)
	}
	if got := slices.Sorted(maps.Keys(c.UnavailableBlocks)); !slices.Equal(got, []string{"sample-pricing"}) {
		t.Errorf("unavailableBlocks = %v, want sample-pricing only", got)
	}
}

func TestThemeImpactCountsUnsupported(t *testing.T) {
	e := newAdminEnv(t, supportsParts(t)...)
	s := createSite(t, e.a, "s.localhost", "default")
	impact := func(to string) int {
		t.Helper()
		rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/theme/impact?to=%s", s.ID, to), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("impact to %s = %d %s", to, rec.Code, rec.Body)
		}
		var out struct{ PagesWithUnavailableBlocks int }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.PagesWithUnavailableBlocks
	}
	if n := impact("sample"); n != 2 { // d1's and d6's hero
		t.Errorf("→ sample: %d pages, want 2", n)
	}
	if n := impact("default"); n != 1 { // d3's live sample-pricing
		t.Errorf("→ default: %d pages, want 1", n)
	}
}

// A value the current theme hides with a schema error (a warning there) becomes an error the new theme shows: the
// switch counts the documents holding one.
func TestThemeImpactCountsHiddenErrors(t *testing.T) {
	e := newAdminEnv(t, supportsParts(t)...)
	s := createSite(t, e.a, "s.localhost", "sample")
	impact := func(to string) int {
		t.Helper()
		rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/theme/impact?to=%s", s.ID, to), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("impact to %s = %d %s", to, rec.Code, rec.Body)
		}
		var out adminapi.ThemeImpact
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.PagesWithHiddenErrors
	}
	if n := impact("default"); n != 2 { // d4's summary, d5's note
		t.Errorf("→ default: %d pages, want 2", n)
	}
	if n := impact("sample"); n != 0 { // still hidden
		t.Errorf("→ sample: %d pages, want 0", n)
	}
}

func TestMCPSchemaFollowsSupports(t *testing.T) {
	e := newAdminEnv(t, supportsParts(t)...)
	s := createSite(t, e.a, "s.localhost", "sample")
	cs := mcpSession(t, e, e.pat("owner", auth.NewAccessToken{AllSites: true}))
	schema := callOK[struct {
		Fields json.RawMessage
		Blocks map[string]adminapi.ManifestBlock
	}](t, cs, "get_schema", map[string]any{"site": s.ID, "type": "pages.page"})
	if strings.Contains(string(schema.Fields), `"summary"`) || !strings.Contains(string(schema.Fields), `"intro"`) {
		t.Errorf("get_schema fields = %s, want summary left out", schema.Fields)
	}
	if _, ok := schema.Blocks["hero"]; ok {
		t.Errorf("get_schema blocks hold hero")
	}
	if p := string(schema.Blocks["paragraph"].Schema); strings.Contains(p, `"note"`) || strings.Contains(p, "x-openholm-unused") {
		t.Errorf("paragraph schema = %s, want note left out", p)
	}
	blocks := callOK[map[string]struct{ Schema json.RawMessage }](t, cs, "list_blocks", map[string]any{"site": s.ID})
	if got := slices.Sorted(maps.Keys(blocks)); !slices.Equal(got, []string{"paragraph", "sample-pricing"}) {
		t.Errorf("list_blocks = %v", got)
	}
	if strings.Contains(string(blocks["paragraph"].Schema), `"note"`) {
		t.Errorf("list_blocks paragraph schema = %s", blocks["paragraph"].Schema)
	}
}
