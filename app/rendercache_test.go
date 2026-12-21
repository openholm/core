package app

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"openholm.com/core/events"
	"openholm.com/core/menus"
	"openholm.com/core/module"
	"openholm.com/core/rendercache"
	"openholm.com/core/site"
)

// cacheMod serves pages that count their renders: /p/{name} tags doc:<name>; /plain tags nothing;
// /rel/{name} tags releases:<name>; /f/{name} prints the cached footer fragment (which counts its own runs in footerRuns).
type cacheMod struct {
	renders    map[string]int
	footerRuns int
	live       map[string]bool // /live/{name} answers 200 when set, else the 404 page
	leave      func()          // /left/{name} calls it mid-render: the client went away
}

func (m *cacheMod) Info() module.Info { return module.Info{Name: "cm", Version: "0.1.0"} }
func (m *cacheMod) Register(r module.Registrar) error {
	r.PageResolver(func(_ context.Context, _ int64, _, doc, _ string) (string, string, bool) {
		return "/p/" + doc, doc, true
	})
	r.TemplateFuncs(template.FuncMap{"footerRun": func() int { m.footerRuns++; return m.footerRuns }})
	r.Templates(fstest.MapFS{"cm.html": {Data: []byte(
		`{{define "cm"}}<!doctype html><html><head><title>t</title></head><body>{{.Data}}</body></html>{{end}}` +
			`{{define "cm-footer"}}<footer>{{range $.Menu "footer"}}[{{.Label}}]{{end}} run {{footerRun}}</footer>{{end}}` +
			`{{define "cm-f"}}<main>{{.Data}}</main>{{cached "cm-footer" . .Locale}}{{end}}` +
			// The 404 shows the layout's menu, as a real theme's does: it collects tags while it renders.
			`{{define "404"}}<nav>{{range $.Menu "footer"}}[{{.Label}}]{{end}}</nav><p>missing</p>{{end}}`)}})
	rd := r.Renderer()
	r.PublicRoute("GET", "/p/{name}", func(w http.ResponseWriter, req *http.Request) {
		name := req.PathValue("name")
		m.renders["/p/"+name]++
		rendercache.Tag(req.Context(), "doc:"+name)
		rd.Render(w, req, 200, "cm", name)
	})
	r.PublicRoute("GET", "/rel/{name}", func(w http.ResponseWriter, req *http.Request) {
		name := req.PathValue("name")
		m.renders["/rel/"+name]++
		rendercache.Tag(req.Context(), "releases:"+name)
		rd.Render(w, req, 200, "cm", name)
	})
	r.PublicRoute("GET", "/plain", func(w http.ResponseWriter, req *http.Request) {
		m.renders["/plain"]++
		rd.Render(w, req, 200, "cm", "plain")
	})
	r.PublicRoute("GET", "/f/{name}", func(w http.ResponseWriter, req *http.Request) {
		name := req.PathValue("name")
		m.renders["/f/"+name]++
		rendercache.Tag(req.Context(), "doc:"+name)
		rd.Render(w, req, 200, "cm-f", name)
	})
	r.PublicRoute("GET", "/live/{name}", func(w http.ResponseWriter, req *http.Request) {
		name := req.PathValue("name")
		m.renders["/live/"+name]++
		if !m.live[name] {
			rd.NotFound(w, req)
			return
		}
		rendercache.Tag(req.Context(), "doc:"+name)
		rd.Render(w, req, 200, "cm", name)
	})
	r.PublicRoute("GET", "/left/{name}", func(w http.ResponseWriter, req *http.Request) {
		name := req.PathValue("name")
		m.renders["/left/"+name]++
		rendercache.Tag(req.Context(), "doc:"+name)
		if m.leave != nil {
			m.leave()
		}
		rd.Render(w, req, 200, "cm", name)
	})
	r.PublicRoute("GET", "/form", func(w http.ResponseWriter, req *http.Request) {
		m.renders["/form"]++
		rendercache.NoStore(req.Context())
		rd.Render(w, req, 200, "cm", "form")
	})
	r.PublicRoute("GET", "/cookie", func(w http.ResponseWriter, req *http.Request) {
		m.renders["/cookie"]++
		http.SetCookie(w, &http.Cookie{Name: "x", Value: "1"})
		rd.Render(w, req, 200, "cm", "cookie")
	})
	r.PublicRoute("GET", "/boom", func(w http.ResponseWriter, req *http.Request) {
		m.renders["/boom"]++
		http.Error(w, "internal error", http.StatusInternalServerError)
	})
	return nil
}

