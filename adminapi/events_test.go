package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/settings"
)

// eventLog records every event of a bus.
type eventLog struct {
	mu  sync.Mutex
	got []events.Event
}

func (l *eventLog) bus() *events.Bus {
	b := events.New()
	b.Subscribe("*", 0, func(_ context.Context, e events.Event) {
		l.mu.Lock()
		l.got = append(l.got, e)
		l.mu.Unlock()
	})
	return b
}

// take returns the events seen so far and forgets them.
func (l *eventLog) take() []events.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.got
	l.got = nil
	return out
}

// content is take without the changes of schedules, which have tests of their own.
func (l *eventLog) content() []events.Event {
	return slices.DeleteFunc(l.take(), func(e events.Event) bool { return e.Name == events.SchedulesChanged })
}

func TestPublishOpEmits(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	c.put(module.Entry{ID: "p1", DocID: "doc-1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft", Fields: json.RawMessage(`{"title":"P"}`)})
	rec := c.do("POST", c.path("/p1/publish"), map[string]any{"version": "v1"}, withCookie(c.cookies["editor"]))
	if rec.Code != 200 {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body)
	}
	want := []events.Event{{Name: events.ContentPublished, SiteID: c.s1.ID, Type: "pages.page", Doc: "doc-1", Entry: "p1", Locale: "en", Version: "v2"}}
	if got := c.events.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
}

func TestFailedOpEmitsNothing(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	c.events.take()
	wantProblem(t, c.do("PUT", c.path("/draft-own"), putBody("draft-own", "stale"), ed), 409, "conflict")
	wantProblem(t, c.do("POST", c.path("/draft-own/publish"), map[string]any{"version": "stale"}, ed), 409, "conflict")
	wantProblem(t, c.do("DELETE", c.path("/draft-own?version=stale"), nil, ed), 409, "conflict")
	// A refused caller changes nothing either.
	wantProblem(t, c.do("POST", c.path("/draft-own/publish"), map[string]any{"version": "v1"}, withCookie(c.cookies["author"])), 403, "forbidden")
	if got := c.events.take(); len(got) != 0 {
		t.Errorf("failed operations emitted %+v", got)
	}
}

// Every write of an entry announces itself once, through the same helper.
func TestEntryOpsEmit(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	c.put(module.Entry{ID: "d1", DocID: "doc-d1", SiteID: c.s1.ID, Locale: "en", Slug: "d1", Status: "draft", Fields: json.RawMessage(`{"title":"D"}`)})
	c.put(module.Entry{ID: "l1", DocID: "doc-l1", SiteID: c.s1.ID, Locale: "en", Slug: "l1", Status: "published", Fields: json.RawMessage(`{"title":"L"}`)})
	c.put(module.Entry{ID: "tr", DocID: "doc-d1", SiteID: c.s1.ID, Locale: "uk", Slug: "tr", Status: "draft", Outdated: true, Fields: json.RawMessage(`{"title":"T"}`)})
	c.events.take()

	steps := []struct {
		name, method, path string
		body               any
		code               int
		want               events.Event
	}{
		{"create", "POST", c.path(""), map[string]any{"slug": "fresh", "fields": map[string]any{"title": "F"}}, 201,
			events.Event{Name: events.ContentSaved, Doc: "doc-new-0", Locale: "en", Version: "v2"}}, // the fake names the doc after the entry
		{"update", "PUT", c.path("/d1"), putBody("d1", "v1"), 200,
			events.Event{Name: events.ContentSaved, Doc: "doc-d1", Entry: "d1", Locale: "en", Version: "v3"}},
		{"unpublish", "POST", c.path("/l1/unpublish"), map[string]any{"version": "v1"}, 200,
			events.Event{Name: events.ContentUnpublished, Doc: "doc-l1", Entry: "l1", Locale: "en", Version: "v4"}},
		{"discard", "POST", c.path("/pub-own/discard"), map[string]any{"version": "v1"}, 200,
			events.Event{Name: events.ContentSaved, Entry: "pub-own", Locale: "en", Version: "v5"}},
		{"restore", "POST", c.path("/draft-own/restore"), map[string]any{"revision": 2, "version": "v1"}, 200,
			events.Event{Name: events.ContentSaved, Entry: "draft-own", Locale: "en", Version: "v6"}},
		{"translate", "POST", c.path("/d1/translations"), map[string]any{"locale": "de", "mode": "copy"}, 201,
			events.Event{Name: events.ContentSaved, Doc: "doc-d1", Locale: "de", Version: "v7"}},
		{"up-to-date", "POST", c.path("/tr/up-to-date"), map[string]any{"version": "v1", "sourceVersion": 5}, 200,
			events.Event{Name: events.ContentSaved, Doc: "doc-d1", Entry: "tr", Locale: "uk", Version: "v8"}},
		{"delete", "DELETE", c.path("/draft-other?version=v1"), nil, 200,
			events.Event{Name: events.ContentTrashed, Entry: "draft-other", Locale: "en", Version: "v1"}},
	}
	for _, s := range steps {
		rec := c.do(s.method, s.path, s.body, ed)
		if rec.Code != s.code {
			t.Fatalf("%s = %d %s", s.name, rec.Code, rec.Body)
		}
		got := c.events.take()
		if len(got) != 1 {
			t.Fatalf("%s emitted %d events %+v, want 1", s.name, len(got), got)
		}
		want := s.want
		want.SiteID, want.Type = c.s1.ID, "pages.page"
		// Ids made by the fake (create, translate) are not known up front.
		if s.name == "create" || s.name == "translate" {
			want.Entry = got[0].Entry
			if want.Entry == "" {
				t.Errorf("%s: no entry id in %+v", s.name, got[0])
			}
		}
		if !reflect.DeepEqual(got[0], want) {
			t.Errorf("%s event = %+v, want %+v", s.name, got[0], want)
		}
	}
}

