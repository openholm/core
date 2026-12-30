package app

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/preview"
	"openholm.com/core/site"
)

const (
	browserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) " +
		"Chrome/140.0.0.0 Safari/537.36"
	scriptT1b = `<script>window.openholmThemeTest={"name":"t1","theme":"b"}</script>`
	scriptT1a = `<script>window.openholmThemeTest={"name":"t1","theme":"a"}</script>`
)

// abTheme is a theme whose pages say which theme rendered them.
func abTheme(t *testing.T, id string) module.Theme {
	t.Helper()
	tpl := func(name, mark string) string {
		return `{{define "` + name + `"}}<!doctype html><html><head></head><body>` + mark + `=` + id +
			` {{ .T "x" }}</body></html>{{end}}`
	}
	return testTheme(t, id, map[string]string{
		"templates/page.html": tpl("page", "THEME"),
		"templates/404.html":  tpl("404", "NOTFOUND"),
		"templates/500.html":  tpl("500", "BROKEN"),
		"templates/note.html": `{{define "note"}}<!doctype html><html><head></head><body>NOTE=` + id +
			` {{ .T "x" }} <p>{{.Data}}</p></body></html>{{end}}`,
		"i18n/en.json":        `{"x":"x-` + id + `"}`,
		"i18n/uk.json":        `{"x":"x-` + id + `"}`,
	})
}

type abEnv struct {
	a       *App
	s       site.Site
	coll    *noteColl
	renders int // of /page
}

const abHost = "v.localhost"

// newABEnv is an App with the themes a, b and c and a site on a, without a test. The draw gives 0.
func newABEnv(t *testing.T) *abEnv {
	t.Helper()
	e := &abEnv{coll: &noteColl{entries: map[string]module.Entry{}}}
	mod := regMod{"vt", func(r module.Registrar) {
		rd := r.Renderer()
		r.PublicRoute("GET", "/page", func(w http.ResponseWriter, req *http.Request) {
			e.renders++
			rd.Render(w, req, http.StatusOK, "page", nil)
		})
		r.PublicRoute("GET", "/boom", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		})
		r.PublicRoute("POST", "/_forms/{id}", func(w http.ResponseWriter, req *http.Request) {
			if !r.Rerender(w, req, "/page", http.StatusUnprocessableEntity, "x") {
				http.Error(w, "bad page", http.StatusBadRequest)
			}
		})
	}}
	e.a, _, _ = newApp(t, mod, noteMod{coll: e.coll}, abTheme(t, "a"), abTheme(t, "b"), abTheme(t, "c"))
	e.a.drawShare = func() int { return 0 }
	e.s = createSite(t, e.a, abHost, "a")
	return e
}

// start runs the test "t1" with the arms.
func (e *abEnv) start(t *testing.T, arms ...site.Arm) {
	t.Helper()
	ctx := context.Background()
	if len(arms) == 0 {
		arms = []site.Arm{{Theme: "b", Share: 50}}
	}
	if err := e.a.SaveThemeTest(ctx, e.s.ID, "t1", arms, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.a.StartThemeTest(ctx, e.s.ID, nil, 0); err != nil {
		t.Fatal(err)
	}
}

// req sends a request with the header pairs; an empty value removes the header. Without pairs it is a browser's GET
// of a page, with no cookie.
func (e *abEnv) req(method, target string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.Host = abHost
	r.Header.Set("User-Agent", browserUA)
	r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	for i := 0; i+1 < len(hdr); i += 2 {
		switch {
		case hdr[i] == "Host":
			r.Host = hdr[i+1]
		case hdr[i+1] == "":
			r.Header.Del(hdr[i])
		default:
			r.Header.Set(hdr[i], hdr[i+1])
		}
	}
	rec := httptest.NewRecorder()
	e.a.Handler().ServeHTTP(rec, r)
	return rec
}

func (e *abEnv) get(target string, hdr ...string) *httptest.ResponseRecorder {
	return e.req("GET", target, hdr...)
}

func cookie(value string) string { return "openholm_theme=" + value }

// wantTheme checks the status and that the theme id rendered the answer, with its strings.
func wantTheme(t *testing.T, rec *httptest.ResponseRecorder, what string, status int, mark, id string) {
	t.Helper()
	want := mark + "=" + id + " x-" + id
	if rec.Code != status || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("%s = %d %q, want %d with %q", what, rec.Code, rec.Body, status, want)
	}
}

