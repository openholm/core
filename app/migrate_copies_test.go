package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"openholm.com/core/db/dbtest"
	"openholm.com/core/instances"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
)

// coreLatest is the newest core migration version of this build.
func coreLatest(t *testing.T) int64 {
	t.Helper()
	names, err := fs.Glob(coremig.FS, "sqlite/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var latest int64
	for _, n := range names {
		v, err := strconv.ParseInt(strings.SplitN(path.Base(n), "_", 2)[0], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		latest = max(latest, v)
	}
	return latest
}

// newerCore is the core migrations of a newer build: this build's plus one more file holding body (both dialects).
func newerCore(t *testing.T, body string) fs.FS {
	t.Helper()
	out := fstest.MapFS{}
	err := fs.WalkDir(coremig.FS, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(coremig.FS, p)
		out[p] = &fstest.MapFile{Data: b}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("%05d_next.sql", coreLatest(t)+1)
	out["sqlite/"+name] = &fstest.MapFile{Data: []byte(body)}
	out["postgres/"+name] = &fstest.MapFile{Data: []byte(body)}
	return out
}

// migrateNewer migrates a's database as a newer build would: core with one more file, and a's modules.
func migrateNewer(t *testing.T, a *App, body string) {
	t.Helper()
	sets := append([]migrate.Set{{Owner: "core", FS: newerCore(t, body)}}, a.migrations...)
	if err := migrate.Up(context.Background(), a.db, sets); err != nil {
		t.Fatal(err)
	}
}

// serveOnce runs serve when it is expected to refuse: bounded, since a serve that starts runs until its context ends.
func serveOnce(t *testing.T, a *App) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return a.RunCommand(ctx, []string{"serve"})
}

// An older build starts on a schema whose newer migrations only expanded it: it serves and saves.
func TestOldBuildRunsOnExpandOnlySchema(t *testing.T) {
	a, _ := cmdApp(t, "R1")
	migrateNewer(t, a, "-- +goose Up\nALTER TABLE core_sites ADD COLUMN extra TEXT;\n")
	s := startServe(t, a)
	live := waitCopies(t, a, 1, s)
	if live[0].Versions["core"] != coreLatest(t) {
		t.Errorf("registered versions = %v, want core %d", live[0].Versions, coreLatest(t))
	}
	if err := a.RunCommand(context.Background(), []string{"site", "create", "--name", "x", "--host", "x.localhost",
		"--locale", "en", "--theme", "t"}); err != nil {
		t.Fatal(err)
	}
	if n := countSites(t, a); n != 1 {
		t.Errorf("sites = %d, want 1", n)
	}
	s.stop(t)
	if v := version(t, a, "core"); v != coreLatest(t)+1 {
		t.Errorf("Version(core) = %d, want %d (the newer schema stays)", v, coreLatest(t)+1)
	}
}

// A newer migration marked contract keeps an older build from starting.
func TestOldBuildRefusesContract(t *testing.T) {
	a, _ := cmdApp(t, "R1")
	migrateNewer(t, a, migrate.ContractMark+"\n-- +goose Up\nCREATE TABLE core_next (x INTEGER);\n")
	err := serveOnce(t, a)
	want := fmt.Sprintf(`database schema for "core" is at version %d, this build knows up to %d; deploy a newer build or restore a backup (a newer release made a breaking change)`,
		coreLatest(t)+1, coreLatest(t))
	if !errors.Is(err, ErrSchemaNewer) || err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}
	// The command path refuses the same way.
	if err := a.RunCommand(context.Background(), []string{"migrate"}); err == nil || err.Error() != want {
		t.Fatalf("migrate: err = %v\nwant %s", err, want)
	}
}

// helloV2Contract is hello v2 whose 00002 is a contract migration.
func helloV2Contract() migMod {
	m := helloV2()
	for _, d := range []string{"sqlite", "postgres"} {
		m.files[d+"/00002_v2.sql"] = &fstest.MapFile{Data: []byte(migrate.ContractMark +
			"\n-- +goose Up\nCREATE TABLE hello_v2 (x INTEGER);\n")}
	}
	return m
}

// A pending contract migration is refused while a copy of an older release runs, on both paths (openholm migrate and
// the start of serve); --force applies it.
func TestContractRefusedWhileOlderLive(t *testing.T) {
	if !dbtest.Postgres() {
		t.Skip("Postgres only (make test-pg): on SQLite a running server refuses every pending migration")
	}
	ctx := context.Background()
	cfg := testConfig(t)
	old := openApp(t, cfg, t0, helloV1())
	if err := old.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	clk := func() time.Time { return t0 }
	// A copy whose build has no hello module is not in the way.
	if _, err := instances.New(old.db, clk).Start(ctx, "R0", map[string]int64{"core": coreLatest(t)}); err != nil {
		t.Fatal(err)
	}
	id, err := instances.New(old.db, clk).Start(ctx, "R1", map[string]int64{"core": coreLatest(t), "hello": 1})
	if err != nil {
		t.Fatal(err)
	}

	b := openApp(t, cfg, t0, helloV2Contract())
	want := "migrate: hello 2 breaks release R1 still running on copies " + id + "; roll those out first, or pass --force"
	if err := b.RunCommand(ctx, []string{"migrate"}); err == nil || err.Error() != want {
		t.Fatalf("migrate: err = %v\nwant %s", err, want)
	}
	if err := serveOnce(t, b); err == nil || err.Error() != want {
		t.Fatalf("serve: err = %v\nwant %s", err, want)
	}
	if v := version(t, b, "hello"); v != 1 {
		t.Fatalf("Version(hello) = %d, want 1 (refused)", v)
	}
	if err := b.RunCommand(ctx, []string{"migrate", "--force"}); err != nil {
		t.Fatal(err)
	}
	if v := version(t, b, "hello"); v != 2 {
		t.Errorf("Version(hello) = %d, want 2 after --force", v)
	}
}

// slowV1 makes slow_t; slowV2 adds a file that writes a row and then takes a while, so two starters overlap inside it
// if nothing orders them, and each writes its row.
func slowV1() migMod {
	return migMod{"slow", dialects(map[string]string{"00001_t.sql": "CREATE TABLE slow_t (x INTEGER);"})}
}

func slowV2() migMod {
	m := slowV1()
	for _, d := range []string{"sqlite", "postgres"} {
		m.files[d+"/00002_row.sql"] = sqlFile("INSERT INTO slow_t VALUES (2);\nSELECT pg_sleep(0.5);")
	}
	return m
}

// Two copies starting at once on Postgres migrate once: the second waits for the migrate lock, then finds nothing
// pending.
func TestTwoStartersMigrateOnce(t *testing.T) {
	if !dbtest.Postgres() {
		t.Skip("Postgres only (make test-pg): on SQLite the data dir lock lets one server migrate")
	}
	cfg := testConfig(t)
	// The previous release migrated (and stays open: on test-mode Postgres the last Close drops the schema).
	if err := openApp(t, cfg, t0, slowV1()).Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := openApp(t, cfg, t0, slowV2())
	b := openApp(t, cfg, t0, slowV2())
	sa, sb := startServe(t, a), startServe(t, b)
	waitCopies(t, a, 2, sa, sb)
	for _, q := range []string{"SELECT count(*) FROM slow_t", "SELECT count(*) FROM openholm_migrations_slow WHERE version_id = 2"} {
		var n int
		if err := a.db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("%s = %d, want 1 (slow 2 applied once)", q, n)
		}
	}
	sa.stop(t)
	sb.stop(t)
}

