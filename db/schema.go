package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/uptrace/bun"
)

// Tables lists the table names that start with prefix, sorted. prefix is literal text (no wildcards); empty lists all.
// On Postgres it lists the base tables of the current schema.
func Tables(ctx context.Context, db bun.IDB, prefix string) ([]string, error) {
	like := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix) + "%"
	var names []string
	if DialectOf(db) == Postgres {
		err := db.NewRaw(
			`SELECT table_name::text FROM information_schema.tables WHERE table_schema = current_schema() `+
				`AND table_type = 'BASE TABLE' AND table_name LIKE ? ESCAPE '\' ORDER BY table_name::text COLLATE "C"`, like,
		).Scan(ctx, &names)
		return names, err
	}
	err := db.NewRaw(
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' `+
			`AND name LIKE ? ESCAPE '\' ORDER BY name`, like,
	).Scan(ctx, &names)
	return names, err
}

// Columns lists the column names of table (in the current schema on Postgres), sorted. A missing table gives an
// empty list.
func Columns(ctx context.Context, db bun.IDB, table string) ([]string, error) {
	var names []string
	if DialectOf(db) == Postgres {
		err := db.NewRaw(
			`SELECT column_name::text FROM information_schema.columns WHERE table_schema = current_schema() `+
				`AND table_name = ? ORDER BY column_name::text COLLATE "C"`, table,
		).Scan(ctx, &names)
		return names, err
	}
	err := db.NewRaw(`SELECT name FROM pragma_table_info(?) ORDER BY name`, table).Scan(ctx, &names)
	return names, err
}

// SyncIdentity moves the id sequence of table past its largest id, for rows written with explicit ids: Postgres hands
// out ids from the sequence, which knows nothing of them, so a later insert would collide. The sequence only moves
// forward, and only when it is behind; otherwise the call costs one id (a gap). SQLite needs nothing (a new rowid
// follows the largest one). table is a plain identifier chosen by the caller, never user input; its id column must
// own a sequence (an identity column), else it is an error.
func SyncIdentity(ctx context.Context, db bun.IDB, table string) error {
	return SyncIdentityPast(ctx, db, table, 0)
}

// SyncIdentityPast is SyncIdentity that also moves the sequence past floor: ids up to floor were handed out once and
// must not be handed out again, though their rows are gone (db copy passes SQLite's AUTOINCREMENT high-water mark,
// sqlite_sequence). A floor of 0 or less is none.
func SyncIdentityPast(ctx context.Context, db bun.IDB, table string, floor int64) error {
	if DialectOf(db) != Postgres {
		return nil
	}
	if !isSafeIdent(table) {
		return fmt.Errorf("db: unsafe table name %q", table)
	}
	var seq sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT pg_get_serial_sequence(?, 'id')`, table).Scan(&seq); err != nil {
		return fmt.Errorf("db: id sequence of %s: %w", table, err)
	}
	if !seq.Valid {
		return fmt.Errorf("db: %s.id has no sequence", table)
	}
	// Sequences are not transactional: a setval on a sequence that is ahead could hand back a value another
	// connection took meanwhile. So setval runs only when the target (the larger of max(id) and floor) has caught up
	// with the value nextval just gave; after setval(s, m) the next nextval gives m + 1. GREATEST skips a NULL max (an
	// empty table): with no floor either the sequence is left alone.
	_, err := db.ExecContext(ctx, `SELECT setval(`+quoteLiteral(seq.String)+`, q.m)
		FROM (SELECT GREATEST(max(id), ?) AS m FROM `+table+`) q WHERE q.m >= nextval(`+quoteLiteral(seq.String)+`)`,
		max(floor, 0))
	if err != nil {
		return fmt.Errorf("db: move id sequence of %s: %w", table, err)
	}
	return nil
}
