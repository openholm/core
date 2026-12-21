package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// TrashDays is how long a deleted file stays in the trash before the daily purge removes it.
const TrashDays = 30

// ErrNotTrashed is a delete for good of a file that is not in the trash.
var ErrNotTrashed = errors.New("media: file not in the trash")

// ErrInUse is a delete of a file used somewhere; the error is an *InUseError.
var ErrInUse = errors.New("media: file in use")

// InUseError refuses to delete a used file and says where it is used.
type InUseError struct{ Uses []Use }

func (e *InUseError) Error() string        { return fmt.Sprintf("media: file used in %d places", len(e.Uses)) }
func (e *InUseError) Is(target error) bool { return target == ErrInUse }

// Trash moves the site's file pid to the trash: its address answers 404 at once, the admin still reads
// it, Restore brings it back until the purge. A file used anywhere is an *InUseError, checked in the same statement
// that trashes it. changed is false for a file already in the trash.
//
// In a bucket the original moves to a key nobody can guess and its variants go, so its public address stops working
// too. The order loses no bytes in a crash: copy and read the copy back, change the row, delete the old object (in the
// background). A lost original has nothing to move: its row is trashed with the key it has. A bucket that does not answer
// is ErrStorage and changes nothing; a file whose bytes changed meanwhile is ErrChanged.
func (s *Store) Trash(ctx context.Context, siteID int64, pid string) (it Item, changed bool, err error) {
	if it, err = s.Get(ctx, siteID, pid); err != nil || it.Trashed() {
		return it, false, err
	}
	if s.remote {
		return s.trashRemote(ctx, it)
	}
	now := s.now().UTC().Truncate(time.Second)
	res, err := s.db.ExecContext(ctx, `UPDATE core_media AS m SET trashed_at = ? WHERE m.id = ? AND m.trashed_at IS NULL AND NOT `+usedSQL,
		now.Format(timeFormat), it.ID)
	if err != nil {
		return Item{}, false, fmt.Errorf("media: trash %s: %w", pid, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return Item{}, false, fmt.Errorf("media: trash %s: %w", pid, err)
	} else if n == 1 {
		it.TrashedAt = now
		return it, true, nil
	}
	// Used, or trashed meanwhile.
	if it, err = s.Get(ctx, siteID, pid); err != nil || it.Trashed() {
		return it, false, err
	}
	us, err := s.Uses(ctx, it)
	if err != nil {
		return Item{}, false, err
	}
	return Item{}, false, &InUseError{Uses: us}
}

// trashRemote is Trash of the live file it with storage s3.
func (s *Store) trashRemote(ctx context.Context, it Item) (Item, bool, error) {
	// A used file is refused before anything is copied; the update below checks again.
	if us, err := s.Uses(ctx, it); err != nil {
		return Item{}, false, err
	} else if len(us) > 0 {
		return Item{}, false, &InUseError{Uses: us}
	}
	random, err := randomKey()
	if err != nil {
		return Item{}, false, fmt.Errorf("media: trash %s: %w", it.PID, err)
	}
	// moved is the new key, dropped the one to delete; a lost original keeps its key and has none of either.
	key := trashPrefix + random
	moved, dropped := key, it.StorageKey
	err = s.copyObject(ctx, it.StorageKey, key, it.Size, storage.PutOptions{MIME: it.MIME, CacheControl: storage.CacheNone})
	if errors.Is(err, storage.ErrNotFound) {
		slog.WarnContext(ctx, "media: trash a file whose original is missing", "pid", it.PID, "key", it.StorageKey)
		key, moved, dropped, err = it.StorageKey, "", "", nil
	}
	if err != nil {
		return Item{}, false, fmt.Errorf("media: trash %s: %w", it.PID, storageErr(err))
	}
	now := s.now().UTC().Truncate(time.Second)
	changed := false
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// Only the bytes that were copied: a replace meanwhile wins.
		res, err := tx.ExecContext(ctx, `UPDATE core_media AS m SET trashed_at = ?, storage_key = ? WHERE m.id = ? AND m.storage_key = ?
			AND m.trashed_at IS NULL AND NOT `+usedSQL, now.Format(timeFormat), key, it.ID, it.StorageKey)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if changed = n == 1; err != nil || !changed {
			return err
		}
		return s.retire(ctx, tx, it.ID, dropped)
	})
	if err != nil {
		s.discard(ctx, moved)
		return Item{}, false, fmt.Errorf("media: trash %s: %w", it.PID, err)
	}
	if changed {
		s.release(ctx, it.StorageKey)
		it.TrashedAt, it.StorageKey = now, key
		if moved == "" {
			it.StorageKey = s.hideFound(ctx, it)
		}
		return it, true, nil
	}
	s.discard(ctx, moved)
	// Trashed, used or replaced meanwhile.
	if it, err = s.Get(ctx, it.SiteID, it.PID); err != nil || it.Trashed() {
		return it, false, err
	}
	us, err := s.Uses(ctx, it)
	if err != nil {
		return Item{}, false, err
	}
	if len(us) == 0 {
		return Item{}, false, ErrChanged
	}
	return Item{}, false, &InUseError{Uses: us}
}

