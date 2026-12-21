package app

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"openholm.com/core/module"
	"openholm.com/core/site"
)

// errTheme is a theme with a "500" page (marker ERR500 and the theme string 500.title), a 404 that prints the request
// path, a page that renders and a template that fails at execution. Extra files replace or add to these.
func errTheme(t *testing.T, extra map[string]string) module.Theme {
	t.Helper()
	files := map[string]string{
		"templates/500.html": `{{define "500"}}<!doctype html><html lang="{{ .Locale }}"><head><title>{{ .SiteName }}</title>` +
			`</head><body><p>ERR500 {{ .T "500.title" }}</p></body></html>{{end}}`,
		"templates/404.html":  `{{define "404"}}<p>path={{ .RequestPath }}</p>{{end}}`,
		"templates/ok.html":   `{{define "ok"}}<html><head></head><body>ok</body></html>{{end}}`,
		"templates/fail.html": `{{define "fail"}}<p>start{{ .Nope.Field }}{{end}}`,
		"i18n/en.json":        `{"500.title":"It broke"}`,
		"i18n/uk.json":        `{"500.title":"Зламалося"}`,
	}
	for name, body := range extra {
		if body == "" {
			delete(files, name)
			continue
		}
		files[name] = body
	}
	return testTheme(t, "e", files)
}

// errMod is a module whose public routes fail in the ways a page can.
func errMod() module.Module {
	return regMod{"em", func(r module.Registrar) {
		rd := r.Renderer()
		r.PublicRoute("GET", "/http-error", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "5")
			http.Error(w, "boom", http.StatusInternalServerError)
		})
		r.PublicRoute("GET", "/panic", func(http.ResponseWriter, *http.Request) { panic("kaput") })
		r.PublicRoute("GET", "/fail", func(w http.ResponseWriter, req *http.Request) { rd.Render(w, req, 200, "fail", nil) })
		r.PublicRoute("GET", "/ok", func(w http.ResponseWriter, req *http.Request) { rd.Render(w, req, 200, "ok", nil) })
		r.PublicRoute("GET", "/body-then-500", func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, "partial")
			w.WriteHeader(http.StatusInternalServerError)
		})
		// POST is not buffered by the render cache: errorPages sees these writes as they happen.
		r.PublicRoute("POST", "/body-then-500", func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, "partial")
			w.WriteHeader(http.StatusInternalServerError)
		})
		r.PublicRoute("POST", "/write-then-panic", func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, "partial")
			http.NewResponseController(w).Flush()
			panic("kaput after the body")
		})
		// io.Copy through the wrapped writer takes its ReadFrom. POST: errorPages sees the writes as they happen.
		r.PublicRoute("POST", "/copy", func(w http.ResponseWriter, req *http.Request) {
			io.Copy(w, onlyReader{bytes.NewReader(bytes.Repeat([]byte("x"), 100<<10))})
		})
		r.PublicRoute("POST", "/500-then-copy", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			io.Copy(w, onlyReader{strings.NewReader("leaked body")})
		})
		r.PublicRoute("GET", "/written", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			io.WriteString(w, "all good")
		})
		r.PublicRoute("GET", "/bad-request", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "bad input", http.StatusBadRequest)
		})
		r.PublicRoute("GET", "/not-found", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "nothing", http.StatusNotFound)
		})
	}}
}

// newErrApp is an App with errMod and the theme, and a site on it at e.localhost.
func newErrApp(t *testing.T, th module.Theme) (*App, site.Site) {
	t.Helper()
	a, _, _ := newApp(t, errMod(), th)
	return a, createSite(t, a, "e.localhost", "e")
}

