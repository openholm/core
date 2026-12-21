package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"

	"github.com/uptrace/bun"

	"openholm.com/core/backup"
	"openholm.com/core/db"
	"openholm.com/core/migrate"
)

const migrationTablePrefix = "openholm_migrations_"

// purgeName is the shape of a module name (as in module/order.go).
var purgeName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// protectedPrefixes belong to the core, the migration records and SQLite; no module purge may reach them.
var protectedPrefixes = []string{"core", "openholm", "sqlite"}

// protectedName reports whether name is a protected prefix or starts with one followed by "_".
func protectedName(name string) bool {
	for _, p := range protectedPrefixes {
		if name == p || strings.HasPrefix(name, p+"_") {
			return true
		}
	}
	return false
}

// modulePurge runs "module purge <name> [--yes]": it drops the tables of a module that left the build.
func (a *App) modulePurge(ctx context.Context, args []string) error {
	var name string
	yes := false
	for _, arg := range args {
		switch {
		case arg == "--yes" || arg == "-yes":
			yes = true
		case strings.HasPrefix(arg, "-") || name != "":
			return fmt.Errorf("module purge: unexpected argument %q (want <name> [--yes])", arg)
		default:
			name = arg
		}
	}
	if name == "" {
		return errors.New("module purge: want <name> [--yes]")
	}
	if a.built[name] {
		return fmt.Errorf("module purge: module %q is in the build; remove it from the build first", name)
	}
	if !purgeName.MatchString(name) {
		return fmt.Errorf("module purge: %q is not a module name", name)
	}
	if protectedName(name) {
		return fmt.Errorf("module purge: %q is reserved", name)
	}
	tables, err := a.moduleTables(ctx, name)
	if err != nil {
		return err
	}
	switches, err := a.siteSwitches(ctx, name)
	if err != nil {
		return err
	}
	jobRows, err := a.moduleJobRows(ctx, name)
	if err != nil {
		return err
	}
	if len(tables) == 0 && switches == 0 && jobRows == 0 {
		fmt.Fprintln(a.stdout, "nothing to purge")
		return nil
	}
	if a.postgres() {
		fmt.Fprintln(a.stdout, noBackupNote)
	} else {
		// Manual, not premigrate: this is an operator's own step, and a premigrate file is rotated out by upgrades.
		file, err := backup.Create(ctx, a.db.DB, a.backupsDir(), backup.Manual, a.now())
		if err != nil {
			return fmt.Errorf("backup failed, nothing dropped: %w", err)
		}
		if err := a.prune(file); err != nil {
			slog.Warn("prune backups", "err", err)
		}
		fmt.Fprintf(a.stdout, "backup: %s\n", file)
	}
	fmt.Fprintf(a.stdout, "will drop %d tables and remove %d site switches and %d job rows:\n", len(tables), switches, jobRows)
	for _, t := range tables {
		fmt.Fprintf(a.stdout, "  %s\n", t)
	}
	if !yes {
		fmt.Fprint(a.stdout, "Type the module name to confirm: ")
		line, err := bufio.NewReader(io.LimitReader(a.stdin, 4096)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("read confirmation: %w", err)
		}
		if strings.TrimRight(line, "\r\n") != name {
			fmt.Fprintln(a.stdout)
			return errors.New("module purge: confirmation does not match, nothing dropped")
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Tables of the module may reference each other: check the keys at commit, not per drop.
	if err := db.DeferForeignKeys(ctx, tx); err != nil {
		return err
	}
	if err := dropTables(ctx, tx, tables); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM core_site_modules WHERE module = ?", name); err != nil {
		return fmt.Errorf("delete site module switches: %w", err)
	}
	// The marks go with the version table: a module added back writes them again.
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+migrate.MarksTable+" WHERE owner = ?", name); err != nil {
		return fmt.Errorf("delete migration marks: %w", err)
	}
	prefix := name + "."
	if _, err := tx.ExecContext(ctx, "DELETE FROM core_jobs WHERE substr(name, 1, ?) = ?", len(prefix), prefix); err != nil {
		return fmt.Errorf("delete job rows: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "purged module %s: %d tables dropped, %d site switches and %d job rows removed\n", name,
		len(tables), switches, jobRows)
	return nil
}

// dropTables drops tables in tx. SQLite checks the deferred keys at commit, so any order works there; Postgres refuses
// to drop a table another one still references, so a refused drop waits for the next round, after the tables that
// reference it are gone. Each drop runs in a savepoint: a failed statement would abort the Postgres transaction.
func dropTables(ctx context.Context, tx bun.Tx, tables []string) error {
	left := tables
	for len(left) > 0 {
		var next []string
		var firstErr error
		for _, t := range left {
			err := db.Savepoint(ctx, tx, "drop_table", func() error {
				_, err := tx.ExecContext(ctx, "DROP TABLE "+quoteIdent(t))
				return err
			})
			if err != nil {
				next = append(next, t)
				if firstErr == nil {
					firstErr = fmt.Errorf("drop %s: %w", t, err)
				}
			}
		}
		if len(next) == len(left) {
			return firstErr
		}
		left = next
	}
	return nil
}

// moduleTables lists the tables of a module: <name>_*, minus those of a built module whose name extends
// this one ("a_b" for "a"), plus the module's migration record table. Matching is by prefix in Go,
// since "_" is a wildcard in LIKE.
func (a *App) moduleTables(ctx context.Context, name string) ([]string, error) {
	names, err := db.Tables(ctx, a.db, "")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range names {
		switch {
		case t == migrationTablePrefix+name && !protectedName(name):
			out = append(out, t)
		case strings.HasPrefix(t, migrationTablePrefix), strings.HasPrefix(t, "core_"), strings.HasPrefix(t, "openholm_"):
		case strings.HasPrefix(t, name+"_") && !a.ownedByBuilt(t):
			out = append(out, t)
		}
	}
	return out, nil
}

// moduleJobRows counts the core_jobs rows of the module's jobs (named "<module>.<job>"; compared as a prefix, not
// LIKE, where "_" is a wildcard).
func (a *App) moduleJobRows(ctx context.Context, name string) (n int, err error) {
	prefix := name + "."
	err = a.db.QueryRowContext(ctx, "SELECT count(*) FROM core_jobs WHERE substr(name, 1, ?) = ?", len(prefix), prefix).Scan(&n)
	return n, err
}

// siteSwitches counts the per-site on/off rows of the module.
func (a *App) siteSwitches(ctx context.Context, name string) (n int, err error) {
	err = a.db.QueryRowContext(ctx, "SELECT count(*) FROM core_site_modules WHERE module = ?", name).Scan(&n)
	return n, err
}

// ownedByBuilt reports whether table t starts with the name of a module of the build.
func (a *App) ownedByBuilt(t string) bool {
	for m := range a.built {
		if strings.HasPrefix(t, m+"_") {
			return true
		}
	}
	return false
}

// quoteIdent quotes an SQL identifier (SQLite and Postgres).
func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
