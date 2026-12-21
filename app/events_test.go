package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"openholm.com/core/config"
	"openholm.com/core/events"
	"openholm.com/core/module"
)

func TestRegistrarSubscribeErrors(t *testing.T) {
	quietLogs(t)
	h := func(context.Context, events.Event) {}
	cases := map[string]struct {
		fn   func(r module.Registrar)
		want string
	}{
		"alternation": {func(r module.Registrar) { r.Subscribe("content.saved|content.deleted", 0, h) }, "invalid event pattern"},
		"empty":       {func(r module.Registrar) { r.Subscribe("", 0, h) }, "invalid event pattern"},
		"nil handler": {func(r module.Registrar) { r.Subscribe("content.*", 0, nil) }, "nil handler"},
	}
	for name, c := range cases {
		cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
		_, err := New(context.Background(), cfg, regMod{"m", c.fn})
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), `module "m"`) {
			t.Errorf("%s: err = %v, want module m and %q", name, err, c.want)
		}
	}
}

// A module hears what another module publishes, and what the admin API announces.
func TestEventsReachModules(t *testing.T) {
	var mu sync.Mutex
	var got []events.Event
	var pub func(context.Context, events.Event)
	listener := regMod{"listener", func(r module.Registrar) {
		pub = r.Publish
		r.Subscribe("settings.*", 0, func(_ context.Context, e events.Event) {
			mu.Lock()
			got = append(got, e)
			mu.Unlock()
		})
	}}
	a, _, _ := newAppAdmin(t, "admin.localhost", listener)
	ctx := context.Background()
	s := createSite(t, a, "t.localhost", "t")

	pub(ctx, events.Event{Name: events.SettingsChanged, SiteID: 9, Group: "x"})
	pub(ctx, events.Event{Name: events.ContentSaved}) // not matched by settings.*

	owner, err := a.auth.CreateUser(ctx, "o@site.test", "Owner", "correct horse battery", true)
	if err != nil {
		t.Fatal(err)
	}
	token, err := a.auth.NewSession(ctx, owner.ID, "test", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/v1/sites/%d/settings/general", s.ID), strings.NewReader(`{"name":"Renamed"}`))
	req.Host = "admin.localhost"
	req.Header.Set("X-Openholm", "1")
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "openholm_session", Value: token})
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("PUT general = %d %s", rec.Code, rec.Body)
	}

	want := []events.Event{
		{Name: events.SettingsChanged, SiteID: 9, Group: "x"},
		{Name: events.SettingsChanged, SiteID: s.ID, Group: "general"},
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("events = %+v, want %+v", got, want)
	}
}

// A module's own event (forms.submitted) keeps the cached fragments; a core event that changes public output drops them.
func TestModuleEventKeepsFragments(t *testing.T) {
	a, m, siteID := newCacheApp(t)
	ctx := context.Background()
	get(a, "t.localhost", "/f/one")
	if m.footerRuns != 1 {
		t.Fatalf("footer runs = %d", m.footerRuns)
	}
	a.events.Publish(ctx, events.Event{Name: "forms.submitted", SiteID: siteID, Module: "forms"})
	get(a, "t.localhost", "/f/two")
	if m.footerRuns != 1 {
		t.Errorf("forms.submitted dropped the fragment (footer runs %d)", m.footerRuns)
	}
	a.events.Publish(ctx, events.Event{Name: events.ContentPublished, SiteID: siteID, Type: "pages.page", Doc: "x"})
	get(a, "t.localhost", "/f/three")
	if m.footerRuns != 2 {
		t.Errorf("content.published kept the fragment (footer runs %d)", m.footerRuns)
	}
}

// cache.drop drops the pages tagged with the event's tag: the event's site only, or every site for site 0.
func TestCacheDropEventDropsTaggedPages(t *testing.T) {
	a, m, siteID := newCacheApp(t)
	logs := quietLogs(t) // after the app: building it sets the default logger
	createSite(t, a, "u.localhost", "t")
	ctx := context.Background()
	fill := func() {
		get(a, "t.localhost", "/rel/app")
		get(a, "t.localhost", "/rel/extension")
		get(a, "u.localhost", "/rel/app")
	}
	// renders counts every run of the handler on either host.
	check := func(step string, wantAppT, wantExtT, wantAppU int) {
		t.Helper()
		before := m.renders["/rel/app"]
		get(a, "t.localhost", "/rel/app")
		appT := m.renders["/rel/app"] - before
		before = m.renders["/rel/extension"]
		get(a, "t.localhost", "/rel/extension")
		extT := m.renders["/rel/extension"] - before
		before = m.renders["/rel/app"]
		get(a, "u.localhost", "/rel/app")
		appU := m.renders["/rel/app"] - before
		if appT != wantAppT || extT != wantExtT || appU != wantAppU {
			t.Errorf("%s: re-renders (app@t, extension@t, app@u) = %d %d %d, want %d %d %d",
				step, appT, extT, appU, wantAppT, wantExtT, wantAppU)
		}
	}

	fill()
	a.events.Publish(ctx, events.Event{Name: events.CacheDrop, SiteID: siteID, Tag: "releases:app"})
	check("site 1", 1, 0, 0)

	fill()
	a.events.Publish(ctx, events.Event{Name: events.CacheDrop, SiteID: 0, Tag: "releases:app"})
	check("site 0", 1, 0, 1)

	fill()
	a.events.Publish(ctx, events.Event{Name: events.CacheDrop, SiteID: siteID})
	a.events.Publish(ctx, events.Event{Name: events.CacheDrop, SiteID: 0})
	check("no tag", 0, 0, 0)
	if n := strings.Count(logs.String(), "cache.drop without a tag"); n != 1 {
		t.Errorf("cache.drop without a tag logged %d times, want once:\n%s", n, logs)
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("cache.drop without a tag not logged at warn:\n%s", logs)
	}
}

// cache.drop also drops every cached fragment.
func TestCacheDropEventDropsFragments(t *testing.T) {
	a, m, siteID := newCacheApp(t)
	get(a, "t.localhost", "/f/one")
	a.events.Publish(context.Background(), events.Event{Name: events.CacheDrop, SiteID: siteID, Tag: "releases:app"})
	get(a, "t.localhost", "/f/two")
	if m.footerRuns != 2 {
		t.Errorf("footer runs = %d, want 2 (cache.drop keeps the fragment)", m.footerRuns)
	}
}
