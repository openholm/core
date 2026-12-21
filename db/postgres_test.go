package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/uptrace/bun"
)

// The tests in this file need Postgres: make test-pg sets OPENHOLM_TEST_POSTGRES_URL. Without it they skip.

func needPostgres(t *testing.T) string {
	t.Helper()
	u := testPostgresURL()
	if u == "" {
		t.Skip("needs OPENHOLM_TEST_POSTGRES_URL (make test-pg)")
	}
	return u
}

// newPGDB opens a fresh test schema the way every test with an empty URL gets one under make test-pg.
func newPGDB(t *testing.T) *bun.DB {
	t.Helper()
	needPostgres(t)
	d, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if DialectOf(d) != Postgres {
		t.Fatal("test mode did not open Postgres")
	}
	return d
}

// pgAdmin connects to the test server as its superuser, outside any test schema.
func pgAdmin(t *testing.T) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(context.Background(), needPostgres(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}

func randName(t *testing.T, prefix string) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return prefix + hex.EncodeToString(b)
}

func schemaExists(t *testing.T, admin *pgx.Conn, name string) bool {
	t.Helper()
	var ok bool
	if err := admin.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)`, name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func currentSchema(t *testing.T, d bun.IDB) string {
	t.Helper()
	var s sql.NullString
	if err := d.QueryRowContext(context.Background(), `SELECT current_schema()`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s.String
}

func TestOpenTestModeSchema(t *testing.T) {
	needPostgres(t)
	ctx := context.Background()
	admin := pgAdmin(t)
	d, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	schema := currentSchema(t, d)
	if !strings.HasPrefix(schema, "t_") {
		t.Errorf("test schema = %q, want t_<hex>", schema)
	}
	if n := d.DB.Stats().MaxOpenConnections; n != 4 {
		t.Errorf("MaxOpenConnections = %d, want 4 in test mode", n)
	}
	if _, err := d.ExecContext(ctx, `CREATE TABLE kept (id BIGINT)`); err != nil {
		t.Fatal(err)
	}
	if !schemaExists(t, admin, schema) {
		t.Fatalf("schema %s missing while open", schema)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if schemaExists(t, admin, schema) {
		t.Errorf("schema %s left after Close", schema)
	}
}

// Handles opened on one Path share their schema, as two handles of one SQLite file share the file; the last Close
// drops it. Another Path gets a schema of its own.
func TestOpenTestModeSharesPath(t *testing.T) {
	needPostgres(t)
	ctx := context.Background()
	admin := pgAdmin(t)
	path := filepath.Join(t.TempDir(), "openholm.db")
	open := func(p string) *bun.DB {
		d, err := Open(ctx, Options{Path: p})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	a, b, other := open(path), open(path), open(filepath.Join(t.TempDir(), "openholm.db"))
	defer other.Close()
	schema := currentSchema(t, a)
	if got := currentSchema(t, b); got != schema {
		t.Fatalf("second handle schema = %q, want %q", got, schema)
	}
	if got := currentSchema(t, other); got == schema {
		t.Fatalf("another path shares schema %q", got)
	}
	if _, err := a.ExecContext(ctx, `CREATE TABLE kept (id BIGINT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ExecContext(ctx, `INSERT INTO kept VALUES (1)`); err != nil {
		t.Fatalf("second handle does not see the table: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if !schemaExists(t, admin, schema) {
		t.Fatalf("schema %s dropped while a handle is open", schema)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if schemaExists(t, admin, schema) {
		t.Errorf("schema %s left after the last Close", schema)
	}
}

// Under make test-pgbouncer a test-mode handle goes through a transaction-mode pooler that drops the search_path
// startup parameter: it signs in as a role named after its schema, whose search_path ALTER ROLE set, as a client's
// installation behind Supavisor or PgBouncer does. Under make test-pg the startup parameter sets it.
func TestOpenTestModeSearchPathSource(t *testing.T) {
	d := newPGDB(t)
	var user, source string
	if err := d.QueryRowContext(context.Background(),
		`SELECT current_user::text, (SELECT source FROM pg_settings WHERE name = 'search_path')`).Scan(&user, &source); err != nil {
		t.Fatal(err)
	}
	schema := currentSchema(t, d)
	if testPoolerURL() == "" {
		if source != "client" {
			t.Errorf("search_path source = %q, want client (the startup parameter)", source)
		}
		return
	}
	if user != schema || source != "user" {
		t.Errorf("user %q, search_path source %q; want user %q and source user (ALTER ROLE … SET search_path)", user, source, schema)
	}
}

// roleURL is the test URL signed in as role.
func roleURL(t *testing.T, role string) string {
	t.Helper()
	u, err := url.Parse(needPostgres(t))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, "pw")
	return u.String()
}

// newRole creates a login role without CREATE on the database; it is dropped when the test ends.
func newRole(t *testing.T, admin *pgx.Conn) string {
	t.Helper()
	ctx := context.Background()
	role := randName(t, "t_role_")
	if _, err := admin.Exec(ctx, `CREATE ROLE `+role+` LOGIN PASSWORD 'pw'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(ctx, `DROP ROLE IF EXISTS `+role) })
	return role
}

func dropSchemaAtEnd(t *testing.T, admin *pgx.Conn, schema string) {
	t.Helper()
	t.Cleanup(func() { admin.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`) })
}

