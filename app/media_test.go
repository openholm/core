package app

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openholm.com/core/events"
	"openholm.com/core/media"
)

// addMedia stores body as a file of the site.
func addMedia(t *testing.T, a *App, siteID int64, name, kind, mime string, body []byte) media.Item {
	t.Helper()
	sum := sha256.Sum256(body)
	it := media.Item{SiteID: siteID, Kind: kind, MIME: mime, Name: name, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
	if err := a.media.Create(context.Background(), &it, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	return it
}

func TestServeMediaRangeETag(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	s := createSite(t, a, "t.localhost", "t")
	body := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	it := addMedia(t, a, s.ID, "Знімок екрана 2026-11-17 о 12.14.png", media.KindImage, "image/png", body)
	if len(it.PID) != 12 {
		t.Fatalf("pid = %q, want 12 hex chars", it.PID)
	}
	path := "/_media/" + it.PID + "/%D0%97%D0%BD%D1%96%D0%BC%D0%BE%D0%BA-%D0%B5%D0%BA%D1%80%D0%B0%D0%BD%D0%B0-2026-11-17-%D0%BE-12.14.png"
	if it.Path() != path {
		t.Fatalf("Path() = %q, want %q", it.Path(), path)
	}

	rec := getWith(a, "t.localhost", path, "Range", "bytes=0-9")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "0123456789" {
		t.Fatalf("range = %d %q", rec.Code, rec.Body.String())
	}
	etag := `"` + it.SHA256 + `"`
	for k, v := range map[string]string{
		"ETag":                   etag,
		"Cache-Control":          "public, max-age=3600",
		"Content-Type":           "image/png",
		"Content-Range":          "bytes 0-9/36",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp != "" {
		t.Errorf("png CSP = %q, want none", csp)
	}

	rec = get(a, "t.localhost", path)
	if rec.Code != http.StatusOK || rec.Body.String() != string(body) {
		t.Errorf("full = %d %q", rec.Code, rec.Body.String())
	}
	if rec := getWith(a, "t.localhost", path, "If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Errorf("If-None-Match = %d, want 304", rec.Code)
	}

	// Any other name answers 301 to the stored one.
	for _, other := range []string{"/_media/" + it.PID + "/old-name.png", "/_media/" + it.PID + "/%2E%2E%2Fx.png"} {
		rec = get(a, "t.localhost", other)
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != path {
			t.Errorf("%s = %d %q, want 301 %q", other, rec.Code, rec.Header().Get("Location"), path)
		}
		// A rename later moves the target, so the redirect is cached like the file, never for good.
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
			t.Errorf("%s 301 Cache-Control = %q", other, cc)
		}
	}

	// SVG is sandboxed.
	svg := addMedia(t, a, s.ID, "logo.svg", media.KindSVG, "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	rec = get(a, "t.localhost", "/_media/"+svg.PID+"/logo.svg")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Security-Policy") != "sandbox" || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("svg = %d CSP %q type %q", rec.Code, rec.Header().Get("Content-Security-Policy"), rec.Header().Get("Content-Type"))
	}

	for _, bad := range []string{"/_media/zzzzzzzzzzzz/x.png", "/_media/" + it.PID + "0/x.png", "/_media/../x.png", "/_media/" + it.PID, "/uk/_media/" + it.PID + "/x.png"} {
		if rec := get(a, "t.localhost", bad); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", bad, rec.Code)
		}
	}
}

