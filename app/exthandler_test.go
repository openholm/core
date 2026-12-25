package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/module"
)

func extApp(t *testing.T, files fstest.MapFS) *App {
	t.Helper()
	a, _, _ := newAppAdmin(t, "admin.localhost", extMod{"seo", sdkReq, func(r module.Registrar) {
		r.AdminExtension(files, "src/index.tsx")
	}})
	return a
}

func TestExtAssets(t *testing.T) {
	files := viteDist()
	files["assets/index-aa.css"] = &fstest.MapFile{Data: []byte("a{}")}
	files["assets/sub"] = &fstest.MapFile{Mode: os.ModeDir}
	files["index.html"] = &fstest.MapFile{Data: []byte("<html>not served</html>")}
	a := extApp(t, files)

	rec := get(a, "admin.localhost", "/assets/ext/seo/assets/index-3f2a.js")
	if rec.Code != 200 || rec.Body.String() != "export default {}" {
		t.Fatalf("entry = %d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("Content-Type = %q", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("no nosniff")
	}
	if rec := get(a, "admin.localhost", "/assets/ext/seo/assets/index-aa.css"); rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Errorf("css = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, p := range []string{
		"/assets/ext/forms/assets/index-3f2a.js", // a module without an extension
		"/assets/ext/seo/assets/none.js",
		"/assets/ext/seo/../seo/assets/index-3f2a.js",
		"/assets/ext/seo/assets/sub",
		"/assets/ext/seo/",
		"/assets/ext/seo/index.html",
		"/assets/ext/seo/.vite/manifest.json",
	} {
		rec := get(a, "admin.localhost", p)
		if rec.Code != 404 || strings.Contains(rec.Body.String(), "<html") {
			t.Errorf("GET %s = %d %q, want 404", p, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("GET %s cached as immutable", p)
		}
	}
}

// In dev the files and the manifest are read from the module's source dir on every request: a rebuild shows
// without a restart.
func TestExtDevReads(t *testing.T) {
	a := extApp(t, viteDist())
	src := t.TempDir()
	dist := filepath.Join(src, "admin", "dist")
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(dist, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest := func(file string) string {
		return `{"src/index.tsx": {"file": "` + file + `", "isEntry": true, "css": ["assets/s.css"]}}`
	}
	write(".vite/manifest.json", manifest("assets/index-1.js"))
	write("assets/index-1.js", "one")
	a.extensions[0].srcDir = src
	a.cfg.Dev = true

	if got := a.extensionURLs()["seo"]; got.Entry != "/assets/ext/seo/assets/index-1.js" || len(got.CSS) != 1 || got.CSS[0] != "/assets/ext/seo/assets/s.css" {
		t.Errorf("dev extension = %+v", got)
	}
	if rec := get(a, "admin.localhost", "/assets/ext/seo/assets/index-1.js"); rec.Body.String() != "one" {
		t.Errorf("dev file = %d %q", rec.Code, rec.Body.String())
	}
	write("assets/index-1.js", "two")
	write(".vite/manifest.json", manifest("assets/index-2.js"))
	write("assets/index-2.js", "three")
	if rec := get(a, "admin.localhost", "/assets/ext/seo/assets/index-1.js"); rec.Body.String() != "two" {
		t.Errorf("changed file = %q", rec.Body.String())
	}
	if got := a.extensionURLs()["seo"].Entry; got != "/assets/ext/seo/assets/index-2.js" {
		t.Errorf("rebuilt entry = %q", got)
	}

	// Outside dev the embedded build is served, whatever is on disk.
	a.cfg.Dev = false
	if got := a.extensionURLs()["seo"].Entry; got != "/assets/ext/seo/assets/index-3f2a.js" {
		t.Errorf("prod entry = %q", got)
	}
	if rec := get(a, "admin.localhost", "/assets/ext/seo/assets/index-1.js"); rec.Code != 404 {
		t.Errorf("prod serves the dev file: %d", rec.Code)
	}
}

// A dev build that cannot be read is served from the embedded one, with one warning until it reads again.
func TestExtDevUnreadableWarnsOnce(t *testing.T) {
	a := extApp(t, viteDist())
	logs := quietLogs(t)
	src := t.TempDir()
	a.extensions[0].srcDir = src
	a.cfg.Dev = true
	warnings := func() int { return strings.Count(logs.String(), "dev build not readable") }

	for range 3 {
		if got := a.extensionURLs()["seo"].Entry; got != "/assets/ext/seo/assets/index-3f2a.js" {
			t.Errorf("entry without a dev build = %q", got)
		}
	}
	if n := warnings(); n != 1 {
		t.Errorf("%d warnings for an unreadable build, want 1", n)
	}

	p := filepath.Join(src, "admin", "dist", ".vite", "manifest.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"src/index.tsx": {"file": "assets/index-1.js", "isEntry": true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := a.extensionURLs()["seo"].Entry; got != "/assets/ext/seo/assets/index-1.js" {
		t.Errorf("entry of the dev build = %q", got)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	a.extensionURLs()
	if n := warnings(); n != 2 {
		t.Errorf("%d warnings after it broke again, want 2", n)
	}
}
