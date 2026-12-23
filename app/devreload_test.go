package app

import (
	"context"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"openholm.com/core/module"
	"openholm.com/core/rendercache"
	"openholm.com/core/themekit"
)

// devNotes records what the dev server notified.
type devNotes struct {
	mu  sync.Mutex
	evs []devEvent
}

func (n *devNotes) add(event, data string) {
	n.mu.Lock()
	n.evs = append(n.evs, devEvent{event, data})
	n.mu.Unlock()
}

// take returns the events so far and forgets them.
func (n *devNotes) take() []devEvent {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := n.evs
	n.evs = nil
	return out
}

// devPageMod renders "page" at /page (with one item) and at /many (with ten), never stored by the render cache
// when nostore is set.
type devPageMod struct{ nostore bool }

func (devPageMod) Info() module.Info { return module.Info{Name: "pagemod", Version: "0.1.0"} }
func (m devPageMod) Register(r module.Registrar) error {
	rd := r.Renderer()
	page := func(n int) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			if m.nostore {
				rendercache.NoStore(req.Context())
			}
			rd.Render(w, req, http.StatusOK, "page", make([]int, n))
		}
	}
	r.PublicRoute("GET", "/page", page(1))
	r.PublicRoute("GET", "/many", page(10))
	return nil
}

// writeLater writes body to path and moves its mtime forward, so the next poll sees a change even on a coarse clock.
func writeLater(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Duration(touches.Add(1)) * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

// newDevThemeApp is a dev App whose theme "w" is read from a temp source dir holding files; the site w.localhost
// uses it. It returns the source dir and the notifications the app sends.
func newDevThemeApp(t *testing.T, dev bool, files map[string]string, mods ...module.Module) (*App, string, *devNotes) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "w")
	if _, ok := files["theme.json"]; !ok {
		writeLater(t, filepath.Join(dir, "theme.json"), `{"id":"w","name":"W","version":"0.1.0"}`)
	}
	for name, body := range files {
		writeLater(t, filepath.Join(dir, name), body)
	}
	cfg := themeCfg(t)
	cfg.Dev = dev
	a, err := New(context.Background(), cfg, append(mods, themekit.Dir(dir))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	createSite(t, a, "w.localhost", "w")
	notes := &devNotes{}
	if a.dev != nil {
		a.dev.notify = notes.add
	}
	return a, dir, notes
}

const devPage = `{{define "page"}}<html><body><p>%s</p></body></html>{{end}}`

func TestDevTemplateReload(t *testing.T) {
	a, dir, notes := newDevThemeApp(t, true, map[string]string{"templates/page.html": strings.Replace(devPage, "%s", "one", 1)}, devPageMod{})
	if body := get(a, "w.localhost", "/page").Body.String(); !strings.Contains(body, "<p>one</p>") {
		t.Fatalf("first page %q", body)
	}
	a.devCheckThemes() // nothing changed
	if evs := notes.take(); len(evs) != 0 {
		t.Fatalf("events without a change: %+v", evs)
	}

	writeLater(t, filepath.Join(dir, "templates", "page.html"), strings.Replace(devPage, "%s", "two", 1))
	a.devCheckThemes()
	if body := get(a, "w.localhost", "/page").Body.String(); !strings.Contains(body, "<p>two</p>") {
		t.Fatalf("after the edit the page is %q (cache not dropped, or the theme not reloaded)", body)
	}
	if evs := notes.take(); len(evs) != 1 || evs[0] != (devEvent{"reload", ""}) {
		t.Fatalf("events %+v, want one reload", evs)
	}

	// Editor droppings next to the templates are not theme files: no reload.
	for _, f := range []string{"templates/.page.html.swp", "templates/page.html~", "templates/page.html___jb_tmp___",
		"templates/.DS_Store", "templates/.idea/x.html"} {
		writeLater(t, filepath.Join(dir, f), "x")
	}
	a.devCheckThemes()
	if evs := notes.take(); len(evs) != 0 {
		t.Fatalf("swap, backup and dot files: events %+v, want none", evs)
	}
	writeLater(t, filepath.Join(dir, "templates", "page.html"), strings.Replace(devPage, "%s", "three", 1))
	a.devCheckThemes()
	if evs := notes.take(); len(evs) != 1 || evs[0] != (devEvent{"reload", ""}) {
		t.Fatalf("edit after the droppings: events %+v, want one reload", evs)
	}

	// i18n and modules/ are part of the theme too.
	writeLater(t, filepath.Join(dir, "i18n", "en.json"), `{"hi": "Hello"}`)
	a.devCheckThemes()
	if evs := notes.take(); len(evs) != 1 || evs[0].name != "reload" {
		t.Fatalf("i18n edit: events %+v, want reload", evs)
	}
}

