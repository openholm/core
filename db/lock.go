package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"slices"

	"github.com/uptrace/bun"
)

// Row locks order read-then-write work across the copies of Openholm on one database. A lock is a row of
// core_locks (core migration 00020) named "<pkg>.<what>[:<site>]", for example "taxonomy.tree:12". It is
// transaction-scoped: it is held from Lock to the end of the transaction, commit or rollback, so it is safe behind a
// pooler in transaction mode (no session state). A process mutex in front of it stays the fast path inside a copy.

// Lock takes the lock name for the rest of tx: another transaction locking the same name waits until tx ends. Call
// it first in tx, before tx reads what the lock guards.
//
// Postgres: the row is upserted, then locked with SELECT … FOR UPDATE; other names do not wait. SQLite: an upsert
// that writes the row, which takes the database's write lock (every name waits: SQLite has one writer anyway).
func Lock(ctx context.Context, tx bun.Tx, name string) error {
	if name == "" {
		return errors.New("db: lock: empty name")
	}
	if DialectOf(tx) == Postgres {
		if _, err := tx.ExecContext(ctx, `INSERT INTO core_locks (name) VALUES (?) ON CONFLICT (name) DO NOTHING`,
			name); err != nil {
			return fmt.Errorf("db: lock %s: %w", name, err)
		}
		var got string
		if err := tx.QueryRowContext(ctx, `SELECT name FROM core_locks WHERE name = ? FOR UPDATE`, name).
			Scan(&got); err != nil {
			return fmt.Errorf("db: lock %s: %w", name, err)
		}
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO core_locks (name) VALUES (?) ON CONFLICT (name) DO UPDATE SET name = excluded.name`,
		name); err != nil {
		return fmt.Errorf("db: lock %s: %w", name, err)
	}
	return nil
}

// Hold runs f while lock name is held, for read-then-write work that cannot be one transaction: f reads through
// other stores, writes in transactions of its own, or announces events (which must not run inside a transaction).
//
// Postgres: the lock is taken in a transaction of its own, open while f runs, so f's statements use other
// connections of the pool and the lock ends with Hold. SQLite: f runs at once, without a database lock: its one
// connection would wait on itself. There the process mutex in front of Hold is the order; only a second process on
// the same file (the overlap of a blue-green deploy) is not ordered by it, as before row locks.
//
// The error of f is returned as it is; an error taking the lock is returned before f runs. The lock ends when f
// returns or panics. On Postgres Hold needs a pool of more than one connection (config.MinPostgresConns).
func Hold(ctx context.Context, d *bun.DB, name string, f func() error) error {
	if DialectOf(d) != Postgres {
		return f()
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: lock %s: %w", name, err)
	}
	if err := Lock(ctx, tx, name); err != nil {
		tx.Rollback()
		return err
	}
	// Deferred, so a panic in f releases the lock too. Ending the transaction releases it; commit keeps a new row for
	// next time. f's work committed on other connections, so a failed commit changes nothing of it: the server ends
	// the transaction and its lock either way.
	defer func() {
		err := tx.Commit()
		switch {
		case err == nil:
		case errors.Is(err, sql.ErrTxDone), errors.Is(err, context.Canceled):
			// The transaction was rolled back already (its context ended): the lock went with it.
			slog.Debug("db: release lock", "lock", name, "err", err)
		default:
			slog.Warn("db: release lock", "lock", name, "err", err)
		}
	}()
	return f()
}

// LockKeys takes, for the rest of tx, a lock on each of names: for names without bound, like the throttle's keys an
// outsider picks, which must not each leave a row in core_locks. Another transaction locking one of the same names
// waits until tx ends; other names do not wait.
//
// Postgres: transaction-scoped advisory locks (pg_advisory_xact_lock, pooler-safe) on a 64-bit hash of each name,
// taken in the order of the hashes, so two transactions locking several names never wait on each other in a cycle.
// A hash shared by two names only makes them wait on each other. SQLite: the database's write lock (one writer).
func LockKeys(ctx context.Context, tx bun.Tx, names ...string) error {
	if DialectOf(tx) != Postgres {
		return Lock(ctx, tx, "db.keys")
	}
	ids := make([]int64, 0, len(names))
	for _, n := range names {
		h := fnv.New64a()
		h.Write([]byte(n))
		ids = append(ids, int64(h.Sum64()))
	}
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(?)`, id); err != nil {
			return fmt.Errorf("db: lock keys: %w", err)
		}
	}
	return nil
}
