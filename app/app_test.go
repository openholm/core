package app

import (
	"bytes"
	"context"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/config"
	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// helloMod is a fake module exercising routes, migrations, templates and commands.
type helloMod struct {
	said [][]string
}

func (m *helloMod) Info() module.Info { return module.Info{Name: "hello", Version: "0.1.0"} }

func (m *helloMod) Register(r module.Registrar) error {
	// Selecting from core_sites fails unless the core set ran first.
	hello := &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE hello_sites AS SELECT id FROM core_sites;\n")}
	r.Migrations(fstest.MapFS{"sqlite/00001_hello.sql": hello, "postgres/00001_hello.sql": hello})
	r.Templates(fstest.MapFS{"404.html": {Data: []byte(`{{define "404"}}<p>no such page</p>{{end}}`)}})
	rd := r.Renderer()
	r.PublicRoute("GET", "/hello", func(w http.ResponseWriter, req *http.Request) {
		rd.Render(w, req, http.StatusOK, "hello", "world")
	})
	r.PublicRoute("GET", "/broken", func(w http.ResponseWriter, req *http.Request) {
		rd.Render(w, req, http.StatusOK, "broken", nil)
	})
	r.PublicRoute("GET", "/first", func(w http.ResponseWriter, req *http.Request) {
		rd.RenderFirst(w, req, http.StatusOK, []string{"nope/specific", "hello", "loop"}, "chain")
	})
	r.PublicRoute("GET", "/missing-template", func(w http.ResponseWriter, req *http.Request) {
		rd.Render(w, req, http.StatusOK, "nope", nil)
	})
	r.PublicRoute("GET", "/none", func(w http.ResponseWriter, req *http.Request) {
		rd.RenderFirst(w, req, http.StatusOK, []string{"nope/a", "nope/b"}, nil)
	})
	r.PublicRoute("GET", "/loop", func(w http.ResponseWriter, req *http.Request) {
		rd.Render(w, req, http.StatusOK, "loop", nil)
	})
	r.Command("hello say", "<text>  echo the text", func(ctx context.Context, args []string) error {
		m.said = append(m.said, args)
		return nil
	})
	return nil
}

// quietLogs routes slog into a buffer for the test's lifetime.
func quietLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// newApp builds a migrated App over a temp DB and the testdata themes.
func newApp(t *testing.T, mods ...module.Module) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	return newAppAdmin(t, "", mods...)
}

// newAppAdmin is newApp with the admin host set.
func newAppAdmin(t *testing.T, adminHost string, mods ...module.Module) (*App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	quietLogs(t)
	ctx := context.Background()
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(), AdminHost: adminHost}
	a, err := New(ctx, cfg, append(mods, testdataTheme())...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	var stdout, stderr bytes.Buffer
	a.stdout, a.stderr = &stdout, &stderr
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return a, &stdout, &stderr
}

func createSite(t *testing.T, a *App, host, theme string) site.Site {
	t.Helper()
	s, err := a.Sites().Create(context.Background(), site.CreateInput{
		Name: "Test Site", Host: host, DefaultLocale: "en", Theme: theme,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(a *App, host, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec
}

func TestHealth(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	rec := get(a, "anything.example", "/_health")
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Errorf("got %d %q, want 200 %q", rec.Code, rec.Body.String(), "ok\n")
	}
}

func TestUnknownHost(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	rec := get(a, "nope.localhost", "/hello")
	if rec.Code != http.StatusNotFound || rec.Body.String() != "unknown site\n" {
		t.Errorf("got %d %q, want 404 %q", rec.Code, rec.Body.String(), "unknown site\n")
	}
}

func TestModuleRouteRendersTheme(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "t.localhost", "t")
	rec := get(a, "t.localhost", "/hello")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %q", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"hello world", "Test Site"} {
		if !strings.Contains(body, want) {
			t.Errorf("body %q does not contain %q", body, want)
		}
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestRenderErrorWritesNoPartialHTML(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "t.localhost", "t")
	rec := get(a, "t.localhost", "/broken")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if body := rec.Body.String(); strings.Contains(body, "<p>start") {
		t.Errorf("body leaks partial HTML: %q", body)
	}
}

func TestSelfIncludeIs500(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "t.localhost", "t")
	rec := get(a, "t.localhost", "/loop")
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error\n" {
		t.Errorf("got %d %q, want 500 %q", rec.Code, rec.Body.String(), "internal error\n")
	}
}