func TestDevParseErrorKeepsOldTheme(t *testing.T) {
	a, dir, notes := newDevThemeApp(t, true, map[string]string{"templates/page.html": strings.Replace(devPage, "%s", "one", 1)}, devPageMod{})
	get(a, "w.localhost", "/page")
	writeLater(t, filepath.Join(dir, "templates", "page.html"), "{{define \"page\"}}<html><body>\n<p>broken</p>\n{{ imgg }}\n</body></html>{{end}}")
	a.devCheckThemes()
	rec := get(a, "w.localhost", "/page")
	if body := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(body, "<p>one</p>") {
		t.Fatalf("after a broken edit: %d %q, want the old page", rec.Code, body)
	}
	evs := notes.take()
	if len(evs) != 1 || evs[0].name != "error" {
		t.Fatalf("events %+v, want one error", evs)
	}
	for _, want := range []string{`templates/page.html:3: function "imgg" not defined — did you mean "img"?`, "> 3 | {{ imgg }}"} {
		if !strings.Contains(evs[0].data, want) {
			t.Errorf("error %q does not contain %q", evs[0].data, want)
		}
	}
	// A page loaded while the theme is broken still shows the error.
	a.cache.DropAll()
	if body := get(a, "w.localhost", "/page").Body.String(); !strings.Contains(body, `id="openholm-dev-page"`) || !strings.Contains(body, "did you mean") {
		t.Errorf("page while broken has no error for the overlay: %q", body)
	}
	a.devCheckThemes() // the same broken files: not reported again
	if evs := notes.take(); len(evs) != 0 {
		t.Fatalf("unchanged broken theme: events %+v", evs)
	}

	writeLater(t, filepath.Join(dir, "templates", "page.html"), strings.Replace(devPage, "%s", "fixed", 1))
	a.devCheckThemes()
	if body := get(a, "w.localhost", "/page").Body.String(); !strings.Contains(body, "<p>fixed</p>") || strings.Contains(body, "openholm-dev-page") {
		t.Fatalf("after the fix: %q", body)
	}
	if evs := notes.take(); len(evs) != 1 || evs[0].name != "reload" {
		t.Fatalf("after the fix: events %+v, want reload", evs)
	}
}

func TestDevExecErrorOverlay(t *testing.T) {
	files := map[string]string{
		"templates/page.html":   "{{define \"page\"}}<html><body>\n<p>a</p>\n{{ include \"hedaer\" . }}\n</body></html>{{end}}",
		"templates/header.html": `{{define "header"}}H{{end}}`,
	}
	a, _, _ := newDevThemeApp(t, true, files, devPageMod{})
	rec := get(a, "w.localhost", "/page")
	body := html.UnescapeString(rec.Body.String())
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", rec.Code)
	}
	for _, want := range []string{
		`templates/page.html:3`, `"page"`, `template "hedaer" not found — did you mean "header"?`,
		`1 | {{define "page"}}<html><body>`, `> 3 | {{ include "hedaer" . }}`, `4 | </body></html>{{end}}`,
		devScriptTag,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("overlay does not contain %q:\n%s", want, body)
		}
	}

	// Outside dev: the plain 500, nothing of the theme's source.
	b, _, _ := newDevThemeApp(t, false, files, devPageMod{})
	rec = get(b, "w.localhost", "/page")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "hedaer") {
		t.Fatalf("production error page: %d %q", rec.Code, rec.Body.String())
	}
}