func wantNoCookie(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	if c := rec.Header().Values("Set-Cookie"); len(c) != 0 {
		t.Errorf("%s: Set-Cookie = %q, want none", what, c)
	}
}

func TestDraw(t *testing.T) {
	e := newABEnv(t)
	e.start(t, site.Arm{Theme: "b", Share: 30}, site.Arm{Theme: "c", Share: 20})
	for n, id := range map[int]string{0: "b", 29: "b", 30: "c", 49: "c", 50: "a", 99: "a"} {
		e.a.drawShare = func() int { return n }
		rec := e.get("/page")
		wantTheme(t, rec, "draw", 200, "THEME", id)
		if got := rec.Header().Get("Set-Cookie"); !strings.HasPrefix(got, cookie("t1."+id)+";") {
			t.Errorf("draw %d: Set-Cookie = %q, want t1.%s", n, got, id)
		}
	}
}

func TestVisitorKeepsTheme(t *testing.T) {
	e := newABEnv(t)
	if err := e.a.AddLocale(context.Background(), e.s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	e.start(t)
	first := e.get("/page")
	wantTheme(t, first, "first page", 200, "THEME", "b")
	want := "openholm_theme=t1.b; Path=/; Max-Age=7776000; HttpOnly; SameSite=Lax"
	if got := first.Header().Values("Set-Cookie"); len(got) != 1 || got[0] != want {
		t.Errorf("Set-Cookie = %q, want %q", got, want)
	}
	if got := first.Header().Get("Vary"); got != "Cookie" {
		t.Errorf("Vary = %q, want Cookie", got)
	}
	e.a.drawShare = func() int { return 99 } // a new draw would give a
	rec := e.get("/uk/page", "Cookie", cookie("t1.b"))
	wantTheme(t, rec, "another page", 200, "THEME", "b")
	wantNoCookie(t, rec, "another page")

	rec = e.req("POST", "/_forms/1", "Cookie", cookie("t1.b"))
	wantTheme(t, rec, "failed form", 422, "THEME", "b")
	wantNoCookie(t, rec, "failed form")
	if !strings.Contains(rec.Body.String(), scriptT1b) {
		t.Errorf("failed form lacks the script: %s", rec.Body)
	}
	if got := rec.Header().Get("Vary"); got != "" {
		t.Errorf("Vary under /_ = %q, want none", got)
	}

	// Not on a dev host the cookie is Secure.
	if err := e.a.Sites().AddHost(context.Background(), e.s.ID, "v.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := e.a.Sites().SetPrimaryHost(context.Background(), e.s.ID, "v.example.com"); err != nil {
		t.Fatal(err)
	}
	e.a.drawShare = func() int { return 0 }
	got := e.get("/page", "Host", "v.example.com").Header().Get("Set-Cookie")
	if got != "openholm_theme=t1.b; Path=/; Max-Age=7776000; HttpOnly; Secure; SameSite=Lax" {
		t.Errorf("Set-Cookie on a public host = %q", got)
	}
}

func TestFailedFormWithoutCookie(t *testing.T) {
	e := newABEnv(t)
	e.start(t)
	rec := e.req("POST", "/_forms/1")
	wantTheme(t, rec, "failed form", 422, "THEME", "a")
	wantNoCookie(t, rec, "failed form")
	if strings.Contains(rec.Body.String(), "openholmThemeTest") {
		t.Errorf("a visitor outside the test got the script: %s", rec.Body)
	}
}

func TestStaleCookies(t *testing.T) {
	e := newABEnv(t)
	e.start(t)
	for _, v := range []string{"old.b", "t1.zz", "t1.c", "garbage", "t1.b.x", "", "t1.", ".b"} {
		rec := e.get("/page", "Cookie", cookie(v))
		wantTheme(t, rec, "page with "+v, 200, "THEME", "b")
		if got := rec.Header().Get("Set-Cookie"); !strings.HasPrefix(got, cookie("t1.b")+";") {
			t.Errorf("%q: Set-Cookie = %q, want a new draw", v, got)
		}
		rec = e.req("POST", "/_forms/1", "Cookie", cookie(v))
		wantTheme(t, rec, "form with "+v, 422, "THEME", "a")
		wantNoCookie(t, rec, "form with "+v)
	}
}

func TestBotsSeeTheCurrentTheme(t *testing.T) {
	e := newABEnv(t)
	e.start(t)
	for _, ua := range []string{
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
		"",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/140.0.0.0 Safari/537.36",
		"facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)",
		"SomeCrawler/1.0", "Yahoo! Slurp", "Baiduspider", "Chrome-Lighthouse", "BingPreview/1.0b",
	} {
		if !isBot(ua) {
			t.Errorf("%q is not a bot", ua)
		}
		for _, c := range []string{"", cookie("t1.b")} {
			rec := e.get("/page", "User-Agent", ua, "Cookie", c)
			wantTheme(t, rec, ua, 200, "THEME", "a")
			wantNoCookie(t, rec, ua)
			if strings.Contains(rec.Body.String(), "openholmThemeTest") {
				t.Errorf("%q got the script", ua)
			}
		}
	}
	for _, ua := range []string{
		browserUA,
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) " +
			"Version/18.5 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:142.0) Gecko/20100101 Firefox/142.0",
	} {
		if isBot(ua) {
			t.Errorf("%q counts as a bot", ua)
		}
	}
}

