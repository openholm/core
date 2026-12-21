package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"openholm.com/core/events"
	"openholm.com/core/module"
)

// seedDup puts document doc-src on site one: "about" in en (the site default, published) and "pro-mene" in uk
// (a draft translated from en), each with its title and one block.
func (c *collEnv) seedDup() {
	c.t.Helper()
	c.fc.entries, c.fc.trash, c.fc.taken = map[string]module.Entry{}, map[string]fakeTrashRow{}, map[string]bool{}
	by := c.users["editor"].ID
	langs := []module.LangState{{Locale: "en", ID: "src-en", Status: "published"}, {Locale: "uk", ID: "src-uk", Status: "draft"}}
	c.fc.put(module.Entry{ID: "src-en", DocID: "doc-src", SiteID: c.s1.ID, Locale: "en", Slug: "about", Status: "published",
		Fields: json.RawMessage(`{"title":"About","intro":"Hi"}`), Blocks: json.RawMessage(`[{"id":"b1","type":"hero","data":{"title":"T"}}]`),
		Live: &module.LiveCopy{Slug: "about"}, PublishedVersion: 3, CreatedBy: &by, Languages: langs})
	c.fc.put(module.Entry{ID: "src-uk", DocID: "doc-src", SiteID: c.s1.ID, Locale: "uk", Slug: "pro-mene", Status: "draft",
		Fields: json.RawMessage(`{"title":"Про мене"}`), Blocks: json.RawMessage(`[]`), SourceLocale: "en", SourceVersion: 3,
		CreatedBy: &by, Languages: langs})
	c.events.take()
}

func (c *collEnv) duplicate(who, id string) (int, string) {
	c.t.Helper()
	rec := c.do("POST", fmt.Sprintf("/sites/%d/collections/pages.page/entries/%s/duplicate", c.s1.ID, id), nil, withCookie(c.cookies[who]))
	return rec.Code, rec.Body.String()
}

// copies are the fake's entries outside doc-src, by locale.
func (c *collEnv) copies() map[string]module.Entry {
	out := map[string]module.Entry{}
	for _, e := range c.fc.entries {
		if e.DocID != "doc-src" {
			out[e.Locale] = e
		}
	}
	return out
}

func fieldsOf(t *testing.T, e module.Entry) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(e.Fields, &m); err != nil {
		t.Fatalf("fields of %s: %v", e.ID, err)
	}
	return m
}

func TestDuplicateAllLanguages(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	code, body := c.duplicate("editor", "src-uk")
	if code != 201 {
		t.Fatalf("duplicate = %d %s", code, body)
	}
	got := c.copies()
	en, uk := got["en"], got["uk"]
	if len(got) != 2 || en.ID == "" || uk.ID == "" {
		t.Fatalf("copies %+v", got)
	}
	if en.DocID == "doc-src" || en.DocID != uk.DocID {
		t.Errorf("doc ids en %q uk %q", en.DocID, uk.DocID)
	}
	if f := fieldsOf(t, en); f["title"] != "Copy of About" || f["intro"] != "Hi" {
		t.Errorf("en fields %v", f)
	}
	if f := fieldsOf(t, uk); f["title"] != "Copy of Про мене" {
		t.Errorf("uk fields %v", f)
	}
	if en.Slug != "about-copy" || uk.Slug != "pro-mene-copy" {
		t.Errorf("slugs %q %q", en.Slug, uk.Slug)
	}
	if string(en.Blocks) != `[{"id":"b1","type":"hero","data":{"title":"T"}}]` || string(uk.Blocks) != `[]` {
		t.Errorf("blocks %s / %s", en.Blocks, uk.Blocks)
	}
	for _, e := range got {
		if e.Status != "draft" || e.Live != nil {
			t.Errorf("%s: status %s live %v", e.Locale, e.Status, e.Live)
		}
	}
	// The answer is the copy in the language of the row it was asked for.
	var out struct{ ID, Locale string }
	if err := json.Unmarshal([]byte(body), &out); err != nil || out.ID != uk.ID || out.Locale != "uk" {
		t.Errorf("answer %s", body)
	}
	if len(c.fc.entries) != 4 {
		t.Errorf("source changed: %d entries", len(c.fc.entries))
	}
}

