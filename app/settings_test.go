package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

const snippet = `<script defer src="https://stats.example/a.js"></script>`

// settingsMod serves pages that print what the view methods return.
func settingsMod() module.Module {
	return regMod{"sp", func(r module.Registrar) {
		page := `<!doctype html><html lang="{{.Locale}}"><head><title>{{.SiteName}}</title></head>` +
			`<body><p id="tag">{{.Tagline}}</p><p id="tz">{{.Setting "general.timeZone"}}</p><p id="mail">{{.Setting "contact.email"}}</p>` +
			`<p id="none">{{.Setting "nope.nothing"}}</p></body></html>`
		r.Templates(fstest.MapFS{"sp.html": {Data: []byte(`{{define "sp"}}` + page + `{{end}}{{define "404"}}` + page + `{{end}}`)}})
		rd := r.Renderer()
		r.PublicRoute("GET", "/s", func(w http.ResponseWriter, req *http.Request) { rd.Render(w, req, 200, "sp", nil) })
		r.PublicRoute("GET", "/boom", func(w http.ResponseWriter, req *http.Request) { rd.Render(w, req, 500, "sp", nil) })
		r.PublicRoute("GET", "/gone", func(w http.ResponseWriter, req *http.Request) { rd.Render(w, req, 410, "sp", nil) })
	}}
}

// put saves a settings group and announces it as the admin API does, so the render cache drops the site.
func put(t *testing.T, a *App, siteID int64, grp, body string) {
	t.Helper()
	if err := a.settings.Put(context.Background(), siteID, grp, json.RawMessage(body), 0); err != nil {
		t.Fatal(err)
	}
	a.events.Publish(context.Background(), events.Event{Name: events.SettingsChanged, SiteID: siteID, Group: grp})
}

func TestAnalyticsNotInPreviewOrErrors(t *testing.T) {
	a, _, _ := newApp(t, settingsMod())
	s := createSite(t, a, "t.localhost", "t")

	// Nothing set: nothing injected.
	if rec := get(a, "t.localhost", "/s"); strings.Contains(rec.Body.String(), "stats.example") {
		t.Errorf("page without a snippet setting: %s", rec.Body)
	}
	put(t, a, s.ID, "analytics", `{"snippet":`+jsonString(snippet)+`}`)

	rec := get(a, "t.localhost", "/s")
	body := rec.Body.String()
	if i, j := strings.Index(body, "stats.example"), strings.Index(body, "</head>"); rec.Code != 200 || i < 0 || j < 0 || i > j {
		t.Errorf("public page = %d %s, want the snippet before </head>", rec.Code, body)
	}
	if strings.Count(body, "stats.example") != 1 {
		t.Errorf("snippet count in %s", body)
	}
	for path, want := range map[string]int{"/boom": 500, "/gone": 410, "/nothing-here": 404} {
		rec := get(a, "t.localhost", path)
		if rec.Code != want || strings.Contains(rec.Body.String(), "stats.example") {
			t.Errorf("%s = %d %s, want %d without the snippet", path, rec.Code, rec.Body, want)
		}
		if want == 404 && !strings.Contains(rec.Body.String(), "<p id=\"tag\">") {
			t.Errorf("%s did not render the theme 404: %s", path, rec.Body)
		}
	}
}

func TestAnalyticsNotInPreview(t *testing.T) {
	e := newPreviewEnv(t, false)
	put(t, e.a, e.s1.ID, "analytics", `{"snippet":`+jsonString(snippet)+`}`)

	live := get(e.a, "one.localhost:8080", "/n/n1")
	if live.Code != 200 || !strings.Contains(live.Body.String(), "stats.example") {
		t.Fatalf("live page = %d %s, want the snippet (the template spells </HEAD> in capitals)", live.Code, live.Body)
	}
	raw := e.token(t, e.s1.ID, "n1", "panel", 3600e9)
	rec := get(e.a, "one.localhost:8080", "/_preview/"+raw)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "stats.example") {
		t.Errorf("preview = %d %s, want no snippet", rec.Code, rec.Body)
	}
}

