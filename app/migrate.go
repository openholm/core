package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"openholm.com/core/backup"
	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
)

const (
	timeLayout      = "2006-01-02T15:04:05Z"
	lastAttempt     = "last-attempt.json"
	lastMigration   = "last-migration.json"
	attemptReuseFor = 10 * time.Minute
)

// MigrationRecord describes a migration run; it is stored as JSON in the backups dir.
type MigrationRecord struct {
	Backup  string           `json:"backup"`  // file name inside the backups dir
	Release string           `json:"release"` // cfg.Release of the run that migrated
	At      string           `json:"at"`      // UTC 2006-01-02T15:04:05Z
	From    map[string]int64 `json:"from"`
	To      map[string]int64 `json:"to"`
	// Prev is the record this one replaced (one level only); a restore of
	// this record's backup reinstates it, since the DB then matches it again.
	Prev *MigrationRecord `json:"prev,omitempty"`
}

// ErrSchemaNewer means an owner's database version is ahead of the build.
var ErrSchemaNewer = errors.New("database schema is newer than this build")

// schemaNewerError carries the operator message and matches ErrSchemaNewer.
type schemaNewerError struct {
	owner           string
	current, latest int64
	// contract: a newer migration above latest is marked contract, so this build cannot run on the schema.
	contract bool
}

func (e schemaNewerError) Error() string {
	msg := fmt.Sprintf("database schema for %q is at version %d, this build knows up to %d; deploy a newer build or restore a backup",
		e.owner, e.current, e.latest)
	if e.contract {
		msg += " (a newer release made a breaking change)"
	}
	return msg
}

func (e schemaNewerError) Unwrap() error { return ErrSchemaNewer }

// backupsDir is where backups and migration records live.
func (a *App) backupsDir() string { return filepath.Join(a.cfg.DataDir, "backups") }

// Migrate applies the core migrations, then each module's, in module order, then syncs permissions.
// On SQLite a run with pending migrations is preceded by a premigrate backup, which is
// restored if any migration fails; the App's database is closed in that case. Postgres takes no backup.
func (a *App) Migrate(ctx context.Context) error {
	return a.migrateAll(ctx, migrateOpts{apply: true})
}

// migrateOpts say how a run treats pending migrations.
type migrateOpts struct {
	// apply: apply them; else refuse them (serve with OPENHOLM_MIGRATE_ON_START off, whose deploy runs openholm migrate).
	apply bool
	// force: apply a contract migration while copies of an older release run (openholm migrate --force).
	force bool
	// pending, when set, is told whether migrations were pending (so the run applied, or tried to apply, them).
	pending *bool
}

// migrateAll is Migrate with opts, under the migrate lock (migrate.Locked): copies starting at once on Postgres
// migrate one after the other, and the second finds nothing pending.
func (a *App) migrateAll(ctx context.Context, o migrateOpts) error {
	return migrate.Locked(ctx, a.db, func() error { return a.migrateAndSync(ctx, o) })
}

func (a *App) migrateAndSync(ctx context.Context, o migrateOpts) error {
	if err := a.migrate(ctx, o); err != nil {
		return err
	}
	// The role tables exist now; grant newly seen permissions.
	if err := a.auth.SyncPermissions(ctx, a.perms); err != nil {
		return fmt.Errorf("sync permissions: %w", err)
	}
	return nil
}

// migrationSets are the migrations of the build: the core's, then each module's, in module order.
func (a *App) migrationSets() []migrate.Set {
	return append([]migrate.Set{{Owner: "core", FS: coremig.FS}}, a.migrations...)
}