// head sends a HEAD request through a real server, which drops response bodies as clients see them.
func head(t *testing.T, a *App, host, path string) (int, string) {
	t.Helper()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	req, err := http.NewRequest("HEAD", srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestHeadServesGetRoutes(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "t.localhost", "t")
	for _, tc := range []struct{ host, path string }{
		{"t.localhost", "/hello"},
		{"anything.example", "/_health"},
	} {
		code, body := head(t, a, tc.host, tc.path)
		if code != http.StatusOK || body != "" {
			t.Errorf("HEAD %s%s = %d %q, want 200 with empty body", tc.host, tc.path, code, body)
		}
	}
}

func TestWrongMethodUnknownHostIs404(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	req := httptest.NewRequest("POST", "/hello", nil)
	req.Host = "nope.localhost"
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || rec.Body.String() != "unknown site\n" {
		t.Errorf("got %d %q, want 404 %q", rec.Code, rec.Body.String(), "unknown site\n")
	}
}

func TestWrongMethodKnownHostIs405(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "t.localhost", "t")
	req := httptest.NewRequest("POST", "/hello", nil)
	req.Host = "t.localhost"
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow = %q, want %q", allow, "GET, HEAD")
	}
}

func TestMissingThemeIs500(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "a.localhost", "absent")
	rec := get(a, "a.localhost", "/hello")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if want := `theme "absent" is not installed`; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("body %q does not contain %q", rec.Body.String(), want)
	}
}

func TestUnmatchedRouteRenders404Template(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "t.localhost", "t")
	rec := get(a, "t.localhost", "/missing")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no such page") {
		t.Errorf("got %d %q, want 404 with the 404 template", rec.Code, rec.Body.String())
	}
}

func TestMigrateRunsCoreFirstAndIsIdempotent(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{}) // first Migrate
	ctx := context.Background()
	if err := a.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	for owner, want := range map[string]int64{"core": 22, "hello": 1} {
		v, err := migrate.Version(ctx, a.db, owner)
		if err != nil {
			t.Fatal(err)
		}
		if v != want {
			t.Errorf("version of %s = %d, want %d", owner, v, want)
		}
	}
	tables, err := db.Tables(ctx, a.db, "openholm_migrations_core")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tables, "openholm_migrations_core") {
		t.Error("openholm_migrations_core does not exist")
	}
}

func TestCLISiteCreate(t *testing.T) {
	a, stdout, _ := newApp(t, &helloMod{})
	ctx := context.Background()
	err := a.RunCommand(ctx, []string{"site", "create", "--name", "x", "--host", "x.localhost", "--locale", "en", "--theme", "t"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Sites().ByHost(ctx, "x.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "x" || s.DefaultLocale != "en" || s.Theme != "t" {
		t.Errorf("unexpected site %+v", s)
	}
	if want := "site 1 created\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

func TestCLIUnknownCommand(t *testing.T) {
	a, _, stderr := newApp(t, &helloMod{})
	err := a.RunCommand(context.Background(), []string{"nope"})
	if err == nil || err.Error() != `unknown command "nope"` {
		t.Fatalf("err = %v, want unknown command \"nope\"", err)
	}
	for _, want := range []string{"serve", "migrate", "site create", "hello say"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("usage %q does not list %q", stderr.String(), want)
		}
	}
}

func TestModuleCommandRuns(t *testing.T) {
	m := &helloMod{}
	a, _, _ := newApp(t, m)
	if err := a.RunCommand(context.Background(), []string{"hello", "say", "x"}); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"x"}}; !reflect.DeepEqual(m.said, want) {
		t.Errorf("command got %q, want %q", m.said, want)
	}
}

func TestTLSCheck(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "test.platform.test", "t")
	cases := []struct {
		query string
		want  int
	}{
		{"?domain=test.platform.test", 200},
		{"?domain=Test.Platform.Test.", 200},
		{"?domain=test.platform.test:443", 200},
		{"?domain=nope.platform.test", 404},
		{"?domain=127.0.0.1", 404},
		{"?domain=", 400},
		{"", 400},
	}
	for _, c := range cases {
		// The Host header is unrelated to the queried domain.
		rec := get(a, "caddy.internal", "/_tls/check"+c.query)
		if rec.Code != c.want {
			t.Errorf("%q: status = %d, want %d", c.query, rec.Code, c.want)
		}
		if c.want == 200 && rec.Body.String() != "ok\n" {
			t.Errorf("%q: body = %q, want \"ok\\n\"", c.query, rec.Body.String())
		}
	}
}

func TestRenderFirstUsesFirstDefined(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "t.localhost", "t")
	rec := get(a, "t.localhost", "/first")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello chain") {
		t.Errorf("got %d %q, want 200 with the hello template", rec.Code, rec.Body.String())
	}
}

