package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/schedule"
	"openholm.com/core/settings"
	"openholm.com/core/site"
)

// due stores a schedule of the page id that is due now (a minute ago), set by who.
func (s *schedEnv) due(id string, a schedule.Action, who string) schedule.Schedule {
	s.t.Helper()
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Minute)
	row, err := s.store.Set(context.Background(), s.db, s.s1.ID, "pages.page", id, a, at, s.users[who].ID)
	if err != nil {
		s.t.Fatal(err)
	}
	return row
}

// run runs the schedule as its job would.
func (s *schedEnv) run(id int64) error {
	s.t.Helper()
	return RunScheduled(context.Background(), *s.deps, id)
}

// stored is the fake's entry as it is now.
func (s *schedEnv) stored(id string) module.Entry {
	s.t.Helper()
	e, err := s.fc.Get(context.Background(), s.s1.ID, id)
	if err != nil {
		s.t.Fatal(err)
	}
	return e
}

// names lists the events' names with their entries.
func names(evs []events.Event) string {
	var out []string
	for _, e := range evs {
		out = append(out, e.Name+":"+e.Entry)
	}
	return strings.Join(out, ",")
}

// A due publish makes the draft live as the person who set it, with the note "Scheduled", announces it and
// leaves no row behind.
func TestRunPublishes(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	row := s.due("draft-other", schedule.ActionPublish, "editor")
	s.events.take()
	if err := s.run(row.ID); err != nil {
		t.Fatalf("run = %v", err)
	}
	if e := s.stored("draft-other"); e.Status != "published" || e.Live == nil {
		t.Fatalf("entry = %+v, want live", e)
	}
	if s.fc.lastNote != "Scheduled" {
		t.Errorf("note = %q, want Scheduled", s.fc.lastNote)
	}
	if rows := s.rows(); len(rows) != 0 {
		t.Errorf("rows = %+v, want none", rows)
	}
	if got := names(s.events.content()); got != events.ContentPublished+":draft-other" {
		t.Errorf("events = %s", got)
	}
	if len(s.mail.mails()) != 0 {
		t.Errorf("mail on success: %+v", s.mail.mails())
	}

	// Live and unchanged: nothing to publish counts as done, without an event.
	again := s.due("pub-other", schedule.ActionPublish, "editor")
	if err := s.run(again.ID); err != nil {
		t.Fatalf("run of an unchanged entry = %v", err)
	}
	if rows := s.rows(); len(rows) != 0 {
		t.Errorf("rows = %+v, want none", rows)
	}
	if evs := s.events.content(); len(evs) != 0 {
		t.Errorf("events of nothing to publish = %s", names(evs))
	}
}

// The run publishes the draft as it is when it runs, not as it was when the time was set.
func TestRunUsesNewerDraft(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	row := s.due("draft-other", schedule.ActionPublish, "editor")
	if rec := s.do("PUT", s.path("/draft-other"), putBody("draft-other", "v1"), withCookie(s.cookies["editor"])); rec.Code != 200 {
		t.Fatalf("save = %d %s", rec.Code, rec.Body)
	}
	if err := s.run(row.ID); err != nil {
		t.Fatalf("run = %v", err)
	}
	e := s.stored("draft-other")
	if e.Live == nil || string(e.Live.Fields) != `{"title":"New"}` {
		t.Fatalf("live = %+v, want the newer draft", e.Live)
	}
}

// conflictColl refuses the next n publishes as if someone saved in between.
type conflictColl struct {
	*fakeColl
	mu sync.Mutex
	n  int
}

func (c *conflictColl) Publish(ctx context.Context, siteID int64, id, version, note string, by int64) (module.Entry, error) {
	c.mu.Lock()
	refuse := c.n > 0
	if refuse {
		c.n--
	}
	c.mu.Unlock()
	if refuse {
		return module.Entry{}, module.ConflictError{UpdatedAt: time.Now()}
	}
	return c.fakeColl.Publish(ctx, siteID, id, version, note, by)
}

func (c *conflictColl) refuse(n int) {
	c.mu.Lock()
	c.n = n
	c.mu.Unlock()
}

