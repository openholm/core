package site

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
)

func TestAddLocale(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	for _, code := range []string{"uk", "de"} {
		if err := s.AddLocale(ctx, st.ID, code); err != nil {
			t.Fatalf("AddLocale(%q): %v", code, err)
		}
	}
	got, err := s.ByID(ctx, st.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []Locale{{Code: "en"}, {Code: "uk"}, {Code: "de"}} // in the order they were added
	if !reflect.DeepEqual(got.Locales, want) {
		t.Errorf("Locales = %+v, want %+v", got.Locales, want)
	}
	if err := s.AddLocale(ctx, st.ID, "uk"); !errors.Is(err, ErrLocaleExists) {
		t.Errorf("duplicate: err = %v, want ErrLocaleExists", err)
	}
	for _, bad := range []string{"", "u", "UK", "en-us", "ukrn", "u1"} {
		if err := s.AddLocale(ctx, st.ID, bad); !errors.Is(err, ErrInvalidLocale) {
			t.Errorf("AddLocale(%q) err = %v, want ErrInvalidLocale", bad, err)
		}
	}
	if err := s.AddLocale(ctx, 999, "fr"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown site: err = %v, want ErrNotFound", err)
	}
}

func TestSetLocaleHidden(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	if err := s.AddLocale(ctx, st.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLocaleHidden(ctx, st.ID, "uk", true); err != nil {
		t.Fatal(err)
	}
	got, _ := s.ByHost(ctx, "site.localhost")
	if want := []Locale{{Code: "en"}, {Code: "uk", Hidden: true}}; !reflect.DeepEqual(got.Locales, want) {
		t.Errorf("Locales = %+v, want %+v", got.Locales, want)
	}
	if err := s.SetLocaleHidden(ctx, st.ID, "uk", false); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ByHost(ctx, "site.localhost")
	if got.Locales[1].Hidden {
		t.Error("uk still hidden after show")
	}
	if err := s.SetLocaleHidden(ctx, st.ID, "en", true); err == nil || !strings.Contains(err.Error(), "default") {
		t.Errorf("hide default: err = %v, want a refusal naming the default language", err)
	}
	if err := s.SetLocaleHidden(ctx, st.ID, "fr", true); !errors.Is(err, ErrNoLocale) {
		t.Errorf("unknown language: err = %v, want ErrNoLocale", err)
	}
}

func TestHosts(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	st := seed(t, s)
	other, err := s.Create(ctx, CreateInput{Name: "o", Host: "o.localhost", DefaultLocale: "en", Theme: "default"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddHost(ctx, st.ID, "New.Localhost:80"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddHost(ctx, st.ID, "o.localhost"); !errors.Is(err, ErrHostTaken) {
		t.Errorf("taken host: err = %v, want ErrHostTaken", err)
	}
	if err := s.AddHost(ctx, 999, "x.localhost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown site: err = %v, want ErrNotFound", err)
	}
	got, _ := s.ByHost(ctx, "new.localhost")
	if got.ID != st.ID || got.Host != "new.localhost" || got.PrimaryHost != "site.localhost" {
		t.Errorf("ByHost(new) = %+v", got)
	}

	if err := s.SetPrimaryHost(ctx, st.ID, "new.localhost"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ByHost(ctx, "site.localhost")
	if got.PrimaryHost != "new.localhost" {
		t.Errorf("PrimaryHost = %q, want new.localhost", got.PrimaryHost)
	}
	byID, _ := s.ByID(ctx, st.ID)
	if byID.Host != "new.localhost" || byID.PrimaryHost != "new.localhost" {
		t.Errorf("ByID host = %q / %q, want the primary", byID.Host, byID.PrimaryHost)
	}
	if err := s.SetPrimaryHost(ctx, st.ID, "o.localhost"); err == nil {
		t.Error("another site's host became primary")
	}

	if err := s.RemoveHost(ctx, st.ID, "new.localhost"); err == nil || !strings.Contains(err.Error(), "primary") {
		t.Errorf("remove primary: err = %v, want a refusal", err)
	}
	if err := s.RemoveHost(ctx, st.ID, "o.localhost"); err == nil {
		t.Error("removed another site's host")
	}
	if err := s.RemoveHost(ctx, st.ID, "site.localhost"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ByHost(ctx, "site.localhost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("removed host still resolves: %v", err)
	}
	if err := s.RemoveHost(ctx, other.ID, "o.localhost"); err == nil || !strings.Contains(err.Error(), "last") {
		t.Errorf("remove last host: err = %v, want a refusal", err)
	}
}

func TestCreateRefusesBadLocale(t *testing.T) {
	s := newStore(t)
	_, err := s.Create(context.Background(), CreateInput{Name: "n", Host: "h.localhost", DefaultLocale: "en_US", Theme: "default"})
	if !errors.Is(err, ErrInvalidLocale) {
		t.Errorf("err = %v, want ErrInvalidLocale", err)
	}
}

// TestMigrationSeedsLocalesAndPrimary applies the core set up to 00004, adds sites the old way,
// then applies 00005.
func TestMigrationSeedsLocalesAndPrimary(t *testing.T) {
	dbtest.SQLiteOnly(t) // a data step of the SQLite migrations
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	old := fstest.MapFS{}
	names, _ := fs.Glob(coremig.FS, "sqlite/*.sql")
	for _, n := range names {
		if path.Base(n) < "00005" {
			data, _ := fs.ReadFile(coremig.FS, n)
			old[n] = &fstest.MapFile{Data: data}
		}
	}
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: old}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO core_sites (id, name, default_locale, theme, created_at) VALUES (1, 'a', 'en', 'd', 'x'), (2, 'b', 'uk', 'd', 'x')`,
		`INSERT INTO core_site_hosts (host, site_id) VALUES ('a.localhost', 1), ('b2.localhost', 2), ('b1.localhost', 2)`,
	} {
		if _, err := b.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	s := NewStore(b)
	a, _ := s.ByID(ctx, 1)
	bb, _ := s.ByID(ctx, 2)
	if a.PrimaryHost != "a.localhost" || !reflect.DeepEqual(a.Locales, []Locale{{Code: "en"}}) {
		t.Errorf("site a = %+v", a)
	}
	if bb.PrimaryHost != "b1.localhost" || !reflect.DeepEqual(bb.Locales, []Locale{{Code: "uk"}}) {
		t.Errorf("site b = %+v", bb)
	}
}