func TestRenderFirstNoneIs500(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	createSite(t, a, "t.localhost", "t")
	rec := get(a, "t.localhost", "/none")
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error\n" {
		t.Errorf("got %d %q, want 500 %q", rec.Code, rec.Body.String(), "internal error\n")
	}
	// Same answer as a single missing name.
	one := get(a, "t.localhost", "/missing-template")
	if one.Code != rec.Code || one.Body.String() != rec.Body.String() {
		t.Errorf("Render of a missing name = %d %q, want %d %q", one.Code, one.Body.String(), rec.Code, rec.Body.String())
	}
}

// themeFuncMod registers one theme-bound func per name.
type themeFuncMod struct {
	name  string
	funcs []string
}

func (m themeFuncMod) Info() module.Info { return module.Info{Name: m.name, Version: "0.1.0"} }
func (m themeFuncMod) Register(r module.Registrar) error {
	for _, f := range m.funcs {
		f := f
		r.ThemeFuncs(func(h theme.Handle) template.FuncMap {
			return template.FuncMap{f: func() template.HTML { return template.HTML(f + "-bound") }}
		})
	}
	r.Templates(fstest.MapFS{"bf.html": {Data: []byte(`{{define "bf"}}{{ one }}{{end}}`)}})
	return nil
}

func TestThemeFuncsReachTemplates(t *testing.T) {
	quietLogs(t)
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
	a, err := New(context.Background(), cfg, themeFuncMod{name: "bf", funcs: []string{"one"}}, testdataTheme())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	var buf bytes.Buffer
	if err := a.themes()["t"].Execute(&buf, "bf", nil); err != nil || buf.String() != "one-bound" {
		t.Errorf("got %q, %v", buf.String(), err)
	}
}

func TestThemeFuncsDuplicateIsRegistrationError(t *testing.T) {
	quietLogs(t)
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
	for name, mods := range map[string][]module.Module{
		"same module":    {themeFuncMod{name: "a", funcs: []string{"dup", "dup"}}},
		"across modules": {themeFuncMod{name: "a", funcs: []string{"dup"}}, themeFuncMod{name: "b", funcs: []string{"dup"}}},
	} {
		a, err := New(context.Background(), cfg, mods...)
		if err == nil {
			a.Close()
			t.Errorf("%s: want a registration error", name)
			continue
		}
		if !strings.Contains(err.Error(), `"dup"`) {
			t.Errorf("%s: error %q does not name the func", name, err)
		}
	}
}

// depMod registers newFn (plain), boundFn (theme-bound) and deprecated aliases of both.
type depMod struct{ replacement string }

func (m depMod) Info() module.Info { return module.Info{Name: "dep", Version: "0.1.0"} }
func (m depMod) Register(r module.Registrar) error {
	r.TemplateFuncs(template.FuncMap{"newFn": func(s string, n int) string { return strings.Repeat(s, n) }})
	r.ThemeFuncs(func(theme.Handle) template.FuncMap {
		return template.FuncMap{"boundFn": func(s string) (template.HTML, error) { return template.HTML("<b>" + s + "</b>"), nil }}
	})
	r.DeprecatedFunc("oldFn", m.replacement, "0.4.0")
	r.DeprecatedFunc("oldBound", "boundFn", "0.4.0")
	r.Templates(fstest.MapFS{"dep.html": {Data: []byte(`{{define "dep"}}{{ oldFn "ab" 2 }}|{{ oldFn "c" 3 }}|{{ oldBound "x" }}{{end}}`)}})
	return nil
}

func newDepApp(t *testing.T, mods ...module.Module) (*App, *bytes.Buffer, error) {
	t.Helper()
	logs := quietLogs(t)
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
	a, err := New(context.Background(), cfg, append(mods, testdataTheme())...)
	if err == nil {
		t.Cleanup(func() { a.Close() })
	}
	return a, logs, err
}

func TestDeprecatedFuncWarnsOnce(t *testing.T) {
	a, logs, err := newDepApp(t, depMod{replacement: "newFn"})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := a.themes()["t"].Execute(&buf, "dep", nil); err != nil || buf.String() != "abab|ccc|<b>x</b>" {
		t.Fatalf("got %q, %v", buf.String(), err)
	}
	buf.Reset()
	if err := a.themes()["t"].Execute(&buf, "dep", nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`theme "t": "oldFn" is deprecated since 0.4.0, use "newFn"`,
		`theme "t": "oldBound" is deprecated since 0.4.0, use "boundFn"`,
	} {
		if n := strings.Count(logs.String(), strconv.Quote(want)); n != 1 {
			t.Errorf("%q logged %d times, want once; log:\n%s", want, n, logs)
		}
	}
}

