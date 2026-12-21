package theme

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

const testThemes = "testdata/themes"

// countHandler counts slog records; it keeps test output quiet.
type countHandler struct {
	mu   sync.Mutex
	n    int
	msgs []string
}

func (h *countHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *countHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.n++
	h.msgs = append(h.msgs, r.Message)
	h.mu.Unlock()
	return nil
}
func (h *countHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *countHandler) WithGroup(string) slog.Handler      { return h }

// captureLogs swaps the default logger for a counting one.
func captureLogs(t *testing.T) *countHandler {
	t.Helper()
	h := &countHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })
	return h
}

// defaults builds a defaults FS from name → body.
func defaults(files map[string]string) []fs.FS {
	m := fstest.MapFS{}
	for name, body := range files {
		m[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return []fs.FS{m}
}

// loadWith copies the basic theme into a temp dir, adds extra files and loads it.
func loadWith(t *testing.T, defs []fs.FS, extra map[string]string) *Theme {
	t.Helper()
	return loadBound(t, defs, extra, nil)
}

// loadBound is loadWith with theme-bound func builders.
func loadBound(t *testing.T, defs []fs.FS, extra map[string]string, bound []func(Handle) template.FuncMap) *Theme {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "basic")
	files := map[string]string{"theme.json": `{"id":"basic","name":"Basic","version":"0.1.0"}`}
	for name, body := range extra {
		files[name] = body
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	th, err := Load(dir, nil, defs, nil, bound)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func render(t *testing.T, th *Theme, name string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	err := th.Execute(&buf, name, nil)
	return buf.String(), err
}

func TestLoadReadsManifest(t *testing.T) {
	th, err := Load(filepath.Join(testThemes, "basic"), nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if th.Manifest.ID != "basic" || th.Manifest.Name != "Basic" || th.Manifest.Version != "0.1.0" {
		t.Fatalf("manifest = %+v", th.Manifest)
	}
	if th.Manifest.Requires.Core != ">=0.1.0" || th.Manifest.Requires.Modules["pages"] != ">=0.1.0" {
		t.Fatalf("requires = %+v", th.Manifest.Requires)
	}
}

func TestLoadRequiresOnlyManifest(t *testing.T) {
	th := loadWith(t, nil, nil) // no templates/, blocks/ or assets/
	if th.Has("page") {
		t.Fatal("unexpected template")
	}
}

func TestLoadMissingManifestIsError(t *testing.T) {
	if _, err := Load(t.TempDir(), nil, nil, nil, nil); err == nil {
		t.Fatal("want error")
	}
}

func TestThemeOverridesDefaults(t *testing.T) {
	defs := defaults(map[string]string{"x.html": `{{ define "block/x" }}default{{ end }}`})
	th, err := Load(filepath.Join(testThemes, "basic"), nil, defs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := render(t, th, "block/x")
	if err != nil {
		t.Fatal(err)
	}
	if got != "theme" {
		t.Fatalf("got %q, want %q", got, "theme")
	}
}

func TestDefaultsApplyWhenThemeSilent(t *testing.T) {
	defs := defaults(map[string]string{"y.html": `{{ define "block/y" }}default{{ end }}`})
	th := loadWith(t, defs, nil)
	got, err := render(t, th, "block/y")
	if err != nil || got != "default" {
		t.Fatalf("got %q, %v", got, err)
	}
}

// Pins a text/template rule: an override with an empty body does not replace the default.
func TestEmptyOverrideDoesNotReplaceDefault(t *testing.T) {
	defs := defaults(map[string]string{"x.html": `{{ define "block/x" }}default{{ end }}`})
	th := loadWith(t, defs, map[string]string{
		"blocks/x.html": `{{ define "block/x" }}{{ end }}`,
	})
	got, err := render(t, th, "block/x")
	if err != nil || got != "default" {
		t.Fatalf("got %q, %v", got, err)
	}
}

// Documented workaround: a comment-only body replaces the default and html/template strips it.
func TestCommentOnlyOverrideBlanksDefault(t *testing.T) {
	defs := defaults(map[string]string{"x.html": `{{ define "block/x" }}default{{ end }}`})
	th := loadWith(t, defs, map[string]string{
		"blocks/x.html": `{{ define "block/x" }}<!-- off -->{{ end }}`,
	})
	got, err := render(t, th, "block/x")
	if err != nil || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestIncludeMissingBlockIsEmpty(t *testing.T) {
	captureLogs(t)
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}a{{ include "block/none" . }}b{{ end }}`,
	})
	got, err := render(t, th, "t")
	if err != nil || got != "ab" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestIncludeMissingBlockWarnsOncePerName(t *testing.T) {
	h := captureLogs(t)
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}{{ include "block/a" . }}{{ include "block/a" . }}{{ include "block/b" . }}{{ end }}`,
	})
	for i := 0; i < 3; i++ {
		if _, err := render(t, th, "t"); err != nil {
			t.Fatal(err)
		}
	}
	if h.n != 2 {
		t.Fatalf("warnings = %d, want 2", h.n)
	}
}

func TestIncludeMissingOtherIsError(t *testing.T) {
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}{{ include "nope" . }}{{ end }}`,
	})
	if _, err := render(t, th, "t"); err == nil {
		t.Fatal("want error")
	}
}

func TestIncludeRendersThemeTemplateWithData(t *testing.T) {
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}[{{ include "inner" "<b>" }}]{{ end }}{{ define "inner" }}<i>{{ . }}</i>{{ end }}`,
	})
	got, err := render(t, th, "t")
	if err != nil {
		t.Fatal(err)
	}
	// include output is trusted HTML; the inner template escapes its own data
	if want := "[<i>&lt;b&gt;</i>]"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestIncludeSelfRecursionIsError(t *testing.T) {
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}{{ include "t" . }}{{ end }}`,
	})
	_, err := render(t, th, "t")
	if err == nil || !strings.Contains(err.Error(), `include "t": nesting too deep`) {
		t.Fatalf("got %v, want nesting too deep error", err)
	}
}

func TestIncludeNestingLimit(t *testing.T) {
	// "r" includes itself once per remaining character of its data.
	th := loadWith(t, nil, map[string]string{
		"templates/r.html": `{{ define "r" }}{{ if . }}x{{ include "r" (slice . 1) }}{{ end }}{{ end }}`,
	})
	var buf bytes.Buffer
	if err := th.Execute(&buf, "r", strings.Repeat("x", maxIncludeDepth)); err != nil {
		t.Fatalf("%d nested includes: %v", maxIncludeDepth, err)
	}
	buf.Reset()
	err := th.Execute(&buf, "r", strings.Repeat("x", maxIncludeDepth+1))
	if err == nil || !strings.Contains(err.Error(), "nesting too deep") {
		t.Fatalf("%d nested includes: got %v, want nesting too deep error", maxIncludeDepth+1, err)
	}
}

func TestAssetFunc(t *testing.T) {
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}{{ asset "site.css" }}{{ end }}`,
	})
	got, err := render(t, th, "t")
	if err != nil || got != "/_assets/site.css" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestCustomFuncsAvailable(t *testing.T) {
	dir := filepath.Join(testThemes, "basic")
	funcs := template.FuncMap{"shout": strings.ToUpper}
	defs := defaults(map[string]string{"s.html": `{{ define "s" }}{{ shout "hi" }}{{ end }}`})
	th, err := Load(dir, nil, defs, funcs, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := render(t, th, "s")
	if err != nil || got != "HI" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestHas(t *testing.T) {
	th, err := Load(filepath.Join(testThemes, "basic"), nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !th.Has("page") || !th.Has("block/x") || th.Has("nope") {
		t.Fatal("Has mismatch")
	}
}

func TestExecuteConcurrent(t *testing.T) {
	captureLogs(t)
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}{{ include "block/none" . }}{{ include "inner" . }}{{ end }}{{ define "inner" }}ok{{ end }}`,
	})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var buf bytes.Buffer
			if err := th.Execute(&buf, "t", nil); err != nil || buf.String() != "ok" {
				t.Errorf("got %q, %v", buf.String(), err)
			}
			_ = th.Has("t")
		}()
	}
	wg.Wait()
}

func TestAssetsServesFilesWithoutListings(t *testing.T) {
	th, err := Load(filepath.Join(testThemes, "basic"), nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := th.Assets()
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	if rec := get("/site.css"); rec.Code != http.StatusOK || rec.Body.String() != "body{}\n" {
		t.Fatalf("file: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get("/sub/a.txt"); rec.Code != http.StatusOK {
		t.Fatalf("nested file: %d", rec.Code)
	}
	for _, p := range []string{"/", "/sub/", "/sub"} {
		if rec := get(p); rec.Code != http.StatusNotFound {
			t.Fatalf("dir %q: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	if rec := get("/nope.css"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", rec.Code)
	}
}

func TestFirstPicksMostSpecific(t *testing.T) {
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "page/pages.page/home" }}h{{ end }}{{ define "page/pages.page" }}p{{ end }}{{ define "page" }}g{{ end }}`,
	})
	chain := func(slug string) []string {
		return []string{"page/pages.page/" + slug, "page/pages.page", "page"}
	}
	if got, ok := th.First(chain("home")...); !ok || got != "page/pages.page/home" {
		t.Errorf("home: got %q, %v", got, ok)
	}
	if got, ok := th.First(chain("about")...); !ok || got != "page/pages.page" {
		t.Errorf("about: got %q, %v", got, ok)
	}
	if got, ok := th.First("nope", "page"); !ok || got != "page" {
		t.Errorf("skip missing: got %q, %v", got, ok)
	}
	if got, ok := th.First("nope", "nada"); ok || got != "" {
		t.Errorf("none defined: got %q, %v", got, ok)
	}
	if _, ok := th.First(); ok {
		t.Error("empty chain found a name")
	}
}

