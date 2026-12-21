// Package secrets keeps the installation's keys in the database (core_secrets), so every copy of Openholm on
// one database signs and seals with the same ones. Each key is created once; a key file of an older release in the
// data directory is imported the first time, and stays on disk.
package secrets

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/uptrace/bun"
)

// KeySize is the length of every installation key in bytes (AES-256, HMAC-SHA256).
const KeySize = 32

// timeLayout is the core's UTC time column format.
const timeLayout = "2006-01-02T15:04:05Z"

// NewKey returns KeySize random bytes: the gen of Get for a key made from nothing.
func NewKey() ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// Get returns the key name. When the table has none yet, it stores the bytes of legacyFile (the file of an older
// release: "" for none) when that is a valid key, else a key made by gen, and reads the row back: two copies that
// start together insert once and both get the winner's bytes. A legacy file of the wrong size is logged and not
// imported; one that cannot be read is an error, so a key that exists is never replaced by accident.
func Get(ctx context.Context, db bun.IDB, name, legacyFile string, gen func() ([]byte, error)) ([]byte, error) {
	key, err := read(ctx, db, name)
	if err != nil || key != nil {
		return key, err
	}
	key, err = fromFile(name, legacyFile)
	if err != nil {
		return nil, err
	}
	if key == nil {
		if key, err = gen(); err != nil {
			return nil, fmt.Errorf("secret %s: %w", name, err)
		}
		if len(key) != KeySize {
			return nil, fmt.Errorf("secret %s: made %d bytes, want %d", name, len(key), KeySize)
		}
	}
	if _, err := db.ExecContext(ctx,
		"INSERT INTO core_secrets (name, value, created_at) VALUES (?, ?, ?) ON CONFLICT (name) DO NOTHING",
		name, key, time.Now().UTC().Format(timeLayout)); err != nil {
		return nil, fmt.Errorf("secret %s: %w", name, err)
	}
	if key, err = read(ctx, db, name); err != nil {
		return nil, err
	} else if key == nil {
		return nil, fmt.Errorf("secret %s: not stored", name)
	}
	return key, nil
}

// read returns the stored key, nil when there is none. A stored value of another length than KeySize is an error,
// as a failed read is (fail closed): an empty or short value would make a key anyone could guess, and it is never
// replaced by accident.
func read(ctx context.Context, db bun.IDB, name string) ([]byte, error) {
	var key []byte
	err := db.QueryRowContext(ctx, "SELECT value FROM core_secrets WHERE name = ?", name).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("secret %s: %w", name, err)
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("secret %s: the stored key has %d bytes, want %d; check core_secrets", name, len(key), KeySize)
	}
	return key, nil
}

// fromFile returns the key in path, nil when there is no file or it holds no valid key.
func fromFile(name, path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("secret %s: %w", name, err)
	}
	if len(key) != KeySize {
		slog.Error("secret: key file is not a key, not imported; a new key is made", "name", name, "file", path,
			"bytes", len(key), "want", KeySize)
		return nil, nil
	}
	return key, nil
}
