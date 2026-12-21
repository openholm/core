package db

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// IsUnique reports whether err is a unique (or primary key) violation. on narrows it: a constraint or index name,
// or a column of the violated key; empty matches any unique violation.
//
// SQLite names the columns of the violated key ("UNIQUE constraint failed: t.a, t.b"), and an index only when it is
// built on expressions, so a plain-column index is matched by its column names there. Postgres names the constraint
// and lists the key in the error detail, so both match there.
func IsUnique(err error, on string) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pgIsUnique(pe, on)
	}
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return false
	}
	c := se.Code()
	if c != sqlite3.SQLITE_CONSTRAINT_UNIQUE && c != sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		return false
	}
	return on == "" || sqliteUniqueMentions(se.Error(), on)
}

// IsForeignKey reports whether err is a foreign key violation.
func IsForeignKey(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code == pgForeignKeyViolation
	}
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code() == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY
}

// sqliteUniqueMentions checks the targets listed after "UNIQUE constraint failed: " for on. A target is
// "table.column" or "index 'name'"; on may be the whole target, the bare column or the index name.
func sqliteUniqueMentions(msg, on string) bool {
	const marker = "constraint failed: "
	i := strings.LastIndex(msg, marker)
	if i < 0 {
		return false
	}
	list := msg[i+len(marker):]
	// modernc appends the result code: "... t.a, t.b (2067)".
	if j := strings.LastIndex(list, " ("); j >= 0 {
		list = list[:j]
	}
	for _, target := range strings.Split(list, ", ") {
		target = strings.TrimSpace(target)
		if target == on {
			return true
		}
		if name, ok := strings.CutPrefix(target, "index "); ok {
			if strings.Trim(name, "'\"") == on {
				return true
			}
			continue
		}
		if _, col, ok := strings.Cut(target, "."); ok && col == on {
			return true
		}
	}
	return false
}