func TestInjectHeadSkipsHeader(t *testing.T) {
	in := `<body><header>x</header></body>`
	if got := injectHead([]byte(in), "S"); string(got) != in {
		t.Errorf("page without </head>: %s", got)
	}
	in = `<head><title>x</title></HEAD ><body><header></header>`
	want := "<head><title>x</title>S\n</HEAD ><body><header></header>"
	if got := injectHead([]byte(in), "S"); string(got) != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestTaglineFallsBack(t *testing.T) {
	a, _, _ := newApp(t, settingsMod())
	s := createSite(t, a, "t.localhost", "t")
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	tag := func(path string) string {
		t.Helper()
		body := get(a, "t.localhost", path).Body.String()
		i := strings.Index(body, `<p id="tag">`)
		if i < 0 {
			t.Fatalf("%s: no tagline in %s", path, body)
		}
		return body[i+len(`<p id="tag">`) : i+strings.Index(body[i:], "</p>")]
	}
	if got := tag("/s"); got != "" {
		t.Errorf("no tagline set: %q", got)
	}
	put(t, a, s.ID, "general", `{"tagline":{"en":"Hello"}}`)
	if got := tag("/uk/s"); got != "Hello" {
		t.Errorf("uk without its own tagline = %q, want the default language's", got)
	}
	put(t, a, s.ID, "general", `{"tagline":{"en":"Hello","uk":"Привіт"}}`)
	if got, en := tag("/uk/s"), tag("/s"); got != "Привіт" || en != "Hello" {
		t.Errorf("uk = %q, en = %q", got, en)
	}
	put(t, a, s.ID, "general", `{"tagline":{"en":"Hello","uk":"  "}}`)
	if got := tag("/uk/s"); got != "Hello" {
		t.Errorf("blank uk tagline = %q, want the fallback", got)
	}
}

func TestViewSettingsInTemplates(t *testing.T) {
	a, _, _ := newApp(t, settingsMod())
	s := createSite(t, a, "t.localhost", "t")
	body := get(a, "t.localhost", "/s").Body.String()
	for _, want := range []string{"<title>Test Site</title>", `<p id="tz">UTC</p>`, `<p id="mail"></p>`, `<p id="none">`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s in %s", want, body)
		}
	}
	put(t, a, s.ID, "general", `{"timeZone":"Europe/Kyiv","name":"Renamed"}`)
	put(t, a, s.ID, "contact", `{"email":"me@site.test"}`)
	body = get(a, "t.localhost", "/s").Body.String()
	for _, want := range []string{"<title>Renamed</title>", `<p id="tz">Europe/Kyiv</p>`, `<p id="mail">me@site.test</p>`} {
		if !strings.Contains(body, want) {
			t.Errorf("after save: missing %s in %s", want, body)
		}
	}
}

func TestViewHelpersNilTolerated(t *testing.T) {
	v := module.View{}
	if v.Setting("general.timeZone") != nil || v.Tagline() != "" || v.SiteName() != "" {
		t.Error("a View without helpers must answer empty")
	}
}

func TestSettingsRegistration(t *testing.T) {
	obj := json.RawMessage(`{"type":"object","properties":{"mode":{"type":"string","default":"a"}}}`)
	ok := module.SettingsGroup{ID: "seo", Label: "SEO", Perm: "site.settings", Schema: obj}
	for name, c := range map[string]struct {
		mods []module.Module
		want string
	}{
		"duplicate of a core group": {[]module.Module{regMod{"m", func(r module.Registrar) {
			r.Settings(module.SettingsGroup{ID: "general", Label: "G", Schema: obj})
		}}}, `"general" already registered`},
		"duplicate between modules": {[]module.Module{
			regMod{"m1", func(r module.Registrar) { r.Settings(ok) }},
			regMod{"m2", func(r module.Registrar) { r.Settings(ok) }},
		}, `"seo" already registered`},
		"bad schema": {[]module.Module{regMod{"m", func(r module.Registrar) {
			r.Settings(module.SettingsGroup{ID: "x", Label: "X", Schema: json.RawMessage(`{"type":"object","minimum":"a"}`)})
		}}}, "schema"},
		"unknown permission": {[]module.Module{regMod{"m", func(r module.Registrar) {
			r.Settings(module.SettingsGroup{ID: "x", Label: "X", Perm: "nobody.registered", Schema: obj})
		}}}, `"nobody.registered" that nobody registered`},
	} {
		_, err := New(t.Context(), testConfig(t), c.mods...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %s", name, err, c.want)
		}
	}
}