// wantThemePage checks rec is the theme's 500 page.
func wantThemePage(t *testing.T, rec *httptest.ResponseRecorder, text string) {
	t.Helper()
	body := rec.Body.String()
	if rec.Code != http.StatusInternalServerError || !strings.Contains(body, "ERR500 "+text) {
		t.Fatalf("got %d %q, want 500 with the theme page", rec.Code, body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if cl := rec.Header().Get("Content-Length"); cl != "" && cl != strconv.Itoa(rec.Body.Len()) {
		t.Errorf("Content-Length = %q for a body of %d bytes (left from the handler)", cl, rec.Body.Len())
	}
}

func TestHandlerError500ServesThemePage(t *testing.T) {
	a, _ := newErrApp(t, errTheme(t, nil))
	rec := get(a, "e.localhost", "/http-error")
	wantThemePage(t, rec, "It broke")
	if strings.Contains(rec.Body.String(), "boom") {
		t.Errorf("the handler's text leaked: %q", rec.Body.String())
	}
}

func TestPanicServesThemePage(t *testing.T) {
	a, _ := newErrApp(t, errTheme(t, nil))
	wantThemePage(t, get(a, "e.localhost", "/panic"), "It broke")
	if rec := get(a, "e.localhost", "/ok"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ok") {
		t.Errorf("next request = %d %q, want 200", rec.Code, rec.Body.String())
	}

	// Through a real server the connection survives and the next request is served.
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	for _, path := range []string{"/panic", "/ok"} {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Host = "e.localhost"
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if want := map[string]int{"/panic": 500, "/ok": 200}[path]; resp.StatusCode != want {
			t.Errorf("%s = %d %q, want %d", path, resp.StatusCode, body, want)
		}
	}
}

func TestRenderFailureServesThemePage(t *testing.T) {
	a, _ := newErrApp(t, errTheme(t, nil))
	rec := get(a, "e.localhost", "/fail")
	wantThemePage(t, rec, "It broke")
	if body := rec.Body.String(); strings.Contains(body, "internal error") || strings.Contains(body, "<p>start") {
		t.Errorf("body %q, want only the theme page", body)
	}
}

func TestBroken500TemplateFallsBackToText(t *testing.T) {
	a, _ := newErrApp(t, errTheme(t, map[string]string{
		"templates/500.html": `{{define "500"}}<p>ERR500 {{ .Setting "x" }}</p>{{end}}`,
	}))
	for _, path := range []string{"/http-error", "/fail", "/panic"} {
		rec := get(a, "e.localhost", path)
		if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error\n" {
			t.Errorf("%s = %d %q, want 500 %q", path, rec.Code, rec.Body.String(), "internal error\n")
		}
	}
}

func TestNo500TemplateIsPlainText(t *testing.T) {
	a, _ := newErrApp(t, errTheme(t, map[string]string{"templates/500.html": ""}))
	for _, path := range []string{"/http-error", "/fail", "/panic"} {
		rec := get(a, "e.localhost", path)
		if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error\n" {
			t.Errorf("%s = %d %q, want 500 %q", path, rec.Code, rec.Body.String(), "internal error\n")
		}
	}
}

func TestBodyAlreadyWrittenIsLeftAlone(t *testing.T) {
	a, _ := newErrApp(t, errTheme(t, nil))
	if rec := get(a, "e.localhost", "/written"); rec.Code != http.StatusOK || rec.Body.String() != "all good" {
		t.Errorf("/written = %d %q, want 200 untouched", rec.Code, rec.Body.String())
	}
	rec := get(a, "e.localhost", "/body-then-500")
	if rec.Code != http.StatusOK || rec.Body.String() != "partial" {
		t.Errorf("/body-then-500 = %d %q, want the 200 already sent and no error page appended", rec.Code, rec.Body.String())
	}

	// Unbuffered (POST): the 500 after the body reaches errorPages, which leaves the response as it is.
	req := httptest.NewRequest("POST", "/body-then-500", nil)
	req.Host = "e.localhost"
	rec = httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "partial" {
		t.Errorf("POST /body-then-500 = %d %q, want the 200 already sent and no error page appended", rec.Code, rec.Body.String())
	}
}

