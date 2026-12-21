package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/jobs"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/schedule"
)

// schedEnv is a collEnv with the schedules and a job runner over its database; the job of a schedule does nothing
// here (its run is tested on its own, through deps).
type schedEnv struct {
	*collEnv
	store *schedule.Store
	db    *bun.DB
	// deps are the Deps the API was built with, for RunScheduled; mail records what they sent.
	deps *Deps
	mail *fakeMailer
}

// newSchedEnv is newCollEnvFull with Deps.Schedules, Deps.Scheduler and a recording Deps.Mailer set.
func newSchedEnv(t *testing.T, perms []module.Permission, tweak func(*module.CollectionDef), extra ...module.CollectionDef) *schedEnv {
	t.Helper()
	s := &schedEnv{mail: &fakeMailer{}}
	c := newCollEnvFull(t, perms, tweak, func(b *bun.DB, d *Deps) {
		r := jobs.NewRunner(b, time.Now)
		if err := r.Define(jobs.Def{Name: JobScheduledPublish, Module: "core", Run: func(context.Context, jobs.Job) error { return nil }}); err != nil {
			t.Fatal(err)
		}
		s.store, s.db = schedule.NewStore(b, time.Now), b
		d.Schedules, d.Scheduler, d.Mailer = s.store, r, s.mail
		s.deps = d // New takes its copy right after this hook
	}, extra...)
	s.collEnv = c
	return s
}

// at is a time n hours ahead, with seconds the API drops, and the stamp it is stored as.
func at(n int) (sent, stored string) {
	t := time.Now().UTC().Add(time.Duration(n) * time.Hour).Truncate(time.Minute)
	return t.Add(37 * time.Second).Format(time.RFC3339), t.Format(timeLayout)
}

func (s *schedEnv) schedule(who, id string, body map[string]any) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.do("PUT", s.path("/"+id+"/schedule"), body, withCookie(s.cookies[who]))
}

type scheduleOut struct {
	PublishAt   *string `json:"publishAt"`
	UnpublishAt *string `json:"unpublishAt"`
	Failed      *struct {
		Action, At, Error string
	} `json:"failed"`
}

type schedEntry struct {
	ID       string       `json:"id"`
	Locale   string       `json:"locale"`
	Schedule *scheduleOut `json:"schedule"`
}

type scheduleResult struct {
	Entries []schedEntry `json:"entries"`
	Skipped []struct {
		ID, Locale, Action, Reason string
	} `json:"skipped"`
}

func (s *schedEnv) entry(who, id string) schedEntry {
	s.t.Helper()
	rec := s.do("GET", s.path("/"+id), nil, withCookie(s.cookies[who]))
	if rec.Code != 200 {
		s.t.Fatalf("get %s = %d %s", id, rec.Code, rec.Body)
	}
	var e schedEntry
	decode(s.t, rec, &e)
	return e
}

// jobRow is a waiting run of the schedule job.
type jobRow struct {
	Dedupe, Payload, RunAt string
	SiteID                 int64
}

