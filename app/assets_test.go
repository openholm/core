package app

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"openholm.com/core/config"
	"openholm.com/core/themekit"
)

// newAssetApp is an App over a temp theme "t" with assets; the clock is the returned pointer. The theme is
// read from the temp dir in dev, from its copy in the cache otherwise.
func newAssetApp(t *testing.T, dev bool) (*App, string, *time.Time) {
	t.Helper()
	return newAssetAppCSS(t, dev, "body {\n  color : red ;\n}\n")
}

// newAssetAppCSS is newAssetApp with css as assets/css/site.css.
func newAssetAppCSS(t *testing.T, dev bool, css string) (*App, string, *time.Time) {
	t.Helper()
	quietLogs(t)
	themes := t.TempDir()
	files := map[string]string{
		"t/theme.json":           `{"id":"t","name":"T","version":"0.1.0"}`,
		"t/templates/hello.html": `{{define "hello"}}{{ assetTag "css/site.css" }}{{end}}`,
		"t/assets/css/site.css":  css,
	}
	for name, body := range files {
		p := filepath.Join(themes, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(), Dev: dev}
	a, err := New(context.Background(), cfg, &helloMod{}, themekit.Dir(filepath.Join(themes, "t")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	createSite(t, a, "a.localhost", "t")
	now := time.Now()
	a.now = func() time.Time { return now }
	return a, themes, &now
}

var assetHref = regexp.MustCompile(`href="(/_assets/[^"]+)"`)

func TestAppBuildsAssetsOnlyWhenServing(t *testing.T) {
	a, _, _ := newAssetApp(t, false)
	if _, err := os.Stat(filepath.Join(a.cfg.DataDir, "cache", "assets")); err == nil {
		t.Fatal("New built the assets: every CLI command would pay for it")
	}
	if m := assetHref.FindStringSubmatch(get(a, "a.localhost", "/hello").Body.String()); m == nil || m[1] != "/_assets/css/site.css" {
		t.Fatalf("unbuilt theme links %v, want the plain URL", m)
	}
	if err := a.buildAssets(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.cfg.DataDir, "cache", "assets", "t")); err != nil {
		t.Fatalf("no build dir after buildAssets: %v", err)
	}
}

func TestAppAssetsHeaders(t *testing.T) {
	a, _, _ := newAssetApp(t, false)
	if err := a.buildAssets(); err != nil {
		t.Fatal(err)
	}
	m := assetHref.FindStringSubmatch(get(a, "a.localhost", "/hello").Body.String())
	if m == nil || !regexp.MustCompile(`^/_assets/css/site\.[0-9a-f]{10}\.css$`).MatchString(m[1]) {
		t.Fatalf("page link %v", m)
	}
	rec := get(a, "a.localhost", m[1])
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("fingerprinted: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	plain := get(a, "a.localhost", "/_assets/css/site.css")
	if plain.Code != http.StatusOK || plain.Header().Get("Cache-Control") != "public, max-age=300" ||
		!strings.HasPrefix(plain.Body.String(), "body {") {
		t.Fatalf("plain: %d %q %q", plain.Code, plain.Header().Get("Cache-Control"), plain.Body.String())
	}
}

func TestAppDevRebuild(t *testing.T) {
	a, themes, now := newAssetApp(t, true)
	if err := a.buildAssets(); err != nil {
		t.Fatal(err)
	}
	first := assetHref.FindStringSubmatch(get(a, "a.localhost", "/hello").Body.String())[1]

	p := filepath.Join(themes, "t", "assets", "css", "site.css")
	if err := os.WriteFile(p, []byte("body{color:blue}"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := now.Add(10 * time.Second)
	if err := os.Chtimes(p, future, future); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Second)
	second := assetHref.FindStringSubmatch(get(a, "a.localhost", "/hello").Body.String())[1]
	if second == first {
		t.Fatal("page still links the old hash after the CSS changed")
	}
	if rec := get(a, "a.localhost", second); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "#00f") {
		t.Fatalf("new hash: %d %q", rec.Code, rec.Body.String())
	}

	// Without Dev nothing rebuilds.
	b, themes, now := newAssetApp(t, false)
	if err := b.buildAssets(); err != nil {
		t.Fatal(err)
	}
	was := assetHref.FindStringSubmatch(get(b, "a.localhost", "/hello").Body.String())[1]
	p = filepath.Join(themes, "t", "assets", "css", "site.css")
	os.WriteFile(p, []byte("body{color:blue}"), 0o644)
	os.Chtimes(p, now.Add(10*time.Second), now.Add(10*time.Second))
	*now = now.Add(2 * time.Second)
	if got := assetHref.FindStringSubmatch(get(b, "a.localhost", "/hello").Body.String())[1]; got != was {
		t.Fatal("rebuilt outside dev mode")
	}
}

func TestAppBrokenAssetsAtStart(t *testing.T) {
	broken := func(dev bool) (*App, string, *time.Time) {
		a, themes, now := newAssetAppCSS(t, dev, `@import "./missing.css";`)
		return a, filepath.Join(themes, "t", "assets", "css", "site.css"), now
	}
	if a, _, _ := broken(false); a.buildAssets() == nil {
		t.Fatal("a broken theme did not stop the server outside dev")
	}

	a, p, now := broken(true)
	if err := a.buildAssets(); err != nil {
		t.Fatalf("dev start refused: %v", err)
	}
	if m := assetHref.FindStringSubmatch(get(a, "a.localhost", "/hello").Body.String()); m == nil || m[1] != "/_assets/css/site.css" {
		t.Fatalf("broken theme links %v, want the plain URL", m)
	}
	if err := os.WriteFile(p, []byte("body{color:red}"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := now.Add(10 * time.Second)
	if err := os.Chtimes(p, future, future); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Second)
	if m := assetHref.FindStringSubmatch(get(a, "a.localhost", "/hello").Body.String()); m == nil ||
		!regexp.MustCompile(`site\.[0-9a-f]{10}\.css$`).MatchString(m[1]) {
		t.Fatalf("after the fix the page links %v, want a fingerprinted URL", m)
	}
}
