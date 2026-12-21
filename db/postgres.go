package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
)

// Postgres defaults when Options leaves them empty.
const (
	defaultSchema   = "openholm"
	defaultMaxConns = 10
	// testMaxConns keeps many open test databases within the server's connection limit.
	testMaxConns = 4
)

// SQLSTATE codes Openholm looks at.
const (
	pgUniqueViolation     = "23505"
	pgForeignKeyViolation = "23503"
	pgInsufficientPriv    = "42501"
	pgDuplicateSchema     = "42P06"
)

func isPostgresURL(u string) bool {
	return strings.HasPrefix(u, "postgres://") || strings.HasPrefix(u, "postgresql://")
}

// testPostgresURL is the server for Postgres test mode: set in tests only (make test-pg), empty otherwise.
func testPostgresURL() string {
	if !testing.Testing() {
		return ""
	}
	return os.Getenv("OPENHOLM_TEST_POSTGRES_URL")
}

// testPoolerURL is a transaction-mode pooler in front of the test server (make test-pgbouncer), without user or
// password; empty when the tests talk to the server directly.
func testPoolerURL() string {
	if !testing.Testing() {
		return ""
	}
	return os.Getenv("OPENHOLM_TEST_POSTGRES_POOLER_URL")
}

// pgConfig turns o into a pgx config that works through a transaction-mode pooler: no named prepared statements and no
// session SET. Queries use pgx's exec mode (an unnamed statement, parsed and run in one round trip); search_path
// is a startup parameter of every connection.
func pgConfig(o Options) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(o.URL)
	if err != nil {
		// pgx's parse error hides the password.
		return nil, fmt.Errorf("database: %w", err)
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	cfg.StatementCacheCapacity = 0
	cfg.DescriptionCacheCapacity = 0
	cfg.RuntimeParams["search_path"] = quoteIdent(o.Schema)
	return cfg, nil
}

// postgresMaxIdle is how long a pooled Postgres connection may sit idle before the pool closes it.
const postgresMaxIdle = 5 * time.Minute

// openPostgres opens the pool for cfg, makes sure o.Schema exists and is the current schema. onClose, when set, runs
// after the pool is closed.
func openPostgres(ctx context.Context, cfg *pgx.ConnConfig, o Options, onClose func() error) (*bun.DB, error) {
	var conn driver.Connector = stdlib.GetConnector(*cfg)
	if onClose != nil {
		conn = closingConnector{conn, onClose}
	}
	sqldb := sql.OpenDB(conn)
	sqldb.SetMaxOpenConns(o.MaxConns)
	sqldb.SetMaxIdleConns(o.MaxConns)
	// Managed poolers and servers close connections that sit idle (Supavisor, PgBouncer's client_idle_timeout, cloud
	// load balancers): an idle connection is closed here first, so a request never meets one closed under it.
	sqldb.SetConnMaxIdleTime(postgresMaxIdle)
	if err := checkSchema(ctx, sqldb, o.Schema); err != nil {
		sqldb.Close()
		return nil, err
	}
	return bun.NewDB(sqldb, pgdialect.New()), nil
}

