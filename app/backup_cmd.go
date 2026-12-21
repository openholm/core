package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"openholm.com/core/backup"
	"openholm.com/core/db"
)

// errNoBackups is what the SQLite-only backup commands answer on Postgres, where the database provider's backups take
// their place.
var errNoBackups = errors.New("backups: use your database provider's backups (openholm backup works on SQLite only)")

// noBackupNote is the line site delete and module purge print on Postgres instead of the backup they take on SQLite.
const noBackupNote = "no backup is taken on PostgreSQL"

// postgres reports whether the App runs on Postgres. It follows the connection, not the config, so test mode (an empty
// URL on a fresh schema) counts too.
func (a *App) postgres() bool { return db.DialectOf(a.db) == db.Postgres }

// sqliteOnlyCommands are the commands that work on a SQLite file: the copy, and putting one back.
var sqliteOnlyCommands = map[string]bool{"backup": true, "restore": true}

// readRecord reads last-migration.json; ok is false when it does not exist.
func (a *App) readRecord() (rec MigrationRecord, ok bool, err error) {
	return readRecordFile(a.backupsDir(), lastMigration)
}

// setRecord writes rec as last-migration.json, or removes the file when rec is nil.
func (a *App) setRecord(rec *MigrationRecord) error {
	path := filepath.Join(a.backupsDir(), lastMigration)
	if rec == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeJSON(path, *rec)
}

// prune applies the default retention. It also protects the backups named in
// last-migration.json and its previous record, so a rollback always finds them, plus any extra paths.
func (a *App) prune(protect ...string) error {
	rec, ok, err := a.readRecord()
	if err != nil {
		slog.Warn("read migration record, pruning without it", "err", err)
	} else if ok {
		protect = append(protect, filepath.Join(a.backupsDir(), rec.Backup))
		if rec.Prev != nil && rec.Prev.Backup == filepath.Base(rec.Prev.Backup) {
			protect = append(protect, filepath.Join(a.backupsDir(), rec.Prev.Backup))
		}
	}
	return backup.Prune(a.backupsDir(), backup.Keep, protect...)
}

func (a *App) backupCmd(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("backup: unexpected arguments %q", args)
	}
	file, err := backup.Create(ctx, a.db.DB, a.backupsDir(), backup.Manual, a.now())
	if err != nil {
		return err
	}
	if err := a.prune(file); err != nil {
		slog.Warn("prune backups", "err", err)
	}
	fmt.Fprintln(a.stdout, file)
	return nil
}

func (a *App) restoreCmd(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("restore", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	last := flags.Bool("last-premigrate", false, "restore the backup taken by the last migration")
	release := flags.String("if-release", "", "with --last-premigrate: only when the migration was made by this release")
	dry := flags.Bool("dry-run", false, "with --last-premigrate: print what would be restored")
	if err := flags.Parse(args); err != nil {
		return err
	}
	ifReleaseSet := false
	flags.Visit(func(f *flag.Flag) { ifReleaseSet = ifReleaseSet || f.Name == "if-release" })
	if ifReleaseSet && *release == "" {
		return errors.New("restore: empty --if-release")
	}
	if !*last && (*release != "" || *dry) {
		return errors.New("restore: --if-release and --dry-run need --last-premigrate")
	}
	if !*last && flags.NArg() != 1 {
		return errors.New("restore: want <file> or --last-premigrate")
	}
	if *last && flags.NArg() > 0 {
		return fmt.Errorf("restore: unexpected arguments %q with --last-premigrate", flags.Args())
	}
	if !*dry {
		err := a.holdLock(lockExclusive)
		if errors.Is(err, errLocked) {
			return errors.New("server running; stop it first")
		}
		if err != nil {
			return err
		}
		defer a.dropLock()
	}

	if !*last {
		file := flags.Arg(0)
		if !strings.ContainsRune(file, filepath.Separator) {
			file = filepath.Join(a.backupsDir(), file)
		}
		return a.restoreFile(ctx, file, func() error { return a.recordAfterRestore(file) })
	}

	rec, ok, err := a.readRecord()
	if err != nil {
		return err
	}
	what, after := "migrated", func() error { return a.setRecord(rec.Prev) } // the DB matches Prev again
	if !ok || (*release != "" && *release != rec.Release) {
		// A run of this release cut short (killed) left only its attempt record.
		ok = false
		if *release != "" {
			rec, ok, err = readRecordFile(a.backupsDir(), lastAttempt)
			if err != nil {
				return err
			}
			ok = ok && rec.Release == *release
		}
		what, after = "attempted", func() error { return removeIfExists(filepath.Join(a.backupsDir(), lastAttempt)) }
	}
	if !ok {
		fmt.Fprintln(a.stdout, "nothing to restore")
		return nil
	}
	if *dry {
		fmt.Fprintf(a.stdout, "would restore %s (%s at %s by %s)\n", rec.Backup, what, rec.At, rec.Release)
		return nil
	}
	return a.restoreFile(ctx, filepath.Join(a.backupsDir(), rec.Backup), after)
}

// recordAfterRestore keeps last-migration.json only while it describes the DB restored from file:
// the newest of the record and its Prev whose backup predates file still does; with none, it is dropped.
func (a *App) recordAfterRestore(file string) error {
	rec, ok, err := a.readRecord()
	if err != nil || !ok {
		return err
	}
	at, known := backup.Stamp(file)
	for r := &rec; known && r != nil; r = r.Prev {
		if bt, ok := backup.Stamp(r.Backup); ok && at.After(bt) {
			if r == &rec {
				return nil
			}
			return a.setRecord(r)
		}
	}
	return a.setRecord(nil)
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// restoreFile replaces the database with file. It takes a prerestore backup first, then
// closes the App's DB: the App cannot be used afterwards and the process is expected to exit.
// The restored database has forgotten its uploaded variants (forgetVariants) when it takes the old one's place. after runs once the restore succeeded (it brings
// the migration records in line).
func (a *App) restoreFile(ctx context.Context, file string, after func() error) error {
	if fi, err := os.Stat(file); err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", file)
	}
	if _, err := backup.Create(ctx, a.db.DB, a.backupsDir(), backup.Prerestore, a.now()); err != nil {
		return fmt.Errorf("pre-restore backup failed, nothing restored: %w", err)
	}
	a.replaced = true
	a.db.Close() // Restore needs every handle closed
	if err := backup.RestoreWith(a.cfg.DBPath(), file, func(path string) error { return forgetVariants(ctx, path) }); err != nil {
		return err
	}
	if err := after(); err != nil {
		return fmt.Errorf("restored %s, but updating the migration records failed: %w", file, err)
	}
	if err := a.prune(file); err != nil {
		slog.Warn("prune backups", "err", err)
	}
	fmt.Fprintf(a.stdout, "restored %s\n", file)
	return nil
}

// forgetVariants empties the list of uploaded variants in the database at path: the bucket may have lost some since the
// backup, and no page may link to those. They are built and uploaded anew, and media sweep finds the old objects. The
// queue of bucket deletes stays: a drain spares the keys in use. A backup older than the table has nothing to forget.
func forgetVariants(ctx context.Context, path string) (err error) {
	b, err := db.OpenSQLite(ctx, path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, b.Close()) }()
	tables, err := db.Tables(ctx, b, "core_media_variants")
	if err != nil || !slices.Contains(tables, "core_media_variants") {
		return err
	}
	_, err = b.ExecContext(ctx, `DELETE FROM core_media_variants`)
	return err
}
