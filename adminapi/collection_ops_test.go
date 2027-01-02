package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"openholm.com/core/events"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/auth"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

var collPerms = []module.Permission{
	{ID: "users.manage", Label: "Manage people", Group: "People"},
	{ID: "pages.create", Label: "Create pages", Group: "Pages", Defaults: []string{"editor", "author"}},
	{ID: "pages.edit", Label: "Edit pages", Group: "Pages", Defaults: []string{"editor"}},
	{ID: "pages.edit.own", Label: "Edit own pages", Group: "Pages", Defaults: []string{"author"}},
	{ID: "pages.publish", Label: "Publish pages", Group: "Pages", Defaults: []string{"editor"}},
	{ID: "pages.delete", Label: "Delete pages", Group: "Pages", Defaults: []string{"editor"}},
	{ID: "menus.edit", Label: "Edit the site menus", Group: "Site", Defaults: []string{"editor"}},
	{ID: "media.upload", Label: "Upload media", Group: "Media", Defaults: []string{"editor", "author"}},
	{ID: "media.manage", Label: "Manage media files", Group: "Media", Defaults: []string{"editor"}},
}

// fakeColl is an in-memory Collection that can be told to fail.
type fakeColl struct {
	mu        sync.Mutex
	entries   map[string]module.Entry
	n         int
	err       error // returned by every write when set
	updateErr error // returned by Update alone when set
	// updateErrFor and getErrFor are returned by Update and Get of one entry, by id.
	getErrFor    map[string]error
	updateErrFor map[string]error
	lastLocale   string
	lastSave     module.SaveInput
	lastNote     string                       // of the last Publish
	revs         map[string][]module.Revision // by entry id, newest first
	// trash holds the trashed rows by trash id; trashN orders them (each move is a minute after the last).
	trash  map[string]fakeTrashRow
	trashN int
	// restoreTaken and restoreLocales make RestoreTrash of a row refuse: an address taken (unless slugs gives the
	// entry another) or a language taken.
	restoreTaken   map[string][]module.TakenSlug
	restoreLocales map[string][]string
	lastRestoreBy  int64
	// taken refuses Create and Update of a slug in a language ("en|about-copy") as the content module does.
	taken map[string]bool
}

// fakeTrashRow is a trash row of the fake: its site, its listing and the entries as they were.
type fakeTrashRow struct {
	siteID  int64
	doc     module.TrashedDoc
	entries []module.Entry
}

// fakeTrashEpoch is when the fake's first move to the trash happens.
var fakeTrashEpoch = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// fakeSlugTaken is the content module's refusal of an address in use.
var fakeSlugTaken = module.ValidationError{Errors: []module.FieldError{{Pointer: "/slug", Message: "address taken"}}}

func newFakeColl() *fakeColl {
	return &fakeColl{entries: map[string]module.Entry{}, revs: map[string][]module.Revision{}, trash: map[string]fakeTrashRow{},
		restoreTaken: map[string][]module.TakenSlug{}, restoreLocales: map[string][]string{}}
}

// toTrash moves entries out of the fake into one trash row (the caller holds mu).
func (f *fakeColl) toTrash(trashID string, entries []module.Entry, by int64) {
	at := fakeTrashEpoch.Add(time.Duration(f.trashN) * time.Minute)
	f.trashN++
	row := fakeTrashRow{siteID: entries[0].SiteID, doc: module.TrashedDoc{TrashID: trashID, DocID: entries[0].DocID, TrashedAt: at, TrashedBy: by}}
	for _, e := range entries {
		before := "draft"
		if e.Status == "published" {
			before = "published"
			if e.Changed {
				before = "changed"
			}
		}
		row.doc.Entries = append(row.doc.Entries, module.TrashedEntry{ID: e.ID, Locale: e.Locale, Slug: e.Slug, Title: titleOf(e.Fields, "title"), Before: before})
		row.entries = append(row.entries, e)
		delete(f.entries, e.ID)
	}
	f.trash[trashID] = row
}

func (f *fakeColl) put(e module.Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.Version == "" {
		e.Version = "v1"
	}
	f.entries[e.ID] = e
}

