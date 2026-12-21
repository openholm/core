package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"openholm.com/core/media/storage"
	"openholm.com/core/theme"
)

// scanPage is how many rows ScanVariants reads at a time.
const scanPage = 100

// ScanVariants calls each for every live image of every site that lacks one of the variants presets(ctx, siteID)
// names, a page of rows at a time, skipping the files BuildVariants gave up on (after a restart or a CLI
// import nothing is left without variants). An error from each stops the scan.
func (s *Store) ScanVariants(ctx context.Context, presets func(ctx context.Context, siteID int64) map[string]theme.Preset,
	each func(siteID int64, pid string) error) error {
	type file struct {
		siteID int64
		pid    string
	}
	var last int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := s.db.QueryContext(ctx, `SELECT id, site_id, pid FROM core_media WHERE kind = ? AND trashed_at IS NULL
			AND id > ? ORDER BY id LIMIT ?`, KindImage, last, scanPage)
		if err != nil {
			return fmt.Errorf("media: variant scan: %w", err)
		}
		var page []file
		for rows.Next() {
			var f file
			if err := rows.Scan(&last, &f.siteID, &f.pid); err != nil {
				rows.Close()
				return fmt.Errorf("media: variant scan: %w", err)
			}
			page = append(page, f)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return fmt.Errorf("media: variant scan: %w", err)
		}
		for _, f := range page {
			it, err := s.Get(ctx, f.siteID, f.pid)
			if err != nil || it.Trashed() || s.markedFailed(it) {
				continue // gone meanwhile or given up on
			}
			if todo, err := s.missing(ctx, it, presets(ctx, f.siteID)); err == nil && len(todo) == 0 {
				continue // complete
			}
			if err := each(f.siteID, f.pid); err != nil {
				return err
			}
		}
		if len(page) < scanPage {
			return nil
		}
	}
}

// NeedsVariants reports whether the site's live file pid lacks one of the variants of presets. A file that cannot
// be read counts as needing them: the build decides.
func (s *Store) NeedsVariants(ctx context.Context, siteID int64, pid string, presets map[string]theme.Preset) bool {
	it, err := s.Get(ctx, siteID, pid)
	if errors.Is(err, ErrNotFound) || err == nil && it.Trashed() {
		return false
	}
	if err != nil {
		return true
	}
	todo, err := s.missing(ctx, it, presets)
	return err != nil || len(todo) > 0
}

// BuildVariants builds the missing variants of the site's file pid for presets in the background (WebP method 4),
// one encode at a time in the store's image slot, which it gives up between encodes when a request or an upload
// waits. A file whose build fails, or that the process died building, is marked failed and left to on-demand
// builds; that is logged, not returned. A file marked so is not decoded again here (it may have killed the
// process); a replace clears the mark. The error is ctx's when it ends first (the job runs again).
//
// With storage s3 only an image that cannot be decoded or encoded is marked so (remoteFailure).
func (s *Store) BuildVariants(ctx context.Context, siteID int64, pid string, presets map[string]theme.Preset) error {
	it, err := s.Get(ctx, siteID, pid)
	if errors.Is(err, ErrNotFound) || err == nil && it.Trashed() {
		return nil // gone meanwhile
	}
	if err != nil {
		return err
	}
	todo, err := s.missing(ctx, it, presets)
	if err != nil {
		return err
	}
	if len(todo) == 0 || s.markedFailed(it) {
		return nil
	}
	dir := filepath.Join(s.cacheDir, it.PID)
	building := filepath.Join(dir, markBuilding)
	if hasMark(building, it.SHA256) {
		slog.Error("media: the process died while building this file's variants; later scans skip it (built on demand only)", "pid", pid)
		s.markFailed(it)
		os.Remove(building)
		return nil
	}
	if err := writeAtomic(building, []byte(it.SHA256)); err != nil {
		slog.Warn("media: mark a variant build", "pid", pid, "err", err)
	}
	err = s.build(ctx, it.source(s), todo, MethodBackground)
	os.Remove(building)
	s.builtSome(it, todo...)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if s.remote {
		if mark, err := s.remoteFailure(ctx, it, err); !mark {
			return err
		}
	}
	slog.Warn("media: build variants; later scans skip this file (built on demand only)", "pid", pid, "err", err)
	s.markFailed(it)
	return nil
}

// remoteFailure says what a failed build of it means with storage s3: whether to give up on the file (its image cannot
// be decoded or encoded), else the error of the run. A file trashed or replaced meanwhile, or whose original is missing,
// is none; any other failure (the bucket does not answer, the disk is full) is one: the job runs again.
func (s *Store) remoteFailure(ctx context.Context, it Item, failure error) (mark bool, err error) {
	cur, err := s.Get(ctx, it.SiteID, it.PID)
	var broken imageError
	switch {
	case err != nil && !errors.Is(err, ErrNotFound):
		return false, err
	case err != nil || cur.Trashed() || cur.SHA256 != it.SHA256 || cur.StorageKey != it.StorageKey:
		return false, nil // what failed is no longer this file; its change queued a build of its own
	case errors.As(failure, &broken):
		return true, nil
	case errors.Is(failure, storage.ErrNotFound):
		slog.ErrorContext(ctx, "media: build variants: the original is missing", "pid", it.PID, "key", it.StorageKey)
		return false, nil
	}
	return false, fmt.Errorf("media: build variants of %s: %w", it.PID, failure)
}

// Markers in a file's variant directory, written by BuildVariants and bound to the original's sha256 (a Replace makes
// them stale): markBuilding while it builds, markFailed after a build BuildVariants gave up on or one the process died in (an
// out-of-memory kill cannot be caught). ScanVariants and BuildVariants skip a failed file instead of decoding it again;
// a request still builds the variant it asks for, and a replace (a new original) tries again.
const (
	markBuilding = ".building"
	markFailed   = ".failed"
)

// hasMark reports whether the marker at path names the original sha.
func hasMark(path, sha string) bool {
	b, err := os.ReadFile(path)
	return err == nil && string(b) == sha
}

// markedFailed reports whether BuildVariants gave up on its current original.
func (s *Store) markedFailed(it Item) bool {
	return hasMark(filepath.Join(s.cacheDir, it.PID, markFailed), it.SHA256)
}

// markFailed records that BuildVariants gave up on its current original.
func (s *Store) markFailed(it Item) {
	if err := writeAtomic(filepath.Join(s.cacheDir, it.PID, markFailed), []byte(it.SHA256)); err != nil {
		slog.Warn("media: mark a failed variant build", "pid", it.PID, "err", err)
	}
}

// missing lists the variants of it for the presets that are neither on disk nor in the bucket, by preset name and size:
// every srcset size, but only the primary size of admin-thumb and social (their other sizes are built on demand).
func (s *Store) missing(ctx context.Context, it Item, presets map[string]theme.Preset) ([]variant, error) {
	var out []variant
	for _, name := range slices.Sorted(maps.Keys(presets)) {
		p := presets[name]
		sizes := p.Widths(it.Width, it.Height)
		if name == AdminThumb || name == Social {
			sizes = []int{PrimarySize(p, it.Width, it.Height)}
		}
		for _, size := range sizes {
			v, err := s.variantFor(it, p, size)
			if err != nil {
				return nil, nil // the file has no variants
			}
			if !fileExists(v.path) {
				out = append(out, v)
			}
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	// Read after the disk: an upload records a variant, then removes its file.
	rec, err := s.recorded(ctx, s.db, it.ID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(out, func(v variant) bool { return rec[v.name()] != "" }), nil
}