func newCacheApp(t *testing.T) (*App, *cacheMod, int64) {
	t.Helper()
	m := &cacheMod{renders: map[string]int{}, live: map[string]bool{}}
	a, _, _ := newApp(t, m)
	s := createSite(t, a, "t.localhost", "t")
	return a, m, s.ID
}

func getWith(a *App, host, path string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Host = host
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec
}

func TestSecondRequestFromCache(t *testing.T) {
	a, m, _ := newCacheApp(t)
	first := get(a, "t.localhost", "/p/about")
	second := get(a, "t.localhost", "/p/about")
	if first.Code != 200 || second.Code != 200 {
		t.Fatalf("codes %d %d", first.Code, second.Code)
	}
	if m.renders["/p/about"] != 1 {
		t.Errorf("handler ran %d times, want 1", m.renders["/p/about"])
	}
	if first.Body.String() != second.Body.String() || !strings.Contains(second.Body.String(), "about") {
		t.Errorf("bodies differ:\n%s\n%s", first.Body, second.Body)
	}
	if ct := second.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("cached Content-Type = %q", ct)
	}
	// Another host of the same path is another site: never served from this one's entry.
	createSite(t, a, "u.localhost", "t")
	get(a, "u.localhost", "/p/about")
	if m.renders["/p/about"] != 2 {
		t.Errorf("another site was served from the cache (renders %d)", m.renders["/p/about"])
	}
}

// Review Focus #4: a query string is served but never stored, so random queries cannot evict pages.
func TestQueryBypassesCache(t *testing.T) {
	a, m, _ := newCacheApp(t)
	get(a, "t.localhost", "/p/about")
	n, b := a.cache.Len(), a.cache.Bytes()
	for _, p := range []string{"/p/about?utm_source=x", "/p/about?a=1", "/plain?a=1&b=2", "/p/x?"} {
		if rec := get(a, "t.localhost", p); rec.Code != 200 {
			t.Errorf("%s = %d", p, rec.Code)
		}
	}
	if a.cache.Len() != n || a.cache.Bytes() != b {
		t.Errorf("cache grew: Len %d→%d Bytes %d→%d", n, a.cache.Len(), b, a.cache.Bytes())
	}
	if m.renders["/p/about"] != 3 {
		t.Errorf("/p/about renders = %d, want 3 (the queries are never served from the cache)", m.renders["/p/about"])
	}
}

func TestNotStored(t *testing.T) {
	a, m, _ := newCacheApp(t)
	for _, p := range []string{"/form", "/cookie", "/boom"} {
		get(a, "t.localhost", p)
		rec := get(a, "t.localhost", p)
		if m.renders[p] != 2 {
			t.Errorf("%s rendered %d times, want 2 (never stored)", p, m.renders[p])
		}
		if p == "/form" && rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("/form Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
		}
		if p == "/form" && rec.Header().Get("ETag") != "" {
			t.Error("/form has an ETag")
		}
	}
	// A 404 is stored like a page.
	get(a, "t.localhost", "/nope")
	n := a.cache.Len()
	get(a, "t.localhost", "/nope")
	if n == 0 || a.cache.Len() != n {
		t.Errorf("404 not cached: Len %d then %d", n, a.cache.Len())
	}
}