func (f *fakeColl) List(_ context.Context, siteID int64, locale string) ([]module.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastLocale = locale
	out := []module.Entry{}
	for _, e := range f.entries {
		if e.SiteID == siteID {
			e.Fields, e.Blocks = nil, nil
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeColl) Get(ctx context.Context, siteID int64, id string) (module.Entry, error) {
	if err := ctx.Err(); err != nil {
		return module.Entry{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.getErrFor[id]; err != nil {
		return module.Entry{}, err
	}
	e, ok := f.entries[id]
	if !ok || e.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	return e, nil
}

func (f *fakeColl) save(e module.Entry, in module.SaveInput) module.Entry {
	f.n++
	e.SiteID, e.Locale, e.Slug, e.Fields, e.Blocks = in.SiteID, in.Locale, in.Slug, in.Fields, in.Blocks
	by := in.By
	e.UpdatedBy = &by
	e.Changed = e.Live != nil // a write to a live entry changes the draft only
	e.Version = "v" + strconv.Itoa(f.n+1)
	return e
}

func (f *fakeColl) Create(_ context.Context, in module.SaveInput) (module.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastSave, f.lastLocale = in, in.Locale
	if f.err != nil {
		return module.Entry{}, f.err
	}
	if f.taken[in.Locale+"|"+in.Slug] {
		return module.Entry{}, fakeSlugTaken
	}
	by := in.By
	id := "new-" + strconv.Itoa(f.n)
	e := f.save(module.Entry{ID: id, DocID: "doc-" + id, Status: "draft", CreatedBy: &by, CreatedAt: time.Unix(0, 0).UTC()}, in)
	f.entries[e.ID] = e
	return e, nil
}

func (f *fakeColl) Update(_ context.Context, id string, in module.SaveInput) (module.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastSave = in
	if f.err != nil {
		return module.Entry{}, f.err
	}
	if f.updateErr != nil {
		return module.Entry{}, f.updateErr
	}
	if err := f.updateErrFor[id]; err != nil {
		return module.Entry{}, err
	}
	if f.taken[in.Locale+"|"+in.Slug] {
		return module.Entry{}, fakeSlugTaken
	}
	e, ok := f.entries[id]
	if !ok || e.SiteID != in.SiteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	if e.Version != in.Version {
		return module.Entry{}, module.ConflictError{UpdatedBy: e.UpdatedBy, UpdatedAt: e.UpdatedAt}
	}
	e = f.save(e, in)
	f.entries[id] = e
	return e, nil
}

// setStatus publishes or unpublishes: the live copy appears or goes, the draft stays.
func (f *fakeColl) setStatus(siteID int64, id, status, version, note string) (module.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return module.Entry{}, f.err
	}
	e, ok := f.entries[id]
	if !ok || e.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	if e.Version != version {
		return module.Entry{}, module.ConflictError{UpdatedBy: e.UpdatedBy, UpdatedAt: e.UpdatedAt}
	}
	e.Status = status
	e.Changed = false
	if status == "published" {
		f.lastNote = note
		e.Live = &module.LiveCopy{Slug: e.Slug, Fields: e.Fields, Blocks: e.Blocks}
		e.PublishedVersion++
	} else {
		e.Live, e.PublishedVersion = nil, 0
	}
	f.n++
	e.Version = "v" + strconv.Itoa(f.n+1)
	f.entries[id] = e
	return e, nil
}

func (f *fakeColl) Publish(_ context.Context, siteID int64, id, version, note string, _ int64) (module.Entry, error) {
	return f.setStatus(siteID, id, "published", version, note)
}

func (f *fakeColl) Unpublish(_ context.Context, siteID int64, id, version string, _ int64) (module.Entry, error) {
	return f.setStatus(siteID, id, "draft", version, "")
}

// rewrite replaces the draft as Discard and Restore do and keeps the old one as a checkpoint.
func (f *fakeColl) rewrite(siteID int64, id, version string, to func(e module.Entry) (module.Entry, error)) (module.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return module.Entry{}, f.err
	}
	e, ok := f.entries[id]
	if !ok || e.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	if e.Version != version {
		return module.Entry{}, module.ConflictError{UpdatedBy: e.UpdatedBy, UpdatedAt: e.UpdatedAt}
	}
	n, err := to(e)
	if err != nil {
		return module.Entry{}, err
	}
	f.revs[id] = append([]module.Revision{{ID: int64(100 + len(f.revs[id])), Kind: "checkpoint", Slug: e.Slug, Fields: e.Fields, Blocks: e.Blocks}}, f.revs[id]...)
	f.n++
	n.Version = "v" + strconv.Itoa(f.n+1)
	f.entries[id] = n
	return n, nil
}

func (f *fakeColl) Discard(_ context.Context, siteID int64, id, version string, _ int64) (module.Entry, error) {
	return f.rewrite(siteID, id, version, func(e module.Entry) (module.Entry, error) {
		if e.Live == nil {
			return e, module.ErrNotPublished
		}
		e.Slug, e.Fields, e.Blocks, e.Changed = e.Live.Slug, e.Live.Fields, e.Live.Blocks, false
		return e, nil
	})
}

func (f *fakeColl) Restore(_ context.Context, siteID int64, id string, rev int64, version string, _ int64) (module.Entry, error) {
	return f.rewrite(siteID, id, version, func(e module.Entry) (module.Entry, error) {
		for _, r := range f.revs[id] {
			if r.ID == rev {
				e.Slug, e.Fields, e.Blocks, e.Changed = r.Slug, r.Fields, r.Blocks, e.Live != nil
				return e, nil
			}
		}
		return e, module.ErrEntryNotFound
	})
}

func (f *fakeColl) RestoreBlock(_ context.Context, siteID int64, id string, rev int64, blockID string, blockIndex int, version string, _ int64) (module.Entry, error) {
	return f.rewrite(siteID, id, version, func(e module.Entry) (module.Entry, error) {
		for _, r := range f.revs[id] {
			if r.ID != rev {
				continue
			}
			var revBlocks, draftBlocks []map[string]any
			_ = json.Unmarshal(r.Blocks, &revBlocks)
			_ = json.Unmarshal(e.Blocks, &draftBlocks)
			idx := -1
			if blockID != "" {
				for i, b := range revBlocks {
					if b["id"] == blockID {
						idx = i
						break
					}
				}
			} else if blockIndex >= 0 && blockIndex < len(revBlocks) {
				idx = blockIndex
			}
			if idx < 0 {
				return e, module.ErrEntryNotFound
			}
			target := revBlocks[idx]
			replaced := false
			for i, b := range draftBlocks {
				if target["id"] != nil && b["id"] == target["id"] {
					draftBlocks[i] = target
					replaced = true
					break
				}
			}
			if !replaced {
				draftBlocks = append([]map[string]any{target}, draftBlocks...)
			}
			e.Blocks, _ = json.Marshal(draftBlocks)
			e.Changed = e.Live != nil
			return e, nil
		}
		return e, module.ErrEntryNotFound
	})
}

func (f *fakeColl) History(_ context.Context, siteID int64, id string) ([]module.Revision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e, ok := f.entries[id]; !ok || e.SiteID != siteID {
		return nil, module.ErrEntryNotFound
	}
	out := []module.Revision{}
	for _, r := range f.revs[id] {
		r.Fields, r.Blocks = nil, nil
		out = append(out, r)
	}
	return out, nil
}

func (f *fakeColl) Revision(_ context.Context, siteID int64, id string, rev int64) (module.Revision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e, ok := f.entries[id]; !ok || e.SiteID != siteID {
		return module.Revision{}, module.ErrEntryNotFound
	}
	for _, r := range f.revs[id] {
		if r.ID == rev {
			return r, nil
		}
	}
	return module.Revision{}, module.ErrEntryNotFound
}

func (f *fakeColl) Delete(_ context.Context, siteID int64, id, version string, by int64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	e, ok := f.entries[id]
	if !ok || e.SiteID != siteID {
		return "", module.ErrEntryNotFound
	}
	if e.Version != version {
		return "", module.ConflictError{UpdatedBy: e.UpdatedBy, UpdatedAt: e.UpdatedAt}
	}
	f.toTrash("trash-"+id, []module.Entry{e}, by)
	return "trash-" + id, nil
}

// DeleteDocument deletes every entry sharing id's DocID, id at version.
func (f *fakeColl) DeleteDocument(ctx context.Context, siteID int64, id, version string, by int64) (string, []module.Entry, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", nil, f.err
	}
	e, ok := f.entries[id]
	if !ok || e.SiteID != siteID {
		return "", nil, module.ErrEntryNotFound
	}
	if e.Version != version {
		return "", nil, module.ConflictError{UpdatedBy: e.UpdatedBy, UpdatedAt: e.UpdatedAt}
	}
	var gone []module.Entry
	for _, o := range f.entries {
		if o.SiteID == siteID && o.DocID == e.DocID {
			gone = append(gone, o)
		}
	}
	sort.Slice(gone, func(i, j int) bool { return gone[i].Locale < gone[j].Locale })
	f.toTrash("trash-"+e.DocID, gone, by)
	return "trash-" + e.DocID, gone, nil
}

// Trash lists the site's rows, the one trashed last first.
func (f *fakeColl) Trash(_ context.Context, siteID int64) ([]module.TrashedDoc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	out := []module.TrashedDoc{}
	for _, r := range f.trash {
		if r.siteID == siteID {
			out = append(out, r.doc)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TrashedAt.After(out[j].TrashedAt) })
	return out, nil
}

// RestoreTrash brings a row back as drafts, or refuses it whole with what restoreTaken and restoreLocales say.
func (f *fakeColl) RestoreTrash(_ context.Context, siteID int64, trashID string, slugs map[string]string, by int64) ([]module.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.trash[trashID]
	if !ok || r.siteID != siteID {
		return nil, module.ErrEntryNotFound
	}
	var taken []module.TakenSlug
	for _, t := range f.restoreTaken[trashID] {
		if slugs[t.EntryID] == "" || slugs[t.EntryID] == t.Slug {
			taken = append(taken, t)
		}
	}
	if len(taken) > 0 || len(f.restoreLocales[trashID]) > 0 {
		return nil, &module.RestoreConflictError{Taken: taken, LocalesTaken: f.restoreLocales[trashID]}
	}
	f.lastRestoreBy = by
	out := make([]module.Entry, len(r.entries))
	for i, e := range r.entries {
		if s := slugs[e.ID]; s != "" {
			e.Slug = s
		}
		e.Status, e.Live, e.Changed, e.PublishedVersion = "draft", nil, false, 0
		f.n++
		e.Version = "v" + strconv.Itoa(f.n+1)
		f.entries[e.ID] = e
		out[i] = e
	}
	delete(f.trash, trashID)
	return out, nil
}

func (f *fakeColl) PurgeTrash(ctx context.Context, siteID int64, trashID string) ([]module.Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.trash[trashID]
	if !ok || r.siteID != siteID {
		return nil, module.ErrEntryNotFound
	}
	delete(f.trash, trashID)
	return r.entries, nil
}

func (f *fakeColl) PurgeTrashBefore(_ context.Context, cutoff time.Time) ([]module.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []module.Entry
	for id, r := range f.trash {
		if r.doc.TrashedAt.Before(cutoff) {
			out = append(out, r.entries...)
			delete(f.trash, id)
		}
	}
	return out, nil
}

func (f *fakeColl) Translate(_ context.Context, siteID int64, id, locale, mode string, by int64) (module.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastLocale = locale
	if f.err != nil {
		return module.Entry{}, f.err
	}
	src, ok := f.entries[id]
	if !ok || src.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	f.n++
	e := module.Entry{
		ID: "tr-" + strconv.Itoa(f.n), DocID: src.DocID, SiteID: siteID, Locale: locale, Slug: src.Slug, Status: "draft",
		Fields: src.Fields, Blocks: src.Blocks, CreatedBy: &by, UpdatedBy: &by, SourceLocale: src.Locale,
		SourceVersion: src.PublishedVersion, Version: "v" + strconv.Itoa(f.n+1),
	}
	if mode == "empty" {
		e.Fields, e.Blocks = json.RawMessage(`{}`), json.RawMessage(`[]`)
	}
	f.entries[e.ID] = e
	return e, nil
}

func (f *fakeColl) MarkUpToDate(_ context.Context, siteID int64, id, version string, sourceVersion int, _ int64) (module.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return module.Entry{}, f.err
	}
	e, ok := f.entries[id]
	if !ok || e.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	if e.Version != version {
		return module.Entry{}, module.ConflictError{UpdatedBy: e.UpdatedBy, UpdatedAt: e.UpdatedAt}
	}
	if sourceVersion != 5 { // the source's live version in these tests
		return module.Entry{}, module.ErrSourceChanged
	}
	e.Outdated, e.SourceVersion = false, 5
	f.n++
	e.Version = "v" + strconv.Itoa(f.n+1)
	f.entries[id] = e
	return e, nil
}

// collEnv is an env with a "pages.page" collection and one person per role.
type collEnv struct {
	*env
	fc      *fakeColl
	s1, s2  site.Site
	users   map[string]auth.User
	cookies map[string]*http.Cookie
	// pages answers Deps.Pages: doc → locale → [url, title].
	pages map[string]map[string][2]string
	// events records what the operations announced.
	events *eventLog
}

func newCollEnv(t *testing.T) *collEnv {
	t.Helper()
	return newCollEnvWith(t, nil)
}

// newCollEnvWith is newCollEnv with a hook to change the type's declaration.
func newCollEnvWith(t *testing.T, tweak func(*module.CollectionDef)) *collEnv {
	t.Helper()
	return newCollEnvPerms(t, collPerms, tweak)
}