func TestModuleSettingsGroupReachesTemplates(t *testing.T) {
	obj := json.RawMessage(`{"type":"object","properties":{"mode":{"type":"string","default":"auto"}}}`)
	a, _, _ := newApp(t, regMod{"seo", func(r module.Registrar) {
		r.Settings(module.SettingsGroup{ID: "seo", Label: "SEO", Perm: "site.settings", Schema: obj})
		r.Templates(fstest.MapFS{"m.html": {Data: []byte(`{{define "m"}}mode={{.Setting "seo.mode"}}{{end}}`)}})
		r.PublicRoute("GET", "/m", func(w http.ResponseWriter, req *http.Request) { r.Renderer().Render(w, req, 200, "m", nil) })
	}})
	s := createSite(t, a, "t.localhost", "t")
	if body := get(a, "t.localhost", "/m").Body.String(); body != "mode=auto" {
		t.Errorf("default = %q", body)
	}
	put(t, a, s.ID, "seo", `{"mode":"manual"}`)
	if body := get(a, "t.localhost", "/m").Body.String(); body != "mode=manual" {
		t.Errorf("saved = %q", body)
	}
}

// A handler that renders no template (robots.txt) reads settings through the registrar.
func TestRegistrarSettingOutsideTemplates(t *testing.T) {
	obj := json.RawMessage(`{"type":"object","properties":{"visible":{"type":"boolean","default":false}}}`)
	a, _, _ := newApp(t, regMod{"seo", func(r module.Registrar) {
		r.Settings(module.SettingsGroup{ID: "seo", Label: "SEO", Perm: "site.settings", Schema: obj})
		r.PublicRoute("GET", "/v", func(w http.ResponseWriter, req *http.Request) {
			s, _ := site.FromContext(req.Context())
			w.Write([]byte(fmt.Sprintf("%v|%v|%v", r.Setting(req.Context(), s.ID, "seo.visible"),
				r.Setting(req.Context(), s.ID, "seo.nope"), r.Setting(req.Context(), s.ID, "general.timeZone"))))
		})
	}})
	s := createSite(t, a, "t.localhost", "t")
	if body := get(a, "t.localhost", "/v").Body.String(); body != "false|<nil>|UTC" {
		t.Errorf("defaults = %q", body)
	}
	put(t, a, s.ID, "seo", `{"visible":true}`)
	if body := get(a, "t.localhost", "/v").Body.String(); body != "true|<nil>|UTC" {
		t.Errorf("saved = %q", body)
	}
}

func TestOwnerOnlySettingsHiddenInPreview(t *testing.T) {
	a, _, _ := newApp(t, settingsMod())
	s := createSite(t, a, "t.localhost", "t")
	put(t, a, s.ID, "analytics", `{"snippet":`+jsonString(snippet)+`}`)
	ctx := context.Background()
	if got, _ := newViewHelpers(ctx, a.settings, s.ID, false).Setting("analytics.snippet").(string); got != snippet {
		t.Errorf("public page reads %q", got)
	}
	pv := newViewHelpers(ctx, a.settings, s.ID, true)
	if got := pv.Setting("analytics.snippet"); got != nil {
		t.Errorf("preview reads %v, want nil", got)
	}
	if got := pv.Setting("general.timeZone"); got != "UTC" {
		t.Errorf("preview reads timeZone %v, want UTC (other groups stay readable)", got)
	}
}

func TestViewStringsAndDatesInTemplates(t *testing.T) {
	a, _, _ := newApp(t, regMod{"i18n", func(r module.Registrar) {
		r.Templates(fstest.MapFS{"i.html": {Data: []byte(`{{define "i"}}{{.T "home"}}|{{.T "projects.count" 3}}|{{.T "only.en"}}|{{.DateLong .Data}}|{{.Date .Data "YYYY-MM-DD HH:mm"}}{{end}}`)}})
		rd := r.Renderer()
		r.PublicRoute("GET", "/i", func(w http.ResponseWriter, req *http.Request) {
			rd.Render(w, req, 200, "i", time.Date(2026, 11, 15, 23, 30, 0, 0, time.UTC))
		})
	}})
	s := createSite(t, a, "t.localhost", "t")
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	put(t, a, s.ID, "general", `{"timeZone":"Europe/Kyiv"}`)
	if got, want := get(a, "t.localhost", "/i").Body.String(), "Home|3 projects|English only|16 November 2026|2026-11-16 01:30"; got != want {
		t.Errorf("en = %q, want %q", got, want)
	}
	if got, want := get(a, "t.localhost", "/uk/i").Body.String(), "Головна|3 проєкти|English only|16 листопада 2026|2026-11-16 01:30"; got != want {
		t.Errorf("uk = %q, want %q", got, want)
	}
}