func TestServeTrashedIs404(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	s := createSite(t, a, "t.localhost", "t")
	it := addMedia(t, a, s.ID, "a.png", media.KindImage, "image/png", []byte("png bytes"))
	if rec := get(a, "t.localhost", it.Path()); rec.Code != http.StatusOK {
		t.Fatalf("before trash = %d", rec.Code)
	}
	if _, err := a.db.ExecContext(context.Background(), `UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{it.Path(), "/_media/" + it.PID + "/other.png"} {
		if rec := get(a, "t.localhost", p); rec.Code != http.StatusNotFound {
			t.Errorf("trashed %s = %d, want 404", p, rec.Code)
		}
	}
}

func TestServeOtherSiteIs404(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	sa := createSite(t, a, "a.localhost", "t")
	createSite(t, a, "b.localhost", "t")
	it := addMedia(t, a, sa.ID, "a.png", media.KindImage, "image/png", []byte("png bytes"))
	if rec := get(a, "a.localhost", it.Path()); rec.Code != http.StatusOK {
		t.Fatalf("own site = %d", rec.Code)
	}
	if rec := get(a, "b.localhost", it.Path()); rec.Code != http.StatusNotFound {
		t.Errorf("other site = %d, want 404", rec.Code)
	}
}

func TestMediaPermissionsRegistered(t *testing.T) {
	a, _, _ := newApp(t)
	got := map[string]string{}
	for _, p := range a.perms {
		got[p.ID] = p.Group + "|" + p.Label
	}
	if got["media.upload"] != "Media|Upload media" || got["media.manage"] != "Media|Manage media files" {
		t.Errorf("media permissions = %q, %q", got["media.upload"], got["media.manage"])
	}
}

func TestServeHiddenStillServed(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	s := createSite(t, a, "t.localhost", "t")
	it := addMedia(t, a, s.ID, "a.png", media.KindImage, "image/png", []byte("png bytes"))
	if _, err := a.db.ExecContext(context.Background(), `UPDATE core_media SET hidden = TRUE WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	if rec := get(a, "t.localhost", it.Path()); rec.Code != http.StatusOK || rec.Body.String() != "png bytes" {
		t.Errorf("hidden = %d %q, want 200", rec.Code, rec.Body.String())
	}
}

func smallPNG(t *testing.T, w int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// "media import" stores a file from disk or stdin and prints its pid; the same bytes again print the pid
// of the file already there.
func TestMediaImportCmd(t *testing.T) {
	a, out, errOut := newApp(t)
	s := createSite(t, a, "t.localhost", "t")
	var got []events.Event
	a.events.Subscribe("media.*", 0, func(_ context.Context, e events.Event) { got = append(got, e) })
	path := filepath.Join(t.TempDir(), "Обкладинка 1.png")
	if err := os.WriteFile(path, smallPNG(t, 5), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "media", "import", "--host", "t.localhost", "--file", path); err != nil {
		t.Fatal(err)
	}
	pid := strings.TrimSpace(out.String())
	it, err := a.media.Get(context.Background(), s.ID, pid)
	if err != nil || it.Name != "Обкладинка 1.png" || it.Width != 5 {
		t.Fatalf("pid %q: %+v %v", pid, it, err)
	}
	if len(got) != 1 || got[0] != (events.Event{Name: events.MediaUploaded, SiteID: s.ID, Media: pid}) {
		t.Errorf("events = %+v", got)
	}

	out.Reset()
	if err := runCmd(a, string(smallPNG(t, 5)), "media", "import", "--host", "t.localhost", "--file", "-", "--name", "again.png"); err != nil {
		t.Fatal(err)
	}
	if again := strings.TrimSpace(out.String()); again != pid || !strings.Contains(errOut.String(), "already in the library") {
		t.Errorf("duplicate printed %q, stderr %q", again, errOut.String())
	}

	out.Reset()
	if err := runCmd(a, string(smallPNG(t, 6)), "media", "import", "--host", "t.localhost", "--file", "-", "--name", "stdin.png"); err != nil {
		t.Fatal(err)
	}
	if it, err := a.media.Get(context.Background(), s.ID, strings.TrimSpace(out.String())); err != nil || it.Name != "stdin.png" {
		t.Errorf("stdin import: %+v %v", it, err)
	}

	for _, args := range [][]string{
		{"--host", "t.localhost"},
		{"--file", path},
		{"--host", "t.localhost", "--file", "-"},
		{"--host", "nope.localhost", "--file", path},
		{"--host", "t.localhost", "--file", filepath.Join(t.TempDir(), "missing.png")},
	} {
		if err := runCmd(a, "x", append([]string{"media", "import"}, args...)...); err == nil {
			t.Errorf("media import %v: no error", args)
		}
	}
}

func TestMediaTarCommand(t *testing.T) {
	a, stdout, _ := newApp(t, &helloMod{})
	s := createSite(t, a, "t.localhost", "t")
	it := addMedia(t, a, s.ID, "a.png", media.KindImage, "image/png", []byte("original"))
	ctx := context.Background()

	if err := a.RunCommand(ctx, []string{"media", "tar", "--since", "2000-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(stdout)
	got := map[string]string{}
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(tr)
		got[h.Name] = string(b)
	}
	if got[it.StorageKey] != "original" || !strings.HasPrefix(got[media.SinceMarker], "20") {
		t.Errorf("tar entries = %v", got)
	}
	// A pull writes nothing: it must not tell the server to drop its caches.
	if n := flushRows(t, a); n != 0 {
		t.Errorf("media tar appended %d flush rows", n)
	}
	if err := a.RunCommand(ctx, []string{"media", "tar", "--since", "yesterday"}); err == nil {
		t.Errorf("a bad --since was accepted")
	}
}
