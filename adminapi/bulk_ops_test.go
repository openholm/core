package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"testing"

	"openholm.com/core/auth"
	"openholm.com/core/events"
	"openholm.com/core/module"
)

type bulkItem struct {
	ID      string     `json:"id"`
	DocID   string     `json:"docId"`
	Locale  string     `json:"locale"`
	Title   string     `json:"title"`
	Live    bool       `json:"live"`
	Outcome string     `json:"outcome"`
	Reason  string     `json:"reason"`
	Issues  []IssueOut `json:"issues"`
}

type bulkResult struct {
	Items    []bulkItem `json:"items"`
	TrashIDs []string   `json:"trashIds"`
}

func (s *schedEnv) bulk(who string, body map[string]any) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.do("POST", s.path("/bulk"), body, withCookie(s.cookies[who]))
}

// bulkOK posts a bulk call that must answer 200 and returns its items by id.
func (s *schedEnv) bulkOK(who string, body map[string]any) (bulkResult, map[string]bulkItem) {
	s.t.Helper()
	rec := s.bulk(who, body)
	if rec.Code != 200 {
		s.t.Fatalf("bulk %v = %d %s", body["action"], rec.Code, rec.Body)
	}
	var res bulkResult
	decode(s.t, rec, &res)
	by := map[string]bulkItem{}
	for _, it := range res.Items {
		if _, dup := by[it.ID]; dup {
			s.t.Fatalf("item %s twice in %s", it.ID, rec.Body)
		}
		by[it.ID] = it
	}
	return res, by
}

// items is the items list of a bulk body: id, version pairs.
func items(pairs ...string) []map[string]any {
	out := []map[string]any{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, map[string]any{"id": pairs[i], "version": pairs[i+1]})
	}
	return out
}

func wantItem(t *testing.T, by map[string]bulkItem, id, outcome, reason string) bulkItem {
	t.Helper()
	it, ok := by[id]
	if !ok {
		t.Fatalf("no item %s in %+v", id, by)
	}
	if it.Outcome != outcome || it.Reason != reason {
		t.Errorf("%s = %s %q, want %s %q", id, it.Outcome, it.Reason, outcome, reason)
	}
	return it
}

var titleIssue = []module.FieldError{{Pointer: "/fields/title", Message: "required"}}

// seedBulk is seed with draft-own given a problem and pub-other changed since it went live.
func (s *schedEnv) seedBulk() {
	s.seed()
	e := s.fc.entries["draft-own"]
	e.Issues = titleIssue
	s.fc.put(e)
	e = s.fc.entries["pub-other"]
	e.Changed = true
	s.fc.put(e)
	s.events.take()
}

// putDoc stores a document in several languages: each entry's id is doc-locale, its status as given.
func (s *schedEnv) putDoc(doc, slug string, statuses map[string]string) {
	s.t.Helper()
	var langs []module.LangState
	for _, loc := range []string{"en", "uk", "de"} {
		if st, ok := statuses[loc]; ok {
			langs = append(langs, module.LangState{Locale: loc, ID: doc + "-" + loc, Status: st})
		}
	}
	for _, l := range langs {
		s.put(module.Entry{ID: l.ID, DocID: doc, SiteID: s.s1.ID, Locale: l.Locale, Slug: slug, Status: l.Status,
			Fields: json.RawMessage(`{"title":"` + doc + ` ` + l.Locale + `"}`), Languages: langs})
	}
}