func TestOtherRequestsStayOnTheCurrentTheme(t *testing.T) {
	e := newABEnv(t)
	e.start(t)
	for what, rec := range map[string]*httptest.ResponseRecorder{
		"HEAD":        e.req("HEAD", "/page"),
		"feed reader": e.get("/page", "Accept", "application/rss+xml, */*"),
		"no Accept":   e.get("/page", "Accept", ""),
	} {
		wantNoCookie(t, rec, what)
		if rec.Code != 200 || strings.Contains(rec.Body.String(), "THEME=b") {
			t.Errorf("%s = %d %q, want the current theme", what, rec.Code, rec.Body)
		}
	}
}

func TestErrorPagesInTheVisitorsTheme(t *testing.T) {
	e := newABEnv(t)
	ctx := context.Background()
	if err := e.a.AddLocale(ctx, e.s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	if err := e.a.Sites().SetLocaleHidden(ctx, e.s.ID, "uk", true); err != nil {
		t.Fatal(err)
	}
	e.start(t)
	wantTheme(t, e.get("/nope", "Cookie", cookie("t1.b")), "404", 404, "NOTFOUND", "b")
	wantTheme(t, e.get("/uk/page", "Cookie", cookie("t1.b")), "hidden language", 404, "NOTFOUND", "b")
	wantTheme(t, e.get("/boom", "Cookie", cookie("t1.b")), "500", 500, "BROKEN", "b")

	// A first visit that fails still keeps the theme it was drawn.
	rec := e.get("/boom")
	wantTheme(t, rec, "500 on a first visit", 500, "BROKEN", "b")
	if got := rec.Header().Get("Set-Cookie"); !strings.HasPrefix(got, cookie("t1.b")+";") {
		t.Errorf("500: Set-Cookie = %q", got)
	}
}

func TestCacheKeepsThemesApart(t *testing.T) {
	a, b := cookie("t1.a"), cookie("t1.b")
	for _, order := range [][]string{{a, b}, {b, a}} {
		e := newABEnv(t)
		e.start(t)
		for _, c := range order {
			e.get("/page", "Cookie", c)
		}
		n := e.renders
		wantTheme(t, e.get("/page", "Cookie", a), "hit a", 200, "THEME", "a")
		wantTheme(t, e.get("/page", "Cookie", b), "hit b", 200, "THEME", "b")
		if n != 2 || e.renders != 2 {
			t.Errorf("renders = %d then %d, want 2 and 2", n, e.renders)
		}
	}

	// A bot and a visitor of the current theme have pages of their own: only one carries the script.
	for _, botFirst := range []bool{true, false} {
		e := newABEnv(t)
		e.start(t)
		bot := func() *httptest.ResponseRecorder { return e.get("/page", "User-Agent", "Googlebot") }
		visitor := func() *httptest.ResponseRecorder { return e.get("/page", "Cookie", a) }
		if botFirst {
			bot()
			visitor()
		} else {
			visitor()
			bot()
		}
		if got := bot().Body.String(); strings.Contains(got, "openholmThemeTest") {
			t.Errorf("bot (first %t) got the script: %s", botFirst, got)
		}
		if got := visitor().Body.String(); !strings.Contains(got, scriptT1a) {
			t.Errorf("visitor (bot first %t) lacks the script: %s", botFirst, got)
		}
	}
}

func TestStoredPageHasNoCookie(t *testing.T) {
	e := newABEnv(t)
	e.start(t)
	first := e.get("/page")
	if first.Header().Get("Set-Cookie") == "" {
		t.Fatal("the first visitor got no cookie")
	}
	second := e.get("/page", "Cookie", cookie("t1.b"))
	wantNoCookie(t, second, "second visitor")
	if e.renders != 1 {
		t.Errorf("renders = %d, want 1: a visit that sets the theme cookie still fills the cache", e.renders)
	}
}

func TestScriptForAnalytics(t *testing.T) {
	e := newABEnv(t)
	e.coll.entries["n1"] = module.Entry{ID: "n1", SiteID: e.s.ID, Slug: "n1", Fields: json.RawMessage(`{"text":"d"}`)}
	e.start(t)
	b := cookie("t1.b")
	// Without a snippet.
	if got := e.get("/page", "Cookie", b).Body.String(); !strings.Contains(got, scriptT1b+"\n</head>") {
		t.Errorf("page without a snippet: %s", got)
	}
	snippet := `<meta name="stats" content="stats.example">`
	put(t, e.a, e.s.ID, "analytics", `{"snippet":`+jsonString(snippet)+`}`)
	if got := e.get("/page", "Cookie", b).Body.String(); !strings.Contains(got, scriptT1b+"\n"+snippet+"\n</head>") {
		t.Errorf("page with a snippet: %s", got)
	}
	raw, err := e.a.previews.Create(context.Background(), e.s.ID, "notes.note", "n1", preview.KindShare, time.Hour,
		0, true)
	if err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]struct {
		rec    *httptest.ResponseRecorder
		status int
	}{
		"404":     {e.get("/nope", "Cookie", b), 404},
		"preview": {e.get("/_preview/"+raw, "Cookie", b), 200},
		"bot":     {e.get("/page", "Cookie", b, "User-Agent", "Googlebot"), 200},
	} {
		if c.rec.Code != c.status || strings.Contains(c.rec.Body.String(), "openholmThemeTest") {
			t.Errorf("%s = %d %s, want %d without the script", what, c.rec.Code, c.rec.Body, c.status)
		}
	}
	// The preview is of the current theme: its cookie is not read.
	wantNoCookie(t, e.get("/_preview/"+raw), "preview")
}

