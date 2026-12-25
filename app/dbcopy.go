package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/migrate"
)

// copyBatchRows caps the rows of one INSERT of the copy; copyBatchParams keeps a wide table under Postgres's limit
// of 65535 parameters per statement.
const (
	copyBatchRows   = 500
	copyBatchParams = 60000
)

// dbCopy runs "db copy --to URL [--schema S]": it copies the whole installation from this SQLite database into an
// empty Postgres database, keeping ids. The command holds the data dir lock exclusive, so no server writes
// to the source meanwhile.
func (a *App) dbCopy(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("db copy", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	to := flags.String("to", "", "postgres:// URL of the target database")
	schema := flags.String("schema", "", "schema of the target (default openholm)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("db copy: unexpected arguments %q", flags.Args())
	}
	if *to == "" || !db.IsPostgres(db.Options{URL: *to}) {
		return errors.New("db copy: --to must be a postgres:// URL")
	}
	if a.postgres() {
		return errors.New("db copy: the source must be a SQLite database (OPENHOLM_DATABASE_URL empty or sqlite:)")
	}
	// Postgres needs the media in a bucket; the media rows copy as they are and keep naming the same
	// objects. Only local storage is refused: the tests' memory driver passes.
	if a.cfg.Storage == "local" {
		return errors.New("db copy: media are on the local disk; run openholm media migrate --to s3 first")
	}
	if err := a.sourceMigrated(ctx); err != nil {
		return err
	}
	dst, err := db.Open(ctx, db.Options{URL: *to, Schema: *schema})
	if err != nil {
		return fmt.Errorf("db copy: %w", err)
	}
	defer dst.Close()
	return a.copyTo(ctx, dst)
}

// sourceMigrated refuses a source whose schema is not the build's: the target is migrated to the build's versions,
// and the rows must fit its columns.
func (a *App) sourceMigrated(ctx context.Context) error {
	status, err := migrate.Status(ctx, a.db, a.migrationSets())
	if err != nil {
		return fmt.Errorf("db copy: %w", err)
	}
	for _, s := range status {
		if s.Current > s.Latest {
			return fmt.Errorf("db copy: %w", schemaNewerError{owner: s.Owner, current: s.Current, latest: s.Latest})
		}
		if s.Current < s.Latest {
			return fmt.Errorf("db copy: the database has pending migrations (%s at version %d of %d); run openholm migrate first",
				s.Owner, s.Current, s.Latest)
		}
	}
	return nil
}

// copiedTable is a copied table and its rows.
type copiedTable struct {
	table string
	rows  int64
}

// copyTo checks that dst holds no data, migrates it to the build's versions and copies every table of the source
// into it in one transaction, then prints the rows of each table.
func (a *App) copyTo(ctx context.Context, dst *bun.DB) error {
	if db.DialectOf(dst) != db.Postgres {
		return errors.New("db copy: the target must be Postgres")
	}
	sets := a.migrationSets()
	seeded, err := seededTables(ctx, sets)
	if err != nil {
		return err
	}
	// The target is checked before anything changes it: migrating a live openholm schema of an older release (or the
	// wrong --schema) would apply this build's migrations to it, and another application's schema would get Openholm's
	// tables, before a refusal came.
	if err := targetOpenholm(ctx, dst); err != nil {
		return err
	}
	// A live copy has filled tables too: it is named first.
	if err := a.refuseLiveCopies(ctx, dst, "db copy"); err != nil {
		return err
	}
	if err := targetEmpty(ctx, dst, seeded); err != nil {
		return err
	}
	status, err := migrate.Status(ctx, dst, sets)
	if err != nil {
		return fmt.Errorf("db copy: the target: %w", err)
	}
	for _, s := range status {
		if s.Current > s.Latest {
			return fmt.Errorf("db copy: the target: %w", schemaNewerError{owner: s.Owner, current: s.Current, latest: s.Latest})
		}
	}
	if err := migrate.Up(ctx, dst, sets); err != nil {
		return fmt.Errorf("db copy: migrate the target: %w", err)
	}
	// Again on the migrated schema: the tables it did not have before are checked too.
	if err := targetEmpty(ctx, dst, seeded); err != nil {
		return err
	}
	// The keys of an older release are files; they must be rows of the source before its tables are read.
	if err := a.importFileKeys(ctx); err != nil {
		return err
	}
	tables, err := dataTables(ctx, a.db)
	if err != nil {
		return fmt.Errorf("db copy: %w", err)
	}
	copied, err := a.copyRows(ctx, dst, tables, seeded)
	if err != nil {
		return err
	}

	width, digits := 0, 1
	var total int64
	for _, c := range copied {
		width = max(width, len(c.table))
		digits = max(digits, len(strconv.FormatInt(c.rows, 10)))
		total += c.rows
	}
	for _, c := range copied {
		fmt.Fprintf(a.stdout, "%-*s %*d\n", width, c.table, digits, c.rows)
	}
	fmt.Fprintf(a.stdout, "copied %d tables, %d rows\n", len(copied), total)
	return nil
}

// CopiedTable reports whether db copy copies table. It skips goose's version tables and the contract marks of the
// migrations, which the target got by migrating, the register of copies, whose rows name processes, not data (a
// server killed on the source left its row there), and the change log of the caches, whose rows tell processes what
// to drop and are pruned within the hour.
func CopiedTable(table string) bool {
	return !strings.HasPrefix(table, migrationTablePrefix) && table != migrate.MarksTable && table != "core_instances" &&
		table != "core_changes"
}

// dataTables lists the tables of d that db copy copies (CopiedTable).
func dataTables(ctx context.Context, d bun.IDB) ([]string, error) {
	all, err := db.Tables(ctx, d, "")
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(t string) bool { return !CopiedTable(t) }), nil
}