// A version conflict reads the entry again and publishes once more; a second conflict is an error the runner retries,
// the row left as it was.
func TestRunConflictRetriesOnce(t *testing.T) {
	var cc *conflictColl
	s := newSchedEnv(t, collPerms, func(d *module.CollectionDef) {
		cc = &conflictColl{fakeColl: d.Impl.(*fakeColl)}
		d.Impl = cc
	})
	s.seed()
	row := s.due("draft-other", schedule.ActionPublish, "editor")
	cc.refuse(2)
	if err := s.run(row.ID); err == nil {
		t.Fatal("run after two conflicts = nil, want an error to retry")
	}
	if e := s.stored("draft-other"); e.Status != "draft" {
		t.Fatalf("entry = %s, want still a draft", e.Status)
	}
	if rows := s.rows(); len(rows) != 1 || rows[0].Failed {
		t.Fatalf("rows = %+v, want the row queued", rows)
	}
	cc.refuse(1)
	if err := s.run(row.ID); err != nil {
		t.Fatalf("run after one conflict = %v", err)
	}
	if e := s.stored("draft-other"); e.Status != "published" {
		t.Fatalf("entry = %s, want published", e.Status)
	}
	if rows := s.rows(); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none", rows)
	}
}

// A draft with problems is not published: the row fails with the first three messages, and the person who set it gets
// a mail naming the site, the language, the time in the site's zone, the error and the entry's link.
func TestRunIssuesFail(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	ctx := context.Background()
	if err := s.settings.Put(ctx, s.s1.ID, settings.GeneralGroup, json.RawMessage(`{"timeZone":"Europe/Kyiv"}`), 0); err != nil {
		t.Fatal(err)
	}
	ed := s.users["editor"].ID
	s.put(module.Entry{ID: "bad", SiteID: s.s1.ID, Locale: "en", Slug: "bad", Status: "draft", CreatedBy: &ed,
		Fields: json.RawMessage(`{"title":"Bad page"}`), Blocks: json.RawMessage(`[]`),
		Issues: []module.FieldError{{Pointer: "/fields/a", Message: "one"}, {Pointer: "/fields/b", Message: "two"},
			{Pointer: "/fields/c", Message: "three"}, {Pointer: "/fields/d", Message: "four"}}})
	row := s.due("bad", schedule.ActionPublish, "editor")
	s.events.take()
	if err := s.run(row.ID); err != nil {
		t.Fatalf("run = %v, want nil (failed for good)", err)
	}
	if e := s.stored("bad"); e.Status != "draft" || e.Live != nil {
		t.Fatalf("entry = %+v, want nothing live", e)
	}
	rows := s.rows()
	if len(rows) != 1 || !rows[0].Failed || rows[0].Error != "one; two; three (+1 more)" || rows[0].FailedAt == nil {
		t.Fatalf("rows = %+v", rows)
	}
	if evs := s.events.content(); len(evs) != 0 {
		t.Errorf("events = %s", names(evs))
	}
	mails := s.mail.mails()
	if len(mails) != 1 {
		t.Fatalf("mails = %+v, want one", mails)
	}
	m := mails[0]
	if len(m.To) != 1 || m.To[0] != "editor@site.test" || m.Subject != "Scheduled publish failed: Bad page" {
		t.Errorf("mail to %v, subject %q", m.To, m.Subject)
	}
	when := zoneStamp(row.At, mustZone(t, "Europe/Kyiv"))
	for _, want := range []string{"Site one.localhost", "Language: en", "Time: " + when, "Error: one; two; three (+1 more)",
		fmt.Sprintf("https://admin.example/c/pages.page/bad?site=%d", s.s1.ID)} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("mail text lacks %q:\n%s", want, m.Text)
		}
	}
	if !strings.Contains(when, "· Kyiv · UTC+") {
		t.Errorf("time %q, want the site's zone", when)
	}

	// A publish the collection refuses fails the same way; a run that fails again replaces nothing it did not see.
	s.fc.err = module.ValidationError{Errors: []module.FieldError{{Pointer: "/slug", Message: "address taken"}}}
	other := s.due("draft-other", schedule.ActionPublish, "editor")
	if err := s.run(other.ID); err != nil {
		t.Fatalf("run = %v", err)
	}
	s.fc.err = nil
	got, err := s.store.Get(ctx, other.ID)
	if err != nil || !got.Failed || got.Error != "address taken" {
		t.Fatalf("refused row = %+v, %v", got, err)
	}
	if n := len(s.mail.mails()); n != 2 {
		t.Errorf("mails = %d, want 2", n)
	}
}