func TestSettingsMenusSiteEmit(t *testing.T) {
	c := newCollEnv(t)
	own, ed := withCookie(c.cookies["owner"]), withCookie(c.cookies["editor"])
	c.events.take()
	sid := c.s1.ID
	check := func(what string, code int, got int, want events.Event) {
		t.Helper()
		if got != code {
			t.Fatalf("%s = %d", what, got)
		}
		evs := c.events.take()
		if len(evs) != 1 || evs[0] != want {
			t.Errorf("%s events = %+v, want exactly %+v", what, evs, want)
		}
	}
	rec := c.do("PUT", c.menuPath("header"), map[string]any{"items": []any{}}, ed)
	check("menus put", 200, rec.Code, events.Event{Name: events.MenusChanged, SiteID: sid})

	c.seed()
	c.events.take()
	rec = c.do("PUT", c.path("/home/menu"), map[string]any{"slot": "header"}, ed)
	check("entry menu put", 200, rec.Code, events.Event{Name: events.MenusChanged, SiteID: sid})

	// A refused write announces nothing.
	wantProblem(t, c.do("PUT", c.menuPath("sidebar"), map[string]any{"items": []any{}}, ed), 404, "not_found")
	if evs := c.events.take(); len(evs) != 0 {
		t.Errorf("refused writes emitted %+v", evs)
	}

	// Settings and sites: a site group names its site, an installation group has no site.
	s := newSettingsEnv(t)
	s.events.take()
	own = withCookie(s.owner)
	locales := fmt.Sprintf("/sites/%d/locales", s.s1.ID)
	check = func(what string, code int, got int, want events.Event) {
		t.Helper()
		if got != code {
			t.Fatalf("%s = %d", what, got)
		}
		if evs := s.events.take(); len(evs) != 1 || evs[0] != want {
			t.Errorf("%s events = %+v, want exactly %+v", what, evs, want)
		}
	}
	rec = s.do("POST", locales, map[string]any{"code": "uk"}, own)
	check("locale add", 201, rec.Code, events.Event{Name: events.SiteChanged, SiteID: s.s1.ID})
	rec = s.do("PUT", locales+"/uk", map[string]any{"hidden": true}, own)
	check("locale hide", 200, rec.Code, events.Event{Name: events.SiteChanged, SiteID: s.s1.ID})
	rec = s.do("POST", "/sites", map[string]any{"name": "New", "host": "new.localhost", "defaultLocale": "en", "theme": "default"}, own)
	if evs := s.events.take(); rec.Code != 201 || len(evs) != 1 || evs[0].Name != events.SiteChanged || evs[0].SiteID == 0 {
		t.Errorf("site create = %d, events %+v", rec.Code, evs)
	}
	wantProblem(t, s.do("POST", locales, map[string]any{"code": "x"}, own), 422, "invalid_locale")
	rec = s.do("PUT", s.siteURL+"/general", `{"name":"Renamed"}`, withCookie(s.admin))
	if evs := s.events.take(); rec.Code != 200 || len(evs) != 1 || evs[0] != (events.Event{Name: events.SettingsChanged, SiteID: s.s1.ID, Group: "general"}) {
		t.Errorf("settings put = %d, events %+v", rec.Code, evs)
	}
	if err := s.store.Define(module.SettingsGroup{ID: "global", Label: "Global", Scope: module.ScopeInstallation, Owner: true,
		Perm: settings.PermSettings, Schema: json.RawMessage(`{"type":"object","properties":{"k":{"type":"string"}}}`)}); err != nil {
		t.Fatal(err)
	}
	rec = s.do("PUT", s.siteURL+"/global", `{"k":"v"}`, withCookie(s.owner))
	if evs := s.events.take(); rec.Code != 200 || len(evs) != 1 || evs[0] != (events.Event{Name: events.SettingsChanged, Group: "global"}) {
		t.Errorf("installation settings put = %d, events %+v", rec.Code, evs)
	}
	wantProblem(t, s.do("PUT", s.siteURL+"/general", `{"name":""}`, withCookie(s.admin)), 422, "invalid_settings")
	wantProblem(t, s.do("PUT", s.siteURL+"/global", `{"k":"v"}`, withCookie(s.admin)), 403, "forbidden")
	if evs := s.events.take(); len(evs) != 0 {
		t.Errorf("refused settings writes emitted %+v", evs)
	}
}