// newCollEnvPerms is newCollEnvWith with its own registered permissions.
func newCollEnvPerms(t *testing.T, perms []module.Permission, tweak func(*module.CollectionDef)) *collEnv {
	t.Helper()
	return newCollEnvExtra(t, perms, tweak)
}

// newCollEnvExtra is newCollEnvPerms with more types registered after "pages.page".
func newCollEnvExtra(t *testing.T, perms []module.Permission, tweak func(*module.CollectionDef), extra ...module.CollectionDef) *collEnv {
	t.Helper()
	return newCollEnvFull(t, perms, tweak, nil, extra...)
}

// newCollEnvFull is newCollEnvExtra with a hook to set more Deps over the database (nil: none).
func newCollEnvFull(t *testing.T, perms []module.Permission, tweak func(*module.CollectionDef), more func(*bun.DB, *Deps),
	extra ...module.CollectionDef) *collEnv {
	t.Helper()
	fc := newFakeColl()
	def := module.CollectionDef{
		Type: "pages.page", Label: "Pages", Section: "content", Order: 10,
		TitleField: "title", FixedSlugs: []string{"home"},
		Fields: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}}}`),
		// "pricing" stands for a block of the site's theme ("default" on the test sites).
		Blocks: func(theme string) map[string]module.BlockSchema {
			bs := map[string]module.BlockSchema{"hero": {Label: "Hero", Schema: json.RawMessage(`{"type":"object"}`)}}
			if theme == "default" {
				bs["pricing"] = module.BlockSchema{Label: "Pricing", Schema: json.RawMessage(`{"type":"object"}`)}
			}
			return bs
		},
		Perms:   module.CollectionPerms{Create: "pages.create", Edit: "pages.edit", EditOwn: "pages.edit.own", Publish: "pages.publish", Delete: "pages.delete"},
		Impl:    fc,
		Preview: func(http.ResponseWriter, *http.Request, module.Entry) {},
	}
	if tweak != nil {
		tweak(&def)
	}
	pages := map[string]map[string][2]string{}
	log := &eventLog{}
	e := newEnvDB(t, "admin.example", perms, func(b *bun.DB, d *Deps) {
		d.Events = log.bus()
		d.Collections = func() []module.CollectionDef { return append([]module.CollectionDef{def}, extra...) }
		d.MenuSlots = func(themeID string) []theme.MenuSlot {
			if themeID != "default" {
				return nil
			}
			return []theme.MenuSlot{{Slot: "header", Label: "Header"}, {Slot: "footer", Label: "Footer"}}
		}
		d.Starters = func(themeID string) []theme.Starter {
			if themeID != "default" {
				return nil
			}
			return []theme.Starter{
				{ID: "landing", Label: "Landing page", Type: "pages.page", Blocks: json.RawMessage(`[{"type":"hero","data":{"title":"T"}}]`)},
				{ID: "post", Label: "Post", Type: "posts.post", Blocks: json.RawMessage(`[]`)},
			}
		}
		d.Pages = func(_ context.Context, _ int64, _, doc, locale string) (string, string, bool) {
			v, ok := pages[doc][locale]
			return v[0], v[1], ok
		}
		if more != nil {
			more(b, d)
		}
	})
	c := &collEnv{env: e, fc: fc, users: map[string]auth.User{}, cookies: map[string]*http.Cookie{}, pages: pages, events: log}
	c.s1, c.s2 = e.site("one.localhost"), e.site("two.localhost")
	roleWith := func(name string, perms ...string) {
		if _, err := e.auth.CreateRole(context.Background(), name, perms); err != nil {
			t.Fatal(err)
		}
	}
	roleWith("Deleter", "pages.edit", "pages.delete") // no pages.publish
	roleWith("Clerk", "users.manage")                 // a role with no content permission
	for _, p := range []struct {
		name, role string
		owner      bool
		site       *site.Site
	}{
		{"owner", "", true, nil}, {"author", "Author", false, &c.s1}, {"editor", "Editor", false, &c.s1},
		{"deleter", "Deleter", false, &c.s1}, {"clerk", "Clerk", false, &c.s1}, {"nobody", "", false, nil},
		{"other", "Editor", false, &c.s2}, // editor on the other site only
	} {
		u := e.user(p.name+"@site.test", p.owner)
		c.users[p.name] = u
		if p.site != nil {
			id := e.roleIDByName(p.role)
			if err := e.auth.SetSiteRole(context.Background(), u.ID, p.site.ID, &id); err != nil {
				t.Fatal(err)
			}
		}
		c.cookies[p.name] = e.signIn(p.name+"@site.test", goodPw)
	}
	return c
}

func (e *env) roleIDByName(name string) int64 {
	e.t.Helper()
	roles, err := e.auth.ListRoles(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, r := range roles {
		if r.Name == name {
			return r.ID
		}
	}
	e.t.Fatalf("no role named %q", name)
	return 0
}

// seed resets the fake with one entry of each state on site 1: created by the author or
// by the editor, draft or published.
func (c *collEnv) seed() {
	c.fc.entries, c.fc.revs, c.fc.trash = map[string]module.Entry{}, map[string][]module.Revision{}, map[string]fakeTrashRow{}
	a, ed := c.users["author"].ID, c.users["editor"].ID
	for _, e := range []struct {
		id, status string
		by         int64
	}{
		{"draft-own", "draft", a}, {"pub-own", "published", a}, {"draft-other", "draft", ed}, {"pub-other", "published", ed},
	} {
		by := e.by
		c.put(module.Entry{ID: e.id, SiteID: c.s1.ID, Locale: "en", Slug: e.id, Status: e.status, CreatedBy: &by,
			Fields: json.RawMessage(`{"title":"T ` + e.id + `"}`), Blocks: json.RawMessage(`[]`)})
	}
	c.put(module.Entry{ID: "home", SiteID: c.s1.ID, Locale: "en", Slug: "home", Status: "published", Fields: json.RawMessage(`{"title":"Home"}`)})
}

// put stores e with the live copy and the history its status implies: every entry has a
// checkpoint (id 2); a published one is live with a version (id 1).
func (c *collEnv) put(e module.Entry) {
	author := c.users["author"].ID
	revs := []module.Revision{{ID: 2, Kind: "checkpoint", Slug: e.Slug, Fields: json.RawMessage(`{"title":"Old"}`), Blocks: json.RawMessage(`[]`), CreatedBy: &author}}
	if e.Status == "published" {
		e.Live = &module.LiveCopy{Slug: e.Slug, Fields: e.Fields, Blocks: json.RawMessage(`[]`)}
		e.PublishedVersion = 1
		revs = append(revs, module.Revision{ID: 1, Kind: "version", N: 1, Slug: e.Slug, Fields: e.Fields, Blocks: json.RawMessage(`[]`), Note: "first"})
	}
	c.fc.put(e)
	c.fc.revs[e.ID] = revs
}

func (c *collEnv) path(rest string) string {
	return fmt.Sprintf("/sites/%d/collections/pages.page/entries%s", c.s1.ID, rest)
}

func putBody(slug, version string) map[string]any {
	return map[string]any{"slug": slug, "fields": map[string]any{"title": "New"}, "blocks": []any{}, "version": version}
}

func TestCollectionAccessMatrix(t *testing.T) {
	c := newCollEnv(t)
	type call struct {
		method, rest string
		body         any
	}
	upd := func(id string) call { return call{"PUT", "/" + id, putBody(id, "v1")} }
	pub := func(id string) call { return call{"POST", "/" + id + "/publish", map[string]any{"version": "v1"}} }
	unpub := func(id string) call { return call{"POST", "/" + id + "/unpublish", map[string]any{"version": "v1"}} }
	del := func(id string) call { return call{"DELETE", "/" + id + "?version=v1", nil} }
	discard := func(id string) call { return call{"POST", "/" + id + "/discard", map[string]any{"version": "v1"}} }
	restore := func(id string) call {
		return call{"POST", "/" + id + "/restore", map[string]any{"revision": 2, "version": "v1"}}
	}
	history := func(id string) call { return call{"GET", "/" + id + "/history", nil} }
	revision := func(id string) call { return call{"GET", "/" + id + "/revisions/2", nil} }
	get := func(id string) call { return call{"GET", "/" + id, nil} }
	list := call{"GET", "", nil}
	create := call{"POST", "", map[string]any{"slug": "fresh", "fields": map[string]any{"title": "F"}, "blocks": []any{}}}
	translate := func(id string) call {
		return call{"POST", "/" + id + "/translations", map[string]any{"locale": "uk", "mode": "copy"}}
	}
	upToDate := func(id string) call {
		return call{"POST", "/" + id + "/up-to-date", map[string]any{"version": "v1", "sourceVersion": 5}}
	}

	for _, tc := range []struct {
		who  string
		name string
		call call
		want int
	}{
		{"author", "lists", list, 200},
		{"author", "gets another's entry", get("pub-other"), 200},
		{"author", "creates", create, 201},
		{"author", "edits own draft", upd("draft-own"), 200},
		{"author", "edits other's draft", upd("draft-other"), 403},
		{"author", "edits own published", upd("pub-own"), 200},
		{"author", "edits other's published", upd("pub-other"), 403},
		{"author", "publishes", pub("draft-own"), 403},
		{"author", "unpublishes", unpub("pub-own"), 403},
		{"author", "deletes own draft", del("draft-own"), 403},
		{"editor", "lists", list, 200},
		{"editor", "creates", create, 201},
		{"editor", "edits other's draft", upd("draft-own"), 200},
		{"editor", "edits published", upd("pub-other"), 200},
		{"editor", "publishes", pub("draft-other"), 200},
		{"editor", "unpublishes", unpub("pub-other"), 200},
		{"editor", "deletes draft", del("draft-other"), 200},
		{"editor", "deletes published", del("pub-other"), 200},
		{"deleter", "edits draft", upd("draft-other"), 200},
		{"deleter", "edits published without publish", upd("pub-other"), 200},
		{"deleter", "deletes draft", del("draft-other"), 200},
		{"deleter", "deletes published without publish", del("pub-other"), 403},
		{"deleter", "publishes", pub("draft-other"), 403},
		{"deleter", "creates", create, 403},
		{"author", "reads history", history("pub-other"), 200},
		{"author", "reads a revision", revision("pub-other"), 200},
		{"author", "discards own", discard("pub-own"), 200},
		{"author", "discards other's", discard("pub-other"), 403},
		{"author", "restores own", restore("draft-own"), 200},
		{"author", "restores other's", restore("draft-other"), 403},
		{"editor", "discards", discard("pub-own"), 200},
		{"editor", "restores", restore("pub-other"), 200},
		{"deleter", "discards a live one without publish", discard("pub-other"), 200},
		{"owner", "reads history", history("pub-own"), 200},
		{"clerk", "reads history", history("pub-own"), 403},
		{"clerk", "reads a revision", revision("pub-own"), 403},
		{"clerk", "discards", discard("pub-own"), 403},
		{"clerk", "restores", restore("pub-own"), 403},
		{"nobody", "reads history", history("pub-own"), 403},
		{"other", "reads history on a site with no role", history("pub-own"), 403},
		{"editor", "history of a missing entry", history("nope"), 404},
		{"editor", "revision of a missing entry", revision("nope"), 404},
		{"editor", "discards a missing entry", discard("nope"), 404},
		{"clerk", "lists", list, 403},
		{"clerk", "gets", get("draft-own"), 403},
		{"clerk", "creates", create, 403},
		{"nobody", "lists", list, 403},
		{"other", "lists a site with no role", list, 403},
		{"owner", "edits published", upd("pub-other"), 200},
		{"owner", "creates", create, 201},
		{"owner", "publishes", pub("draft-own"), 200},
		{"owner", "deletes published", del("pub-own"), 200},
		{"editor", "gets a missing entry", get("nope"), 404},
		{"editor", "updates a missing entry", upd("nope"), 404},
		{"editor", "deletes a missing entry", del("nope"), 404},
		{"author", "translates another's entry", translate("pub-other"), 201},
		{"editor", "translates", translate("draft-own"), 201},
		{"deleter", "translates without create", translate("draft-other"), 403},
		{"clerk", "translates", translate("draft-own"), 403},
		{"editor", "translates a missing entry", translate("nope"), 404},
		{"author", "marks own up to date", upToDate("draft-own"), 200},
		{"author", "marks other's up to date", upToDate("draft-other"), 403},
		{"editor", "marks up to date", upToDate("pub-other"), 200},
		{"clerk", "marks up to date", upToDate("pub-own"), 403},
		{"editor", "marks a missing entry", upToDate("nope"), 404},
	} {
		c.seed()
		cookie := c.cookies[tc.who]
		rec := c.do(tc.call.method, c.path(tc.call.rest), tc.call.body, withCookie(cookie))
		if rec.Code != tc.want {
			t.Errorf("%s %s: %s %s = %d, want %d (%s)", tc.who, tc.name, tc.call.method, tc.call.rest, rec.Code, tc.want, rec.Body)
		}
	}

	// Anonymous and unknown site.
	if rec := c.do("GET", c.path(""), nil); rec.Code != 401 {
		t.Errorf("anonymous = %d", rec.Code)
	}
	if rec := c.do("GET", "/sites/99/collections/pages.page/entries", nil, withCookie(c.cookies["owner"])); rec.Code != 404 {
		t.Errorf("unknown site = %d", rec.Code)
	}
}

func TestCollectionWritesRecordTheCaller(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	rec := c.do("PUT", c.path("/draft-own"), putBody("renamed", "v1"), withCookie(c.cookies["author"]))
	if rec.Code != 200 {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	if got := c.fc.lastSave; got.By != c.users["author"].ID || got.SiteID != c.s1.ID || got.Locale != "en" || got.Slug != "renamed" || got.Version != "v1" {
		t.Errorf("SaveInput = %+v", got)
	}
}

func TestCollectionUnknownType(t *testing.T) {
	c := newCollEnv(t)
	for _, m := range []struct {
		method, rest string
		body         any
	}{
		{"GET", "/entries", nil}, {"GET", "/entries/x", nil}, {"POST", "/entries", map[string]any{"slug": "s"}},
		{"PUT", "/entries/x", putBody("s", "v1")}, {"POST", "/entries/x/publish", map[string]any{"version": "v1"}},
		{"GET", "/entries/x/history", nil}, {"GET", "/entries/x/revisions/1", nil},
		{"POST", "/entries/x/discard", map[string]any{"version": "v1"}},
		{"POST", "/entries/x/restore", map[string]any{"revision": 1, "version": "v1"}},
		{"POST", "/entries/x/unpublish", map[string]any{"version": "v1"}}, {"DELETE", "/entries/x?version=v1", nil},
	} {
		path := fmt.Sprintf("/sites/%d/collections/nope.such%s", c.s1.ID, m.rest)
		wantProblem(t, c.do(m.method, path, m.body, withCookie(c.cookies["owner"])), 404, "not_found")
	}
}

func TestCollectionConflict(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	// A stale version from the collection itself.
	wantProblem(t, c.do("PUT", c.path("/draft-own"), putBody("x", "stale"), ed), 409, "conflict")
	wantProblem(t, c.do("POST", c.path("/draft-own/publish"), map[string]any{"version": "stale"}, ed), 409, "conflict")
	wantProblem(t, c.do("DELETE", c.path("/draft-own?version=stale"), nil, ed), 409, "conflict")
	// And a forced one.
	c.fc.err = module.ErrConflict
	wantProblem(t, c.do("PUT", c.path("/draft-own"), putBody("x", "v1"), ed), 409, "conflict")
	wantProblem(t, c.do("POST", c.path(""), map[string]any{"slug": "x"}, ed), 409, "conflict")
}

func TestCollectionValidation(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	for name, err := range map[string]error{
		"value":   module.ValidationError{Errors: []module.FieldError{{Pointer: "/fields/title", Message: "required"}, {Pointer: "/blocks/2/data/title", Message: "too long"}}},
		"pointer": &module.ValidationError{Errors: []module.FieldError{{Pointer: "/fields/title", Message: "required"}, {Pointer: "/blocks/2/data/title", Message: "too long"}}},
	} {
		c.fc.err = err
		for _, call := range []struct {
			method, rest string
			body         any
		}{
			{"PUT", "/draft-own", putBody("x", "v1")},
			{"POST", "", map[string]any{"slug": "x", "fields": map[string]any{}}},
		} {
			p := wantProblem(t, c.do(call.method, c.path(call.rest), call.body, ed), 422, "invalid_entry")
			wantLocation(t, p, "/fields/title")
			wantLocation(t, p, "/blocks/2/data/title")
			if len(p.Errors) != 2 {
				t.Errorf("%s %s: errors = %+v", name, call.method, p.Errors)
			}
		}
	}
	// A request-shape violation stays 400 (missing slug).
	c.fc.err = nil
	wantProblem(t, c.do("PUT", c.path("/draft-own"), map[string]any{"version": "v1"}, ed), 400, "validation")
}

func TestFixedSlug(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	p := wantProblem(t, c.do("PUT", c.path("/home"), putBody("start", "v1"), ed), 422, "fixed_slug")
	wantLocation(t, p, "/slug")
	if rec := c.do("PUT", c.path("/home"), putBody("home", "v1"), ed); rec.Code != 200 {
		t.Errorf("save keeping the slug = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, c.do("DELETE", c.path("/home?version=v2"), nil, ed), 409, "fixed")
	if _, ok := c.fc.entries["home"]; !ok {
		t.Error("the fixed entry was deleted")
	}
}

func TestCollectionOpaqueJSON(t *testing.T) {
	c := newCollEnv(t)
	ed := withCookie(c.cookies["editor"])
	body := `{"slug":"opaque","fields":{"a":[1,{"b":null}],"title":"Hi"},"blocks":[{"type":"hero","data":{"x":1},"anchor":"top"},{"type":"gone","data":[1,2]}]}`
	rec := c.do("POST", c.path(""), body, ed)
	if rec.Code != 201 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if got := string(c.fc.lastSave.Fields); got != `{"a":[1,{"b":null}],"title":"Hi"}` {
		t.Errorf("fields = %s", got)
	}
	if got := string(c.fc.lastSave.Blocks); got != `[{"type":"hero","data":{"x":1},"anchor":"top"},{"type":"gone","data":[1,2]}]` {
		t.Errorf("blocks = %s", got)
	}
	var out struct {
		Fields, Blocks json.RawMessage
		Title          string
	}
	decode(t, rec, &out)
	if string(out.Fields) != `{"a":[1,{"b":null}],"title":"Hi"}` || out.Title != "Hi" {
		t.Errorf("answer = %s", rec.Body)
	}
	// Both are optional in the request; the collection decides what is valid.
	if rec := c.do("POST", c.path(""), `{"slug":"bare"}`, ed); rec.Code != 201 {
		t.Errorf("create without fields = %d %s", rec.Code, rec.Body)
	}
	if c.fc.lastSave.Fields != nil || c.fc.lastSave.Blocks != nil {
		t.Errorf("absent fields/blocks arrived as %q / %q", c.fc.lastSave.Fields, c.fc.lastSave.Blocks)
	}
}

func TestCreatePrefill(t *testing.T) {
	var gotSite, gotUser int64
	c := newCollEnvWith(t, func(d *module.CollectionDef) {
		d.Prefill = func(_ context.Context, siteID, userID int64) map[string]any {
			gotSite, gotUser = siteID, userID
			return map[string]any{"author": "doc-1", "title": "x"}
		}
	})
	ed := withCookie(c.cookies["editor"])
	if rec := c.do("POST", c.path(""), `{"slug":"p","fields":{"title":"T"}}`, ed); rec.Code != 201 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(c.fc.lastSave.Fields, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["title"] != "T" || got["author"] != "doc-1" {
		t.Errorf("fields = %s, want title T (posted wins) and author doc-1", c.fc.lastSave.Fields)
	}
	if gotUser != c.users["editor"].ID || gotSite != c.s1.ID {
		t.Errorf("Prefill got site %d user %d, want %d and %d", gotSite, gotUser, c.s1.ID, c.users["editor"].ID)
	}
	// No fields posted: the prefill is the whole object.
	rec := c.do("POST", c.path(""), `{"slug":"q"}`, ed)
	if rec.Code != 201 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if got := string(c.fc.lastSave.Fields); got != `{"author":"doc-1","title":"x"}` {
		t.Errorf("fields without a post = %s", got)
	}
	// An update never prefills.
	gotUser = 0
	var made struct{ ID, Version string }
	decode(t, rec, &made)
	if rec := c.do("PUT", c.path("/"+made.ID), `{"slug":"q","version":"`+made.Version+`","fields":{"title":"U"}}`, ed); rec.Code != 200 {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	if gotUser != 0 || string(c.fc.lastSave.Fields) != `{"title":"U"}` {
		t.Errorf("update prefilled: user %d fields %s", gotUser, c.fc.lastSave.Fields)
	}
}

func TestCollectionListAndLocale(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	rec := c.do("GET", c.path(""), nil, ed)
	if rec.Code != 200 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	if c.fc.lastLocale != "en" {
		t.Errorf("locale = %q, want the site default", c.fc.lastLocale)
	}
	var rows []map[string]any
	decode(t, rec, &rows)
	if len(rows) != 5 {
		t.Fatalf("rows = %d", len(rows))
	}
	for _, r := range rows {
		if _, has := r["fields"]; has {
			t.Errorf("list row carries fields: %v", r)
		}
		if r["id"] == "draft-own" && (r["title"] != "" || r["version"] != "v1" || r["status"] != "draft") {
			// The fake drops Fields in List, so there is no title to fill.
			t.Errorf("row = %v", r)
		}
	}
	c.do("GET", c.path("?locale=de"), nil, ed)
	if c.fc.lastLocale != "de" {
		t.Errorf("locale = %q, want de", c.fc.lastLocale)
	}
	c.do("POST", c.path("?locale=de"), `{"slug":"x"}`, ed)
	if c.fc.lastSave.Locale != "de" {
		t.Errorf("create locale = %q, want de", c.fc.lastSave.Locale)
	}

	// Get fills the title from the title field.
	var one struct {
		ID, Title, Version string
		Fields             json.RawMessage
	}
	decode(t, c.do("GET", c.path("/draft-own"), nil, ed), &one)
	if one.Title != "T draft-own" || one.Version != "v1" || string(one.Fields) != `{"title":"T draft-own"}` {
		t.Errorf("entry = %+v", one)
	}
}

func TestCollectionPublishAndUnpublishStatus(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	var e struct{ Status, Version string }
	decode(t, c.do("POST", c.path("/draft-own/publish"), map[string]any{"version": "v1"}, ed), &e)
	if e.Status != "published" {
		t.Errorf("after publish: %+v", e)
	}
	decode(t, c.do("POST", c.path("/draft-own/unpublish"), map[string]any{"version": e.Version}, ed), &e)
	if e.Status != "draft" {
		t.Errorf("after unpublish: %+v", e)
	}
}

func TestSpecFieldsAndBlocksAreOpen(t *testing.T) {
	raw, err := Spec(Deps{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]map[string]any `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	op, ok := doc.Paths["/sites/{site}/collections/{type}/entries/{id}"]["put"]
	if !ok {
		t.Fatal("spec lacks the entry update")
	}
	var req struct {
		RequestBody struct {
			Content map[string]struct {
				Schema struct {
					Ref string `json:"$ref"`
				}
			}
		}
	}
	if err := json.Unmarshal(op, &req); err != nil {
		t.Fatal(err)
	}
	ref := req.RequestBody.Content["application/json"].Schema.Ref
	name := ref[len("#/components/schemas/"):]
	props := doc.Components.Schemas[name].Properties
	for _, f := range []string{"fields", "blocks"} {
		p, ok := props[f]
		if !ok {
			t.Fatalf("%s has no %q: %v", name, f, props)
		}
		for _, k := range []string{"type", "properties", "items", "enum", "$ref", "oneOf", "anyOf"} {
			if _, has := p[k]; has {
				t.Errorf("%s.%s schema constrains the value (%s): %v", name, f, k, p)
			}
		}
	}
}

