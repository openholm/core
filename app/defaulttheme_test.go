package app

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openholm.com/core/module"
)

// newBareApp is a migrated App over exactly parts: no testdata theme.
func newBareApp(t *testing.T, parts ...module.Module) *App {
	t.Helper()
	ctx := context.Background()
	a, err := New(ctx, themeCfg(t), parts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDefaultThemeAlwaysThere(t *testing.T) {
	a := newBareApp(t, &helloMod{})
	if a.themes()["default"] == nil {
		t.Fatal("no theme parts: the core's default is not loaded")
	}
	createSite(t, a, "d.localhost", "default")
	if rec := get(a, "d.localhost", "/"); rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d %s", rec.Code, rec.Body.String())
	}
}

func TestOwnDefaultReplacesCore(t *testing.T) {
	a := newBareApp(t, testTheme(t, "default", map[string]string{"templates/empty.html": `{{define "empty"}}own{{end}}`}))
	createSite(t, a, "d.localhost", "default")
	if rec := get(a, "d.localhost", "/"); rec.Code != http.StatusOK || rec.Body.String() != "own" {
		t.Fatalf("GET / = %d %q, want the own default's empty page", rec.Code, rec.Body.String())
	}
}

func TestDefaultWithoutModules(t *testing.T) {
	a := newBareApp(t)
	createSite(t, a, "d.localhost", "default")
	rec := get(a, "d.localhost", "/")
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d %s", rec.Code, body)
	}
	for _, want := range []string{`<html lang="en">`, `<title>Test Site</title>`, `<h1>This site has no content yet</h1>`} {
		if !strings.Contains(body, want) {
			t.Errorf("/ lacks %q:\n%s", want, body)
		}
	}
	rec = get(a, "d.localhost", "/x")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "<h1>Page not found</h1>") {
		t.Fatalf("GET /x = %d %s, want the theme's 404", rec.Code, rec.Body.String())
	}
}

func TestModuleOnNoRowIsOn(t *testing.T) {
	ctx := context.Background()
	a := newBareApp(t, versionMod{name: "m", version: "0.1.0"},
		testTheme(t, "v", map[string]string{"templates/empty.html": `{{define "empty"}}{{ .ModuleOn "m" }} {{ .ModuleOn "nope" }}{{end}}`}))
	s := createSite(t, a, "v.localhost", "v")
	want := func(body string) {
		t.Helper()
		if rec := get(a, "v.localhost", "/"); rec.Body.String() != body {
			t.Fatalf("GET / = %d %q, want %q", rec.Code, rec.Body.String(), body)
		}
	}
	want("true false") // no row: on; a module not in the build: off
	if err := a.Sites().SetModule(ctx, s.ID, "m", false, 0); err != nil {
		t.Fatal(err)
	}
	want("false false")
	if err := a.Sites().SetModule(ctx, s.ID, "m", true, 0); err != nil {
		t.Fatal(err)
	}
	want("true false")
	// Switching on a module the build lacks does not make it there.
	if err := a.Sites().SetModule(ctx, s.ID, "nope", true, 0); err != nil {
		t.Fatal(err)
	}
	want("true false")
}