func (s *schedEnv) jobRows() []jobRow {
	s.t.Helper()
	rows, err := s.db.QueryContext(context.Background(),
		"SELECT dedupe, payload, run_at, site_id FROM core_jobs WHERE name = ? AND status = 'queued' ORDER BY id", JobScheduledPublish)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	var out []jobRow
	for rows.Next() {
		var r jobRow
		if err := rows.Scan(&r.Dedupe, &r.Payload, &r.RunAt, &r.SiteID); err != nil {
			s.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func (s *schedEnv) rows() []schedule.Schedule {
	s.t.Helper()
	l, err := s.store.List(context.Background(), s.s1.ID)
	if err != nil {
		s.t.Fatal(err)
	}
	return l
}

// A schedule shows on the entry and on its list row, has one waiting job due at the minute set, and setting it again
// moves that job; null clears one time, a missing key keeps it.
func TestScheduleSetAndRead(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	pubSent, pubAt := at(2)
	rec := s.schedule("editor", "draft-own", map[string]any{"publishAt": pubSent, "languages": "this"})
	if rec.Code != 200 {
		t.Fatalf("schedule = %d %s", rec.Code, rec.Body)
	}
	var res scheduleResult
	decode(t, rec, &res)
	if len(res.Entries) != 1 || res.Entries[0].ID != "draft-own" || res.Entries[0].Schedule == nil ||
		res.Entries[0].Schedule.PublishAt == nil || *res.Entries[0].Schedule.PublishAt != pubAt || len(res.Skipped) != 0 {
		t.Fatalf("answer = %s, want publishAt %s", rec.Body, pubAt)
	}
	if e := s.entry("editor", "draft-own"); e.Schedule == nil || e.Schedule.PublishAt == nil || *e.Schedule.PublishAt != pubAt ||
		e.Schedule.UnpublishAt != nil || e.Schedule.Failed != nil {
		t.Fatalf("entry schedule = %+v", e.Schedule)
	}
	// An entry without one says null.
	if e := s.entry("editor", "draft-other"); e.Schedule != nil {
		t.Errorf("unscheduled entry: schedule %+v", e.Schedule)
	}
	var list []schedEntry
	decode(t, s.do("GET", s.path(""), nil, withCookie(s.cookies["editor"])), &list)
	for _, r := range list {
		if want := r.ID == "draft-own"; (r.Schedule != nil) != want {
			t.Errorf("list row %s: schedule %+v", r.ID, r.Schedule)
		}
	}
	rows := s.rows()
	if len(rows) != 1 || rows[0].CreatedBy != s.users["editor"].ID || rows[0].Type != "pages.page" {
		t.Fatalf("rows = %+v", rows)
	}
	id := rows[0].ID
	queued := s.jobRows()
	if len(queued) != 1 || queued[0].Dedupe != "schedule:"+strconv.FormatInt(id, 10) || queued[0].Payload != fmt.Sprintf(`{"id":%d}`, id) ||
		queued[0].RunAt != pubAt || queued[0].SiteID != s.s1.ID {
		t.Fatalf("queued = %+v, want one for schedule %d at %s", queued, id, pubAt)
	}

	// Again: the same row, its job moved.
	pubSent, pubAt = at(3)
	if rec := s.schedule("editor", "draft-own", map[string]any{"publishAt": pubSent, "languages": "this"}); rec.Code != 200 {
		t.Fatalf("reschedule = %d %s", rec.Code, rec.Body)
	}
	if rows := s.rows(); len(rows) != 1 || rows[0].ID != id {
		t.Fatalf("rows after reschedule = %+v", rows)
	}
	if queued := s.jobRows(); len(queued) != 1 || queued[0].RunAt != pubAt {
		t.Fatalf("queued after reschedule = %+v, want one at %s", queued, pubAt)
	}

	// An unpublish with the publish kept, then the publish cleared: the unpublish stays.
	unSent, unAt := at(5)
	if rec := s.schedule("editor", "draft-own", map[string]any{"unpublishAt": unSent}); rec.Code != 200 {
		t.Fatalf("unpublish with a pending publish = %d %s", rec.Code, rec.Body)
	}
	if e := s.entry("editor", "draft-own"); e.Schedule == nil || e.Schedule.PublishAt == nil || *e.Schedule.PublishAt != pubAt ||
		e.Schedule.UnpublishAt == nil || *e.Schedule.UnpublishAt != unAt {
		t.Fatalf("both = %+v", e.Schedule)
	}
	if rec := s.schedule("editor", "draft-own", map[string]any{"publishAt": nil}); rec.Code != 200 {
		t.Fatalf("clear publish = %d %s", rec.Code, rec.Body)
	}
	if e := s.entry("editor", "draft-own"); e.Schedule == nil || e.Schedule.PublishAt != nil || e.Schedule.UnpublishAt == nil {
		t.Fatalf("after clearing the publish = %+v", e.Schedule)
	}
	if queued := s.jobRows(); len(queued) != 1 || queued[0].RunAt != unAt {
		t.Fatalf("queued after clearing = %+v, want the unpublish's alone", queued)
	}

	// The times' limits and order.
	soon := time.Now().UTC().Add(30 * time.Second).Format(time.RFC3339)
	wantLocation(t, wantProblem(t, s.schedule("editor", "draft-other", map[string]any{"publishAt": soon}), 422, "invalid_schedule"), "/publishAt")
	late, _ := at(24 * 400)
	wantLocation(t, wantProblem(t, s.schedule("editor", "draft-other", map[string]any{"publishAt": late}), 422, "invalid_schedule"), "/publishAt")
	p1, _ := at(4)
	u1, _ := at(3)
	wantLocation(t, wantProblem(t, s.schedule("editor", "draft-other", map[string]any{"publishAt": p1, "unpublishAt": u1}), 422, "invalid_schedule"), "/unpublishAt")
	// Against a pending time the call leaves as it is: draft-own unpublishes at +5 h.
	pubSent, _ = at(6)
	wantLocation(t, wantProblem(t, s.schedule("editor", "draft-own", map[string]any{"publishAt": pubSent}), 422, "invalid_schedule"), "/unpublishAt")
	// An unpublish needs a live entry or a publish.
	wantLocation(t, wantProblem(t, s.schedule("editor", "draft-other", map[string]any{"unpublishAt": unSent}), 422, "not_published"), "/unpublishAt")
	if rec := s.schedule("editor", "pub-other", map[string]any{"unpublishAt": unSent}); rec.Code != 200 {
		t.Fatalf("unpublish a live entry = %d %s", rec.Code, rec.Body)
	}
	// A live entry without changes has nothing to publish.
	wantLocation(t, wantProblem(t, s.schedule("editor", "pub-own", map[string]any{"publishAt": p1}), 422, "nothing_to_publish"), "/publishAt")
	// A time that is not one is the request's own error.
	wantProblem(t, s.schedule("editor", "draft-other", map[string]any{"publishAt": "tomorrow"}), 400, "validation")
	if rows := s.rows(); len(rows) != 2 {
		t.Fatalf("rows = %+v, want the refused calls to write nothing", rows)
	}
	wantProblem(t, s.schedule("editor", "nope", map[string]any{"publishAt": p1}), 404, "not_found")
}

// A publish is refused while the draft has issues, its files' included, as publishing is.
func TestScheduleRefusedWithIssues(t *testing.T) {
	s := newSchedEnv(t, collPerms, mediaFields)
	s.seed()
	e := s.fc.entries["draft-own"]
	e.Issues = []module.FieldError{{Pointer: "/fields/title", Message: "required"}}
	s.fc.put(e)
	pub, _ := at(2)
	wantLocation(t, wantProblem(t, s.schedule("editor", "draft-own", map[string]any{"publishAt": pub}), 422, "invalid_entry"), "/fields/title")

	img := s.file(s.s1.ID, media.KindImage)
	s.put(module.Entry{ID: "p1", DocID: "d1", SiteID: s.s1.ID, Locale: "en", Slug: "p1", Status: "draft",
		Fields: raw(t, map[string]any{"title": "P"}), Blocks: raw(t, []any{imageBlock(img.PID, "")})})
	wantLocation(t, wantProblem(t, s.schedule("editor", "p1", map[string]any{"publishAt": pub}), 422, "invalid_entry"), "/blocks/0/data/image/alt")
	if rows, queued := s.rows(), s.jobRows(); len(rows) != 0 || len(queued) != 0 {
		t.Fatalf("rows %+v, queued %+v; want none", rows, queued)
	}
	// Clearing needs no clean draft.
	if rec := s.schedule("editor", "p1", map[string]any{"publishAt": nil}); rec.Code != 200 {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body)
	}
}

// Scheduling and cancelling need the type's publish permission.
func TestScheduleNeedsPublishPerm(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	pub, _ := at(2)
	for _, tc := range []struct {
		who  string
		want int
	}{{"author", 403}, {"deleter", 403}, {"clerk", 403}, {"other", 403}, {"editor", 200}, {"owner", 200}} {
		s.seed()
		if rec := s.schedule(tc.who, "draft-own", map[string]any{"publishAt": pub}); rec.Code != tc.want {
			t.Errorf("%s schedule = %d, want %d (%s)", tc.who, rec.Code, tc.want, rec.Body)
		}
		if rec := s.do("DELETE", s.path("/draft-own/schedule?action=publish"), nil, withCookie(s.cookies[tc.who])); rec.Code != tc.want {
			t.Errorf("%s unschedule = %d, want %d (%s)", tc.who, rec.Code, tc.want, rec.Body)
		}
	}
}

// With languages "all" every language of the document that has something to do gets the time; the rest are named.
func TestScheduleAllLanguagesSkips(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	langs := []module.LangState{
		{Locale: "en", ID: "a-en", Status: "draft"},
		{Locale: "uk", ID: "a-uk", Status: "published"},                // live, unchanged
		{Locale: "de", ID: "a-de", Status: "published", Changed: true}, // live with a newer draft
		{Locale: "pl", ID: "a-pl", Status: "draft"},                    // has issues
		{Locale: "fr", Status: "missing"},
	}
	for _, l := range langs[:4] {
		e := module.Entry{ID: l.ID, DocID: "a", SiteID: s.s1.ID, Locale: l.Locale, Slug: "a", Status: l.Status, Changed: l.Changed,
			Fields: json.RawMessage(`{"title":"A ` + l.Locale + `"}`), Languages: langs}
		if l.Locale == "pl" {
			e.Issues = []module.FieldError{{Pointer: "/fields/title", Message: "required"}}
		}
		s.put(e)
	}
	pubSent, pubAt := at(2)
	rec := s.schedule("editor", "a-en", map[string]any{"publishAt": pubSent, "languages": "all"})
	if rec.Code != 200 {
		t.Fatalf("schedule all = %d %s", rec.Code, rec.Body)
	}
	var res scheduleResult
	decode(t, rec, &res)
	got := map[string]string{}
	for _, e := range res.Entries {
		p := ""
		if e.Schedule != nil && e.Schedule.PublishAt != nil {
			p = *e.Schedule.PublishAt
		}
		got[e.ID] = p
	}
	if len(got) != 2 || got["a-en"] != pubAt || got["a-de"] != pubAt || res.Entries[0].ID != "a-en" {
		t.Fatalf("entries = %s", rec.Body)
	}
	skipped := map[string]string{}
	for _, k := range res.Skipped {
		skipped[k.ID+" "+k.Locale+" "+k.Action] = k.Reason
	}
	if len(skipped) != 2 || skipped["a-uk uk publish"] != "nothing_to_publish" || skipped["a-pl pl publish"] != "issues" {
		t.Fatalf("skipped = %+v", res.Skipped)
	}

	// An unpublish for all: the live ones and those with a pending publish; pl has neither.
	unSent, _ := at(5)
	decode(t, s.schedule("editor", "a-en", map[string]any{"unpublishAt": unSent, "languages": "all"}), &res)
	if len(res.Entries) != 3 || len(res.Skipped) != 1 || res.Skipped[0].ID != "a-pl" || res.Skipped[0].Reason != "not_live" ||
		res.Skipped[0].Action != "unpublish" {
		t.Fatalf("unpublish all = %+v", res)
	}
	if n := len(s.jobRows()); n != 5 {
		t.Fatalf("%d queued, want 5 (2 publishes, 3 unpublishes)", n)
	}
	// Clearing for all clears every language.
	decode(t, s.schedule("editor", "a-en", map[string]any{"publishAt": nil, "unpublishAt": nil, "languages": "all"}), &res)
	if rows, queued := s.rows(), s.jobRows(); len(rows) != 0 || len(queued) != 0 {
		t.Fatalf("after clearing all: rows %+v, queued %+v", rows, queued)
	}

	// With all, the named entry having nothing to do is a skip too: from the live unchanged uk the others still get
	// the publish, from the en draft the live ones still get the unpublish.
	sum := func(res scheduleResult) (string, map[string]string) {
		ids := ""
		for _, e := range res.Entries {
			ids += e.ID + ","
		}
		sk := map[string]string{}
		for _, k := range res.Skipped {
			sk[k.ID+" "+k.Action] = k.Reason
		}
		return ids, sk
	}
	res = scheduleResult{}
	rec = s.schedule("editor", "a-uk", map[string]any{"publishAt": pubSent, "languages": "all"})
	if rec.Code != 200 {
		t.Fatalf("publish all from a live unchanged language = %d %s", rec.Code, rec.Body)
	}
	decode(t, rec, &res)
	if ids, sk := sum(res); ids != "a-uk,a-en,a-de," || len(sk) != 2 || sk["a-uk publish"] != "nothing_to_publish" || sk["a-pl publish"] != "issues" {
		t.Fatalf("publish all from uk = %s", rec.Body)
	}
	decode(t, s.schedule("editor", "a-en", map[string]any{"publishAt": nil, "languages": "all"}), &res)
	res = scheduleResult{}
	rec = s.schedule("editor", "a-en", map[string]any{"unpublishAt": unSent, "languages": "all"})
	if rec.Code != 200 {
		t.Fatalf("unpublish all from a draft = %d %s", rec.Code, rec.Body)
	}
	decode(t, rec, &res)
	if ids, sk := sum(res); ids != "a-en,a-uk,a-de," || len(sk) != 2 || sk["a-en unpublish"] != "not_live" || sk["a-pl unpublish"] != "not_live" {
		t.Fatalf("unpublish all from en = %s", rec.Body)
	}
	if rows := s.rows(); len(rows) != 2 {
		t.Fatalf("rows = %+v, want the unpublishes of uk and de", rows)
	}
	// The named entry's problems and the order still refuse the call, and so does a call that would set nothing.
	wantLocation(t, wantProblem(t, s.schedule("editor", "a-pl", map[string]any{"publishAt": pubSent, "languages": "all"}), 422, "invalid_entry"), "/fields/title")
	early, _ := at(1)
	wantLocation(t, wantProblem(t, s.schedule("editor", "a-uk", map[string]any{"publishAt": pubSent, "unpublishAt": early, "languages": "all"}), 422, "invalid_schedule"), "/unpublishAt")
	wantLocation(t, wantProblem(t, s.schedule("editor", "draft-other", map[string]any{"unpublishAt": unSent, "languages": "all"}), 422, "not_published"), "/unpublishAt")
	wantLocation(t, wantProblem(t, s.schedule("editor", "pub-own", map[string]any{"publishAt": pubSent, "languages": "all"}), 422, "nothing_to_publish"), "/publishAt")
	if rows := s.rows(); len(rows) != 2 {
		t.Fatalf("rows after refused calls = %+v, want 2", rows)
	}
}

// Cancelling one action deletes its row and its waiting job and keeps the other; a failed one is dismissed the same way.
func TestUnscheduleCancelsJob(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	pubSent, _ := at(2)
	unSent, unAt := at(5)
	if rec := s.schedule("editor", "draft-own", map[string]any{"publishAt": pubSent, "unpublishAt": unSent}); rec.Code != 200 {
		t.Fatalf("schedule = %d %s", rec.Code, rec.Body)
	}
	ed := withCookie(s.cookies["editor"])
	rec := s.do("DELETE", s.path("/draft-own/schedule?action=publish"), nil, ed)
	if rec.Code != 200 {
		t.Fatalf("unschedule = %d %s", rec.Code, rec.Body)
	}
	var e schedEntry
	decode(t, rec, &e)
	if e.ID != "draft-own" || e.Schedule == nil || e.Schedule.PublishAt != nil || e.Schedule.UnpublishAt == nil || *e.Schedule.UnpublishAt != unAt {
		t.Fatalf("answer = %s", rec.Body)
	}
	rows := s.rows()
	if len(rows) != 1 || rows[0].Action != schedule.ActionUnpublish {
		t.Fatalf("rows = %+v", rows)
	}
	if queued := s.jobRows(); len(queued) != 1 || queued[0].Dedupe != "schedule:"+strconv.FormatInt(rows[0].ID, 10) {
		t.Fatalf("queued = %+v, want the unpublish's alone", queued)
	}
	// Nothing to cancel is fine.
	if rec := s.do("DELETE", s.path("/draft-own/schedule?action=publish"), nil, ed); rec.Code != 200 {
		t.Fatalf("again = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, s.do("DELETE", s.path("/draft-own/schedule?action=later"), nil, ed), 400, "validation")

	// A failed run shows as failed, not pending, until dismissed.
	if err := s.store.Fail(context.Background(), rows[0].ID, "the entry has 2 problems"); err != nil {
		t.Fatal(err)
	}
	got := s.entry("editor", "draft-own")
	if got.Schedule == nil || got.Schedule.UnpublishAt != nil || got.Schedule.Failed == nil || got.Schedule.Failed.Action != "unpublish" ||
		got.Schedule.Failed.Error != "the entry has 2 problems" || got.Schedule.Failed.At == "" {
		t.Fatalf("failed = %+v", got.Schedule)
	}
	if rec := s.do("DELETE", s.path("/draft-own/schedule?action=unpublish"), nil, ed); rec.Code != 200 {
		t.Fatalf("dismiss = %d %s", rec.Code, rec.Body)
	}
	if rows, queued := s.rows(), s.jobRows(); len(rows) != 0 || len(queued) != 0 {
		t.Fatalf("after dismiss: rows %+v, queued %+v", rows, queued)
	}
	if got := s.entry("editor", "draft-own"); got.Schedule != nil {
		t.Fatalf("schedule after all cancelled = %+v", got.Schedule)
	}
}

type scheduleRowOut struct {
	ID        int64   `json:"id"`
	Type      string  `json:"type"`
	TypeLabel string  `json:"typeLabel"`
	EntryID   string  `json:"entryId"`
	DocID     string  `json:"docId"`
	Locale    string  `json:"locale"`
	Title     string  `json:"title"`
	Action    string  `json:"action"`
	At        string  `json:"at"`
	ByID      int64   `json:"byId"`
	ByName    string  `json:"byName"`
	Failed    bool    `json:"failed"`
	Error     string  `json:"error"`
	FailedAt  *string `json:"failedAt"`
}

// postsPerms adds a type whose entries the editor may edit but not publish.
var postsPerms = append(append([]module.Permission{}, collPerms...),
	module.Permission{ID: "posts.edit", Label: "Edit posts", Group: "Posts", Defaults: []string{"editor"}},
	module.Permission{ID: "posts.publish", Label: "Publish posts", Group: "Posts"})

func postsDef(impl module.Collection) module.CollectionDef {
	return module.CollectionDef{
		Type: "posts.post", Label: "Posts", Section: "content", Order: 20, TitleField: "title",
		Perms:  module.CollectionPerms{Create: "posts.edit", Edit: "posts.edit", Publish: "posts.publish", Delete: "posts.edit"},
		Labels: module.CollectionLabels{Singular: "posts.singular"},
		Impl:   impl,
	}
}

// The site's schedules come by time, each with its entry and who set it, only of the types the person may publish.
func TestSchedulesListFiltersTypes(t *testing.T) {
	posts := newFakeColl()
	s := newSchedEnv(t, postsPerms, nil, postsDef(posts))
	s.seed()
	posts.put(module.Entry{ID: "post-1", DocID: "post", SiteID: s.s1.ID, Locale: "en", Slug: "hello", Status: "draft", Fields: json.RawMessage(`{"title":"Hello"}`)})
	pageSent, pageAt := at(3)
	postSent, postAt := at(2)
	if rec := s.schedule("editor", "draft-own", map[string]any{"publishAt": pageSent}); rec.Code != 200 {
		t.Fatalf("page = %d %s", rec.Code, rec.Body)
	}
	rec := s.do("PUT", fmt.Sprintf("/sites/%d/collections/posts.post/entries/post-1/schedule", s.s1.ID),
		map[string]any{"publishAt": postSent}, withCookie(s.cookies["owner"]))
	if rec.Code != 200 {
		t.Fatalf("post = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do("PUT", fmt.Sprintf("/sites/%d/collections/posts.post/entries/post-1/schedule", s.s1.ID),
		map[string]any{"publishAt": postSent}, withCookie(s.cookies["editor"])); rec.Code != 403 {
		t.Fatalf("editor schedules a post = %d, want 403", rec.Code)
	}
	list := func(who string) []scheduleRowOut {
		t.Helper()
		rec := s.do("GET", fmt.Sprintf("/sites/%d/schedules", s.s1.ID), nil, withCookie(s.cookies[who]))
		if rec.Code != 200 {
			t.Fatalf("list for %s = %d %s", who, rec.Code, rec.Body)
		}
		var out []scheduleRowOut
		decode(t, rec, &out)
		return out
	}
	got := list("owner")
	if len(got) != 2 || got[0].EntryID != "post-1" || got[1].EntryID != "draft-own" {
		t.Fatalf("owner list = %+v, want the post first (sooner)", got)
	}
	p := got[0]
	if p.Type != "posts.post" || p.TypeLabel != "posts.singular" || p.DocID != "post" || p.Locale != "en" || p.Title != "Hello" ||
		p.Action != "publish" || p.At != postAt || p.ByID != s.users["owner"].ID || p.ByName != "Name of owner@site.test" ||
		p.Failed || p.Error != "" || p.FailedAt != nil || p.ID == 0 {
		t.Errorf("post row = %+v", p)
	}
	if pg := got[1]; pg.TypeLabel != "Pages" || pg.Title != "T draft-own" || pg.At != pageAt || pg.ByName != "Name of editor@site.test" {
		t.Errorf("page row = %+v", pg)
	}
	if got := list("editor"); len(got) != 1 || got[0].EntryID != "draft-own" {
		t.Fatalf("editor list = %+v, want the page alone", got)
	}
	if got := list("author"); len(got) != 0 {
		t.Fatalf("author list = %+v, want none", got)
	}
	if err := s.store.Fail(context.Background(), got[1].ID, "boom"); err != nil { // the page's
		t.Fatal(err)
	}
	if got := list("editor"); !got[0].Failed || got[0].Error != "boom" || got[0].FailedAt == nil {
		t.Fatalf("failed row = %+v", got[0])
	}
	// Another site's schedules are not there.
	if rec := s.do("GET", fmt.Sprintf("/sites/%d/schedules", s.s2.ID), nil, withCookie(s.cookies["owner"])); rec.Code != 200 || rec.Body.String() != "[]\n" {
		t.Fatalf("site 2 list = %d %q", rec.Code, rec.Body)
	}
}

// The Content section has Scheduled while the site has a schedule the person may publish, with the failed count.
func TestManifestScheduledItem(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seed()
	item := func(m manifestOut) string {
		for _, sec := range m.Sections {
			for _, it := range sec.Items {
				if it.ID == "scheduled" {
					b := ""
					if it.Badge != nil {
						b = fmt.Sprintf(" %d %s %s", it.Badge.Count, it.Badge.Label, it.Badge.Route)
					}
					return sec.ID + " " + it.Label + " " + it.Route + b
				}
			}
		}
		return ""
	}
	if got := item(s.manifest("editor")); got != "" {
		t.Errorf("no schedules: item %q", got)
	}
	pub, _ := at(2)
	if rec := s.schedule("editor", "draft-own", map[string]any{"publishAt": pub}); rec.Code != 200 {
		t.Fatalf("schedule = %d %s", rec.Code, rec.Body)
	}
	if got, want := item(s.manifest("editor")), "content Scheduled /scheduled"; got != want {
		t.Errorf("editor item = %q, want %q", got, want)
	}
	if got := s.manifest("editor").items(); got != "content/pages.page,content/scheduled,media/media,site.look/menus,workspace/sites,workspace/tokens" {
		t.Errorf("editor items = %s", got)
	}
	if got := item(s.manifest("author")); got != "" {
		t.Errorf("author (no publish permission): item %q", got)
	}
	if err := s.store.Fail(context.Background(), s.rows()[0].ID, "boom"); err != nil {
		t.Fatal(err)
	}
	if got, want := item(s.manifest("editor")), "content Scheduled /scheduled 1 scheduled.failed /scheduled"; got != want {
		t.Errorf("editor item with a failed run = %q, want %q", got, want)
	}
	// A token never opens the screen.
	rec := s.do("GET", fmt.Sprintf("/sites/%d/manifest", s.s1.ID), nil, s.bearerOf(s.users["owner"], true))
	var m manifestOut
	decode(t, rec, &m)
	if got := item(m); rec.Code != 200 || got != "" {
		t.Errorf("token manifest = %d, item %q", rec.Code, got)
	}
}
