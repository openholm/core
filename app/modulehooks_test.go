package app

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/adminapi"
	"openholm.com/core/config"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// textTheme overrides one module string in uk and prints module strings through .T.
func textTheme(t *testing.T) module.Theme {
	return testTheme(t, "ft", map[string]string{
		"i18n/en.json":         `{}`,
		"i18n/uk.json":         `{"forms.title": "Тема"}`,
		"templates/texts.html": `{{define "texts"}}{{.T "forms.title"}}|{{.T "forms.send"}}|{{.T "forms.only_en"}}|{{.T "forms.none"}}{{end}}`,
	})
}

// textMod ships public strings and answers /text with module.Text and /view with the theme's .T.
func textMod() module.Module {
	return regMod{"forms", func(r module.Registrar) {
		r.PublicStrings(fstest.MapFS{
			"en.json": {Data: []byte(`{"forms.title": "Module title", "forms.send": "Send", "forms.only_en": "Only in English"}`)},
			"uk.json": {Data: []byte(`{"forms.title": "Модуль", "forms.send": "Надіслати"}`)},
		})
		rd := r.Renderer()
		r.PublicRoute("GET", "/text", func(w http.ResponseWriter, req *http.Request) {
			var out []string
			for _, k := range []string{"forms.title", "forms.send", "forms.only_en", "forms.none"} {
				out = append(out, module.Text(req.Context(), k))
			}
			fmt.Fprint(w, strings.Join(out, "|"))
		})
		r.PublicRoute("GET", "/view", func(w http.ResponseWriter, req *http.Request) {
			rd.Render(w, req, http.StatusOK, "texts", nil)
		})
	}}
}

func TestModuleTextFallback(t *testing.T) {
	a, _, _ := newApp(t, textMod(), textTheme(t))
	s := createSite(t, a, "t.localhost", "ft")
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		// theme uk wins; module uk; module en (uk lacks it); the key.
		"/uk/text": "Тема|Надіслати|Only in English|forms.none",
		"/uk/view": "Тема|Надіслати|Only in English|forms.none",
		"/text":    "Module title|Send|Only in English|forms.none",
		"/view":    "Module title|Send|Only in English|forms.none",
	}
	for path, want := range cases {
		if rec := get(a, "t.localhost", path); rec.Code != 200 || rec.Body.String() != want {
			t.Errorf("%s = %d %q, want %q", path, rec.Code, rec.Body.String(), want)
		}
	}
	if got := module.Text(context.Background(), "forms.send"); got != "forms.send" {
		t.Errorf("Text outside a request = %q, want the key", got)
	}
}

// TestModuleTextCount: module.Text with a count gives what a template's .T with the same count does: the theme's
// plural form for the count, then the module's string, {{.Count}} replaced.
func TestModuleTextCount(t *testing.T) {
	th := testTheme(t, "fc", map[string]string{
		"i18n/en.json":         `{}`,
		"i18n/uk.json":         `{"forms.count": {"one": "{{.Count}} лист", "few": "{{.Count}} листи", "many": "{{.Count}} листів", "other": "{{.Count}} листа"}}`,
		"templates/count.html": `{{define "count"}}{{.T "forms.count" 3}}|{{.T "forms.count" 5}}|{{.T "forms.sent" 2}}{{end}}`,
	})
	mod := regMod{"forms", func(r module.Registrar) {
		r.PublicStrings(fstest.MapFS{
			"en.json": {Data: []byte(`{"forms.count": "{{.Count}} letters", "forms.sent": "{{.Count}} sent"}`)},
		})
		rd := r.Renderer()
		r.PublicRoute("GET", "/text", func(w http.ResponseWriter, req *http.Request) {
			ctx := req.Context()
			fmt.Fprint(w, module.Text(ctx, "forms.count", 3)+"|"+module.Text(ctx, "forms.count", 5)+"|"+module.Text(ctx, "forms.sent", 2))
		})
		r.PublicRoute("GET", "/view", func(w http.ResponseWriter, req *http.Request) {
			rd.Render(w, req, http.StatusOK, "count", nil)
		})
	}}
	a, _, _ := newApp(t, mod, th)
	s := createSite(t, a, "c.localhost", "fc")
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/uk/text": "3 листи|5 листів|2 sent", "/uk/view": "3 листи|5 листів|2 sent",
		"/text": "3 letters|5 letters|2 sent", "/view": "3 letters|5 letters|2 sent",
	} {
		if rec := get(a, "c.localhost", path); rec.Code != 200 || rec.Body.String() != want {
			t.Errorf("%s = %d %q, want %q", path, rec.Code, rec.Body.String(), want)
		}
	}
}