// A client that leaves mid-render cancels the request context, so every later read of the render fails; what the
// handler carried on without (a listing, an image, a link) is answered but never stored (final review I1).
func TestCancelledRenderNotStored(t *testing.T) {
	a, m, _ := newCacheApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	m.leave = cancel
	req := httptest.NewRequest("GET", "/left/x", nil).WithContext(ctx)
	req.Host = "t.localhost"
	a.Handler().ServeHTTP(httptest.NewRecorder(), req)
	m.leave = nil
	if n := a.cache.Len(); n != 0 {
		t.Fatalf("the cancelled render was stored (%d entries)", n)
	}
	get(a, "t.localhost", "/left/x")
	get(a, "t.localhost", "/left/x")
	if m.renders["/left/x"] != 2 {
		t.Errorf("renders = %d, want 2 (the next visitor renders again, then the cache serves)", m.renders["/left/x"])
	}
}

var etagRe = regexp.MustCompile(`^"[0-9a-f]{16}"$`)

func TestETag304(t *testing.T) {
	a, m, _ := newCacheApp(t)
	for _, path := range []string{"/p/about", "/p/about?x=1"} {
		rec := get(a, "t.localhost", path)
		tag := rec.Header().Get("ETag")
		if !etagRe.MatchString(tag) {
			t.Fatalf("%s ETag = %q", path, tag)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s Cache-Control = %q, want no-cache", path, cc)
		}
		for _, inm := range []string{tag, `"zzz", ` + tag, "W/" + tag, "*"} {
			nm := getWith(a, "t.localhost", path, "If-None-Match", inm)
			if nm.Code != http.StatusNotModified || nm.Body.Len() != 0 {
				t.Errorf("%s If-None-Match %s = %d %q, want 304 and no body", path, inm, nm.Code, nm.Body)
			}
			if nm.Header().Get("ETag") != tag || nm.Header().Get("Cache-Control") != "no-cache" {
				t.Errorf("%s 304 headers: %v", path, nm.Header())
			}
		}
		if other := getWith(a, "t.localhost", path, "If-None-Match", `"0000000000000000"`); other.Code != 200 || other.Body.Len() == 0 {
			t.Errorf("%s mismatched If-None-Match = %d", path, other.Code)
		}
	}
	if m.renders["/p/about"] != 7 { // 1 for the plain path (then cached) + 6 with the query
		t.Errorf("renders = %d, want 7", m.renders["/p/about"])
	}
	// HEAD from the cache: headers, no body.
	req := httptest.NewRequest("HEAD", "/p/about", nil)
	req.Host = "t.localhost"
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.Len() != 0 || !etagRe.MatchString(rec.Header().Get("ETag")) {
		t.Errorf("HEAD = %d body %d ETag %q", rec.Code, rec.Body.Len(), rec.Header().Get("ETag"))
	}
}

func TestPreviewNotCached(t *testing.T) {
	e := newPreviewEnv(t, false)
	tok := e.token(t, e.s1.ID, "n1", "panel", time.Hour)
	for i, want := range []string{"draft words", "edited words"} {
		rec := get(e.a, "one.localhost", "/_preview/"+tok)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("preview %d = %d %s", i, rec.Code, rec.Body)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("preview Cache-Control = %q, want no-store", cc)
		}
		e.coll.mu.Lock()
		n := e.coll.entries["n1"]
		n.Fields = []byte(`{"text":"edited words"}`)
		e.coll.entries["n1"] = n
		e.coll.mu.Unlock()
	}
	if e.a.cache.Len() != 0 {
		t.Errorf("preview stored: Len = %d", e.a.cache.Len())
	}
}

