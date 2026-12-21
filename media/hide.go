package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"openholm.com/core/media/storage"
)

// hides reports whether the original of f, if there is one, is public and should not be: f is a trashed file of a bucket
// and has a public key. Trash leaves one so when it finds no original to move.
func (s *Store) hides(f original) bool { return s.remote && f.trashed && !isTrashKey(f.key) }

// hide moves the original of f (hides) to a trash key, which it returns: copy (read back), change the row, queue the old object. A
// missing original is storage.ErrNotFound; a row that changed meanwhile is ErrChanged.
func (s *Store) hide(ctx context.Context, f original) (string, error) {
	random, err := randomKey()
	if err != nil {
		return "", err
	}
	key := trashPrefix + random
	err = withFileTimeout(ctx, s.fileTimeout, func(ctx context.Context) error {
		return s.copyObject(ctx, f.key, key, f.size, putOptions(f, key))
	})
	if wrongObject(err) {
		return "", err // nothing was put
	}
	if err == nil {
		if err = rekeyTrashed(ctx, s.db, f.id, f.key, key, s.now()); err != nil && !errors.Is(err, ErrChanged) {
			err = fmt.Errorf("%w: %w", errRow, err)
		}
	}
	if err != nil {
		s.discard(ctx, key)
		return "", err
	}
	s.queuedSome()
	return key, nil
}

// HideTrashed hides the originals of trashed files that are in the bucket under a public key: what a restore from a tar
// beside the trash, or a failure of either, left there. Files without an original are skipped. left are the files whose
// original is still public, each logged; the next run tries them again. err is the database, a cancelled ctx or a bucket
// that fails for several files in a row. With storage local nothing is public and it does nothing.
func (s *Store) HideTrashed(ctx context.Context) (left []VerifyProblem, err error) {
	if !s.remote {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+originalColumns+` FROM core_media WHERE trashed_at IS NOT NULL ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("media: hide trashed files: %w", err)
	}
	files, err := scanOriginals(rows)
	rows.Close()
	if err != nil {
		return nil, fmt.Errorf("media: hide trashed files: %w", err)
	}
	hidden, inRow := 0, 0
	defer func() {
		if hidden > 0 {
			slog.InfoContext(ctx, "media: originals of trashed files moved off their public keys", "files", hidden)
		}
	}()
	for _, f := range files {
		if !s.hides(f) {
			continue
		}
		_, err := s.hide(ctx, f)
		switch {
		case err == nil:
			hidden++
			inRow = 0
			continue
		case ctx.Err() != nil:
			return left, fmt.Errorf("media: hide trashed files: %w", ctx.Err())
		case errors.Is(err, errRow):
			return append(left, stillPublic(f, err)), fmt.Errorf("media: hide trashed files: %w", err)
		case errors.Is(err, storage.ErrNotFound), errors.Is(err, ErrChanged):
			inRow = 0
			continue
		}
		slog.ErrorContext(ctx, "media: a trashed file is still public", "pid", f.pid, "key", f.key, "err", err)
		left = append(left, stillPublic(f, err))
		if wrongObject(err) || errors.Is(err, errBadCopy) {
			inRow = 0
		} else if inRow++; inRow == storageFailures {
			return left, fmt.Errorf("media: hide trashed files: the bucket failed for %d files in a row: %w", inRow, err)
		}
	}
	return left, nil
}

// stillPublic is the problem of a file that could not be hidden.
func stillPublic(f original, why error) VerifyProblem {
	p := VerifyProblem{PID: f.pid, Key: f.key, Problem: "in the trash, but its original is still under its public key"}
	if why != nil {
		p.Problem += ": " + problemOf(why)
	}
	return p
}