func TestDeprecatedFuncUnknownReplacementIsRegistrationError(t *testing.T) {
	_, _, err := newDepApp(t, depMod{replacement: "nope"})
	if err == nil || !strings.Contains(err.Error(), `"nope"`) || !strings.Contains(err.Error(), `"oldFn"`) {
		t.Errorf("got %v, want an error naming oldFn and nope", err)
	}
}

// cycleMod registers deprecated aliases that point to each other.
type cycleMod struct{}

func (cycleMod) Info() module.Info { return module.Info{Name: "cycle", Version: "0.1.0"} }
func (cycleMod) Register(r module.Registrar) error {
	r.DeprecatedFunc("aFn", "bFn", "0.4.0")
	r.DeprecatedFunc("bFn", "aFn", "0.4.0")
	return nil
}

func TestDeprecatedFuncCycleIsRegistrationError(t *testing.T) {
	_, _, err := newDepApp(t, cycleMod{})
	if err == nil || !strings.Contains(err.Error(), "cycle") || !strings.Contains(err.Error(), `"aFn"`) {
		t.Errorf("got %v, want an error naming the cycle", err)
	}
	// A chain without a cycle still works: oldFn → oldBound → boundFn.
	if _, _, err := newDepApp(t, depMod{replacement: "oldBound"}); err != nil {
		t.Errorf("chain refused: %v", err)
	}
}

func TestDeprecatedFuncDuplicateNameIsRegistrationError(t *testing.T) {
	_, _, err := newDepApp(t, themeFuncMod{name: "a", funcs: []string{"oldFn"}}, depMod{replacement: "newFn"})
	if err == nil || !strings.Contains(err.Error(), `"oldFn"`) {
		t.Errorf("got %v, want an error naming oldFn", err)
	}
}

func TestTemplateFuncNames(t *testing.T) {
	a, _, err := newDepApp(t, depMod{replacement: "newFn"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"asset", "assetPreloads", "assetTag", "boundFn", "cached", "defined", "field", "img", "include", "newFn", "oldBound", "oldFn"}
	if got := a.TemplateFuncNames(); !reflect.DeepEqual(got, want) {
		t.Errorf("TemplateFuncNames = %v, want %v", got, want)
	}
}

func TestPostgresNeedsS3(t *testing.T) {
	quietLogs(t)
	ctx := context.Background()
	const refusal = "postgres needs OPENHOLM_STORAGE=s3 (several copies cannot share a local disk)"
	// Nothing listens on port 1: a config that passes the check fails on the connection instead.
	pgURL := "postgres://openholm@127.0.0.1:1/openholm?sslmode=disable&connect_timeout=5"
	s3 := config.S3Config{Endpoint: "http://127.0.0.1:1", Bucket: "b", Region: "us-east-1", AccessKey: "a", SecretKey: "s"}

	for _, storage := range []string{"local", ""} {
		cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(), Storage: storage, Database: config.DatabaseConfig{URL: pgURL}}
		if _, err := New(ctx, cfg); err == nil || err.Error() != refusal {
			t.Errorf("storage %q: err = %v, want %q", storage, err, refusal)
		}
	}
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(), Storage: "s3", S3: s3, Database: config.DatabaseConfig{URL: pgURL}}
	if a, err := New(ctx, cfg); err == nil {
		a.Close()
		t.Error("storage s3: want the connection error")
	} else if err.Error() == refusal {
		t.Errorf("storage s3 refused: %v", err)
	}

	// SQLite keeps local media.
	cfg = config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(), Storage: "local", Database: config.DatabaseConfig{URL: "sqlite:"}}
	a, err := New(ctx, cfg)
	if err != nil {
		t.Fatalf("sqlite with local media: %v", err)
	}
	a.Close()

	// Under make test-pg a test that set no storage runs on Postgres with its temp media dir; one that asks for local
	// storage is refused as in production.
	if dbtest.Postgres() {
		cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(), Storage: "local"}
		if _, err := New(ctx, cfg); err == nil || err.Error() != refusal {
			t.Errorf("test mode, storage local: err = %v, want %q", err, refusal)
		}
		cfg.Storage = ""
		a, err := New(ctx, cfg)
		if err != nil {
			t.Fatalf("test mode, no storage: %v", err)
		}
		a.Close()
	}
}
