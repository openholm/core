package app

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"openholm.com/core/adminapi"
	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/schedule"
)

// A trashed entry keeps its media uses (it may come back, so its files must not look unused); only its purge,
// content.deleted, clears them.
func TestTrashedEntryKeepsUses(t *testing.T) {
	a, m, s := newIndexApp(t)
	ctx := context.Background()
	x := addFile(t, a, s.ID, media.KindImage)
	e := module.Entry{ID: "e1", DocID: "d1", SiteID: s.ID, Locale: "en", Fields: coverJSON(x.PID, "X")}
	m.coll.put(e)
	a.events.Publish(ctx, contentEvent(events.ContentSaved, e))
	want := []useRow{{x.PID, "entry", "pages.page", "d1", "e1", "en", "/fields/cover", true, false, false}}
	wantUses(t, a, s.ID, want)

	// In the trash the collection no longer finds the entry.
	m.coll.drop("e1")
	a.events.Publish(ctx, contentEvent(events.ContentTrashed, e))
	wantUses(t, a, s.ID, want)

	a.events.Publish(ctx, contentEvent(events.ContentDeleted, e))
	wantUses(t, a, s.ID, nil)
}

// openholm media reindex keeps the uses of an entry in the trash (the collection no longer lists it, but it may come
// back); once the entry is purged, neither the event nor a reindex brings them back.
func TestReindexKeepsTrashedUses(t *testing.T) {
	a, m, s := newIndexApp(t)
	ctx := context.Background()
	x, y := addFile(t, a, s.ID, media.KindImage), addFile(t, a, s.ID, media.KindImage)
	e := module.Entry{ID: "e1", DocID: "d1", SiteID: s.ID, Locale: "en", Fields: coverJSON(x.PID, "X")}
	live := module.Entry{ID: "e2", DocID: "d2", SiteID: s.ID, Locale: "en", Fields: coverJSON(y.PID, "Y")}
	for _, en := range []module.Entry{e, live} {
		m.coll.put(en)
		a.events.Publish(ctx, contentEvent(events.ContentSaved, en))
	}
	want := []useRow{
		{x.PID, "entry", "pages.page", "d1", "e1", "en", "/fields/cover", true, false, false},
		{y.PID, "entry", "pages.page", "d2", "e2", "en", "/fields/cover", true, false, false},
	}
	wantUses(t, a, s.ID, want)

	// e1 goes to the trash: the collection no longer finds or lists it, its Trash names it.
	m.coll.drop("e1")
	m.coll.mu.Lock()
	m.coll.trash = []module.TrashedDoc{{TrashID: "t1", DocID: "d1", Entries: []module.TrashedEntry{{ID: "e1", Locale: "en", Before: "draft"}}}}
	m.coll.mu.Unlock()
	a.events.Publish(ctx, contentEvent(events.ContentTrashed, e))
	if _, err := a.reindexSite(ctx, s); err != nil {
		t.Fatal(err)
	}
	wantUses(t, a, s.ID, want)
	if st, err := a.media.Stats(ctx, s.ID); err != nil || st.Unused != 0 {
		t.Errorf("unused files = %d (%v), want 0: the trashed page still uses its file", st.Unused, err)
	}

	// Purged: the uses go, and a reindex does not bring them back.
	m.coll.mu.Lock()
	m.coll.trash = nil
	m.coll.mu.Unlock()
	a.events.Publish(ctx, contentEvent(events.ContentDeleted, e))
	if _, err := a.reindexSite(ctx, s); err != nil {
		t.Fatal(err)
	}
	wantUses(t, a, s.ID, want[1:])
	if st, err := a.media.Stats(ctx, s.ID); err != nil || st.Unused != 1 {
		t.Errorf("unused files = %d (%v), want 1 after the purge", st.Unused, err)
	}
}

// trashColl keeps trashed entries with the time they were trashed, for PurgeTrashBefore.
type trashColl struct {
	stubColl
	mu      sync.Mutex
	at      map[string]time.Time // by entry id
	entries map[string]module.Entry
	cutoffs []time.Time
}