// hideFound looks once more for the original of the file it, just trashed at its public key because there was none: a
// RestoreFromTar beside it may have put it back since. Such an original moves to a trash key; the result is the key the
// row has. RestoreFromTar reads the row after it put the bytes, this looks for the bytes after the row changed, so one
// of the two sees the other. A failure is logged and left to HideTrashed: the file is in the trash already.
func (s *Store) hideFound(ctx context.Context, it Item) string {
	key, err := s.hide(context.WithoutCancel(ctx), original{id: it.ID, pid: it.PID, key: it.StorageKey, size: it.Size, mime: it.MIME, trashed: true})
	if err == nil {
		return key
	}
	if !errors.Is(err, storage.ErrNotFound) { // the usual case: still none
		slog.ErrorContext(ctx, "media: hide the original of a trashed file; the daily purge tries again", "pid", it.PID, "key", it.StorageKey, "err", err)
	}
	return it.StorageKey
}

// Restore takes the site's file pid out of the trash (Undo). A live file with the same bytes and copy number,
// uploaded meanwhile, makes it the next copy. changed is false for a file that was not in the trash.
//
// A file under trash/ gets a normal key back, with storage local too (it was trashed on s3): copy, change the row,
// delete the old object (in the background with s3). In a bucket a file whose original is missing is not restored
// (storage.ErrNotFound). A storage that does not answer is ErrStorage and changes nothing; a file restored and trashed
// again meanwhile is ErrChanged.
func (s *Store) Restore(ctx context.Context, siteID int64, pid string) (it Item, changed bool, err error) {
	if it, err = s.Get(ctx, siteID, pid); err != nil || !it.Trashed() {
		return it, false, err
	}
	key, moved := it.StorageKey, isTrashKey(it.StorageKey)
	if moved {
		if key, err = s.freshKey(siteID, pid, it.FileName()); err != nil {
			return Item{}, false, fmt.Errorf("media: restore %s: %w", pid, err)
		}
		if err := s.copyObject(ctx, it.StorageKey, key, it.Size, storage.PutOptions{MIME: it.MIME, CacheControl: storage.CachePublic}); err != nil {
			return Item{}, false, fmt.Errorf("media: restore %s: %w", pid, storageErr(err))
		}
	} else if s.remote {
		// Trashed without its original, or before the move to s3.
		if _, err := s.drv.Stat(ctx, it.StorageKey); err != nil {
			return Item{}, false, fmt.Errorf("media: restore %s: %w", pid, storageErr(err))
		}
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var copyN int
		err := tx.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS (SELECT 1 FROM core_media WHERE site_id = ? AND sha256 = ? AND copy_n = ?
			AND trashed_at IS NULL) THEN (SELECT MAX(copy_n) + 1 FROM core_media WHERE site_id = ? AND sha256 = ? AND trashed_at IS NULL)
			ELSE ? END`, siteID, it.SHA256, it.CopyN, siteID, it.SHA256, it.CopyN).Scan(&copyN)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE core_media SET trashed_at = NULL, copy_n = ?, storage_key = ?
			WHERE id = ? AND storage_key = ? AND trashed_at IS NOT NULL`, copyN, key, it.ID, it.StorageKey)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if changed = n == 1; err != nil || !changed || !moved {
			return err
		}
		return s.retire(ctx, tx, it.ID, it.StorageKey)
	})
	if err != nil {
		if moved {
			s.discard(ctx, key)
		}
		return Item{}, false, fmt.Errorf("media: restore %s: %w", pid, err)
	}
	if moved && changed {
		s.release(ctx, it.StorageKey)
	} else if moved {
		s.discard(ctx, key)
	}
	it, err = s.Get(ctx, siteID, pid)
	if err == nil && !changed && it.Trashed() {
		return Item{}, false, ErrChanged
	}
	return it, changed, err
}