// A run fails when the person who set it lost the type's publish permission on the site, or was disabled: nothing is
// published. A disabled person gets no mail.
func TestRunLostPermissionFails(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	ctx := context.Background()
	row := s.due("draft-other", schedule.ActionPublish, "editor")
	if err := s.auth.SetSiteRole(ctx, s.users["editor"].ID, s.s1.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.run(row.ID); err != nil {
		t.Fatalf("run = %v", err)
	}
	if e := s.stored("draft-other"); e.Status != "draft" {
		t.Fatalf("entry = %s, want a draft", e.Status)
	}
	got, err := s.store.Get(ctx, row.ID)
	if err != nil || !got.Failed || got.Error != "the person who scheduled it can no longer publish" {
		t.Fatalf("row = %+v, %v", got, err)
	}
	if m := s.mail.mails(); len(m) != 1 || m[0].To[0] != "editor@site.test" {
		t.Fatalf("mails = %+v", m)
	}

	// The editor may publish again, then is disabled.
	role := s.roleIDByName("Editor")
	if err := s.auth.SetSiteRole(ctx, s.users["editor"].ID, s.s1.ID, &role); err != nil {
		t.Fatal(err)
	}
	pub := s.due("draft-own", schedule.ActionPublish, "editor")
	if err := s.auth.SetDisabled(ctx, s.users["editor"].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.run(pub.ID); err != nil {
		t.Fatalf("run = %v", err)
	}
	if got, _ := s.store.Get(ctx, pub.ID); !got.Failed || got.Error != "the person who scheduled it can no longer publish" {
		t.Fatalf("row of a disabled person = %+v", got)
	}
	if e := s.stored("draft-own"); e.Status != "draft" {
		t.Fatalf("entry = %s, want a draft", e.Status)
	}
	if m := s.mail.mails(); len(m) != 1 {
		t.Fatalf("mails = %d, want no mail to a disabled person", len(m))
	}
}

// An entry in the trash (or erased) loses the row; nothing else happens.
func TestRunTrashedEntryNoop(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	row := s.due("draft-other", schedule.ActionPublish, "editor")
	s.fc.mu.Lock()
	delete(s.fc.entries, "draft-other")
	s.fc.mu.Unlock()
	s.events.take()
	if err := s.run(row.ID); err != nil {
		t.Fatalf("run = %v", err)
	}
	if rows := s.rows(); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none", rows)
	}
	if evs := s.events.content(); len(evs) != 0 || len(s.mail.mails()) != 0 {
		t.Errorf("events %s, mails %d", names(evs), len(s.mail.mails()))
	}
}

// A row cancelled, moved later or failed meanwhile does nothing.
func TestRunCancelledNoop(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	ctx := context.Background()
	gone := s.due("draft-other", schedule.ActionPublish, "editor")
	if err := s.store.Delete(ctx, s.db, gone.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.run(gone.ID); err != nil {
		t.Fatalf("run of a cancelled row = %v", err)
	}
	moved := s.due("draft-other", schedule.ActionPublish, "editor")
	later := time.Now().UTC().Add(time.Hour).Truncate(time.Minute)
	if _, err := s.store.Set(ctx, s.db, s.s1.ID, "pages.page", "draft-other", schedule.ActionPublish, later, s.users["editor"].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.run(moved.ID); err != nil {
		t.Fatalf("run of a moved row = %v", err)
	}
	if got, err := s.store.Get(ctx, moved.ID); err != nil || got.Failed || !got.At.Equal(later) {
		t.Fatalf("moved row = %+v, %v; want it waiting for its time", got, err)
	}
	failed := s.due("draft-own", schedule.ActionPublish, "editor")
	if err := s.store.Fail(ctx, failed.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	if err := s.run(failed.ID); err != nil {
		t.Fatalf("run of a failed row = %v", err)
	}
	for _, id := range []string{"draft-other", "draft-own"} {
		if e := s.stored(id); e.Status != "draft" {
			t.Errorf("%s = %s, want a draft", id, e.Status)
		}
	}
	if got, _ := s.store.Get(ctx, failed.ID); !got.Failed || got.Error != "boom" {
		t.Errorf("failed row = %+v, want it as it was", got)
	}
}

// A due unpublish takes a live entry off the site; one that is not live counts as done.
func TestRunUnpublish(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	row := s.due("pub-other", schedule.ActionUnpublish, "editor")
	s.events.take()
	if err := s.run(row.ID); err != nil {
		t.Fatalf("run = %v", err)
	}
	if e := s.stored("pub-other"); e.Status != "draft" || e.Live != nil {
		t.Fatalf("entry = %+v, want off the site", e)
	}
	if got := names(s.events.content()); got != events.ContentUnpublished+":pub-other" {
		t.Errorf("events = %s", got)
	}
	idle := s.due("draft-other", schedule.ActionUnpublish, "editor")
	if err := s.run(idle.ID); err != nil {
		t.Fatalf("run on a draft = %v", err)
	}
	if rows := s.rows(); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none", rows)
	}
	if evs := s.events.content(); len(evs) != 0 {
		t.Errorf("events = %s", names(evs))
	}

	// A refused unpublish mails its own subject.
	fail := s.due("pub-own", schedule.ActionUnpublish, "editor")
	if err := s.auth.SetSiteRole(context.Background(), s.users["editor"].ID, s.s1.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.run(fail.ID); err != nil {
		t.Fatalf("run = %v", err)
	}
	if m := s.mail.mails(); len(m) != 1 || m[0].Subject != "Scheduled unpublish failed: T pub-own" {
		t.Fatalf("mails = %+v", m)
	}
}

// Publishing by hand drops the entry's publish row (queued or failed) and its job, keeping the unpublish; unpublishing
// by hand drops the unpublish.
func TestManualPublishDropsSchedule(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	ed := withCookie(s.cookies["editor"])
	pub, _ := at(2)
	unpub, _ := at(5)
	if rec := s.schedule("editor", "draft-other", map[string]any{"publishAt": pub, "unpublishAt": unpub}); rec.Code != 200 {
		t.Fatalf("schedule = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do("POST", s.path("/draft-other/publish"), map[string]any{"version": s.stored("draft-other").Version}, ed); rec.Code != 200 {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body)
	}
	rows := s.rows()
	if len(rows) != 1 || rows[0].Action != schedule.ActionUnpublish {
		t.Fatalf("rows = %+v, want the unpublish alone", rows)
	}
	if q := s.jobRows(); len(q) != 1 || q[0].Dedupe != scheduleKey(rows[0].ID) {
		t.Fatalf("queued = %+v, want the unpublish's alone", q)
	}
	if rec := s.do("POST", s.path("/draft-other/unpublish"), map[string]any{"version": s.stored("draft-other").Version}, ed); rec.Code != 200 {
		t.Fatalf("unpublish = %d %s", rec.Code, rec.Body)
	}
	if rows, q := s.rows(), s.jobRows(); len(rows) != 0 || len(q) != 0 {
		t.Fatalf("after unpublish: rows %+v, queued %+v", rows, q)
	}

	// A failed publish goes too.
	failed := s.due("draft-own", schedule.ActionPublish, "editor")
	if err := s.store.Fail(context.Background(), failed.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	if rec := s.do("POST", s.path("/draft-own/publish"), map[string]any{"version": s.stored("draft-own").Version}, ed); rec.Code != 200 {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body)
	}
	if rows := s.rows(); len(rows) != 0 {
		t.Fatalf("rows = %+v, want the failed row gone", rows)
	}
}

// The menu counts the schedules the list shows: a row of an entry that is gone is in neither.
func TestScheduleCountSkipsGoneEntries(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	if _, err := s.store.Set(context.Background(), s.db, s.s1.ID, "pages.page", "ghost", schedule.ActionPublish,
		time.Now().Add(time.Hour), s.users["editor"].ID); err != nil {
		t.Fatal(err)
	}
	for _, sec := range s.manifest("editor").Sections {
		for _, it := range sec.Items {
			if it.ID == "scheduled" {
				t.Fatalf("menu has Scheduled for a gone entry")
			}
		}
	}
	rec := s.do("GET", fmt.Sprintf("/sites/%d/schedules", s.s1.ID), nil, withCookie(s.cookies["editor"]))
	if rec.Code != 200 || rec.Body.String() != "[]\n" {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// A time reads as the site's wall clock with its city and offset, the offset of that instant (clock changes too).
func TestZoneStamp(t *testing.T) {
	kyiv := mustZone(t, "Europe/Kyiv")
	for _, c := range []struct {
		at   time.Time
		loc  *time.Location
		want string
	}{
		{time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC), kyiv, "2026-12-08 09:00 · Kyiv · UTC+2"},
		{time.Date(2026, 7, 1, 7, 5, 0, 0, time.UTC), kyiv, "2026-07-01 10:05 · Kyiv · UTC+3"},
		// Kyiv moves its clock from 03:00 to 04:00 on 2026-03-29 (01:00 UTC) and back on 2026-10-25.
		{time.Date(2026, 3, 29, 0, 59, 0, 0, time.UTC), kyiv, "2026-03-29 02:59 · Kyiv · UTC+2"},
		{time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), kyiv, "2026-03-29 04:00 · Kyiv · UTC+3"},
		{time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), kyiv, "2026-10-25 03:30 · Kyiv · UTC+3"},
		{time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC), kyiv, "2026-10-25 03:30 · Kyiv · UTC+2"},
		{time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC), time.UTC, "2026-12-08 07:00 · UTC"},
		{time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC), mustZone(t, "America/New_York"), "2026-12-08 02:00 · New York · UTC-5"},
		{time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC), mustZone(t, "Asia/Kolkata"), "2026-12-08 12:30 · Kolkata · UTC+5:30"},
		{time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC), mustZone(t, "Europe/London"), "2026-12-08 07:00 · London · UTC"},
	} {
		if got := zoneStamp(c.at, c.loc); got != c.want {
			t.Errorf("zoneStamp(%s, %s) = %q, want %q", c.at.Format(time.RFC3339), c.loc, got, c.want)
		}
	}
}

