package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/module"
	"openholm.com/core/site"
)

// fallbackMod registers fallbacks that record the order they ran in and answer for chosen paths.
func fallbackMod(ran *[]string) module.Module {
	return regMod{"fb", func(r module.Registrar) {
		mk := func(name, answers string) func(http.ResponseWriter, *http.Request) bool {
			return func(w http.ResponseWriter, req *http.Request) bool {
				*ran = append(*ran, name)
				if req.URL.Path != answers {
					return false
				}
				http.Redirect(w, req, "/moved-by-"+name, http.StatusMovedPermanently)
				return true
			}
		}
		r.Fallback(20, mk("late", "/x"))
		r.Fallback(10, mk("early", "/y"))
		r.Fallback(10, mk("early2", "/y")) // same order: registration order decides
		r.Templates(fstest.MapFS{"404.html": {Data: []byte(`{{define "404"}}<p>no such page</p>{{end}}`)}})
		r.PublicRoute("GET", "/page", func(w http.ResponseWriter, req *http.Request) {
			r.Renderer().NotFound(w, req) // a module's own miss goes through the same chain
		})
	}}
}

func TestFallbacksRunInOrderFirstWins(t *testing.T) {
	var ran []string
	a, _, _ := newApp(t, fallbackMod(&ran))
	createSite(t, a, "t.localhost", "t")

	rec := get(a, "t.localhost", "/y")
	if rec.Code != 301 || rec.Header().Get("Location") != "/moved-by-early" {
		t.Errorf("/y = %d %q, want 301 by early", rec.Code, rec.Header().Get("Location"))
	}
	if got := strings.Join(ran, ","); got != "early" {
		t.Errorf("ran = %s, want early only (the first true wins)", got)
	}

	ran = nil
	rec = get(a, "t.localhost", "/x")
	if rec.Code != 301 || rec.Header().Get("Location") != "/moved-by-late" {
		t.Errorf("/x = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := strings.Join(ran, ","); got != "early,early2,late" {
		t.Errorf("ran = %s, want early,early2,late", got)
	}
}

func TestNoFallbackAnswersGivesTheTheme404(t *testing.T) {
	var ran []string
	a, _, _ := newApp(t, fallbackMod(&ran))
	createSite(t, a, "t.localhost", "t")
	for _, path := range []string{"/nothing/here", "/page"} {
		rec := get(a, "t.localhost", path)
		if rec.Code != 404 || !strings.Contains(rec.Body.String(), "no such page") {
			t.Errorf("%s = %d %q, want the theme 404", path, rec.Code, rec.Body)
		}
	}
}

func TestNotFoundWithoutThemeTemplateIsPlain404(t *testing.T) {
	a, _, _ := newApp(t, regMod{"nf", func(r module.Registrar) {
		r.PublicRoute("GET", "/page", func(w http.ResponseWriter, req *http.Request) { r.Renderer().NotFound(w, req) })
	}})
	createSite(t, a, "p.localhost", "t")
	rec := get(a, "p.localhost", "/page")
	if rec.Code != 404 {
		t.Errorf("status = %d, want 404 (not the 500 a missing template gives Render)", rec.Code)
	}
}

func TestFallbackNilIsRegistrationError(t *testing.T) {
	_, err := New(t.Context(), testConfig(t), regMod{"bad", func(r module.Registrar) { r.Fallback(1, nil) }})
	if err == nil || !strings.Contains(err.Error(), "Fallback") {
		t.Errorf("err = %v", err)
	}
}

// anyPageMod renders "px" with 200 at every GET and POST path but /missing, which goes through NotFound; fb, when
// set, builds a fallback from the module's renderer.
func anyPageMod(fb func(rd module.Renderer) func(http.ResponseWriter, *http.Request) bool) module.Module {
	return regMod{"px", func(r module.Registrar) {
		r.Templates(fstest.MapFS{"px.html": {Data: []byte(
			`{{define "px"}}<p>page {{.Data}}</p>{{end}}{{define "404"}}<p>no such page</p>{{end}}`)}})
		rd := r.Renderer()
		page := func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/missing" {
				rd.NotFound(w, req)
				return
			}
			rd.Render(w, req, http.StatusOK, "px", req.Method+" "+req.URL.Path)
		}
		r.PublicRoute("GET", "/*", page)
		r.PublicRoute("POST", "/*", page)
		if fb != nil {
			r.Fallback(10, fb(rd))
		}
	}}
}