func TestEntriesCarryPeopleNames(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	author, editor := c.users["author"], c.users["editor"]
	gone := int64(99999)
	c.fc.put(module.Entry{ID: "mixed", SiteID: c.s1.ID, Locale: "en", Slug: "mixed", Status: "draft", CreatedBy: &author.ID, UpdatedBy: &editor.ID})
	c.fc.put(module.Entry{ID: "orphan", SiteID: c.s1.ID, Locale: "en", Slug: "orphan", Status: "draft", CreatedBy: &gone})
	// An account without a name must not leak its email through the entry.
	blank, err := c.auth.CreateUser(context.Background(), "blank@site.test", "", goodPw, true)
	if err != nil {
		t.Fatal(err)
	}
	c.fc.put(module.Entry{ID: "blank", SiteID: c.s1.ID, Locale: "en", Slug: "blank", Status: "draft", CreatedBy: &blank.ID, UpdatedBy: &blank.ID})
	ed := withCookie(c.cookies["editor"])

	type names struct{ ID, CreatedByName, UpdatedByName string }
	var rows []names
	listRec := c.do("GET", c.path(""), nil, ed)
	decode(t, listRec, &rows)
	byID := map[string]names{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	want := map[string]names{
		"mixed":  {"mixed", "Name of author@site.test", "Name of editor@site.test"},
		"orphan": {"orphan", "", ""}, // unknown account and null both give ""
		"home":   {"home", "", ""},
		"blank":  {"blank", "", ""},
	}
	for id, w := range want {
		if byID[id] != w {
			t.Errorf("list %s = %+v, want %+v", id, byID[id], w)
		}
	}

	var one names
	decode(t, c.do("GET", c.path("/mixed"), nil, ed), &one)
	if one != want["mixed"] {
		t.Errorf("get = %+v", one)
	}
	blankRec := c.do("GET", c.path("/blank"), nil, ed)
	for _, body := range []string{listRec.Body.String(), blankRec.Body.String()} {
		if strings.Contains(body, "blank@site.test") {
			t.Errorf("the email of a nameless account is in the answer: %s", body)
		}
	}
}

type liveBody struct {
	Slug   string
	Fields json.RawMessage
}

type fullEntry struct {
	ID, DocID, Slug, Status, Version string
	Fields                           json.RawMessage
	Live                             *liveBody
	Changed                          bool
	PublishedVersion                 int
	LastPublishedAt                  *string
	Issues                           []struct{ Pointer, Message string }
}

func TestEditPublishedWithoutPublishPerm(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	au := withCookie(c.cookies["author"])
	rec := c.do("PUT", c.path("/pub-own"), putBody("pub-own", "v1"), au)
	if rec.Code != 200 {
		t.Fatalf("author edits own live page = %d %s", rec.Code, rec.Body)
	}
	var got fullEntry
	decode(t, rec, &got)
	if got.Status != "published" || !got.Changed || got.Live == nil ||
		string(got.Live.Fields) != `{"title":"T pub-own"}` || string(got.Fields) != `{"title":"New"}` {
		t.Errorf("answer = %s, want the draft changed and the live copy as it was", rec.Body)
	}
	// Publishing is still the publish permission's.
	wantProblem(t, c.do("POST", c.path("/pub-own/publish"), map[string]any{"version": got.Version}, au), 403, "forbidden")
}

func TestPublishNeedsPerm(t *testing.T) {
	c := newCollEnv(t)
	for _, tc := range []struct {
		who  string
		want int
	}{{"author", 403}, {"deleter", 403}, {"clerk", 403}, {"editor", 200}, {"owner", 200}} {
		c.seed()
		body := map[string]any{"version": "v1", "note": "Fixed the intro"}
		rec := c.do("POST", c.path("/draft-other/publish"), body, withCookie(c.cookies[tc.who]))
		if rec.Code != tc.want {
			t.Errorf("%s publish = %d, want %d (%s)", tc.who, rec.Code, tc.want, rec.Body)
		}
		if tc.want == 200 {
			var got fullEntry
			decode(t, rec, &got)
			if got.Status != "published" || got.Live == nil || got.PublishedVersion != 1 || c.fc.lastNote != "Fixed the intro" {
				t.Errorf("%s: answer %s, note %q", tc.who, rec.Body, c.fc.lastNote)
			}
		}
		rec = c.do("POST", c.path("/pub-other/unpublish"), map[string]any{"version": "v1"}, withCookie(c.cookies[tc.who]))
		if rec.Code != tc.want {
			t.Errorf("%s unpublish = %d, want %d", tc.who, rec.Code, tc.want)
		}
	}
	// The note is optional, and is passed as sent.
	c.seed()
	c.do("POST", c.path("/draft-own/publish"), map[string]any{"version": "v1"}, withCookie(c.cookies["editor"]))
	if c.fc.lastNote != "" {
		t.Errorf("note = %q, want none", c.fc.lastNote)
	}
}

func TestPublishRefusedWithIssues(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	c.fc.err = module.ValidationError{Errors: []module.FieldError{{Pointer: "/fields/title", Message: "required"}}}
	p := wantProblem(t, c.do("POST", c.path("/draft-own/publish"), map[string]any{"version": "v1"}, withCookie(c.cookies["editor"])), 422, "invalid_entry")
	wantLocation(t, p, "/fields/title")
}

func TestEntryCarriesLiveCopyAndIssues(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	e := c.fc.entries["pub-own"]
	e.Issues = []module.FieldError{{Pointer: "/fields/title", Message: "required"}}
	e.Changed = true
	now := time.Date(2026, 11, 16, 9, 30, 0, 0, time.UTC)
	e.LastPublishedAt = &now
	e.DocID = "doc-1"
	c.fc.put(e)
	ed := withCookie(c.cookies["editor"])

	var got fullEntry
	decode(t, c.do("GET", c.path("/pub-own"), nil, ed), &got)
	if got.DocID != "doc-1" || got.Live == nil || got.Live.Slug != "pub-own" || !got.Changed || got.PublishedVersion != 1 ||
		got.LastPublishedAt == nil || *got.LastPublishedAt != "2026-11-16T09:30:00Z" ||
		len(got.Issues) != 1 || got.Issues[0].Pointer != "/fields/title" || got.Issues[0].Message != "required" {
		t.Errorf("entry = %+v", got)
	}

	// A draft has live null and no issues as an empty list, never null.
	rec := c.do("GET", c.path("/draft-own"), nil, ed)
	var raw map[string]json.RawMessage
	decode(t, rec, &raw)
	if string(raw["live"]) != "null" || string(raw["issues"]) != "[]" || string(raw["changed"]) != "false" || string(raw["publishedVersion"]) != "0" {
		t.Errorf("draft entry = %s", rec.Body)
	}
}

func TestConflictBodyNamesWriter(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	editor := c.users["editor"].ID
	at := time.Date(2026, 11, 16, 8, 15, 30, 0, time.UTC)
	e := c.fc.entries["draft-own"]
	e.UpdatedBy, e.UpdatedAt = &editor, at
	c.fc.put(e)
	au := withCookie(c.cookies["author"])
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"update":  c.do("PUT", c.path("/draft-own"), putBody("x", "stale"), au),
		"publish": c.do("POST", c.path("/draft-own/publish"), map[string]any{"version": "stale"}, withCookie(c.cookies["editor"])),
		"discard": c.do("POST", c.path("/draft-own/discard"), map[string]any{"version": "stale"}, au),
	} {
		var body struct {
			Code, UpdatedByName, UpdatedAt string
		}
		decode(t, rec, &body)
		if rec.Code != 409 || body.Code != "conflict" || body.UpdatedByName != "Name of editor@site.test" || body.UpdatedAt != "2026-11-16T08:15:30Z" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	// A writer without a name, or none at all, leaves the name out but keeps the time.
	e.UpdatedBy = nil
	c.fc.put(e)
	var body struct{ UpdatedByName, UpdatedAt string }
	rec := c.do("PUT", c.path("/draft-own"), putBody("x", "stale"), au)
	decode(t, rec, &body)
	if rec.Code != 409 || body.UpdatedByName != "" || body.UpdatedAt != "2026-11-16T08:15:30Z" {
		t.Errorf("no writer: %d %s", rec.Code, rec.Body)
	}
}

func TestDiscardAndRestore(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])

	// Discard goes back to the live copy.
	var got fullEntry
	c.do("PUT", c.path("/pub-own"), putBody("pub-own", "v1"), ed)
	e := c.fc.entries["pub-own"]
	decode(t, c.do("POST", c.path("/pub-own/discard"), map[string]any{"version": e.Version}, ed), &got)
	if got.Changed || string(got.Fields) != `{"title":"T pub-own"}` {
		t.Errorf("discarded = %+v", got)
	}
	if len(c.fc.revs["pub-own"]) != 3 {
		t.Errorf("the discarded draft was not kept: %d revisions", len(c.fc.revs["pub-own"]))
	}

	// Discard of an entry that was never published: 422 not_published, no pointer.
	p := wantProblem(t, c.do("POST", c.path("/draft-own/discard"), map[string]any{"version": "v1"}, ed), 422, "not_published")
	if len(p.Errors) != 0 {
		t.Errorf("errors = %+v, want none", p.Errors)
	}

	// Restore takes a revision into the draft.
	decode(t, c.do("POST", c.path("/draft-own/restore"), map[string]any{"revision": 2, "version": "v1"}, ed), &got)
	if string(got.Fields) != `{"title":"Old"}` || got.Slug != "draft-own" {
		t.Errorf("restored = %+v", got)
	}
	// An unknown revision is 404; a stale version is 409.
	wantProblem(t, c.do("POST", c.path("/draft-own/restore"), map[string]any{"revision": 999, "version": got.Version}, ed), 404, "not_found")
	wantProblem(t, c.do("POST", c.path("/draft-own/restore"), map[string]any{"revision": 2, "version": "stale"}, ed), 409, "conflict")
	// The fixed address cannot be changed by restoring an older one.
	c.fc.revs["home"] = []module.Revision{{ID: 7, Kind: "version", N: 1, Slug: "start", Fields: json.RawMessage(`{}`)}}
	p = wantProblem(t, c.do("POST", c.path("/home/restore"), map[string]any{"revision": 7, "version": "v1"}, ed), 422, "fixed_slug")
	wantLocation(t, p, "/slug")
}

