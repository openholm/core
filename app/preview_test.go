package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"

	"openholm.com/core/config"
	"openholm.com/core/module"
	"openholm.com/core/preview"
	"openholm.com/core/site"
)

// noteColl stores notes whose fields are {"text": …}; the draft and the live copy differ.
type noteColl struct {
	stubColl
	mu      sync.Mutex
	entries map[string]module.Entry
}

func (c *noteColl) Get(_ context.Context, siteID int64, id string) (module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok || e.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	return e, nil
}

func noteText(raw json.RawMessage) string {
	var f struct{ Text string }
	json.Unmarshal(raw, &f)
	return f.Text
}

// noteMod serves live notes at /n/{id} and previews their drafts, both with the "note" template.
type noteMod struct {
	coll    *noteColl
	expired bool   // also define the theme's "preview-expired" template
	bar     string // when set, also define the theme's "preview-bar" template with this body
	body    string // the body start tag of the "note" page; "<body>" when empty
}

func (m noteMod) Info() module.Info { return module.Info{Name: "notes", Version: "0.1.0"} }
func (m noteMod) Register(r module.Registrar) error {
	body := m.body
	if body == "" {
		body = "<body>"
	}
	files := fstest.MapFS{"note.html": {Data: []byte(`{{define "note"}}<!doctype html>
<html lang="{{.Locale}}"><HEAD lang="en"><title>note</title></HEAD>
` + body + `{{if .Preview}}<div data-openholm-block="b1" style="display:contents">{{end}}<p>{{.Data}}</p>{{if .Preview}}</div>{{end}}</BODY></html>{{end}}`)}}
	if m.expired {
		files["expired.html"] = &fstest.MapFile{Data: []byte(`{{define "preview-expired"}}<p>theme says gone</p>{{end}}`)}
	}
	if m.bar != "" {
		files["bar.html"] = &fstest.MapFile{Data: []byte(`{{define "preview-bar"}}` + m.bar + `{{end}}`)}
	}
	r.Templates(files)
	rd := r.Renderer()
	r.PublicRoute("GET", "/n/{id}", func(w http.ResponseWriter, req *http.Request) {
		s, _ := site.FromContext(req.Context())
		e, err := m.coll.Get(req.Context(), s.ID, chi.URLParam(req, "id"))
		if err != nil || e.Live == nil {
			rd.NotFound(w, req)
			return
		}
		rd.Render(w, req, http.StatusOK, "note", noteText(e.Live.Fields))
	})
	r.Collection(module.CollectionDef{
		Type: "notes.note", Label: "Notes", Section: "content", Impl: m.coll,
		Preview: func(w http.ResponseWriter, req *http.Request, e module.Entry) {
			rd.Render(w, req, http.StatusOK, "note", noteText(e.Fields))
		},
	})
	return nil
}

type previewEnv struct {
	a      *App
	coll   *noteColl
	s1, s2 site.Site
	now    time.Time
}

const testAdminOrigin = "http://admin.localhost:5173"

func newPreviewEnv(t *testing.T, expiredTemplate bool) *previewEnv {
	t.Helper()
	return newPreviewEnvWith(t, noteMod{expired: expiredTemplate}, testdataTheme(), "t")
}

// newPreviewEnvWith is newPreviewEnv with the notes module m (its coll is filled in) and the sites on theme th (id).
func newPreviewEnvWith(t *testing.T, m noteMod, th module.Theme, themeID string) *previewEnv {
	t.Helper()
	quietLogs(t)
	ctx := context.Background()
	coll := &noteColl{entries: map[string]module.Entry{}}
	m.coll = coll
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(),
		AdminHost: "admin.localhost", DevAdminPort: "5173", DevSitePort: "8080"}
	a, err := New(ctx, cfg, m, th)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e := &previewEnv{a: a, coll: coll, now: time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)}
	a.now = func() time.Time { return e.now }
	e.s1, e.s2 = createSite(t, a, "one.localhost", themeID), createSite(t, a, "two.localhost", themeID)
	live := &module.LiveCopy{Slug: "n1", Fields: json.RawMessage(`{"text":"live words"}`)}
	coll.entries["n1"] = module.Entry{ID: "n1", SiteID: e.s1.ID, Slug: "n1", Status: "published",
		Fields: json.RawMessage(`{"text":"draft words"}`), Live: live}
	return e
}