// seededTables names the tables that the migrations fill by themselves (today core_roles: the built-in roles). A
// fresh database migrated by the build tells which: the SQLite migrations of the sets on a scratch database in
// memory, so that a target migrated by an earlier, failed copy is recognised as well. The copy empties these tables on
// the target and copies the source's rows, so the ids match the source.
func seededTables(ctx context.Context, sets []migrate.Set) (map[string]bool, error) {
	scratch, err := db.OpenSQLite(ctx, ":memory:")
	if err != nil {
		return nil, fmt.Errorf("db copy: scratch database: %w", err)
	}
	defer scratch.Close()
	if err := migrate.Up(ctx, scratch, sets); err != nil {
		return nil, fmt.Errorf("db copy: scratch database: %w", err)
	}
	tables, err := dataTables(ctx, scratch)
	if err != nil {
		return nil, fmt.Errorf("db copy: scratch database: %w", err)
	}
	seeded := map[string]bool{}
	for _, t := range tables {
		n, err := countRows(ctx, scratch, t)
		if err != nil {
			return nil, fmt.Errorf("db copy: scratch database: %w", err)
		}
		if n > 0 {
			seeded[t] = true
		}
	}
	return seeded, nil
}

// targetOpenholm refuses a schema that holds tables but no core version table: it belongs to another application.
func targetOpenholm(ctx context.Context, dst bun.IDB) error {
	tables, err := db.Tables(ctx, dst, "")
	if err != nil {
		return fmt.Errorf("db copy: the target: %w", err)
	}
	if len(tables) == 0 || slices.Contains(tables, migrationTablePrefix+"core") {
		return nil
	}
	var schema string
	if err := dst.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		return fmt.Errorf("db copy: the target: %w", err)
	}
	return fmt.Errorf("db copy: schema %q holds tables that are not Openholm's; nothing copied", schema)
}

// startFilled are the tables that the first start of an Openholm server fills on a migrated schema: the permissions it
// syncs (auth SyncPermissions) and the grants it offers each default role.
var startFilled = map[string]bool{"core_permissions_seen": true, "core_role_grants_seen": true, "core_role_permissions": true}

