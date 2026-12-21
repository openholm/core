// Package db opens the database used by the core and holds the helpers that keep SQL portable between dialects.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	_ "modernc.org/sqlite"
)

// Options says which database to open.
type Options struct {
	// Path is the SQLite file. Used when URL is empty or "sqlite:".
	Path string
	// URL selects the driver. Empty and "sqlite:" mean SQLite at Path, postgres:// (or postgresql://) Postgres.
	URL string
	// Schema is the Postgres schema of every table, created when missing (unused by SQLite).
	Schema string
	// MaxConns caps the pool for Postgres; SQLite always uses one connection.
	MaxConns int
}

// Open opens the database described by o: SQLite at Path when URL is empty or "sqlite:", Postgres for a
// postgres:// URL (Schema defaults to Openholm, MaxConns to 10).
//
// Test mode: in a test binary with OPENHOLM_TEST_POSTGRES_URL set (make test-pg), an empty URL opens a schema t_<hex> on
// that server instead, named from Path: handles opened on one Path share it, the last Close drops it (a later Open
// starts empty). "sqlite:" stays SQLite there.
func Open(ctx context.Context, o Options) (*bun.DB, error) {
	switch {
	case o.URL == "sqlite:":
		return OpenSQLite(ctx, o.Path)
	case o.URL == "":
		if u := testPostgresURL(); u != "" {
			return openTestPostgres(ctx, u, o.Path)
		}
		return OpenSQLite(ctx, o.Path)
	case isPostgresURL(o.URL):
		if o.Schema == "" {
			o.Schema = defaultSchema
		}
		if o.MaxConns < 1 {
			o.MaxConns = defaultMaxConns
		}
		cfg, err := pgConfig(o)
		if err != nil {
			return nil, err
		}
		return openPostgres(ctx, cfg, o, nil)
	default:
		// The URL is not quoted: it may carry a password.
		return nil, errors.New("database: the URL must be empty, sqlite: or a postgres:// URL")
	}
}

// IsPostgres reports whether Open(o) opens Postgres, test mode included.
func IsPostgres(o Options) bool {
	return isPostgresURL(o.URL) || (o.URL == "" && testPostgresURL() != "")
}

// OpenSQLite creates the parent directory and opens the SQLite database at path.
// Pragmas are set through the DSN so every pooled connection gets them.
func OpenSQLite(ctx context.Context, path string) (*bun.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	q := url.Values{}
	for _, p := range []string{
		"journal_mode(WAL)",
		"foreign_keys(ON)",
		"busy_timeout(5000)",
		"synchronous(NORMAL)",
	} {
		q.Add("_pragma", p)
	}
	dsn := "file:" + path + "?" + q.Encode()

	sqldb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// One connection: no SQLITE_BUSY on writes. There is no read pool yet.
	sqldb.SetMaxOpenConns(1)

	if err := sqldb.PingContext(ctx); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	return bun.NewDB(sqldb, sqlitedialect.New()), nil
}

// isSafeSavepoint reports whether s can name a savepoint unquoted: a plain identifier that does not start with a digit
// (Postgres rejects that).
func isSafeSavepoint(s string) bool {
	return isSafeIdent(s) && !(s[0] >= '0' && s[0] <= '9')
}

// isSafeIdent reports whether s is a plain SQL identifier: letters, digits and underscore only.
func isSafeIdent(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return true
}

// quoteLiteral returns s as a single-quoted SQL string literal.
func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
