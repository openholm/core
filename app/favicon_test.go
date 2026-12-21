package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openholm.com/core/media"
)

// /favicon.ico is the site icon's icon-32 PNG, no-cache with the variant's ETag (a fixed address); 404
// without an icon or for an SVG icon.
func TestFaviconICO(t *testing.T) {
	_, a, s := newImgApp(t, ``, &imgMod{})
	icon := uploadPNG(t, a, s.ID, 600, 600)
	putGeneral(t, a, s.ID, `{"name":"Test Site","icon":{"id":"`+icon.PID+`","alt":"Icon"}}`)
	v := get(a, "a.localhost", icon.VariantURL("icon-32", a.sitePresets("t")["icon-32"], 32))
	rec := get(a, "a.localhost", "/favicon.ico")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" ||
		rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("Etag") == "" || rec.Header().Get("Etag") != v.Header().Get("Etag") {
		t.Fatalf("favicon.ico = %d %v", rec.Code, rec.Header())
	}
	if rec.Body.String() != v.Body.String() || !strings.HasPrefix(rec.Body.String(), "\x89PNG") {
		t.Error("favicon.ico is not the icon-32 PNG")
	}
	// The browser revalidates: the same icon is 304.
	req := httptest.NewRequest("GET", "/favicon.ico", nil)
	req.Host = "a.localhost"
	req.Header.Set("If-None-Match", rec.Header().Get("Etag"))
	nm := httptest.NewRecorder()
	a.Handler().ServeHTTP(nm, req)
	if nm.Code != http.StatusNotModified || nm.Body.Len() != 0 {
		t.Errorf("revalidation = %d", nm.Code)
	}
	if rec := get(a, "b.localhost", "/favicon.ico"); rec.Code != http.StatusNotFound {
		t.Errorf("no icon: %d", rec.Code)
	}
	svg, err := a.media.Upload(context.Background(), media.UploadInput{SiteID: s.ID, Name: "icon.svg",
		Body: strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="30"/></svg>`)})
	if err != nil {
		t.Fatal(err)
	}
	putGeneral(t, a, s.ID, `{"name":"Test Site","icon":{"id":"`+svg.PID+`","alt":"Icon"}}`)
	if rec := get(a, "a.localhost", "/favicon.ico?svg=1"); rec.Code != http.StatusNotFound {
		t.Errorf("svg icon: %d", rec.Code)
	}
}
