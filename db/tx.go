package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/uptrace/bun"
)

// DeferForeignKeys postpones foreign key checks to the end of tx, so rows may be written in any order. On Postgres it
// reaches only the foreign keys declared DEFERRABLE.
func DeferForeignKeys(ctx context.Context, tx bun.Tx) error {
	q := "PRAGMA defer_foreign_keys = ON"
	if DialectOf(tx) == Postgres {
		q = "SET CONSTRAINTS ALL DEFERRED"
	}
	_, err := tx.ExecContext(ctx, q)
	return err
}

// Savepoint runs f inside a savepoint of tx. When f fails the work of f is rolled back, the error is returned and
// tx stays usable (on Postgres a failed statement otherwise aborts the whole transaction). name must be a plain
// identifier (letters, digits, underscore) that does not start with a digit.
func Savepoint(ctx context.Context, tx bun.Tx, name string, f func() error) error {
	if !isSafeSavepoint(name) {
		return fmt.Errorf("db: unsafe savepoint name %q", name)
	}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT "+name); err != nil {
		return err
	}
	if err := f(); err != nil {
		// Roll back to the savepoint, then release it so the name is free again.
		if _, rbErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+name); rbErr != nil {
			return errors.Join(err, rbErr)
		}
		if _, relErr := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+name); relErr != nil {
			return errors.Join(err, relErr)
		}
		return err
	}
	_, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+name)
	return err
}
