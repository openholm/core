package app

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"log/slog"
	coreversion "openholm.com/core/version"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"openholm.com/core/config"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/themekit"
)

// testdataTheme is the fixture theme "t" in testdata/themes/t.
func testdataTheme() module.Theme { return themekit.Dir("testdata/themes/t") }

// testTheme is a theme part over files (name → body) held in memory; without a theme.json in files it gets
// {"id": id, "version": "0.1.0"}. It has no source dir, so it is materialised in dev too.
func testTheme(t *testing.T, id string, files map[string]string) module.Theme {
	t.Helper()
	return testThemeReg(t, id, files, nil)
}

// testThemeReg is testTheme with a RegisterTheme func.
func testThemeReg(t *testing.T, id string, files map[string]string, register func(module.ThemeRegistrar) error) module.Theme {
	t.Helper()
	m := fstest.MapFS{"theme.json": {Data: []byte(`{"id":"` + id + `","name":"` + id + `","version":"0.1.0"}`)}}
	for name, body := range files {
		m[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return memTheme{themekit.New(m, register)}
}

// memTheme hides the source dir themekit takes from the caller (the app package dir).
type memTheme struct{ module.Theme }

func (memTheme) SourceDir() string { return "" }

// versionMod is a module that registers nothing, at a version.
type versionMod struct {
	name, version string
	funcs         template.FuncMap
}

func (m versionMod) Info() module.Info { return module.Info{Name: m.name, Version: m.version} }
func (m versionMod) Register(r module.Registrar) error {
	if m.funcs != nil {
		r.TemplateFuncs(m.funcs)
	}
	return nil
}

// themeCfg is a config over a fresh data dir.
func themeCfg(t *testing.T) config.Config {
	t.Helper()
	quietLogs(t)
	return config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
}

// panicTheme fails the test if the app ever treats it as a module.
type panicTheme struct {
	module.Theme
	calls int
}

func (p *panicTheme) Register(module.Registrar) error { panic("Register called on a theme") }
func (p *panicTheme) RegisterTheme(r module.ThemeRegistrar) error {
	p.calls++
	return p.Theme.RegisterTheme(r)
}

func TestThemePartNeverRegisters(t *testing.T) {
	p := &panicTheme{Theme: testThemeReg(t, "p", map[string]string{
		"templates/hello.html": `{{define "hello"}}{{ shout .Data }}{{end}}`,
	}, func(r module.ThemeRegistrar) error {
		r.TemplateFuncs(template.FuncMap{"shout": strings.ToUpper})
		return nil
	})}
	a, _, _ := newApp(t, &helloMod{}, p)
	if p.calls != 1 {
		t.Fatalf("RegisterTheme called %d times, want 1", p.calls)
	}
	createSite(t, a, "p.localhost", "p")
	if rec := get(a, "p.localhost", "/hello"); rec.Code != 200 || rec.Body.String() != "WORLD" {
		t.Fatalf("got %d %q, want the theme's own func at work", rec.Code, rec.Body.String())
	}
}

func TestThemeFuncClashesWithModule(t *testing.T) {
	p := testThemeReg(t, "p", nil, func(r module.ThemeRegistrar) error {
		r.TemplateFuncs(template.FuncMap{"shout": strings.ToUpper})
		return nil
	})
	_, err := New(context.Background(), themeCfg(t), versionMod{name: "m", version: "0.1.0",
		funcs: template.FuncMap{"shout": strings.ToLower}}, p)
	if want := `theme "p": template func "shout" already registered`; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// withoutCoreDefault leaves the core's default theme out of the apps the test builds: its modules/ templates
// need the real funcs of the modules a test fakes by name.
func withoutCoreDefault(t *testing.T) {
	prev := coreDefault
	t.Cleanup(func() { coreDefault = prev })
	coreDefault = nil
}

func TestThemeRequiresChecked(t *testing.T) {
	withoutCoreDefault(t)
	a := testTheme(t, "a", map[string]string{"theme.json": `{"id":"a","version":"0.1.0",
		"requires":{"core":"^0.1","modules":{"blocks":"^2.0","forms":"^1.0"}}}`})
	b := testTheme(t, "b", map[string]string{"theme.json": `{"id":"b","version":"0.1.0","requires":{"core":">=9.0.0"}}`})
	_, err := New(context.Background(), themeCfg(t), versionMod{name: "blocks", version: "0.1.0"}, a, b)
	want := `theme "a": needs module "blocks" ^2.0, build has 0.1.0` + "\n" +
		`theme "a": needs module "forms", which is not in the build` + "\n" +
		`theme "b": needs core >=9.0.0, build has ` + coreversion.Version
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}

	ok := testTheme(t, "a", map[string]string{"theme.json": `{"id":"a","version":"0.1.0",
		"requires":{"core":"^0.1","modules":{"blocks":"^0.1"}}}`})
	if _, err := New(context.Background(), themeCfg(t), versionMod{name: "blocks", version: "0.1.3"}, ok); err != nil {
		t.Fatalf("met requirements: %v", err)
	}
}

func TestThemeOptionalChecked(t *testing.T) {
	part := func() module.Theme {
		return testTheme(t, "a", map[string]string{"theme.json": `{"id":"a","version":"0.1.0","optional":{"seo":"^9.0"}}`})
	}
	if _, err := New(context.Background(), themeCfg(t), part()); err != nil {
		t.Fatalf("optional module absent: %v", err)
	}
	_, err := New(context.Background(), themeCfg(t), versionMod{name: "seo", version: "0.1.0"}, part())
	if want := `theme "a": needs module "seo" ^9.0, build has 0.1.0`; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestModulesFolderLoadedWhenBuilt(t *testing.T) {
	part := func() module.Theme {
		return testTheme(t, "m", map[string]string{
			"templates/page.html":    `{{define "page"}}p{{end}}`,
			"modules/seo/x.html":     `{{define "seo/x"}}{{ seoOnly }}{{end}}`,
			"modules/forms/f.html":   `{{define "forms/f"}}{{ formsOnly }}{{end}}`,
			"modules/seo/notes.txt":  `not a template`,
			"modules/seo/sub/y.html": `{{define "seo/y"}}{{ nobody }}{{end}}`,
		})
	}
	a, err := New(context.Background(), themeCfg(t), part())
	if err != nil {
		t.Fatalf("seo not built: %v", err)
	}
	if th := a.themes()["m"]; !th.Has("page") || th.Has("seo/x") {
		t.Fatal("modules/seo parsed without seo in the build")
	}
	a.Close()

	seo := versionMod{name: "seo", version: "0.1.0", funcs: template.FuncMap{"seoOnly": func() string { return "s" }}}
	a, err = New(context.Background(), themeCfg(t), seo, part())
	if err != nil {
		t.Fatalf("seo built: %v", err)
	}
	if th := a.themes()["m"]; !th.Has("seo/x") || th.Has("forms/f") {
		t.Fatal("want modules/seo parsed and modules/forms not")
	}
	a.Close()

	// Parsed means checked: an unknown func there fails the start once the module is built.
	_, err = New(context.Background(), themeCfg(t), versionMod{name: "seo", version: "0.1.0"}, part())
	if err == nil || !strings.Contains(err.Error(), `function "seoOnly" not defined`) {
		t.Fatalf("err = %v, want the unknown func", err)
	}
}

func TestDuplicateThemeID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x")
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"id":"x","version":"0.1.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := New(context.Background(), themeCfg(t), testTheme(t, "x", nil), themekit.Dir(dir))
	want := `duplicate theme "x": openholm.com/core/app and ` + dir
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestCoreDefaultUnlessPartHasDefault(t *testing.T) {
	prev := coreDefault
	t.Cleanup(func() { coreDefault = prev })
	coreDefault = func() module.Theme {
		return testTheme(t, "default", map[string]string{"templates/who.html": `{{define "who"}}core{{end}}`})
	}
	who := func(a *App) string {
		var b bytes.Buffer
		if err := a.themes()["default"].Execute(&b, "who", nil); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	a, err := New(context.Background(), themeCfg(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := who(a); got != "core" {
		t.Errorf("no default part: who = %q, want core", got)
	}
	a.Close()
	a, err = New(context.Background(), themeCfg(t),
		testTheme(t, "default", map[string]string{"templates/who.html": `{{define "who"}}own{{end}}`}))
	if err != nil {
		t.Fatalf("own default: %v", err)
	}
	if got := who(a); got != "own" {
		t.Errorf("own default: who = %q, want own", got)
	}
	a.Close()
}

// signalOn is a slog handler that closes ch when a record with message msg is logged.
type signalOn struct {
	msg  string
	ch   chan struct{}
	once sync.Once
}

func (h *signalOn) Enabled(context.Context, slog.Level) bool { return true }
func (h *signalOn) Handle(_ context.Context, r slog.Record) error {
	if r.Message == h.msg {
		h.once.Do(func() { close(h.ch) })
	}
	return nil
}
func (h *signalOn) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *signalOn) WithGroup(string) slog.Handler      { return h }

func TestServeRefusesMissingSiteTheme(t *testing.T) {
	ctx := context.Background()
	cfg := themeCfg(t)
	old := openApp(t, cfg, t0, testTheme(t, "x", nil))
	if err := old.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	createSite(t, old, "a.localhost", "x") // old stays open: on test-mode Postgres the last Close drops the database

	a := openApp(t, cfg, t0, testTheme(t, "u", nil))
	var out bytes.Buffer
	a.stdout = &out
	// Bounded: a serve that does not refuse would run until the context ends.
	refused, stop := context.WithTimeout(ctx, 30*time.Second)
	err := a.RunCommand(refused, []string{"serve"})
	stop()
	want := `site "Test Site" (id 1) uses theme "x", which is not in the build — run: openholm site theme --site 1 --theme <id>`
	if err == nil || err.Error() != want {
		t.Fatalf("serve: err = %v\nwant %s", err, want)
	}
	if err := a.RunCommand(ctx, []string{"site", "theme", "--site", "1", "--theme", "nope"}); !errors.Is(err, site.ErrUnknownTheme) {
		t.Fatalf("unknown theme: err = %v, want ErrUnknownTheme", err)
	}
	if err := a.RunCommand(ctx, []string{"site", "theme", "--site", "1", "--theme", "u"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "site 1: theme u\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if s, err := a.Sites().ByHost(ctx, "a.localhost"); err != nil || s.Theme != "u" {
		t.Fatalf("site after the switch: %+v, %v", s, err)
	}

	listening := &signalOn{msg: "listening", ch: make(chan struct{})}
	prev := slog.Default()
	slog.SetDefault(slog.New(listening))
	t.Cleanup(func() { slog.SetDefault(prev) })
	sctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- a.RunCommand(sctx, []string{"serve"}) }()
	select {
	case <-listening.ch:
	case err := <-done:
		cancel()
		t.Fatalf("serve after the fix: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not start")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}
}

// srcTheme is a theme part whose source dir is src.
type srcTheme struct {
	module.Theme
	src string
}

func (s srcTheme) SourceDir() string { return s.src }

func TestDevReadsSourceDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"id":"d","version":"0.1.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := themeCfg(t)
	cfg.Dev = true
	a, err := New(context.Background(), cfg, themekit.Dir(dir), srcTheme{testTheme(t, "gone", nil), filepath.Join(dir, "nope")})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if got := a.themes()["d"].Dir; got != dir {
		t.Errorf("dev: Dir = %q, want the source dir %q", got, dir)
	}
	cache := filepath.Join(cfg.DataDir, "cache", "themesrc") + string(filepath.Separator)
	if got := a.themes()["gone"].Dir; !strings.HasPrefix(got, cache) {
		t.Errorf("dev without a source dir: Dir = %q, want under %s", got, cache)
	}

	cfg = themeCfg(t)
	b, err := New(context.Background(), cfg, themekit.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	cache = filepath.Join(cfg.DataDir, "cache", "themesrc") + string(filepath.Separator)
	if got := b.themes()["d"].Dir; !strings.HasPrefix(got, cache) || filepath.Base(got) != "d" {
		t.Errorf("not dev: Dir = %q, want <cache>/<sha8>/d", got)
	}
}

// TestDevRefusesIDEditWithoutRebuild: the id of a theme comes from the build; a dev source dir whose theme.json
// has another id needs a rebuild, not a silent second identity.
func TestDevRefusesIDEditWithoutRebuild(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"id":"renamed","version":"0.1.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := themeCfg(t)
	cfg.Dev = true
	_, err := New(context.Background(), cfg, srcTheme{testTheme(t, "orig", nil), dir})
	if err == nil || !strings.Contains(err.Error(), "rebuild") || !strings.Contains(err.Error(), `"renamed"`) {
		t.Fatalf("err = %v, want a refusal with a rebuild hint", err)
	}
}
