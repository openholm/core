package media

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
	"openholm.com/core/theme"
)

// transferTimeout is how long one variant may take to or from the bucket.
const transferTimeout = 30 * time.Second

// SetOnBuilt sets f to be called after a build, background or on demand, left new local files that UploadVariants
// takes: never with storage local or without a public URL. The request that had the file built waits for f, so f only
// queues work (a database write). Call it before use.
func (s *Store) SetOnBuilt(f func(siteID int64, pid string)) { s.onBuilt = f }

// SetOnForgotten sets f to be called after a fetch or the purge dropped uploaded variants of a file from the table, when
// the change has committed: pages that show the file may link to them. What trashes, replaces or deletes a file
// announces that itself. Call it before use.
func (s *Store) SetOnForgotten(f func(siteID int64, pid string)) { s.onForgotten = f }

// forgot calls the SetOnForgotten function; never inside a transaction.
func (s *Store) forgot(it Item) {
	if s.onForgotten != nil {
		s.onForgotten(it.SiteID, it.PID)
	}
}

// uploads reports whether variants go to the bucket: pages load them from there only when it has a public URL.
func (s *Store) uploads() bool { return s.remote && s.publicBase != "" }

// thumbDir is the directory of the admin's thumbnails. The admin loads them from the core, so they stay on disk.
var thumbDir = sync.OnceValue(func() string { return presetDir(theme.BuiltinPresets()[AdminThumb]) })

// builtSome calls the SetOnBuilt function when one of vs, just built, is a file to upload.
func (s *Store) builtSome(it Item, vs ...variant) {
	if s.onBuilt == nil || !s.uploads() {
		return
	}
	if slices.ContainsFunc(vs, func(v variant) bool { return filepath.Base(filepath.Dir(v.path)) != thumbDir() && fileExists(v.path) }) {
		s.onBuilt(it.SiteID, it.PID)
	}
}

// notUploaded lists the files UploadVariants takes: the variants of it that are on disk, current and not recorded, admin
// thumbnails excepted. It reads directories only; one that cannot be read is an error.
func (s *Store) notUploaded(ctx context.Context, it Item, presets map[string]theme.Preset) ([]variant, error) {
	if s.cacheDir == "" || !it.source(nil).variantable() {
		return nil, nil
	}
	byDir := byPresetDir(presets)
	var local []variant
	for _, dir := range slices.Sorted(maps.Keys(byDir)) {
		if dir == thumbDir() {
			continue
		}
		path := filepath.Join(s.cacheDir, it.PID, dir)
		ents, err := os.ReadDir(path)
		if errors.Is(err, os.ErrNotExist) {
			continue // none built
		}
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			if size, ok := currentVariant(it, byDir[dir], e.Name()); ok && e.Type().IsRegular() {
				local = append(local, variant{p: byDir[dir], size: size, path: filepath.Join(path, e.Name())})
			}
		}
	}
	if len(local) == 0 {
		return nil, nil
	}
	rec, err := s.recorded(ctx, s.db, it.ID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(local, func(v variant) bool { return rec[v.name()] != "" }), nil
}

// NeedsUpload reports whether UploadVariants has something to do for the site's file pid. A file that cannot be read
// counts: the upload decides.
func (s *Store) NeedsUpload(ctx context.Context, siteID int64, pid string, presets map[string]theme.Preset) bool {
	if !s.uploads() {
		return false
	}
	it, err := s.Get(ctx, siteID, pid)
	if errors.Is(err, ErrNotFound) || err == nil && it.Trashed() {
		return false
	}
	if err != nil {
		return true
	}
	todo, err := s.notUploaded(ctx, it, presets)
	return err != nil || len(todo) > 0
}

// UploadVariants puts the variants of the site's file pid that are on disk and not in the bucket yet into it, one after
// another, records them and removes the local files. presets are the site's, icons included; admin thumbnails stay. It
// returns how many it recorded, also with an error. The first failure ends it: the next run uploads what is left. A
// file that changes meanwhile ends it too, with no error: the build of its new variants queues their upload. Without a
// public URL, with storage local and for a file that is gone or trashed it does nothing.
func (s *Store) UploadVariants(ctx context.Context, siteID int64, pid string, presets map[string]theme.Preset) (uploaded int, err error) {
	if !s.uploads() {
		return 0, nil
	}
	it, err := s.Get(ctx, siteID, pid)
	if errors.Is(err, ErrNotFound) || err == nil && it.Trashed() {
		return 0, nil // gone meanwhile
	}
	if err != nil {
		return 0, err
	}
	todo, err := s.notUploaded(ctx, it, presets)
	if err != nil {
		return 0, err
	}
	for _, v := range todo {
		ok, err := s.uploadVariant(ctx, it, v)
		if ok {
			uploaded++
		}
		if errors.Is(err, ErrChanged) {
			return uploaded, nil
		}
		if err != nil {
			return uploaded, fmt.Errorf("media: upload %s of %s: %w", v.name(), pid, err)
		}
	}
	return uploaded, nil
}