// A panic once the response is under way cuts the connection: the client never sees a complete response, nor the
// error page appended to what was sent.
func TestPanicAfterBodyCutsResponse(t *testing.T) {
	a, _ := newErrApp(t, errTheme(t, nil))
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	req, _ := http.NewRequest("POST", srv.URL+"/write-then-panic", nil)
	req.Host = "e.localhost"
	resp, err := srv.Client().Do(req)
	if err != nil {
		return // cut before the headers: as good
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err == nil {
		t.Errorf("got a complete response %d %q, want the connection cut", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "ERR500") {
		t.Errorf("error page appended to the body: %q", body)
	}
}

func TestNon500StatusesUntouched(t *testing.T) {
	a, _ := newErrApp(t, errTheme(t, nil))
	for path, want := range map[string]struct {
		code int
		body string
	}{"/not-found": {404, "nothing\n"}, "/bad-request": {400, "bad input\n"}} {
		rec := get(a, "e.localhost", path)
		if rec.Code != want.code || rec.Body.String() != want.body {
			t.Errorf("%s = %d %q, want %d %q", path, rec.Code, rec.Body.String(), want.code, want.body)
		}
	}
}

func TestErrorPageLocale(t *testing.T) {
	a, s := newErrApp(t, errTheme(t, nil))
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/uk/http-error", "/uk/fail"} {
		rec := get(a, "e.localhost", path)
		wantThemePage(t, rec, "Зламалося")
		if !strings.Contains(rec.Body.String(), `<html lang="uk">`) {
			t.Errorf("%s: %q, want lang uk", path, rec.Body.String())
		}
	}
}

func TestErrorPageNoAnalytics(t *testing.T) {
	a, s := newErrApp(t, errTheme(t, nil))
	put(t, a, s.ID, "analytics", `{"snippet":`+jsonString(snippet)+`}`)
	if rec := get(a, "e.localhost", "/ok"); !strings.Contains(rec.Body.String(), "stats.example") {
		t.Fatalf("/ok = %q, want the snippet (the setting works)", rec.Body.String())
	}
	for _, path := range []string{"/http-error", "/fail", "/panic"} {
		rec := get(a, "e.localhost", path)
		wantThemePage(t, rec, "It broke")
		if strings.Contains(rec.Body.String(), "stats.example") {
			t.Errorf("%s carries the analytics snippet: %q", path, rec.Body.String())
		}
	}
}

func TestRequestPathOn404(t *testing.T) {
	a, s := newErrApp(t, errTheme(t, nil))
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	rec := get(a, "e.localhost", "/a/b%20c?q=1")
	if rec.Code != http.StatusNotFound || rec.Body.String() != "<p>path=/a/b c</p>" {
		t.Errorf("got %d %q, want 404 %q", rec.Code, rec.Body.String(), "<p>path=/a/b c</p>")
	}
	rec = get(a, "e.localhost", "/x/%3Cb%3E")
	if want := "<p>path=/x/&lt;b&gt;</p>"; rec.Body.String() != want {
		t.Errorf("got %q, want %q (escaped by html/template)", rec.Body.String(), want)
	}
	rec = get(a, "e.localhost", "/uk/no%20such")
	if want := "<p>path=/uk/no such</p>"; rec.Code != http.StatusNotFound || rec.Body.String() != want {
		t.Errorf("got %d %q, want 404 %q (the language prefix kept)", rec.Code, rec.Body.String(), want)
	}
}

// io.Copy into the wrapped writer keeps the body whole, hands it to the writer underneath through its own
// ReadFrom, and a copy after a swallowed 500 leaves the theme page alone.
func TestErrorWriterReadFrom(t *testing.T) {
	var _ io.ReaderFrom = (*errorWriter)(nil)

	a, _ := newErrApp(t, errTheme(t, nil))
	post := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, nil)
		req.Host = "e.localhost"
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := post("/copy")
	if rec.Code != http.StatusOK || rec.Body.String() != strings.Repeat("x", 100<<10) {
		t.Errorf("POST /copy = %d with %d bytes, want 200 and the 100 KB body intact", rec.Code, rec.Body.Len())
	}
	rec = post("/500-then-copy")
	wantThemePage(t, rec, "It broke")
	if strings.Contains(rec.Body.String(), "leaked") {
		t.Errorf("the body copied after the 500 leaked: %q", rec.Body.String())
	}

	// The writer underneath receives the copy through its own ReadFrom, and the response counts as started.
	under := &readFromRecorder{ResponseRecorder: httptest.NewRecorder()}
	ew := &errorWriter{ResponseWriter: under, st: &errorPageState{}}
	n, err := io.Copy(ew, onlyReader{strings.NewReader("payload")})
	if err != nil || n != 7 || under.Body.String() != "payload" {
		t.Errorf("io.Copy = %d, %v, body %q", n, err, under.Body)
	}
	if !under.readFrom || !ew.started {
		t.Errorf("underlying ReadFrom used = %v, started = %v, want both true", under.readFrom, ew.started)
	}
}

// readFromRecorder is a ResponseRecorder that notes its ReadFrom being used.
type readFromRecorder struct {
	*httptest.ResponseRecorder
	readFrom bool
}

func (r *readFromRecorder) ReadFrom(src io.Reader) (int64, error) {
	r.readFrom = true
	return io.Copy(r.ResponseRecorder, src)
}

// onlyReader hides WriterTo of the source, so io.Copy goes through the destination's ReadFrom.
type onlyReader struct{ io.Reader }

// The 500 template builds addresses in the site's URL mode: .URL gives "/en/" on a prefixed site, "/" and "/uk/"
// on an unprefixed one.
func TestErrorPageURLFollowsURLMode(t *testing.T) {
	th := func() module.Theme {
		return errTheme(t, map[string]string{"templates/500.html": `{{define "500"}}HOME={{ .URL .Locale "/" }} ABOUT={{ .URL .Locale "/about" }}{{end}}`})
	}
	for _, tc := range []struct {
		mode site.URLMode
		path string
		want string
	}{
		{site.URLUnprefixed, "/http-error", "HOME=/ ABOUT=/about"},
		{site.URLUnprefixed, "/uk/http-error", "HOME=/uk/ ABOUT=/uk/about"},
		{site.URLPrefixed, "/en/http-error", "HOME=/en/ ABOUT=/en/about"},
		{site.URLPrefixed, "/uk/http-error", "HOME=/uk/ ABOUT=/uk/about"},
	} {
		a, _, _ := newApp(t, errMod(), th())
		s, err := a.Sites().Create(context.Background(), site.CreateInput{
			Name: "Test Site", Host: "e.localhost", DefaultLocale: "en", Theme: "e", URLMode: tc.mode})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
			t.Fatal(err)
		}
		rec := get(a, "e.localhost", tc.path)
		if rec.Code != http.StatusInternalServerError || rec.Body.String() != tc.want {
			t.Errorf("%s %s: got %d %q, want 500 %q", tc.mode, tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
}
