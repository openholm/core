package media

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Details are what the admin shows of a file besides its row: texts per locale, how many places use it
// (a video it is the poster of included), the languages it is used without alt text in ("" for a settings use,
// which has none), its tags by name, and a video's poster pid and content version ("" for none).
type Details struct {
	Text       map[string]Text
	Uses       int
	MissingAlt []string
	Tags       []string
	PosterPID  string
	// PosterVersion is the poster image's Item.Version.
	PosterVersion string
}

// Details reads the details of it.
func (s *Store) Details(ctx context.Context, it Item) (Details, error) {
	m, err := s.DetailsOf(ctx, []Item{it})
	if err != nil {
		return Details{}, err
	}
	return m[it.ID], nil
}

// DetailsOf reads the details of items, by id, in a fixed number of queries whatever their count.
func (s *Store) DetailsOf(ctx context.Context, items []Item) (map[int64]Details, error) {
	out := make(map[int64]Details, len(items))
	if len(items) == 0 {
		return out, nil
	}
	ids := make([]any, len(items))
	var posters []any
	for i, it := range items {
		ids[i] = it.ID
		out[it.ID] = Details{Text: map[string]Text{}, MissingAlt: []string{}, Tags: []string{}}
		if it.PosterID != 0 {
			posters = append(posters, it.PosterID)
		}
	}
	in := "(?" + strings.Repeat(", ?", len(ids)-1) + ")"
	edit := func(id int64, f func(d *Details)) {
		d := out[id]
		f(&d)
		out[id] = d
	}
	queries := []struct {
		sql  string
		scan func(rows *sql.Rows) error
	}{
		{`SELECT media_id, locale, alt, caption, credit FROM core_media_text WHERE media_id IN ` + in, func(rows *sql.Rows) error {
			var id int64
			var loc string
			var t Text
			if err := rows.Scan(&id, &loc, &t.Alt, &t.Caption, &t.Credit); err != nil {
				return err
			}
			edit(id, func(d *Details) { d.Text[loc] = t })
			return nil
		}},
		{`SELECT media_id, COUNT(*) FROM core_media_uses WHERE media_id IN ` + in + ` GROUP BY media_id
			UNION ALL SELECT poster_id, COUNT(*) FROM core_media WHERE trashed_at IS NULL AND poster_id IN ` + in + ` GROUP BY poster_id`,
			func(rows *sql.Rows) error {
				var id int64
				var n int
				if err := rows.Scan(&id, &n); err != nil {
					return err
				}
				edit(id, func(d *Details) { d.Uses += n })
				return nil
			}},
		{`SELECT DISTINCT media_id, locale FROM core_media_uses WHERE alt_empty = TRUE AND media_id IN ` + in + ` ORDER BY media_id, locale`,
			func(rows *sql.Rows) error {
				var id int64
				var loc string
				if err := rows.Scan(&id, &loc); err != nil {
					return err
				}
				edit(id, func(d *Details) { d.MissingAlt = append(d.MissingAlt, loc) })
				return nil
			}},
		{`SELECT l.media_id, t.name FROM core_media_tag_links l JOIN core_media_tags t ON t.id = l.tag_id
			WHERE l.media_id IN ` + in + ` ORDER BY lower(t.name)`, func(rows *sql.Rows) error {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			edit(id, func(d *Details) { d.Tags = append(d.Tags, name) })
			return nil
		}},
	}
	args := [][]any{ids, append(append([]any{}, ids...), ids...), ids, ids}
	for i, q := range queries {
		if err := scanRows(ctx, s.db, q.sql, args[i], q.scan); err != nil {
			return nil, fmt.Errorf("media: details: %w", err)
		}
	}
	if len(posters) > 0 {
		type poster struct{ pid, version string }
		pids := map[int64]poster{}
		err := scanRows(ctx, s.db, `SELECT id, pid, sha256 FROM core_media WHERE id IN (?`+strings.Repeat(", ?", len(posters)-1)+`)`, posters,
			func(rows *sql.Rows) error {
				var id int64
				var pid, sha string
				if err := rows.Scan(&id, &pid, &sha); err != nil {
					return err
				}
				pids[id] = poster{pid, Item{SHA256: sha}.Version()}
				return nil
			})
		if err != nil {
			return nil, fmt.Errorf("media: posters: %w", err)
		}
		for _, it := range items {
			if p := pids[it.PosterID]; p.pid != "" {
				edit(it.ID, func(d *Details) { d.PosterPID, d.PosterVersion = p.pid, p.version })
			}
		}
	}
	return out, nil
}

// scanRows runs a query and calls scan for each row.
func scanRows(ctx context.Context, q querier, query string, args []any, scan func(*sql.Rows) error) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Stats are a site's library numbers: live files, their bytes, how many nothing uses and how many are used without
// alt text somewhere; Trashed is how many are in the trash.
type Stats struct {
	Files      int
	Bytes      int64
	Unused     int
	MissingAlt int
	Trashed    int
}

// Stats counts the site's files.
func (s *Store) Stats(ctx context.Context, siteID int64) (Stats, error) {
	var st Stats
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(m.size), 0), COUNT(*) FILTER (WHERE NOT `+usedSQL+`),
		COUNT(*) FILTER (WHERE `+missingAltSQL+`), (SELECT COUNT(*) FROM core_media t WHERE t.site_id = ? AND t.trashed_at IS NOT NULL)
		FROM core_media m WHERE m.site_id = ? AND m.trashed_at IS NULL`, siteID, siteID).
		Scan(&st.Files, &st.Bytes, &st.Unused, &st.MissingAlt, &st.Trashed)
	if err != nil {
		return Stats{}, fmt.Errorf("media: stats: %w", err)
	}
	return st, nil
}
