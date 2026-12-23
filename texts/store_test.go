package texts

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
	"openholm.com/core/site"
)

var t0 = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

// newStore returns a Store over a migrated temp DB with two sites.
func newStore(t *testing.T) (*Store, *bun.DB, int64, int64) {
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
	sites := site.NewStore(b)
	one, err := sites.Create(ctx, site.CreateInput{Name: "one", Host: "one.localhost", DefaultLocale: "en", Theme: "t"})
	if err != nil {
		t.Fatal(err)
	}
	two, err := sites.Create(ctx, site.CreateInput{Name: "two", Host: "two.localhost", DefaultLocale: "en", Theme: "t"})
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(b, func() time.Time { return t0 }), b, one.ID, two.ID
}

func list(t *testing.T, s *Store, siteID int64) map[string]string {
	t.Helper()
	rows, err := s.List(context.Background(), siteID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		out[r.Locale+"/"+r.Key] = string(r.Value)
		if !r.UpdatedAt.Equal(t0) {
			t.Errorf("%s/%s updated at %v", r.Locale, r.Key, r.UpdatedAt)
		}
	}
	return out
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func TestPutAndList(t *testing.T) {
	s, _, one, two := newStore(t)
	ctx := context.Background()
	if err := s.Put(ctx, one, []Change{{"en", "a", raw(`"A"`)}, {"uk", "a", raw(`{"one":"x","other":"y"}`)}, {"en", "b", raw(`"B"`)}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, two, []Change{{"en", "a", raw(`"Two"`)}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, one, []Change{{"en", "a", raw(`"A2"`)}, {"en", "b", raw(`""`)}, {"uk", "zz", nil}}, 0); err != nil {
		t.Fatal(err)
	}
	got := list(t, s, one)
	want := map[string]string{"en/a": `"A2"`, "uk/a": `{"one":"x","other":"y"}`}
	if len(got) != len(want) || got["en/a"] != want["en/a"] || got["uk/a"] != want["uk/a"] {
		t.Errorf("site one = %v, want %v", got, want)
	}
	if got := list(t, s, two); len(got) != 1 || got["en/a"] != `"Two"` {
		t.Errorf("site two = %v", got)
	}
	rows, _ := s.List(ctx, one)
	if rows[0].Locale != "en" || rows[1].Locale != "uk" {
		t.Errorf("order = %v", rows)
	}
}

// Two saves of different keys both stay: a save changes only what it names.
func TestPutOnlyGiven(t *testing.T) {
	s, _, one, _ := newStore(t)
	ctx := context.Background()
	if err := s.Put(ctx, one, []Change{{"en", "a", raw(`"A"`)}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, one, []Change{{"en", "b", raw(`"B"`)}}, 0); err != nil {
		t.Fatal(err)
	}
	if got := list(t, s, one); len(got) != 2 {
		t.Errorf("rows = %v, want both", got)
	}
}

func TestSiteDeleteCascades(t *testing.T) {
	s, b, one, _ := newStore(t)
	ctx := context.Background()
	if err := s.Put(ctx, one, []Change{{"en", "a", raw(`"A"`)}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ExecContext(ctx, "DELETE FROM core_sites WHERE id = ?", one); err != nil {
		t.Fatal(err)
	}
	if got := list(t, s, one); len(got) != 0 {
		t.Errorf("rows after site delete = %v", got)
	}
}

func TestEmpty(t *testing.T) {
	for _, v := range []string{``, ` `, `""`, `{}`, `null`, ` { } `} {
		if !Empty(raw(v)) {
			t.Errorf("Empty(%q) = false", v)
		}
	}
	for _, v := range []string{`"a"`, `{"other":""}`, `" "`} {
		if Empty(raw(v)) {
			t.Errorf("Empty(%q) = true", v)
		}
	}
}
