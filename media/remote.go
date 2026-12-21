package media

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// SetRemote says that the storage is a bucket and what browsers load its objects from: publicBase is the public address
// of the bucket's prefix, "" when the core serves everything. Without it the storage is local. Call it before use.
func (s *Store) SetRemote(publicBase string) {
	s.remote, s.publicBase = true, publicBase
}

// SetOnQueued sets f to be called after a change that queued objects for deletion from the bucket, when it has
// committed: the bucket is not asked while a request waits, f gets DrainDeletes run soon. f must not block. Call it
// before use.
func (s *Store) SetOnQueued(f func()) { s.onQueued = f }

// queuedSome calls the SetOnQueued function; never inside a transaction.
func (s *Store) queuedSome() {
	if s.onQueued != nil {
		s.onQueued()
	}
}

// ErrStorage is a storage that failed to take or give a file's bytes (the bucket does not answer, the disk is full):
// nothing was changed. The error carries the reason. A missing object, or one of another size than its row's, is not
// one: the storage did answer.
var ErrStorage = errors.New("media: storage unavailable")

// errWrongSize is an object whose size is not its row's.
var errWrongSize = errors.New("media: stored file has another size")

// errBadCopy is a copy that the storage took and does not hold as it was.
var errBadCopy = errors.New("media: the stored copy has other bytes than its source")

// storageErr is a failed Put, Open, Stat or copy as ErrStorage.
func storageErr(err error) error {
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, errWrongSize) || errors.Is(err, errBadCopy) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrStorage, err)
}

// trashPrefix starts the keys of trashed files in the bucket (trash/<randomKey>).
const trashPrefix = "trash/"

// isTrashKey reports whether key is one of a trashed file.
func isTrashKey(key string) bool { return strings.HasPrefix(key, trashPrefix) }

// randomKey returns 32 random lowercase hex characters, for object keys nobody can guess.
func randomKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// copyObject copies the size bytes of from to the key to, stored with o, and reads the copy back: the caller is about to
// drop from. An object of another size is errWrongSize; whatever its bytes, the copy has to have the same. A copy that
// does not (errBadCopy) or cannot be read back is discarded.
func (s *Store) copyObject(ctx context.Context, from, to string, size int64, o storage.PutOptions) error {
	f, err := s.drv.Open(ctx, from)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := f.Seek(0, io.SeekEnd)
	if err == nil && n != size {
		return fmt.Errorf("%w: %s has %d bytes, want %d", errWrongSize, from, n, size)
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		return err
	}
	sum := sha256.New()
	if err := s.drv.Put(ctx, to, io.TeeReader(f, sum), size, o); err != nil {
		return err
	}
	if err := checkCopy(ctx, s.drv, to, size, sum.Sum(nil)); err != nil {
		s.discard(ctx, to)
		return err
	}
	return nil
}

// checkCopy fails unless the object key has size bytes with the SHA-256 sum. A missing one is errBadCopy too, not
// storage.ErrNotFound, which is the answer about a copy's source.
func checkCopy(ctx context.Context, d storage.Driver, key string, size int64, sum []byte) error {
	r, err := d.Open(ctx, key)
	if err == nil {
		defer r.Close()
		err = checkBytes(r, original{size: size, sha256: hex.EncodeToString(sum)})
	}
	if wrongObject(err) {
		return fmt.Errorf("%w: %s: %v", errBadCopy, key, err)
	}
	if err != nil {
		return fmt.Errorf("read the copy back: %w", err)
	}
	return nil
}

// recorded are the file's variants that are in the bucket: their object keys by name (<presetDir>/<size>.<hash8>.<ext>).
// With storage local the table is not used and there are none.
func (s *Store) recorded(ctx context.Context, db bun.IDB, mediaID int64) (map[string]string, error) {
	out := map[string]string{}
	if !s.remote {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT name, object_key FROM core_media_variants WHERE media_id = ?`, mediaID)
	if err != nil {
		return nil, fmt.Errorf("media: recorded variants: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, key string
		if err := rows.Scan(&name, &key); err != nil {
			return nil, fmt.Errorf("media: recorded variants: %w", err)
		}
		out[name] = key
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("media: recorded variants: %w", err)
	}
	return out, nil
}

// queueDeletes queues objects nothing names any more for deletion from the bucket (DrainDeletes). Call it with the
// transaction of the change that drops them, so a rollback keeps them. With storage local nothing is queued.
func (s *Store) queueDeletes(ctx context.Context, db bun.IDB, keys ...string) error {
	if !s.remote {
		return nil
	}
	now := s.now().UTC().Format(timeFormat)
	for _, k := range keys {
		if k == "" {
			continue
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO core_storage_deletes (object_key, queued_at) VALUES (?, ?) ON CONFLICT DO NOTHING`, k, now); err != nil {
			return fmt.Errorf("media: queue the delete of %s: %w", k, err)
		}
	}
	return nil
}