// check: true answers what a run would do and writes nothing: no entry, event, schedule, job or trash row.
func TestBulkCheckChangesNothing(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	before := map[string]module.Entry{}
	for id, e := range s.fc.entries {
		before[id] = e
	}

	_, by := s.bulkOK("editor", map[string]any{"action": "publish", "check": true, "languages": "this",
		"items": items("draft-own", "v1", "draft-other", "v1", "pub-own", "v1", "pub-other", "v1", "nope", "v1")})
	if it := wantItem(t, by, "draft-own", "failed", "has problems"); len(it.Issues) != 1 || it.Issues[0].Pointer != "/fields/title" {
		t.Errorf("draft-own issues = %+v", it.Issues)
	}
	if it := wantItem(t, by, "draft-other", "ready", ""); it.Title != "T draft-other" || it.Locale != "en" || it.Live || it.Issues == nil {
		t.Errorf("draft-other = %+v", it)
	}
	if it := wantItem(t, by, "pub-own", "skipped", "already live"); !it.Live {
		t.Errorf("pub-own not live: %+v", it)
	}
	wantItem(t, by, "pub-other", "ready", "")
	wantItem(t, by, "nope", "failed", "not found")

	_, by = s.bulkOK("editor", map[string]any{"action": "unpublish", "check": true, "items": items("pub-own", "v1", "draft-other", "v1")})
	wantItem(t, by, "pub-own", "ready", "")
	wantItem(t, by, "draft-other", "skipped", "not live")

	pubSent, _ := at(2)
	_, by = s.bulkOK("editor", map[string]any{"action": "schedule", "check": true, "publishAt": pubSent,
		"items": items("draft-other", "v1", "draft-own", "v1", "pub-own", "v1")})
	wantItem(t, by, "draft-other", "ready", "")
	wantItem(t, by, "draft-own", "failed", "has problems")
	wantItem(t, by, "pub-own", "skipped", "already live")

	res, by := s.bulkOK("editor", map[string]any{"action": "trash", "check": true, "items": items("draft-other", "v1", "home", "v1")})
	wantItem(t, by, "draft-other", "ready", "")
	wantItem(t, by, "home", "skipped", "this page can't be deleted")
	if res.TrashIDs == nil || len(res.TrashIDs) != 0 {
		t.Errorf("check trash ids = %v, want []", res.TrashIDs)
	}

	if !reflect.DeepEqual(before, s.fc.entries) {
		t.Error("a check changed entries")
	}
	if got := s.events.take(); len(got) != 0 {
		t.Errorf("a check announced %+v", got)
	}
	if rows := s.rows(); len(rows) != 0 {
		t.Errorf("a check scheduled %+v", rows)
	}
	if q := s.jobRows(); len(q) != 0 {
		t.Errorf("a check queued %+v", q)
	}
	if len(s.fc.trash) != 0 {
		t.Errorf("a check trashed %+v", s.fc.trash)
	}
}

// One item with problems fails; the others are published as entries-publish does, with the event and the drop of
// a pending scheduled publish.
func TestBulkPublishPartial(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	pubSent, _ := at(2)
	if rec := s.schedule("editor", "draft-other", map[string]any{"publishAt": pubSent}); rec.Code != 200 {
		t.Fatalf("schedule = %d %s", rec.Code, rec.Body)
	}
	_, by := s.bulkOK("editor", map[string]any{"action": "publish", "languages": "this",
		"items": items("draft-own", "v1", "draft-other", "v1", "pub-other", "v1", "pub-own", "v1")})
	if it := wantItem(t, by, "draft-own", "failed", "has problems"); len(it.Issues) != 1 || it.Issues[0].Message != "required" {
		t.Errorf("draft-own issues = %+v", it.Issues)
	}
	wantItem(t, by, "draft-other", "done", "")
	wantItem(t, by, "pub-other", "done", "")
	wantItem(t, by, "pub-own", "skipped", "already live")

	if s.fc.entries["draft-own"].Status != "draft" || s.fc.entries["draft-other"].Status != "published" || s.fc.entries["pub-other"].Changed {
		t.Errorf("entries after = %+v", s.fc.entries)
	}
	got := s.events.content()
	if len(got) != 2 || got[0].Name != events.ContentPublished || got[0].Entry != "draft-other" || got[1].Entry != "pub-other" {
		t.Errorf("events = %+v, want content.published for draft-other and pub-other", got)
	}
	if rows := s.rows(); len(rows) != 0 {
		t.Errorf("the schedule of a published entry stayed: %+v", rows)
	}

	// Without the publish permission every item fails on its own; the call itself is allowed.
	_, by = s.bulkOK("author", map[string]any{"action": "publish", "items": items("draft-own", "v1")})
	wantItem(t, by, "draft-own", "failed", "needs the publish permission")
}