func (c *trashColl) PurgeTrashBefore(_ context.Context, cutoff time.Time) ([]module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cutoffs = append(c.cutoffs, cutoff)
	var out []module.Entry
	for id, at := range c.at {
		if at.Before(cutoff) {
			out = append(out, c.entries[id])
			delete(c.at, id)
			delete(c.entries, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// The daily job core.content_trash_purge (04:15) erases, in every collection, the trash older than
// module.TrashDays and announces content.deleted for each entry it erased.
func TestContentTrashPurgeJob(t *testing.T) {
	now := time.Date(2026, 12, 3, 4, 15, 0, 0, time.UTC)
	pages := &trashColl{at: map[string]time.Time{}, entries: map[string]module.Entry{}}
	posts := &trashColl{at: map[string]time.Time{}, entries: map[string]module.Entry{}}
	var mu sync.Mutex
	var got []string
	mod := regMod{"tr", func(r module.Registrar) {
		r.Permission(module.Permission{ID: "pages.edit", Label: "Edit pages", Group: "Pages"})
		perms := module.CollectionPerms{Create: "pages.edit", Edit: "pages.edit", Publish: "pages.edit", Delete: "pages.edit"}
		r.Collection(module.CollectionDef{Type: "pages.page", Label: "Pages", Section: "content", Perms: perms, Impl: pages})
		r.Collection(module.CollectionDef{Type: "posts.post", Label: "Posts", Section: "content", Perms: perms, Impl: posts})
		r.Subscribe("content.*", 0, func(_ context.Context, e events.Event) {
			mu.Lock()
			got = append(got, e.Name+" "+e.Type+" "+e.Entry)
			mu.Unlock()
		})
	}}
	a, _, _ := newApp(t, mod)
	a.now = func() time.Time { return now }
	s := createSite(t, a, "t.localhost", "t")
	trash := func(c *trashColl, id string, age time.Duration) {
		c.at[id] = now.Add(-age)
		c.entries[id] = module.Entry{ID: id, DocID: "d-" + id, SiteID: s.ID, Locale: "en"}
	}
	day := 24 * time.Hour
	trash(pages, "old-page", 31*day)
	trash(pages, "young-page", 29*day)
	trash(posts, "old-post", 30*day+time.Minute)

	list, err := a.jobs.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, j := range list {
		if j.Name == "core.content_trash_purge" {
			found = true
			if j.Schedule != "daily 04:15" || j.Module != "core" {
				t.Errorf("job = %+v, want core, daily 04:15", j)
			}
		}
	}
	if !found {
		t.Fatal("no job core.content_trash_purge")
	}

	if err := a.purgeContentTrash(context.Background()); err != nil {
		t.Fatal(err)
	}
	cutoff := now.Add(-module.TrashDays * day)
	for name, c := range map[string]*trashColl{"pages": pages, "posts": posts} {
		if len(c.cutoffs) != 1 || !c.cutoffs[0].Equal(cutoff) {
			t.Errorf("%s cutoffs = %v, want [%v]", name, c.cutoffs, cutoff)
		}
	}
	if _, ok := pages.at["young-page"]; !ok || len(pages.at) != 1 || len(posts.at) != 0 {
		t.Errorf("left: pages %v, posts %v; want young-page only", pages.at, posts.at)
	}
	sort.Strings(got)
	if g := strings.Join(got, ","); g != "content.deleted pages.page old-page,content.deleted posts.post old-post" {
		t.Errorf("events = %s", g)
	}
}

// An entry moved to the trash, or erased, loses its schedules and their waiting jobs; another entry, and the same
// entry id of another type, keep theirs.
func TestTrashDropsSchedules(t *testing.T) {
	a, _, s := newIndexApp(t)
	ctx := context.Background()
	at := a.now().UTC().Add(time.Hour).Truncate(time.Minute)
	set := func(typ, entry string, act schedule.Action) schedule.Schedule {
		t.Helper()
		row, err := a.schedules.Set(ctx, a.db, s.ID, typ, entry, act, at, 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.jobs.EnqueueAt(ctx, a.db, adminapi.JobScheduledPublish, s.ID, map[string]int64{"id": row.ID},
			"schedule:"+strconv.FormatInt(row.ID, 10), at); err != nil {
			t.Fatal(err)
		}
		return row
	}
	set("pages.page", "e1", schedule.ActionPublish)
	set("pages.page", "e1", schedule.ActionUnpublish)
	keep := set("pages.page", "e2", schedule.ActionPublish)
	otherType := set("posts.post", "e1", schedule.ActionPublish)
	set("pages.page", "e3", schedule.ActionPublish)

	e1 := module.Entry{ID: "e1", DocID: "d1", SiteID: s.ID, Locale: "en"}
	a.events.Publish(ctx, contentEvent(events.ContentTrashed, e1))
	e3 := module.Entry{ID: "e3", DocID: "d3", SiteID: s.ID, Locale: "en"}
	a.events.Publish(ctx, contentEvent(events.ContentDeleted, e3))

	rows, err := a.schedules.List(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, r := range rows {
		got = append(got, r.ID)
	}
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	if want := []int64{keep.ID, otherType.ID}; !slices.Equal(got, want) {
		t.Fatalf("schedules = %v, want %v", got, want)
	}
	var keys []string
	for _, j := range jobRows(t, a, adminapi.JobScheduledPublish) {
		keys = append(keys, j.Dedupe)
	}
	if want := []string{"schedule:" + strconv.FormatInt(keep.ID, 10), "schedule:" + strconv.FormatInt(otherType.ID, 10)}; !slices.Equal(keys, want) {
		t.Fatalf("jobs = %v, want %v", keys, want)
	}
}