// echoBound builds a func "echo" that executes block/x of the theme it is bound to.
func echoBound(h Handle) template.FuncMap {
	return template.FuncMap{"echo": func() (template.HTML, error) { return h.Execute("block/x", nil) }}
}

func TestThemeFuncsBoundPerTheme(t *testing.T) {
	a := loadBound(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}{{ echo }}{{ end }}`,
		"blocks/x.html":    `{{ define "block/x" }}from-a{{ end }}`,
	}, []func(Handle) template.FuncMap{echoBound})
	b := loadBound(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}{{ echo }}{{ end }}`,
		"blocks/x.html":    `{{ define "block/x" }}from-b{{ end }}`,
	}, []func(Handle) template.FuncMap{echoBound})
	for th, want := range map[*Theme]string{a: "from-a", b: "from-b"} {
		if got, err := render(t, th, "t"); err != nil || got != want {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
}

func TestBoundFuncDuplicateIsLoadError(t *testing.T) {
	dir := filepath.Join(testThemes, "basic")
	if _, err := Load(dir, nil, nil, nil, []func(Handle) template.FuncMap{echoBound, echoBound}); err == nil {
		t.Error("two bound funcs named echo: want error")
	}
	funcs := template.FuncMap{"echo": strings.ToUpper}
	if _, err := Load(dir, nil, nil, funcs, []func(Handle) template.FuncMap{echoBound}); err == nil {
		t.Error("plain and bound func named echo: want error")
	}
}

func TestHandleExecuteDepthCap(t *testing.T) {
	// "r" executes itself through the handle once per remaining character.
	var h Handle
	bound := func(hh Handle) template.FuncMap {
		h = hh
		return template.FuncMap{"rec": func(s string) (template.HTML, error) { return hh.Execute("r", s) }}
	}
	th := loadBound(t, nil, map[string]string{
		"templates/r.html": `{{ define "r" }}{{ if . }}x{{ rec (slice . 1) }}{{ end }}{{ end }}`,
	}, []func(Handle) template.FuncMap{bound})
	// The outer call counts as the first level; the innermost call gets the empty string.
	if _, err := h.Execute("r", strings.Repeat("x", maxIncludeDepth-1)); err != nil {
		t.Fatalf("%d levels: %v", maxIncludeDepth, err)
	}
	_, err := h.Execute("r", strings.Repeat("x", maxIncludeDepth))
	if err == nil || !strings.Contains(err.Error(), "nesting too deep") {
		t.Fatalf("%d levels: got %v, want nesting too deep", maxIncludeDepth+1, err)
	}
	if _, err := h.Execute("nope", nil); err == nil {
		t.Error("Execute of an undefined name: want error")
	}
	_ = th
}

func TestHandleWarnOncePerKey(t *testing.T) {
	cnt := captureLogs(t)
	var h Handle
	loadBound(t, nil, map[string]string{"blocks/x.html": `{{ define "block/x" }}x{{ end }}`}, []func(Handle) template.FuncMap{func(hh Handle) template.FuncMap {
		h = hh
		return nil
	}})
	h.Warn("k", "msg")
	h.Warn("k", "msg")
	h.Warn("other", "msg")
	if cnt.n != 2 {
		t.Fatalf("warnings = %d, want 2", cnt.n)
	}
	if !h.Has("block/x") || h.Has("nope") {
		t.Error("Handle.Has mismatch")
	}
	if got, ok := h.First("nope", "block/x"); !ok || got != "block/x" {
		t.Errorf("Handle.First = %q, %v", got, ok)
	}
}

// captureMsgs swaps the default logger for one recording the messages.
type msgHandler struct {
	mu   sync.Mutex
	msgs []string
}

func (h *msgHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *msgHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.msgs = append(h.msgs, r.Message)
	h.mu.Unlock()
	return nil
}
func (h *msgHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *msgHandler) WithGroup(string) slog.Handler      { return h }

func captureMsgs(t *testing.T) *msgHandler {
	t.Helper()
	h := &msgHandler{}
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })
	return h
}