func (e *previewEnv) token(t *testing.T, siteID int64, entry string, kind string, ttl time.Duration) string {
	t.Helper()
	raw, err := e.a.previews.Create(context.Background(), siteID, "notes.note", entry, kind, ttl, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPreviewRendersDraft(t *testing.T) {
	e := newPreviewEnv(t, false)
	raw := e.token(t, e.s1.ID, "n1", preview.KindPanel, time.Hour)
	rec := get(e.a, "one.localhost:8080", "/_preview/"+raw)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<p>draft words</p>") {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body)
	}
	pub := get(e.a, "one.localhost:8080", "/n/n1")
	body := pub.Body.String()
	if pub.Code != http.StatusOK || !strings.Contains(body, "<p>live words</p>") {
		t.Fatalf("public = %d %s", pub.Code, body)
	}
	// The public page carries no preview marks, bridge or preview headers.
	for _, bad := range []string{"data-openholm-block", "bridge.js", "noindex", "openholm-preview-bar"} {
		if strings.Contains(body, bad) {
			t.Errorf("public page has %q:\n%s", bad, body)
		}
	}
	if pub.Header().Get("X-Robots-Tag") != "" || pub.Header().Get("Content-Security-Policy") != "" {
		t.Errorf("public headers = %v", pub.Header())
	}
}

func TestPreviewHeadersAndBridge(t *testing.T) {
	e := newPreviewEnv(t, false)
	raw := e.token(t, e.s1.ID, "n1", preview.KindShare, 24*time.Hour)
	rec := get(e.a, "one.localhost:8080", "/_preview/"+raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body)
	}
	h := rec.Header()
	for k, want := range map[string]string{
		"Cache-Control":           "no-store",
		"X-Robots-Tag":            "noindex",
		"Referrer-Policy":         "no-referrer",
		"Content-Security-Policy": "frame-ancestors " + testAdminOrigin,
	} {
		if got := h.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	body := rec.Body.String()
	meta := `<HEAD lang="en"><meta name="robots" content="noindex"><meta name="referrer" content="no-referrer">`
	script := `<script src="/_openholm/bridge.js?v=` + preview.BridgeVersion + `" data-admin-origin="` + testAdminOrigin + `" defer></script></BODY>`
	block := `<div data-openholm-block="b1" style="display:contents"><p>draft words</p></div>`
	for _, want := range []string{meta, script, block} {
		if !strings.Contains(body, want) {
			t.Errorf("preview lacks %q:\n%s", want, body)
		}
	}
	if strings.Count(body, "bridge.js") != 1 || strings.Count(body, `name="robots"`) != 1 || strings.Count(body, `name="referrer"`) != 1 {
		t.Errorf("tags inserted more than once:\n%s", body)
	}

	// The bridge itself: fixed content, immutable under its version.
	js := get(e.a, "two.localhost", "/_openholm/bridge.js?v="+preview.BridgeVersion)
	if js.Code != http.StatusOK || !bytes.Equal(js.Body.Bytes(), preview.Bridge) {
		t.Fatalf("bridge = %d", js.Code)
	}
	if ct := js.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("bridge Content-Type = %q", ct)
	}
	if cc := js.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("bridge Cache-Control = %q", cc)
	}
	if cc := get(e.a, "two.localhost", "/_openholm/bridge.js").Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("unversioned bridge Cache-Control = %q, want no-cache", cc)
	}
}

// wantExpired checks the 410 answer and its headers.
func wantExpired(t *testing.T, e *previewEnv, host, raw, want string) {
	t.Helper()
	rec := get(e.a, host, "/_preview/"+raw)
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("%s/_preview/%s = %d %s, want 410 with %q", host, raw, rec.Code, rec.Body, want)
	}
	if strings.Contains(rec.Body.String(), "draft words") {
		t.Errorf("expired answer leaks the draft")
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Robots-Tag") != "noindex" ||
		rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("expired headers = %v", rec.Header())
	}
}

const expiredCopy = "This preview link has expired"