func TestPruneThemeSources(t *testing.T) {
	cfg := themeCfg(t)
	a, err := New(context.Background(), cfg, testTheme(t, "x", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	root := filepath.Join(cfg.DataDir, "cache", "themesrc")
	stale := filepath.Join(root, "00000000", "x")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	a.pruneThemeSources()
	if _, err := os.Stat(filepath.Dir(stale)); !os.IsNotExist(err) {
		t.Errorf("stale copy still there: %v", err)
	}
	for _, id := range []string{"x", "default"} {
		if _, err := os.Stat(filepath.Join(a.themes()[id].Dir, "theme.json")); err != nil {
			t.Errorf("theme %s: its copy was removed: %v", id, err)
		}
	}
}

// The accent setting: its default adds nothing to the page, so the output stays as before; a changed
// value colours the text links.
func TestDefaultAccent(t *testing.T) {
	a := newBareApp(t)
	s := createSite(t, a, "d.localhost", "default")
	for _, path := range []string{"/", "/x"} {
		if body := get(a, "d.localhost", path).Body.String(); strings.Contains(body, "<style>") || strings.Contains(body, "--accent") {
			t.Errorf("%s with the default accent:\n%s", path, body)
		}
	}
	put(t, a, s.ID, "theme_default", `{"accent":"#0000ee"}`)
	if body := get(a, "d.localhost", "/").Body.String(); strings.Contains(body, "<style>") {
		t.Errorf("the default saved again adds a rule:\n%s", body)
	}
	put(t, a, s.ID, "theme_default", `{"accent":"#5e43b5"}`)
	const rule = "<style>:root{--accent:#5e43b5}main a{color:var(--accent)}</style>"
	for _, path := range []string{"/", "/x"} {
		body := get(a, "d.localhost", path).Body.String()
		if i, j := strings.Index(body, rule), strings.Index(body, "</head>"); i < 0 || i > j {
			t.Errorf("%s lacks %s in the head:\n%s", path, rule, body)
		}
	}
	if err := a.settings.Put(context.Background(), s.ID, "theme_default", []byte(`{"accent":"red;}body{x"}`), 0); err == nil {
		t.Error("an accent that is not #rrggbb was saved")
	}
}

// defaultPage is the part of the pages module's PageView the default "page" template reads.
type defaultPage struct {
	Title        string
	Cover        *module.MediaRef
	Blocks       []defaultBlock
	Translations []struct{}
}

type defaultBlock struct{ Type string }

// The page title is the h1 unless a hero block comes first; the cover only adds its figure.
func TestDefaultPageTitleWithoutCover(t *testing.T) {
	cover := &module.MediaRef{MediaInfo: module.MediaInfo{Kind: "image", URL: "/_media/x/c.jpg", Width: 1200, Height: 630}}
	pages := map[string]defaultPage{
		"/plain": {Title: "Title", Blocks: []defaultBlock{{"paragraph"}}},
		"/hero":  {Title: "Title", Blocks: []defaultBlock{{"hero"}, {"paragraph"}}},
		"/cover": {Title: "Title", Cover: cover, Blocks: []defaultBlock{{"paragraph"}}},
		"/empty": {Title: "Title"},
	}
	a := newBareApp(t, regMod{"pg", func(r module.Registrar) {
		rd := r.Renderer()
		for path, p := range pages {
			r.PublicRoute("GET", path, func(w http.ResponseWriter, req *http.Request) { rd.Render(w, req, 200, "page", p) })
		}
	}})
	createSite(t, a, "d.localhost", "default")
	const h1 = `<h1 class="page-title">Title</h1>`
	for path, want := range map[string]struct{ h1, figure bool }{
		"/plain": {true, false}, "/hero": {false, false}, "/cover": {true, true}, "/empty": {true, false},
	} {
		rec := get(a, "d.localhost", path)
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, rec.Code, body)
		}
		if got := strings.Contains(body, h1); got != want.h1 {
			t.Errorf("%s: h1 shown = %v, want %v:\n%s", path, got, want.h1, body)
		}
		if strings.Count(body, "page-title") > 1 {
			t.Errorf("%s: more than one page title:\n%s", path, body)
		}
		if got := strings.Contains(body, `<figure class="page-cover">`); got != want.figure {
			t.Errorf("%s: cover shown = %v, want %v:\n%s", path, got, want.figure, body)
		}
	}
}

// The default 500 page: no layout (nothing that reads the database), the theme's strings in the request language.
func TestDefault500Page(t *testing.T) {
	a := newBareApp(t, regMod{"pg", func(r module.Registrar) {
		r.PublicRoute("GET", "/boom", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 500) })
	}})
	s := createSite(t, a, "d.localhost", "default")
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string][]string{
		"/boom":    {`<html lang="en">`, "<h1>Something went wrong</h1>", "<p>The page could not be shown. Try again in a minute.</p>", "site.css"},
		"/uk/boom": {`<html lang="uk">`, "<h1>Щось пішло не так</h1>", "<p>Сторінку не вдалося показати. Спробуйте за хвилину.</p>"},
	} {
		rec := get(a, "d.localhost", path)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
		}
		for _, w := range want {
			if !strings.Contains(rec.Body.String(), w) {
				t.Errorf("%s lacks %q:\n%s", path, w, rec.Body)
			}
		}
	}
}