func TestDuplicateSlugSuffix(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	c.fc.taken["en|about-copy"], c.fc.taken["uk|pro-mene-copy"] = true, true
	c.fc.taken["en|about-copy-2"] = true
	if code, body := c.duplicate("editor", "src-en"); code != 201 {
		t.Fatalf("duplicate = %d %s", code, body)
	}
	got := c.copies()
	if got["en"].Slug != "about-copy-3" || got["uk"].Slug != "pro-mene-copy-2" {
		t.Errorf("slugs en %q uk %q", got["en"].Slug, got["uk"].Slug)
	}
}

func TestDuplicateSlugTakenOneLanguage(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	c.fc.taken["uk|pro-mene-copy"] = true
	if code, body := c.duplicate("editor", "src-en"); code != 201 {
		t.Fatalf("duplicate = %d %s", code, body)
	}
	got := c.copies()
	if got["en"].Slug != "about-copy" || got["uk"].Slug != "pro-mene-copy-2" {
		t.Errorf("slugs en %q uk %q", got["en"].Slug, got["uk"].Slug)
	}
}

func TestDuplicateHome(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	e := c.fc.entries["src-en"]
	e.Slug = "home"
	c.fc.put(e)
	if code, body := c.duplicate("editor", "src-en"); code != 201 {
		t.Fatalf("duplicate = %d %s", code, body)
	}
	if got := c.copies()["en"].Slug; got != "home-copy" {
		t.Errorf("home copy slug %q", got)
	}
}

func TestDuplicateNoCreatePerm(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	// The deleter may edit and delete pages, not create them.
	if code, body := c.duplicate("deleter", "src-en"); code != 403 {
		t.Errorf("deleter = %d %s", code, body)
	}
	if len(c.copies()) != 0 {
		t.Errorf("copies made: %+v", c.copies())
	}
}

func TestDuplicateLocaleScope(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	if err := c.auth.SetSiteLocales(context.Background(), c.users["editor"].ID, c.s1.ID, []string{"en"}); err != nil {
		t.Fatal(err)
	}
	if code, body := c.duplicate("editor", "src-en"); code != 403 {
		t.Errorf("limited editor = %d %s", code, body)
	}
	if len(c.copies()) != 0 {
		t.Errorf("copies made: %+v", c.copies())
	}
}

func TestDuplicateNoDefaultLanguage(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	delete(c.fc.entries, "src-en")
	uk := c.fc.entries["src-uk"]
	uk.Languages = []module.LangState{{Locale: "en", Status: "missing"}, {Locale: "uk", ID: "src-uk", Status: "draft"}}
	c.fc.put(uk)
	code, body := c.duplicate("editor", "src-uk")
	if code != 422 || !strings.Contains(body, "This document has no en version to copy from") {
		t.Errorf("no en = %d %s", code, body)
	}
	if len(c.copies()) != 0 {
		t.Errorf("copies made: %+v", c.copies())
	}
}

func TestDuplicateCompensates(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	// The uk copy is the first translation the fake makes: "tr-" + its counter.
	c.fc.updateErr = errors.New("disk full")
	code, body := c.duplicate("editor", "src-en")
	if code != 500 {
		t.Errorf("failed copy = %d %s", code, body)
	}
	if len(c.copies()) != 0 {
		t.Errorf("half copy left: %+v", c.copies())
	}
	if len(c.fc.trash) != 0 {
		t.Errorf("copy left in the trash: %+v", c.fc.trash)
	}
	if len(c.fc.entries) != 2 {
		t.Errorf("source changed: %d entries", len(c.fc.entries))
	}
}

func TestDuplicateEvents(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	if code, body := c.duplicate("editor", "src-en"); code != 201 {
		t.Fatalf("duplicate = %d %s", code, body)
	}
	var names []string
	for _, e := range c.events.take() {
		names = append(names, e.Name)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != events.ContentSaved+","+events.ContentSaved {
		t.Errorf("events %v", names)
	}
}

// A request the browser gave up on (tab closed) still drops a half copy: the clean-up does not ride the request.
func TestDuplicateDropSurvivesCancel(t *testing.T) {
	c := newCollEnv(t)
	c.seedDup()
	c.fc.put(module.Entry{ID: "half", DocID: "doc-half", SiteID: c.s1.ID, Locale: "en", Slug: "about-copy", Status: "draft"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cc := collCall{ctx: ctx, d: Deps{}, def: module.CollectionDef{Type: "pages.page", Impl: c.fc}, site: c.s1, user: c.users["editor"]}
	cc.dropCopy("half")
	if _, ok := c.fc.entries["half"]; ok {
		t.Error("half copy left after a cancelled request")
	}
	if len(c.fc.trash) != 0 {
		t.Errorf("half copy left in the trash: %+v", c.fc.trash)
	}
}
