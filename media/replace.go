package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

var (
	// ErrKindMismatch is a replacement of another kind than the file's: an SVG or a GIF for a JPEG/PNG/WebP
	// image, a PDF for an image. An image may change its format.
	ErrKindMismatch = errors.New("media: replacement of another kind")
	// ErrTrashed is a change to a file in the trash.
	ErrTrashed = errors.New("media: file in the trash")
	// ErrChanged is a change made on a version of the file that is no longer the current one.
	ErrChanged = errors.New("media: file changed meanwhile")
)

// Replace puts new bytes under the site's file pid: the same id, so every reference keeps working; the
// bytes go through the upload's checks (in.Copy is not used) and must be of the file's kind. The display name
// becomes in.Name, so the address's extension matches the new type; the old address answers 301 to the new one. The
// row takes the new name, type, size, hash and measures with updated_at now in one statement; the old original
// and the variants go after it committed (the bucket's are queued in its transaction and go in the background), and the variants are rebuilt
// under new URLs. A pid the site does not have is ErrNotFound; a trashed file ErrTrashed; another kind ErrKindMismatch;
// a replace that lost a race with another ErrChanged; a storage that does not take the bytes ErrStorage.
func (s *Store) Replace(ctx context.Context, siteID int64, pid string, in UploadInput) (Item, error) {
	cur, err := s.Get(ctx, siteID, pid)
	if err != nil {
		return Item{}, err
	}
	if cur.Trashed() {
		return Item{}, ErrTrashed
	}
	p, err := s.prepare(ctx, in.Body, "")
	if err != nil {
		return Item{}, err
	}
	defer p.done()
	if p.it.Kind != cur.Kind {
		return Item{}, ErrKindMismatch
	}
	// A key of its own: the old original stays readable until the row points at the new one.
	nu := p.it
	nu.Name = displayName(in.Name)
	key, err := s.freshKey(siteID, pid, nu.FileName())
	if err != nil {
		return Item{}, fmt.Errorf("media: replace %s: %w", pid, err)
	}
	if err := s.drv.Put(ctx, key, p.body(), nu.Size, storage.PutOptions{MIME: nu.MIME, CacheControl: storage.CachePublic}); err != nil {
		return Item{}, fmt.Errorf("media: replace %s: %w", pid, storageErr(err))
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// The same bytes as another live file of the site are kept as a copy of it.
		var copyN int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(copy_n) + 1, 0) FROM core_media
			WHERE site_id = ? AND sha256 = ? AND trashed_at IS NULL AND id != ?`, siteID, nu.SHA256, cur.ID).Scan(&copyN); err != nil {
			return err
		}
		// Stamped after the bytes are stored, like an upload: a backup pull since the old time fetches them.
		at := bump(s.now(), cur.UpdatedAt)
		res, err := tx.ExecContext(ctx, `UPDATE core_media SET name = ?, mime = ?, size = ?, sha256 = ?, copy_n = ?, width = ?,
			height = ?, pages = ?, color = ?, storage_key = ?, updated_at = ?, updated_by = ?, updated_by_token = ?
			WHERE id = ? AND storage_key = ? AND trashed_at IS NULL`,
			nu.Name, nu.MIME, nu.Size, nu.SHA256, copyN, nullInt(int64(nu.Width)), nullInt(int64(nu.Height)),
			nullInt(int64(nu.Pages)), nullStr(nu.Color), key, at.Format(timeFormat), nullInt(in.By), tokenOf(ctx), cur.ID, cur.StorageKey)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, ErrChanged)
		}
		return s.retire(ctx, tx, cur.ID, cur.StorageKey)
	})
	if err != nil {
		s.discard(ctx, key)
		if errors.Is(err, ErrChanged) {
			return Item{}, ErrChanged
		}
		return Item{}, fmt.Errorf("media: replace %s: %w", pid, err)
	}
	s.dropVariants(pid)
	s.release(ctx, cur.StorageKey)
	return s.Get(ctx, siteID, pid)
}

// bump is the updated_at of a change made at now to a row stamped prev: now, or a second after prev when that is
// later, so every change moves it and a check against the old value always sees the change.
func bump(now, prev time.Time) time.Time {
	now = now.UTC().Truncate(time.Second)
	if next := prev.Add(time.Second); !now.After(prev) {
		return next
	}
	return now
}

// dropKey deletes an original no row points at; a failure leaves an orphan, logged, and is false.
func (s *Store) dropKey(ctx context.Context, key string) bool {
	if err := s.drv.Delete(context.WithoutCancel(ctx), key); err != nil {
		slog.ErrorContext(ctx, "media: delete an original", "key", key, "err", err)
		return false
	}
	return true
}

// dropVariants removes every variant of the file pid; they are rebuilt when asked for. A failure is logged and is
// false; with no cache dir or a malformed pid there is nothing to remove.
func (s *Store) dropVariants(pid string) bool {
	if s.cacheDir == "" || !ValidPID(pid) {
		return true
	}
	if err := os.RemoveAll(filepath.Join(s.cacheDir, pid)); err != nil {
		slog.Error("media: delete variants", "pid", pid, "err", err)
		return false
	}
	return true
}
