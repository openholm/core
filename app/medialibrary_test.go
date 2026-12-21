package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// libApp is an App with the admin on admin.localhost, the idx module (pages with a cover) and site t.localhost.
type libApp struct {
	*App
	m     *idxMod
	s     site.Site
	token string
}

func newLibApp(t *testing.T) *libApp {
	t.Helper()
	m := &idxMod{coll: &memColl{entries: map[string]module.Entry{}}, renders: map[string]int{}}
	a, _, _ := newAppAdmin(t, "admin.localhost", m)
	s := createSite(t, a, "t.localhost", "t")
	ctx := context.Background()
	owner, err := a.auth.CreateUser(ctx, "o@site.test", "Owner", "correct horse battery", true)
	if err != nil {
		t.Fatal(err)
	}
	token, err := a.auth.NewSession(ctx, owner.ID, "test", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	return &libApp{App: a, m: m, s: s, token: token}
}

// api calls the admin API as the owner; ct is the body's type ("" for JSON).
func (l *libApp) api(method, path string, body io.Reader, ct string) *httptest.ResponseRecorder {
	if body == nil {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, fmt.Sprintf("/api/v1/sites/%d/media%s", l.s.ID, path), body)
	req.Host = "admin.localhost"
	req.Header.Set("X-Openholm", "1")
	if ct == "" {
		ct = "application/json"
	}
	req.Header.Set("Content-Type", ct)
	req.AddCookie(&http.Cookie{Name: "openholm_session", Value: l.token})
	rec := httptest.NewRecorder()
	l.Handler().ServeHTTP(rec, req)
	return rec
}

// replace sends body as the new bytes of pid.
func (l *libApp) replace(t *testing.T, pid, name string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	fw, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(body)
	w.Close()
	return l.api("PUT", "/"+pid+"/file", &b, w.FormDataContentType())
}

func pngOfSize(t *testing.T, w, h int, seed byte) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = byte(i) * seed
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Delete → the address is 404 at once (the admin still reads it) → Undo → 200; after 30 days the purge removes the
// row, the original and the variants.
func TestTrashUndoAndPurge(t *testing.T) {
	l := newLibApp(t)
	ctx := context.Background()
	clock := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return clock }
	it, err := l.media.Upload(ctx, media.UploadInput{SiteID: l.s.ID, Name: "a.png", Body: bytes.NewReader(pngOfSize(t, 900, 600, 3))})
	if err != nil {
		t.Fatal(err)
	}
	social := l.sitePresets("t")["social"]
	variant := it.VariantURL("social", social, media.PrimarySize(social, it.Width, it.Height))
	for _, p := range []string{it.Path(), variant} {
		if rec := get(l.App, "t.localhost", p); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d", p, rec.Code)
		}
	}
	original := filepath.Join(l.cfg.DataDir, "media", filepath.FromSlash(it.StorageKey))
	variants := filepath.Join(l.cfg.DataDir, "cache", "media", it.PID)
	if !exists(original) || !exists(variants) {
		t.Fatal("original or variants not on disk")
	}

	if rec := l.api("DELETE", "/"+it.PID, nil, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{it.Path(), variant} {
		if rec := get(l.App, "t.localhost", p); rec.Code != http.StatusNotFound {
			t.Errorf("trashed %s = %d, want 404", p, rec.Code)
		}
	}
	if rec := l.api("GET", "/"+it.PID+"/raw", nil, ""); rec.Code != http.StatusOK {
		t.Errorf("admin raw of a trashed file = %d", rec.Code)
	}
	if rec := l.api("POST", "/"+it.PID+"/restore", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if rec := get(l.App, "t.localhost", it.Path()); rec.Code != http.StatusOK {
		t.Errorf("restored = %d, want 200", rec.Code)
	}

	if rec := l.api("DELETE", "/"+it.PID, nil, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete again = %d %s", rec.Code, rec.Body)
	}
	clock = clock.Add(29 * 24 * time.Hour)
	l.purgeMedia(ctx)
	if _, err := l.media.Get(ctx, l.s.ID, it.PID); err != nil {
		t.Fatalf("purged after 29 days: %v", err)
	}
	clock = clock.Add(2 * 24 * time.Hour)
	l.purgeMedia(ctx)
	if _, err := l.media.Get(ctx, l.s.ID, it.PID); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("after 31 days: %v, want gone", err)
	}
	if exists(original) || exists(variants) {
		t.Errorf("original %v, variants %v: want both gone", exists(original), exists(variants))
	}
	if rec := l.api("POST", "/"+it.PID+"/restore", nil, ""); rec.Code != http.StatusNotFound {
		t.Errorf("restore after purge = %d, want 404", rec.Code)
	}
}