func TestNoTestNoTrace(t *testing.T) {
	e := newABEnv(t)
	ctx := context.Background()
	drawn := false
	e.a.drawShare = func() int { drawn = true; return 0 }
	base := e.get("/page")
	wantTheme(t, base, "without a test", 200, "THEME", "a")

	check := func(what string) {
		t.Helper()
		e.a.events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: e.s.ID})
		for _, c := range []string{"", cookie("t1.b")} {
			rec := e.get("/page", "Cookie", c)
			if rec.Body.String() != base.Body.String() || !maps.EqualFunc(rec.Header(), base.Header(), slices.Equal) {
				t.Errorf("%s: %v %q, want %v %q", what, rec.Header(), rec.Body, base.Header(), base.Body)
			}
		}
		if drawn {
			t.Errorf("%s: a theme was drawn", what)
		}
	}
	check("no test")
	for _, h := range []string{"Vary", "Set-Cookie"} {
		if v := base.Header().Get(h); v != "" {
			t.Errorf("%s = %q without a test", h, v)
		}
	}
	if err := e.a.SaveThemeTest(ctx, e.s.ID, "t1", []site.Arm{{Theme: "b", Share: 50}}, 0); err != nil {
		t.Fatal(err)
	}
	check("draft")
	// An arm a later build dropped makes the running test inactive.
	arms := []site.Arm{{Theme: "b", Share: 50}, {Theme: "gone", Share: 10}}
	if err := e.a.sites.SaveTest(ctx, e.s.ID, "t1", arms, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.a.sites.StartTest(ctx, e.s.ID, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	check("inactive test")
}

// filesTheme is a theme with a stylesheet, a font and an image of its own, plain names included.
func filesTheme(t *testing.T, id string, shade uint8) module.Theme {
	t.Helper()
	var img bytes.Buffer
	m := image.NewNRGBA(image.Rect(0, 0, 600, 400))
	for i := range m.Pix {
		m.Pix[i] = shade
	}
	if err := png.Encode(&img, m); err != nil {
		t.Fatal(err)
	}
	return testTheme(t, id, map[string]string{
		"theme.json": `{"id":"` + id + `","name":"` + id + `","version":"0.1.0",` +
			`"presets":{"card":"fit 400x webp q75"}}`,
		"assets/css/site.css":        "body{color:#" + strings.Repeat(id, 3) + "}",
		"assets/fonts/f.woff2":       "font of " + id,
		"assets/images/hero.png":     img.String(),
		"assets/only-" + id + ".txt": "only " + id,
	})
}

func TestAssetsOfEitherTheme(t *testing.T) {
	ctx := context.Background()
	a, _, _ := newApp(t, filesTheme(t, "a", 0x20), filesTheme(t, "b", 0xc0))
	s := createSite(t, a, abHost, "a")
	if err := a.buildAssets(); err != nil {
		t.Fatal(err)
	}
	th := a.themes()["b"]
	var urls []string // the fingerprinted addresses of b's files
	for _, p := range []string{"css/site.css", "fonts/f.woff2"} {
		u, ok := th.AssetURL(p)
		if !ok {
			t.Fatalf("b has no %s", p)
		}
		urls = append(urls, u)
	}
	img, err := a.themeImageURL(ctx, th, "images/hero.png", "card", 400)
	if err != nil {
		t.Fatal(err)
	}
	urls = append(urls, img)

	get := func(target, ck string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", target, nil)
		r.Host = abHost
		r.Header.Set("User-Agent", browserUA)
		if ck != "" {
			r.Header.Set("Cookie", ck)
		}
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, r)
		return rec
	}
	noTest := func(what string) {
		t.Helper()
		for _, u := range urls {
			if rec := get(u, cookie("t1.b")); rec.Code != http.StatusNotFound {
				t.Errorf("%s: %s = %d, want 404", what, u, rec.Code)
			}
		}
		rec := get("/_assets/css/site.css", cookie("t1.b"))
		if rec.Body.String() != "body{color:#aaa}" || rec.Header().Get("Cache-Control") != "public, max-age=300" ||
			len(rec.Header().Values("Vary")) != 0 {
			t.Errorf("%s: plain = %q %v", what, rec.Body, rec.Header())
		}
		if rec := get("/_assets/only-b.txt", ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s: only-b = %d, want 404", what, rec.Code)
		}
	}
	// either checks the fingerprinted files of b and the plain names; vary says whether plain answers vary.
	either := func(what, ck, body string, vary bool) {
		t.Helper()
		for _, u := range urls {
			rec := get(u, ck)
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
				len(rec.Header().Values("Vary")) != 0 {
				t.Errorf("%s: %s = %d %v", what, u, rec.Code, rec.Header())
			}
		}
		want := []string(nil)
		if vary {
			want = []string{"Cookie"}
		}
		for target, text := range map[string]string{"/_assets/css/site.css": body, "/_assets/only-b.txt": "only b"} {
			rec := get(target, ck)
			if rec.Code != http.StatusOK || rec.Body.String() != text ||
				rec.Header().Get("Cache-Control") != "public, max-age=300" || !slices.Equal(rec.Header().Values("Vary"), want) {
				t.Errorf("%s: %s = %d %q %v, want %q, Vary %v", what, target, rec.Code, rec.Body, rec.Header(), text, want)
			}
		}
		if rec := get("/_assets/css/none.css", ck); rec.Code != http.StatusNotFound {
			t.Errorf("%s: a file of neither = %d, want 404", what, rec.Code)
		}
	}

	noTest("before a test")
	if err := a.SaveThemeTest(ctx, s.ID, "t1", []site.Arm{{Theme: "b", Share: 50}}, 0); err != nil {
		t.Fatal(err)
	}
	either("draft", "", "body{color:#aaa}", false)
	either("draft with a cookie", cookie("t1.b"), "body{color:#aaa}", false)
	if err := a.StartThemeTest(ctx, s.ID, nil, 0); err != nil {
		t.Fatal(err)
	}
	either("running", "", "body{color:#aaa}", true)
	either("running, cookie b", cookie("t1.b"), "body{color:#bbb}", true)
}