// checkSchema creates schema when it is missing and checks that it is the current schema. A role without CREATE on
// the database may still use a schema that exists. Copies that start together race on the create: IF NOT EXISTS
// checks before it inserts, so the losers fail with a unique violation on pg_namespace or duplicate_schema, and they
// carry on as well once the schema is there.
func checkSchema(ctx context.Context, sqldb *sql.DB, schema string) error {
	if _, err := sqldb.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+quoteIdent(schema)); err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || (pe.Code != pgInsufficientPriv && pe.Code != pgUniqueViolation && pe.Code != pgDuplicateSchema) {
			return fmt.Errorf("database: create schema %q: %w", schema, err)
		}
		var exists bool
		if qerr := sqldb.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)`, schema).Scan(&exists); qerr != nil {
			return fmt.Errorf("database: create schema %q: %w", schema, errors.Join(err, qerr))
		}
		if !exists {
			return fmt.Errorf("database: create schema %q: %w", schema, err)
		}
	}
	var cur sql.NullString
	for try := 0; ; try++ {
		if err := sqldb.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&cur); err != nil {
			return fmt.Errorf("database: %w", err)
		}
		// NULL: no schema of the search path exists for this connection. When another copy has just created it, the
		// server publishes the catalog change to the other connections a moment after the schema became visible, so
		// the connection's cached search path may still miss it: ask again shortly.
		if cur.Valid || try == schemaRetries {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("database: %w", ctx.Err())
		case <-time.After(schemaRetryWait):
		}
	}
	if cur.String != schema {
		return fmt.Errorf("database: current schema is %q, want %q (behind a transaction pooler give Openholm its own role "+
			"with ALTER ROLE … SET search_path = %s)", cur.String, schema, schema)
	}
	return nil
}

// schemaRetries and schemaRetryWait bound how long checkSchema waits for a schema another copy created a moment ago.
const (
	schemaRetries   = 20
	schemaRetryWait = 50 * time.Millisecond
)

// testSchemas counts the open test-mode handles per schema.
var testSchemas = struct {
	sync.Mutex
	open map[string]int
}{open: map[string]int{}}

// testSchema names the test-mode schema of path: t_<hex> from the path, so handles opened on one path share it as two
// handles of one SQLite file share the file; random for an empty path.
func testSchema(path string) (string, error) {
	if path == "" {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		return "t_" + hex.EncodeToString(b), nil
	}
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return "t_" + hex.EncodeToString(sum[:8]), nil
}

// openTestPostgres opens the test-mode schema of path on the test server; the last Close of a handle on it drops it.
func openTestPostgres(ctx context.Context, url, path string) (*bun.DB, error) {
	schema, err := testSchema(path)
	if err != nil {
		return nil, err
	}
	o := Options{URL: url, Schema: schema, MaxConns: testMaxConns}
	pooler := testPoolerURL()
	if pooler != "" {
		if o.URL, err = poolerRoleURL(pooler, schema); err != nil {
			return nil, err
		}
	}
	cfg, err := pgConfig(o)
	if err != nil {
		return nil, err
	}
	testSchemas.Lock()
	if pooler != "" && testSchemas.open[schema] == 0 {
		if err := makePoolerRole(ctx, url, schema); err != nil {
			testSchemas.Unlock()
			return nil, err
		}
	}
	testSchemas.open[schema]++
	testSchemas.Unlock()
	// The lock is held over the drop, so an Open of the path at that moment waits and then creates the schema anew.
	release := func() error {
		testSchemas.Lock()
		defer testSchemas.Unlock()
		if testSchemas.open[schema]--; testSchemas.open[schema] > 0 {
			return nil
		}
		delete(testSchemas.open, schema)
		return dropSchema(url, schema)
	}
	return openPostgres(ctx, cfg, o, release)
}

// dropSchema drops schema and all in it over a connection of its own. A test that left a transaction open holds
// locks: the drop then gives up after the lock timeout instead of hanging.
func dropSchema(url, schema string) error {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return err
	}
	cfg.RuntimeParams["lock_timeout"] = "10s"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("drop test schema %s: %w", schema, err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, "DROP SCHEMA IF EXISTS "+quoteIdent(schema)+" CASCADE"); err != nil {
		return fmt.Errorf("drop test schema %s: %w", schema, err)
	}
	return nil
}

// poolerRoleURL is the pooler URL signed in as the test role of schema (makePoolerRole), whose password is its name.
func poolerRoleURL(pooler, schema string) (string, error) {
	u, err := url.Parse(pooler)
	if err != nil {
		return "", fmt.Errorf("OPENHOLM_TEST_POSTGRES_POOLER_URL: %w", err)
	}
	u.User = url.UserPassword(schema, schema)
	return u.String(), nil
}

// makePoolerRole makes, over a direct connection to the test server, the login role of a test schema behind a
// pooler: named after the schema, with ALTER ROLE … SET search_path to it, owning it (created here, as the role has no
// CREATE on the database). The role outlives the schema's drop, as the server of a test run does not live long.
func makePoolerRole(ctx context.Context, server, schema string) error {
	cfg, err := pgx.ParseConfig(server)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("test role %s: %w", schema, err)
	}
	defer c.Close(ctx)
	id := quoteIdent(schema)
	for _, q := range []string{
		`DO $$ BEGIN CREATE ROLE ` + id + ` LOGIN PASSWORD '` + schema + `'; EXCEPTION WHEN duplicate_object THEN NULL; END $$`,
		`ALTER ROLE ` + id + ` SET search_path = ` + id,
		`CREATE SCHEMA IF NOT EXISTS ` + id + ` AUTHORIZATION ` + id,
	} {
		if _, err := c.Exec(ctx, q); err != nil {
			return fmt.Errorf("test role %s: %w", schema, err)
		}
	}
	return nil
}

// closingConnector runs close when the sql.DB over it is closed (database/sql calls Close of a connector that has one).
type closingConnector struct {
	driver.Connector
	close func() error
}

func (c closingConnector) Close() error { return c.close() }

// quoteIdent returns s as a double-quoted SQL identifier.
func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// pgIsUnique reports whether pe is a unique violation that on names: the constraint (or index), a column of its key,
// or table.column. The key columns come from the error detail, "Key (doc_id, locale)=(…) already exists.", where an
// expression such as lower(name) counts for the columns in it.
func pgIsUnique(pe *pgconn.PgError, on string) bool {
	if pe.Code != pgUniqueViolation {
		return false
	}
	if on == "" || on == pe.ConstraintName {
		return true
	}
	col := on
	if table, c, ok := strings.Cut(on, "."); ok {
		if table != pe.TableName {
			return false
		}
		col = c
	}
	for _, key := range pgKeyColumns(pe.Detail) {
		if key == col {
			return true
		}
	}
	return false
}

// pgKeyList returns the key list "a, lower(b)" of a unique violation detail. The server translates the words around
// it ("Key (a)=(x) already exists.", ru `Ключ "(a)=(x)" уже существует.`, de `Schlüssel »(a)=(x)« existiert
// bereits.`) but never the "(cols)=(vals)" part, so the list is the first parenthesised group, balanced over nested
// parentheses, quoted names and string literals, that is followed by "=(".
func pgKeyList(detail string) (string, bool) {
	for start := strings.IndexByte(detail, '('); start >= 0; {
		depth, i := 0, start
	scan:
		for ; i < len(detail); i++ {
			switch detail[i] {
			case '"', '\'':
				end := strings.IndexByte(detail[i+1:], detail[i])
				if end < 0 {
					break scan
				}
				i += end + 1 // a doubled quote is two quoted runs back to back: the same skip
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					break scan
				}
			}
		}
		if depth == 0 && strings.HasPrefix(detail[i:], ")=(") {
			return detail[start+1 : i], true
		}
		next := strings.IndexByte(detail[start+1:], '(')
		if next < 0 {
			break
		}
		start += next + 1
	}
	return "", false
}

