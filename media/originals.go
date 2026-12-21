package media

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// errWrongHash is an object whose bytes are not its row's.
var errWrongHash = errors.New("media: stored file has another SHA-256 than the row")

// storageFailures is how many files in a row a storage may fail to take, give or delete before the commands that go
// through them all (Migrate, Verify and the like) stop: each may have waited for the bucket's timeouts.
const storageFailures = 3

// fileTimeout is how long those commands may take for one file: a bucket that takes a request and never ends it is
// one that does not answer.
const fileTimeout = 3 * time.Minute

// original is what Migrate and Verify need of a row.
type original struct {
	id, siteID, size int64
	pid, key         string
	mime, sha256     string
	trashed          bool
}

const originalColumns = `id, site_id, size, pid, storage_key, mime, sha256, trashed_at IS NOT NULL`

func scanOriginal(row interface{ Scan(...any) error }) (f original, err error) {
	err = row.Scan(&f.id, &f.siteID, &f.size, &f.pid, &f.key, &f.mime, &f.sha256, &f.trashed)
	return f, err
}

// originals are the files of every site, those in the trash too. The rows are not held open while bytes are read.
func originals(ctx context.Context, db *bun.DB) ([]original, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+originalColumns+` FROM core_media ORDER BY site_id, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOriginals(rows)
}

func scanOriginals(rows *sql.Rows) (out []original, err error) {
	for rows.Next() {
		f, err := scanOriginal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// openOriginal opens the object key once its size and its SHA-256 are f's, at its start. Another size is errWrongSize,
// other bytes errWrongHash.
func openOriginal(ctx context.Context, d storage.Driver, key string, f original) (io.ReadSeekCloser, error) {
	r, err := d.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	if err := checkBytes(r, f); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

// checkBytes is openOriginal's check; it leaves r at its start.
func checkBytes(r io.ReadSeeker, f original) error {
	n, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if n != f.size {
		return wrongSize(n, f)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	sum := sha256.New()
	if n, err = io.Copy(sum, r); err != nil {
		return err
	}
	if n != f.size {
		return wrongSize(n, f)
	}
	if hex.EncodeToString(sum.Sum(nil)) != f.sha256 {
		return errWrongHash
	}
	_, err = r.Seek(0, io.SeekStart)
	return err
}

func wrongSize(n int64, f original) error {
	return fmt.Errorf("%w: %d bytes, the row says %d", errWrongSize, n, f.size)
}

// checkObject reads the object key and fails unless it holds f's bytes (openOriginal).
func checkObject(ctx context.Context, d storage.Driver, key string, f original) error {
	r, err := openOriginal(ctx, d, key, f)
	if err != nil {
		return err
	}
	return r.Close()
}

// wrongObject reports whether err is the storage's answer about the object (missing, other bytes), not its failure.
func wrongObject(err error) bool {
	return errors.Is(err, storage.ErrNotFound) || errors.Is(err, errWrongSize) || errors.Is(err, errWrongHash)
}

// shownKey is a key in a list: quoted when it has characters that a terminal would act on. Keys of the core have none,
// but a directory or a bucket may hold other names.
func shownKey(key string) string {
	if q := strconv.Quote(key); q != `"`+key+`"` {
		return q
	}
	return key
}

// problemOf is err in a list of files.
func problemOf(err error) string { return strings.ReplaceAll(err.Error(), "media: ", "") }

// withFileTimeout runs f with a context that ends after limit. A failure after that says so, except the storage's
// answer about the object.
func withFileTimeout(ctx context.Context, limit time.Duration, f func(context.Context) error) error {
	fctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err := f(fctx)
	if err != nil && fctx.Err() != nil && ctx.Err() == nil && !wrongObject(err) {
		return fmt.Errorf("no end within %s: %w", limit, err)
	}
	return err
}
