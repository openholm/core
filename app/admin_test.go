package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openholm.com/core/config"
)

const testCSP = "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

func TestAdminHostServesSPA(t *testing.T) {
	a, _, _ := newAppAdmin(t, "admin.localhost", &helloMod{})
	for _, path := range []string{"/", "/people/7"} {
		rec := get(a, "admin.localhost:8080", path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("GET %s Content-Type = %q", path, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", path, cc)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); csp != testCSP {
			t.Errorf("GET %s CSP = %q", path, csp)
		}
		if !strings.Contains(rec.Body.String(), "Openholm admin") {
			t.Errorf("GET %s body %q is not the SPA index", path, rec.Body.String())
		}
	}
	if rec := get(a, "admin.localhost", "/_health"); rec.Code != 200 || rec.Body.String() != "ok\n" {
		t.Errorf("admin /_health = %d %q", rec.Code, rec.Body.String())
	}
}

func TestAdminHostServesAPI(t *testing.T) {
	a, _, _ := newAppAdmin(t, "admin.localhost", &helloMod{})
	rec := get(a, "admin.localhost", "/api/v1/auth/state")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"hasUsers":false,"signedIn":false,"mail":false,"brand":{"name":"","logoHasName":false,"signInNote":"","logo":null,"logoDark":null,"favicon":null}}` {
		t.Errorf("auth/state = %d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("auth/state Cache-Control = %q, want no-store", cc)
	}
	rec = get(a, "admin.localhost", "/api/v1/me")
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("Content-Type") != "application/problem+json" ||
		!strings.Contains(rec.Body.String(), `"code":"unauthenticated"`) {
		t.Errorf("anonymous /me = %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	rec = get(a, "admin.localhost", "/api/v1/nope")
	if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("unknown API path = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// The brand files are public and mounted beside the API, not behind the SPA's fallback.
func TestAdminHostServesBrandFiles(t *testing.T) {
	a, _, _ := newAppAdmin(t, "admin.localhost", &helloMod{})
	rec := get(a, "admin.localhost", "/api/brand.css")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/css; charset=utf-8" || rec.Body.Len() != 0 {
		t.Errorf("brand.css = %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if rec := get(a, "admin.localhost", "/api/brand/logo"); rec.Code != http.StatusNotFound {
		t.Errorf("unset logo = %d, want 404", rec.Code)
	}
}

func TestAdminAPINotOnSiteHost(t *testing.T) {
	a, _, _ := newAppAdmin(t, "admin.localhost", &helloMod{})
	createSite(t, a, "t.localhost", "t")
	rec := get(a, "t.localhost", "/api/v1/me")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `"error"`) || rec.Header().Get("Content-Type") == "application/json" {
		t.Errorf("site host answered like the admin API: %q", rec.Body.String())
	}
}

func TestTLSCheckAdminHost(t *testing.T) {
	a, _, _ := newAppAdmin(t, "admin.platform.test", &helloMod{})
	for _, c := range []struct {
		query string
		want  int
	}{
		{"?domain=admin.platform.test", 200},
		{"?domain=ADMIN.PLATFORM.TEST.", 200},
		{"?domain=other.platform.test", 404},
	} {
		rec := get(a, "caddy.internal", "/_tls/check"+c.query)
		if rec.Code != c.want {
			t.Errorf("%q: status = %d, want %d", c.query, rec.Code, c.want)
		}
	}
	if rec := get(a, "admin.platform.test", "/_tls/check?domain=admin.platform.test"); rec.Code != 200 {
		t.Errorf("tls check on the admin host = %d, want 200", rec.Code)
	}
}

func TestSiteAdminRedirect(t *testing.T) {
	a, _, _ := newAppAdmin(t, "admin.localhost", &helloMod{})
	createSite(t, a, "site.localhost", "t")
	rec := get(a, "site.localhost:8080", "/admin")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "http://admin.localhost:8080/?site=1" {
		t.Errorf("got %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = get(a, "site.localhost:8080", "/admin/anything")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "http://admin.localhost:8080/?site=1" {
		t.Errorf("subpath: got %d %q", rec.Code, rec.Header().Get("Location"))
	}

	b, _, _ := newAppAdmin(t, "admin.platform.test", &helloMod{})
	createSite(t, b, "platform.test", "t")
	req := httptest.NewRequest("GET", "/admin", nil)
	req.Host = "platform.test"
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	b.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != "https://admin.platform.test/?site=1" {
		t.Errorf("https: got %d %q", rr.Code, rr.Header().Get("Location"))
	}

	if rec := get(a, "unknown.localhost", "/admin"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown host /admin = %d, want 404", rec.Code)
	}
}

func TestSiteCreateRefusesAdminHost(t *testing.T) {
	a, _, _ := newAppAdmin(t, "admin.localhost", &helloMod{})
	err := a.RunCommand(context.Background(), []string{"site", "create", "--name", "x", "--host", "Admin.Localhost", "--locale", "en", "--theme", "t"})
	if err == nil || err.Error() != `host "admin.localhost" is the admin host` {
		t.Fatalf("err = %v", err)
	}
	if _, err := a.Sites().ByHost(context.Background(), "admin.localhost"); err == nil {
		t.Error("site was created")
	}
}

func TestStartFailsWhenSiteOwnsAdminHost(t *testing.T) {
	ctx := context.Background()
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "clash.localhost", "t")
	dir := a.cfg.DataDir // a stays open: on test-mode Postgres the last Close drops the database

	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: dir, AdminHost: "Clash.Localhost"}
	b, err := New(ctx, cfg, &helloMod{})
	if err == nil {
		b.Close()
		t.Fatal("New succeeded")
	}
	if want := `admin host "clash.localhost" belongs to site 1`; err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}

func TestNoAdminHost(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "t.localhost", "t")
	if rec := get(a, "t.localhost", "/admin"); rec.Code != http.StatusNotFound {
		t.Errorf("/admin = %d, want 404", rec.Code)
	}
	// A host-less request must not be taken for the admin host.
	if rec := get(a, "", "/api/v1/me"); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "error") {
		t.Errorf("empty host = %d %q", rec.Code, rec.Body.String())
	}
}

func TestSiteAdminRedirectDropsBadPort(t *testing.T) {
	a, _, _ := newAppAdmin(t, "admin.platform.test", &helloMod{})
	createSite(t, a, "platform.test", "t")
	for _, host := range []string{"platform.test:@evil.com", "platform.test:0", "platform.test:70000", "platform.test:80a", "platform.test:"} {
		req := httptest.NewRequest("GET", "/admin", nil)
		req.Host = host
		req.Header.Set("X-Forwarded-Proto", "https")
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		loc := rec.Header().Get("Location")
		if rec.Code != http.StatusFound || loc != "https://admin.platform.test/?site=1" || strings.Contains(loc, "@") {
			t.Errorf("Host %q: got %d %q", host, rec.Code, loc)
		}
	}
}

func TestAdminHostHeadUsesGetRoutes(t *testing.T) {
	a, _, _ := newAppAdmin(t, "admin.localhost", &helloMod{})
	code, body := head(t, a, "admin.localhost", "/_health")
	if code != http.StatusOK || body != "" {
		t.Errorf("HEAD /_health = %d %q", code, body)
	}
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	for _, c := range []struct {
		path string
		want int
	}{{"/_tls/check?domain=other.x", 404}, {"/_tls/check?domain=admin.localhost", 200}} {
		req, _ := http.NewRequest("HEAD", srv.URL+c.path, nil)
		req.Host = "admin.localhost"
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("HEAD %s = %d, want %d", c.path, resp.StatusCode, c.want)
		}
		if ct := resp.Header.Get("Content-Type"); strings.HasPrefix(ct, "text/html") {
			t.Errorf("HEAD %s answered with the SPA (%q)", c.path, ct)
		}
	}
	resp := get(a, "admin.localhost", "/_health")
	if ct := resp.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("GET /_health Content-Type = %q", ct)
	}
}
