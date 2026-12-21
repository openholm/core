package admin

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const wantCSP = "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

func useFS(t *testing.T, f fs.FS) {
	t.Helper()
	prev := distFS
	distFS = f
	t.Cleanup(func() { distFS = prev })
}

func testFS() fs.FS {
	return fstest.MapFS{
		"index.html":  {Data: []byte("<html>spa</html>")},
		"assets/a.js": {Data: []byte("console.log(1)")},
	}
}

func do(method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	Handler(nil).ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestIndexNoStoreAndHeaders(t *testing.T) {
	useFS(t, testFS())
	for _, p := range []string{"/", "/people/7", "/index.html", "/assets"} {
		rec := do("GET", p)
		if rec.Code != 200 || rec.Body.String() != "<html>spa</html>" {
			t.Errorf("GET %s = %d %q", p, rec.Code, rec.Body.String())
		}
		h := rec.Header()
		for k, v := range map[string]string{
			"Content-Type":            "text/html; charset=utf-8",
			"Cache-Control":           "no-store",
			"Content-Security-Policy": wantCSP,
			"X-Frame-Options":         "DENY",
			"Referrer-Policy":         "same-origin",
			"X-Content-Type-Options":  "nosniff",
		} {
			if h.Get(k) != v {
				t.Errorf("GET %s %s = %q, want %q", p, k, h.Get(k), v)
			}
		}
	}
}

func TestAssetsImmutable(t *testing.T) {
	useFS(t, testFS())
	rec := do("GET", "/assets/a.js")
	if rec.Code != 200 || rec.Body.String() != "console.log(1)" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if rec.Header().Get("Content-Security-Policy") != wantCSP {
		t.Error("asset lacks CSP")
	}
}

func TestMissingAssetIs404(t *testing.T) {
	useFS(t, testFS())
	for _, p := range []string{"/assets/nope.js", "/assets/", "/assets/../index.html"} {
		rec := do("GET", p)
		if rec.Code != 404 {
			t.Errorf("GET %s = %d, want 404", p, rec.Code)
		}
		if strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("GET %s cached as immutable", p)
		}
	}
}

func TestHeadAndMethods(t *testing.T) {
	useFS(t, testFS())
	if rec := do("HEAD", "/x"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d %q", rec.Code, rec.Body.String())
	}
	rec := do("POST", "/x")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST = %d Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

// TestEmbeddedIndex: / serves the embedded index page, whether it is the placeholder kept in git (it says the admin
// is not built) or the built admin that a release commit holds (it mounts the app on #root).
func TestEmbeddedIndex(t *testing.T) {
	rec := do("GET", "/")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "<title>Openholm admin</title>") {
		t.Fatalf("got %d %q", rec.Code, body)
	}
	placeholder := strings.Contains(body, "Openholm admin is not built")
	built := strings.Contains(body, `<div id="root"></div>`) && strings.Contains(body, `<script type="module"`)
	if placeholder == built {
		t.Errorf("index is neither the placeholder nor the built admin: %q", body)
	}
}

func TestIndexFrameSrc(t *testing.T) {
	useFS(t, testFS())
	h := Handler(func(*http.Request) []string { return []string{"https://a.example", "http://b.localhost:8080"} })
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if got, want := rec.Header().Get("Content-Security-Policy"), wantCSP+"; frame-src 'self' https://a.example http://b.localhost:8080"; got != want {
		t.Errorf("CSP = %q, want %q", got, want)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("X-Frame-Options dropped")
	}
	// No origins: the policy stays self-only.
	rec = httptest.NewRecorder()
	Handler(func(*http.Request) []string { return nil }).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if got := rec.Header().Get("Content-Security-Policy"); got != wantCSP {
		t.Errorf("CSP without sites = %q", got)
	}
}

func TestAdminCSPAllowsBlob(t *testing.T) {
	useFS(t, testFS())
	csp := do("GET", "/").Header().Get("Content-Security-Policy")
	// Local files are previewed and the video poster captured from blob: URLs.
	for _, d := range []string{"img-src 'self' data: blob:", "media-src 'self' blob:"} {
		if !strings.Contains(csp, d+";") {
			t.Errorf("CSP %q lacks %q", csp, d)
		}
	}
	// With site origins framed, the admin's own files (a PDF of the raw route) can still be framed.
	rec := httptest.NewRecorder()
	Handler(func(*http.Request) []string { return []string{"https://a.example"} }).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.HasSuffix(csp, "; frame-src 'self' https://a.example") {
		t.Errorf("CSP with sites = %q, want frame-src 'self' first", csp)
	}
}