// retire queues a file's original key ("": it stays) and its uploaded variants, and forgets the variants. Call it in the transaction
// that takes the key from the row, and release after the commit. With storage local it does nothing.
func (s *Store) retire(ctx context.Context, tx bun.Tx, mediaID int64, key string) error {
	if !s.remote {
		return nil
	}
	variants, err := s.recorded(ctx, tx, mediaID)
	if err != nil {
		return err
	}
	if err := s.queueDeletes(ctx, tx, append(slices.Collect(maps.Values(variants)), key)...); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM core_media_variants WHERE media_id = ?`, mediaID); err != nil {
		return fmt.Errorf("media: forget variants: %w", err)
	}
	return nil
}

// release deletes the original key that no row names any more: the local file at once; what retire queued waits for
// the background (SetOnQueued).
func (s *Store) release(ctx context.Context, key string) {
	if s.remote {
		s.queuedSome()
		return
	}
	s.dropKey(ctx, key)
}

// discard deletes the object just stored under key ("": none) for a change that did not happen, also when ctx has ended.
func (s *Store) discard(ctx context.Context, key string) {
	if key == "" {
		return
	}
	if err := s.queueDeletes(context.WithoutCancel(ctx), s.db, key); err != nil {
		slog.ErrorContext(ctx, "media: an object no file uses stays in the bucket", "key", key, "err", err)
		return
	}
	s.release(ctx, key)
}

const (
	// drainBatch is how many queued keys DrainDeletes reads per query.
	drainBatch = 100
	// drainFailures is how many deletes in a row may fail before DrainDeletes takes the bucket for unreachable.
	drainFailures = 3
	// deleteTimeout is how long one delete of a drain may take (Store.deleteTimeout).
	deleteTimeout = 20 * time.Second
)

// DrainDeletes deletes the queued objects from the bucket, the ones a row names excepted: those only leave the queue.
// A key whose delete fails stays queued and the drain goes on; drainFailures in a row end it, so an unreachable bucket
// costs a minute at most. left is how many keys stay queued of those the drain met or did not reach; when there are
// some, err says why with the bucket's first reason, logged once. A cancelled ctx ends the drain with its error. After
// a database error, which is not logged here, left is only what had failed so far. With storage local the queue waits.
func (s *Store) DrainDeletes(ctx context.Context) (left int, err error) {
	if !s.remote {
		return 0, nil
	}
	var first error // the bucket's first reason
	failed, inRow := 0, 0
	// stop ends the drain before its end: the keys after the key after are left too.
	stop := func(after string, why error) (int, error) {
		var rest int
		if err := s.db.QueryRowContext(context.WithoutCancel(ctx), `SELECT count(*) FROM core_storage_deletes WHERE object_key > ?`, after).Scan(&rest); err != nil {
			return failed, fmt.Errorf("media: storage deletes: %w (%w)", why, err)
		}
		return failed + rest, fmt.Errorf("media: objects still to delete from the bucket: %d: %w", failed+rest, why)
	}
	defer func() {
		if first != nil {
			slog.ErrorContext(ctx, "media: delete from the bucket", "left", left, "err", first)
		}
	}()
	last := ""
	for {
		keys, err := s.queuedKeys(ctx, last)
		switch {
		case err != nil && ctx.Err() != nil:
			return stop(last, withReason(ctx.Err(), first))
		case err != nil:
			return failed, fmt.Errorf("media: storage deletes: %w", withReason(err, first))
		}
		for _, k := range keys {
			deleted, derr, err := s.drainKey(ctx, k)
			if first == nil {
				first = derr
			}
			switch {
			case ctx.Err() != nil && (err != nil || derr != nil):
				failed++
				return stop(k, withReason(ctx.Err(), first))
			case err != nil:
				return failed, fmt.Errorf("media: storage deletes: %s: %w", k, withReason(err, first))
			case derr != nil:
				failed++
				if inRow++; inRow == drainFailures {
					return stop(k, first)
				}
			case deleted:
				inRow = 0
			}
		}
		if len(keys) < drainBatch {
			break
		}
		last = keys[len(keys)-1]
	}
	if failed > 0 {
		return failed, fmt.Errorf("media: objects still to delete from the bucket: %d: %w", failed, first)
	}
	return 0, nil
}

// withReason is err with the bucket's reason, if any.
func withReason(err, reason error) error {
	if reason == nil {
		return err
	}
	return fmt.Errorf("%w (%w)", err, reason)
}

// queuedKeys lists a batch of the queue after the key last, in key order.
func (s *Store) queuedKeys(ctx context.Context, last string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT object_key FROM core_storage_deletes WHERE object_key > ? ORDER BY object_key LIMIT ?`, last, drainBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// usedKeySQL is true for a key of the queue q that a file (a trashed one too) or a recorded variant names.
const usedKeySQL = `(EXISTS (SELECT 1 FROM core_media m WHERE m.storage_key = q.object_key)
	OR EXISTS (SELECT 1 FROM core_media_variants v WHERE v.object_key = q.object_key))`

// drainKey deletes one queued object and its row; of a key in use only the row goes (a restored database brings back
// its old queue). deleted: the bucket deleted it; derr is the bucket's failure, the key stays queued; err is the
// database's. A bucket that does not answer within deleteTimeout has failed.
//
// The check runs right before the delete, not in one transaction with it: that would hold the only database
// connection during a network call. What remains is a row taking the key between the two, and no code does that: keys
// carry random characters and are never used again, so a row only takes a key made for the bytes just stored under it,
// and one dropped by its row is not taken back. A database restore, which can, runs with the server stopped. The
// removal of the queue row is conditional too: a key in use is only ever dropped by the branch for keys in use.
func (s *Store) drainKey(ctx context.Context, key string) (deleted bool, derr, err error) {
	var used bool
	err = s.db.QueryRowContext(ctx, `SELECT `+usedKeySQL+` FROM core_storage_deletes AS q WHERE q.object_key = ?`, key).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil, nil // another drain took it
	}
	if err != nil {
		return false, nil, err
	}
	if used {
		_, err := s.db.ExecContext(ctx, `DELETE FROM core_storage_deletes AS q WHERE q.object_key = ? AND `+usedKeySQL, key)
		return false, nil, err
	}
	dctx, cancel := context.WithTimeout(ctx, s.deleteTimeout)
	defer cancel()
	if err := s.drv.Delete(dctx, key); err != nil && !errors.Is(err, storage.ErrNotFound) {
		return false, err, nil
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM core_storage_deletes AS q WHERE q.object_key = ? AND NOT `+usedKeySQL, key)
	return err == nil, nil, err
}