// openholm migrate --status prints each owner's versions and exits 10 while anything is pending; it never migrates, runs
// beside a server and tells no server about a change.
func TestMigrateStatusExitCode(t *testing.T) {
	ctx := context.Background()
	a, out := cmdApp(t, "dev")
	var errb bytes.Buffer
	a.stderr = &errb
	latest := coreLatest(t)
	var server *dataLock
	if !dbtest.Postgres() {
		var err error
		if server, err = a.lockData(false); err != nil {
			t.Fatal(err)
		}
	}
	err := a.RunCommand(ctx, []string{"migrate", "--status"})
	var code exitCode
	if !errors.As(err, &code) || code != 10 {
		t.Fatalf("err = %v, want exit code 10", err)
	}
	if want := fmt.Sprintf("core 0 %d\nhello 0 1\n", latest); out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
	if hasTable(t, a, "openholm_migrations_hello") || hasTable(t, a, "core_sites") {
		t.Error("--status migrated")
	}
	if errb.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", errb.String())
	}
	if server != nil {
		server.Close()
	}

	if err := a.RunCommand(ctx, []string{"migrate"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := a.RunCommand(ctx, []string{"migrate", "--status"}); err != nil {
		t.Fatalf("status after migrate: %v", err)
	}
	if want := fmt.Sprintf("core %d %d\nhello 1 1\n", latest, latest); out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
	if err := a.RunCommand(ctx, []string{"migrate", "--bogus"}); err == nil {
		t.Error("want an error for an unknown flag")
	}
}

// With OPENHOLM_MIGRATE_ON_START off serve migrates nothing and refuses pending migrations; after openholm migrate it starts.
func TestServeNoMigrateOnStart(t *testing.T) {
	cfg := testConfig(t)
	cfg.Database.MigrateOnStart = false
	a := openApp(t, cfg, t0, helloV1())
	if err := serveOnce(t, a); err == nil || err.Error() != "migrations are pending; run openholm migrate first" {
		t.Fatalf("err = %v, want the pending refusal", err)
	}
	if hasTable(t, a, "core_sites") || hasTable(t, a, "hello_t") {
		t.Fatal("serve migrated")
	}
	if err := a.RunCommand(context.Background(), []string{"migrate"}); err != nil {
		t.Fatal(err)
	}
	s := startServe(t, a)
	waitCopies(t, a, 1, s)
	s.stop(t)
}

// On SQLite a server with pending migrations beside a running one refuses and changes nothing.
func TestServePendingBesideRunningServe(t *testing.T) {
	dbtest.SQLiteOnly(t) // the data dir lock; Postgres migrates beside live copies
	cfg := testConfig(t)
	a := openApp(t, cfg, t0, helloV1())
	s := startServe(t, a)
	waitCopies(t, a, 1, s)
	b := openApp(t, cfg, t0, helloV2())
	err := serveOnce(t, b)
	want := "migrations are pending and another Openholm server is running on this data dir; stop it to migrate, or run openholm migrate after it stops"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}
	if v := version(t, a, "hello"); v != 1 {
		t.Errorf("Version(hello) = %d, want 1", v)
	}
	if n := len(premigrateFiles(t, cfg)); n != 1 { // the first serve's
		t.Errorf("premigrate backups = %d, want 1", n)
	}
	s.stop(t)
}

// openholm migrate that applies something tells the servers (a flush row); with nothing pending it wrote nothing and
// appends none. The next command of the same process appends its own again.
func TestMigrateNothingPendingNoFlush(t *testing.T) {
	ctx := context.Background()
	a, _ := cmdApp(t, "dev")
	if err := a.RunCommand(ctx, []string{"migrate"}); err != nil {
		t.Fatal(err)
	}
	if n := flushRows(t, a); n != 1 {
		t.Fatalf("flush rows after the first migrate = %d, want 1", n)
	}
	if err := a.RunCommand(ctx, []string{"migrate"}); err != nil {
		t.Fatal(err)
	}
	if n := flushRows(t, a); n != 1 {
		t.Errorf("flush rows after a migrate with nothing pending = %d, want 1", n)
	}
	if err := a.RunCommand(ctx, []string{"site", "create", "--name", "t", "--host", "t.localhost", "--locale", "en",
		"--theme", "t"}); err != nil {
		t.Fatal(err)
	}
	if n := flushRows(t, a); n != 2 {
		t.Errorf("flush rows after site create = %d, want 2", n)
	}
}