// TestModuleTextModulePlural: a module string may be a plural object; module.Text picks the form of the request
// language.
func TestModuleTextModulePlural(t *testing.T) {
	th := testTheme(t, "fp", map[string]string{"i18n/en.json": `{}`, "i18n/uk.json": `{}`})
	mod := regMod{"forms", func(r module.Registrar) {
		r.PublicStrings(fstest.MapFS{
			"en.json": {Data: []byte(`{"forms.n": {"one": "{{.Count}} letter", "other": "{{.Count}} letters"}}`)},
			"uk.json": {Data: []byte(`{"forms.n": {"one": "{{.Count}} лист", "few": "{{.Count}} листи", "many": "{{.Count}} листів", "other": "{{.Count}} листа"}}`)},
		})
		r.PublicRoute("GET", "/text", func(w http.ResponseWriter, req *http.Request) {
			ctx := req.Context()
			fmt.Fprint(w, module.Text(ctx, "forms.n", 1)+"|"+module.Text(ctx, "forms.n", 3)+"|"+module.Text(ctx, "forms.n", 5))
		})
	}}
	a, _, _ := newApp(t, mod, th)
	s := createSite(t, a, "p.localhost", "fp")
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/uk/text": "1 лист|3 листи|5 листів", "/text": "1 letter|3 letters|5 letters"} {
		if rec := get(a, "p.localhost", path); rec.Code != 200 || rec.Body.String() != want {
			t.Errorf("%s = %d %q, want %q", path, rec.Code, rec.Body.String(), want)
		}
	}
}

func TestPublicStringsErrors(t *testing.T) {
	quietLogs(t)
	cases := map[string]struct {
		fsys fstest.MapFS
		want string
	}{
		"prefix":    {fstest.MapFS{"en.json": {Data: []byte(`{"other.x": "x"}`)}}, `does not start with "forms."`},
		"malformed": {fstest.MapFS{"en.json": {Data: []byte(`{"forms.x": 1}`)}}, "en.json"},
		"category":  {fstest.MapFS{"en.json": {Data: []byte(`{"forms.x": {"lots": "x"}}`)}}, `unknown plural category "lots"`},
		"empty":     {fstest.MapFS{}, "no <locale>.json"},
		"locale":    {fstest.MapFS{"EN_x.json": {Data: []byte(`{}`)}}, "EN_x.json"},
	}
	for name, c := range cases {
		cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
		_, err := New(context.Background(), cfg, regMod{"forms", func(r module.Registrar) { r.PublicStrings(c.fsys) }})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}

// rerenderMod has a page at /contacts that shows the re-render state and a POST route that re-renders _page.
func rerenderMod(renders *int) module.Module {
	return regMod{"forms", func(r module.Registrar) {
		r.Templates(fstest.MapFS{"contacts.html": {Data: []byte(`{{define "contacts"}}<p>{{.Data}} lang {{.Locale}}</p>{{end}}`)}})
		rd := r.Renderer()
		r.PublicRoute("GET", "/contacts", func(w http.ResponseWriter, req *http.Request) {
			*renders++
			// What a form block's prepare step reads.
			ctx := req.Context()
			rd.Render(w, req, http.StatusOK, "contacts", fmt.Sprintf("state=%v request=%v", module.RerenderState(ctx), module.RequestFrom(ctx) != nil))
		})
		r.PublicRoute("POST", "/_forms/{id}", func(w http.ResponseWriter, req *http.Request) {
			if !r.Rerender(w, req, req.FormValue("_page"), http.StatusUnprocessableEntity, "x") {
				http.Error(w, "bad page", http.StatusBadRequest)
			}
		})
	}}
}

func post(a *App, host, path, page string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader("_page="+page))
	req.Host = host
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec
}