func (a *App) migrate(ctx context.Context, o migrateOpts) error {
	sets := a.migrationSets()
	status, err := migrate.Status(ctx, a.db, sets)
	if err != nil {
		return err
	}
	from := make(map[string]int64, len(status))
	to := make(map[string]int64, len(status))
	pending := false
	for _, s := range status {
		if s.Current > s.Latest {
			// An older build on a newer schema, as during a rollout: it runs while the newer migrations
			// only expanded the schema.
			breaking, err := migrate.Contracts(ctx, a.db, s.Owner, s.Latest, s.Current)
			if err != nil {
				return err
			}
			if len(breaking) > 0 {
				return schemaNewerError{owner: s.Owner, current: s.Current, latest: s.Latest, contract: true}
			}
			from[s.Owner], to[s.Owner] = s.Current, s.Current
			continue
		}
		if s.Current < s.Latest {
			pending = true
		}
		from[s.Owner], to[s.Owner] = s.Current, s.Latest
	}
	if o.pending != nil {
		*o.pending = pending
	}
	if !pending {
		dir := a.backupsDir()
		// The DB has been served since any failed attempt, so its backup is stale.
		if err := os.Remove(filepath.Join(dir, lastAttempt)); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove stale migration attempt record", "err", err)
		}
		return nil
	}

	if !o.apply {
		return errors.New("migrations are pending; run openholm migrate first")
	}

	// SQLite: pending migrations need the data dir to ourselves; a running server holds it shared, and migrating
	// under it would change its schema, so refuse (our deploy stops it to migrate).
	if a.lock != nil && !a.lock.excl {
		if err := a.lock.Upgrade(); errors.Is(err, errLocked) {
			return errors.New("migrations are pending and another Openholm server is running on this data dir; stop it to migrate, or run openholm migrate after it stops")
		} else if err != nil {
			return err
		}
		defer a.lock.Downgrade() // back to the mode the command asked for
	}
	// Postgres migrates beside live copies, whose release keeps working on an expanded schema; a contract migration
	// waits until no copy of an older release runs. On SQLite the exclusive lock above means none runs.
	if a.postgres() && !o.force {
		if err := a.refuseOlderCopies(ctx, sets, status); err != nil {
			return err
		}
	}

	// A stop request must not cut the run between backup, migrations and record:
	// it is honoured once the database is consistent again.
	hold := holdSignals()
	if a.postgres() {
		// No premigrate backup and no record: the database provider's backups take their place, and goose runs
		// each file in a transaction of its own on Postgres.
		err = migrate.Up(ctx, a.db, sets)
	} else {
		err = a.migrateWithBackup(ctx, sets, from, to)
	}
	if sig := hold.release(); sig != nil && err == nil {
		if a.postgres() {
			return fmt.Errorf("migrations done, then stopped by %v", sig)
		}
		return fmt.Errorf("migrations done and recorded, then stopped by %v", sig)
	}
	return err
}

// refuseOlderCopies refuses to apply a pending contract migration while a live copy's build is older than it:
// that copy reads what the migration drops or renames. A copy whose build has no migrations of the owner does
// not read its tables.
func (a *App) refuseOlderCopies(ctx context.Context, sets []migrate.Set, status []migrate.OwnerStatus) error {
	live, err := a.liveCopies(ctx, a.db)
	if err != nil || len(live) == 0 {
		return err
	}
	var errs []error
	for i, s := range sets {
		contracts, err := migrate.PendingContracts(db.DialectOf(a.db), s, status[i].Current)
		if err != nil {
			return err
		}
		for _, v := range contracts {
			var releases []string // in the order of the copies' starts
			ids := map[string][]string{}
			for _, in := range live {
				if have, ok := in.Versions[s.Owner]; !ok || have >= v {
					continue
				}
				if _, seen := ids[in.Release]; !seen {
					releases = append(releases, in.Release)
				}
				ids[in.Release] = append(ids[in.Release], in.ID)
			}
			for _, r := range releases {
				errs = append(errs, fmt.Errorf("migrate: %s %d breaks release %s still running on copies %s; roll those out first, or pass --force",
					s.Owner, v, r, strings.Join(ids[r], ", ")))
			}
		}
	}
	return errors.Join(errs...)
}

// migrateWithBackup makes (or reuses) the premigrate backup, applies sets and writes
// last-migration.json; on any failure it restores the backup.
func (a *App) migrateWithBackup(ctx context.Context, sets []migrate.Set, from, to map[string]int64) error {
	dir := a.backupsDir()
	now := a.now().UTC()
	file, err := a.premigrateBackup(ctx, now, to)
	if err != nil {
		return fmt.Errorf("pre-migration backup failed, nothing migrated: %w", err)
	}

	if err := migrate.Up(ctx, a.db, sets); err != nil {
		return a.restoreAfter("migrate failed", ",", file, err)
	}

	// Invariant: the DB is migrated only if last-migration.json records it.
	rec := MigrationRecord{
		Backup: filepath.Base(file), Release: a.cfg.Release, At: now.Format(timeLayout), From: from, To: to,
	}
	if old, ok, err := a.readRecord(); err != nil {
		slog.Warn("read previous migration record, not keeping it", "err", err)
	} else if ok {
		old.Prev = nil // one level is enough for one restore
		rec.Prev = &old
	}
	if err := writeJSON(filepath.Join(dir, lastMigration), rec); err != nil {
		return a.restoreAfter("migrated, but writing "+lastMigration+" failed", ";", file, err)
	}
	if err := os.Remove(filepath.Join(dir, lastAttempt)); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("remove migration attempt record", "err", err)
	}
	if err := a.prune(file); err != nil {
		slog.Warn("prune backups", "err", err)
	}
	return nil
}

