package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openholm.com/core/db/dbtest"
	"openholm.com/core/jobs"
	"openholm.com/core/site"
)

const (
	wantNoBackups   = "backups: use your database provider's backups (openholm backup works on SQLite only)"
	wantNoBackupMsg = "no backup is taken on PostgreSQL"
)

// pgOnly skips t on SQLite: these gates exist on Postgres only (make test-pg).
func pgOnly(t *testing.T) {
	t.Helper()
	if !dbtest.Postgres() {
		t.Skip("Postgres only")
	}
}

// gatesApp opens an unmigrated App with a module that migrates on both SQLite and Postgres.
func gatesApp(t *testing.T) *App {
	t.Helper()
	a := openApp(t, testConfig(t), t0, helloV1())
	a.stdout = &bytes.Buffer{}
	return a
}

// noBackupsDir fails t when a.backupsDir exists: nothing on Postgres may write a backup or a migration record.
func noBackupsDir(t *testing.T, a *App) {
	t.Helper()
	if _, err := os.Stat(a.backupsDir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("backups dir %s: stat err = %v, want it absent", a.backupsDir(), err)
	}
}

func TestBackupRefusedOnPostgres(t *testing.T) {
	pgOnly(t)
	for _, args := range [][]string{
		{"backup"},
		{"restore", "some.db"},
		{"restore", "--last-premigrate"},
		{"restore", "--last-premigrate", "--dry-run"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a := gatesApp(t)
			err := a.RunCommand(context.Background(), args)
			if err == nil || err.Error() != wantNoBackups {
				t.Fatalf("err = %v, want %q", err, wantNoBackups)
			}
			noBackupsDir(t, a)
			if _, err := os.Stat(filepath.Join(a.cfg.DataDir, lockFile)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("lock file taken before the refusal: %v", err)
			}
		})
	}
}

func TestNoDailyBackupJobOnPostgres(t *testing.T) {
	pgOnly(t)
	a := gatesApp(t)
	// Define fails on a name that is defined already: nil means the core did not define the daily backup.
	err := a.jobs.Define(jobs.Def{Name: jobBackup, Module: "core", Run: a.backupJob})
	if err != nil {
		t.Fatalf("core.backup is defined on Postgres: %v", err)
	}
}

func TestMigrateNoPremigrateOnPostgres(t *testing.T) {
	pgOnly(t)
	a := gatesApp(t)
	if err := a.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v := version(t, a, "hello"); v != 1 {
		t.Errorf("hello version = %d, want 1", v)
	}
	noBackupsDir(t, a)
}

func TestSiteDeleteWarnsNoBackupOnPostgres(t *testing.T) {
	pgOnly(t)
	a, out, _ := newApp(t)
	ctx := context.Background()
	var ids []int64
	for _, n := range []string{"keep", "doomed"} {
		s, err := a.Sites().Create(ctx, site.CreateInput{Name: n, Host: n + ".localhost", DefaultLocale: "en", Theme: "t"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, s.ID)
	}
	out.Reset()
	if err := runCmd(a, "doomed\n", "site", "delete", "--site", fmt.Sprint(ids[1])); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := out.String()
	if !strings.Contains(got, wantNoBackupMsg) || strings.Contains(got, "backup: ") {
		t.Errorf("output = %q, want the no-backup sentence and no backup file", got)
	}
	if strings.Index(got, wantNoBackupMsg) > strings.Index(got, "Type the site name to confirm:") {
		t.Errorf("the no-backup sentence comes after the prompt:\n%s", got)
	}
	noBackupsDir(t, a)
}

func TestModulePurgeWarnsNoBackupOnPostgres(t *testing.T) {
	pgOnly(t)
	a, out, _ := newApp(t)
	if _, err := a.db.Exec(`CREATE TABLE gone_posts (id integer PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "module", "purge", "gone", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := out.String()
	if !strings.Contains(got, wantNoBackupMsg) || strings.Contains(got, "backup: ") {
		t.Errorf("output = %q, want the no-backup sentence and no backup file", got)
	}
	noBackupsDir(t, a)
}