func createSiteMode(t *testing.T, a *App, host string, mode site.URLMode) site.Site {
	t.Helper()
	s, err := a.Sites().Create(context.Background(), site.CreateInput{
		Name: "Test Site", Host: host, DefaultLocale: "en", Theme: "t", URLMode: mode,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// serve sends method target (a raw request target: escapes and "//" kept) to host.
func serve(a *App, method, host, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec
}

// want302 checks the redirect of an unprefixed page address to loc.
func want302(t *testing.T, rec *httptest.ResponseRecorder, what, loc string) {
	t.Helper()
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != loc ||
		rec.Header().Get("Cache-Control") != "no-store" || rec.Body.Len() != 0 {
		t.Errorf("%s = %d Location %q Cache-Control %q body %q, want 302 to %q, no-store, no body", what, rec.Code,
			rec.Header().Get("Location"), rec.Header().Get("Cache-Control"), rec.Body, loc)
	}
}

func TestRenderPrefixedRedirects(t *testing.T) {
	a, _, _ := newApp(t, anyPageMod(nil))
	createSiteMode(t, a, "p.localhost", site.URLPrefixed)
	want302(t, serve(a, "GET", "p.localhost", "/about?x=1"), "GET /about?x=1", "/en/about?x=1")
	want302(t, serve(a, "GET", "p.localhost", "/"), "GET /", "/en/")
	want302(t, serve(a, "HEAD", "p.localhost", "/about"), "HEAD /about", "/en/about")
}

func TestRenderPrefixedKeepsEscapes(t *testing.T) {
	a, _, _ := newApp(t, anyPageMod(nil))
	createSiteMode(t, a, "p.localhost", site.URLPrefixed)
	want302(t, serve(a, "GET", "p.localhost", "/caf%C3%A9?x=1"), "GET /caf%C3%A9?x=1", "/en/caf%C3%A9?x=1")
	rec := serve(a, "GET", "p.localhost", "//evil")
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound || !strings.HasPrefix(loc, "/en/") ||
		strings.HasPrefix(loc, "//") {
		t.Errorf("GET //evil = %d Location %q, want 302 to /en/…, never //", rec.Code, loc)
	}
	want302(t, rec, "GET //evil", "/en/evil")
}

func TestRenderPrefixedOnlyPages(t *testing.T) {
	a, _, _ := newApp(t, anyPageMod(nil))
	s := createSiteMode(t, a, "p.localhost", site.URLPrefixed)
	page := func(rec *httptest.ResponseRecorder, what string, status int, body string) {
		t.Helper()
		if rec.Code != status || rec.Header().Get("Location") != "" || !strings.Contains(rec.Body.String(), body) {
			t.Errorf("%s = %d Location %q body %q, want %d with %q, no Location", what, rec.Code,
				rec.Header().Get("Location"), rec.Body, status, body)
		}
	}
	page(serve(a, "POST", "p.localhost", "/about"), "POST /about", http.StatusOK, "page POST /about")
	page(serve(a, "GET", "p.localhost", "/missing"), "GET /missing", http.StatusNotFound, "no such page")
	page(serve(a, "GET", "p.localhost", "/en/about"), "GET /en/about", http.StatusOK, "page GET /about")

	// A preview is never sent elsewhere; the same request without the preview mark is.
	render := func(preview bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/about", nil)
		ctx := site.WithUnprefixed(site.WithLocale(site.WithSite(req.Context(), s), "en"))
		if preview {
			ctx = context.WithValue(ctx, previewKey{}, true)
		}
		rec := httptest.NewRecorder()
		renderer{a}.Render(rec, req.WithContext(ctx), http.StatusOK, "px", "draft")
		return rec
	}
	page(render(true), "preview /about", http.StatusOK, "page draft")
	want302(t, render(false), "render /about", "/en/about")
}

func TestRenderUnprefixedSiteUnchanged(t *testing.T) {
	a, _, _ := newApp(t, anyPageMod(nil))
	createSiteMode(t, a, "u.localhost", site.URLUnprefixed)
	createSiteMode(t, a, "e.localhost", "") // the store's default
	for _, c := range []struct{ method, target, golden string }{
		{"GET", "/about", "<p>page GET /about</p>"},
		{"GET", "/about?x=1", "<p>page GET /about</p>"},
		{"GET", "/", "<p>page GET /</p>"},
		{"GET", "/caf%C3%A9", "<p>page GET /café</p>"},
		{"HEAD", "/about", ""},
		{"POST", "/about", "<p>page POST /about</p>"},
	} {
		u := serve(a, c.method, "u.localhost", c.target)
		e := serve(a, c.method, "e.localhost", c.target)
		for host, rec := range map[string]*httptest.ResponseRecorder{"u": u, "e": e} {
			if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" || rec.Body.String() != c.golden {
				t.Errorf("%s %s %s = %d Location %q body %q, want 200 %q", host, c.method, c.target, rec.Code,
					rec.Header().Get("Location"), rec.Body, c.golden)
			}
		}
		if u.Body.String() != e.Body.String() {
			t.Errorf("%s %s: unprefixed %q, empty mode %q", c.method, c.target, u.Body, e.Body)
		}
	}
}

func TestRenderPrefixedFallbackWins(t *testing.T) {
	a, _, _ := newApp(t, anyPageMod(func(module.Renderer) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path != "/about" {
				return false
			}
			http.Redirect(w, req, "/new", http.StatusMovedPermanently)
			return true
		}
	}))
	createSiteMode(t, a, "p.localhost", site.URLPrefixed)
	rec := serve(a, "GET", "p.localhost", "/about")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/new" {
		t.Errorf("GET /about = %d %q, want the fallback's 301 /new", rec.Code, rec.Header().Get("Location"))
	}
	want302(t, serve(a, "GET", "p.localhost", "/other"), "GET /other", "/en/other")
}

// headerCounter counts the statuses written through it.
type headerCounter struct {
	http.ResponseWriter
	n int
}

func (c *headerCounter) WriteHeader(code int) {
	c.n++
	c.ResponseWriter.WriteHeader(code)
}

func TestRenderPrefixedFallbackReentry(t *testing.T) {
	runs, writes := 0, 0
	a, _, _ := newApp(t, anyPageMod(func(rd module.Renderer) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path != "/about" {
				return false
			}
			runs++
			cw := &headerCounter{ResponseWriter: w}
			rd.Render(cw, req, http.StatusOK, "px", "from the fallback") // the same request, rendered again
			writes += cw.n
			return true
		}
	}))
	createSiteMode(t, a, "p.localhost", site.URLPrefixed)
	want302(t, serve(a, "GET", "p.localhost", "/about"), "GET /about", "/en/about")
	if runs != 1 || writes != 1 {
		t.Errorf("fallback runs = %d, statuses written in it = %d, want 1 and 1", runs, writes)
	}
}
