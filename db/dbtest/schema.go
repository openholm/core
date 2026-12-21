package dbtest

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
)

// NocaseIndexes names the unique indexes on lower(…) that stand in Postgres for a NOCASE unique constraint of SQLite.
// SQLite lists such a constraint as an autoindex, so CompareSchemas expects these names on Postgres only.
// A new NOCASE unique column of the core or a module adds its index here.
var NocaseIndexes = map[string]bool{
	"core_media_folders_site_id_name_key": true,
	"core_media_tags_site_id_name_key":    true,
}

// CompareSchemas checks that lite (SQLite) and pg (Postgres), both migrated, hold the same schema, in Postgres
// types:
//   - the same tables, and the same columns per table;
//   - the same indexes made by CREATE INDEX, by name (NocaseIndexes on Postgres only);
//   - no 32-bit integer or real column on Postgres, and every text column bytewise (COLLATE "C");
//   - every Postgres foreign key DEFERRABLE, so site delete and module purge can defer it.
//
// goose's version tables (openholm_migrations_*) are not part of the schema.
func CompareSchemas(t testing.TB, lite, pg *bun.DB) {
	t.Helper()
	ctx := context.Background()
	liteTables, err := db.Tables(ctx, lite, "")
	if err != nil {
		t.Fatal(err)
	}
	pgTables, err := db.Tables(ctx, pg, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(liteTables, pgTables) {
		t.Fatalf("tables differ:\nsqlite   %v\npostgres %v", liteTables, pgTables)
	}
	for _, table := range liteTables {
		lc, err := db.Columns(ctx, lite, table)
		if err != nil {
			t.Fatal(err)
		}
		pc, err := db.Columns(ctx, pg, table)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(lc, pc) {
			t.Errorf("%s columns differ:\nsqlite   %v\npostgres %v", table, lc, pc)
		}
	}

	var liteIdx, pgIdx []string
	if err := lite.NewRaw(`SELECT name FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL ORDER BY name`).
		Scan(ctx, &liteIdx); err != nil {
		t.Fatal(err)
	}
	for name := range NocaseIndexes {
		liteIdx = append(liteIdx, name)
	}
	if err := pg.NewRaw(`SELECT i.relname::text FROM pg_index x
		JOIN pg_class i ON i.oid = x.indexrelid
		JOIN pg_namespace n ON n.oid = i.relnamespace
		WHERE n.nspname = current_schema() AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = x.indexrelid)
		ORDER BY i.relname::text COLLATE "C"`).Scan(ctx, &pgIdx); err != nil {
		t.Fatal(err)
	}
	if !sameSet(liteIdx, pgIdx) {
		t.Errorf("indexes differ:\nsqlite   %v\npostgres %v", liteIdx, pgIdx)
	}

	var off []string
	if err := pg.NewRaw(`SELECT table_name || '.' || column_name || ' ' || data_type || ' ' || coalesce(collation_name, '')
		FROM information_schema.columns WHERE table_schema = current_schema() AND table_name NOT LIKE 'openholm\_migrations\_%'
		AND (data_type IN ('integer', 'smallint', 'real') OR (data_type = 'text' AND coalesce(collation_name, '') <> 'C'))
		ORDER BY 1`).Scan(ctx, &off); err != nil {
		t.Fatal(err)
	}
	if len(off) > 0 {
		t.Errorf("columns off the type mapping:\n%s", strings.Join(off, "\n"))
	}

	var eager []string
	if err := pg.NewRaw(`SELECT conrelid::regclass::text || ' ' || conname::text FROM pg_constraint
		WHERE contype = 'f' AND NOT condeferrable
		AND connamespace = (SELECT oid FROM pg_namespace WHERE nspname = current_schema()) ORDER BY 1`).
		Scan(ctx, &eager); err != nil {
		t.Fatal(err)
	}
	if len(eager) > 0 {
		t.Errorf("foreign keys not DEFERRABLE:\n%s", strings.Join(eager, "\n"))
	}
}

func sameSet(a, b []string) bool {
	m := map[string]int{}
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		m[s]--
	}
	for _, n := range m {
		if n != 0 {
			return false
		}
	}
	return true
}
