package adminapi

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

func TestAddLocaleErrors(t *testing.T) {
	var next error
	perms := append([]module.Permission{{ID: "site.settings", Label: "Settings", Group: "Site"}}, testPerms...)
	e := newEnvWith(t, "admin.example", perms, func(d *Deps) {
		d.AddLocale = func(context.Context, int64, string) error { return next }
	})
	s := e.site("one.localhost")
	e.user("owner@site.test", true)
	c := e.signIn("owner@site.test", goodPw)
	path := fmt.Sprintf("/sites/%d/locales", s.ID)
	for _, err := range []error{
		fmt.Errorf("site: %q: %w", "x", site.ErrInvalidLocale),
		fmt.Errorf("site: %q: %w", "uk", site.ErrLocaleExists),
		site.Refused(errors.New(`the page "Uk" is at /uk`)),
	} {
		next = err
		p := wantProblem(t, e.do("POST", path, map[string]string{"code": "uk"}, withCookie(c)), 422, "invalid_locale")
		wantLocation(t, p, "/code")
	}
	// Anything else is the server's failure: logged, 500, no detail.
	next = errors.New("disk I/O error")
	rec := e.do("POST", path, map[string]string{"code": "uk"}, withCookie(c))
	wantProblem(t, rec, 500, "internal")
	next = site.ErrNotFound
	wantProblem(t, e.do("POST", path, map[string]string{"code": "uk"}, withCookie(c)), 404, "not_found")
}

// TestCreateSitePrefixed: the URL mode is chosen at creation; unset means unprefixed; anything else is a field error.
func TestCreateSitePrefixed(t *testing.T) {
	s := newSettingsEnv(t)
	own := withCookie(s.owner)
	mode := func(body map[string]any) (int, SiteOut) {
		t.Helper()
		rec := s.do("POST", "/sites", body, own)
		var out SiteOut
		if rec.Code == 201 {
			decode(t, rec, &out)
		}
		return rec.Code, out
	}
	base := func(host string, extra map[string]any) map[string]any {
		m := map[string]any{"name": host, "host": host, "defaultLocale": "en", "theme": "default"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	if code, out := mode(base("a.localhost", map[string]any{"urlMode": "prefixed"})); code != 201 || out.URLMode != "prefixed" {
		t.Errorf("prefixed = %d %+v", code, out)
	}
	if code, out := mode(base("b.localhost", nil)); code != 201 || out.URLMode != "unprefixed" {
		t.Errorf("default = %d %+v", code, out)
	}
	if code, out := mode(base("c.localhost", map[string]any{"urlMode": "unprefixed"})); code != 201 || out.URLMode != "unprefixed" {
		t.Errorf("unprefixed = %d %+v", code, out)
	}
	// The enum of the schema refuses a stranger before the handler runs (400 validation, at the field).
	rec := s.do("POST", "/sites", base("d.localhost", map[string]any{"urlMode": "x"}), own)
	wantLocation(t, wantProblem(t, rec, 400, "validation"), "/urlMode")
	// The list shows the mode too.
	rec = s.do("GET", "/sites", nil, own)
	var list []SiteOut
	decode(t, rec, &list)
	for _, o := range list {
		if o.Host == "a.localhost" && o.URLMode != "prefixed" {
			t.Errorf("list: %+v", o)
		}
	}
}

// TestSiteURLModePut: the mode switches in Languages; it needs the settings permission and announces the change.
func TestSiteURLModePut(t *testing.T) {
	s := newSettingsEnv(t)
	path := fmt.Sprintf("/sites/%d/url-mode", s.s1.ID)
	s.events.take()

	rec := s.do("PUT", path, map[string]any{"urlMode": "prefixed"}, withCookie(s.admin))
	if rec.Code != 200 {
		t.Fatalf("admin PUT = %d %s", rec.Code, rec.Body)
	}
	var out SiteOut
	decode(t, rec, &out)
	if out.URLMode != "prefixed" || out.ID != s.s1.ID {
		t.Errorf("out = %+v", out)
	}
	if evs := s.events.take(); len(evs) != 1 || evs[0] != (events.Event{Name: events.SiteChanged, SiteID: s.s1.ID}) {
		t.Errorf("events = %+v", evs)
	}
	if got, err := s.sites.ByID(context.Background(), s.s1.ID); err != nil || got.URLMode != site.URLPrefixed {
		t.Errorf("stored = %q, %v", got.URLMode, err)
	}

	// A token with the settings grant passes; back to unprefixed.
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	rec = s.do("PUT", path, map[string]any{"urlMode": "unprefixed"}, s.bearerOf(owner, true))
	if rec.Code != 200 {
		t.Fatalf("token PUT = %d %s", rec.Code, rec.Body)
	}
	decode(t, rec, &out)
	if out.URLMode != "unprefixed" {
		t.Errorf("token out = %+v", out)
	}

	// Refusals change nothing and announce nothing.
	s.events.take()
	wantProblem(t, s.do("PUT", path, map[string]any{"urlMode": "prefixed"}, withCookie(s.editor)), 403, "forbidden")
	wantProblem(t, s.do("PUT", path, map[string]any{"urlMode": "prefixed"}, s.bearerOf(owner, false)), 403, "token_forbidden")
	wantLocation(t, wantProblem(t, s.do("PUT", path, map[string]any{"urlMode": "x"}, withCookie(s.admin)), 400, "validation"), "/urlMode")
	if evs := s.events.take(); len(evs) != 0 {
		t.Errorf("refused writes announced %+v", evs)
	}
	if got, _ := s.sites.ByID(context.Background(), s.s1.ID); got.URLMode != site.URLUnprefixed {
		t.Errorf("mode after refusals = %q", got.URLMode)
	}
}