func TestIssueText(t *testing.T) {
	fe := func(msgs ...string) []module.FieldError {
		var out []module.FieldError
		for _, m := range msgs {
			out = append(out, module.FieldError{Pointer: "/x", Message: m})
		}
		return out
	}
	for _, c := range []struct {
		in   []module.FieldError
		want string
	}{
		{nil, "the draft has problems"},
		{fe("a"), "a"},
		{fe("a", "b", "c"), "a; b; c"},
		{fe("a", "b", "c", "d", "e"), "a; b; c (+2 more)"},
	} {
		if got := issueText(c.in, func(string) string { return "" }); got != c.want {
			t.Errorf("issueText(%d) = %q, want %q", len(c.in), got, c.want)
		}
	}
	// A problem in a block names the block, as the editor's checklist does.
	where := func(p string) string {
		if p == "/blocks/3/data/items" {
			return "Gallery (block 4)"
		}
		return ""
	}
	in := []module.FieldError{{Pointer: "/blocks/3/data/items", Message: "Images: add at least one"}, {Pointer: "/fields/tags", Message: "Tags: required"}}
	if got, want := issueText(in, where), "Gallery (block 4): Images: add at least one; Tags: required"; got != want {
		t.Errorf("issueText with places = %q, want %q", got, want)
	}
}

