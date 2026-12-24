package adminapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uptrace/bun"

	"openholm.com/core/brand"
	"openholm.com/core/settings"
)

// brandEnv is an env plus the handler of the public brand files over its Deps.
func brandEnv(t *testing.T) (*env, http.Handler) {
	t.Helper()
	var dd Deps
	e := newEnvDB(t, "admin.example", testPerms, brandDeps(&dd))
	return e, BrandHandler(dd)
}

// brandDeps returns a Deps hook that copies the Deps out for the brand handler.
func brandDeps(dst *Deps) func(_ *bun.DB, d *Deps) {
	return func(_ *bun.DB, d *Deps) { *dst = *d }
}

func (e *env) saveBrand(v map[string]any) {
	e.t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.settings.Put(context.Background(), 0, settings.BrandingGroup, raw, 0); err != nil {
		e.t.Fatalf("save branding %s: %v", raw, err)
	}
}

func getBrand(h http.Handler, path string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Host = "admin.example"
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func pngURL(t *testing.T) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes(t, 8, 8, color.RGBA{R: 200, A: 255}))
}

func TestBrandCSSEmpty(t *testing.T) {
	_, h := brandEnv(t)
	rec := getBrand(h, "/api/brand.css")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/css; charset=utf-8" || rec.Body.Len() != 0 ||
		rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("css = %d %v %q", rec.Code, rec.Header(), rec.Body)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	if again := getBrand(h, "/api/brand.css", "If-None-Match", etag); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Errorf("revalidation = %d %q, want 304", again.Code, again.Body)
	}
}

func TestBrandCSSAccent(t *testing.T) {
	e, h := brandEnv(t)
	e.saveBrand(map[string]any{"accent": "#1d3557"})
	tokens, _ := brand.Derive("#1d3557", "")
	rec := getBrand(h, "/api/brand.css")
	if rec.Code != 200 || rec.Body.String() != brand.CSS(tokens) || rec.Body.Len() == 0 {
		t.Fatalf("css = %d %q", rec.Code, rec.Body)
	}
	// The body changes with the colour, so the validator does too.
	first := rec.Header().Get("ETag")
	e.saveBrand(map[string]any{"accent": "#7a1f1f"})
	if second := getBrand(h, "/api/brand.css", "If-None-Match", first); second.Code != 200 || second.Header().Get("ETag") == first {
		t.Errorf("after a change = %d, etag %q", second.Code, second.Header().Get("ETag"))
	}
}

func TestBrandFile(t *testing.T) {
	e, h := brandEnv(t)
	url := pngURL(t)
	e.saveBrand(map[string]any{"logo": map[string]any{"data": url}})

	var st struct {
		Brand struct {
			Logo *string `json:"logo"`
		} `json:"brand"`
	}
	decode(t, e.do("GET", "/auth/state", nil), &st)
	if st.Brand.Logo == nil || !strings.HasPrefix(*st.Brand.Logo, "/api/brand/logo?v=") {
		t.Fatalf("logo url = %v", st.Brand.Logo)
	}
	rec := getBrand(h, *st.Brand.Logo)
	_, want, _ := brand.DecodeImage(url)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), want) ||
		rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("logo = %d %v", rec.Code, rec.Header())
	}
	// An address with another version, or none, is not the current file: nothing may keep it for a year.
	for _, p := range []string{*st.Brand.Logo + "0", "/api/brand/logo?v=stale", "/api/brand/logo"} {
		if rec := getBrand(h, p); rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("GET %s = %d, Cache-Control %q, want 200 and no-cache", p, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	for _, p := range []string{"/api/brand/logo-dark", "/api/brand/favicon", "/api/brand/other", "/api/brand/"} {
		if rec := getBrand(h, p); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", p, rec.Code)
		}
	}
}

func TestBrandFileHeaders(t *testing.T) {
	e, h := brandEnv(t)
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><script>alert(1)</script><rect width="10" height="10" onload="x()"/></svg>`
	e.saveBrand(map[string]any{"logo": map[string]any{"data": "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))}})
	rec := getBrand(h, "/api/brand/logo")
	if rec.Code != 200 {
		t.Fatalf("svg = %d %q", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/svg+xml" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != "sandbox" {
		t.Errorf("Content-Security-Policy = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if body := rec.Body.String(); strings.Contains(body, "<script") || strings.Contains(body, "onload") || !strings.Contains(body, "<rect") {
		t.Errorf("served svg = %q, want the script and handler dropped and the shape kept", body)
	}
}

func TestAuthStateBrand(t *testing.T) {
	e, _ := brandEnv(t)
	var st struct {
		Brand struct {
			Name        string  `json:"name"`
			LogoHasName bool    `json:"logoHasName"`
			SignInNote  string  `json:"signInNote"`
			Logo        *string `json:"logo"`
			LogoDark    *string `json:"logoDark"`
			Favicon     *string `json:"favicon"`
		} `json:"brand"`
	}
	rec := e.do("GET", "/auth/state", nil)
	decode(t, rec, &st)
	if !strings.Contains(rec.Body.String(), `"logo":null`) || !strings.Contains(rec.Body.String(), `"favicon":null`) ||
		st.Brand.Name != "" || st.Brand.Logo != nil || st.Brand.LogoDark != nil || st.Brand.Favicon != nil || st.Brand.LogoHasName {
		t.Errorf("unset brand = %s", rec.Body)
	}

	img := map[string]any{"data": pngURL(t)}
	e.saveBrand(map[string]any{"name": "Acme Studio", "signInNote": "Ask Sam for an invite.", "logoHasName": true, "logo": img, "favicon": img})
	decode(t, e.do("GET", "/auth/state", nil), &st)
	b := st.Brand
	if b.Name != "Acme Studio" || b.SignInNote != "Ask Sam for an invite." || !b.LogoHasName || b.LogoDark != nil ||
		b.Logo == nil || !strings.HasPrefix(*b.Logo, "/api/brand/logo?v=") || len(*b.Logo) != len("/api/brand/logo?v=")+12 ||
		b.Favicon == nil || !strings.HasPrefix(*b.Favicon, "/api/brand/favicon?v=") {
		t.Errorf("brand = %+v", b)
	}
}