// Replace keeps the pid, so every reference keeps working; the variants are rebuilt under new URLs, the old bytes are
// deleted and the pages showing the file leave the render cache.
func TestReplaceKeepsPid(t *testing.T) {
	l := newLibApp(t)
	ctx := context.Background()
	it, err := l.media.Upload(ctx, media.UploadInput{SiteID: l.s.ID, Name: "a.png", Body: bytes.NewReader(pngOfSize(t, 900, 600, 3))})
	if err != nil {
		t.Fatal(err)
	}
	f := coverJSON(it.PID, "Cover")
	e := module.Entry{ID: "p", DocID: "p", SiteID: l.s.ID, Locale: "en", Fields: f, Live: &module.LiveCopy{Fields: f}}
	l.m.coll.put(e)
	l.events.Publish(ctx, contentEvent(events.ContentPublished, e))
	get(l.App, "t.localhost", "/e/p")
	get(l.App, "t.localhost", "/e/p")
	if l.m.renders["p"] != 1 {
		t.Fatalf("renders = %d, want 1 (cached)", l.m.renders["p"])
	}
	social := l.sitePresets("t")["social"]
	oldVariant := it.VariantURL("social", social, media.PrimarySize(social, it.Width, it.Height))
	if rec := get(l.App, "t.localhost", oldVariant); rec.Code != http.StatusOK {
		t.Fatalf("old variant = %d", rec.Code)
	}

	// Another kind is refused before anything changes.
	if rec := l.replace(t, it.PID, "x.pdf", []byte("%PDF-1.4\n")); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("image by a PDF = %d %s", rec.Code, rec.Body)
	}
	rec := l.replace(t, it.PID, "b.png", pngOfSize(t, 1000, 500, 5))
	if rec.Code != http.StatusOK {
		t.Fatalf("replace = %d %s", rec.Code, rec.Body)
	}
	nu, err := l.media.Get(ctx, l.s.ID, it.PID)
	if err != nil || nu.SHA256 == it.SHA256 || nu.Width != 1000 || nu.Name != "b.png" {
		t.Fatalf("replaced = %+v %v", nu, err)
	}
	// The name follows the new file; the old address redirects to the new one.
	if rec := get(l.App, "t.localhost", nu.Path()); rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"`+nu.SHA256+`"` {
		t.Errorf("new address = %d etag %s", rec.Code, rec.Header().Get("ETag"))
	}
	if rec := get(l.App, "t.localhost", it.Path()); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != nu.Path() {
		t.Errorf("old address = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if exists(filepath.Join(l.cfg.DataDir, "media", filepath.FromSlash(it.StorageKey))) {
		t.Error("old original kept")
	}
	newVariant := nu.VariantURL("social", social, media.PrimarySize(social, nu.Width, nu.Height))
	if newVariant == oldVariant {
		t.Fatal("variant URL did not change")
	}
	if rec := get(l.App, "t.localhost", oldVariant); rec.Code != http.StatusNotFound {
		t.Errorf("old variant = %d, want 404", rec.Code)
	}
	if rec := get(l.App, "t.localhost", newVariant); rec.Code != http.StatusOK {
		t.Errorf("new variant = %d", rec.Code)
	}
	get(l.App, "t.localhost", "/e/p")
	if l.m.renders["p"] != 2 {
		t.Errorf("renders = %d, want 2 (dropped by the replace)", l.m.renders["p"])
	}
}

// The daily pass drops theme images no theme file, preset or size names any more, and themes that are gone.
func TestPurgeThemeImages(t *testing.T) {
	a := newPresetApp(t)
	ctx := context.Background()
	th := a.themes()["t"]
	url, err := a.themeImageURL(ctx, th, "images/hero.png", "card", 400)
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(a, "a.localhost", url); rec.Code != http.StatusOK {
		t.Fatalf("theme image = %d", rec.Code)
	}
	dir := filepath.Join(a.cfg.DataDir, "cache", "themeimg")
	built, _ := filepath.Glob(filepath.Join(dir, "t", "*"))
	if len(built) != 1 {
		t.Fatalf("built = %v", built)
	}
	stale := []string{filepath.Join(dir, "t", "400.00000000.webp"), filepath.Join(dir, "gone", "400.11111111.webp")}
	for _, p := range stale {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.purgeMedia(ctx)
	if !exists(built[0]) {
		t.Error("current theme image removed")
	}
	for _, p := range append(stale, filepath.Join(dir, "gone")) {
		if exists(p) {
			t.Errorf("%s kept", p)
		}
	}
}