// withAlias registers an alias for the test's lifetime.
func withAlias(t *testing.T, old, to, since string) {
	t.Helper()
	Alias(old, to, since)
	t.Cleanup(func() {
		aliasMu.Lock()
		delete(aliases, old)
		aliasMu.Unlock()
	})
}

func TestAliasResolvesInFirstAndInclude(t *testing.T) {
	logs := captureMsgs(t)
	withAlias(t, "block/old-name", "block/new-name", "0.4.0")
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "t" }}{{ include "block/old-name" . }}{{ end }}`,
		"blocks/n.html":    `{{ define "block/new-name" }}new{{ end }}`,
	})
	if got, ok := th.First("nope", "block/old-name"); !ok || got != "block/new-name" {
		t.Errorf("First = %q, %v, want block/new-name", got, ok)
	}
	if got, err := render(t, th, "t"); err != nil || got != "new" {
		t.Errorf("include = %q, %v, want new", got, err)
	}
	// Two lookups and a third: one warning per theme.
	th.First("block/old-name")
	want := `theme "basic": "block/old-name" is deprecated since 0.4.0, use "block/new-name"`
	if len(logs.msgs) != 1 || logs.msgs[0] != want {
		t.Errorf("warnings = %q, want exactly %q", logs.msgs, want)
	}
}

func TestAliasLiteralDefinitionWins(t *testing.T) {
	logs := captureMsgs(t)
	withAlias(t, "block/old-name", "block/new-name", "0.4.0")
	th := loadWith(t, nil, map[string]string{
		"blocks/n.html": `{{ define "block/new-name" }}new{{ end }}{{ define "block/old-name" }}old{{ end }}`,
	})
	if got, ok := th.First("block/old-name"); !ok || got != "block/old-name" {
		t.Errorf("First = %q, %v, want the theme's own block/old-name", got, ok)
	}
	if len(logs.msgs) != 0 {
		t.Errorf("warnings = %q, want none", logs.msgs)
	}
}

func TestAliasWithoutTargetIsNotFound(t *testing.T) {
	withAlias(t, "block/old-name", "block/new-name", "0.4.0")
	th := loadWith(t, nil, nil)
	if got, ok := th.First("block/old-name"); ok {
		t.Errorf("First = %q, want not found", got)
	}
}

func TestDeprecatedWarnsOncePerThemeAndKey(t *testing.T) {
	logs := captureMsgs(t)
	var h Handle
	loadBound(t, nil, nil, []func(Handle) template.FuncMap{func(hh Handle) template.FuncMap { h = hh; return nil }})
	Deprecated(h, "oldFn", "newFn", "0.4.0")
	Deprecated(h, "oldFn", "newFn", "0.4.0")
	Deprecated(h, "other", "newFn", "0.4.0")
	if len(logs.msgs) != 2 || logs.msgs[0] != `theme "basic": "oldFn" is deprecated since 0.4.0, use "newFn"` {
		t.Errorf("warnings = %q", logs.msgs)
	}
}

// loadErr is loadWith for a theme that is expected to fail loading.
func loadErr(t *testing.T, extra map[string]string) (*Theme, error) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "basic")
	files := map[string]string{"theme.json": `{"id":"basic","name":"Basic","version":"0.1.0"}`}
	for name, body := range extra {
		files[name] = body
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Load(dir, nil, nil, nil, nil)
}

func TestLoadMenuSlots(t *testing.T) {
	th := loadWith(t, nil, map[string]string{"theme.json": `{"id":"basic","name":"Basic","version":"0.1.0",
		"menus":[{"slot":"header","label":"Header"},{"slot":"footer"}]}`})
	got := th.Manifest.Menus
	if len(got) != 2 || got[0] != (MenuSlot{"header", "Header"}) || got[1] != (MenuSlot{"footer", "footer"}) {
		t.Fatalf("menus = %+v, want header and footer (label defaults to the slot)", got)
	}
	if !th.Manifest.HasMenu("footer") || th.Manifest.HasMenu("sidebar") {
		t.Error("HasMenu")
	}
	for body, want := range map[string]string{
		`[{"slot":"Header"}]`:                  `menu slot "Header"`,
		`[{"slot":"a"},{"slot":"a"}]`:          `menu slot "a" declared twice`,
		`[{"slot":"","label":"Nothing here"}]`: `menu slot ""`,
	} {
		dir := filepath.Join(t.TempDir(), "basic")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"id":"basic","menus":`+body+`}`), 0o644)
		if _, err := Load(dir, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", body, err, want)
		}
	}
}

