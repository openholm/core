// Package migrate applies SQL migrations per owner (core or module),
// each owner tracked in its own goose version table.
package migrate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/uptrace/bun"

	"openholm.com/core/db"
)

var ownerRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Set is one owner's migrations. FS holds a directory per dialect, sqlite/ and postgres/, each with goose SQL files
// (NNNNN_name.sql); the database's dialect picks the directory.
type Set struct {
	Owner string
	FS    fs.FS
}

func tableName(owner string) string { return "openholm_migrations_" + owner }

// ContractMark is the first line of a migration that breaks the previous release: it drops or renames
// what that release reads. Every other migration only expands the schema (new tables, nullable or defaulted
// columns), so the previous release keeps working on it while both run during a rollout.
const ContractMark = "-- openholm:contract"

// MarksTable records per owner and version whether a migration file is a contract one (core migration 00020). Up
// writes the marks of a set's files before it applies them, so a run cut after a contract file still leaves its
// mark; a mark above the applied version counts for nothing. A version without a mark is not a contract one: the
// files applied before the table existed (all of them expand files) get theirs at the next run that migrates.
const MarksTable = "core_migration_marks"

// IsContract reports whether a migration file starts with the line ContractMark.
func IsContract(sql []byte) bool {
	first, _, _ := bytes.Cut(sql, []byte("\n"))
	return string(bytes.TrimSpace(first)) == ContractMark
}

// fileMarks reads whether each file of s for dialect d is a contract one, by version.
func fileMarks(d db.Dialect, s Set) (map[int64]bool, error) {
	dir := Dir(d)
	files, err := versions(s.FS, dir)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(files))
	for v, name := range files {
		b, err := fs.ReadFile(s.FS, dir+"/"+name)
		if err != nil {
			return nil, err
		}
		out[v] = IsContract(b)
	}
	return out, nil
}

// writeMarks records the mark of every file of s, keeping a mark already there. Until the core's migrations made
// MarksTable there is nothing to write to: wrote is false then.
func writeMarks(ctx context.Context, bdb *bun.DB, s Set) (wrote bool, err error) {
	tables, err := db.Tables(ctx, bdb, MarksTable)
	if err != nil || !slices.Contains(tables, MarksTable) {
		return false, err
	}
	marks, err := fileMarks(db.DialectOf(bdb), s)
	if err != nil {
		return false, err
	}
	rows := make([]string, 0, len(marks))
	args := make([]any, 0, 3*len(marks))
	for _, v := range slices.Sorted(maps.Keys(marks)) {
		rows = append(rows, "(?, ?, ?)")
		args = append(args, s.Owner, v, marks[v])
	}
	_, err = bdb.ExecContext(ctx, "INSERT INTO "+MarksTable+" (owner, version, contract) VALUES "+
		strings.Join(rows, ", ")+" ON CONFLICT (owner, version) DO NOTHING", args...)
	return err == nil, err
}

// Contracts lists the versions of owner above above and up to upTo marked as contract ones, in order. An older build
// asks for those above its latest up to the applied one: it may run on the newer schema when there are none.
func Contracts(ctx context.Context, bdb *bun.DB, owner string, above, upTo int64) ([]int64, error) {
	rows, err := bdb.QueryContext(ctx, "SELECT version FROM "+MarksTable+
		" WHERE owner = ? AND version > ? AND version <= ? AND contract = TRUE ORDER BY version", owner, above, upTo)
	if err != nil {
		return nil, fmt.Errorf("migrate %s: contract marks: %w", owner, err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("migrate %s: contract marks: %w", owner, err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("migrate %s: contract marks: %w", owner, err)
	}
	return out, nil
}

// PendingContracts lists the contract files of s for dialect d above version current, in order.
func PendingContracts(d db.Dialect, s Set, current int64) ([]int64, error) {
	marks, err := fileMarks(d, s)
	if err != nil {
		return nil, fmt.Errorf("migrate %s: %w", s.Owner, err)
	}
	var out []int64
	for _, v := range slices.Sorted(maps.Keys(marks)) {
		if v > current && marks[v] {
			out = append(out, v)
		}
	}
	return out, nil
}

// Locked runs f under the migrate lock, so two copies of Openholm starting at once migrate one after the other and the
// second finds nothing pending. f checks and applies the migrations inside it.
//
// Postgres: a transaction-scoped advisory lock named after the schema (db.LockKeys; pooler-safe), taken in a
// transaction of its own that stays open while f runs, so f's statements and goose's transactions use other
// connections of the pool (config.MinPostgresConns). Not a core_locks row (db.Hold): a fresh database, the case of
// two first starts, has no core_locks table yet. SQLite: f runs at once, as db.Hold does there: the one connection
// would wait on itself, and the data dir lock orders the processes (migrating needs it exclusive).
func Locked(ctx context.Context, bdb *bun.DB, f func() error) error {
	if db.DialectOf(bdb) != db.Postgres {
		return f()
	}
	tx, err := bdb.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migrate lock: %w", err)
	}
	// Ending the transaction ends the lock, also when f panics; the transaction wrote nothing.
	defer tx.Rollback()
	var schema string
	if err := tx.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		return fmt.Errorf("migrate lock: %w", err)
	}
	if err := db.LockKeys(ctx, tx, "migrate:"+schema); err != nil {
		return fmt.Errorf("migrate lock: %w", err)
	}
	return f()
}