func TestRestoreBlock(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])

	// Seed draft-own with a current hero block and a revision holding an old hero plus an unsupported block type.
	e := c.fc.entries["draft-own"]
	e.Blocks = json.RawMessage(`[{"id":"h1","type":"hero","data":{"title":"New"}}]`)
	c.fc.entries["draft-own"] = e
	c.fc.revs["draft-own"] = append(c.fc.revs["draft-own"], module.Revision{
		ID: 50, Kind: "version", N: 1, Slug: "old-slug",
		Fields: json.RawMessage(`{"title":"Old title"}`),
		Blocks: json.RawMessage(`[{"id":"h1","type":"hero","data":{"title":"Old"}},{"id":"u1","type":"gone","data":{}}]`),
	})

	// Restoring one supported block updates that block only; slug and fields stay untouched.
	var got fullEntry
	decode(t, c.do("POST", c.path("/draft-own/restore-block"), map[string]any{"revision": 50, "blockId": "h1", "version": e.Version}, ed), &got)
	if got.Slug != "draft-own" || string(got.Fields) != `{"title":"T draft-own"}` {
		t.Errorf("slug/fields changed: %+v", got)
	}
	if !strings.Contains(string(got.Blocks), `"Old"`) {
		t.Errorf("blocks = %s, want restored Old hero", got.Blocks)
	}

	// Unsupported block type returns 422 unsupported_block at /blockId.
	p := wantProblem(t, c.do("POST", c.path("/draft-own/restore-block"), map[string]any{"revision": 50, "blockId": "u1", "version": got.Version}, ed), 422, "unsupported_block")
	wantLocation(t, p, "/blockId")

	// Missing both blockId and blockIndex returns 422 validation at /blockId.
	p = wantProblem(t, c.do("POST", c.path("/draft-own/restore-block"), map[string]any{"revision": 50, "version": got.Version}, ed), 422, "validation")
	wantLocation(t, p, "/blockId")

	// Unknown block or unknown revision returns 404; stale version returns 409.
	wantProblem(t, c.do("POST", c.path("/draft-own/restore-block"), map[string]any{"revision": 50, "blockId": "nope", "version": got.Version}, ed), 404, "not_found")
	wantProblem(t, c.do("POST", c.path("/draft-own/restore-block"), map[string]any{"revision": 999, "blockId": "h1", "version": got.Version}, ed), 404, "not_found")
	wantProblem(t, c.do("POST", c.path("/draft-own/restore-block"), map[string]any{"revision": 50, "blockId": "h1", "version": "stale"}, ed), 409, "conflict")
}