func TestMenusChangedDropsPages(t *testing.T) {
	a, m, siteID := newCacheApp(t)
	items := []menus.Item{{ID: -1, Kind: menus.KindPage, Type: "pages.page", Doc: "about"}}
	if err := a.menus.Save(context.Background(), siteID, "footer", items, 0); err != nil {
		t.Fatal(err)
	}
	get(a, "t.localhost", "/f/home") // shows the footer menu
	get(a, "t.localhost", "/p/x")    // no menu
	a.events.Publish(context.Background(), events.Event{Name: events.MenusChanged, SiteID: siteID})
	get(a, "t.localhost", "/f/home")
	get(a, "t.localhost", "/p/x")
	if m.renders["/f/home"] != 2 {
		t.Errorf("page with a menu rendered %d times, want 2", m.renders["/f/home"])
	}
	if m.renders["/p/x"] != 1 {
		t.Errorf("page without a menu rendered %d times, want 1 (still cached)", m.renders["/p/x"])
	}
	// The menu's page items tag their documents: publishing one drops the page showing it.
	a.events.Publish(context.Background(), events.Event{Name: events.ContentPublished, SiteID: siteID, Type: "pages.page", Doc: "about"})
	get(a, "t.localhost", "/f/home")
	if m.renders["/f/home"] != 3 {
		t.Errorf("publishing a menu's page left the page cached (renders %d)", m.renders["/f/home"])
	}
}

// The event map: which events drop which pages (a draft save drops none).
func TestEventsDropPages(t *testing.T) {
	a, m, siteID := newCacheApp(t)
	ctx := context.Background()
	cases := []struct {
		ev              events.Event
		about, x, plain bool // re-rendered after the event
	}{
		{events.Event{Name: events.ContentSaved, SiteID: siteID, Type: "pages.page", Doc: "about"}, false, false, false},
		{events.Event{Name: events.ContentPublished, SiteID: siteID, Type: "pages.page", Doc: "about"}, true, false, true},
		{events.Event{Name: events.ContentUnpublished, SiteID: siteID, Type: "pages.page", Doc: "x"}, false, true, true},
		{events.Event{Name: events.ContentDeleted, SiteID: siteID, Type: "pages.page", Doc: "about"}, true, false, true},
		{events.Event{Name: events.ContentTrashed, SiteID: siteID, Type: "pages.page", Doc: "x"}, false, true, true},
		{events.Event{Name: events.ContentPublished, SiteID: siteID + 1, Type: "pages.page", Doc: "about"}, false, false, false},
		{events.Event{Name: events.SettingsChanged, SiteID: siteID, Group: "redirects"}, true, true, true},
		{events.Event{Name: events.SiteChanged, SiteID: siteID}, true, true, true},
		{events.Event{Name: events.ThemeSwitched, SiteID: siteID}, true, true, true},
		{events.Event{Name: events.SettingsChanged, SiteID: 0}, true, true, true}, // installation-wide
	}
	for _, c := range cases {
		for _, p := range []string{"/p/about", "/p/x", "/plain"} {
			get(a, "t.localhost", p)
		}
		before := map[string]int{"/p/about": m.renders["/p/about"], "/p/x": m.renders["/p/x"], "/plain": m.renders["/plain"]}
		a.events.Publish(ctx, c.ev)
		for p, want := range map[string]bool{"/p/about": c.about, "/p/x": c.x, "/plain": c.plain} {
			get(a, "t.localhost", p)
			if got := m.renders[p] > before[p]; got != want {
				t.Errorf("%s site %d: %s re-rendered = %v, want %v", c.ev.Name, c.ev.SiteID, p, got, want)
			}
		}
	}
}