// Purge deletes the site's file pid from the trash for good: the row (with its texts, tags and uses), the original and
// the variants. There is no way back. A file that is not in the trash is ErrNotTrashed; one whose row changed meanwhile
// (restored and trashed again) is ErrChanged. What is in the bucket is queued with the row's delete.
func (s *Store) Purge(ctx context.Context, siteID int64, pid string) error {
	it, err := s.Get(ctx, siteID, pid)
	if err != nil {
		return err
	}
	if !it.Trashed() {
		return ErrNotTrashed
	}
	if err := s.purgeRow(ctx, it.ID, it.PID, it.StorageKey, ""); err != nil {
		if !errors.Is(err, ErrChanged) {
			return fmt.Errorf("media: purge %s: %w", pid, err)
		}
		now, err := s.Get(ctx, siteID, pid)
		if err != nil {
			return err // purged meanwhile: ErrNotFound
		}
		if !now.Trashed() {
			return ErrNotTrashed
		}
		return ErrChanged
	}
	if s.remote {
		s.queuedSome()
	}
	return nil
}

// purgeRow deletes the row of a trashed file with the storage key key, and then its bytes; before is the moment it must
// have been trashed before ("": any). ErrChanged: the row is not so any more, nothing was deleted. The caller calls
// queuedSome.
func (s *Store) purgeRow(ctx context.Context, id int64, pid, key, before string) error {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// Before the row goes: its variants' rows go with it.
		if err := s.retire(ctx, tx, id, key); err != nil {
			return err
		}
		// Only while still trashed under that key: an Undo that came in between wins, and a hide (HideTrashed) gave the
		// row another key, which the next purge takes.
		res, err := tx.ExecContext(ctx, `DELETE FROM core_media WHERE id = ? AND trashed_at IS NOT NULL AND (? = '' OR trashed_at < ?) AND storage_key = ?`,
			id, before, before, key)
		if err != nil {
			return err
		}
		if k, err := res.RowsAffected(); err != nil || k == 0 {
			return errors.Join(err, ErrChanged)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !s.remote {
		s.dropKey(ctx, key)
	}
	s.dropVariants(pid)
	return nil
}

// purgeBatch is how many files the purge removes per query.
const purgeBatch = 100

// PurgeTrash removes the files trashed before cutoff, of every site: the row (with its texts, tags and uses), then
// the original and the variants. It returns how many it removed. What is in the bucket is queued with the row's delete;
// on disk a failure to delete bytes is logged and leaves them as orphans.
func (s *Store) PurgeTrash(ctx context.Context, cutoff time.Time) (int, error) {
	n := 0
	defer func() {
		if n > 0 && s.remote {
			s.queuedSome()
		}
	}()
	for {
		type gone struct {
			id       int64
			pid, key string
		}
		rows, err := s.db.QueryContext(ctx, `SELECT id, pid, storage_key FROM core_media WHERE trashed_at IS NOT NULL AND trashed_at < ?
			ORDER BY id LIMIT ?`, cutoff.UTC().Format(timeFormat), purgeBatch)
		if err != nil {
			return n, fmt.Errorf("media: purge: %w", err)
		}
		var batch []gone
		for rows.Next() {
			var g gone
			if err := rows.Scan(&g.id, &g.pid, &g.key); err != nil {
				rows.Close()
				return n, fmt.Errorf("media: purge: %w", err)
			}
			batch = append(batch, g)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return n, fmt.Errorf("media: purge: %w", err)
		}
		for _, g := range batch {
			err := s.purgeRow(ctx, g.id, g.pid, g.key, cutoff.UTC().Format(timeFormat))
			if errors.Is(err, ErrChanged) {
				continue
			}
			if err != nil {
				return n, fmt.Errorf("media: purge %s: %w", g.pid, err)
			}
			n++
		}
		if len(batch) < purgeBatch {
			return n, nil
		}
	}
}
