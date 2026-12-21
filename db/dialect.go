package db

import (
	"strings"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect"
)

// Dialect names the SQL flavour behind a database handle.
type Dialect int

const (
	SQLite Dialect = iota
	Postgres
)

func (d Dialect) String() string {
	if d == Postgres {
		return "postgres"
	}
	return "sqlite"
}

// DialectOf reports the dialect of db (a *bun.DB, bun.Tx or bun.Conn).
func DialectOf(db bun.IDB) Dialect {
	if db.Dialect().Name() == dialect.PG {
		return Postgres
	}
	return SQLite
}

// StringAgg returns the aggregate that joins expr values with sep. sep is quoted as a literal. orderBy, when not
// empty, is the order of the values on Postgres (string_agg takes no order from a subquery there); SQLite joins in
// the order rows come, so a caller that needs an order also feeds it an ordered subquery.
func StringAgg(d Dialect, expr, sep, orderBy string) string {
	if d == Postgres {
		if orderBy != "" {
			return "string_agg(" + expr + ", " + quoteLiteral(sep) + " ORDER BY " + orderBy + ")"
		}
		return "string_agg(" + expr + ", " + quoteLiteral(sep) + ")"
	}
	return "group_concat(" + expr + ", " + quoteLiteral(sep) + ")"
}

// JSONArrayElements returns a table expression that yields one row per element of the JSON array in col.
// SQLite rows expose the element as value, Postgres as the single column value (jsonb) of jsonb_array_elements.
// col may be an expression.
func JSONArrayElements(d Dialect, col string) string {
	if d == Postgres {
		return "jsonb_array_elements((" + col + ")::jsonb)"
	}
	return "json_each(" + col + ")"
}

// JSONField returns an expression reading the text of key from the JSON object in col.
// key is a fixed name chosen by the caller, never user input.
func JSONField(d Dialect, col, key string) string {
	if d == Postgres {
		return "(" + col + "::jsonb ->> " + quoteLiteral(key) + ")"
	}
	return "json_extract(" + col + "," + quoteLiteral("$."+key) + ")"
}

// JSONPath returns an expression reading the text at the nested keys of the JSON in col: NULL when a step is missing
// or is not an object, on both dialects. keys are fixed names chosen by the caller, never user input: plain
// identifiers (letters, digits, underscore). It panics on no key or an unsafe one.
func JSONPath(d Dialect, col string, keys ...string) string {
	if len(keys) == 0 {
		panic("db: JSONPath needs at least one key")
	}
	for _, k := range keys {
		if !isSafeIdent(k) {
			panic("db: JSONPath: unsafe key " + quoteLiteral(k))
		}
	}
	if d == Postgres {
		return "((" + col + ")::jsonb #>> '{" + strings.Join(keys, ",") + "}')"
	}
	return "json_extract(" + col + ",'$." + strings.Join(keys, ".") + "')"
}