func TestPreviewTokenScoping(t *testing.T) {
	e := newPreviewEnv(t, false)
	raw := e.token(t, e.s1.ID, "n1", preview.KindShare, 24*time.Hour)
	// A token of site 1 on the host of site 2.
	wantExpired(t, e, "two.localhost", raw, expiredCopy)
	// A token naming an entry of another site.
	foreign := e.token(t, e.s2.ID, "n1", preview.KindShare, 24*time.Hour)
	wantExpired(t, e, "two.localhost", foreign, expiredCopy)
	// A token of site 1 whose entry id exists on site 2: the host's site must be the token's.
	e.coll.entries["n2"] = module.Entry{ID: "n2", SiteID: e.s2.ID, Slug: "n2", Fields: json.RawMessage(`{"text":"draft words"}`)}
	crossed := e.token(t, e.s1.ID, "n2", preview.KindShare, 24*time.Hour)
	wantExpired(t, e, "two.localhost", crossed, expiredCopy)
	// Unknown and malformed tokens.
	wantExpired(t, e, "one.localhost", strings.Repeat("A", 43), expiredCopy)
	wantExpired(t, e, "one.localhost", "x", expiredCopy)
	// Revoked.
	tok, err := e.a.previews.Resolve(context.Background(), raw, e.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.a.previews.Revoke(context.Background(), e.s1.ID, tok.ID); err != nil {
		t.Fatal(err)
	}
	wantExpired(t, e, "one.localhost", raw, expiredCopy)
	// Expired.
	panel := e.token(t, e.s1.ID, "n1", preview.KindPanel, time.Hour)
	if rec := get(e.a, "one.localhost", "/_preview/"+panel); rec.Code != http.StatusOK {
		t.Fatalf("fresh panel token = %d", rec.Code)
	}
	e.now = e.now.Add(time.Hour)
	wantExpired(t, e, "one.localhost", panel, expiredCopy)
}

func TestPreviewExpiredThemeTemplate(t *testing.T) {
	e := newPreviewEnv(t, true)
	wantExpired(t, e, "one.localhost", "x", "theme says gone")
}

func TestPreviewEntryGone(t *testing.T) {
	e := newPreviewEnv(t, false)
	raw := e.token(t, e.s1.ID, "n1", preview.KindShare, 24*time.Hour)
	delete(e.coll.entries, "n1")
	wantExpired(t, e, "one.localhost", raw, expiredCopy)
	// A token of a type nobody registers (any more).
	other, err := e.a.previews.Create(context.Background(), e.s1.ID, "gone.type", "n1", preview.KindShare, time.Hour, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	wantExpired(t, e, "one.localhost", other, expiredCopy)
}

// A preview shows the current theme unless its address names another theme of the site's test.
func TestPreviewTheme(t *testing.T) {
	quietLogs(t)
	e := newABEnv(t)
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	e.a.now = func() time.Time { return now }
	e.coll.entries["n1"] = module.Entry{ID: "n1", SiteID: e.s.ID, Fields: json.RawMessage(`{"text":"draft words"}`)}
	raw, err := e.a.previews.Create(context.Background(), e.s.ID, "notes.note", "n1", preview.KindPanel,
		time.Hour, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	path := "/_preview/" + raw
	check := func(state string, want map[string]string, hdr ...string) {
		t.Helper()
		for query, id := range want {
			rec := e.get(path+query, hdr...)
			what := state + " " + query
			wantTheme(t, rec, what, http.StatusOK, "NOTE", id)
			wantNoCookie(t, rec, what)
			if v := rec.Header().Values("Vary"); len(v) != 0 {
				t.Errorf("%s: Vary = %q, want none", what, v)
			}
			if strings.Contains(rec.Body.String(), "openholmThemeTest") {
				t.Errorf("%s: the page has the test script: %s", what, rec.Body)
			}
		}
	}
	check("no test", map[string]string{"": "a", "?theme=b": "a"})

	arms := []site.Arm{{Theme: "b", Share: 50}}
	if err := e.a.SaveThemeTest(context.Background(), e.s.ID, "t1", arms, 0); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"": "a", "?theme=b": "b", "?theme=a": "a", "?theme=c": "a", "?theme=nope": "a",
		"?theme=": "a"}
	check("draft", want)
	e.start(t, arms...)
	check("running", want)
	// The visitor's cookie of the test counts for nothing in a preview.
	check("running with a cookie", want, "Cookie", cookie("t1.b"))

	now = now.Add(2 * time.Hour)
	rec := e.get(path + "?theme=b")
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "This preview link has expired") {
		t.Errorf("expired = %d %s", rec.Code, rec.Body)
	}
}

func TestAdminCSPFrameSrc(t *testing.T) {
	e := newPreviewEnv(t, false)
	if _, err := e.a.db.Exec("INSERT INTO core_site_hosts (host, site_id) VALUES ('example.com', ?)", e.s2.ID); err != nil {
		t.Fatal(err)
	}
	rec := get(e.a, "admin.localhost:5173", "/")
	csp := rec.Header().Get("Content-Security-Policy")
	want := "frame-src 'self' https://example.com http://one.localhost:8080 http://two.localhost:8080"
	if csp != testCSP+"; "+want {
		t.Errorf("CSP = %q, want the base policy and %q", csp, want)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("X-Frame-Options = %q", rec.Header().Get("X-Frame-Options"))
	}
	// A host that could break out of the directive is left out.
	if _, err := e.a.db.Exec("INSERT INTO core_site_hosts (host, site_id) VALUES ('evil.com; script-src *', ?)", e.s2.ID); err != nil {
		t.Fatal(err)
	}
	if csp := get(e.a, "admin.localhost", "/").Header().Get("Content-Security-Policy"); strings.Contains(csp, "evil") {
		t.Errorf("CSP = %q", csp)
	}
}