func TestCachedFragment(t *testing.T) {
	a, m, siteID := newCacheApp(t)
	items := []menus.Item{{ID: -1, Kind: menus.KindLink, URL: "/a", Labels: map[string]string{"en": "A"}}}
	if err := a.menus.Save(context.Background(), siteID, "footer", items, 0); err != nil {
		t.Fatal(err)
	}
	one := get(a, "t.localhost", "/f/one").Body.String()
	two := get(a, "t.localhost", "/f/two").Body.String()
	if m.footerRuns != 1 {
		t.Fatalf("footer ran %d times for two pages, want 1", m.footerRuns)
	}
	for _, b := range []string{one, two} {
		if !strings.Contains(b, "<footer>[A] run 1</footer>") {
			t.Errorf("footer missing:\n%s", b)
		}
	}
	// /f/two took the footer from the fragment cache; its tags came along, so menus.changed drops it too.
	if err := a.menus.Save(context.Background(), siteID, "footer", []menus.Item{{ID: -1, Kind: menus.KindLink, URL: "/b", Labels: map[string]string{"en": "B"}}}, 0); err != nil {
		t.Fatal(err)
	}
	a.events.Publish(context.Background(), events.Event{Name: events.MenusChanged, SiteID: siteID})
	two = get(a, "t.localhost", "/f/two").Body.String()
	if m.footerRuns != 2 || !strings.Contains(two, "<footer>[B] run 2</footer>") {
		t.Errorf("after menus.changed footer runs %d, page:\n%s", m.footerRuns, two)
	}
	// A query request (not stored) still uses the fragment cache.
	get(a, "t.localhost", "/f/one?q=1")
	if m.footerRuns != 2 {
		t.Errorf("footer ran again for a query request (runs %d)", m.footerRuns)
	}
}

// A 404 that shows the layout's menu (so it collected tags) is still dropped when its path goes live.
func TestNotFoundDroppedWhenPathGoesLive(t *testing.T) {
	a, m, siteID := newCacheApp(t)
	ctx := context.Background()
	items := []menus.Item{{ID: -1, Kind: menus.KindPage, Type: "pages.page", Doc: "home"}}
	if err := a.menus.Save(ctx, siteID, "footer", items, 0); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if rec := get(a, "t.localhost", "/live/new"); rec.Code != 404 || !strings.Contains(rec.Body.String(), "[home]") {
			t.Fatalf("/live/new = %d %s, want the 404 with the menu", rec.Code, rec.Body)
		}
	}
	if m.renders["/live/new"] != 1 {
		t.Fatalf("the 404 was not cached (renders %d)", m.renders["/live/new"])
	}
	m.live["new"] = true
	a.events.Publish(ctx, events.Event{Name: events.ContentPublished, SiteID: siteID, Type: "pages.page", Doc: "new"})
	if rec := get(a, "t.localhost", "/live/new"); rec.Code != 200 {
		t.Errorf("after publish /live/new = %d, want 200", rec.Code)
	}
}

// Every spelling of a host that resolves to the site shares its entries: odd spellings cannot fill the cache.
func TestHostVariantsShareEntry(t *testing.T) {
	a, m, _ := newCacheApp(t)
	for _, host := range []string{"t.localhost", "T.LOCALHOST", "t.localhost:1", "t.localhost:2", "t.localhost."} {
		if rec := get(a, host, "/p/about"); rec.Code != 200 {
			t.Fatalf("%s = %d", host, rec.Code)
		}
	}
	if m.renders["/p/about"] != 1 || a.cache.Len() != 1 {
		t.Errorf("renders %d, entries %d, want 1 and 1", m.renders["/p/about"], a.cache.Len())
	}
}

// HEAD may be answered from the cache but never fills it.
func TestHeadNeverFills(t *testing.T) {
	a, m, _ := newCacheApp(t)
	head := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("HEAD", "/p/about", nil)
		req.Host = "t.localhost"
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		return rec
	}
	head()
	if a.cache.Len() != 0 {
		t.Fatal("a HEAD filled the cache")
	}
	get(a, "t.localhost", "/p/about")
	if rec := head(); rec.Code != 200 || m.renders["/p/about"] != 2 {
		t.Errorf("HEAD after GET = %d, renders %d, want 200 from the cache (2 renders)", rec.Code, m.renders["/p/about"])
	}
}

