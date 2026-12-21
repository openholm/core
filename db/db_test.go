package db

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sqliteOnly skips t when Open with an empty URL gives a Postgres test schema (make test-pg).
func sqliteOnly(t *testing.T) {
	t.Helper()
	if testPostgresURL() != "" {
		t.Skip("SQLite only")
	}
}

func TestOpenSetsPragmas(t *testing.T) {
	sqliteOnly(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "a", "b", "openholm.db")
	d, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var mode string
	if err := d.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	var fk int
	if err := d.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}
}

func TestOpenCreatesDir(t *testing.T) {
	sqliteOnly(t)
	base := t.TempDir()
	d, err := Open(context.Background(), Options{Path: filepath.Join(base, "a", "b", "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if fi, err := os.Stat(filepath.Join(base, "a", "b")); err != nil || !fi.IsDir() {
		t.Fatalf("parent dir not created: %v", err)
	}
}

func TestOpenURLModes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "openholm.db")

	// sqlite: is SQLite at Path, also when tests run on Postgres.
	d, err := Open(ctx, Options{URL: "sqlite:", Path: path})
	if err != nil {
		t.Fatalf("sqlite: URL: %v", err)
	}
	if DialectOf(d) != SQLite {
		t.Error("sqlite: URL did not open SQLite")
	}
	d.Close()

	_, err = Open(ctx, Options{URL: "mysql://u:secret@db/openholm", Path: path})
	if err == nil {
		t.Fatal("unknown scheme: want error")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error %q shows the password", err)
	}
}

func TestOpenSQLite(t *testing.T) {
	d, err := OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "openholm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if DialectOf(d) != SQLite {
		t.Error("OpenSQLite did not return a SQLite handle")
	}
}