func TestOpenPostgresSchema(t *testing.T) {
	base := needPostgres(t)
	ctx := context.Background()
	admin := pgAdmin(t)

	t.Run("creates and uses the schema", func(t *testing.T) {
		schema := randName(t, "t_explicit_")
		dropSchemaAtEnd(t, admin, schema)
		for i := 0; i < 2; i++ { // the second open finds the schema there
			d, err := Open(ctx, Options{URL: base, Schema: schema, MaxConns: 3})
			if err != nil {
				t.Fatalf("open #%d: %v", i+1, err)
			}
			if got := currentSchema(t, d); got != schema {
				t.Errorf("current_schema = %q, want %q", got, schema)
			}
			if n := d.DB.Stats().MaxOpenConnections; n != 3 {
				t.Errorf("MaxOpenConnections = %d, want 3", n)
			}
			// Tables land in the schema without a qualifier.
			if _, err := d.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS here (id BIGINT)`); err != nil {
				t.Fatal(err)
			}
			d.Close()
		}
		if !schemaExists(t, admin, schema) {
			t.Error("an explicit schema must stay after Close")
		}
		var n int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = $1 AND tablename = 'here'`, schema).Scan(&n); err != nil || n != 1 {
			t.Errorf("table in schema: %d, %v", n, err)
		}
	})

	t.Run("existing schema without CREATE rights", func(t *testing.T) {
		role := newRole(t, admin)
		schema := randName(t, "t_given_")
		dropSchemaAtEnd(t, admin, schema)
		if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema+`; GRANT USAGE, CREATE ON SCHEMA `+schema+` TO `+role); err != nil {
			t.Fatal(err)
		}
		d, err := Open(ctx, Options{URL: roleURL(t, role), Schema: schema})
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer d.Close()
		if got := currentSchema(t, d); got != schema {
			t.Errorf("current_schema = %q, want %q", got, schema)
		}
	})

	t.Run("missing schema without CREATE rights", func(t *testing.T) {
		role := newRole(t, admin)
		schema := randName(t, "t_absent_")
		_, err := Open(ctx, Options{URL: roleURL(t, role), Schema: schema})
		if err == nil || !strings.Contains(err.Error(), "create schema") {
			t.Fatalf("err = %v, want the create schema failure", err)
		}
	})

	// Behind a transaction pooler the startup parameter may not reach the server: the role's own search_path rules.
	t.Run("role with a wrong search_path", func(t *testing.T) {
		role := newRole(t, admin)
		schema := randName(t, "t_wanted_")
		dropSchemaAtEnd(t, admin, schema)
		if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema+`; GRANT USAGE ON SCHEMA `+schema+` TO `+role+
			`; ALTER ROLE `+role+` SET search_path = public`); err != nil {
			t.Fatal(err)
		}
		o := Options{URL: roleURL(t, role), Schema: schema, MaxConns: 1}
		cfg, err := pgConfig(o)
		if err != nil {
			t.Fatal(err)
		}
		delete(cfg.RuntimeParams, "search_path") // what such a pooler does
		d, err := openPostgres(ctx, cfg, o, nil)
		if err == nil {
			d.Close()
			t.Fatal("want the current schema error")
		}
		want := `database: current schema is "public", want "` + schema + `" (behind a transaction pooler give Openholm ` +
			`its own role with ALTER ROLE … SET search_path = ` + schema + `)`
		if err.Error() != want {
			t.Errorf("err = %q\nwant  %q", err, want)
		}
	})
}

