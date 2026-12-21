package dbtest

import (
	"context"
	"testing"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
)

// Trigger creates, or replaces, the row trigger name that fires on when ("BEFORE UPDATE ON core_media", "AFTER INSERT
// ON t"). The body is per dialect: liteBody holds the SQLite statements, pgBody the PL/pgSQL ones; a failure is
// SELECT RAISE(ABORT, 'msg') on SQLite and RAISE EXCEPTION 'msg' on Postgres. Tests use it to make a statement fail or
// to change rows behind the code under test.
func Trigger(t testing.TB, b bun.IDB, name, when, liteBody, pgBody string) {
	t.Helper()
	ctx := context.Background()
	stmts := []string{
		"DROP TRIGGER IF EXISTS " + name,
		"CREATE TRIGGER " + name + " " + when + " BEGIN " + liteBody + "; END",
	}
	if db.DialectOf(b) == db.Postgres {
		stmts = []string{
			"CREATE OR REPLACE FUNCTION " + name + "_fn() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN " + pgBody +
				"; IF TG_OP = 'DELETE' THEN RETURN OLD; END IF; RETURN NEW; END $$",
			"CREATE OR REPLACE TRIGGER " + name + " " + when + " FOR EACH ROW EXECUTE FUNCTION " + name + "_fn()",
		}
	}
	for _, q := range stmts {
		if _, err := b.ExecContext(ctx, q); err != nil {
			t.Fatalf("trigger %s: %v", name, err)
		}
	}
}