// uploadVariant puts the file of v under a new key and records it when it is still a current variant of it, the check
// and the row in one transaction; only then the file goes. recorded is false, with no error, for a file that went or
// was recorded meanwhile; an item whose variant it no longer is gives ErrChanged. The object of an upload that is not
// recorded is queued for deletion.
func (s *Store) uploadVariant(ctx context.Context, it Item, v variant) (recorded bool, err error) {
	f, err := os.Open(v.path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	key, err := variantKey(it, v)
	if err != nil {
		return false, err
	}
	pctx, cancel := context.WithTimeout(ctx, transferTimeout)
	err = s.drv.Put(pctx, key, f, st.Size(), storage.PutOptions{MIME: v.p.MIME(), CacheControl: storage.CachePublic})
	cancel()
	if err != nil {
		return false, storageErr(err)
	}
	if s.beforeRecord != nil {
		s.beforeRecord()
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		recorded = false
		cur, err := scanItem(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM core_media WHERE id = ?`, it.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrChanged
		}
		if err != nil {
			return err
		}
		if cur.Trashed() || variantName(cur.source(nil), v.p, v.size) != filepath.Base(v.path) {
			return ErrChanged
		}
		if !fileExists(v.path) {
			return nil
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
			it.ID, v.name(), key)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		recorded = n == 1
		return err
	})
	if err != nil || !recorded {
		s.discard(ctx, key)
		return false, err
	}
	if err := os.Remove(v.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.WarnContext(ctx, "media: remove an uploaded variant from the disk", "path", v.path, "err", err)
	}
	return true, nil
}

// variantKey is a key no object has had, for the variant v of it:
// <site>/v/<pid>/<presetDir>/<size>.<hash8>-<8 hex>.<ext>.
func variantKey(it Item, v variant) (string, error) {
	var tag [4]byte
	if _, err := rand.Read(tag[:]); err != nil {
		return "", err
	}
	name, ext := v.name(), filepath.Ext(v.path)
	return strconv.FormatInt(it.SiteID, 10) + "/v/" + it.PID + "/" + strings.TrimSuffix(name, ext) + "-" + hex.EncodeToString(tag[:]) + ext, nil
}

// ScanUploads calls each for every live file with a variant on disk that UploadVariants would upload (built before the
// bucket had a public URL, or left by a failed upload). It walks the cache dir, since a scan of the presets does not
// name icons and on-demand sizes, and opens no image. presets gives every preset of a site, icons included; when it
// fails, that file is left out. A file whose directory cannot be read does not stop the scan, its error is returned at
// the end; an error from each does. Without a public URL there is nothing to do.
func (s *Store) ScanUploads(ctx context.Context, presets func(ctx context.Context, siteID int64) (map[string]theme.Preset, error),
	each func(siteID int64, pid string) error) error {
	if !s.uploads() || s.cacheDir == "" {
		return nil
	}
	ents, err := os.ReadDir(s.cacheDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("media: upload scan: %w", err)
	}
	var errs []error
	for _, e := range ents {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !e.IsDir() || !ValidPID(e.Name()) {
			continue
		}
		it, err := scanItem(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM core_media WHERE pid = ?`, e.Name()))
		if errors.Is(err, sql.ErrNoRows) || err == nil && it.Trashed() {
			continue // the purge removes it
		}
		if err != nil {
			return fmt.Errorf("media: upload scan: %w", err)
		}
		ps, err := presets(ctx, it.SiteID)
		if err != nil {
			slog.WarnContext(ctx, "media: upload scan: presets of a site", "site", it.SiteID, "err", err)
			continue
		}
		todo, err := s.notUploaded(ctx, it, ps)
		if err != nil {
			errs = append(errs, fmt.Errorf("media: upload scan: %s: %w", it.PID, err))
			continue
		}
		if len(todo) == 0 {
			continue
		}
		if err := each(it.SiteID, it.PID); err != nil {
			return err
		}
	}
	return errors.Join(errs...)
}

// fetchRecorded writes the local file of v from the bucket when v is recorded there. false with no error: v is to be
// built; a row whose object is missing is dropped then, which is announced at once (SetOnForgotten). An object that cannot be read is ErrStorage, not a reason to
// build: what the bucket holds is not encoded again while it does not answer.
func (s *Store) fetchRecorded(ctx context.Context, it Item, v variant) (bool, error) {
	if !s.remote {
		return false, nil
	}
	if fileExists(v.path) {
		return true, nil
	}
	rec, err := s.recorded(ctx, s.db, it.ID)
	if err != nil {
		return false, err
	}
	key := rec[v.name()]
	if key == "" {
		return false, nil
	}
	body, err := s.readObject(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		slog.WarnContext(ctx, "media: an uploaded variant is missing from the bucket; it is built again", "pid", it.PID, "key", key)
		res, err := s.db.ExecContext(ctx, `DELETE FROM core_media_variants WHERE media_id = ? AND name = ? AND object_key = ?`,
			it.ID, v.name(), key)
		if err != nil {
			return false, fmt.Errorf("media: forget the variant %s: %w", key, err)
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			s.forgot(it)
		}
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("media: fetch the variant %s: %w", key, storageErr(err))
	}
	if err := writeAtomic(v.path, body); err != nil {
		return false, fmt.Errorf("media: keep variant: %w", err)
	}
	if v.prune {
		pruneSiblings(v.path)
	}
	return true, nil
}

// readObject reads a whole object.
func (s *Store) readObject(ctx context.Context, key string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	f, err := s.drv.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}
