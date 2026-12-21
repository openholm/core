package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/theme"
)

// staleTemp is how old a temp file of an interrupted variant write must be before the purge removes it.
const staleTemp = time.Hour

// PurgeCache removes from the variant cache what no current file, preset or hash names any more: the
// directory of a file that is gone, trashed or has no variants; a preset directory none of presets(site) makes;
// a variant of a size the preset no longer has or of an older hash (an older original or focal point). presets
// gives every preset of a site, icons included; when it fails, that file's variants are left alone (a passing
// failure must not throw away what is built). Variants on disk are rebuilt when asked for, so a race with a build only
// costs a rebuild.
//
// The variants recorded as uploaded go by the same rule, from the bucket and the table, and their files are announced
// (SetOnForgotten). A race there costs more than a rebuild, the object is gone and the variant is built and uploaded
// anew, so file and presets are read again before a row goes. presets must not remember its answers, then. With a public
// URL the local copies of what stays recorded (fetched back, or left by a crash) go too, admin thumbnails excepted.
func (s *Store) PurgeCache(ctx context.Context, presets func(ctx context.Context, siteID int64) (map[string]theme.Preset, error)) error {
	return errors.Join(s.purgeRecorded(ctx, presets), s.purgeDisk(ctx, presets))
}

// purgeDisk is PurgeCache for the cache dir.
func (s *Store) purgeDisk(ctx context.Context, presets func(ctx context.Context, siteID int64) (map[string]theme.Preset, error)) error {
	if s.cacheDir == "" {
		return nil
	}
	ents, err := os.ReadDir(s.cacheDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range ents {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !e.IsDir() || !ValidPID(e.Name()) {
			continue // not a file's directory: not ours to judge
		}
		dir := filepath.Join(s.cacheDir, e.Name())
		it, err := scanItem(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM core_media WHERE pid = ?`, e.Name()))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err != nil || it.Trashed() || !it.source(nil).variantable() {
			removeAll(dir)
			continue
		}
		ps, err := presets(ctx, it.SiteID)
		if err != nil {
			slog.Warn("media: clean the variant cache: presets of a site", "site", it.SiteID, "err", err)
			continue
		}
		var uploaded map[string]string
		if s.uploads() {
			if uploaded, err = s.recorded(ctx, s.db, it.ID); err != nil {
				return err
			}
		}
		s.purgeFileCache(it, dir, byPresetDir(ps), uploaded)
	}
	return nil
}

// purgeRecorded is PurgeCache for the variants in the bucket: the rows of those nothing names any more go, and their
// objects are queued for deletion.
func (s *Store) purgeRecorded(ctx context.Context, presets func(ctx context.Context, siteID int64) (map[string]theme.Preset, error)) error {
	if !s.remote {
		return nil
	}
	queued := false
	defer func() {
		if queued {
			s.queuedSome()
		}
	}()
	var last int64
	for {
		page, err := s.recordedFiles(ctx, last)
		if err != nil {
			return err
		}
		for _, it := range page {
			last = it.ID
			n, err := s.purgeFileRecorded(ctx, it, presets)
			if err != nil {
				return err
			}
			if n > 0 {
				queued = true
				s.forgot(it)
			}
		}
		if len(page) < purgeBatch {
			return nil
		}
	}
}

// recordedFiles lists a batch of the files with an uploaded variant after the id last, in id order.
func (s *Store) recordedFiles(ctx context.Context, last int64) ([]Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM core_media WHERE id > ? AND id IN (SELECT media_id FROM core_media_variants)
		ORDER BY id LIMIT ?`, last, purgeBatch)
	if err != nil {
		return nil, fmt.Errorf("media: recorded variants: %w", err)
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, fmt.Errorf("media: recorded variants: %w", err)
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("media: recorded variants: %w", err)
	}
	return out, nil
}

// purgeFileRecorded removes the rows of the file's uploaded variants that are not current and queues their objects; it
// returns how many. Presets that cannot be read leave them alone. What would remove some is read again first: a theme
// switched or a focal point moved back meanwhile makes old variants current. The file is read in the transaction, the
// presets right before it (they come from the same database connection).
func (s *Store) purgeFileRecorded(ctx context.Context, it Item, presets func(ctx context.Context, siteID int64) (map[string]theme.Preset, error)) (n int, err error) {
	rec, err := s.recorded(ctx, s.db, it.ID)
	if err != nil {
		return 0, err
	}
	var byDir map[string]theme.Preset
	for range 2 {
		ps, err := presets(ctx, it.SiteID)
		if err != nil {
			slog.Warn("media: clean the uploaded variants: presets of a site", "site", it.SiteID, "err", err)
			return 0, nil
		}
		if byDir = byPresetDir(ps); len(staleRecorded(it, byDir, rec)) == 0 {
			return 0, nil
		}
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		n = 0
		cur, err := scanItem(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM core_media WHERE id = ?`, it.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return nil // gone, and its rows with it
		}
		if err != nil {
			return err
		}
		rec, err := s.recorded(ctx, tx, it.ID)
		if err != nil {
			return err
		}
		for _, name := range staleRecorded(cur, byDir, rec) {
			if err := s.queueDeletes(ctx, tx, rec[name]); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM core_media_variants WHERE media_id = ? AND name = ?`, it.ID, name); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("media: clean the uploaded variants of %s: %w", it.PID, err)
	}
	return n, nil
}

// staleRecorded lists the names of rec, the file's uploaded variants, that are not current with the presets byDir.
func staleRecorded(it Item, byDir map[string]theme.Preset, rec map[string]string) []string {
	gone := it.Trashed() || !it.source(nil).variantable()
	var out []string
	for name := range rec {
		dir, file, _ := strings.Cut(name, "/")
		p, ok := byDir[dir]
		if ok && !gone {
			_, ok = currentVariant(it, p, file)
		}
		if !ok || gone {
			out = append(out, name)
		}
	}
	return out
}

// purgeFileCache cleans the directory of one live file whose current presets are byDir (by directory name); the files
// named in uploaded are in the bucket and not needed here.
func (s *Store) purgeFileCache(it Item, dir string, byDir map[string]theme.Preset, uploaded map[string]string) {
	subs, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, sub := range subs {
		if n := sub.Name(); n == markFailed || n == markBuilding {
			continue // BuildVariants' markers (worker.go)
		}
		p, ok := byDir[sub.Name()]
		if !ok || !sub.IsDir() {
			removeAll(filepath.Join(dir, sub.Name()))
			continue
		}
		files, err := os.ReadDir(filepath.Join(dir, sub.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			name, path := f.Name(), filepath.Join(dir, sub.Name(), f.Name())
			if strings.HasPrefix(name, ".tmp-") {
				if info, err := f.Info(); err == nil && time.Since(info.ModTime()) > staleTemp {
					removeAll(path)
				}
				continue
			}
			_, current := currentVariant(it, p, name)
			if !current || uploaded[sub.Name()+"/"+name] != "" && sub.Name() != thumbDir() {
				removeAll(path)
			}
		}
	}
}

func removeAll(path string) {
	if err := os.RemoveAll(path); err != nil {
		slog.Warn("media: clean the variant cache", "path", path, "err", err)
	}
}
