package adminapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"openholm.com/core/events"
	"openholm.com/core/module"
)

type trashEntryOut struct {
	ID     string `json:"id"`
	Locale string `json:"locale"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
	Before string `json:"before"`
}

type trashItemOut struct {
	Type          string          `json:"type"`
	TypeLabel     string          `json:"typeLabel"`
	TrashID       string          `json:"trashId"`
	DocID         string          `json:"docId"`
	TrashedAt     string          `json:"trashedAt"`
	TrashedBy     int64           `json:"trashedBy"`
	TrashedByName string          `json:"trashedByName"`
	PurgeAt       string          `json:"purgeAt"`
	Entries       []trashEntryOut `json:"entries"`
}

type takenOut struct {
	EntryID  string `json:"entryId"`
	Locale   string `json:"locale"`
	Slug     string `json:"slug"`
	Proposed string `json:"proposed"`
}

type trashResultOut struct {
	TrashID      string     `json:"trashId"`
	OK           bool       `json:"ok"`
	Code         string     `json:"code"`
	Taken        []takenOut `json:"taken"`
	LocalesTaken []string   `json:"localesTaken"`
}

func (c *collEnv) tpath(rest string) string { return fmt.Sprintf("/sites/%d/trash%s", c.s1.ID, rest) }

// trashOf lists the site's trash as who sees it.
func (c *collEnv) trashOf(who string) []trashItemOut {
	c.t.Helper()
	rec := c.do("GET", c.tpath(""), nil, withCookie(c.cookies[who]))
	if rec.Code != 200 {
		c.t.Fatalf("trash for %s = %d %s", who, rec.Code, rec.Body)
	}
	var out struct{ Items []trashItemOut }
	decode(c.t, rec, &out)
	if out.Items == nil {
		c.t.Fatalf("trash for %s: items is not a list: %s", who, rec.Body)
	}
	return out.Items
}

// trashCall posts items to /trash/<action> as who and returns the results.
func (c *collEnv) trashCall(who, action string, items ...map[string]any) []trashResultOut {
	c.t.Helper()
	rec := c.do("POST", c.tpath("/"+action), map[string]any{"items": items}, withCookie(c.cookies[who]))
	if rec.Code != 200 {
		c.t.Fatalf("%s by %s = %d %s", action, who, rec.Code, rec.Body)
	}
	var out struct{ Results []trashResultOut }
	decode(c.t, rec, &out)
	return out.Results
}

// trashDelete deletes the entry at rest (".../entries" + rest) as who and returns the trash id it answers.
func (c *collEnv) trashDelete(who, rest string) string {
	c.t.Helper()
	rec := c.do("DELETE", c.path(rest), nil, withCookie(c.cookies[who]))
	if rec.Code != 200 {
		c.t.Fatalf("delete %s by %s = %d %s", rest, who, rec.Code, rec.Body)
	}
	var out map[string]any
	decode(c.t, rec, &out)
	id, _ := out["trashId"].(string)
	if id == "" || len(out) != 1 {
		c.t.Fatalf("delete %s answered %s, want {trashId}", rest, rec.Body)
	}
	return id
}

func row(typ, id string) map[string]any { return map[string]any{"type": typ, "trashId": id} }

// A delete moves the entry to the trash and answers the trash id: one content.trashed per entry moved, none of
// content.deleted (the entry can come back, so its media uses and the like stay).
func TestDeleteMovesToTrash(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	c.events.take()
	if id := c.trashDelete("editor", "/draft-other?version=v1"); id != "trash-draft-other" {
		t.Errorf("trash id = %q", id)
	}
	want := []events.Event{{Name: events.ContentTrashed, SiteID: c.s1.ID, Type: "pages.page", Entry: "draft-other", Locale: "en", Version: "v1"}}
	if got := c.events.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
	if _, ok := c.fc.trash["trash-draft-other"]; !ok {
		t.Error("the entry is not in the trash")
	}
	if c.fc.trash["trash-draft-other"].doc.TrashedBy != c.users["editor"].ID {
		t.Errorf("trashed by %d, want the editor", c.fc.trash["trash-draft-other"].doc.TrashedBy)
	}

	langs := []module.LangState{{Locale: "en", ID: "about-en", Status: "draft"}, {Locale: "uk", ID: "about-uk", Status: "draft"}}
	c.put(module.Entry{ID: "about-en", DocID: "about", SiteID: c.s1.ID, Locale: "en", Slug: "about", Status: "draft", Languages: langs})
	c.put(module.Entry{ID: "about-uk", DocID: "about", SiteID: c.s1.ID, Locale: "uk", Slug: "pro", Status: "draft", Languages: langs})
	if id := c.trashDelete("editor", "/about-en?version=v1&all=true"); id != "trash-about" {
		t.Errorf("document trash id = %q", id)
	}
	var names []string
	for _, e := range c.events.take() {
		names = append(names, e.Name+" "+e.Entry)
	}
	if got := strings.Join(names, ","); got != "content.trashed about-en,content.trashed about-uk" {
		t.Errorf("document events = %s", got)
	}
}

// The trash lists every row of the types the person may delete, the one trashed last first, each with its type,
// who moved it and when it goes for good; a person without the Delete permission sees nothing, and another site's
// trash is not there.
func TestTrashList(t *testing.T) {
	posts := newFakeColl()
	c := newCollEnvExtra(t, collPerms, nil, module.CollectionDef{
		Type: "posts.post", Label: "Posts", Section: "content", Order: 20, TitleField: "title",
		Perms:  module.CollectionPerms{Create: "pages.create", Edit: "pages.edit", Publish: "pages.publish", Delete: "pages.delete"},
		Labels: module.CollectionLabels{Singular: "posts.singular"},
		Impl:   posts,
	})
	c.seed()
	posts.trashN = 5 // the post goes to the trash at 10:05, after the pages
	langs := []module.LangState{{Locale: "en", ID: "about-en", Status: "published", Changed: true}, {Locale: "uk", ID: "about-uk", Status: "draft"}}
	c.put(module.Entry{ID: "about-en", DocID: "about", SiteID: c.s1.ID, Locale: "en", Slug: "about", Status: "published", Changed: true,
		Fields: json.RawMessage(`{"title":"About"}`), Languages: langs})
	c.put(module.Entry{ID: "about-uk", DocID: "about", SiteID: c.s1.ID, Locale: "uk", Slug: "pro", Status: "draft",
		Fields: json.RawMessage(`{"title":"Про"}`), Languages: langs})
	c.trashDelete("editor", "/pub-other?version=v1")
	c.trashDelete("editor", "/about-uk?version=v1&all=true")
	posts.put(module.Entry{ID: "post-1", DocID: "post", SiteID: c.s1.ID, Locale: "en", Slug: "hello", Status: "draft", Fields: json.RawMessage(`{"title":"Hello"}`)})
	if rec := c.do("DELETE", fmt.Sprintf("/sites/%d/collections/posts.post/entries/post-1?version=v1", c.s1.ID), nil, withCookie(c.cookies["owner"])); rec.Code != 200 {
		t.Fatalf("delete a post = %d %s", rec.Code, rec.Body)
	}
	// Another site's trash.
	c.put(module.Entry{ID: "s2-page", SiteID: c.s2.ID, Locale: "en", Slug: "x", Status: "draft"})
	if rec := c.do("DELETE", fmt.Sprintf("/sites/%d/collections/pages.page/entries/s2-page?version=v1", c.s2.ID), nil, withCookie(c.cookies["owner"])); rec.Code != 200 {
		t.Fatalf("delete on site 2 = %d %s", rec.Code, rec.Body)
	}

	items := c.trashOf("editor")
	var ids []string
	for _, it := range items {
		ids = append(ids, it.TrashID)
	}
	if got := strings.Join(ids, ","); got != "trash-post-1,trash-about,trash-pub-other" {
		t.Fatalf("trash = %s, want the newest first, site 1 only", got)
	}
	ed := c.users["editor"]
	want := trashItemOut{
		Type: "pages.page", TypeLabel: "Pages", TrashID: "trash-about", DocID: "about",
		TrashedAt: "2026-12-01T10:01:00Z", TrashedBy: ed.ID, TrashedByName: "Name of editor@site.test", PurgeAt: "2026-12-31T10:01:00Z",
		Entries: []trashEntryOut{
			{ID: "about-en", Locale: "en", Slug: "about", Title: "About", Before: "changed"},
			{ID: "about-uk", Locale: "uk", Slug: "pro", Title: "Про", Before: "draft"},
		},
	}
	if !reflect.DeepEqual(items[1], want) {
		t.Errorf("row = %+v\nwant %+v", items[1], want)
	}
	if p := items[0]; p.Type != "posts.post" || p.TypeLabel != "posts.singular" || p.TrashedByName != "Name of owner@site.test" {
		t.Errorf("post row = %+v", p)
	}
	if p := items[2]; p.Entries[0].Before != "published" || p.Entries[0].Title != "T pub-other" {
		t.Errorf("published row = %+v", p)
	}
	// The exact keys of a row and of its entries.
	rec := c.do("GET", c.tpath(""), nil, withCookie(c.cookies["editor"]))
	for _, k := range []string{`"type":`, `"typeLabel":`, `"trashId":`, `"docId":`, `"trashedAt":`, `"trashedBy":`, `"trashedByName":`, `"purgeAt":`,
		`"entries":`, `"id":`, `"locale":`, `"slug":`, `"title":`, `"before":`} {
		if !strings.Contains(rec.Body.String(), k) {
			t.Errorf("no %s in %s", k, rec.Body)
		}
	}

	if got := c.trashOf("deleter"); len(got) != 3 {
		t.Errorf("deleter sees %d rows, want 3", len(got))
	}
	for _, who := range []string{"author", "clerk"} {
		if got := c.trashOf(who); len(got) != 0 {
			t.Errorf("%s (no Delete permission) sees %+v", who, got)
		}
	}
	if rec := c.do("GET", c.tpath(""), nil, withCookie(c.cookies["nobody"])); rec.Code != 403 {
		t.Errorf("no role on the site = %d", rec.Code)
	}
}

// Restore brings rows back as drafts, each on its own: a taken address or language refuses the row whole with what
// is taken and a proposed address; slugs gives the entries new addresses; a person without Delete is refused.
func TestTrashRestore(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	c.put(module.Entry{ID: "pub-changed", SiteID: c.s1.ID, Locale: "en", Slug: "pub-changed", Status: "published", Changed: true})
	for _, id := range []string{"draft-own", "pub-other", "draft-other", "pub-changed"} {
		c.trashDelete("editor", "/"+id+"?version=v1")
	}
	c.fc.restoreTaken["trash-pub-other"] = []module.TakenSlug{{EntryID: "pub-other", Locale: "en", Slug: "pub-other", Proposed: "pub-other-2"}}
	c.fc.restoreLocales["trash-draft-other"] = []string{"uk"}
	c.events.take()

	got := c.trashCall("editor", "restore", row("pages.page", "trash-draft-own"), row("pages.page", "trash-pub-other"),
		row("pages.page", "trash-draft-other"), row("pages.page", "nope"), row("posts.none", "trash-x"), row("pages.page", "trash-pub-changed"))
	want := []trashResultOut{
		{TrashID: "trash-draft-own", OK: true},
		{TrashID: "trash-pub-other", Code: "conflict", Taken: []takenOut{{EntryID: "pub-other", Locale: "en", Slug: "pub-other", Proposed: "pub-other-2"}}},
		{TrashID: "trash-draft-other", Code: "conflict", LocalesTaken: []string{"uk"}},
		{TrashID: "nope", Code: "not_found"},
		{TrashID: "trash-x", Code: "not_found"},
		{TrashID: "trash-pub-changed", OK: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("results = %+v\nwant %+v", got, want)
	}
	if e, ok := c.fc.entries["draft-own"]; !ok || e.Status != "draft" {
		t.Errorf("draft-own = %+v, %v; want back as a draft", e, ok)
	}
	if e := c.fc.entries["pub-changed"]; e.Status != "draft" || e.Live != nil {
		t.Errorf("a live entry came back as %+v, want a draft", e)
	}
	if _, ok := c.fc.entries["pub-other"]; ok {
		t.Error("a conflicting row came back")
	}
	if c.fc.lastRestoreBy != c.users["editor"].ID {
		t.Errorf("restored by %d", c.fc.lastRestoreBy)
	}
	var names []string
	for _, e := range c.events.take() {
		names = append(names, e.Name+" "+e.Entry)
	}
	if g := strings.Join(names, ","); g != "content.saved draft-own,content.saved pub-changed" {
		t.Errorf("events = %s", g)
	}

	// The proposed address, or one the person typed, resolves the conflict.
	got = c.trashCall("editor", "restore", map[string]any{"type": "pages.page", "trashId": "trash-pub-other", "slugs": map[string]string{"pub-other": "pub-other-2"}})
	if len(got) != 1 || !got[0].OK {
		t.Fatalf("restore with slugs = %+v", got)
	}
	if e := c.fc.entries["pub-other"]; e.Slug != "pub-other-2" || e.Status != "draft" {
		t.Errorf("restored with slugs = %+v", e)
	}

	// Restoring needs the type's Delete permission.
	if got := c.trashCall("author", "restore", row("pages.page", "trash-draft-other")); len(got) != 1 || got[0].Code != "forbidden" {
		t.Errorf("author restore = %+v, want forbidden", got)
	}
	// Delete without Publish is enough to restore, a live entry too: it comes back as a draft.
	c.fc.restoreLocales["trash-draft-other"] = nil
	if got := c.trashCall("deleter", "restore", row("pages.page", "trash-draft-other")); len(got) != 1 || !got[0].OK {
		t.Errorf("deleter restore = %+v, want ok", got)
	}
}

// Delete forever erases rows at once with their history: one content.deleted per entry. An entry that was live
// also needs the Publish permission, as deleting it did.
func TestTrashPurge(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	c.put(module.Entry{ID: "pub-changed", SiteID: c.s1.ID, Locale: "en", Slug: "pub-changed", Status: "published", Changed: true})
	for _, id := range []string{"pub-other", "draft-other", "pub-changed"} {
		c.trashDelete("editor", "/"+id+"?version=v1")
	}
	c.events.take()

	got := c.trashCall("deleter", "purge", row("pages.page", "trash-pub-other"), row("pages.page", "trash-draft-other"),
		row("pages.page", "trash-pub-changed"), row("pages.page", "nope"))
	want := []trashResultOut{
		{TrashID: "trash-pub-other", Code: "forbidden"},
		{TrashID: "trash-draft-other", OK: true},
		{TrashID: "trash-pub-changed", Code: "forbidden"},
		{TrashID: "nope", Code: "not_found"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("deleter purge = %+v\nwant %+v", got, want)
	}
	wantEv := []events.Event{{Name: events.ContentDeleted, SiteID: c.s1.ID, Type: "pages.page", Entry: "draft-other", Locale: "en", Version: "v1"}}
	if ev := c.events.take(); !reflect.DeepEqual(ev, wantEv) {
		t.Errorf("events = %+v, want %+v", ev, wantEv)
	}
	if _, ok := c.fc.trash["trash-pub-other"]; !ok {
		t.Error("a refused row was purged")
	}
	if got := c.trashCall("author", "purge", row("pages.page", "trash-pub-other")); got[0].Code != "forbidden" {
		t.Errorf("author purge = %+v", got)
	}
	if got := c.trashCall("editor", "purge", row("pages.page", "trash-pub-other")); !got[0].OK {
		t.Errorf("editor purge = %+v", got)
	}
	if _, ok := c.fc.trash["trash-pub-other"]; ok {
		t.Error("the row is still in the trash")
	}
}

// Empty the trash purges every row the person may purge and counts the rest as skipped.
func TestTrashEmpty(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	for _, id := range []string{"pub-other", "draft-other", "draft-own"} {
		c.trashDelete("editor", "/"+id+"?version=v1")
	}
	c.events.take()
	empty := func(who string) (purged, skipped int) {
		t.Helper()
		rec := c.do("POST", c.tpath("/empty"), nil, withCookie(c.cookies[who]))
		if rec.Code != 200 {
			t.Fatalf("empty by %s = %d %s", who, rec.Code, rec.Body)
		}
		var out struct{ Purged, Skipped int }
		decode(t, rec, &out)
		return out.Purged, out.Skipped
	}
	if p, s := empty("author"); p != 0 || s != 0 {
		t.Errorf("author empty = %d purged, %d skipped; want nothing", p, s)
	}
	if p, s := empty("deleter"); p != 2 || s != 1 {
		t.Errorf("deleter empty = %d purged, %d skipped; want 2, 1", p, s)
	}
	if n := len(c.events.take()); n != 2 {
		t.Errorf("deleter empty emitted %d events, want 2 content.deleted", n)
	}
	if p, s := empty("editor"); p != 1 || s != 0 {
		t.Errorf("editor empty = %d purged, %d skipped; want 1, 0", p, s)
	}
	if ev := c.events.take(); len(ev) != 1 || ev[0].Name != events.ContentDeleted || ev[0].Entry != "pub-other" {
		t.Errorf("editor empty events = %+v", ev)
	}
	if len(c.fc.trash) != 0 {
		t.Errorf("trash left: %v", c.fc.trash)
	}
}

// API tokens never reach the trash.
func TestTrashRefusesTokens(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	tok := c.bearerOf(c.users["owner"], true)
	for _, call := range []struct{ method, rest string }{{"GET", ""}, {"POST", "/restore"}, {"POST", "/purge"}, {"POST", "/empty"}} {
		var body any
		if call.method == "POST" && call.rest != "/empty" {
			body = map[string]any{"items": []any{row("pages.page", "x")}}
		}
		wantProblem(t, c.do(call.method, c.tpath(call.rest), body, tok), 403, "token_forbidden")
	}
}

// The Content section has Trash, with the count of rows, only when the trash holds a row the person may see.
func TestManifestTrashItem(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	trash := func(m manifestOut) string {
		for _, s := range m.Sections {
			for _, it := range s.Items {
				if it.ID == "trash" {
					b := ""
					if it.Badge != nil {
						b = fmt.Sprintf(" %d %s %s", it.Badge.Count, it.Badge.Label, it.Badge.Route)
					}
					return s.ID + " " + it.Label + " " + it.Route + b
				}
			}
		}
		return ""
	}
	if got := trash(c.manifest("editor")); got != "" {
		t.Errorf("empty trash: item %q", got)
	}
	c.trashDelete("editor", "/draft-other?version=v1")
	c.trashDelete("editor", "/pub-other?version=v1")
	if got, want := trash(c.manifest("editor")), "content Trash /trash 2 trash.count /trash"; got != want {
		t.Errorf("editor trash item = %q, want %q", got, want)
	}
	if got := c.manifest("editor").items(); got != "content/pages.page,content/trash,media/media,site.look/menus,workspace/sites,workspace/tokens" {
		t.Errorf("editor items = %s", got)
	}
	if got := trash(c.manifest("deleter")); got == "" {
		t.Error("deleter: no trash item")
	}
	if got := trash(c.manifest("author")); got != "" {
		t.Errorf("author (no Delete permission): item %q", got)
	}
	// A token never opens the trash, so its manifest has no item.
	rec := c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, c.bearerOf(c.users["owner"], false))
	var m manifestOut
	decode(t, rec, &m)
	if got := trash(m); rec.Code != 200 || got != "" {
		t.Errorf("token manifest = %d, trash item %q", rec.Code, got)
	}
}