// Copies that start together race to create the schema: CREATE SCHEMA IF NOT EXISTS then fails with a unique
// violation on pg_namespace or duplicate_schema in all but one of them, and the others must carry on.
func TestOpenPostgresSchemaRace(t *testing.T) {
	base := needPostgres(t)
	ctx := context.Background()
	admin := pgAdmin(t)
	for round := 0; round < 5; round++ {
		schema := randName(t, "t_race_")
		dropSchemaAtEnd(t, admin, schema)
		const n = 8
		errs := make(chan error, n)
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			go func() {
				<-start
				d, err := Open(ctx, Options{URL: base, Schema: schema, MaxConns: 1})
				if err == nil {
					d.Close()
				}
				errs <- err
			}()
		}
		close(start)
		for i := 0; i < n; i++ {
			if err := <-errs; err != nil {
				t.Errorf("round %d: open: %v", round, err)
			}
		}
	}
}

func TestIsUniquePostgres(t *testing.T) {
	ctx := context.Background()
	d := newPGDB(t)
	for _, q := range []string{
		`CREATE TABLE person (id BIGINT PRIMARY KEY, email TEXT NOT NULL, doc_id TEXT NOT NULL, locale TEXT NOT NULL)`,
		`CREATE UNIQUE INDEX idx_person_email ON person (email)`,
		`CREATE UNIQUE INDEX idx_person_doc_locale ON person (doc_id, locale)`,
		`CREATE UNIQUE INDEX idx_person_email_ci ON person (lower(email), locale)`,
		`INSERT INTO person (id, email, doc_id, locale) VALUES (1, 'a@x', 'd1', 'en')`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("plain column", func(t *testing.T) {
		_, err := d.ExecContext(ctx, `INSERT INTO person (id, email, doc_id, locale) VALUES (2, 'a@x', 'd2', 'uk')`)
		if err == nil {
			t.Fatal("want unique violation")
		}
		for _, on := range []string{"", "email", "person.email", "idx_person_email"} {
			if !IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = false, want true", on)
			}
		}
		for _, on := range []string{"other", "mail", "doc_id", "idx_person_email_ci", "other.email"} {
			if IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = true, want false", on)
			}
		}
		if IsForeignKey(err) {
			t.Error("IsForeignKey = true for a unique violation")
		}
	})

	// The call sites pass a column of a composite index: it is read from the error's Detail "Key (doc_id, locale)=…".
	t.Run("composite columns", func(t *testing.T) {
		_, err := d.ExecContext(ctx, `INSERT INTO person (id, email, doc_id, locale) VALUES (3, 'b@x', 'd1', 'en')`)
		if err == nil {
			t.Fatal("want unique violation")
		}
		for _, on := range []string{"", "doc_id", "locale", "person.locale", "idx_person_doc_locale"} {
			if !IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = false, want true", on)
			}
		}
		for _, on := range []string{"email", "doc", "d1"} {
			if IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = true, want false", on)
			}
		}
	})

	t.Run("primary key", func(t *testing.T) {
		_, err := d.ExecContext(ctx, `INSERT INTO person (id, email, doc_id, locale) VALUES (1, 'c@x', 'd3', 'de')`)
		if err == nil {
			t.Fatal("want unique violation")
		}
		if !IsUnique(err, "") || !IsUnique(err, "id") || !IsUnique(err, "person_pkey") {
			t.Error("primary key violation not recognised")
		}
	})

	// An index on lower(col) (SQLite's COLLATE NOCASE on Postgres) matches its name and the column inside.
	t.Run("expression index", func(t *testing.T) {
		if _, err := d.ExecContext(ctx, `DROP INDEX idx_person_email`); err != nil {
			t.Fatal(err)
		}
		_, err := d.ExecContext(ctx, `INSERT INTO person (id, email, doc_id, locale) VALUES (4, 'A@X', 'd4', 'en')`)
		if err == nil {
			t.Fatal("want unique violation")
		}
		for _, on := range []string{"", "idx_person_email_ci", "email", "locale"} {
			if !IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = false, want true", on)
			}
		}
		for _, on := range []string{"other", "lower", "doc_id"} {
			if IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = true, want false", on)
			}
		}
	})

	t.Run("unrelated errors", func(t *testing.T) {
		if IsUnique(nil, "") || IsUnique(errors.New(`duplicate key value violates unique constraint "x"`), "") {
			t.Error("non-driver errors must not match")
		}
		_, err := d.ExecContext(ctx, `SELECT * FROM missing_table`)
		if err == nil || IsUnique(err, "") || IsForeignKey(err) {
			t.Errorf("an undefined table error matched: %v", err)
		}
	})
}

