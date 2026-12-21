package db

import (
	"context"
	"testing"
)

func TestTablesAndColumns(t *testing.T) {
	ctx := context.Background()
	d := newTestDB(t)
	for _, q := range []string{
		`CREATE TABLE openholm_b (id INTEGER PRIMARY KEY, name TEXT, alpha TEXT)`,
		`CREATE TABLE openholm_a (id INTEGER PRIMARY KEY AUTOINCREMENT)`,
		`CREATE TABLE openholmx (id INTEGER)`,
		`CREATE TABLE other (id INTEGER)`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	got, err := Tables(ctx, d, "openholm_")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"openholm_a", "openholm_b"}; !equalStrings(got, want) {
		t.Errorf("Tables(openholm_) = %v, want %v (underscore is literal, sorted)", got, want)
	}

	all, err := Tables(ctx, d, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"openholm_a", "openholm_b", "openholmx", "other"}; !equalStrings(all, want) {
		t.Errorf("Tables() = %v, want %v (no sqlite_ internals)", all, want)
	}

	cols, err := Columns(ctx, d, "openholm_b")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"alpha", "id", "name"}; !equalStrings(cols, want) {
		t.Errorf("Columns = %v, want %v", cols, want)
	}

	none, err := Columns(ctx, d, "missing")
	if err != nil || len(none) != 0 {
		t.Errorf("Columns(missing) = %v, %v; want empty", none, err)
	}
}

func TestSavepointKeepsTxUsable(t *testing.T) {
	ctx := context.Background()
	d := newTestDB(t)
	if _, err := d.ExecContext(ctx, `CREATE TABLE sp (k TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('a')`); err != nil {
		t.Fatal(err)
	}
	err = Savepoint(ctx, tx, "dup", func() error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('b')`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('a')`)
		return err
	})
	if !IsUnique(err, "k") {
		t.Fatalf("Savepoint err = %v, want the unique violation", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('c')`); err != nil {
		t.Fatalf("tx unusable after savepoint rollback: %v", err)
	}
	// A successful savepoint keeps its work and can reuse the name.
	if err := Savepoint(ctx, tx, "dup", func() error {
		_, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('d')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var keys string
	if err := d.QueryRowContext(ctx, `SELECT group_concat(k, ',') FROM (SELECT k FROM sp ORDER BY k)`).Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if keys != "a,c,d" {
		t.Errorf("rows = %q, want a,c,d (b rolled back)", keys)
	}
}

func TestSavepointRejectsUnsafeName(t *testing.T) {
	ctx := context.Background()
	d := newTestDB(t)
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, name := range []string{"", "a b", "a;DROP TABLE x", "a-b", "名", "1a"} {
		called := false
		err := Savepoint(ctx, tx, name, func() error { called = true; return nil })
		if err == nil || called {
			t.Errorf("Savepoint(%q): err = %v, called = %v; want error and no call", name, err, called)
		}
	}
}

func TestDeferForeignKeys(t *testing.T) {
	ctx := context.Background()
	d := newTestDB(t)
	for _, q := range []string{
		`CREATE TABLE parent (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id))`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := DeferForeignKeys(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO child (id, parent_id) VALUES (1, 7)`); err != nil {
		t.Fatalf("child before parent: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO parent (id) VALUES (7)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit with deferred FK: %v", err)
	}

	// Without the defer the same order fails at once.
	if _, err := d.ExecContext(ctx, `INSERT INTO child (id, parent_id) VALUES (2, 8)`); !IsForeignKey(err) {
		t.Errorf("immediate FK check: err = %v, want foreign key violation", err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
