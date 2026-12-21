package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"openholm.com/core/config"
	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// migMod is a fake module that only carries migrations.
type migMod struct {
	name  string
	files fstest.MapFS
}

func (m migMod) Info() module.Info { return module.Info{Name: m.name, Version: "0.1.0"} }

func (m migMod) Register(r module.Registrar) error {
	r.Migrations(m.files)
	return nil
}

func sqlFile(s string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("-- +goose Up\n" + s + "\n")}
}

// dialects files each migration under sqlite/ and postgres/: the test SQL is portable.
func dialects(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, sql := range files {
		fsys["sqlite/"+name] = sqlFile(sql)
		fsys["postgres/"+name] = sqlFile(sql)
	}
	return fsys
}

// hello v1 creates hello_t; v2 adds hello_v2, which is valid.
func helloV1() migMod {
	return migMod{"hello", dialects(map[string]string{"00001_t.sql": "CREATE TABLE hello_t (x INTEGER);"})}
}

func helloV2() migMod {
	return migMod{"hello", dialects(map[string]string{
		"00001_t.sql":  "CREATE TABLE hello_t (x INTEGER);",
		"00002_v2.sql": "CREATE TABLE hello_v2 (x INTEGER);",
	})}
}

// world v1 creates world_t; v2 runs a valid statement, then fails.
func worldV1() migMod {
	return migMod{"world", dialects(map[string]string{"00001_t.sql": "CREATE TABLE world_t (x INTEGER);"})}
}

func worldV2Broken() migMod {
	return migMod{"world", dialects(map[string]string{
		"00001_t.sql":  "CREATE TABLE world_t (x INTEGER);",
		"00002_v2.sql": "CREATE TABLE world_v2 (x INTEGER);\nINSERT INTO no_such_table VALUES (1);",
	})}
}

var t0 = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	quietLogs(t)
	return config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(), Release: "dev",
		Database: config.DatabaseConfig{MigrateOnStart: true}}
}

// openApp builds an App (not migrated) over mods and the testdata theme, whose clock reads now.
func openApp(t *testing.T, cfg config.Config, now time.Time, mods ...module.Module) *App {
	t.Helper()
	a, err := New(context.Background(), cfg, append(mods, testdataTheme())...)
	if err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return now }
	t.Cleanup(func() { a.Close() })
	return a
}

// migrateWith runs one Migrate with a fresh App and closes it.
func migrateWith(t *testing.T, cfg config.Config, now time.Time, mods ...module.Module) error {
	t.Helper()
	a := openApp(t, cfg, now, mods...)
	err := a.Migrate(context.Background())
	a.Close()
	return err
}