func TestIsForeignKeyPostgres(t *testing.T) {
	ctx := context.Background()
	d := newPGDB(t)
	for _, q := range []string{
		`CREATE TABLE parent (id BIGINT PRIMARY KEY)`,
		`CREATE TABLE child (id BIGINT PRIMARY KEY, parent_id BIGINT NOT NULL REFERENCES parent(id))`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	_, err := d.ExecContext(ctx, `INSERT INTO child (id, parent_id) VALUES (1, 99)`)
	if err == nil {
		t.Fatal("want foreign key violation")
	}
	if !IsForeignKey(err) {
		t.Error("IsForeignKey = false, want true")
	}
	if IsUnique(err, "") {
		t.Error("IsUnique = true for a foreign key violation")
	}
}

// SyncIdentity moves the sequence past rows written with explicit ids, and never back.
func TestSyncIdentityPostgres(t *testing.T) {
	ctx := context.Background()
	d := newPGDB(t)
	next := func() (id int64) {
		t.Helper()
		if err := d.QueryRowContext(ctx, `INSERT INTO items DEFAULT VALUES RETURNING id`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for _, q := range []string{
		`CREATE TABLE items (id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY)`,
		`INSERT INTO items (id) VALUES (1), (2), (7)`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := SyncIdentity(ctx, d, "items"); err != nil {
		t.Fatal(err)
	}
	if id := next(); id != 8 {
		t.Errorf("next id = %d, want 8", id)
	}
	if _, err := d.ExecContext(ctx, `DELETE FROM items`); err != nil {
		t.Fatal(err)
	}
	if err := SyncIdentity(ctx, d, "items"); err != nil {
		t.Fatal(err)
	}
	if id := next(); id <= 8 {
		t.Errorf("next id after emptying = %d, want past 8", id)
	}
	if err := SyncIdentity(ctx, d, "items; DROP TABLE items"); err == nil {
		t.Error("unsafe table name accepted")
	}
}

// SyncIdentity never gives back a value another connection took: on the normal path (the sequence ahead of every id)
// it leaves the sequence alone but for a one-id gap. A setval there would hand back a value: sequences are not
// transactional, so a connection that took the next one in between would see it taken again (a duplicate key).
func TestSyncIdentityConcurrentPostgres(t *testing.T) {
	ctx := context.Background()
	d := newPGDB(t)
	for _, q := range []string{
		`CREATE TABLE items (id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY)`,
		`INSERT INTO items DEFAULT VALUES`,
		`INSERT INTO items DEFAULT VALUES`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	other, err := d.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	nextval := func() (n int64) {
		t.Helper()
		if err := other.QueryRowContext(ctx, `SELECT nextval(pg_get_serial_sequence('items', 'id'))`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// The other connection takes an id, SyncIdentity runs, the other takes one more; both rows go in, then two more.
	first := nextval()
	if err := SyncIdentity(ctx, d, "items"); err != nil {
		t.Fatal(err)
	}
	// No setval on this path: the sequence state is that of a plain nextval (is_called), not one set back.
	var called bool
	if err := d.QueryRowContext(ctx, `SELECT is_called FROM items_id_seq`).Scan(&called); err != nil || !called {
		t.Errorf("sequence set back by SyncIdentity on the normal path (is_called = %t, %v)", called, err)
	}
	second := nextval()
	for _, id := range []int64{first, second} {
		if _, err := other.ExecContext(ctx, `INSERT INTO items (id) VALUES (?)`, id); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := d.ExecContext(ctx, `INSERT INTO items DEFAULT VALUES`); err != nil {
			t.Fatalf("insert after SyncIdentity: %v", err)
		}
	}
}

// A table whose id has no sequence is an error, not a silent no-op; an empty table is fine.
func TestSyncIdentityNoSequencePostgres(t *testing.T) {
	ctx := context.Background()
	d := newPGDB(t)
	for _, q := range []string{
		`CREATE TABLE plain (id BIGINT PRIMARY KEY)`,
		`CREATE TABLE empty (id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY)`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := SyncIdentity(ctx, d, "plain"); err == nil {
		t.Error("SyncIdentity on a table without an id sequence: err = nil")
	}
	if err := SyncIdentity(ctx, d, "empty"); err != nil {
		t.Fatalf("empty table: %v", err)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO empty DEFAULT VALUES`); err != nil {
		t.Fatal(err)
	}
}

func TestTablesAndColumnsPostgres(t *testing.T) {
	ctx := context.Background()
	d := newPGDB(t)
	for _, q := range []string{
		`CREATE TABLE openholm_b (id BIGINT PRIMARY KEY, name TEXT, alpha TEXT)`,
		`CREATE TABLE openholm_a (id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY)`,
		`CREATE TABLE openholmx (id BIGINT)`,
		`CREATE TABLE other (id BIGINT)`,
		`CREATE VIEW openholm_view AS SELECT 1 AS one`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	got, err := Tables(ctx, d, "openholm_")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"openholm_a", "openholm_b"}; !equalStrings(got, want) {
		t.Errorf("Tables(openholm_) = %v, want %v (underscore is literal, sorted, no views)", got, want)
	}
	all, err := Tables(ctx, d, "")
	if err != nil {
		t.Fatal(err)
	}
	// Only the current schema: the server's other schemas (pg_catalog, other test schemas) are not listed.
	if want := []string{"openholm_a", "openholm_b", "openholmx", "other"}; !equalStrings(all, want) {
		t.Errorf("Tables() = %v, want %v", all, want)
	}

	cols, err := Columns(ctx, d, "openholm_b")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"alpha", "id", "name"}; !equalStrings(cols, want) {
		t.Errorf("Columns = %v, want %v", cols, want)
	}
	none, err := Columns(ctx, d, "missing")
	if err != nil || len(none) != 0 {
		t.Errorf("Columns(missing) = %v, %v; want empty", none, err)
	}
}

// On Postgres a failed statement aborts the whole transaction; the savepoint is what keeps it usable.
func TestSavepointPostgres(t *testing.T) {
	ctx := context.Background()
	d := newPGDB(t)
	if _, err := d.ExecContext(ctx, `CREATE TABLE sp (k TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('a')`); err != nil {
		t.Fatal(err)
	}
	err = Savepoint(ctx, tx, "dup", func() error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('b')`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('a')`)
		return err
	})
	if !IsUnique(err, "k") {
		t.Fatalf("Savepoint err = %v, want the unique violation", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('c')`); err != nil {
		t.Fatalf("tx unusable after savepoint rollback: %v", err)
	}
	if err := Savepoint(ctx, tx, "dup", func() error {
		_, err := tx.ExecContext(ctx, `INSERT INTO sp (k) VALUES ('d')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var keys string
	if err := d.QueryRowContext(ctx, `SELECT string_agg(k, ',' ORDER BY k) FROM sp`).Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if keys != "a,c,d" {
		t.Errorf("rows = %q, want a,c,d (b rolled back)", keys)
	}
}

func TestDeferForeignKeysPostgres(t *testing.T) {
	ctx := context.Background()
	d := newPGDB(t)
	for _, q := range []string{
		`CREATE TABLE parent (id BIGINT PRIMARY KEY)`,
		`CREATE TABLE child (id BIGINT PRIMARY KEY,
			parent_id BIGINT NOT NULL REFERENCES parent(id) DEFERRABLE INITIALLY IMMEDIATE)`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := DeferForeignKeys(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO child (id, parent_id) VALUES (1, 7)`); err != nil {
		t.Fatalf("child before parent: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO parent (id) VALUES (7)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit with deferred FK: %v", err)
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO child (id, parent_id) VALUES (2, 8)`); !IsForeignKey(err) {
		t.Errorf("immediate FK check: err = %v, want foreign key violation", err)
	}

	// A deferred check that still fails at commit is a foreign key error of the commit.
	tx, err = d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := DeferForeignKeys(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO child (id, parent_id) VALUES (3, 9)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); !IsForeignKey(err) {
		t.Errorf("commit with a dangling child: err = %v, want foreign key violation", err)
	}
}

func TestDialectHelpersPostgres(t *testing.T) {
	ctx := context.Background()
	d := newPGDB(t)
	pg := DialectOf(d)
	for _, q := range []string{
		`CREATE TABLE agg (v TEXT NOT NULL)`,
		`INSERT INTO agg (v) VALUES ('b'), ('a'), ('c')`,
		`CREATE TABLE js (data TEXT NOT NULL)`,
		`INSERT INTO js (data) VALUES ('{"name":"x","items":[{"key":"k1"},{"key":"k2"}],"nested":{"form":"7"}}')`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	var got string
	// The order is the aggregate's, not the table's or a subquery's.
	if err := d.QueryRowContext(ctx, `SELECT `+StringAgg(pg, "v", ",", "v DESC")+` FROM agg`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "c,b,a" {
		t.Errorf("StringAgg = %q, want c,b,a", got)
	}

	if err := d.QueryRowContext(ctx, `SELECT `+JSONField(pg, "data", "name")+` FROM js`).Scan(&got); err != nil || got != "x" {
		t.Errorf("JSONField = %q, %v; want x", got, err)
	}

	// The elements of an array inside the column (an expression, hence the parentheses) read with JSONField.
	var keys string
	q := `SELECT ` + StringAgg(pg, JSONField(pg, "j.value", "key"), ",", "") + ` FROM js, ` +
		JSONArrayElements(pg, `data::jsonb -> 'items'`) + ` j`
	if err := d.QueryRowContext(ctx, q).Scan(&keys); err != nil || keys != "k1,k2" {
		t.Errorf("JSONArrayElements = %q, %v; want k1,k2", keys, err)
	}

	if err := d.QueryRowContext(ctx, `SELECT `+JSONPath(pg, "data", "nested", "form")+` FROM js`).Scan(&got); err != nil || got != "7" {
		t.Errorf("JSONPath = %q, %v; want 7", got, err)
	}
	// A step that is not an object, or a missing one, gives NULL, not an error.
	for _, doc := range []string{`'{"data":"text"}'`, `'{"other":1}'`} {
		var nested sql.NullString
		if err := d.QueryRowContext(ctx, `SELECT `+JSONPath(pg, doc, "data", "form")).Scan(&nested); err != nil || nested.Valid {
			t.Errorf("JSONPath through %s = %v, %v; want NULL", doc, nested, err)
		}
	}
}

func TestSavepointRejectsLeadingDigit(t *testing.T) {
	d := newPGDB(t)
	ctx := context.Background()
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	called := false
	if err := Savepoint(ctx, tx, "1a", func() error { called = true; return nil }); err == nil || called {
		t.Errorf("Savepoint(1a): err = %v, called = %v; want error and no call", err, called)
	}
	if err := Savepoint(ctx, tx, "a1", func() error { return nil }); err != nil {
		t.Errorf("Savepoint(a1): %v", err)
	}
}
