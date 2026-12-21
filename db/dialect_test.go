package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/uptrace/bun"
)

func TestDialectOfSQLite(t *testing.T) {
	d := newTestDB(t)
	if got := DialectOf(d); got != SQLite {
		t.Fatalf("DialectOf = %v, want SQLite", got)
	}
}

func TestStringAgg(t *testing.T) {
	if got := StringAgg(SQLite, "name", ",", ""); got != "group_concat(name, ',')" {
		t.Errorf("sqlite = %q", got)
	}
	if got := StringAgg(Postgres, "name", ",", ""); got != "string_agg(name, ',')" {
		t.Errorf("postgres = %q", got)
	}
	// SQLite takes the order of an ordered subquery; Postgres needs it in the aggregate.
	if got := StringAgg(SQLite, "name", ",", "id"); got != "group_concat(name, ',')" {
		t.Errorf("sqlite ordered = %q", got)
	}
	if got := StringAgg(Postgres, "name", ",", "id"); got != "string_agg(name, ',' ORDER BY id)" {
		t.Errorf("postgres ordered = %q", got)
	}

	ctx := context.Background()
	d := newTestDB(t)
	if _, err := d.ExecContext(ctx, `CREATE TABLE agg (v TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO agg (v) VALUES ('a'), ('b')`); err != nil {
		t.Fatal(err)
	}
	var got string
	q := `SELECT ` + StringAgg(DialectOf(d), "v", ",", "v") + ` FROM (SELECT v FROM agg ORDER BY v) s`
	if err := d.QueryRowContext(ctx, q).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "a,b" {
		t.Errorf("aggregated = %q, want a,b", got)
	}
}

func TestJSONFragments(t *testing.T) {
	if got := JSONArrayElements(SQLite, "data"); got != "json_each(data)" {
		t.Errorf("sqlite array = %q", got)
	}
	if got := JSONArrayElements(Postgres, "data"); got != "jsonb_array_elements((data)::jsonb)" {
		t.Errorf("postgres array = %q", got)
	}
	if got := JSONField(SQLite, "data", "name"); got != "json_extract(data,'$.name')" {
		t.Errorf("sqlite field = %q", got)
	}
	if got := JSONField(Postgres, "data", "name"); got != "(data::jsonb ->> 'name')" {
		t.Errorf("postgres field = %q", got)
	}
	if got := JSONPath(SQLite, "data", "a", "b"); got != "json_extract(data,'$.a.b')" {
		t.Errorf("sqlite path = %q", got)
	}
	if got := JSONPath(Postgres, "data", "a", "b"); got != "((data)::jsonb #>> '{a,b}')" {
		t.Errorf("postgres path = %q", got)
	}
	for _, keys := range [][]string{nil, {""}, {"a.b"}, {"a'b"}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("JSONPath(%q) did not panic", keys)
				}
			}()
			JSONPath(SQLite, "data", keys...)
		}()
	}

	ctx := context.Background()
	d := newTestDB(t)
	if _, err := d.ExecContext(ctx, `CREATE TABLE js (data TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO js (data) VALUES ('{"name":"x"}')`); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := d.QueryRowContext(ctx, `SELECT `+JSONField(SQLite, "data", "name")+` FROM js`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "x" {
		t.Errorf("json field = %q, want x", got)
	}
	// A step that is not an object gives NULL, not an error.
	var nested sql.NullString
	if err := d.QueryRowContext(ctx, `SELECT `+JSONPath(SQLite, "'{\"data\":\"text\"}'", "data", "form")).Scan(&nested); err != nil || nested.Valid {
		t.Errorf("path through a string = %v, %v, want NULL", nested, err)
	}
	if err := d.QueryRowContext(ctx, `SELECT value FROM js, `+JSONArrayElements(SQLite, "'[\"k\"]'")).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "k" {
		t.Errorf("json array element = %q, want k", got)
	}
}

// newTestDB opens a fresh SQLite database in a temp dir, also when tests run on Postgres.
func newTestDB(t *testing.T) *bun.DB {
	t.Helper()
	d, err := Open(context.Background(), Options{URL: "sqlite:", Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}
