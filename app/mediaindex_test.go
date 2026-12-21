package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"openholm.com/core/adminapi"
	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// memColl keeps entries in memory: what the index reads (Get, List, Trash).
type memColl struct {
	stubColl
	mu      sync.Mutex
	entries map[string]module.Entry
	trash   []module.TrashedDoc // what Trash lists, on every site
}

func (c *memColl) Trash(context.Context, int64) ([]module.TrashedDoc, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.trash, nil
}

func (c *memColl) put(e module.Entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[e.ID] = e
}

func (c *memColl) drop(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, id)
}

func (c *memColl) Get(_ context.Context, siteID int64, id string) (module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok || e.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	return e, nil
}

func (c *memColl) List(_ context.Context, siteID int64, locale string) ([]module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []module.Entry
	for _, e := range c.entries {
		if e.SiteID == siteID && e.Locale == locale {
			e.Fields, e.Blocks, e.Live = nil, nil, nil
			out = append(out, e)
		}
	}
	return out, nil
}

// idxMod declares pages.page (a cover field, image blocks) over a memColl and renders /e/{id}: the live cover of
// entry id, resolved through the core's media lookup.
type idxMod struct {
	coll    *memColl
	renders map[string]int
}

func (m *idxMod) Info() module.Info { return module.Info{Name: "idx", Version: "0.1.0"} }
func (m *idxMod) Register(r module.Registrar) error {
	r.Permission(module.Permission{ID: "pages.edit", Label: "Edit pages", Group: "Pages"})
	r.Collection(module.CollectionDef{
		Type: "pages.page", Label: "Pages", Section: "content", Impl: m.coll,
		Perms:  module.CollectionPerms{Create: "pages.edit", Edit: "pages.edit", Publish: "pages.edit", Delete: "pages.edit"},
		Fields: json.RawMessage(`{"type": "object", "properties": {"cover": ` + media.Field(media.FieldOpts{Pair: true}) + `}}`),
		// "image" is a module block; "a-pic" (a light/dark pair) a block of theme "a".
		Blocks: func(theme string) map[string]module.BlockSchema {
			bs := map[string]module.BlockSchema{"image": {Label: "Image", Schema: json.RawMessage(
				`{"type": "object", "properties": {"image": ` + media.Field(media.FieldOpts{}) + `}}`)}}
			if theme == "a" {
				bs["a-pic"] = module.BlockSchema{Label: "Picture", Schema: json.RawMessage(
					`{"type": "object", "properties": {"pic": ` + media.Field(media.FieldOpts{Pair: true}) + `}}`)}
			}
			return bs
		},
	})
	lk := r.Media()
	r.PublicRoute("GET", "/e/{id}", func(w http.ResponseWriter, req *http.Request) {
		s, _ := site.FromContext(req.Context())
		id := req.PathValue("id")
		m.renders[id]++
		e, err := m.coll.Get(req.Context(), s.ID, id)
		if err != nil || e.Live == nil {
			http.NotFound(w, req)
			return
		}
		var f map[string]any
		json.Unmarshal(e.Live.Fields, &f)
		ref := lk.Resolve(req.Context(), s.ID, f["cover"])
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if ref != nil {
			fmt.Fprintf(w, "<p>%s</p>", ref.URL)
		}
	})
	return nil
}

func newIndexApp(t *testing.T) (*App, *idxMod, site.Site) {
	t.Helper()
	m := &idxMod{coll: &memColl{entries: map[string]module.Entry{}}, renders: map[string]int{}}
	a, _, _ := newApp(t, m, testTheme(t, "a", nil))
	return a, m, createSite(t, a, "t.localhost", "t")
}

var fileSeq atomic.Int64