func premigrateFiles(t *testing.T, cfg config.Config) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(cfg.DataDir, "backups", "openholm-*-premigrate.db"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// reopen opens the database file directly.
func reopen(t *testing.T, cfg config.Config) *App {
	t.Helper()
	d, err := db.Open(context.Background(), db.Options{Path: cfg.DBPath()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return &App{db: d}
}

func version(t *testing.T, a *App, owner string) int64 {
	t.Helper()
	v, err := migrate.Version(context.Background(), a.db, owner)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func hasTable(t *testing.T, a *App, name string) bool {
	t.Helper()
	tables, err := db.Tables(context.Background(), a.db, name)
	if err != nil {
		t.Fatal(err)
	}
	return slices.Contains(tables, name)
}

func TestMigrateNoPendingMakesNoBackup(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	a := openApp(t, cfg, t0, helloV1())
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		a.now = func() time.Time { return t0.Add(time.Duration(i) * time.Minute) }
		if err := a.Migrate(ctx); err != nil {
			t.Fatalf("Migrate #%d: %v", i+1, err)
		}
	}
	if got := premigrateFiles(t, cfg); len(got) != 1 {
		t.Errorf("premigrate files = %v, want exactly one", got)
	}
}

func TestMigrateWritesRecord(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	cfg.Release = "r1"
	if err := migrateWith(t, cfg, t0, helloV1()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg.DataDir, "backups")
	b, err := os.ReadFile(filepath.Join(dir, "last-migration.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rec MigrationRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Release != "r1" {
		t.Errorf("Release = %q, want r1", rec.Release)
	}
	if rec.At != "2026-11-14T10:00:00Z" {
		t.Errorf("At = %q, want 2026-11-14T10:00:00Z", rec.At)
	}
	// The core set grows over time: its latest version is what the migrated DB reports.
	r := reopen(t, cfg)
	for _, o := range []string{"core", "hello"} {
		latest := version(t, r, o)
		if latest < 1 || rec.From[o] != 0 || rec.To[o] != latest {
			t.Errorf("%s: from %d to %d, want 0 to %d", o, rec.From[o], rec.To[o], latest)
		}
	}
	if _, ok := rec.From["core"]; !ok {
		t.Error(`From has no "core" entry`)
	}
	if rec.Backup != filepath.Base(rec.Backup) || !strings.HasSuffix(rec.Backup, "-premigrate.db") {
		t.Errorf("Backup = %q, want a premigrate file name", rec.Backup)
	}
	if _, err := os.Stat(filepath.Join(dir, rec.Backup)); err != nil {
		t.Errorf("backup file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "last-attempt.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("last-attempt.json should be gone, stat err = %v", err)
	}
}

func TestMigrateFailureRestores(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	ctx := context.Background()
	a := openApp(t, cfg, t0, helloV1(), worldV1())
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	createSite(t, a, "t.localhost", "t")
	a.Close()

	// hello v2 applies, then world v2 fails: only the backup can undo hello v2.
	b := openApp(t, cfg, t0.Add(time.Hour), helloV2(), worldV2Broken())
	err := b.Migrate(ctx)
	if err == nil || !strings.Contains(err.Error(), "database restored from") {
		t.Fatalf("err = %v, want a restore message", err)
	}
	if err := b.Close(); err != nil {
		t.Logf("Close after restore: %v", err) // allowed (P2), must not panic
	}

	r := reopen(t, cfg)
	if _, err := site.NewStore(r.db).ByHost(ctx, "t.localhost"); err != nil {
		t.Errorf("site row lost: %v", err)
	}
	if v := version(t, r, "hello"); v != 1 {
		t.Errorf("Version(hello) = %d, want 1", v)
	}
	if v := version(t, r, "world"); v != 1 {
		t.Errorf("Version(world) = %d, want 1", v)
	}
	for _, tbl := range []string{"hello_v2", "world_v2"} {
		if hasTable(t, r, tbl) {
			t.Errorf("table %s should be absent after restore", tbl)
		}
	}
}

// A command whose migration failed and was undone from the backup appends no flush row (the DB is closed): no warning.
func TestFailedMigrateCommandStaysQuiet(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	if err := migrateWith(t, cfg, t0, helloV1(), worldV1()); err != nil {
		t.Fatal(err)
	}
	b := openApp(t, cfg, t0.Add(time.Hour), helloV2(), worldV2Broken())
	var errb bytes.Buffer
	b.stderr = &errb
	err := b.RunCommand(context.Background(), []string{"migrate"})
	if err == nil || !strings.Contains(err.Error(), "database restored from") {
		t.Fatalf("err = %v, want a restore message", err)
	}
	if errb.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", errb.String())
	}
}

func TestMigrateReusesRecentAttemptBackup(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	if err := migrateWith(t, cfg, t0, helloV1(), worldV1()); err != nil {
		t.Fatal(err)
	}
	fail := func(at time.Time) {
		t.Helper()
		err := migrateWith(t, cfg, at, helloV2(), worldV2Broken())
		if err == nil || !strings.Contains(err.Error(), "database restored from") {
			t.Fatalf("at %s: err = %v, want a restore message", at, err)
		}
	}
	start := t0.Add(time.Hour)
	fail(start)
	if got := premigrateFiles(t, cfg); len(got) != 2 {
		t.Fatalf("after first failure: premigrate files = %v, want 2", got)
	}
	fail(start.Add(time.Minute))
	if got := premigrateFiles(t, cfg); len(got) != 2 {
		t.Errorf("retry within 10 min made a new backup: %v", got)
	}
	fail(start.Add(11 * time.Minute))
	if got := premigrateFiles(t, cfg); len(got) != 3 {
		t.Errorf("retry after 10 min: premigrate files = %v, want 3", got)
	}
}

func TestMigrateRefusesWithoutBackup(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	if err := migrateWith(t, cfg, t0, helloV1()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg.DataDir, "backups")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := migrateWith(t, cfg, t0.Add(time.Hour), helloV2()); err == nil {
		t.Fatal("want error when no backup can be made")
	}
	r := reopen(t, cfg)
	if v := version(t, r, "hello"); v != 1 {
		t.Errorf("Version(hello) = %d, want 1 (nothing applied)", v)
	}
	if hasTable(t, r, "hello_v2") {
		t.Error("hello_v2 should not exist")
	}
}

func TestMigrateRefusesNewerSchema(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	// A newer expand migration lets the older build run (TestOldBuildRunsOnExpandOnlySchema); a contract one does not.
	if err := migrateWith(t, cfg, t0, helloV2Contract()); err != nil {
		t.Fatal(err)
	}
	before := premigrateFiles(t, cfg)
	err := migrateWith(t, cfg, t0.Add(time.Hour), helloV1())
	if !errors.Is(err, ErrSchemaNewer) {
		t.Fatalf("err = %v, want ErrSchemaNewer", err)
	}
	want := `database schema for "hello" is at version 2, this build knows up to 1; deploy a newer build or restore a backup (a newer release made a breaking change)`
	if err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
	if after := premigrateFiles(t, cfg); len(after) != len(before) {
		t.Errorf("refusal made a backup: %v", after)
	}
}

func TestMigrateRecordWriteFailureRestores(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	if err := migrateWith(t, cfg, t0, helloV1()); err != nil {
		t.Fatal(err)
	}
	// A directory at the record path makes the rename fail.
	rec := filepath.Join(cfg.DataDir, "backups", "last-migration.json")
	if err := os.Remove(rec); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rec, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := migrateWith(t, cfg, t0.Add(time.Hour), helloV2())
	want := "migrated, but writing last-migration.json failed; database restored from"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "backups", "last-attempt.json")); err != nil {
		t.Errorf("last-attempt.json should be kept: %v", err)
	}
	r := reopen(t, cfg)
	if v := version(t, r, "hello"); v != 1 {
		t.Errorf("Version(hello) = %d, want 1", v)
	}
	if hasTable(t, r, "hello_v2") {
		t.Error("hello_v2 should be absent after restore")
	}
}

func TestMigrateServedStartDropsAttempt(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	if err := migrateWith(t, cfg, t0, helloV1(), worldV1()); err != nil {
		t.Fatal(err)
	}
	start := t0.Add(time.Hour)
	if err := migrateWith(t, cfg, start, helloV2(), worldV2Broken()); err == nil {
		t.Fatal("want failure")
	}
	// The old build starts with nothing pending and serves the DB.
	if err := migrateWith(t, cfg, start.Add(time.Minute), helloV1(), worldV1()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "backups", "last-attempt.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("last-attempt.json should be removed, stat err = %v", err)
	}
	if err := migrateWith(t, cfg, start.Add(2*time.Minute), helloV2(), worldV2Broken()); err == nil {
		t.Fatal("want failure")
	}
	if got := premigrateFiles(t, cfg); len(got) != 3 {
		t.Errorf("premigrate files = %v, want 3 (new backup after a served start)", got)
	}
}

func TestMigrateOtherTargetMakesNewBackup(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	if err := migrateWith(t, cfg, t0, helloV1(), worldV1()); err != nil {
		t.Fatal(err)
	}
	start := t0.Add(time.Hour)
	if err := migrateWith(t, cfg, start, helloV2(), worldV2Broken()); err == nil {
		t.Fatal("want failure")
	}
	// Different target (hello stays at 1) within 10 min.
	if err := migrateWith(t, cfg, start.Add(time.Minute), helloV1(), worldV2Broken()); err == nil {
		t.Fatal("want failure")
	}
	if got := premigrateFiles(t, cfg); len(got) != 3 {
		t.Errorf("premigrate files = %v, want 3 (different target is not reused)", got)
	}
}

func recordIn(t *testing.T, cfg config.Config, name string) MigrationRecord {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(cfg.DataDir, "backups", name))
	if err != nil {
		t.Fatal(err)
	}
	var rec MigrationRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestMigrateRecordKeepsPrevious(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	cfg.Release = "T2"
	if err := migrateWith(t, cfg, t0, helloV1()); err != nil {
		t.Fatal(err)
	}
	first := recordIn(t, cfg, lastMigration)
	cfg.Release = "T3"
	if err := migrateWith(t, cfg, t0.Add(time.Hour), helloV2()); err != nil {
		t.Fatal(err)
	}
	rec := recordIn(t, cfg, lastMigration)
	if rec.Release != "T3" || rec.Prev == nil {
		t.Fatalf("record = %+v, want release T3 with a previous record", rec)
	}
	if rec.Prev.Release != "T2" || rec.Prev.Backup != first.Backup || rec.Prev.Prev != nil {
		t.Errorf("Prev = %+v, want the T2 record %+v without its own Prev", rec.Prev, first)
	}
}

func TestMigrateReusedAttemptNamesRelease(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	if err := migrateWith(t, cfg, t0, helloV1(), worldV1()); err != nil {
		t.Fatal(err)
	}
	start := t0.Add(time.Hour)
	cfg.Release = "A"
	if err := migrateWith(t, cfg, start, helloV2(), worldV2Broken()); err == nil {
		t.Fatal("want failure")
	}
	cfg.Release = "B"
	if err := migrateWith(t, cfg, start.Add(time.Minute), helloV2(), worldV2Broken()); err == nil {
		t.Fatal("want failure")
	}
	if got := premigrateFiles(t, cfg); len(got) != 2 {
		t.Fatalf("premigrate files = %v, want 2 (backup reused)", got)
	}
	if rec := recordIn(t, cfg, lastAttempt); rec.Release != "B" {
		t.Errorf("attempt release = %q, want B (the run that reused it)", rec.Release)
	}
}

func TestHoldSignalsDefersTerm(t *testing.T) {
	h := holdSignals()
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(h.ch) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := h.release(); got != syscall.SIGTERM {
		t.Errorf("release = %v, want SIGTERM", got)
	}
}
