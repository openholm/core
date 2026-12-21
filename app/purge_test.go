package app

import (
	"bytes"
	"context"
	"database/sql"
	"strings"
	"testing"

	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
)

// purgeApp is a migrated App with hello in the build and the leftovers of a removed module "gone":
// its tables, its migration record, a look-alike table of another module, and per-site switches.
func purgeApp(t *testing.T) (*App, *bytes.Buffer) {
	t.Helper()
	a, out := cmdApp(t, "dev")
	ctx := context.Background()
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := createSite(t, a, "p.localhost", "t")
	for _, q := range []string{
		"CREATE TABLE gone_posts (x INTEGER)",
		"CREATE TABLE gone_tags (x INTEGER)",
		"CREATE TABLE gonex_posts (x INTEGER)", // another module: prefix must be gone_
		"CREATE TABLE openholm_migrations_gone (version_id INTEGER)",
		"INSERT INTO gone_posts VALUES (1)",
	} {
		if _, err := a.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []string{"gone", "hello"} {
		if _, err := a.db.Exec(`INSERT INTO core_site_modules (site_id, module, enabled, updated_at) VALUES (?, ?, FALSE, 'x')`, s.ID, m); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	return a, out
}

func siteModuleRows(t *testing.T, a *App, name string) int {
	t.Helper()
	var n int
	if err := a.db.QueryRow("SELECT count(*) FROM core_site_modules WHERE module = ?", name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPurgeRefusesBuiltModule(t *testing.T) {
	a, _ := purgeApp(t)
	err := runCmd(a, "hello\n", "module", "purge", "hello", "--yes")
	if err == nil || !strings.Contains(err.Error(), "in the build") {
		t.Fatalf("err = %v, want a refusal naming the build", err)
	}
	if !hasTable(t, a, "hello_t") || siteModuleRows(t, a, "hello") != 1 {
		t.Error("built module data was touched")
	}
	if len(globBackups(t, a, "manual")) != 0 {
		t.Error("backup taken for a refused purge")
	}
}

func TestPurgeRefusesReservedNames(t *testing.T) {
	a, _ := purgeApp(t)
	for _, n := range []string{"core", "openholm", "sqlite"} {
		if err := runCmd(a, "", "module", "purge", n, "--yes"); err == nil {
			t.Errorf("purge %q: want refusal", n)
		}
	}
	if !hasTable(t, a, "core_sites") {
		t.Error("core table dropped")
	}
}

func TestPurgeDropsTablesAfterBackup(t *testing.T) {
	a, out := purgeApp(t)
	if err := runCmd(a, "gone\n", "module", "purge", "gone"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"gone_posts", "gone_tags", "openholm_migrations_gone"} {
		if hasTable(t, a, n) {
			t.Errorf("table %s still exists", n)
		}
	}
	if !hasTable(t, a, "gonex_posts") || !hasTable(t, a, "hello_t") {
		t.Error("a table of another module was dropped")
	}
	if siteModuleRows(t, a, "gone") != 0 || siteModuleRows(t, a, "hello") != 1 {
		t.Error("core_site_modules rows wrong after purge")
	}
	if !dbtest.Postgres() { // Postgres takes no backup (TestModulePurgeWarnsNoBackupOnPostgres)
		files := globBackups(t, a, "manual")
		if len(files) != 1 {
			t.Fatalf("backups = %v, want 1", files)
		}
		// The backup still holds the table and its row.
		bdb, err := sql.Open("sqlite", files[0])
		if err != nil {
			t.Fatal(err)
		}
		defer bdb.Close()
		var rows int
		if err := bdb.QueryRow("SELECT count(*) FROM gone_posts").Scan(&rows); err != nil || rows != 1 {
			t.Fatalf("backup gone_posts rows = %d, %v", rows, err)
		}
	}
	for _, want := range []string{"gone_posts", "gone_tags", "openholm_migrations_gone", "Type the module name to confirm:"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "gonex_posts") {
		t.Errorf("output lists the other module's table:\n%s", out.String())
	}
}

func TestPurgeYesSkipsPrompt(t *testing.T) {
	a, out := purgeApp(t)
	if err := runCmd(a, "", "module", "purge", "--yes", "gone"); err != nil {
		t.Fatal(err)
	}
	if hasTable(t, a, "gone_posts") {
		t.Error("table not dropped")
	}
	if strings.Contains(out.String(), "Type the module name") {
		t.Error("prompted despite --yes")
	}
}

func TestPurgeNothingToPurge(t *testing.T) {
	a, out := purgeApp(t)
	if err := runCmd(a, "", "module", "purge", "absent", "--yes"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "nothing to purge" {
		t.Errorf("output = %q", got)
	}
	if len(globBackups(t, a, "manual")) != 0 {
		t.Error("backup taken with nothing to purge")
	}
}

func TestPurgeConfirmationMismatchAborts(t *testing.T) {
	for _, in := range []string{"nope\n", "", "gon\n"} {
		a, _ := purgeApp(t)
		err := runCmd(a, in, "module", "purge", "gone")
		if err == nil {
			t.Fatalf("input %q: want an abort error", in)
		}
		for _, n := range []string{"gone_posts", "gone_tags", "openholm_migrations_gone"} {
			if !hasTable(t, a, n) {
				t.Errorf("input %q: table %s dropped", in, n)
			}
		}
		if siteModuleRows(t, a, "gone") != 1 {
			t.Errorf("input %q: site module rows deleted", in)
		}
	}
}

// A module whose name extends another's ("gone_more" vs "gone") keeps its tables while it is in the build.
func TestPurgeSparesBuiltModuleWithLongerName(t *testing.T) {
	a, _ := cmdApp(t, "dev")
	if err := a.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.built["hello_more"] = true
	if _, err := a.db.Exec("CREATE TABLE hello_more_t (x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("CREATE TABLE gone_t (x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	a.built["gone_more"] = true
	if _, err := a.db.Exec("CREATE TABLE gone_more_t (x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "module", "purge", "gone", "--yes"); err != nil {
		t.Fatal(err)
	}
	if hasTable(t, a, "gone_t") || !hasTable(t, a, "gone_more_t") {
		t.Error("gone_t must go, gone_more_t (built module) must stay")
	}
}

func countTables(t *testing.T, a *App) int {
	t.Helper()
	tables, err := db.Tables(context.Background(), a.db, "")
	if err != nil {
		t.Fatal(err)
	}
	return len(tables)
}

// Names that would reach core or migration tables by prefix are refused; nothing is dropped.
func TestPurgeNeverTouchesCoreTables(t *testing.T) {
	a, _ := purgeApp(t)
	before := countTables(t, a)
	for _, n := range []string{"core_media", "core_site", "core_", "openholm_x", "openholm_migrations", "sqlite_x", "Core", "gone-x", ""} {
		if err := runCmd(a, "", "module", "purge", n, "--yes"); err == nil {
			t.Errorf("purge %q: want refusal", n)
		}
	}
	if got := countTables(t, a); got != before {
		t.Errorf("tables = %d, want %d", got, before)
	}
	for _, n := range []string{"core_sites", "core_site_hosts", "core_site_modules", "core_media"} {
		if !hasTable(t, a, n) {
			t.Errorf("core table %s gone", n)
		}
	}
	if len(globBackups(t, a, "manual")) != 0 {
		t.Error("backup taken for a refused purge")
	}
}

// Defence in depth: whatever the name, moduleTables never offers a core, openholm or sqlite table.
func TestPurgeModuleTablesSkipsProtectedPrefixes(t *testing.T) {
	a, _ := purgeApp(t)
	for _, n := range []string{"core", "core_site", "openholm", "openholm_migrations", "sqlite"} {
		got, err := a.moduleTables(context.Background(), n)
		if err != nil {
			t.Fatal(err)
		}
		for _, tb := range got {
			if tb != "openholm_migrations_"+n {
				t.Errorf("moduleTables(%q) offers %q", n, tb)
			}
		}
	}
}

// Tables of the module may reference each other, whatever the drop order.
func TestPurgeDropsTablesWithForeignKeys(t *testing.T) {
	a, _ := purgeApp(t)
	for _, q := range []string{
		"CREATE TABLE gone_a (id INTEGER PRIMARY KEY)",
		"CREATE TABLE gone_b (a_id INTEGER REFERENCES gone_a(id))",
		"INSERT INTO gone_a VALUES (1)",
		"INSERT INTO gone_b VALUES (1)",
	} {
		if _, err := a.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := runCmd(a, "", "module", "purge", "gone", "--yes"); err != nil {
		t.Fatal(err)
	}
	if hasTable(t, a, "gone_a") || hasTable(t, a, "gone_b") {
		t.Error("tables not dropped")
	}
}

// A module with no tables but leftover switches: they go too, after a backup, and the output says so.
func TestPurgeRemovesSwitchesOfModuleWithoutTables(t *testing.T) {
	a, out := purgeApp(t)
	if _, err := a.db.Exec(`INSERT INTO core_site_modules (site_id, module, enabled, updated_at) VALUES (1, 'ghost', TRUE, 'x')`); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runCmd(a, "", "module", "purge", "ghost", "--yes"); err != nil {
		t.Fatal(err)
	}
	if siteModuleRows(t, a, "ghost") != 0 || siteModuleRows(t, a, "hello") != 1 {
		t.Error("switch rows wrong")
	}
	if !dbtest.Postgres() && len(globBackups(t, a, "manual")) != 1 { // Postgres takes no backup
		t.Error("want a backup")
	}
	if s := out.String(); strings.Contains(s, "nothing to purge") || !strings.Contains(s, "1 site switch") {
		t.Errorf("output = %q", s)
	}
}

// The module's job rows go with it: queued ones would only fail as "not defined", the rest is its history.
func TestPurgeDeletesModuleJobRows(t *testing.T) {
	a, out := purgeApp(t)
	for _, name := range []string{"gone.mail", "gone.mail", "gonex.mail", "gone_x.mail"} {
		if _, err := a.db.Exec(`INSERT INTO core_jobs (name, status, run_at, created_at) VALUES (?, 'done', 'x', 'x')`, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := runCmd(a, "", "module", "purge", "gone", "--yes"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"gone.mail": 0, "gonex.mail": 1, "gone_x.mail": 1} {
		if n := len(jobRows(t, a, name)); n != want {
			t.Errorf("%s rows = %d, want %d", name, n, want)
		}
	}
	if !strings.Contains(out.String(), "2 job rows") {
		t.Errorf("output does not count the job rows:\n%s", out.String())
	}

	// Job rows alone are something to purge.
	a, _ = purgeApp(t)
	if _, err := a.db.Exec(`INSERT INTO core_jobs (name, status, run_at, created_at) VALUES ('ghost.x', 'failed', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "module", "purge", "ghost", "--yes"); err != nil {
		t.Fatal(err)
	}
	if n := len(jobRows(t, a, "ghost.x")); n != 0 {
		t.Errorf("ghost.x rows = %d, want 0", n)
	}
}