// Dir is the directory of a Set's FS that holds the migrations for dialect d.
func Dir(d db.Dialect) string {
	if d == db.Postgres {
		return "postgres"
	}
	return "sqlite"
}

// ForDialect returns the migrations of fsys for dialect d, or the error "no <dir> migrations" when fsys has no such
// directory or it holds no SQL file.
func ForDialect(fsys fs.FS, d db.Dialect) (fs.FS, error) {
	dir := Dir(d)
	if names, err := fs.Glob(fsys, dir+"/*.sql"); err != nil || len(names) == 0 {
		return nil, fmt.Errorf("no %s migrations", dir)
	}
	return fs.Sub(fsys, dir)
}

// check validates every set before anything is applied: owner names and the directory of the dialect.
func check(d db.Dialect, sets []Set) error {
	for _, s := range sets {
		if !ownerRe.MatchString(s.Owner) {
			return fmt.Errorf("migrate %q: invalid owner name", s.Owner)
		}
	}
	for _, s := range sets {
		if _, err := ForDialect(s.FS, d); err != nil {
			return fmt.Errorf("migrate %s: %w", s.Owner, err)
		}
	}
	return nil
}

func provider(bdb *bun.DB, s Set) (*goose.Provider, error) {
	d := db.DialectOf(bdb)
	fsys, err := ForDialect(s.FS, d)
	if err != nil {
		return nil, err
	}
	dialect := database.DialectSQLite3
	if d == db.Postgres {
		// The version table is unqualified: it lands in the openholm schema, the connection's search_path.
		dialect = database.DialectPostgres
	}
	store, err := database.NewStore(dialect, tableName(s.Owner))
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.DialectCustom, bdb.DB, fsys, goose.WithStore(store))
}

// Up applies every set in the given order, writing the contract marks of each set's files first (MarksTable). All
// sets are validated first. Callers that may run beside another migrating process hold Locked around it.
func Up(ctx context.Context, bdb *bun.DB, sets []Set) error {
	if err := check(db.DialectOf(bdb), sets); err != nil {
		return err
	}
	for _, s := range sets {
		p, err := provider(bdb, s)
		if err != nil {
			return fmt.Errorf("migrate %s: %w", s.Owner, err)
		}
		marked, err := writeMarks(ctx, bdb, s)
		if err != nil {
			return fmt.Errorf("migrate %s: contract marks: %w", s.Owner, err)
		}
		_, upErr := p.Up(ctx)
		if upErr != nil {
			upErr = fmt.Errorf("migrate %s: %w", s.Owner, upErr)
		}
		// The core's run that made the table: its marks now, also when a later file failed (the files applied
		// before it stay applied, and a contract file among the rest must be known to the next start).
		if !marked {
			if _, err := writeMarks(ctx, bdb, s); err != nil {
				return errors.Join(upErr, fmt.Errorf("migrate %s: contract marks: %w", s.Owner, err))
			}
		}
		if upErr != nil {
			return upErr
		}
	}
	return nil
}

// OwnerStatus is one owner's applied version and the newest version the build carries.
type OwnerStatus struct {
	Owner           string
	Current, Latest int64
}

