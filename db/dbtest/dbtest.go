// Package dbtest helps tests that run on SQLite (make test) and on Postgres (make test-pg).
package dbtest

import (
	"os"
	"testing"
)

// Postgres reports whether tests run on Postgres: db.Open with an empty URL then gives each test database path a
// schema of its own on the server named by OPENHOLM_TEST_POSTGRES_URL (make test-pg sets it).
func Postgres() bool { return os.Getenv("OPENHOLM_TEST_POSTGRES_URL") != "" }

// SQLiteOnly skips t when tests run on Postgres. For tests of what exists on SQLite only (backups, the premigrate
// copy, SQLite-specific migrations).
func SQLiteOnly(t testing.TB) {
	t.Helper()
	if Postgres() {
		t.Skip("SQLite only")
	}
}
