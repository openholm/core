package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Texts returns the file's default alt text and caption by language code; languages without one are left
// out of each.
func (s *Store) Texts(ctx context.Context, it Item) (alts, captions map[string]string, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT locale, alt, caption FROM core_media_text WHERE media_id = ? AND (alt != '' OR caption != '')`, it.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("media: texts of %s: %w", it.PID, err)
	}
	defer rows.Close()
	alts, captions = map[string]string{}, map[string]string{}
	for rows.Next() {
		var locale, alt, caption string
		if err := rows.Scan(&locale, &alt, &caption); err != nil {
			return nil, nil, fmt.Errorf("media: texts of %s: %w", it.PID, err)
		}
		if alt != "" {
			alts[locale] = alt
		}
		if caption != "" {
			captions[locale] = caption
		}
	}
	return alts, captions, rows.Err()
}

// PosterPID is the pid of a video's poster image; "" when it has none.
func (s *Store) PosterPID(ctx context.Context, it Item) (string, error) {
	if it.PosterID == 0 {
		return "", nil
	}
	var pid string
	err := s.db.QueryRowContext(ctx, `SELECT pid FROM core_media WHERE id = ? AND site_id = ?`, it.PosterID, it.SiteID).Scan(&pid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("media: poster of %s: %w", it.PID, err)
	}
	return pid, nil
}

// DefaultAltsIn returns the default alt text in locale of the site's live files among pids, by pid; files without
// one, and files in the trash, are left out.
func (s *Store) DefaultAltsIn(ctx context.Context, siteID int64, locale string, pids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(pids) == 0 {
		return out, nil
	}
	in, args := inPIDs(pids, siteID, locale)
	rows, err := s.db.QueryContext(ctx, `SELECT m.pid, t.alt FROM core_media m JOIN core_media_text t ON t.media_id = m.id
		WHERE m.site_id = ? AND m.trashed_at IS NULL AND t.locale = ? AND t.alt != '' AND m.pid IN `+in, args...)
	if err != nil {
		return nil, fmt.Errorf("media: default alt: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var pid, alt string
		if err := rows.Scan(&pid, &alt); err != nil {
			return nil, fmt.Errorf("media: default alt: %w", err)
		}
		out[pid] = alt
	}
	return out, rows.Err()
}