// addFile stores a file row of kind on the site (the bytes are not an image; the index reads rows only).
func addFile(t *testing.T, a *App, siteID int64, kind string) media.Item {
	t.Helper()
	body := []byte(fmt.Sprintf("%s-%d-%d", kind, siteID, fileSeq.Add(1)))
	sum := sha256.Sum256(body)
	it := media.Item{SiteID: siteID, Kind: kind, MIME: "image/png", Name: "f.png", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
	if err := a.media.Create(context.Background(), &it, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	return it
}

// useRow is a row of core_media_uses with the file's pid.
type useRow struct {
	PID, Owner, Type, Doc, Entry, Locale, Path string
	Draft, Live, AltEmpty                      bool
}

func usesOf(t *testing.T, a *App, siteID int64) []useRow {
	t.Helper()
	rows, err := a.db.QueryContext(context.Background(), `SELECT m.pid, u.owner, u.type, u.doc_id, u.entry_id, u.locale, u.path,
		u.in_draft, u.in_live, u.alt_empty FROM core_media_uses u JOIN core_media m ON m.id = u.media_id
		WHERE u.site_id = ? ORDER BY u.entry_id, u.path, m.pid`, siteID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []useRow
	for rows.Next() {
		var r useRow
		if err := rows.Scan(&r.PID, &r.Owner, &r.Type, &r.Doc, &r.Entry, &r.Locale, &r.Path, &r.Draft, &r.Live, &r.AltEmpty); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func wantUses(t *testing.T, a *App, siteID int64, want []useRow) {
	t.Helper()
	if got := usesOf(t, a, siteID); !reflect.DeepEqual(got, want) {
		t.Fatalf("uses\n got %+v\nwant %+v", got, want)
	}
}

func coverJSON(pid, alt string) json.RawMessage {
	return json.RawMessage(`{"cover": {"id": "` + pid + `", "alt": "` + alt + `"}}`)
}

func imageBlocks(pids ...string) json.RawMessage {
	var parts []string
	for i, pid := range pids {
		parts = append(parts, fmt.Sprintf(`{"id": "b%d", "type": "image", "data": {"image": {"id": "%s", "alt": ""}}}`, i, pid))
	}
	return json.RawMessage("[" + strings.Join(parts, ",") + "]")
}

func contentEvent(name string, e module.Entry) events.Event {
	return events.Event{Name: name, SiteID: e.SiteID, Type: "pages.page", Doc: e.DocID, Entry: e.ID, Locale: e.Locale}
}

func TestIndexDraftAndLive(t *testing.T) {
	a, m, s := newIndexApp(t)
	ctx := context.Background()
	x, y := addFile(t, a, s.ID, media.KindImage), addFile(t, a, s.ID, media.KindImage)
	e := module.Entry{ID: "e1", DocID: "d1", SiteID: s.ID, Locale: "en", Fields: coverJSON(x.PID, "X"), Blocks: imageBlocks(y.PID)}
	m.coll.put(e)
	a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
	row := func(pid, path string, draft, live, altEmpty bool) useRow {
		return useRow{pid, "entry", "pages.page", "d1", "e1", "en", path, draft, live, altEmpty}
	}
	wantUses(t, a, s.ID, []useRow{row(y.PID, "/blocks/0/data/image", true, false, true), row(x.PID, "/fields/cover", true, false, false)})

	e.Live = &module.LiveCopy{Fields: e.Fields, Blocks: e.Blocks}
	m.coll.put(e)
	a.events.Publish(ctx, contentEvent(events.ContentPublished, e))
	wantUses(t, a, s.ID, []useRow{row(y.PID, "/blocks/0/data/image", true, true, true), row(x.PID, "/fields/cover", true, true, false)})

	// The image leaves the draft only: the live copy still shows it.
	e.Blocks = imageBlocks()
	m.coll.put(e)
	a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
	wantUses(t, a, s.ID, []useRow{row(y.PID, "/blocks/0/data/image", false, true, true), row(x.PID, "/fields/cover", true, true, false)})

	// Saving again changes nothing; unpublishing leaves the draft's uses.
	a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
	e.Live = nil
	m.coll.put(e)
	a.events.Publish(ctx, contentEvent(events.ContentUnpublished, e))
	wantUses(t, a, s.ID, []useRow{row(x.PID, "/fields/cover", true, false, false)})
}

func TestDeletedEntryClearsUses(t *testing.T) {
	a, m, s := newIndexApp(t)
	ctx := context.Background()
	x := addFile(t, a, s.ID, media.KindImage)
	en := module.Entry{ID: "e1", DocID: "d1", SiteID: s.ID, Locale: "en", Fields: coverJSON(x.PID, "X")}
	uk := module.Entry{ID: "e2", DocID: "d1", SiteID: s.ID, Locale: "uk", Fields: coverJSON(x.PID, "")}
	for _, e := range []module.Entry{en, uk} {
		m.coll.put(e)
		a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
	}
	if n := len(usesOf(t, a, s.ID)); n != 2 {
		t.Fatalf("%d uses, want 2 (one per language)", n)
	}
	m.coll.drop("e2")
	a.events.Publish(ctx, contentEvent(events.ContentDeleted, uk))
	wantUses(t, a, s.ID, []useRow{{x.PID, "entry", "pages.page", "d1", "e1", "en", "/fields/cover", true, false, false}})

	// An event for an entry that is gone (another process deleted it) clears it too.
	m.coll.drop("e1")
	a.events.Publish(ctx, contentEvent(events.ContentSaved, en))
	wantUses(t, a, s.ID, nil)
}

// The files of a block whose type is no longer offered stay in the index; a file of another site never does.
func TestIndexUnknownBlockAndForeignFile(t *testing.T) {
	a, m, s := newIndexApp(t)
	ctx := context.Background()
	other := createSite(t, a, "o.localhost", "t")
	x, foreign := addFile(t, a, s.ID, media.KindImage), addFile(t, a, other.ID, media.KindImage)
	e := module.Entry{ID: "e1", DocID: "d1", SiteID: s.ID, Locale: "en", Fields: coverJSON(foreign.PID, "F"),
		Blocks: json.RawMessage(`[{"id": "b0", "type": "gone", "data": {"pic": {"id": "` + x.PID + `", "alt": "A"}}}]`)}
	m.coll.put(e)
	a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
	wantUses(t, a, s.ID, []useRow{{x.PID, "entry", "pages.page", "d1", "e1", "en", "/blocks/0/data/pic", true, false, false}})
	wantUses(t, a, other.ID, nil)

	// A use inside such a block raises no publish issue (the site does not render the block, the editor
	// cannot edit it), even with its file in the trash and no alt; it stays a use.
	if _, err := a.db.ExecContext(ctx, `UPDATE core_media SET trashed_at = '2026-11-01T00:00:00Z' WHERE id = ?`, x.ID); err != nil {
		t.Fatal(err)
	}
	e.Fields = json.RawMessage(`{}`)
	e.Blocks = json.RawMessage(`[{"id": "b0", "type": "gone", "data": {"pic": {"id": "` + x.PID + `", "alt": ""}}}]`)
	m.coll.put(e)
	a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
	def, _ := a.collectionDef("pages.page")
	issues, err := a.media.Issues(ctx, s.ID, "en", adminapi.EntryRefs(def, []string{s.Theme}, e.Fields, e.Blocks))
	if err != nil || len(issues) != 0 {
		t.Errorf("issues = %+v (%v), want none", issues, err)
	}
	wantUses(t, a, s.ID, []useRow{{x.PID, "entry", "pages.page", "d1", "e1", "en", "/blocks/0/data/pic", true, false, false}})
}

func TestSettingUseIndexed(t *testing.T) {
	a, _, s := newIndexApp(t)
	ctx := context.Background()
	logo, icon := addFile(t, a, s.ID, media.KindImage), addFile(t, a, s.ID, media.KindSVG)
	putGeneral(t, a, s.ID, `{"name": "Test Site", "logo": {"id": "`+logo.PID+`", "alt": "Logo"}, "icon": {"id": "`+icon.PID+`", "alt": ""}}`)
	a.events.Publish(ctx, events.Event{Name: events.SettingsChanged, SiteID: s.ID, Group: "general"})
	wantUses(t, a, s.ID, []useRow{
		{icon.PID, "setting", "", "", "", "", "/settings/general/icon", true, true, true},
		{logo.PID, "setting", "", "", "", "", "/settings/general/logo", true, true, false},
	})
	putGeneral(t, a, s.ID, `{"name": "Test Site", "logo": {"id": "`+logo.PID+`", "alt": "Logo"}}`)
	a.events.Publish(ctx, events.Event{Name: events.SettingsChanged, SiteID: s.ID, Group: "general"})
	wantUses(t, a, s.ID, []useRow{{logo.PID, "setting", "", "", "", "", "/settings/general/logo", true, true, false}})
	// Another group's change and an unknown group leave the logo alone.
	a.events.Publish(ctx, events.Event{Name: events.SettingsChanged, SiteID: s.ID, Group: "contact"})
	a.events.Publish(ctx, events.Event{Name: events.SettingsChanged, SiteID: s.ID, Group: "redirects"})
	if n := len(usesOf(t, a, s.ID)); n != 1 {
		t.Errorf("%d uses after other groups changed, want 1", n)
	}
}

// A file's replacement drops the pages that show it (they are tagged media:<pid>), and only those.
func TestReplaceDropsPagesUsingFile(t *testing.T) {
	a, m, s := newIndexApp(t)
	ctx := context.Background()
	x, y := addFile(t, a, s.ID, media.KindImage), addFile(t, a, s.ID, media.KindImage)
	for id, pid := range map[string]string{"a": x.PID, "b": y.PID} {
		f := coverJSON(pid, "C")
		e := module.Entry{ID: id, DocID: id, SiteID: s.ID, Locale: "en", Fields: f, Live: &module.LiveCopy{Fields: f}}
		m.coll.put(e)
		a.events.Publish(ctx, contentEvent(events.ContentPublished, e))
	}
	for _, id := range []string{"a", "b", "a", "b"} {
		if rec := get(a, "t.localhost", "/e/"+id); rec.Code != 200 || !strings.Contains(rec.Body.String(), "/_media/") {
			t.Fatalf("/e/%s = %d %s", id, rec.Code, rec.Body)
		}
	}
	if m.renders["a"] != 1 || m.renders["b"] != 1 {
		t.Fatalf("renders %v, want one each (cached)", m.renders)
	}
	a.events.Publish(ctx, events.Event{Name: events.MediaReplaced, SiteID: s.ID, Media: x.PID})
	get(a, "t.localhost", "/e/a")
	get(a, "t.localhost", "/e/b")
	if m.renders["a"] != 2 || m.renders["b"] != 1 {
		t.Errorf("renders after replacing a's file = %v, want a:2 b:1", m.renders)
	}
}

func TestReindexCommand(t *testing.T) {
	a, m, s := newIndexApp(t)
	ctx := context.Background()
	if err := a.AddLocale(ctx, s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	other := createSite(t, a, "o.localhost", "t")
	x, y, logo := addFile(t, a, s.ID, media.KindImage), addFile(t, a, s.ID, media.KindImage), addFile(t, a, s.ID, media.KindImage)
	z := addFile(t, a, other.ID, media.KindImage)
	entries := []module.Entry{
		{ID: "e1", DocID: "d1", SiteID: s.ID, Locale: "en", Fields: coverJSON(x.PID, "X"), Blocks: imageBlocks(y.PID),
			Live: &module.LiveCopy{Fields: coverJSON(x.PID, "X"), Blocks: imageBlocks(y.PID, x.PID)}},
		{ID: "e2", DocID: "d1", SiteID: s.ID, Locale: "uk", Fields: coverJSON(x.PID, "")},
		{ID: "e3", DocID: "d3", SiteID: other.ID, Locale: "en", Fields: coverJSON(z.PID, "Z")},
	}
	for _, e := range entries {
		m.coll.put(e)
		a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
	}
	putGeneral(t, a, s.ID, `{"name": "Test Site", "logo": {"id": "`+logo.PID+`", "alt": "Logo"}}`)
	a.events.Publish(ctx, events.Event{Name: events.SettingsChanged, SiteID: s.ID, Group: "general"})
	want, wantOther := usesOf(t, a, s.ID), usesOf(t, a, other.ID)
	if len(want) != 5 || len(wantOther) != 1 {
		t.Fatalf("seeded uses: %d and %d, want 5 and 1", len(want), len(wantOther))
	}

	// The index drifts: a CLI process wrote without it, rows went missing or stale.
	mangle := func() {
		for _, q := range []string{
			`DELETE FROM core_media_uses WHERE path = '/fields/cover'`,
			`UPDATE core_media_uses SET in_live = FALSE, alt_empty = TRUE`,
		} {
			if _, err := a.db.ExecContext(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := a.db.ExecContext(ctx, `INSERT INTO core_media_uses (site_id, media_id, owner, type, doc_id, entry_id, locale, path,
			in_draft, in_live) VALUES (?, ?, 'entry', 'pages.page', 'gone', 'gone', 'en', '/fields/cover', TRUE, TRUE)`, s.ID, y.ID); err != nil {
			t.Fatal(err)
		}
	}
	mangle()
	if err := a.RunCommand(ctx, []string{"media", "reindex", "--host", "t.localhost"}); err != nil {
		t.Fatal(err)
	}
	wantUses(t, a, s.ID, want)
	wantUses(t, a, other.ID, nil) // still as mangled: --host leaves another site alone

	mangle()
	if err := a.RunCommand(ctx, []string{"media", "reindex"}); err != nil {
		t.Fatal(err)
	}
	wantUses(t, a, s.ID, want)
	wantUses(t, a, other.ID, wantOther)

	if err := a.RunCommand(ctx, []string{"media", "reindex", "--host", "nope.localhost"}); err == nil {
		t.Error("unknown host: no error")
	}
}

// Saves racing each other leave the index as the last state of the entry, whatever order the events run in.
func TestIndexConcurrentSaves(t *testing.T) {
	a, m, s := newIndexApp(t)
	ctx := context.Background()
	files := []media.Item{addFile(t, a, s.ID, media.KindImage), addFile(t, a, s.ID, media.KindImage), addFile(t, a, s.ID, media.KindImage)}
	var mu sync.Mutex // orders the writes, as the collection's version check does
	last := 0
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mu.Lock()
			last = i
			e := module.Entry{ID: "e1", DocID: "d1", SiteID: s.ID, Locale: "en", Fields: coverJSON(files[i%3].PID, ""),
				Blocks: imageBlocks(files[(i+1)%3].PID)}
			m.coll.put(e)
			mu.Unlock()
			a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
		}()
	}
	wg.Wait()
	wantUses(t, a, s.ID, []useRow{
		{files[(last+1)%3].PID, "entry", "pages.page", "d1", "e1", "en", "/blocks/0/data/image", true, false, true},
		{files[last%3].PID, "entry", "pages.page", "d1", "e1", "en", "/fields/cover", true, false, true},
	})
}

// A block of a theme the site does not use (now) keeps its files' uses exact: read by that theme's schema,
// not by shape, so a missing alt counts and the dark version is a dark use.
func TestIndexBlockOfAnotherTheme(t *testing.T) {
	a, m, s := newIndexApp(t) // the site is on theme "t"; "a" is compiled too
	ctx := context.Background()
	x, y := addFile(t, a, s.ID, media.KindImage), addFile(t, a, s.ID, media.KindImage)
	e := module.Entry{ID: "e1", DocID: "d1", SiteID: s.ID, Locale: "en", Fields: json.RawMessage(`{}`),
		Blocks: json.RawMessage(`[{"id": "b0", "type": "a-pic", "data": {"pic": {"id": "` + x.PID + `", "alt": "", "lcp": true, "dark": {"id": "` + y.PID + `"}, "focus": "c"}}}]`)}
	m.coll.put(e)
	a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
	wantUses(t, a, s.ID, []useRow{
		{x.PID, "entry", "pages.page", "d1", "e1", "en", "/blocks/0/data/pic", true, false, true},
		{y.PID, "entry", "pages.page", "d1", "e1", "en", "/blocks/0/data/pic/dark", true, false, false},
	})
	if _, err := a.reindexSite(ctx, s); err != nil {
		t.Fatal(err)
	}
	wantUses(t, a, s.ID, []useRow{
		{x.PID, "entry", "pages.page", "d1", "e1", "en", "/blocks/0/data/pic", true, false, true},
		{y.PID, "entry", "pages.page", "d1", "e1", "en", "/blocks/0/data/pic/dark", true, false, false},
	})
}
