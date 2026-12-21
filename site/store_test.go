package site

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/internal/actor"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
)

// queryCounter is a bun hook counting the queries that run through the DB.
type queryCounter struct{ n int }

func (*queryCounter) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context { return ctx }
func (c *queryCounter) AfterQuery(context.Context, *bun.QueryEvent)                      { c.n++ }

func newStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	return NewStore(b)
}

func seed(t *testing.T, s *Store) Site {
	t.Helper()
	got, err := s.Create(context.Background(), CreateInput{
		Name: "site.test", Host: "site.localhost", DefaultLocale: "en", Theme: "default",
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCreateAndByHost(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	created := seed(t, s)
	if created.ID == 0 {
		t.Error("Create returned zero ID")
	}
	got, err := s.ByHost(ctx, "site.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, created) {
		t.Errorf("ByHost = %+v, want %+v", got, created)
	}
	if got.PrimaryHost != "site.localhost" || !reflect.DeepEqual(got.Locales, []Locale{{Code: "en"}}) {
		t.Errorf("new site: primary %q, locales %+v", got.PrimaryHost, got.Locales)
	}
	if got.Name != "site.test" || got.DefaultLocale != "en" || got.Theme != "default" {
		t.Errorf("unexpected site %+v", got)
	}
	if _, err := s.ByHost(ctx, "other.localhost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown host err = %v, want ErrNotFound", err)
	}
}

func TestByHostNormalises(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	want := seed(t, s)
	for _, h := range []string{"Site.Localhost:8080", "site.localhost."} {
		got, err := s.ByHost(ctx, h)
		if err != nil {
			t.Errorf("ByHost(%q): %v", h, err)
			continue
		}
		if got.ID != want.ID {
			t.Errorf("ByHost(%q) id = %d, want %d", h, got.ID, want.ID)
		}
	}
}

func TestCreateHostTaken(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	seed(t, s)
	// Same host in a different shape must collide too.
	_, err := s.Create(ctx, CreateInput{Name: "x", Host: "SITE.localhost:80", DefaultLocale: "en", Theme: "default"})
	if !errors.Is(err, ErrHostTaken) {
		t.Fatalf("err = %v, want ErrHostTaken", err)
	}
	// The failed create must not leave an orphan site behind.
	var n int
	if err := s.db.NewSelect().Table("core_sites").ColumnExpr("count(*)").Scan(ctx, &n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("core_sites rows = %d, want 1", n)
	}
}

func TestCreateValidates(t *testing.T) {
	s := newStore(t)
	full := CreateInput{Name: "n", Host: "h.localhost", DefaultLocale: "en", Theme: "default"}
	cases := map[string]func(*CreateInput){
		"Name":          func(in *CreateInput) { in.Name = "" },
		"Host":          func(in *CreateInput) { in.Host = "" },
		"DefaultLocale": func(in *CreateInput) { in.DefaultLocale = "" },
		"Theme":         func(in *CreateInput) { in.Theme = "" },
	}
	for field, mutate := range cases {
		in := full
		mutate(&in)
		_, err := s.Create(context.Background(), in)
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("empty %s: err = %v, want error naming the field", field, err)
		}
	}
}

func TestMiddlewareUnknownHost(t *testing.T) {
	s := newStore(t)
	seed(t, s)

	var seen Site
	var ok bool
	h := Middleware(s, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, ok = FromContext(r.Context())
	}))

	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "nope.localhost"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if rec.Body.String() != "unknown site\n" {
		t.Errorf("body = %q", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("content-type = %q", ct)
	}
	if ok {
		t.Error("next handler ran for unknown host")
	}

	req = httptest.NewRequest("GET", "/", nil)
	req.Host = "site.localhost:8080"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !ok || seen.Name != "site.test" {
		t.Errorf("FromContext = %+v, %v", seen, ok)
	}
}

