package site

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// localeEnv is a site "p.localhost" (primary) + "old.localhost" with en (default), uk (shown) and
// ru (hidden), behind Middleware with a next handler that echoes the language and the path it got.
func localeEnv(t *testing.T) http.Handler {
	t.Helper()
	ctx := context.Background()
	s := newStore(t)
	st, err := s.Create(ctx, CreateInput{Name: "p", Host: "p.localhost", DefaultLocale: "en", Theme: "default"})
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"uk", "ru"} {
		if err := s.AddLocale(ctx, st.ID, code); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetLocaleHidden(ctx, st.ID, "ru", true); err != nil {
		t.Fatal(err)
	}
	if err := s.AddHost(ctx, st.ID, "old.localhost"); err != nil {
		t.Fatal(err)
	}
	return Middleware(s, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(LocaleFrom(r.Context()) + " " + r.URL.EscapedPath()))
	}))
}

func serve(h http.Handler, host, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestLocalePrefixRouting(t *testing.T) {
	h := localeEnv(t)
	for _, c := range []struct{ path, want string }{
		{"/uk/about", "uk /about"},
		{"/uk/", "uk /"},
		{"/about", "en /about"},
		{"/", "en /"},
		{"/fr/x", "en /fr/x"},   // not a language of the site: the modules see it (no route → 404)
		{"/ukx/a", "en /ukx/a"}, // a longer first segment is not a prefix
		{"/_preview/tok", "en /_preview/tok"},
		{"/uk%2Fx", "en /uk%2Fx"},         // an encoded slash does not end the prefix
		{"/uk/a%2Fb", "uk /a%2Fb"},        // and stays encoded after it
		{"/%75k/about", "en /%75k/about"}, // an escaped spelling is no prefix
	} {
		rec := serve(h, "p.localhost", c.path)
		if rec.Code != 200 || rec.Body.String() != c.want {
			t.Errorf("GET %s = %d %q, want 200 %q", c.path, rec.Code, rec.Body.String(), c.want)
		}
	}
	// A language prefix without the slash goes to the language's root.
	rec := serve(h, "p.localhost", "/uk?a=1")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/uk/?a=1" {
		t.Errorf("GET /uk = %d %q, want 301 /uk/?a=1", rec.Code, rec.Header().Get("Location"))
	}
}

func TestDefaultPrefix301(t *testing.T) {
	h := localeEnv(t)
	for _, c := range []struct{ path, want string }{
		{"/en", "/"},
		{"/en/", "/"},
		{"/en/about?x=1", "/about?x=1"},
		{"/en//evil.example/x", "/evil.example/x"}, // never a protocol-relative Location
		{`/en/\evil.example`, "/%5Cevil.example"},
		{"/en/a%2Fb?q=1", "/a%2Fb?q=1"},
	} {
		rec := serve(h, "p.localhost", c.path)
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != c.want {
			t.Errorf("GET %s = %d %q, want 301 %q", c.path, rec.Code, rec.Header().Get("Location"), c.want)
		}
	}
}

func TestDefaultPrefixWithEncodedSlashIsNoPrefix(t *testing.T) {
	h := localeEnv(t)
	if rec := serve(h, "p.localhost", "/en%2Fabout"); rec.Code != 200 || rec.Body.String() != "en /en%2Fabout" {
		t.Errorf("GET /en%%2Fabout = %d %q %q, want it served as is", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
}

func TestPrefixedCorePaths404(t *testing.T) {
	h := localeEnv(t)
	for _, p := range []string{"/uk/_assets/x.css", "/uk/_preview/tok", "/uk/_openholm/bridge.js", "/uk/admin", "/uk/admin/x"} {
		if rec := serve(h, "p.localhost", p); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %q, want 404", p, rec.Code, rec.Body.String())
		}
	}
	if rec := serve(h, "p.localhost", "/uk/administration"); rec.Code != 200 {
		t.Errorf("GET /uk/administration = %d, want a page path", rec.Code)
	}
}

func TestHiddenLocale404(t *testing.T) {
	h := localeEnv(t)
	for _, p := range []string{"/ru/", "/ru/about", "/ru"} {
		if rec := serve(h, "p.localhost", p); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %q, want 404", p, rec.Code, rec.Body.String())
		}
	}
}

func TestLocaleQuery404(t *testing.T) {
	h := localeEnv(t)
	for _, p := range []string{"/about?locale=uk", "/?locale=", "/uk/about?a=1&locale=en"} {
		if rec := serve(h, "p.localhost", p); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %q, want 404", p, rec.Code, rec.Body.String())
		}
	}
	// The core's own paths are left alone.
	if rec := serve(h, "p.localhost", "/_preview/tok?locale=uk"); rec.Code != 200 {
		t.Errorf("GET /_preview/tok?locale=uk = %d, want 200", rec.Code)
	}
}

