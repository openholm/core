package coremig_test

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
)

func TestCoreMigrationParity(t *testing.T) {
	if err := migrate.CheckParity(coremig.FS); err != nil {
		t.Fatal(err)
	}
	// A new SQLite migration without its Postgres twin is caught.
	grown := fstest.MapFS{"sqlite/00022_next.sql": {Data: []byte("-- +goose Up\nSELECT 1;\n")}}
	err := fs.WalkDir(coremig.FS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(coremig.FS, name)
		grown[name] = &fstest.MapFile{Data: data}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.CheckParity(grown); err == nil || !strings.Contains(err.Error(), "00022") {
		t.Errorf("CheckParity with sqlite 00022 only = %v, want an error naming 00022", err)
	}
}

// The Postgres baseline creates the schema the SQLite migrations reach (dbtest.CompareSchemas).
func TestPostgresBaselineMatchesSQLite(t *testing.T) {
	if !dbtest.Postgres() {
		t.Skip("Postgres only (make test-pg)")
	}
	ctx := context.Background()
	open := func(o db.Options) *bun.DB {
		b, err := db.Open(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Close() })
		if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
			t.Fatalf("migrate %s: %v", db.DialectOf(b), err)
		}
		return b
	}
	lite := open(db.Options{URL: "sqlite:", Path: filepath.Join(t.TempDir(), "openholm.db")})
	pg := open(db.Options{}) // test mode: a fresh schema

	dbtest.CompareSchemas(t, lite, pg)
}
