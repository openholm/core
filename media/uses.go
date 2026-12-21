package media

import (
	"context"
	"fmt"
)

// Owners of a use besides the index's 'entry' and 'setting': a video showing the file as its poster frame.
const OwnerPoster = "poster"

// Use is one place a file is used (Where used): a field of an entry, a settings value, or the poster of a
// live video (Owner OwnerPoster, DocID the video's pid, Name its display name).
type Use struct {
	Owner, Type, DocID, EntryID, Locale, Path string
	InDraft, InLive, AltEmpty                 bool
	Name                                      string
}

// usedSQL is true for a file m that is used: indexed somewhere, or the poster of a live video.
const usedSQL = `(EXISTS (SELECT 1 FROM core_media_uses u WHERE u.media_id = m.id)
	OR EXISTS (SELECT 1 FROM core_media v WHERE v.poster_id = m.id AND v.trashed_at IS NULL))`

// missingAltSQL is true for a file m used somewhere without alt text.
const missingAltSQL = `EXISTS (SELECT 1 FROM core_media_uses u WHERE u.media_id = m.id AND u.alt_empty = TRUE)`

// Uses lists where it is used: entries by type, entry and path, then the videos it is the poster of, then settings.
func (s *Store) Uses(ctx context.Context, it Item) ([]Use, error) {
	return uses(ctx, s.db, it)
}

func uses(ctx context.Context, q querier, it Item) ([]Use, error) {
	rows, err := q.QueryContext(ctx, `SELECT owner, type, doc_id, entry_id, locale, path, in_draft, in_live, alt_empty, ''
		FROM core_media_uses WHERE media_id = ?
		UNION ALL SELECT ?, '', pid, '', '', '', TRUE, TRUE, FALSE, name FROM core_media WHERE poster_id = ? AND trashed_at IS NULL
		ORDER BY 1, 2, 4, 6, 3`, it.ID, OwnerPoster, it.ID)
	if err != nil {
		return nil, fmt.Errorf("media: uses of %s: %w", it.PID, err)
	}
	defer rows.Close()
	out := []Use{}
	for rows.Next() {
		var u Use
		if err := rows.Scan(&u.Owner, &u.Type, &u.DocID, &u.EntryID, &u.Locale, &u.Path, &u.InDraft, &u.InLive, &u.AltEmpty, &u.Name); err != nil {
			return nil, fmt.Errorf("media: uses of %s: %w", it.PID, err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