// A run that ran out of retries fails its row with the last error and mails the person; a row failed, moved later or
// gone meanwhile is left alone.
func TestFailScheduled(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	ctx := context.Background()
	row := s.due("draft-other", schedule.ActionPublish, "editor")
	if err := FailScheduled(ctx, *s.deps, row.ID, errors.New("database is locked")); err != nil {
		t.Fatalf("FailScheduled = %v", err)
	}
	got, err := s.store.Get(ctx, row.ID)
	if err != nil || !got.Failed || got.Error != "could not run: database is locked" {
		t.Fatalf("row = %+v, %v", got, err)
	}
	mails := s.mail.mails()
	if len(mails) != 1 || mails[0].To[0] != "editor@site.test" || !strings.Contains(mails[0].Text, "Error: could not run: database is locked") {
		t.Fatalf("mails = %+v", mails)
	}
	if e := s.stored("draft-other"); e.Status != "draft" {
		t.Errorf("entry = %s, want a draft", e.Status)
	}

	// Failed already: no second mail.
	if err := FailScheduled(ctx, *s.deps, row.ID, errors.New("again")); err != nil {
		t.Fatalf("FailScheduled of a failed row = %v", err)
	}
	if n := len(s.mail.mails()); n != 1 {
		t.Errorf("mails = %d, want 1", n)
	}

	// Moved later meanwhile: its new time has a run of its own.
	later := time.Now().UTC().Add(time.Hour).Truncate(time.Minute)
	moved, err := s.store.Set(ctx, s.db, s.s1.ID, "pages.page", "draft-own", schedule.ActionPublish, later, s.users["editor"].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := FailScheduled(ctx, *s.deps, moved.ID, errors.New("boom")); err != nil {
		t.Fatalf("FailScheduled of a later row = %v", err)
	}
	if got, _ := s.store.Get(ctx, moved.ID); got.Failed {
		t.Errorf("later row = %+v, want queued", got)
	}

	// Gone: nothing to do.
	if err := FailScheduled(ctx, *s.deps, 999999, errors.New("boom")); err != nil {
		t.Fatalf("FailScheduled of a gone row = %v", err)
	}
}

// At start every queued schedule without a waiting run gets one, due at its time or now when that passed; a row
// whose run waits keeps it as it is, a failed row gets none.
func TestHealSchedules(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	ctx := context.Background()
	ed := s.users["editor"].ID
	past := s.due("draft-other", schedule.ActionPublish, "editor")
	later := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Minute)
	future, err := s.store.Set(ctx, s.db, s.s1.ID, "pages.page", "draft-own", schedule.ActionPublish, later, ed)
	if err != nil {
		t.Fatal(err)
	}
	// A waiting run due at another time than its row: healing must not move it.
	waitAt := later.Add(time.Hour)
	waiting, err := s.store.Set(ctx, s.db, s.s1.ID, "pages.page", "pub-other", schedule.ActionUnpublish, later, ed)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.deps.Scheduler.EnqueueAt(ctx, s.db, JobScheduledPublish, s.s1.ID, schedulePayload{ID: waiting.ID}, scheduleKey(waiting.ID), waitAt); err != nil {
		t.Fatal(err)
	}
	failed, err := s.store.Set(ctx, s.db, s.s1.ID, "pages.page", "pub-own", schedule.ActionUnpublish, later, ed)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.Fail(ctx, failed.ID, "boom"); err != nil {
		t.Fatal(err)
	}

	before := time.Now().UTC().Truncate(time.Second)
	n, err := HealSchedules(ctx, *s.deps)
	if err != nil || n != 2 {
		t.Fatalf("HealSchedules = %d, %v; want 2", n, err)
	}
	got := map[string]jobRow{}
	for _, j := range s.jobRows() {
		got[j.Dedupe] = j
	}
	if len(got) != 3 {
		t.Fatalf("jobs = %+v, want 3", got)
	}
	if j := got[scheduleKey(past.ID)]; j.RunAt < before.Format(timeLayout) || j.Payload != fmt.Sprintf(`{"id":%d}`, past.ID) || j.SiteID != s.s1.ID {
		t.Errorf("past run = %+v, want due now (%s)", j, before.Format(timeLayout))
	}
	if j := got[scheduleKey(future.ID)]; j.RunAt != later.Format(timeLayout) {
		t.Errorf("future run = %+v, want at %s", j, later.Format(timeLayout))
	}
	if j := got[scheduleKey(waiting.ID)]; j.RunAt != waitAt.Format(timeLayout) {
		t.Errorf("waiting run = %+v, want left at %s", j, waitAt.Format(timeLayout))
	}

	// Healed once, nothing is lost any more.
	if n, err := HealSchedules(ctx, *s.deps); err != nil || n != 0 {
		t.Fatalf("second HealSchedules = %d, %v; want 0", n, err)
	}
}