func TestMiddlewareStoreErrorIs500(t *testing.T) {
	s := newStore(t)
	seed(t, s)
	s.db.Close() // force a non-NotFound error

	// Capture slog output so the test log stays clean; restore the default after.
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	called := false
	h := Middleware(s, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "site.localhost"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if called {
		t.Error("next handler ran on store error")
	}
	if body := rec.Body.String(); strings.Contains(strings.ToLower(body), "closed") || strings.Contains(body, "sql") {
		t.Errorf("body leaks error text: %q", body)
	}
	if !strings.Contains(logs.String(), "site: resolve host") || !strings.Contains(logs.String(), "err=") {
		t.Errorf("error not logged: %q", logs.String())
	}
}

func TestByIDAndList(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	a := seed(t, s)
	b, err := s.Create(ctx, CreateInput{Name: "second", Host: "Second.localhost", DefaultLocale: "en", Theme: "default"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Host != "site.localhost" || b.Host != "second.localhost" {
		t.Errorf("Create hosts = %q, %q", a.Host, b.Host)
	}
	got, err := s.ByID(ctx, b.ID)
	if err != nil || !reflect.DeepEqual(got, b) {
		t.Fatalf("ByID = %+v, %v; want %+v", got, err, b)
	}
	if _, err := s.ByID(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id err = %v, want ErrNotFound", err)
	}
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || !reflect.DeepEqual(all[0], a) || !reflect.DeepEqual(all[1], b) {
		t.Errorf("List = %+v, want [%+v %+v]", all, a, b)
	}
	byHost, err := s.ByHost(ctx, "SECOND.localhost:80")
	if err != nil || !reflect.DeepEqual(byHost, b) {
		t.Errorf("ByHost = %+v, %v; want %+v", byHost, err, b)
	}
}

func TestAllHosts(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	seed(t, s)
	if _, err := s.Create(ctx, CreateInput{Name: "b", Host: "b.example", DefaultLocale: "en", Theme: "default"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.AllHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "b.example,site.localhost" {
		t.Errorf("AllHosts = %v", got)
	}
}

func TestByHostCachedUntilWrite(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	created := seed(t, s)
	qc := &queryCounter{}
	s.db.AddQueryHook(qc)

	first, err := s.ByHost(ctx, "site.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if qc.n == 0 {
		t.Fatal("the first ByHost ran no query")
	}
	qc.n = 0
	second, err := s.ByHost(ctx, "SITE.localhost:8080")
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("second ByHost = %+v, %v; want %+v", second, err, first)
	}
	if hosts, err := s.Hosts(ctx, created.ID); err != nil || !reflect.DeepEqual(hosts, []string{"site.localhost"}) {
		t.Fatalf("Hosts = %v, %v", hosts, err)
	}
	qc.n = 0
	if _, err := s.ByHost(ctx, "site.localhost"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Hosts(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if qc.n != 0 {
		t.Errorf("cached ByHost and Hosts ran %d queries, want 0", qc.n)
	}
	// A caller changing a returned value does not reach the cache.
	second.Locales[0].Code = "xx"
	if again, _ := s.ByHost(ctx, "site.localhost"); again.Locales[0].Code != "en" {
		t.Errorf("cache shares its slice with a caller: %+v", again.Locales)
	}
	// An unknown host is never cached, so random hosts cannot grow the map.
	if _, err := s.ByHost(ctx, "nope.localhost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown host err = %v", err)
	}

	// Every write clears the cache: the next read sees it.
	if err := s.AddHost(ctx, created.ID, "www.site.localhost"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ByHost(ctx, "www.site.localhost"); err != nil || got.ID != created.ID {
		t.Errorf("after AddHost ByHost = %+v, %v", got, err)
	}
	if hosts, _ := s.Hosts(ctx, created.ID); !reflect.DeepEqual(hosts, []string{"site.localhost", "www.site.localhost"}) {
		t.Errorf("after AddHost Hosts = %v", hosts)
	}
	if err := s.SetPrimaryHost(ctx, created.ID, "www.site.localhost"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ByHost(ctx, "site.localhost"); got.PrimaryHost != "www.site.localhost" {
		t.Errorf("after SetPrimaryHost PrimaryHost = %q", got.PrimaryHost)
	}
	if err := s.AddLocale(ctx, created.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ByHost(ctx, "site.localhost"); len(got.Locales) != 2 {
		t.Errorf("after AddLocale Locales = %+v", got.Locales)
	}
	if err := s.SetLocaleHidden(ctx, created.ID, "uk", true); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ByHost(ctx, "site.localhost"); !got.Locales[1].Hidden {
		t.Errorf("after SetLocaleHidden Locales = %+v", got.Locales)
	}
	if err := s.RemoveHost(ctx, created.ID, "site.localhost"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ByHost(ctx, "site.localhost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after RemoveHost err = %v, want ErrNotFound", err)
	}
	if hosts, _ := s.Hosts(ctx, created.ID); !reflect.DeepEqual(hosts, []string{"www.site.localhost"}) {
		t.Errorf("after RemoveHost Hosts = %v", hosts)
	}
	// Create and Invalidate (a write outside the store) clear it too.
	other, err := s.Create(ctx, CreateInput{Name: "o", Host: "o.localhost", DefaultLocale: "en", Theme: "default"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ByHost(ctx, "o.localhost"); got.ID != other.ID {
		t.Errorf("after Create ByHost = %+v", got)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE core_sites SET name = 'renamed' WHERE id = ?", other.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ByHost(ctx, "o.localhost"); got.Name != "o" {
		t.Fatalf("a write outside the store is seen before Invalidate: %q", got.Name)
	}
	s.Invalidate()
	if got, _ := s.ByHost(ctx, "o.localhost"); got.Name != "renamed" {
		t.Errorf("after Invalidate Name = %q, want renamed", got.Name)
	}
}

func TestSetTheme(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	if _, err := s.ByHost(ctx, "site.localhost"); err != nil { // cached now
		t.Fatal(err)
	}
	if err := s.SetTheme(ctx, st.ID, "other"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ByHost(ctx, "site.localhost"); err != nil || got.Theme != "other" {
		t.Fatalf("after SetTheme: %+v, %v; want theme other (cache cleared)", got, err)
	}
	if err := s.SetTheme(ctx, 999, "other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown site: err = %v, want ErrNotFound", err)
	}
	if err := s.SetTheme(ctx, st.ID, ""); err == nil {
		t.Error("empty theme accepted")
	}
}

func TestCreateURLModeDefaultsUnprefixed(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	if st.URLMode != URLUnprefixed {
		t.Errorf("Create returned URLMode %q, want %q", st.URLMode, URLUnprefixed)
	}
	got, err := s.ByID(ctx, st.ID)
	if err != nil || got.URLMode != URLUnprefixed {
		t.Fatalf("ByID = %+v, %v; want URLMode %q", got, err, URLUnprefixed)
	}
}

func TestCreatePrefixedSite(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st, err := s.Create(ctx, CreateInput{Name: "p", Host: "p.localhost", DefaultLocale: "en", Theme: "default", URLMode: URLPrefixed})
	if err != nil {
		t.Fatal(err)
	}
	if st.URLMode != URLPrefixed {
		t.Errorf("Create returned URLMode %q, want %q", st.URLMode, URLPrefixed)
	}
	if got, err := s.ByID(ctx, st.ID); err != nil || got.URLMode != URLPrefixed {
		t.Errorf("ByID = %+v, %v; want prefixed", got, err)
	}
	if got, err := s.ByHost(ctx, "p.localhost"); err != nil || got.URLMode != URLPrefixed {
		t.Errorf("ByHost = %+v, %v; want prefixed", got, err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0].URLMode != URLPrefixed {
		t.Errorf("List = %+v, %v; want one prefixed site", list, err)
	}
}

func TestCreateInvalidURLMode(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	_, err := s.Create(ctx, CreateInput{Name: "p", Host: "p.localhost", DefaultLocale: "en", Theme: "default", URLMode: "all"})
	if !errors.Is(err, ErrInvalidURLMode) {
		t.Fatalf("err = %v, want ErrInvalidURLMode", err)
	}
	if list, _ := s.List(ctx); len(list) != 0 {
		t.Errorf("a site was created: %+v", list)
	}
}

func TestSetURLMode(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	if _, err := s.ByHost(ctx, "site.localhost"); err != nil { // cached now
		t.Fatal(err)
	}
	for _, mode := range []URLMode{URLPrefixed, URLUnprefixed} {
		if err := s.SetURLMode(ctx, st.ID, mode); err != nil {
			t.Fatal(err)
		}
		if got, err := s.ByHost(ctx, "site.localhost"); err != nil || got.URLMode != mode {
			t.Fatalf("after SetURLMode(%q): %+v, %v; want the new mode (cache cleared)", mode, got, err)
		}
	}
	if err := s.SetURLMode(ctx, 999, URLPrefixed); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown site: err = %v, want ErrNotFound", err)
	}
	if err := s.SetURLMode(ctx, st.ID, "x"); !errors.Is(err, ErrInvalidURLMode) {
		t.Errorf("invalid mode: err = %v, want ErrInvalidURLMode", err)
	}
}

func TestSiteModules(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	on := func(mod string) bool {
		t.Helper()
		v, err := s.ModuleOn(ctx, st.ID, mod)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if !on("seo") {
		t.Fatal("no row: seo off, want on")
	}
	if err := s.SetModule(ctx, st.ID, "seo", false, 0); err != nil {
		t.Fatal(err)
	}
	if on("seo") || !on("pages") {
		t.Fatal("after SetModule off: want seo off (cache cleared), pages still on")
	}
	if err := s.SetModule(ctx, st.ID, "seo", true, 0); err != nil {
		t.Fatal(err)
	}
	if !on("seo") {
		t.Fatal("after SetModule on: seo off")
	}
	if err := s.SetModule(ctx, 999, "seo", false, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown site: err = %v, want ErrNotFound", err)
	}
	if err := s.SetModule(ctx, st.ID, "", false, 0); err == nil {
		t.Error("empty module name accepted")
	}
}

func TestModuleOnCachedUntilWrite(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	if err := s.SetModule(ctx, st.ID, "seo", false, 0); err != nil {
		t.Fatal(err)
	}
	if on, err := s.ModuleOn(ctx, st.ID, "seo"); err != nil || on {
		t.Fatalf("seo = %v, %v; want off", on, err)
	}
	// A write behind the store's back stays unseen until Invalidate, like the hosts.
	if _, err := s.db.ExecContext(ctx, "UPDATE core_site_modules SET enabled = TRUE"); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.ModuleOn(ctx, st.ID, "seo"); on {
		t.Fatal("cached value not used")
	}
	s.Invalidate()
	if on, _ := s.ModuleOn(ctx, st.ID, "seo"); !on {
		t.Fatal("after Invalidate: seo still off")
	}
}

// SetModule records the access token of the actor in ctx next to the user, and clears it on a later session write.
func TestSetModuleRecordsToken(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	tokenOf := func() sql.NullInt64 {
		t.Helper()
		var tok sql.NullInt64
		if err := s.db.QueryRow(`SELECT updated_by_token FROM core_site_modules WHERE site_id = ? AND module = 'seo'`, st.ID).Scan(&tok); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	if err := s.SetModule(actor.With(ctx, actor.Actor{UserID: 1, TokenID: 7}), st.ID, "seo", false, 1); err != nil {
		t.Fatal(err)
	}
	if tok := tokenOf(); !tok.Valid || tok.Int64 != 7 {
		t.Errorf("after a token write: updated_by_token = %v, want 7", tok)
	}
	if err := s.SetModule(actor.With(ctx, actor.Actor{UserID: 1}), st.ID, "seo", true, 1); err != nil {
		t.Fatal(err)
	}
	if tok := tokenOf(); tok.Valid {
		t.Errorf("after a session write: updated_by_token = %v, want NULL", tok)
	}
}