func TestTemplateMetrics(t *testing.T) {
	files := map[string]string{
		"templates/page.html": `{{define "page"}}<html><body>{{ range .Data }}{{ include "item" "x" }}{{ end }}</body></html>{{end}}`,
		"templates/item.html": `{{define "item"}}<i>{{ . }}</i>{{end}}`,
	}
	a, _, _ := newDevThemeApp(t, true, files, devPageMod{nostore: true})
	for range 3 {
		if rec := get(a, "w.localhost", "/page"); rec.Code != http.StatusOK {
			t.Fatalf("page: %d", rec.Code)
		}
	}
	stats := a.dev.metrics.snapshot()
	if s := stats["page"]; s.calls != 3 || s.max <= 0 || s.total < s.max {
		t.Fatalf("page stats %+v, want 3 calls with times", s)
	}
	rec := get(a, "any.localhost", "/_dev/templates")
	if rec.Code != http.StatusOK || !regexp.MustCompile(`<td>page</td><td>3</td>`).MatchString(rec.Body.String()) {
		t.Fatalf("/_dev/templates: %d %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "wrap in cached") {
		t.Fatal("hint before any template repeated its output")
	}
	get(a, "w.localhost", "/many") // "item" renders the same output ten times
	body := get(a, "any.localhost", "/_dev/templates").Body.String()
	if !strings.Contains(body, "wrap in cached") || !strings.Contains(body, "item") {
		t.Fatalf("no hint after ten identical renders: %q", body)
	}

	b, _, _ := newDevThemeApp(t, false, files, devPageMod{nostore: true})
	if rec := get(b, "w.localhost", "/_dev/templates"); rec.Code != http.StatusNotFound {
		t.Fatalf("production /_dev/templates: %d, want 404", rec.Code)
	}
}

func TestDevDeprecationWarningsPerRequest(t *testing.T) {
	files := map[string]string{"templates/page.html": `{{define "page"}}<html><body>{{ oldFn "a" 2 }}</body></html>{{end}}`}
	a, _, _ := newDevThemeApp(t, true, files, devPageMod{}, depMod{replacement: "newFn"})
	for i := range 2 { // logged once, but shown on every page that uses it
		a.cache.DropAll()
		body := get(a, "w.localhost", "/page").Body.String()
		if !strings.Contains(body, "aa") || !strings.Contains(body, `\"oldFn\" is deprecated since 0.4.0, use \"newFn\"`) {
			t.Fatalf("request %d: no deprecation warning for the overlay: %q", i+1, body)
		}
	}
	b, _, _ := newDevThemeApp(t, false, files, devPageMod{}, depMod{replacement: "newFn"})
	if body := get(b, "w.localhost", "/page").Body.String(); strings.Contains(body, "deprecated") {
		t.Fatalf("production page has dev warnings: %q", body)
	}
}

func TestDevBlockSchemaChangeRestarts(t *testing.T) {
	files := map[string]string{
		"templates/page.html":     strings.Replace(devPage, "%s", "one", 1),
		"blocks/note.html":        `{{define "block/note"}}<aside>{{ .text }}</aside>{{end}}`,
		"blocks/note.schema.json": `{"label": "Note", "schema": {"type": "object"}}`,
	}
	a, dir, notes := newDevThemeApp(t, true, files, devPageMod{})
	writeLater(t, filepath.Join(dir, "blocks", "note.schema.json"), `{"label": "Note", "schema": {"type": "object", "required": ["text"]}}`)
	a.devCheckThemes()
	if evs := notes.take(); len(evs) != 1 || evs[0] != (devEvent{"restart", ""}) {
		t.Fatalf("schema change: events %+v, want restart", evs)
	}
	writeLater(t, filepath.Join(dir, "starters", "home.json"), `{"label": "Home", "type": "pages.page", "blocks": []}`)
	a.devCheckThemes()
	if evs := notes.take(); len(evs) != 1 || evs[0].name != "reload" {
		t.Fatalf("starter added: events %+v, want reload", evs)
	}
	writeLater(t, filepath.Join(dir, "patterns", "faq.json"), `{"label": "FAQ", "blocks": []}`)
	a.devCheckThemes()
	if evs := notes.take(); len(evs) != 1 || evs[0].name != "reload" {
		t.Fatalf("pattern added: events %+v, want reload", evs)
	}
}

func TestDevAssetNotify(t *testing.T) {
	a, themes, now := newAssetApp(t, true)
	notes := &devNotes{}
	a.dev.notify = notes.add
	if err := a.buildAssets(); err != nil {
		t.Fatal(err)
	}
	writeLater(t, filepath.Join(themes, "t", "assets", "css", "site.css"), "body{color:blue}")
	*now = now.Add(2 * time.Second)
	a.devCheckThemes()
	evs := notes.take()
	if len(evs) != 1 || evs[0].name != "css" || !regexp.MustCompile(`^/_assets/css/site\.[0-9a-f]{10}\.css$`).MatchString(evs[0].data) {
		t.Fatalf("CSS edit: events %+v, want css <new url>", evs)
	}
	if got := assetHref.FindStringSubmatch(get(a, "a.localhost", "/hello").Body.String())[1]; got != evs[0].data {
		t.Fatalf("page links %s, notified %s", got, evs[0].data)
	}

	writeLater(t, filepath.Join(themes, "t", "assets", "js", "app.js"), "console.log(1)")
	*now = now.Add(2 * time.Second)
	a.devCheckThemes()
	if evs := notes.take(); len(evs) != 1 || evs[0] != (devEvent{"reload", ""}) {
		t.Fatalf("JS added: events %+v, want reload", evs)
	}

	writeLater(t, filepath.Join(themes, "t", "assets", "css", "site.css"), `@import "./missing.css";`)
	*now = now.Add(2 * time.Second)
	a.devCheckThemes()
	if evs := notes.take(); len(evs) != 1 || evs[0].name != "error" || !strings.Contains(evs[0].data, "site.css") {
		t.Fatalf("broken CSS: events %+v, want an error naming the file", evs)
	}
}