// targetEmpty refuses a target that holds rows in any of its tables but the seeded ones. Before the target is
// migrated it looks at the tables that exist.
func targetEmpty(ctx context.Context, dst bun.IDB, seeded map[string]bool) error {
	tables, err := dataTables(ctx, dst)
	if err != nil {
		return fmt.Errorf("db copy: the target: %w", err)
	}
	for _, t := range tables {
		if seeded[t] {
			continue
		}
		n, err := countRows(ctx, dst, t)
		if err != nil {
			return fmt.Errorf("db copy: the target: %w", err)
		}
		if n > 0 {
			hint := ""
			if startFilled[t] {
				hint = " (an Openholm server already started on this schema; copy into a fresh schema before the first start)"
			}
			return fmt.Errorf("db copy: target is not empty (%s has %d rows); nothing copied%s", t, n, hint)
		}
	}
	return nil
}

// targetColumn is a column of a target table and its Postgres type (information_schema data_type).
type targetColumn struct {
	Name string `bun:"column_name"`
	Type string `bun:"data_type"`
}

// copyRows copies tables from the source into dst in one transaction with deferred foreign keys, so rows go in any
// order. The seeded tables are emptied first. Each table's rows must then count the same on both sides, else the
// transaction rolls back. Identity sequences are moved past the copied ids, and past the ids the source's
// AUTOINCREMENT tables ever handed out, before the commit.
func (a *App) copyRows(ctx context.Context, dst *bun.DB, tables []string, seeded map[string]bool) ([]copiedTable, error) {
	issued, err := autoincrementSeqs(ctx, a.db)
	if err != nil {
		return nil, fmt.Errorf("db copy: %w", err)
	}
	tx, err := dst.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("db copy: %w", err)
	}
	defer tx.Rollback() // a no-op once committed
	if err := db.DeferForeignKeys(ctx, tx); err != nil {
		return nil, fmt.Errorf("db copy: %w", err)
	}
	for _, t := range slices.Sorted(maps.Keys(seeded)) {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+quoteIdent(t)); err != nil {
			return nil, fmt.Errorf("db copy: empty %s on the target: %w", t, err)
		}
	}
	var out []copiedTable
	for _, t := range tables {
		n, err := a.copyTable(ctx, tx, t)
		if err != nil {
			return nil, err
		}
		out = append(out, copiedTable{t, n})
	}
	var identity []string
	if err := tx.NewRaw(`SELECT table_name::text FROM information_schema.columns WHERE table_schema = current_schema() `+
		`AND column_name = 'id' AND is_identity = 'YES' ORDER BY table_name::text COLLATE "C"`).Scan(ctx, &identity); err != nil {
		return nil, fmt.Errorf("db copy: %w", err)
	}
	for _, t := range identity {
		if err := db.SyncIdentityPast(ctx, tx, t, issued[t]); err != nil {
			return nil, fmt.Errorf("db copy: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("db copy: commit: %w", err)
	}
	return out, nil
}

// autoincrementSeqs reads SQLite's AUTOINCREMENT high-water marks of d by table (sqlite_sequence): the largest id
// each such table ever handed out, its deleted rows' included. A database without AUTOINCREMENT tables has no
// sqlite_sequence: none then.
func autoincrementSeqs(ctx context.Context, d bun.IDB) (map[string]int64, error) {
	out := map[string]int64{}
	var n int
	if err := d.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'sqlite_sequence'`).
		Scan(&n); err != nil || n == 0 {
		return out, err
	}
	rows, err := d.QueryContext(ctx, `SELECT name, seq FROM sqlite_sequence`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var seq int64
		if err := rows.Scan(&name, &seq); err != nil {
			return nil, err
		}
		out[name] = seq
	}
	return out, rows.Err()
}

// copyTable streams the rows of table from the source into tx in batches and returns their number, after checking
// that the source and the target count the same rows.
func (a *App) copyTable(ctx context.Context, tx bun.Tx, table string) (int64, error) {
	var cols []targetColumn
	if err := tx.NewRaw(`SELECT column_name::text, data_type::text FROM information_schema.columns `+
		`WHERE table_schema = current_schema() AND table_name = ? ORDER BY ordinal_position`, table).Scan(ctx, &cols); err != nil {
		return 0, fmt.Errorf("db copy: %s: %w", table, err)
	}
	if len(cols) == 0 {
		return 0, fmt.Errorf("db copy: table %s is not in this build (a module that left the build? openholm module purge drops its tables)", table)
	}
	srcCols, err := db.Columns(ctx, a.db, table)
	if err != nil {
		return 0, fmt.Errorf("db copy: %s: %w", table, err)
	}
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.Name
	}
	if sorted := slices.Sorted(slices.Values(names)); !slices.Equal(srcCols, sorted) {
		return 0, fmt.Errorf("db copy: %s: the columns differ: source %v, target %v", table, srcCols, sorted)
	}
	want, err := countRows(ctx, a.db, table)
	if err != nil {
		return 0, fmt.Errorf("db copy: %s: %w", table, err)
	}

	list := make([]string, len(cols))
	for i, c := range cols {
		list[i] = quoteIdent(c.Name)
	}
	collist := strings.Join(list, ", ")
	rows, err := a.db.QueryContext(ctx, "SELECT "+collist+" FROM "+quoteIdent(table))
	if err != nil {
		return 0, fmt.Errorf("db copy: read %s: %w", table, err)
	}
	defer rows.Close()
	per := max(1, min(copyBatchRows, copyBatchParams/len(cols)))
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	batch := make([]any, 0, per*len(cols))
	var n int64
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		// The driver's own transaction: bun would read the $n placeholders as text and inline no arguments.
		if _, err := tx.Tx.ExecContext(ctx, insertSQL(table, collist, len(cols), len(batch)/len(cols)), batch...); err != nil {
			return fmt.Errorf("db copy: write %s: %w", table, err)
		}
		batch = batch[:0]
		return nil
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return 0, fmt.Errorf("db copy: read %s: %w", table, err)
		}
		for i, c := range cols {
			v, err := copyValue(vals[i], c.Type)
			if err != nil {
				return 0, fmt.Errorf("db copy: %s.%s: %w", table, c.Name, err)
			}
			batch = append(batch, v)
		}
		n++
		if len(batch) == cap(batch) {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("db copy: read %s: %w", table, err)
	}
	if err := flush(); err != nil {
		return 0, err
	}
	got, err := countRows(ctx, tx, table)
	if err != nil {
		return 0, fmt.Errorf("db copy: %s: %w", table, err)
	}
	if got != want || n != want {
		return 0, fmt.Errorf("db copy: %s: %d rows in the source, %d in the target; nothing copied", table, want, got)
	}
	return n, nil
}

// insertSQL is the INSERT of rows rows of cols columns into table, with numbered placeholders.
func insertSQL(table, collist string, cols, rows int) string {
	var b strings.Builder
	b.WriteString("INSERT INTO " + quoteIdent(table) + " (" + collist + ") VALUES ")
	p := 1
	for r := range rows {
		if r > 0 {
			b.WriteString(", ")
		}
		b.WriteByte('(')
		for c := range cols {
			if c > 0 {
				b.WriteString(", ")
			}
			b.WriteString("$" + strconv.Itoa(p))
			p++
		}
		b.WriteByte(')')
	}
	return b.String()
}

// copyValue converts v, as the SQLite driver read it, for a Postgres column of type typ: TEXT takes strings and the
// BLOBs some older rows hold in TEXT columns (else Postgres would store \x… hex), BOOLEAN takes 0 and 1, the number
// types take numbers. NULL stays NULL. Anything else is an error rather than a guess.
func copyValue(v any, typ string) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch typ {
	case "text":
		switch x := v.(type) {
		case string:
			return x, nil
		case []byte:
			return string(x), nil
		}
	case "boolean":
		switch x := v.(type) {
		case bool:
			return x, nil
		case int64:
			if x == 0 || x == 1 {
				return x == 1, nil
			}
		}
	case "bigint", "integer", "smallint":
		if x, ok := v.(int64); ok {
			return x, nil
		}
	case "double precision", "real":
		switch x := v.(type) {
		case float64:
			return x, nil
		case int64:
			return float64(x), nil
		}
	case "bytea":
		switch x := v.(type) {
		case []byte:
			return x, nil
		case string:
			return []byte(x), nil
		}
	}
	return nil, fmt.Errorf("a %T value does not fit a %s column", v, typ)
}

// countRows counts the rows of table.
func countRows(ctx context.Context, d bun.IDB, table string) (int64, error) {
	var n int64
	err := d.QueryRowContext(ctx, "SELECT count(*) FROM "+quoteIdent(table)).Scan(&n)
	return n, err
}