func TestParseErrorNamesFileAndLine(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"id":"x"}`), 0o644)
	os.MkdirAll(filepath.Join(dir, "blocks"), 0o755)
	os.WriteFile(filepath.Join(dir, "blocks", "hero.html"), []byte("{{define \"block/hero\"}}\n\n{{ lenn . }}{{end}}"), 0o644)
	_, err := Load(dir, nil, nil, nil, nil)
	var te *TemplateError
	if !errors.As(err, &te) || te.File != "blocks/hero.html" || te.Line != 3 {
		t.Fatalf("err %v (%#v), want a TemplateError at blocks/hero.html:3", err, te)
	}
	if want := `blocks/hero.html:3: function "lenn" not defined — did you mean "len"?`; err.Error() != want {
		t.Fatalf("err %q, want %q", err, want)
	}
	// An exec error names the file too, not only the template.
	th := loadWith(t, nil, map[string]string{"templates/p.html": "{{define \"p\"}}\n{{ index . 3 }}{{end}}"})
	if _, err := render(t, th, "p"); err == nil || !strings.Contains(err.Error(), "templates/p.html:2:") {
		t.Fatalf("exec error %v does not name templates/p.html:2", err)
	}
	if names := th.TemplateNames(); !slices.Contains(names, "p") || slices.Contains(names, "templates/p.html") {
		t.Fatalf("TemplateNames %v: want the defines, not the files", names)
	}
}

func TestHint(t *testing.T) {
	for _, c := range []struct{ msg, want string }{
		{`function "imgg" not defined`, `function "imgg" not defined — did you mean "img"?`},
		{`function "zzzzz" not defined`, `function "zzzzz" not defined`}, // nothing within two edits
		{`include: template "hedaer" not found`, `include: template "hedaer" not found — did you mean "header"?`},
		{`no such template "fotter"`, `no such template "fotter" — did you mean "footer"?`},
	} {
		if got := Hint(c.msg, []string{"img", "asset", "imgs2"}, []string{"header", "footer"}); got != c.want {
			t.Errorf("Hint(%q) = %q, want %q", c.msg, got, c.want)
		}
	}
}

func TestTraceIsPerGoroutine(t *testing.T) {
	th := loadWith(t, nil, map[string]string{"templates/p.html": `{{define "p"}}{{ include "q" . }}{{ include "q" . }}{{end}}{{define "q"}}Q{{end}}`})
	tr := StartTrace()
	other := make(chan int)
	go func() { // another goroutine's executions are not in this trace
		var b bytes.Buffer
		th.Execute(&b, "q", nil)
		other <- 0
	}()
	<-other
	out, err := render(t, th, "p")
	tr.Stop()
	if err != nil || out != "QQ" {
		t.Fatalf("render %q, %v", out, err)
	}
	var names []string
	for _, e := range tr.Execs {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "q,q,p" || tr.Execs[0].Sum != tr.Execs[1].Sum || tr.Execs[0].Sum == tr.Execs[2].Sum {
		t.Fatalf("execs %+v", tr.Execs)
	}
	if currentTrace() != nil {
		t.Fatal("trace still open after Stop")
	}
}

func TestDefinedFunc(t *testing.T) {
	th := loadWith(t, nil, map[string]string{
		"templates/t.html": `{{ define "frame/start" }}s{{ end }}{{ define "t" }}{{ defined "frame/start" }} {{ defined "frame/end" }}{{ end }}`,
	})
	got, err := render(t, th, "t")
	if err != nil || got != "true false" {
		t.Fatalf("got %q, %v", got, err)
	}
}