// Status reports Current and Latest for every set, in order. It only reads: an owner without a version table is at
// version 0 (openholm migrate --status runs beside servers and before the first migration).
func Status(ctx context.Context, bdb *bun.DB, sets []Set) ([]OwnerStatus, error) {
	d := db.DialectOf(bdb)
	if err := check(d, sets); err != nil {
		return nil, err
	}
	out := make([]OwnerStatus, 0, len(sets))
	for _, s := range sets {
		files, err := versions(s.FS, Dir(d))
		if err != nil {
			return nil, fmt.Errorf("migrate %s: %w", s.Owner, err)
		}
		cur, err := Version(ctx, bdb, s.Owner)
		if err != nil {
			return nil, err
		}
		out = append(out, OwnerStatus{Owner: s.Owner, Current: cur, Latest: slices.Max(slices.Collect(maps.Keys(files)))})
	}
	return out, nil
}

// Version returns the current migration version of owner (0 if none applied).
func Version(ctx context.Context, bdb *bun.DB, owner string) (int64, error) {
	if !ownerRe.MatchString(owner) {
		return 0, fmt.Errorf("migrate %q: invalid owner name", owner)
	}
	table := tableName(owner)
	tables, err := db.Tables(ctx, bdb, table)
	if err != nil {
		return 0, fmt.Errorf("migrate %s: %w", owner, err)
	}
	if !slices.Contains(tables, table) {
		return 0, nil
	}
	// table is built from a validated owner name, safe to interpolate.
	var v int64
	err = bdb.QueryRowContext(ctx,
		"SELECT coalesce(max(version_id), 0) FROM "+table+" WHERE is_applied = TRUE").Scan(&v)
	if err != nil {
		return 0, fmt.Errorf("migrate %s: %w", owner, err)
	}
	return v, nil
}

// CheckParity checks that the sqlite/ and postgres/ directories of an owner's fsys hold the same versions from the
// first postgres file on: that file is the owner's Postgres baseline, which creates in one step the schema of every
// sqlite version up to its own. A version in both directories is a contract one (ContractMark) in both or in neither:
// a release breaks the previous one on either database. Each owner runs it in a test.
func CheckParity(fsys fs.FS) error {
	lite, err := versions(fsys, "sqlite")
	if err != nil {
		return err
	}
	pg, err := versions(fsys, "postgres")
	if err != nil {
		return err
	}
	if len(pg) == 0 {
		return errors.New("no postgres migrations")
	}
	base := slices.Min(slices.Collect(maps.Keys(pg)))
	var errs []error
	for _, v := range slices.Sorted(maps.Keys(lite)) {
		if _, ok := pg[v]; v >= base && !ok {
			errs = append(errs, fmt.Errorf("sqlite/%s has no postgres/ file of version %05d", lite[v], v))
		}
	}
	for _, v := range slices.Sorted(maps.Keys(pg)) {
		if _, ok := lite[v]; !ok {
			errs = append(errs, fmt.Errorf("postgres/%s has no sqlite/ file of version %05d", pg[v], v))
			continue
		}
		lb, err := fs.ReadFile(fsys, "sqlite/"+lite[v])
		if err != nil {
			return err
		}
		pb, err := fs.ReadFile(fsys, "postgres/"+pg[v])
		if err != nil {
			return err
		}
		switch lc, pc := IsContract(lb), IsContract(pb); {
		case lc && !pc:
			errs = append(errs, fmt.Errorf("sqlite/%s starts with %s, postgres/%s does not", lite[v], ContractMark, pg[v]))
		case pc && !lc:
			errs = append(errs, fmt.Errorf("postgres/%s starts with %s, sqlite/%s does not", pg[v], ContractMark, lite[v]))
		}
	}
	return errors.Join(errs...)
}

// versions maps the version of each goose SQL file in dir of fsys to its file name. A missing dir has none.
func versions(fsys fs.FS, dir string) (map[int64]string, error) {
	names, err := fs.Glob(fsys, dir+"/*.sql")
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(names))
	for _, n := range names {
		base := path.Base(n)
		v, err := goose.NumericComponent(base)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		if prev, dup := out[v]; dup {
			return nil, fmt.Errorf("%s/%s and %s share version %05d", dir, prev, base, v)
		}
		out[v] = base
	}
	return out, nil
}