// pgKeyColumns lists the column names in the key part of a unique violation detail. Function names and type names
// after :: are not columns; quoted names are unquoted.
func pgKeyColumns(detail string) []string {
	key, ok := pgKeyList(detail)
	if !ok {
		return nil
	}
	var cols []string
	for i := 0; i < len(key); {
		r := key[i]
		switch {
		case r == '"':
			j := i + 1
			var name strings.Builder
			for j < len(key) {
				if key[j] == '"' {
					if j+1 < len(key) && key[j+1] == '"' {
						name.WriteByte('"')
						j += 2
						continue
					}
					break
				}
				name.WriteByte(key[j])
				j++
			}
			cols = append(cols, name.String())
			i = j + 1
		case r == '\'': // a string literal in an expression
			j := i + 1
			for j < len(key) && key[j] != '\'' {
				j++
			}
			i = j + 1
		case isIdentByte(r):
			j := i
			for j < len(key) && isIdentByte(key[j]) {
				j++
			}
			number := r >= '0' && r <= '9'
			castType := i >= 2 && key[i-2:i] == "::"
			function := j < len(key) && key[j] == '('
			if !number && !castType && !function {
				cols = append(cols, key[i:j])
			}
			i = j
		default:
			i++
		}
	}
	return cols
}

func isIdentByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}
