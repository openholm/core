package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"openholm.com/core/module"
	"openholm.com/core/preview"
	"openholm.com/core/site"
)

func TestLocaleRoutingReachesModulesAndView(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	s := createSite(t, a, "t.localhost", "t")
	ctx := context.Background()
	if err := a.AddLocale(ctx, s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	if rec := get(a, "t.localhost", "/uk/hello"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "lang uk") {
		t.Errorf("/uk/hello = %d %q, want 200 in uk", rec.Code, rec.Body.String())
	}
	if rec := get(a, "t.localhost", "/hello"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "lang en") {
		t.Errorf("/hello = %d %q, want 200 in en", rec.Code, rec.Body.String())
	}
	if rec := get(a, "t.localhost", "/en/hello?a=1"); rec.Code != 301 || rec.Header().Get("Location") != "/hello?a=1" {
		t.Errorf("/en/hello = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := get(a, "t.localhost", "/fr/hello"); rec.Code != 404 || !strings.Contains(rec.Body.String(), "no such page") {
		t.Errorf("/fr/hello = %d %q, want the theme 404", rec.Code, rec.Body.String())
	}
	// Forced 404s render the theme's 404 page too.
	if rec := get(a, "t.localhost", "/hello?locale=uk"); rec.Code != 404 || !strings.Contains(rec.Body.String(), "no such page") {
		t.Errorf("?locale = %d %q, want the theme 404", rec.Code, rec.Body.String())
	}
	// An encoded slash is no prefix; the core's paths have no language copies.
	for _, p := range []string{"/uk%2Fhello", "/uk/_openholm/bridge.js", "/uk/admin"} {
		if rec := get(a, "t.localhost", p); rec.Code != 404 || !strings.Contains(rec.Body.String(), "no such page") {
			t.Errorf("%s = %d %q, want the theme 404", p, rec.Code, rec.Body.String())
		}
	}
	// The core's own paths still work, as do health and the TLS check.
	if rec := get(a, "t.localhost", "/_openholm/bridge.js"); rec.Code != 200 {
		t.Errorf("bridge = %d", rec.Code)
	}
	if rec := get(a, "nope.example", "/_health"); rec.Code != 200 {
		t.Errorf("health = %d", rec.Code)
	}
	if rec := get(a, "nope.example", "/_tls/check?domain=t.localhost"); rec.Code != 200 {
		t.Errorf("tls check = %d", rec.Code)
	}
}

func TestHiddenLocaleSkipsFallbacks(t *testing.T) {
	var ran []string
	a, _, _ := newApp(t, fallbackMod(&ran))
	s := createSite(t, a, "t.localhost", "t")
	ctx := context.Background()
	if err := a.AddLocale(ctx, s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	if err := a.Sites().SetLocaleHidden(ctx, s.ID, "uk", true); err != nil {
		t.Fatal(err)
	}
	if rec := get(a, "t.localhost", "/uk/y"); rec.Code != 404 || !strings.Contains(rec.Body.String(), "no such page") {
		t.Errorf("/uk/y = %d %q, want the theme 404", rec.Code, rec.Body.String())
	}
	if len(ran) != 0 {
		t.Errorf("fallbacks ran for a hidden language: %v", ran)
	}
}

func TestNonPrimaryHostKeepsPreview(t *testing.T) {
	e := newPreviewEnv(t, false)
	ctx := context.Background()
	if err := e.a.Sites().AddHost(ctx, e.s1.ID, "new.localhost"); err != nil {
		t.Fatal(err)
	}
	if err := e.a.Sites().SetPrimaryHost(ctx, e.s1.ID, "new.localhost"); err != nil {
		t.Fatal(err)
	}
	rec := get(e.a, "one.localhost:8080", "/n/n1?x=1")
	if rec.Code != 301 || rec.Header().Get("Location") != "http://new.localhost:8080/n/n1?x=1" {
		t.Errorf("old host = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	raw := e.token(t, e.s1.ID, "n1", preview.KindPanel, time.Hour)
	if rec := get(e.a, "one.localhost:8080", "/_preview/"+raw); rec.Code != 200 {
		t.Errorf("preview on the old host = %d, want 200", rec.Code)
	}
}

func TestPreviewRendersInTheEntryLocale(t *testing.T) {
	e := newPreviewEnv(t, false)
	e.coll.entries["n2"] = module.Entry{ID: "n2", SiteID: e.s1.ID, Locale: "uk", Slug: "n2", Status: "draft",
		Fields: json.RawMessage(`{"text":"chernetka"}`)}
	raw := e.token(t, e.s1.ID, "n2", preview.KindPanel, time.Hour)
	rec := get(e.a, "one.localhost:8080", "/_preview/"+raw)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `<html lang="uk">`) {
		t.Errorf("preview = %d %s, want lang uk", rec.Code, rec.Body)
	}
}

func TestLocaleGuardsRunBeforeAddLocale(t *testing.T) {
	var asked []string
	guard := regMod{"guard", func(r module.Registrar) {
		r.LocaleGuard(func(_ context.Context, _ int64, code string) error {
			asked = append(asked, code)
			switch code {
			case "uk":
				return site.Refused(errors.New(`the page "Ukraine" is at /uk`))
			case "xx":
				return errors.New("database is locked")
			}
			return nil
		})
	}}
	a, _, _ := newApp(t, guard)
	s := createSite(t, a, "t.localhost", "t")
	ctx := context.Background()
	if err := a.AddLocale(ctx, s.ID, "uk"); err == nil || err.Error() != `the page "Ukraine" is at /uk` || !errors.Is(err, site.ErrLocaleRefused) {
		t.Errorf("err = %v, want the guard's refusal", err)
	}
	// A guard's failure is not a refusal.
	if err := a.AddLocale(ctx, s.ID, "xx"); err == nil || errors.Is(err, site.ErrLocaleRefused) {
		t.Errorf("guard failure = %v, want a plain error", err)
	}
	if err := a.AddLocale(ctx, s.ID, "de"); err != nil {
		t.Fatal(err)
	}
	// Invalid and duplicate codes are refused before any guard is asked.
	if err := a.AddLocale(ctx, s.ID, "EN-us"); err == nil {
		t.Error("invalid code accepted")
	}
	if err := a.AddLocale(ctx, s.ID, "de"); err == nil {
		t.Error("duplicate accepted")
	}
	if got := strings.Join(asked, ","); got != "uk,xx,de" {
		t.Errorf("guards asked for %s, want uk,xx,de", got)
	}
	got, _ := a.Sites().ByID(ctx, s.ID)
	if len(got.Locales) != 2 || got.Locales[1].Code != "de" {
		t.Errorf("Locales = %+v", got.Locales)
	}
}

func TestLocaleGuardNilIsRegistrationError(t *testing.T) {
	quietLogs(t)
	_, err := New(context.Background(), testConfig(t), regMod{"g", func(r module.Registrar) { r.LocaleGuard(nil) }})
	if err == nil || !strings.Contains(err.Error(), "LocaleGuard") {
		t.Errorf("err = %v", err)
	}
}

func TestCLISiteHostsAndLocales(t *testing.T) {
	a, stdout, _ := newAppAdmin(t, "admin.localhost", &helloMod{})
	createSite(t, a, "t.localhost", "t")
	ctx := context.Background()
	if _, err := a.Sites().Create(ctx, site.CreateInput{Name: "Other", Host: "o.localhost", DefaultLocale: "en", Theme: "t"}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) error { return a.RunCommand(ctx, args) }

	for _, args := range [][]string{
		{"site", "host", "add", "--site", "1", "--host", "New.Localhost"},
		{"site", "host", "primary", "--site", "1", "--host", "new.localhost"},
		{"site", "host", "remove", "--site", "1", "--host", "t.localhost"},
		{"site", "locale", "add", "--site", "1", "--locale", "uk"},
		{"site", "locale", "hide", "--site", "1", "--locale", "uk"},
	} {
		if err := run(args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	s, err := a.Sites().ByHost(ctx, "new.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if s.PrimaryHost != "new.localhost" || len(s.Locales) != 2 || !s.Locales[1].Hidden {
		t.Errorf("site = %+v", s)
	}
	if err := run("site", "locale", "show", "--site", "1", "--locale", "uk"); err != nil {
		t.Fatal(err)
	}
	if s, _ = a.Sites().ByID(ctx, 1); s.Locales[1].Hidden {
		t.Error("uk still hidden after show")
	}
	if !strings.Contains(stdout.String(), "new.localhost") || !strings.Contains(stdout.String(), "uk") {
		t.Errorf("stdout = %q", stdout.String())
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"site", "host", "add", "--site", "1", "--host", "Admin.Localhost"}, "admin host"},
		{[]string{"site", "host", "add", "--site", "1", "--host", "o.localhost"}, "already belongs"},
		{[]string{"site", "host", "add", "--site", "1", "--host", "https://x.localhost"}, "not a host name"},
		{[]string{"site", "host", "add", "--site", "1", "--host", "x.localhost:8080"}, "not a host name"},
		{[]string{"site", "host", "add", "--site", "1", "--host", "*.localhost"}, "not a host name"},
		{[]string{"site", "host", "remove", "--site", "2", "--host", "o.localhost"}, "last"},
		{[]string{"site", "host", "add", "--site", "nope", "--host", "x.localhost"}, "site not found"},
		{[]string{"site", "host", "add", "--host", "x.localhost"}, "--site"},
		{[]string{"site", "locale", "add", "--site", "1", "--locale", "en-US"}, "language code"},
		{[]string{"site", "locale", "hide", "--site", "1", "--locale", "en"}, "default"},
	} {
		if err := run(c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: err = %v, want %q", c.args, err, c.want)
		}
	}
	// A site can be named instead of numbered, when the name is unique.
	if err := run("site", "locale", "add", "--site", "Other", "--locale", "de"); err != nil {
		t.Fatal(err)
	}
	if s, _ = a.Sites().ByID(ctx, 2); len(s.Locales) != 2 || s.Locales[1].Code != "de" {
		t.Errorf("site 2 locales = %+v", s.Locales)
	}
	if _, err := a.Sites().Create(ctx, site.CreateInput{Name: "Other", Host: "o2.localhost", DefaultLocale: "en", Theme: "t"}); err != nil {
		t.Fatal(err)
	}
	if err := run("site", "locale", "add", "--site", "Other", "--locale", "fr"); err == nil || !strings.Contains(err.Error(), "several") {
		t.Errorf("ambiguous name: err = %v", err)
	}
}