// A menu that could not be read leaves the footer empty: neither the fragment showing it nor the page is stored,
// so the next visitor reads the menu again instead of getting the empty one until the next change.
func TestMenuReadErrorNotStored(t *testing.T) {
	a, m, siteID := newCacheApp(t)
	items := []menus.Item{{ID: -1, Kind: menus.KindLink, URL: "/a", Labels: map[string]string{"en": "A"}}}
	if err := a.menus.Save(context.Background(), siteID, "footer", items, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("ALTER TABLE core_menu_items RENAME TO core_menu_items_gone"); err != nil {
		t.Fatal(err)
	}
	broken := get(a, "t.localhost", "/f/one").Body.String()
	if !strings.Contains(broken, "<footer> run 1</footer>") {
		t.Fatalf("broken render:\n%s", broken)
	}
	if n := a.cache.Len(); n != 0 {
		t.Errorf("render with a failed menu read stored %d entries, want 0 (fragment and page)", n)
	}
	if _, err := a.db.Exec("ALTER TABLE core_menu_items_gone RENAME TO core_menu_items"); err != nil {
		t.Fatal(err)
	}
	healed := get(a, "t.localhost", "/f/one").Body.String()
	if !strings.Contains(healed, "<footer>[A] run 2</footer>") {
		t.Errorf("after the read works again:\n%s", healed)
	}
	if m.renders["/f/one"] != 2 || a.cache.Len() == 0 {
		t.Errorf("renders %d, cache entries %d: the healthy render was not stored", m.renders["/f/one"], a.cache.Len())
	}
}

// On a prefixed site /en/p/about and /p/about are served alike (the language stripped); the cached page of the
// first is never the answer to the second, which is sent to it, and that 302 is never stored.
func TestRenderCachePrefixed(t *testing.T) {
	m := &cacheMod{renders: map[string]int{}, live: map[string]bool{}}
	a, _, _ := newApp(t, m)
	createSiteMode(t, a, "t.localhost", site.URLPrefixed)
	for range 2 {
		if rec := getWith(a, "t.localhost", "/en/p/about"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "about") {
			t.Fatalf("GET /en/p/about = %d %q, want the page", rec.Code, rec.Body)
		}
	}
	if m.renders["/p/about"] != 1 {
		t.Fatalf("renders = %d, want 1 (the second /en/p/about from the cache)", m.renders["/p/about"])
	}
	for i := range 2 {
		want302(t, getWith(a, "t.localhost", "/p/about"), "GET /p/about", "/en/p/about")
		if m.renders["/p/about"] != 2+i {
			t.Errorf("renders after /p/about #%d = %d, want %d (a 302 is never stored)", i+1, m.renders["/p/about"], 2+i)
		}
	}
	if rec := getWith(a, "t.localhost", "/en/p/about"); rec.Code != 200 || m.renders["/p/about"] != 3 {
		t.Errorf("GET /en/p/about again = %d, renders %d, want 200 from the cache", rec.Code, m.renders["/p/about"])
	}
}

// Switching the URL mode drops the site's cached pages at once: a cached unprefixed /p/about is not served after
// the switch, it is sent to /en/p/about.
func TestSiteURLModeDropsCache(t *testing.T) {
	m := &cacheMod{renders: map[string]int{}, live: map[string]bool{}}
	a, _, _ := newAppAdmin(t, "admin.localhost", m)
	e := adminOn(t, a, createSite(t, a, "t.localhost", "t"))
	for range 2 {
		if rec := getWith(a, "t.localhost", "/p/about"); rec.Code != 200 {
			t.Fatalf("GET /p/about = %d %s", rec.Code, rec.Body)
		}
	}
	if m.renders["/p/about"] != 1 || a.cache.Len() == 0 {
		t.Fatalf("renders %d, cache entries %d: the page is not cached", m.renders["/p/about"], a.cache.Len())
	}
	if rec := e.do("owner", "PUT", fmt.Sprintf("/sites/%d/url-mode", e.s.ID), map[string]string{"urlMode": "prefixed"}); rec.Code != 200 {
		t.Fatalf("PUT url-mode = %d %s", rec.Code, rec.Body)
	}
	want302(t, getWith(a, "t.localhost", "/p/about"), "GET /p/about after the switch", "/en/p/about")
	if rec := getWith(a, "t.localhost", "/en/p/about"); rec.Code != 200 {
		t.Errorf("GET /en/p/about = %d %s, want 200", rec.Code, rec.Body)
	}
}
