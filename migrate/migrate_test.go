package migrate

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
)

// openDB opens the test database: SQLite, or a fresh Postgres schema under make test-pg.
func openDB(t *testing.T) *bun.DB {
	t.Helper()
	b, err := db.Open(context.Background(), db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

func sub(t *testing.T, dir string) fs.FS {
	t.Helper()
	return os.DirFS(filepath.Join("testdata", dir))
}

func tableExists(t *testing.T, d *bun.DB, name string) bool {
	t.Helper()
	tables, err := db.Tables(context.Background(), d, name)
	if err != nil {
		t.Fatal(err)
	}
	return slices.Contains(tables, name)
}

func TestUpAppliesEachOwnerWithOwnTable(t *testing.T) {
	ctx := context.Background()
	d := openDB(t)
	sets := []Set{{Owner: "a", FS: sub(t, "a")}, {Owner: "b", FS: sub(t, "b")}}
	if err := Up(ctx, d, sets); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a_t", "b_t", "openholm_migrations_a", "openholm_migrations_b"} {
		if !tableExists(t, d, name) {
			t.Errorf("table %s missing", name)
		}
	}
	v, err := Version(ctx, d, "a")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Errorf("Version(a) = %d, want 1", v)
	}
}

func TestUpIsIdempotent(t *testing.T) {
	ctx := context.Background()
	d := openDB(t)
	sets := []Set{{Owner: "a", FS: sub(t, "a")}, {Owner: "b", FS: sub(t, "b")}}
	for i := 0; i < 2; i++ {
		if err := Up(ctx, d, sets); err != nil {
			t.Fatalf("Up #%d: %v", i+1, err)
		}
	}
	for _, o := range []string{"a", "b"} {
		v, err := Version(ctx, d, o)
		if err != nil {
			t.Fatal(err)
		}
		if v != 1 {
			t.Errorf("Version(%s) = %d, want 1", o, v)
		}
	}
}

func TestUpFailureNamesOwner(t *testing.T) {
	d := openDB(t)
	sets := []Set{{Owner: "a", FS: sub(t, "a")}, {Owner: "bad", FS: sub(t, "bad")}}
	err := Up(context.Background(), d, sets)
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "migrate bad:") {
		t.Errorf("error %q does not name owner", err)
	}
	if !tableExists(t, d, "a_t") {
		t.Error("a_t should still exist")
	}
}

func TestUpRejectsBadOwner(t *testing.T) {
	d := openDB(t)
	sets := []Set{{Owner: "a", FS: sub(t, "a")}, {Owner: "Bad-Name", FS: sub(t, "b")}}
	err := Up(context.Background(), d, sets)
	if err == nil {
		t.Fatal("want error")
	}
	if tableExists(t, d, "a_t") || tableExists(t, d, "openholm_migrations_a") {
		t.Error("nothing should be applied")
	}
}

func TestStatusReportsCurrentAndLatest(t *testing.T) {
	ctx := context.Background()
	d := openDB(t)
	a, b := Set{Owner: "a", FS: sub(t, "a")}, Set{Owner: "b", FS: sub(t, "b")}
	if err := Up(ctx, d, []Set{a}); err != nil {
		t.Fatal(err)
	}
	got, err := Status(ctx, d, []Set{a, b})
	if err != nil {
		t.Fatal(err)
	}
	want := []OwnerStatus{{Owner: "a", Current: 1, Latest: 1}, {Owner: "b", Current: 0, Latest: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Status = %+v, want %+v", got, want)
	}
}

// A set without the directory of the database's dialect fails before any set is applied.
func TestUpNeedsDialectDir(t *testing.T) {
	d := openDB(t)
	dir := "postgres"
	if !dbtest.Postgres() {
		dir = "sqlite"
	}
	other := fstest.MapFS{}
	for _, name := range []string{"sqlite/00001_c.sql", "postgres/00001_c.sql"} {
		if !strings.HasPrefix(name, dir+"/") {
			other[name] = &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE c_t (id INTEGER PRIMARY KEY);\n")}
		}
	}
	err := Up(context.Background(), d, []Set{{Owner: "a", FS: sub(t, "a")}, {Owner: "c", FS: other}})
	if err == nil || !strings.Contains(err.Error(), "migrate c: no "+dir+" migrations") {
		t.Fatalf("Up = %v, want migrate c: no %s migrations", err, dir)
	}
	if tableExists(t, d, "a_t") {
		t.Error("nothing should be applied")
	}
}

func gooseFiles(names ...string) fstest.MapFS {
	m := fstest.MapFS{}
	for _, n := range names {
		m[n] = &fstest.MapFile{Data: []byte("-- +goose Up\nSELECT 1;\n")}
	}
	return m
}

// marked makes the named files of m contract files (ContractMark on their first line).
func marked(m fstest.MapFS, names ...string) fstest.MapFS {
	for _, n := range names {
		m[n] = &fstest.MapFile{Data: append([]byte(ContractMark+"\n"), m[n].Data...)}
	}
	return m
}

func TestCheckParity(t *testing.T) {
	for _, tc := range []struct {
		name string
		fsys fs.FS
		want []string // substrings of the error; none = no error
	}{
		{"baseline stands for lower versions",
			gooseFiles("sqlite/00001_a.sql", "sqlite/00002_b.sql", "sqlite/00003_c.sql", "postgres/00003_baseline.sql"), nil},
		{"both files after the baseline",
			gooseFiles("sqlite/00001_a.sql", "sqlite/00002_b.sql", "postgres/00002_baseline.sql", "sqlite/00003_c.sql",
				"postgres/00003_c.sql"), nil},
		{"sqlite file without postgres twin",
			gooseFiles("sqlite/00001_a.sql", "sqlite/00002_b.sql", "postgres/00001_baseline.sql"),
			[]string{"sqlite/00002_b.sql", "00002"}},
		{"postgres file without sqlite twin",
			gooseFiles("sqlite/00001_a.sql", "postgres/00001_baseline.sql", "postgres/00002_b.sql"),
			[]string{"postgres/00002_b.sql", "00002"}},
		{"no postgres dir", gooseFiles("sqlite/00001_a.sql"), []string{"no postgres migrations"}},
		{"contract in both dirs", marked(gooseFiles("sqlite/00001_a.sql", "postgres/00001_baseline.sql", "sqlite/00002_b.sql",
			"postgres/00002_b.sql"), "sqlite/00002_b.sql", "postgres/00002_b.sql"), nil},
		{"contract mark in sqlite only", marked(gooseFiles("sqlite/00001_a.sql", "postgres/00001_baseline.sql",
			"sqlite/00002_b.sql", "postgres/00002_b.sql"), "sqlite/00002_b.sql"),
			[]string{"sqlite/00002_b.sql", "-- openholm:contract", "postgres/00002_b.sql"}},
		{"contract mark in postgres only", marked(gooseFiles("sqlite/00001_a.sql", "postgres/00001_baseline.sql",
			"sqlite/00002_b.sql", "postgres/00002_b.sql"), "postgres/00002_b.sql"),
			[]string{"postgres/00002_b.sql", "-- openholm:contract", "sqlite/00002_b.sql"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckParity(tc.fsys)
			if len(tc.want) == 0 {
				if err != nil {
					t.Fatalf("CheckParity = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("CheckParity = nil, want an error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("CheckParity = %q, want it to name %q", err, w)
				}
			}
		})
	}
}
