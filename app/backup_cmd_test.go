package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"openholm.com/core/config"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
)

// cmdApp opens an unmigrated App whose clock reads t0 and whose stdout is captured.
func cmdApp(t *testing.T, release string) (*App, *bytes.Buffer) {
	t.Helper()
	cfg := testConfig(t)
	cfg.Release = release
	a := openApp(t, cfg, t0, helloV1())
	var out bytes.Buffer
	a.stdout = &out
	return a, &out
}

func globBackups(t *testing.T, a *App, reason string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(a.backupsDir(), "openholm-*-"+reason+".db"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func countSites(t *testing.T, a *App) int {
	t.Helper()
	var n int
	if err := a.db.QueryRow("SELECT count(*) FROM core_sites").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestBackupCommandSkipsMigrate(t *testing.T) {
	dbtest.SQLiteOnly(t) // openholm backup
	a, out := cmdApp(t, "dev")
	if err := a.RunCommand(context.Background(), []string{"backup"}); err != nil {
		t.Fatal(err)
	}
	files := globBackups(t, a, "manual")
	if len(files) != 1 {
		t.Fatalf("manual backups = %v, want 1", files)
	}
	if got := strings.TrimSpace(out.String()); got != files[0] {
		t.Errorf("stdout = %q, want %q", got, files[0])
	}
	if v := version(t, a, "hello"); v != 0 {
		t.Errorf("module version = %d, want 0 (backup must not migrate)", v)
	}
}

func TestRestoreCommand(t *testing.T) {
	dbtest.SQLiteOnly(t) // openholm restore
	a, out := cmdApp(t, "dev")
	ctx := context.Background()
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.RunCommand(ctx, []string{"backup"}); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(strings.TrimSpace(out.String()))
	out.Reset()
	createSite(t, a, "x.localhost", "t")

	var errb bytes.Buffer
	a.stderr = &errb
	if err := a.RunCommand(ctx, []string{"restore", name}); err != nil {
		t.Fatal(err)
	}
	if want := "restored " + filepath.Join(a.backupsDir(), name) + "\n"; out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
	if errb.Len() != 0 { // no flush row after the DB was closed, so no warning
		t.Errorf("stderr = %q, want nothing", errb.String())
	}
	if got := countSites(t, reopen(t, a.cfg)); got != 0 {
		t.Errorf("sites after restore = %d, want 0", got)
	}
	if n := len(globBackups(t, a, "prerestore")); n != 1 {
		t.Errorf("prerestore backups = %d, want 1", n)
	}
}

func TestRestoreCommandMissingFile(t *testing.T) {
	dbtest.SQLiteOnly(t) // openholm restore
	a, _ := cmdApp(t, "dev")
	if err := a.RunCommand(context.Background(), []string{"restore", "nope.db"}); err == nil {
		t.Fatal("restore of a missing file succeeded")
	}
	if n := len(globBackups(t, a, "prerestore")); n != 0 {
		t.Errorf("prerestore backups = %d, want 0", n)
	}
}

func TestRestoreLastPremigrate(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	a, out := cmdApp(t, "r2")
	ctx := context.Background()
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	pre := premigrateFiles(t, a.cfg)
	if len(pre) != 1 {
		t.Fatalf("premigrate backups = %v, want 1", pre)
	}
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := a.RunCommand(ctx, append([]string{"restore", "--last-premigrate"}, args...)); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	if got := run("--if-release", "r1"); got != "nothing to restore\n" {
		t.Errorf("release mismatch: stdout = %q", got)
	}
	want := "would restore " + filepath.Base(pre[0]) + " (migrated at 2026-11-14T10:00:00Z by r2)\n"
	if got := run("--dry-run", "--if-release", "r2"); got != want {
		t.Errorf("dry run: stdout = %q, want %q", got, want)
	}
	if !hasTable(t, a, "core_sites") {
		t.Fatal("dry run changed the database")
	}

	run("--if-release", "r2")
	if hasTable(t, reopen(t, a.cfg), "core_sites") {
		t.Error("database still migrated after restore")
	}
	if _, err := os.Stat(filepath.Join(a.backupsDir(), lastMigration)); !os.IsNotExist(err) {
		t.Errorf("last-migration.json still present: %v", err)
	}
	if n := len(globBackups(t, a, "prerestore")); n != 1 {
		t.Errorf("prerestore backups = %d, want 1", n)
	}
}

func TestRestoreLastPremigrateNoRecord(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	a, out := cmdApp(t, "r1")
	if err := a.RunCommand(context.Background(), []string{"restore", "--last-premigrate"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "nothing to restore\n" {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestPruneProtectsLastMigration(t *testing.T) {
	dbtest.SQLiteOnly(t) // backup files
	a, _ := cmdApp(t, "dev")
	dir := a.backupsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var names []string
	for i := range 13 { // 10 kept, the 3 oldest are candidates
		n := "openholm-" + t0.AddDate(0, 0, -30+i).Format(stampLayoutForTest) + "-premigrate.db"
		names = append(names, n)
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prev := &MigrationRecord{Backup: names[0], Release: "r0", At: t0.Add(-2 * time.Hour).Format(timeLayout)}
	rec := MigrationRecord{Backup: names[1], Release: "r1", At: t0.Add(-time.Hour).Format(timeLayout), Prev: prev}
	if err := writeJSON(filepath.Join(dir, lastMigration), rec); err != nil {
		t.Fatal(err)
	}

	if err := a.RunCommand(context.Background(), []string{"backup"}); err != nil {
		t.Fatal(err)
	}
	exists := func(n string) bool {
		_, err := os.Stat(filepath.Join(dir, n))
		return err == nil
	}
	if !exists(names[1]) {
		t.Error("backup named in last-migration.json was pruned")
	}
	if !exists(names[0]) {
		t.Error("backup named by the previous record was pruned")
	}
	if exists(names[2]) {
		t.Error("third-oldest premigrate backup survived pruning")
	}
}

// stampLayoutForTest is the backup file name stamp layout.
const stampLayoutForTest = "2006-01-02T15-04-05Z"

// releaseApp opens an App of the given release over cfg's data dir (clock now, stdout captured).
func releaseApp(t *testing.T, cfg config.Config, release string, now time.Time, mods ...module.Module) (*App, *bytes.Buffer) {
	t.Helper()
	cfg.Release = release
	a := openApp(t, cfg, now, mods...)
	var out bytes.Buffer
	a.stdout = &out
	return a, &out
}

func TestRestoreLastPremigrateReinstatesPrevious(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	ctx := context.Background()
	cfg.Release = "T2"
	if err := migrateWith(t, cfg, t0, helloV1()); err != nil {
		t.Fatal(err)
	}
	t2 := recordIn(t, cfg, lastMigration)
	cfg.Release = "T3"
	if err := migrateWith(t, cfg, t0.Add(time.Hour), helloV2()); err != nil {
		t.Fatal(err)
	}

	a, out := releaseApp(t, cfg, "T3", t0.Add(2*time.Hour), helloV2())
	if err := a.RunCommand(ctx, []string{"restore", "--last-premigrate", "--if-release", "T3"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "restored ") {
		t.Errorf("stdout = %q, want a restored line", out.String())
	}
	rec := recordIn(t, cfg, lastMigration)
	if rec.Release != "T2" || rec.Backup != t2.Backup || rec.At != t2.At {
		t.Errorf("record after restore = %+v, want the T2 record %+v", rec, t2)
	}
	r := reopen(t, cfg)
	if v := version(t, r, "hello"); v != 1 {
		t.Errorf("Version(hello) = %d, want 1", v)
	}
}

// killedAttempt makes a premigrate backup and attempt record as release, then applies the
// migrations and stops there, as a process killed before writing last-migration.json would.
func killedAttempt(t *testing.T, cfg config.Config, release string, now time.Time, mods ...module.Module) string {
	t.Helper()
	a, _ := releaseApp(t, cfg, release, now, mods...)
	ctx := context.Background()
	sets := append([]migrate.Set{{Owner: "core", FS: coremig.FS}}, a.migrations...)
	file, err := a.premigrateBackup(ctx, now, map[string]int64{"x": 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(ctx, a.db, sets); err != nil {
		t.Fatal(err)
	}
	a.Close()
	return file
}

func TestRestoreLastPremigrateFallsBackToAttempt(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	ctx := context.Background()
	cfg.Release = "T1"
	if err := migrateWith(t, cfg, t0, helloV1()); err != nil {
		t.Fatal(err)
	}
	file := killedAttempt(t, cfg, "T2", t0.Add(time.Hour), helloV2())

	a, out := releaseApp(t, cfg, "T2", t0.Add(2*time.Hour), helloV2())
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := a.RunCommand(ctx, append([]string{"restore", "--last-premigrate"}, args...)); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run("--if-release", "T9", "--dry-run"); got != "nothing to restore\n" {
		t.Errorf("other release: stdout = %q", got)
	}
	want := "would restore " + filepath.Base(file) + " (attempted at 2026-11-14T11:00:00Z by T2)\n"
	if got := run("--if-release", "T2", "--dry-run"); got != want {
		t.Errorf("dry run: stdout = %q, want %q", got, want)
	}
	if got := run("--if-release", "T2"); got != "restored "+file+"\n" {
		t.Errorf("restore: stdout = %q, want restored %s", got, file)
	}

	r := reopen(t, cfg)
	if v := version(t, r, "hello"); v != 1 {
		t.Errorf("Version(hello) = %d, want 1", v)
	}
	if hasTable(t, r, "hello_v2") {
		t.Error("hello_v2 should be absent after restore")
	}
	if rec := recordIn(t, cfg, lastMigration); rec.Release != "T1" {
		t.Errorf("record release = %q, want T1 (untouched)", rec.Release)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "backups", lastAttempt)); !os.IsNotExist(err) {
		t.Errorf("last-attempt.json should be gone after its backup was restored: %v", err)
	}
}

func TestRestoreRecordWinsOverAttempt(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	cfg.Release = "T1"
	if err := migrateWith(t, cfg, t0, helloV1()); err != nil {
		t.Fatal(err)
	}
	rec := recordIn(t, cfg, lastMigration)
	killedAttempt(t, cfg, "T1", t0.Add(time.Hour), helloV2())
	a, out := releaseApp(t, cfg, "T1", t0.Add(2*time.Hour), helloV2())
	if err := a.RunCommand(context.Background(), []string{"restore", "--last-premigrate", "--if-release", "T1", "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	want := "would restore " + rec.Backup + " (migrated at 2026-11-14T10:00:00Z by T1)\n"
	if out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
}

// holdLock takes <data_dir>/openholm.lock as a running server would.
func holdLock(t *testing.T, cfg config.Config) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(cfg.DataDir, "openholm.lock"), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreRefusedWhileServerRunning(t *testing.T) {
	dbtest.SQLiteOnly(t) // openholm restore
	a, out := cmdApp(t, "r1")
	ctx := context.Background()
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.RunCommand(ctx, []string{"backup"}); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(strings.TrimSpace(out.String()))
	createSite(t, a, "x.localhost", "t")
	holdLock(t, a.cfg)

	for _, args := range [][]string{{"restore", name}, {"restore", "--last-premigrate"}} {
		err := a.RunCommand(ctx, args)
		if err == nil || err.Error() != "server running; stop it first" {
			t.Errorf("%q: err = %v, want the server-running refusal", args, err)
		}
	}
	if n := len(globBackups(t, a, "prerestore")); n != 0 {
		t.Errorf("prerestore backups = %d, want 0", n)
	}
	if got := countSites(t, a); got != 1 {
		t.Errorf("sites = %d, want 1 (nothing restored)", got)
	}
	// A dry run only reads, so it works while serving.
	out.Reset()
	if err := a.RunCommand(ctx, []string{"restore", "--last-premigrate", "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "would restore ") {
		t.Errorf("dry run stdout = %q", out.String())
	}
}

func TestServeRefusedWhileLocked(t *testing.T) {
	dbtest.SQLiteOnly(t) // the data dir lock; on Postgres live copies refuse instead (TestExclusiveCommandRefusesWithLiveCopy)
	a, _ := cmdApp(t, "r1")
	holdLock(t, a.cfg)
	err := a.RunCommand(context.Background(), []string{"serve"})
	if err == nil || !strings.Contains(err.Error(), "openholm.lock") {
		t.Fatalf("err = %v, want a lock refusal", err)
	}
	if v := version(t, a, "hello"); v != 0 {
		t.Errorf("Version(hello) = %d, want 0 (refused before migrating)", v)
	}
}

// A bad argument ends serve with a usage error before anything is migrated, on either database.
func TestServeBadArgumentsMigratesNothing(t *testing.T) {
	a, _ := cmdApp(t, "r1")
	for _, args := range [][]string{{"serve", "--bogus"}, {"serve", "extra"}} {
		err := a.RunCommand(context.Background(), args)
		if err == nil || !strings.Contains(err.Error(), "serve: unexpected arguments") {
			t.Fatalf("%v: err = %v, want a usage error", args, err)
		}
		if v := version(t, a, "hello"); v != 0 {
			t.Errorf("%v: Version(hello) = %d, want 0 (refused before migrating)", args, v)
		}
	}
}

func TestManualRestoreUpdatesRecord(t *testing.T) {
	dbtest.SQLiteOnly(t) // openholm restore
	cfg := testConfig(t)
	ctx := context.Background()
	cfg.Release = "T2"
	if err := migrateWith(t, cfg, t0, helloV1()); err != nil { // backup at t0
		t.Fatal(err)
	}
	t2 := recordIn(t, cfg, lastMigration)
	manual := func(at time.Time) string {
		t.Helper()
		a, out := releaseApp(t, cfg, "T3", at, helloV2())
		if err := a.RunCommand(ctx, []string{"backup"}); err != nil {
			t.Fatal(err)
		}
		a.Close()
		return filepath.Base(strings.TrimSpace(out.String()))
	}
	between := manual(t0.Add(time.Hour))
	cfg.Release = "T3"
	if err := migrateWith(t, cfg, t0.Add(2*time.Hour), helloV2()); err != nil { // backup at t0+2h
		t.Fatal(err)
	}
	after := manual(t0.Add(3 * time.Hour))

	restore := func(name string, at time.Time) {
		t.Helper()
		a, _ := releaseApp(t, cfg, "T3", at, helloV2())
		if err := a.RunCommand(ctx, []string{"restore", name}); err != nil {
			t.Fatal(err)
		}
		a.Close()
	}
	// Newer than the record's backup: the record still describes the DB.
	restore(after, t0.Add(4*time.Hour))
	if rec := recordIn(t, cfg, lastMigration); rec.Release != "T3" {
		t.Fatalf("after newer restore: release = %q, want T3", rec.Release)
	}
	// Between the T2 and T3 migrations: the T2 record describes it.
	restore(between, t0.Add(5*time.Hour))
	if rec := recordIn(t, cfg, lastMigration); rec.Release != "T2" || rec.Backup != t2.Backup {
		t.Fatalf("after restoring a pre-T3 file: record = %+v, want the T2 record", rec)
	}
	// Older than every record: none applies.
	restore(t2.Backup, t0.Add(6*time.Hour))
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "backups", lastMigration)); !os.IsNotExist(err) {
		t.Errorf("last-migration.json should be dropped: %v", err)
	}
}

// A restored database knows uploaded variants that the bucket may have lost since: it forgets them all, and builds and
// uploads them anew. The queue of bucket deletes stays (a drain spares the keys in use).
func TestRestoreEmptiesVariants(t *testing.T) {
	dbtest.SQLiteOnly(t) // openholm restore
	ctx := context.Background()
	for _, how := range []string{"file", "last-premigrate"} {
		t.Run(how, func(t *testing.T) {
			a, out := cmdApp(t, "r1")
			if err := a.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			s := createSite(t, a, "x.localhost", "t")
			for _, q := range []string{
				`INSERT INTO core_media (id, pid, site_id, kind, mime, name, size, sha256, storage_key, created_at, updated_at)
					VALUES (1, '000000000001', ?, 'image', 'image/png', 'a', 1, 'x', '1/a', 'x', 'x')`,
				`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (1, 'v', '1/v')`,
				`INSERT INTO core_storage_deletes (object_key, queued_at) VALUES ('1/old', 'x')`,
			} {
				var args []any
				if strings.Contains(q, "?") {
					args = append(args, s.ID)
				}
				if _, err := a.db.ExecContext(ctx, q, args...); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.RunCommand(ctx, []string{"backup"}); err != nil {
				t.Fatal(err)
			}
			name := filepath.Base(strings.TrimSpace(out.String()))
			args := []string{"restore", name}
			if how != "file" {
				args = []string{"restore", "--last-premigrate"}
				if err := a.setRecord(&MigrationRecord{Backup: name, Release: "r1", At: t0.Format(timeLayout)}); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.RunCommand(ctx, args); err != nil {
				t.Fatal(err)
			}
			b := reopen(t, a.cfg)
			for table, want := range map[string]int{"core_media": 1, "core_media_variants": 0, "core_storage_deletes": 1} {
				var n int
				if err := b.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != want {
					t.Errorf("%s has %d rows (%v), want %d", table, n, err, want)
				}
			}
			b.db.Close()
			for _, side := range []string{"-wal", "-shm", ".restore"} {
				if _, err := os.Stat(a.cfg.DBPath() + side); !os.IsNotExist(err) {
					t.Errorf("%s is left: %v", side, err)
				}
			}
		})
	}
}

// A backup older than the table (core migration 00014) is restored as it is.
func TestRestoreOlderThanVariants(t *testing.T) {
	dbtest.SQLiteOnly(t) // openholm restore
	ctx := context.Background()
	a, out := cmdApp(t, "r1")
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"core_media_variants", "core_storage_deletes"} {
		if _, err := a.db.Exec("DROP TABLE " + table); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.RunCommand(ctx, []string{"backup"}); err != nil {
		t.Fatal(err)
	}
	if err := a.RunCommand(ctx, []string{"restore", filepath.Base(strings.TrimSpace(out.String()))}); err != nil {
		t.Fatal(err)
	}
	b := reopen(t, a.cfg)
	if hasTable(t, b, "core_media_variants") || !hasTable(t, b, "core_media") {
		t.Error("not the backup's tables")
	}
}