// A stale version fails that item alone ("changed meanwhile"), for every action.
func TestBulkStaleVersionFails(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	s.putDoc("about", "about", map[string]string{"en": "draft"})
	_, by := s.bulkOK("editor", map[string]any{"action": "publish", "items": items("draft-other", "old", "pub-other", "v1")})
	wantItem(t, by, "draft-other", "failed", "changed meanwhile")
	wantItem(t, by, "pub-other", "done", "")
	if s.fc.entries["draft-other"].Status != "draft" {
		t.Error("a stale item was published")
	}

	_, by = s.bulkOK("editor", map[string]any{"action": "unpublish", "items": items("pub-own", "old")})
	wantItem(t, by, "pub-own", "failed", "changed meanwhile")

	pubSent, _ := at(2)
	_, by = s.bulkOK("editor", map[string]any{"action": "schedule", "publishAt": pubSent, "items": items("draft-other", "old")})
	wantItem(t, by, "draft-other", "failed", "changed meanwhile")

	_, by = s.bulkOK("editor", map[string]any{"action": "trash", "items": items("about-en", "old")})
	wantItem(t, by, "about-en", "failed", "changed meanwhile")
	if _, ok := s.fc.entries["about-en"]; !ok {
		t.Error("a stale item went to the trash")
	}
	if rows := s.rows(); len(rows) != 0 {
		t.Errorf("a stale item was scheduled: %+v", rows)
	}
}

// languages: all takes every language of the selected documents, each once; the ones with nothing to do are skipped.
func TestBulkUnpublishAllLanguages(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	s.putDoc("about", "about", map[string]string{"en": "published", "uk": "published", "de": "draft"})
	s.events.take()
	res, by := s.bulkOK("editor", map[string]any{"action": "unpublish", "languages": "all",
		"items": items("about-en", "v1", "about-uk", "v1", "pub-own", "v1")})
	if len(res.Items) != 4 {
		t.Fatalf("items = %+v, want 4", res.Items)
	}
	wantItem(t, by, "about-en", "done", "")
	if it := wantItem(t, by, "about-uk", "done", ""); it.DocID != "about" || it.Locale != "uk" || !it.Live {
		t.Errorf("about-uk = %+v", it)
	}
	wantItem(t, by, "about-de", "skipped", "not live")
	wantItem(t, by, "pub-own", "done", "")
	for _, id := range []string{"about-en", "about-uk", "pub-own"} {
		if s.fc.entries[id].Status != "draft" {
			t.Errorf("%s still live", id)
		}
	}
	if got := s.events.take(); len(got) != 3 || got[0].Name != events.ContentUnpublished {
		t.Errorf("events = %+v, want 3 content.unpublished", got)
	}

	// this: the selected entry alone.
	s.putDoc("team", "team", map[string]string{"en": "published", "uk": "published"})
	res, _ = s.bulkOK("editor", map[string]any{"action": "unpublish", "languages": "this", "items": items("team-en", "v1")})
	if len(res.Items) != 1 || s.fc.entries["team-uk"].Status != "published" {
		t.Errorf("this = %+v, team-uk %s", res.Items, s.fc.entries["team-uk"].Status)
	}
}