func TestHistoryAndRevision(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	var rows []struct {
		ID                  int64
		Kind                string
		N                   int
		Slug, CreatedAt     string
		CreatedBy           *int64
		CreatedByName, Note string
		RestoredFrom        int
		Fields, Blocks      json.RawMessage
	}
	rec := c.do("GET", c.path("/pub-own/history"), nil, ed)
	decode(t, rec, &rows)
	if len(rows) != 2 || rows[0].Kind != "checkpoint" || rows[0].CreatedByName != "Name of author@site.test" ||
		rows[1].Kind != "version" || rows[1].N != 1 || rows[1].Note != "first" || rows[1].CreatedByName != "" {
		t.Fatalf("history = %s", rec.Body)
	}
	if rows[0].Fields != nil || rows[0].Blocks != nil {
		t.Errorf("history rows carry content: %s", rec.Body)
	}

	var one struct {
		ID     int64
		Slug   string
		Fields json.RawMessage
		Blocks json.RawMessage
	}
	decode(t, c.do("GET", c.path("/pub-own/revisions/1"), nil, ed), &one)
	if one.ID != 1 || one.Slug != "pub-own" || string(one.Fields) != `{"title":"T pub-own"}` || string(one.Blocks) != `[]` {
		t.Errorf("revision = %+v", one)
	}
	wantProblem(t, c.do("GET", c.path("/pub-own/revisions/999"), nil, ed), 404, "not_found")
	wantProblem(t, c.do("GET", c.path("/pub-own/revisions/abc"), nil, ed), 400, "validation")
}

