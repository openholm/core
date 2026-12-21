package app

import (
	"context"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/config"
	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
)

// oldSchemaDir returns a data dir whose database is at an early core schema (00001-00004)
// with one site on host.
func oldSchemaDir(t *testing.T, host string) string {
	t.Helper()
	dbtest.SQLiteOnly(t) // the SQLite migrations of that schema
	ctx := context.Background()
	dir := t.TempDir()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(dir, "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	old := fstest.MapFS{}
	names, _ := fs.Glob(coremig.FS, "sqlite/*.sql")
	for _, n := range names {
		if path.Base(n) < "00005" {
			data, _ := fs.ReadFile(coremig.FS, n)
			old[n] = &fstest.MapFile{Data: data}
		}
	}
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: old}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO core_sites (id, name, default_locale, theme, created_at) VALUES (1, 'a', 'en', 't', 'x')`,
		`INSERT INTO core_site_hosts (host, site_id) VALUES ('` + host + `', 1)`,
	} {
		if _, err := b.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestNewOnOlderSchema starts the app on that early schema: New must not touch columns added later,
// and Migrate brings the database to the latest version.
func TestNewOnOlderSchema(t *testing.T) {
	quietLogs(t)
	ctx := context.Background()
	dir := oldSchemaDir(t, "a.localhost")
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: dir, AdminHost: "admin.localhost"}
	a, err := New(ctx, cfg, &helloMod{}, testdataTheme())
	if err != nil {
		t.Fatalf("New on the old schema: %v", err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := a.Sites().ByHost(ctx, "a.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if s.PrimaryHost != "a.localhost" || len(s.Locales) != 1 || s.Locales[0].Code != "en" {
		t.Errorf("site after migrate = %+v", s)
	}
}

// TestAdminHostClashOnOlderSchema keeps the admin-host check working before the migrations ran.
func TestAdminHostClashOnOlderSchema(t *testing.T) {
	quietLogs(t)
	dir := oldSchemaDir(t, "clash.localhost")
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: dir, AdminHost: "Clash.Localhost"}
	a, err := New(context.Background(), cfg, &helloMod{})
	if err == nil {
		a.Close()
		t.Fatal("New succeeded")
	}
	if want := `admin host "clash.localhost" belongs to site 1`; !strings.Contains(err.Error(), want) {
		t.Errorf("err = %q, want %q", err, want)
	}
}