// restoreAfter closes the DB and puts the premigrate backup back after cause.
// The message is "<what><sep> database restored from <file>: <cause>".
func (a *App) restoreAfter(what, sep, file string, cause error) error {
	a.replaced = true
	a.db.Close() // Restore needs every handle closed
	if rerr := backup.Restore(a.cfg.DBPath(), file); rerr != nil {
		return fmt.Errorf("%s: %w; restoring %s also failed: %w", what, cause, file, rerr)
	}
	return fmt.Errorf("%s%s database restored from %s: %w", what, sep, file, cause)
}

// premigrateBackup returns the backup of a recent failed attempt at the same target
// versions, so a restart loop keeps one backup; otherwise it makes a new one.
func (a *App) premigrateBackup(ctx context.Context, now time.Time, to map[string]int64) (string, error) {
	dir := a.backupsDir()
	if rec, ok := reusableAttempt(dir, now, to); ok {
		// The attempt now belongs to this release, so its deploy revert can find it.
		if rec.Release != a.cfg.Release {
			rec.Release = a.cfg.Release
			if err := writeJSON(filepath.Join(dir, lastAttempt), rec); err != nil {
				return "", fmt.Errorf("write %s: %w", lastAttempt, err)
			}
		}
		return filepath.Join(dir, rec.Backup), nil
	}
	file, err := backup.Create(ctx, a.db.DB, dir, backup.Premigrate, now)
	if err != nil {
		return "", err
	}
	// The new file and the records' backups are protected; a prune failure is not a backup failure.
	if err := a.prune(file); err != nil {
		slog.Warn("prune backups", "err", err)
	}
	rec := MigrationRecord{Backup: filepath.Base(file), Release: a.cfg.Release, At: now.Format(timeLayout), To: to}
	if err := writeJSON(filepath.Join(dir, lastAttempt), rec); err != nil {
		return "", fmt.Errorf("write %s: %w", lastAttempt, err)
	}
	return file, nil
}

// reusableAttempt reads last-attempt.json; any problem means "no reusable attempt".
func reusableAttempt(dir string, now time.Time, to map[string]int64) (MigrationRecord, bool) {
	rec, ok, err := readRecordFile(dir, lastAttempt)
	if err != nil || !ok || !maps.Equal(rec.To, to) {
		return rec, false
	}
	at, err := time.Parse(timeLayout, rec.At)
	if err != nil {
		return rec, false
	}
	if age := now.Sub(at); age < 0 || age >= attemptReuseFor {
		return rec, false
	}
	if fi, err := os.Stat(filepath.Join(dir, rec.Backup)); err != nil || !fi.Mode().IsRegular() {
		return rec, false
	}
	return rec, true
}

// readRecordFile reads a record from dir; ok is false when the file does not exist.
func readRecordFile(dir, name string) (rec MigrationRecord, ok bool, err error) {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return rec, false, nil
	}
	if err != nil {
		return rec, false, err
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, false, fmt.Errorf("parse %s: %w", name, err)
	}
	if rec.Backup == "" || filepath.Base(rec.Backup) != rec.Backup {
		return rec, false, fmt.Errorf("%s: invalid backup name %q", name, rec.Backup)
	}
	return rec, true, nil
}

// writeJSON writes v to path atomically: temp file in the same dir, fsync, rename.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		err = f.Chmod(0o644)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// syncDir fsyncs a directory so a rename is durable; best effort.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// signalHold defers SIGINT/SIGTERM while the database is between consistent states.
type signalHold struct{ ch chan os.Signal }

func holdSignals() *signalHold {
	h := &signalHold{ch: make(chan os.Signal, 1)}
	signal.Notify(h.ch, os.Interrupt, syscall.SIGTERM)
	return h
}

// release restores default handling and returns a signal received meanwhile, or nil.
func (h *signalHold) release() os.Signal {
	signal.Stop(h.ch)
	select {
	case s := <-h.ch:
		return s
	default:
		return nil
	}
}