func TestHistoryAndRevisionScopedToSite(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	// An entry of the other site, reached through a site the caller belongs to.
	c.put(module.Entry{ID: "foreign", SiteID: c.s2.ID, Locale: "en", Slug: "foreign", Status: "published", Fields: json.RawMessage(`{"title":"F"}`)})
	ed := withCookie(c.cookies["editor"])
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"history":  c.do("GET", c.path("/foreign/history"), nil, ed),
		"revision": c.do("GET", c.path("/foreign/revisions/1"), nil, ed),
		"discard":  c.do("POST", c.path("/foreign/discard"), map[string]any{"version": "v1"}, ed),
		"restore":  c.do("POST", c.path("/foreign/restore"), map[string]any{"revision": 1, "version": "v1"}, ed),
	} {
		if rec.Code != 404 {
			t.Errorf("%s of another site's entry = %d, want 404 (%s)", name, rec.Code, rec.Body)
		}
	}
	// The entry itself is untouched.
	if c.fc.entries["foreign"].Version != "v1" || len(c.fc.revs["foreign"]) != 2 {
		t.Error("another site's entry was changed")
	}
}

func TestTranslationsAndUpToDate(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	src := c.fc.entries["pub-own"]
	src.DocID = "doc-1"
	c.fc.put(src)

	rec := c.do("POST", c.path("/pub-own/translations"), map[string]any{"locale": "uk", "mode": "empty"}, ed)
	var got struct {
		ID, DocID, Locale, Status, SourceLocale string
		SourceVersion                           int
		Fields                                  json.RawMessage
		CreatedBy                               *int64
	}
	decode(t, rec, &got)
	if rec.Code != 201 || got.Locale != "uk" || got.DocID != "doc-1" || got.SourceLocale != "en" || got.SourceVersion != 1 ||
		string(got.Fields) != `{}` || got.CreatedBy == nil || *got.CreatedBy != c.users["editor"].ID {
		t.Errorf("translation = %d %s", rec.Code, rec.Body)
	}
	// The mode is one of copy and empty; the locale is required.
	wantLocation(t, wantProblem(t, c.do("POST", c.path("/pub-own/translations"), map[string]any{"locale": "uk", "mode": "paste"}, ed), 400, "validation"), "/mode")
	wantProblem(t, c.do("POST", c.path("/pub-own/translations"), map[string]any{"mode": "copy"}, ed), 400, "validation")
	// What the collection refuses comes back at its pointer.
	c.fc.err = module.ValidationError{Errors: []module.FieldError{{Pointer: "/locale", Message: "the page is already in this language"}}}
	p := wantProblem(t, c.do("POST", c.path("/pub-own/translations"), map[string]any{"locale": "uk", "mode": "copy"}, ed), 422, "invalid_entry")
	wantLocation(t, p, "/locale")
	c.fc.err = nil

	// Mark as up to date answers the entry; a stale version is 409.
	var marked struct {
		Outdated      bool
		SourceVersion int
		Version       string
	}
	tr := c.fc.entries[got.ID]
	tr.Outdated = true
	c.fc.put(tr)
	// The source version reviewed is required; another than the live one is 409 source_changed.
	wantProblem(t, c.do("POST", c.path("/"+got.ID+"/up-to-date"), map[string]any{"version": tr.Version}, ed), 400, "validation")
	wantProblem(t, c.do("POST", c.path("/"+got.ID+"/up-to-date"), map[string]any{"version": tr.Version, "sourceVersion": 4}, ed), 409, "source_changed")
	rec = c.do("POST", c.path("/"+got.ID+"/up-to-date"), map[string]any{"version": tr.Version, "sourceVersion": 5}, ed)
	decode(t, rec, &marked)
	if rec.Code != 200 || marked.Outdated || marked.SourceVersion != 5 || marked.Version == tr.Version {
		t.Errorf("marked = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, c.do("POST", c.path("/"+got.ID+"/up-to-date"), map[string]any{"version": "stale", "sourceVersion": 5}, ed), 409, "conflict")
}

func TestEntryCarriesLanguages(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	e := c.fc.entries["draft-own"]
	e.Locale, e.SourceLocale, e.SourceVersion, e.Outdated = "uk", "en", 3, true
	e.Languages = []module.LangState{
		{Locale: "en", ID: "pub-own", Status: "published", Changed: true},
		{Locale: "uk", ID: "draft-own", Status: "draft", Outdated: true},
		{Locale: "de", Status: "missing"},
	}
	c.fc.put(e)
	rec := c.do("GET", c.path("/draft-own"), nil, withCookie(c.cookies["editor"]))
	var raw map[string]json.RawMessage
	decode(t, rec, &raw)
	want := `[{"locale":"en","id":"pub-own","status":"published","changed":true,"outdated":false},` +
		`{"locale":"uk","id":"draft-own","status":"draft","changed":false,"outdated":true},` +
		`{"locale":"de","id":"","status":"missing","changed":false,"outdated":false}]`
	if string(raw["languages"]) != want || string(raw["sourceLocale"]) != `"en"` ||
		string(raw["sourceVersion"]) != "3" || string(raw["outdated"]) != "true" {
		t.Errorf("entry = %s", rec.Body)
	}
	// An entry without languages has an empty list, never null.
	rec = c.do("GET", c.path("/pub-own"), nil, withCookie(c.cookies["editor"]))
	decode(t, rec, &raw)
	if string(raw["languages"]) != "[]" || string(raw["sourceLocale"]) != `""` {
		t.Errorf("entry = %s", rec.Body)
	}
}

func TestDeleteRules(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	// Only the default language's home is fixed; another language's home can go.
	c.put(module.Entry{ID: "home-uk", SiteID: c.s1.ID, Locale: "uk", Slug: "home", Status: "draft", Fields: json.RawMessage(`{"title":"Home"}`)})
	if rec := c.do("DELETE", c.path("/home-uk?version=v1"), nil, ed); rec.Code != 200 {
		t.Errorf("delete the uk home = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, c.do("DELETE", c.path("/home?version=v1"), nil, ed), 409, "fixed")
}

// A collection that refuses a trash because the document is used answers 409 in_use with the pages, for one language
// and for all.
func TestDeleteInUse(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	c.fc.err = module.InUseError{Uses: []module.DocUse{
		{Type: "pages.page", Doc: "d1", Entry: "e1", Locale: "en", Title: "Home", Live: true},
		{Type: "pages.page", Doc: "d2", Entry: "e2", Locale: "uk", Title: "Про", Draft: true},
	}}
	for _, q := range []string{"?version=v1", "?version=v1&all=true"} {
		rec := c.do("DELETE", c.path("/draft-other"+q), nil, ed)
		wantProblem(t, rec, 409, "in_use")
		var body struct {
			Pages []struct {
				Type, Doc, ID, Locale, Title string
				Draft, Live                  bool
			} `json:"pages"`
		}
		decode(t, rec, &body)
		if len(body.Pages) != 2 || body.Pages[0].ID != "e1" || !body.Pages[0].Live || body.Pages[1].Title != "Про" || !body.Pages[1].Draft {
			t.Errorf("%s: pages = %+v", q, body.Pages)
		}
	}
	// An entry of a type the caller cannot open is listed without its title and ids.
	c.fc.err = module.InUseError{Uses: []module.DocUse{{Type: "secret.note", Doc: "d9", Entry: "e9", Locale: "en", Title: "Secret", Live: true}}}
	rec := c.do("DELETE", c.path("/draft-other?version=v1"), nil, ed)
	wantProblem(t, rec, 409, "in_use")
	if got := rec.Body.String(); strings.Contains(got, "Secret") || strings.Contains(got, `"e9"`) || strings.Contains(got, `"d9"`) ||
		!strings.Contains(got, `"restricted":true`) || !strings.Contains(got, `"secret.note"`) {
		t.Errorf("restricted use = %s", got)
	}
	// A pointer to the error is read the same way.
	c.fc.err = &module.InUseError{Uses: []module.DocUse{{Type: "pages.page", Doc: "d1", Entry: "e1", Locale: "en"}}}
	wantProblem(t, c.do("DELETE", c.path("/draft-other?version=v1"), nil, ed), 409, "in_use")
}

// all=true moves every language of the document to the trash at once, one content.trashed per language; the home document
// (it holds the default language's fixed entry) cannot go that way either; a stale version deletes nothing.
func TestDeleteAllLanguages(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	langs := []module.LangState{{Locale: "en", ID: "about-en", Status: "published"}, {Locale: "uk", ID: "about-uk", Status: "draft"}}
	c.put(module.Entry{ID: "about-en", DocID: "about", SiteID: c.s1.ID, Locale: "en", Slug: "about", Status: "published",
		Fields: json.RawMessage(`{"title":"About"}`), Languages: langs})
	c.put(module.Entry{ID: "about-uk", DocID: "about", SiteID: c.s1.ID, Locale: "uk", Slug: "about", Status: "draft",
		Fields: json.RawMessage(`{"title":"Про"}`), SourceLocale: "en", Languages: langs})
	c.events.take()

	wantProblem(t, c.do("DELETE", c.path("/about-uk?version=old&all=true"), nil, ed), 409, "conflict")
	if len(c.fc.entries) != 7 {
		t.Fatalf("a stale delete removed entries: %d left", len(c.fc.entries))
	}

	if rec := c.do("DELETE", c.path("/about-uk?version=v1&all=true"), nil, ed); rec.Code != 200 {
		t.Fatalf("delete all = %d %s", rec.Code, rec.Body)
	}
	for _, id := range []string{"about-en", "about-uk"} {
		if _, ok := c.fc.entries[id]; ok {
			t.Errorf("%s survived", id)
		}
	}
	got := c.events.take()
	if len(got) != 2 || got[0].Name != events.ContentTrashed || got[0].Locale != "en" || got[1].Locale != "uk" {
		t.Errorf("events = %+v, want content.trashed for en and uk", got)
	}

	c.put(module.Entry{ID: "home-uk", DocID: "home", SiteID: c.s1.ID, Locale: "uk", Slug: "home", Status: "draft", Fields: json.RawMessage(`{"title":"Home"}`)})
	wantProblem(t, c.do("DELETE", c.path("/home-uk?version=v1&all=true"), nil, ed), 409, "fixed")

	// The check covers every language read now, not the slug of the entry asked on: a document whose default
	// language is the fixed home cannot go from another language with another slug.
	homeLangs := []module.LangState{{Locale: "en", ID: "home-en", Status: "draft"}, {Locale: "uk", ID: "start-uk", Status: "draft"}}
	c.put(module.Entry{ID: "home-en", DocID: "home2", SiteID: c.s1.ID, Locale: "en", Slug: "home", Status: "draft", Languages: homeLangs})
	c.put(module.Entry{ID: "start-uk", DocID: "home2", SiteID: c.s1.ID, Locale: "uk", Slug: "start", Status: "draft", Languages: homeLangs})
	wantProblem(t, c.do("DELETE", c.path("/start-uk?version=v1&all=true"), nil, ed), 409, "fixed")
	if _, ok := c.fc.entries["home-en"]; !ok {
		t.Error("the home went")
	}

	// A live language needs the publish permission even when the snapshot says draft.
	liveLangs := []module.LangState{{Locale: "en", ID: "team-en", Status: "draft"}, {Locale: "uk", ID: "team-uk", Status: "draft"}}
	c.put(module.Entry{ID: "team-en", DocID: "team", SiteID: c.s1.ID, Locale: "en", Slug: "team", Status: "draft", Languages: liveLangs})
	c.put(module.Entry{ID: "team-uk", DocID: "team", SiteID: c.s1.ID, Locale: "uk", Slug: "team", Status: "published", Languages: liveLangs})
	del := withCookie(c.cookies["deleter"]) // pages.delete without pages.publish
	if rec := c.do("DELETE", c.path("/team-en?version=v1&all=true"), nil, del); rec.Code != 403 {
		t.Errorf("deleter deleting a live language = %d %s, want 403", rec.Code, rec.Body)
	}
	if _, ok := c.fc.entries["team-uk"]; !ok {
		t.Error("the live language went without the publish permission")
	}
}

// Translate copies an entry, so it needs the rights to read entries as well as Create.
func TestTranslateNeedsViewRights(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	if _, err := c.auth.CreateRole(context.Background(), "Creator", []string{"pages.create"}); err != nil {
		t.Fatal(err)
	}
	u := c.user("creator@site.test", false)
	id := c.roleIDByName("Creator")
	if err := c.auth.SetSiteRole(context.Background(), u.ID, c.s1.ID, &id); err != nil {
		t.Fatal(err)
	}
	cr := withCookie(c.signIn("creator@site.test", goodPw))
	n := len(c.fc.entries)
	wantProblem(t, c.do("POST", c.path("/pub-other/translations"), map[string]any{"locale": "uk", "mode": "copy"}, cr), 403, "forbidden")
	if len(c.fc.entries) != n {
		t.Error("a translation was made")
	}
}

func TestEntriesListQ(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	var rows []EntryOut
	decode(t, c.do("GET", c.path("?q=OWN"), nil, withCookie(c.cookies["editor"])), &rows)
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"draft-own", "pub-own"}) {
		t.Errorf("q=OWN rows = %v, want the slugs containing own", ids)
	}

	// The title counts too, ignoring case.
	got := matching([]EntryOut{{ID: "1", Title: "About us", Slug: "x"}, {ID: "2", Slug: "abo-2"}, {ID: "3", Title: "Home", Slug: "home"}}, " ABO ")
	if len(got) != 2 || got[0].ID != "1" || got[1].ID != "2" {
		t.Errorf("matching = %+v, want 1 and 2", got)
	}
}

// Outside an API call there is nobody to show the entries to: every use is restricted.
func TestDocUsesWithoutCall(t *testing.T) {
	out := DocUses(context.Background(), []module.DocUse{{Type: "pages.page", Doc: "d1", Entry: "e1", Locale: "en", Title: "Home", Live: true}})
	if len(out) != 1 || !out[0].Restricted || out[0].Title != "" || out[0].ID != "" || !out[0].Live || out[0].Locale != "en" {
		t.Errorf("uses = %+v, want one restricted", out)
	}
}

// Outside an API call nobody edits anything.
func TestCanEditBlocksWithoutCall(t *testing.T) {
	if ok, err := CanEditBlocks(context.Background()); ok || err != nil {
		t.Errorf("CanEditBlocks = %v, %v; want false", ok, err)
	}
}
