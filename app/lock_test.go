package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"openholm.com/core/db/dbtest"
	"openholm.com/core/instances"
	"openholm.com/core/module"
)

// fakeServer holds the shared lock a running server keeps, through its own file handle.
func fakeServer(t *testing.T, a *App) {
	t.Helper()
	l, err := a.lockData(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Downgrade(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
}

// pendMod has a pending migration and a command, so a module command must migrate first.
type pendMod struct{ migMod }

func (m pendMod) Register(r module.Registrar) error {
	r.Migrations(m.files)
	r.Command("pend ping", "no-op", func(context.Context, []string) error { return nil })
	return nil
}

func TestSiteCreateWhileServing(t *testing.T) {
	a, _ := cmdApp(t, "dev")
	ctx := context.Background()
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	fakeServer(t, a)
	err := a.RunCommand(ctx, []string{"site", "create", "--name", "x", "--host", "x.localhost", "--locale", "en", "--theme", "t"})
	if err != nil {
		t.Fatal(err)
	}
	if n := countSites(t, a); n != 1 {
		t.Errorf("sites = %d, want 1", n)
	}
	if a.lock != nil {
		t.Error("lock still held after the command")
	}
}

func TestRestoreRefusedWhileShared(t *testing.T) {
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
	fakeServer(t, a)
	err := a.RunCommand(ctx, []string{"restore", name})
	if err == nil || err.Error() != "server running; stop it first" {
		t.Fatalf("err = %v, want the server-running refusal", err)
	}
}

// openholm migrate takes the lock shared, so it runs beside a server; pending migrations need it exclusive.
func TestMigrateCmdRefusedWhileServing(t *testing.T) {
	dbtest.SQLiteOnly(t) // the data dir lock; Postgres migrates beside live copies (TestContractRefusedWhileOlderLive)
	a, _ := cmdApp(t, "dev")
	fakeServer(t, a)
	err := a.RunCommand(context.Background(), []string{"migrate"})
	want := "migrations are pending and another Openholm server is running on this data dir; stop it to migrate, or run openholm migrate after it stops"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if v := version(t, a, "hello"); v != 0 {
		t.Errorf("Version(hello) = %d, want 0 (refused before migrating)", v)
	}
}

func TestPendingMigrationUnderSharedLock(t *testing.T) {
	dbtest.SQLiteOnly(t) // the data dir lock; on Postgres live copies refuse instead (TestExclusiveCommandRefusesWithLiveCopy)
	cfg := testConfig(t)
	a := openApp(t, cfg, t0, pendMod{helloV1()})
	fakeServer(t, a)
	err := a.RunCommand(context.Background(), []string{"pend", "ping"})
	want := "migrations are pending and another Openholm server is running on this data dir; stop it to migrate, or run openholm migrate after it stops"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if v := version(t, a, "hello"); v != 0 {
		t.Errorf("Version(hello) = %d, want 0", v)
	}
	if n := len(premigrateFiles(t, cfg)); n != 0 {
		t.Errorf("premigrate backups = %d, want 0", n)
	}
}

func TestPendingMigrationUnderSharedLockAlone(t *testing.T) {
	cfg := testConfig(t)
	a := openApp(t, cfg, t0, pendMod{helloV1()})
	if err := a.RunCommand(context.Background(), []string{"pend", "ping"}); err != nil {
		t.Fatal(err)
	}
	if v := version(t, a, "hello"); v != 1 {
		t.Errorf("Version(hello) = %d, want 1", v)
	}
	// The lock is gone once the command ended.
	l, err := a.lockData(true)
	if err != nil {
		t.Fatalf("lock after command: %v", err)
	}
	l.Close()
}

func TestServeDowngradesAfterMigrate(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup marks the migration
	a, _ := cmdApp(t, "dev")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.RunCommand(ctx, []string{"serve"}) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	}()

	// The premigrate backup appears only after serve took the exclusive lock.
	for deadline := time.Now().Add(10 * time.Second); len(premigrateFiles(t, a.cfg)) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("serve did not start migrating")
		}
	}
	// Exclusive while migrating, shared once listening.
	var l *dataLock
	for deadline := time.Now().Add(10 * time.Second); l == nil; {
		var err error
		if l, err = a.lockData(false); err != nil {
			if !errors.Is(err, errLocked) || time.Now().After(deadline) {
				t.Fatalf("shared lock beside serve: %v", err)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	defer l.Close()
	if v := version(t, a, "hello"); v != 1 {
		t.Errorf("Version(hello) = %d, want 1 (migrated before the downgrade)", v)
	}
	if x, err := a.lockData(true); !errors.Is(err, errLocked) {
		if x != nil {
			x.Close()
		}
		t.Errorf("exclusive lock beside serve: err = %v, want errLocked", err)
	}
}

func TestPremigrateBackupPrunes(t *testing.T) {
	dbtest.SQLiteOnly(t) // the premigrate backup
	cfg := testConfig(t)
	cfg.Release = "T1"
	if err := migrateWith(t, cfg, t0, helloV1(), worldV1()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg.DataDir, "backups")
	// 12 older premigrate backups; the failing run below makes a 13th, the newest.
	for i := 0; i < 12; i++ {
		name := "openholm-" + time.Date(2026, 1, 1, i, 0, 0, 0, time.UTC).Format(stampLayoutForTest) + "-premigrate.db"
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg.Release = "T2"
	if err := migrateWith(t, cfg, t0.Add(time.Hour), helloV2(), worldV2Broken()); err == nil {
		t.Fatal("want a failing migration")
	}
	files := premigrateFiles(t, cfg)
	if len(files) > 10 {
		t.Errorf("premigrate files = %d, want <= 10", len(files))
	}
	attempt := recordIn(t, cfg, lastAttempt).Backup
	found := false
	for _, f := range files {
		found = found || filepath.Base(f) == attempt
	}
	if !found {
		t.Errorf("attempt backup %s was pruned; have %v", attempt, files)
	}
	// The record's backup (the T1 run) is protected too.
	rec := recordIn(t, cfg, lastMigration)
	if _, err := os.Stat(filepath.Join(dir, rec.Backup)); err != nil {
		t.Errorf("recorded backup: %v", err)
	}
}

func TestRestoreEmptyIfRelease(t *testing.T) {
	dbtest.SQLiteOnly(t) // openholm restore
	a, _ := cmdApp(t, "dev")
	err := a.RunCommand(context.Background(), []string{"restore", "--last-premigrate", "--if-release", ""})
	if err == nil || err.Error() != "restore: empty --if-release" {
		t.Fatalf("err = %v, want the empty --if-release error", err)
	}
}

// bgServe is a serve command running in the background.
type bgServe struct {
	cancel context.CancelFunc
	done   chan error
	once   sync.Once
	err    error
}

// startServe runs serve on a until stop (or the end of the test).
func startServe(t *testing.T, a *App) *bgServe {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &bgServe{cancel: cancel, done: make(chan error, 1)}
	go func() { s.done <- a.RunCommand(ctx, []string{"serve"}) }()
	t.Cleanup(func() { s.wait() })
	return s
}

func (s *bgServe) wait() error {
	s.once.Do(func() {
		s.cancel()
		s.err = <-s.done
	})
	return s.err
}

// stop ends the serve and fails t when it returned an error.
func (s *bgServe) stop(t *testing.T) {
	t.Helper()
	if err := s.wait(); err != nil {
		t.Errorf("serve: %v", err)
	}
}

// waitCopies waits until n copies are registered as live on a's database; a serve that ends meanwhile fails t.
func waitCopies(t *testing.T, a *App, n int, servers ...*bgServe) []instances.Instance {
	t.Helper()
	reg := instances.New(a.db, a.now)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		for i, s := range servers {
			select {
			case err := <-s.done:
				s.once.Do(func() { s.err = err }) // so the cleanup's wait does not wait for it again
				t.Fatalf("serve %d ended: %v", i+1, err)
			default:
			}
		}
		live, err := reg.Live(context.Background()) // fails until the first serve migrated
		if err == nil && len(live) == n {
			return live
		}
		if time.Now().After(deadline) {
			t.Fatalf("live copies = %+v (%v), want %d", live, err, n)
		}
	}
}

// Two servers overlap during our deploy: the second takes the lock shared beside the first; each registers
// and removes its row when it stops.
func TestTwoServesShareLockSQLite(t *testing.T) {
	dbtest.SQLiteOnly(t) // the data dir lock is SQLite's
	cfg := testConfig(t)
	cfg.Release = "R1"
	a := openApp(t, cfg, t0, helloV1())
	b := openApp(t, cfg, t0, helloV1())
	sa := startServe(t, a)
	waitCopies(t, a, 1, sa)
	sb := startServe(t, b)
	live := waitCopies(t, a, 2, sa, sb)
	if live[0].Release != "R1" || live[0].Versions["hello"] != 1 || live[0].Versions["core"] == 0 {
		t.Errorf("instance = %+v", live[0])
	}
	// Nothing may take the data dir alone beside them.
	if l, err := a.lockData(true); !errors.Is(err, errLocked) {
		if l != nil {
			l.Close()
		}
		t.Errorf("exclusive lock beside two servers: err = %v, want errLocked", err)
	}
	sb.stop(t)
	waitCopies(t, a, 1)
	sa.stop(t)
	waitCopies(t, a, 0)
}

// On Postgres two servers on one database register side by side, and no data dir lock file is made.
func TestTwoServesOnPostgres(t *testing.T) {
	if !dbtest.Postgres() {
		t.Skip("Postgres only (make test-pg)")
	}
	cfg := testConfig(t)
	a := openApp(t, cfg, t0, helloV1())
	b := openApp(t, cfg, t0, helloV1()) // the same test schema: the same db path
	sa := startServe(t, a)
	waitCopies(t, a, 1, sa)
	sb := startServe(t, b)
	waitCopies(t, a, 2, sa, sb)
	if _, err := os.Stat(filepath.Join(cfg.DataDir, lockFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s on Postgres: %v, want none", lockFile, err)
	}
	sa.stop(t)
	sb.stop(t)
	waitCopies(t, a, 0)
}

// On Postgres a command that needs the database to itself refuses while a copy is live; the others run beside it.
func TestExclusiveCommandRefusesWithLiveCopy(t *testing.T) {
	if !dbtest.Postgres() {
		t.Skip("Postgres only (make test-pg)")
	}
	ctx := context.Background()
	a, _ := cmdApp(t, "dev")
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	clk := func() time.Time { return a.now() }
	one, err := instances.New(a.db, clk).Start(ctx, "R0", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = a.RunCommand(ctx, []string{"module", "purge", "gone", "--yes"})
	want := "module purge: 1 Openholm copies are running on this database (" + one + "); stop them first"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}
	two, err := instances.New(a.db, clk).Start(ctx, "R0", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = a.RunCommand(ctx, []string{"media", "migrate", "--to", "s3"})
	ids := []string{one, two}
	slices.Sort(ids) // both started at t0: by id
	want = "media migrate: 2 Openholm copies are running on this database (" + strings.Join(ids, ", ") + "); stop them first"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}
	// Beside live copies: a shared command, and migrate (expand/contract).
	if err := a.RunCommand(ctx, []string{"site", "create", "--name", "x", "--host", "x.localhost", "--locale", "en", "--theme", "t"}); err != nil {
		t.Fatal(err)
	}
	if err := a.RunCommand(ctx, []string{"migrate"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.cfg.DataDir, lockFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s on Postgres: %v, want none", lockFile, err)
	}
	// Once they are dead the refusal is gone.
	a.now = func() time.Time { return t0.Add(instances.DeadAfter) }
	err = a.RunCommand(ctx, []string{"module", "purge", "gone", "--yes"})
	if err != nil && strings.Contains(err.Error(), "openholm copies are running") {
		t.Errorf("err = %v after the copies died", err)
	}
}

// crashedCopy enters a copy that died a moment ago (its row still looks live) holding a running job row, as a crash
// leaves them.
func crashedCopy(t *testing.T, a *App) {
	t.Helper()
	ctx := context.Background()
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	at := a.now().UTC().Format("2006-01-02T15:04:05Z")
	if _, err := a.db.ExecContext(ctx, `INSERT INTO core_instances (id, release, hostname, started_at, seen_at)
		VALUES ('crashed', 'R1', 'h', ?, ?)`, at, at); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.ExecContext(ctx, `INSERT INTO core_jobs (name, site_id, payload, status, attempts, run_at, started_at,
		created_at, instance_id) VALUES ('core.jobs_cleanup', 0, '{}', 'running', 1, ?, ?, ?, 'crashed')`, at, at, at); err != nil {
		t.Fatal(err)
	}
}

// crashedRows counts the rows the crashed copy still holds: its register row and its running job rows.
func crashedRows(t *testing.T, a *App) (instances, running int) {
	t.Helper()
	ctx := context.Background()
	if err := a.db.QueryRowContext(ctx, `SELECT count(*) FROM core_instances WHERE id = 'crashed'`).Scan(&instances); err != nil {
		t.Fatal(err)
	}
	if err := a.db.QueryRowContext(ctx, `SELECT count(*) FROM core_jobs WHERE status = 'running' AND instance_id = 'crashed'`).
		Scan(&running); err != nil {
		t.Fatal(err)
	}
	return instances, running
}

// A server restarted right after a crash takes the data dir lock alone: no other server runs, so the crashed copy's
// row goes and its running rows are queued again at the start, as before the register of copies, not a sweep later.
func TestServeAloneForgetsCrashedCopy(t *testing.T) {
	dbtest.SQLiteOnly(t) // the data dir lock is SQLite's
	cfg := testConfig(t)
	cfg.Release = "R1"
	a := openApp(t, cfg, t0, helloV1())
	crashedCopy(t, a)
	s := startServe(t, a)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		n, running := crashedRows(t, a)
		if n == 0 && running == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("crashed copy: %d register rows, %d running rows; want none", n, running)
		}
	}
	s.stop(t)
}

// Beside another server (the lock shared) a starting server leaves the other copies' rows alone: they may be live.
func TestServeBesideKeepsOtherCopies(t *testing.T) {
	dbtest.SQLiteOnly(t) // the data dir lock is SQLite's
	cfg := testConfig(t)
	cfg.Release = "R1"
	a := openApp(t, cfg, t0, helloV1())
	crashedCopy(t, a)
	other, err := a.lockData(false) // another server holds the lock shared
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	s := startServe(t, a)
	waitCopies(t, a, 2, s)
	if n, running := crashedRows(t, a); n != 1 || running != 1 {
		t.Errorf("the other copy: %d register rows, %d running rows; want both kept", n, running)
	}
	s.stop(t)
}