func TestNotFoundHandlerSeesSiteAndDefaultLocale(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	if err := s.AddLocale(ctx, st.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLocaleHidden(ctx, st.ID, "uk", true); err != nil {
		t.Fatal(err)
	}
	var got string
	nf := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur, _ := FromContext(r.Context())
		got = cur.Name + " " + LocaleFrom(r.Context())
		w.WriteHeader(http.StatusNotFound)
	})
	h := Middleware(s, nf)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("next ran") }))
	if rec := serve(h, "site.localhost", "/uk/x"); rec.Code != 404 || got != "site.test en" {
		t.Errorf("hidden: %d, notFound saw %q", rec.Code, got)
	}
}

func TestNonPrimaryHost301(t *testing.T) {
	h := localeEnv(t)
	for _, c := range []struct{ host, path, want string }{
		{"old.localhost", "/uk/about?x=1", "http://p.localhost/uk/about?x=1"},
		{"old.localhost:8080", "/", "http://p.localhost:8080/"},
		{"old.localhost", "/a%2Fb", "http://p.localhost/a%2Fb"},
	} {
		rec := serve(h, c.host, c.path)
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != c.want {
			t.Errorf("GET %s%s = %d %q, want 301 %q", c.host, c.path, rec.Code, rec.Header().Get("Location"), c.want)
		}
	}
	// Preview and the bridge work on any host of the site.
	if rec := serve(h, "old.localhost", "/_openholm/bridge.js"); rec.Code != 200 {
		t.Errorf("bridge on old host = %d, want 200", rec.Code)
	}
	if rec := serve(h, "p.localhost", "/uk/x"); rec.Code != 200 {
		t.Errorf("primary host = %d, want 200", rec.Code)
	}
}

// prefixedEnv is localeEnv on a prefixed site (or an unprefixed one): "p.localhost" (primary) and
// "old.localhost", en (default), uk (shown), de (hidden). The handler echoes the path, the language and
// the Unprefixed mark.
func prefixedEnv(t *testing.T, mode URLMode) (http.Handler, *int) {
	t.Helper()
	ctx := context.Background()
	s := newStore(t)
	st, err := s.Create(ctx, CreateInput{Name: "p", Host: "p.localhost", DefaultLocale: "en", Theme: "default", URLMode: mode})
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"uk", "de"} {
		if err := s.AddLocale(ctx, st.ID, code); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetLocaleHidden(ctx, st.ID, "de", true); err != nil {
		t.Fatal(err)
	}
	if err := s.AddHost(ctx, st.ID, "old.localhost"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	return Middleware(s, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprintf(w, "%s %s %t", r.URL.EscapedPath(), LocaleFrom(r.Context()), Unprefixed(r.Context()))
	})), &calls
}

func TestMiddlewarePrefixed(t *testing.T) {
	h, _ := prefixedEnv(t, URLPrefixed)
	for _, c := range []struct {
		host, target string
		code         int
		body         string // served: "path locale unprefixed"
		location     string // redirected
	}{
		{"p.localhost", "/en/about", 200, "/about en false", ""},
		{"p.localhost", "/en/", 200, "/ en false", ""},
		{"p.localhost", "/en", 301, "", "/en/"},
		{"p.localhost", "/en?q=1", 301, "", "/en/?q=1"},
		{"p.localhost", "/en/_x", 404, "", ""},
		{"p.localhost", "/en/admin", 404, "", ""},
		{"p.localhost", "/about", 200, "/about en true", ""},
		{"p.localhost", "/", 200, "/ en true", ""},
		{"p.localhost", "/uk/about", 200, "/about uk false", ""},
		{"p.localhost", "/uk", 301, "", "/uk/"},
		{"p.localhost", "/de/x", 404, "", ""},
		{"p.localhost", "/about?locale=uk", 404, "", ""},
		{"p.localhost", "/_assets/x", 200, "/_assets/x en false", ""},
		{"old.localhost", "/en/about", 301, "", "http://p.localhost/en/about"},
		{"old.localhost", "/about?x=1", 301, "", "http://p.localhost/about?x=1"},
	} {
		rec := serve(h, c.host, c.target)
		if rec.Code != c.code || rec.Body.String() != c.body && c.code == 200 || rec.Header().Get("Location") != c.location {
			t.Errorf("GET %s%s = %d %q %q, want %d %q %q", c.host, c.target, rec.Code, rec.Body.String(),
				rec.Header().Get("Location"), c.code, c.body, c.location)
		}
	}
}

func TestMiddlewareUnprefixedNeverMarks(t *testing.T) {
	h, _ := prefixedEnv(t, URLUnprefixed)
	for _, c := range []struct{ target, body string }{
		{"/about", "/about en false"},
		{"/", "/ en false"},
		{"/uk/about", "/about uk false"},
	} {
		if rec := serve(h, "p.localhost", c.target); rec.Code != 200 || rec.Body.String() != c.body {
			t.Errorf("GET %s = %d %q, want 200 %q", c.target, rec.Code, rec.Body.String(), c.body)
		}
	}
	rec := serve(h, "p.localhost", "/en/about")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/about" {
		t.Errorf("GET /en/about = %d %q, want 301 /about", rec.Code, rec.Header().Get("Location"))
	}
}