// The failure mail of a type switched off says the row shows again with the module, as the Scheduled list hides it
// until then; any other failure stays in the list.
func TestFailMailNext(t *testing.T) {
	row := schedule.Schedule{Action: schedule.ActionPublish, At: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)}
	mail := func(msg string) string {
		return scheduleFailMail("", site.Site{Name: "one"}, time.UTC, module.CollectionDef{}, module.Entry{ID: "e1"}, row, msg, "a@b.c").Text
	}
	if got := mail(msgTypeGone); !strings.Contains(got, "shows in the site's Scheduled list again when the module is back on") ||
		strings.Contains(got, "It stays in") {
		t.Errorf("type gone mail:\n%s", got)
	}
	if got := mail("one"); !strings.Contains(got, "It stays in the site's Scheduled list") {
		t.Errorf("issues mail:\n%s", got)
	}
}

// changed are the entries of the schedules.changed events of evs.
func changed(evs []events.Event) string {
	out := []string{}
	for _, e := range evs {
		if e.Name == events.SchedulesChanged {
			out = append(out, e.Type+" "+e.Entry)
		}
	}
	return strings.Join(out, ",")
}

// Every change of a schedule by a person is announced once, after it is written; a call that changes none is not.
func TestScheduleChangeIsAnnounced(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	ed := withCookie(s.cookies["editor"])
	pub, _ := at(2)
	later, _ := at(3)
	step := func(name, want string, code int) {
		t.Helper()
		if got := changed(s.events.take()); code != 200 || got != want {
			t.Errorf("%s = %d, announced %q, want %q", name, code, got, want)
		}
	}
	s.events.take()
	step("set", "pages.page draft-other", s.schedule("editor", "draft-other", map[string]any{"publishAt": pub}).Code)
	step("move", "pages.page draft-other", s.schedule("editor", "draft-other", map[string]any{"publishAt": later}).Code)
	step("cancel", "pages.page draft-other", s.do("DELETE", s.path("/draft-other/schedule?action=publish"), nil, ed).Code)
	step("cancel of none", "", s.do("DELETE", s.path("/draft-other/schedule?action=publish"), nil, ed).Code)
	s.schedule("editor", "draft-other", map[string]any{"publishAt": pub})
	s.events.take()
	step("publish by hand", "pages.page draft-other", s.do("POST", s.path("/draft-other/publish"), map[string]any{"version": "v1"}, ed).Code)
	step("publish without a schedule", "", s.do("POST", s.path("/draft-own/publish"), map[string]any{"version": "v1"}, ed).Code)
}

// A run announces the schedule after its row moved: whoever reads then sees the result.
func TestScheduledRunAnnouncesAfterTheRow(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	var seen []string
	s.deps.Events.Subscribe("*", 1, func(_ context.Context, e events.Event) {
		state := "gone"
		for _, r := range s.rows() {
			if state = "queued"; r.Failed {
				state = "failed"
			}
		}
		seen = append(seen, e.Name+" "+e.Entry+" "+state)
	})
	row := s.due("draft-other", schedule.ActionPublish, "editor")
	if err := s.run(row.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(seen, ", "), "content.published draft-other queued, schedules.changed draft-other gone"; got != want {
		t.Errorf("done: %s\nwant: %s", got, want)
	}

	seen = nil
	row = s.due("draft-own", schedule.ActionPublish, "author") // may not publish
	if err := s.run(row.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(seen, ", "), "schedules.changed draft-own failed"; got != want {
		t.Errorf("failed: %s\nwant: %s", got, want)
	}
}