func TestRerenderState(t *testing.T) {
	var renders int
	a, _, _ := newApp(t, rerenderMod(&renders))
	s := createSite(t, a, "t.localhost", "t")
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	rec := post(a, "t.localhost", "/_forms/1", "/contacts")
	if rec.Code != http.StatusUnprocessableEntity || rec.Body.String() != "<p>state=x request=true lang en</p>" {
		t.Fatalf("re-render = %d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if n := a.cache.Len(); n != 0 {
		t.Errorf("render cache holds %d entries after a re-render", n)
	}
	// The language prefix of the page path is honoured.
	if rec := post(a, "t.localhost", "/_forms/1", "/uk/contacts"); rec.Code != 422 || rec.Body.String() != "<p>state=x request=true lang uk</p>" {
		t.Errorf("uk re-render = %d %q", rec.Code, rec.Body.String())
	}
	// A plain visit carries no state; it is cached as usual and the next visit is not re-rendered.
	before := renders
	for range 2 {
		if rec := get(a, "t.localhost", "/contacts"); rec.Code != 200 || rec.Body.String() != "<p>state=&lt;nil&gt; request=true lang en</p>" {
			t.Errorf("GET = %d %q", rec.Code, rec.Body.String())
		}
	}
	if renders != before+1 {
		t.Errorf("renders = %d, want %d", renders, before+1)
	}
}

func TestRerenderUnknownPath(t *testing.T) {
	var renders int
	a, _, _ := newApp(t, rerenderMod(&renders))
	createSite(t, a, "t.localhost", "t")
	// "/_forms/1" is a core path, and "/en/contacts" redirects to "/contacts" (the default language has no prefix).
	for _, page := range []string{"/nope", "", "https://evil.example/contacts", "//evil.example/contacts", "/_forms/1", "/en/contacts"} {
		rec := post(a, "t.localhost", "/_forms/1", page)
		if rec.Code != http.StatusBadRequest || rec.Body.String() != "bad page\n" || rec.Header().Get("Cache-Control") != "" {
			t.Errorf("%q: %d %q %v", page, rec.Code, rec.Body.String(), rec.Header())
		}
	}
	if renders != 0 {
		t.Errorf("renders = %d", renders)
	}
}

// A GET page that re-renders itself: the re-render keeps the query, refuses to re-render again, and neither reads nor
// fills the fragment cache of the request around it.
func TestRerenderFromGetPage(t *testing.T) {
	var a *App
	fragRuns := 0
	frag := func(ctx context.Context) {
		s, _ := site.FromContext(ctx)
		a.cache.Fragment(ctx, s.ID, "t", "f", nil, func() (template.HTML, error) { fragRuns++; return "f", nil })
	}
	mod := regMod{"forms", func(r module.Registrar) {
		r.Templates(fstest.MapFS{"p.html": {Data: []byte(`{{define "p"}}<p>{{.Data}}</p>{{end}}`)}})
		rd := r.Renderer()
		r.PublicRoute("GET", "/fill", func(w http.ResponseWriter, req *http.Request) {
			frag(req.Context())
			rd.Render(w, req, http.StatusOK, "p", "fill")
		})
		r.PublicRoute("GET", "/loop", func(w http.ResponseWriter, req *http.Request) {
			ctx := req.Context()
			if module.RerenderState(ctx) == nil {
				if !r.Rerender(w, req, "/loop?x=1", http.StatusAccepted, "s") {
					http.Error(w, "refused", http.StatusBadRequest)
				}
				return
			}
			again := r.Rerender(w, req, "/loop", http.StatusAccepted, "t")
			frag(ctx)
			rd.Render(w, req, http.StatusOK, "p", fmt.Sprintf("again=%v q=%s", again, module.RequestFrom(ctx).URL.RawQuery))
		})
	}}
	a, _, _ = newApp(t, mod)
	createSite(t, a, "t.localhost", "t")
	rec := get(a, "t.localhost", "/loop")
	if rec.Code != http.StatusAccepted || rec.Body.String() != "<p>again=false q=x=1</p>" {
		t.Fatalf("GET /loop = %d %q", rec.Code, rec.Body.String())
	}
	if n := a.cache.Len(); n != 0 || fragRuns != 1 {
		t.Fatalf("after a re-render from GET: %d cache entries, %d fragment runs; want 0, 1", n, fragRuns)
	}
	get(a, "t.localhost", "/fill") // stores the fragment
	if fragRuns != 2 {
		t.Fatalf("fragment runs = %d, want 2", fragRuns)
	}
	get(a, "t.localhost", "/loop")
	if fragRuns != 3 {
		t.Errorf("fragment runs = %d, want 3 (a re-render never reads the stored fragment)", fragRuns)
	}
}

// manifestBadges are the badges of the manifest items of a site as who sees them, by item id.
func (e *adminEnv) manifestBadges(who string, siteID int64) map[string]*adminapi.ManifestBadge {
	e.t.Helper()
	rec := e.do(who, "GET", fmt.Sprintf("/sites/%d/manifest", siteID), nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	var m adminapi.Manifest
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		e.t.Fatal(err)
	}
	out := map[string]*adminapi.ManifestBadge{}
	for _, s := range m.Sections {
		for _, it := range s.Items {
			out[it.ID] = it.Badge
		}
	}
	return out
}

func TestModuleBadge(t *testing.T) {
	counts := map[int64]int{}
	var calls int
	inbox := regMod{"forms", func(r module.Registrar) {
		r.AdminMenu(module.MenuItem{Section: "content", ID: "inbox", Label: "Inbox", Route: "/inbox", Order: 60})
		r.Badge("inbox", func(_ context.Context, _, userID int64) (int, string) {
			calls++
			return counts[userID], "/inbox?unread=1"
		})
	}}
	e := newAdminEnv(t, inbox)
	owner, err := e.a.auth.UserByEmail(context.Background(), "owner@example.test")
	if err != nil {
		t.Fatal(err)
	}
	counts[owner.ID] = 3
	b, ok := e.manifestBadges("owner", e.s.ID)["inbox"]
	if !ok || b == nil || b.Count != 3 || b.Label != "forms.badge.inbox" || b.Route != "/inbox?unread=1" {
		t.Fatalf("owner badge = %+v (item listed %v)", b, ok)
	}
	if b, ok := e.manifestBadges("editor", e.s.ID)["inbox"]; !ok || b != nil {
		t.Errorf("editor badge at 0 = %+v (item listed %v)", b, ok)
	}
	e.switchModule(e.s.ID, "forms", false)
	before := calls
	if b, ok := e.manifestBadges("owner", e.s.ID)["inbox"]; ok || b != nil || calls != before {
		t.Errorf("module off: item listed %v, badge %+v, count asked %d times", ok, b, calls-before)
	}
}

func TestBadgeErrors(t *testing.T) {
	quietLogs(t)
	f := func(context.Context, int64, int64) (int, string) { return 0, "" }
	item := module.MenuItem{Section: "content", ID: "inbox", Label: "Inbox", Route: "/inbox"}
	cases := map[string]struct {
		fn   func(r module.Registrar)
		want string
	}{
		"nil":     {func(r module.Registrar) { r.AdminMenu(item); r.Badge("inbox", nil) }, "nil"},
		"no item": {func(r module.Registrar) { r.Badge("inbox", f) }, `menu item "inbox"`},
		"twice":   {func(r module.Registrar) { r.AdminMenu(item); r.Badge("inbox", f); r.Badge("inbox", f) }, "twice"},
	}
	for name, c := range cases {
		cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
		_, err := New(context.Background(), cfg, regMod{"forms", c.fn})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}