// The home document is never trashed; a live one needs the publish permission; trash needs the delete permission.
func TestBulkTrashSkipsHome(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	s.putDoc("about", "about", map[string]string{"en": "draft"})
	s.putDoc("team", "team", map[string]string{"en": "published"})
	home := s.fc.entries["home"]
	home.DocID = "home"
	s.fc.put(home)

	_, by := s.bulkOK("author", map[string]any{"action": "trash", "items": items("about-en", "v1")})
	wantItem(t, by, "about-en", "failed", "needs the delete permission")

	_, by = s.bulkOK("deleter", map[string]any{"action": "trash", "items": items("team-en", "v1", "about-en", "v1")})
	wantItem(t, by, "team-en", "failed", "needs the publish permission")
	wantItem(t, by, "about-en", "done", "")

	_, by = s.bulkOK("editor", map[string]any{"action": "trash", "items": items("home", "v1", "team-en", "v1")})
	wantItem(t, by, "home", "skipped", "this page can't be deleted")
	wantItem(t, by, "team-en", "done", "")
	if _, ok := s.fc.entries["home"]; !ok {
		t.Error("the home went to the trash")
	}

	// A token that may publish reaches the call, but never holds a delete permission: trash stays in the browser.
	_, secret, err := s.auth.CreateAccessToken(context.Background(),
		auth.NewAccessToken{UserID: s.users["editor"].ID, Name: "bulk", AllSites: true, MayPublish: true})
	if err != nil {
		t.Fatal(err)
	}
	s.putDoc("jobs", "jobs", map[string]string{"en": "draft"})
	rec := s.do("POST", s.path("/bulk"), map[string]any{"action": "trash", "items": items("jobs-en", "v1")},
		withHeader("Authorization", "Bearer "+secret))
	var res bulkResult
	decode(t, rec, &res)
	if rec.Code != 200 || len(res.Items) != 1 || res.Items[0].Reason != "needs the delete permission" {
		t.Errorf("token trash = %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.fc.entries["jobs-en"]; !ok {
		t.Error("a token moved an entry to the trash")
	}
}

// Trash moves whole documents, one trash id each, whatever languages says; every language is an item.
func TestBulkTrashReturnsIds(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	s.putDoc("about", "about", map[string]string{"en": "published", "uk": "draft"})
	s.putDoc("team", "team", map[string]string{"en": "draft"})
	s.events.take()
	res, by := s.bulkOK("editor", map[string]any{"action": "trash", "languages": "this",
		"items": items("about-en", "v1", "team-en", "v1", "about-uk", "v1")})
	if fmt.Sprint(res.TrashIDs) != "[trash-about trash-team]" {
		t.Errorf("trash ids = %v", res.TrashIDs)
	}
	if len(res.Items) != 3 {
		t.Errorf("items = %+v, want 3", res.Items)
	}
	if it := wantItem(t, by, "about-en", "done", ""); !it.Live {
		t.Errorf("about-en = %+v", it)
	}
	wantItem(t, by, "about-uk", "done", "")
	wantItem(t, by, "team-en", "done", "")
	for _, id := range []string{"about-en", "about-uk", "team-en"} {
		if _, ok := s.fc.entries[id]; ok {
			t.Errorf("%s survived", id)
		}
	}
	got := s.events.take()
	if len(got) != 3 || got[0].Name != events.ContentTrashed {
		t.Errorf("events = %+v, want 3 content.trashed", got)
	}
}

// A document its collection reports in use is not trashed: the item fails as used on pages.
func TestBulkTrashInUse(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	s.putDoc("team", "team", map[string]string{"en": "draft"})
	s.fc.err = module.InUseError{Uses: []module.DocUse{{Type: "pages.page", Doc: "d1", Entry: "e1", Locale: "en", Title: "Home"}}}
	_, by := s.bulkOK("editor", map[string]any{"action": "trash", "languages": "this", "items": items("team-en", "v1")})
	wantItem(t, by, "team-en", "failed", "used on pages")
}

// schedule sets the times on each entry as entries-schedule does with one language, with a job each.
func TestBulkSchedule(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	s.putDoc("about", "about", map[string]string{"en": "draft", "uk": "draft"})
	pubSent, pubAt := at(2)
	res, by := s.bulkOK("editor", map[string]any{"action": "schedule", "publishAt": pubSent, "languages": "all",
		"items": items("draft-other", "v1", "draft-own", "v1", "pub-own", "v1", "about-en", "v1")})
	if len(res.Items) != 5 {
		t.Fatalf("items = %+v, want 5", res.Items)
	}
	wantItem(t, by, "draft-other", "done", "")
	if it := wantItem(t, by, "draft-own", "failed", "has problems"); len(it.Issues) != 1 {
		t.Errorf("draft-own issues = %+v", it.Issues)
	}
	wantItem(t, by, "pub-own", "skipped", "already live")
	wantItem(t, by, "about-en", "done", "")
	wantItem(t, by, "about-uk", "done", "")
	rows := s.rows()
	if len(rows) != 3 {
		t.Fatalf("rows = %+v, want 3", rows)
	}
	for _, r := range rows {
		if r.At.UTC().Format(timeLayout) != pubAt || r.CreatedBy != s.users["editor"].ID {
			t.Errorf("row = %+v, want at %s", r, pubAt)
		}
	}
	if q := s.jobRows(); len(q) != 3 {
		t.Errorf("queued = %+v, want 3", q)
	}

	// An unpublish of a draft with no publish pending has nothing to do; the times are checked once for the call.
	unSent, _ := at(3)
	_, by = s.bulkOK("editor", map[string]any{"action": "schedule", "unpublishAt": unSent, "items": items("draft-own", "v1")})
	wantItem(t, by, "draft-own", "skipped", "not live")
	soon := "2020-01-01T00:00:00Z"
	wantLocation(t, wantProblem(t, s.bulk("editor", map[string]any{"action": "schedule", "publishAt": soon, "items": items("draft-other", "v1")}),
		422, "invalid_schedule"), "/publishAt")
	wantLocation(t, wantProblem(t, s.bulk("editor", map[string]any{"action": "schedule", "items": items("draft-other", "v1")}),
		422, "invalid_schedule"), "/publishAt")
}

// A call takes 1 to 200 items.
func TestBulkLimit(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	many := make([]map[string]any, 201)
	for i := range many {
		many[i] = map[string]any{"id": "draft-other", "version": "v1"}
	}
	for _, list := range [][]map[string]any{many, {}} {
		wantLocation(t, wantProblem(t, s.bulk("editor", map[string]any{"action": "unpublish", "items": list}), 422, "invalid_items"), "/items")
	}
	if rec := s.bulk("editor", map[string]any{"action": "unpublish", "items": many[:200]}); rec.Code != 200 {
		t.Errorf("200 items = %d %s", rec.Code, rec.Body)
	}
	// Someone who cannot see the type cannot call it.
	if rec := s.bulk("clerk", map[string]any{"action": "unpublish", "items": items("pub-own", "v1")}); rec.Code != 403 {
		t.Errorf("clerk = %d %s, want 403", rec.Code, rec.Body)
	}
}

// A schedule store that cannot be read fails the items it touches; the call still answers each item, never a bare 500.
func TestBulkScheduleReadFailure(t *testing.T) {
	s := newSchedEnv(t, collPerms, nil)
	s.seedBulk()
	if _, err := s.db.ExecContext(context.Background(), "DROP TABLE core_schedules"); err != nil {
		t.Fatal(err)
	}
	pubSent, _ := at(2)
	res, by := s.bulkOK("editor", map[string]any{"action": "schedule", "publishAt": pubSent,
		"items": items("draft-other", "v1", "pub-other", "v1")})
	if len(res.Items) != 2 {
		t.Fatalf("items = %+v, want 2", res.Items)
	}
	wantItem(t, by, "draft-other", "failed", "could not be done")
	wantItem(t, by, "pub-other", "failed", "could not be done")
}
