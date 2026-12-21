package media

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

// SiteFile is where the bytes of one file live: the original's storage key, and the pid that names its variants.
type SiteFile struct{ PID, Key string }

// SiteFiles lists the files of the site, those in the trash too. Read them before the site's rows go: the storage has
// no listing, so the keys in the rows are the only way to the originals.
func (s *Store) SiteFiles(ctx context.Context, siteID int64) ([]SiteFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT pid, storage_key FROM core_media WHERE site_id = ? ORDER BY id`, siteID)
	if err != nil {
		return nil, fmt.Errorf("media: site files: %w", err)
	}
	defer rows.Close()
	var out []SiteFile
	for rows.Next() {
		var f SiteFile
		if err := rows.Scan(&f.PID, &f.Key); err != nil {
			return nil, fmt.Errorf("media: site files: %w", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("media: site files: %w", err)
	}
	return out, nil
}

// QueueSiteFiles queues the bucket objects of the site's files, those in the trash too: the originals and the uploaded
// variants. Call it in the transaction that deletes the site, before its rows go. With storage local it does nothing.
func (s *Store) QueueSiteFiles(ctx context.Context, db bun.IDB, siteID int64) error {
	if !s.remote {
		return nil
	}
	_, err := db.ExecContext(ctx, `INSERT INTO core_storage_deletes (object_key, queued_at)
		SELECT storage_key, ? FROM core_media WHERE site_id = ?
		UNION ALL SELECT v.object_key, ? FROM core_media_variants v JOIN core_media m ON m.id = v.media_id WHERE m.site_id = ?
		ON CONFLICT DO NOTHING`,
		s.now().UTC().Format(timeFormat), siteID, s.now().UTC().Format(timeFormat), siteID)
	if err != nil {
		return fmt.Errorf("media: queue the site's files: %w", err)
	}
	return nil
}

// DropFiles deletes the originals and the variants of files no row points at any more (those of a deleted site). What
// is in the bucket is left to the queue (QueueSiteFiles). As in PurgeTrash a failure is logged and leaves an orphan; failed counts the files that kept their original or
// their variants. A file already gone is no failure.
func (s *Store) DropFiles(ctx context.Context, files []SiteFile) (failed int) {
	for _, f := range files {
		ok := s.remote || s.dropKey(ctx, f.Key)
		if !s.dropVariants(f.PID) {
			ok = false
		}
		if !ok {
			failed++
		}
	}
	return failed
}
