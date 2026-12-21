package media

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/uptrace/bun"
)

// The reference index: core_media_uses records where each file is used, for Where used, Unused, the
// delete rules and the replace impact. Rows come from the uses found in entries and settings values (Refs); a
// file of another site, or one the site does not have, is never recorded.

// EntryOwner names the entry a set of uses belongs to: one language of a document.
type EntryOwner struct {
	SiteID                       int64
	Type, DocID, EntryID, Locale string
}

// EntryUses are the uses of an entry's draft and of its live copy.
type EntryUses struct {
	Owner       EntryOwner
	Draft, Live []Ref
}

// SettingUses are the uses of a settings group's value on a site.
type SettingUses struct {
	Group string
	Refs  []Ref
}

// querier is what the index reads and writes through: the DB or a transaction (the DB has one connection, so
// work inside a transaction must go through it).
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// fileRow is what the index and the checks need of a file.
type fileRow struct {
	id      int64
	kind    string
	trashed bool
}

// files returns the site's files among pids, trashed ones included, by pid.
func files(ctx context.Context, q querier, siteID int64, pids []string) (map[string]fileRow, error) {
	out := map[string]fileRow{}
	if len(pids) == 0 {
		return out, nil
	}
	in, args := inPIDs(pids, siteID)
	rows, err := q.QueryContext(ctx, `SELECT pid, id, kind, trashed_at IS NOT NULL FROM core_media
		WHERE site_id = ? AND pid IN `+in, args...)
	if err != nil {
		return nil, fmt.Errorf("media: files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var pid string
		var f fileRow
		if err := rows.Scan(&pid, &f.id, &f.kind, &f.trashed); err != nil {
			return nil, fmt.Errorf("media: files: %w", err)
		}
		out[pid] = f
	}
	return out, rows.Err()
}

// inPIDs returns "(?, ?…)" for pids (at least one) and the query's arguments: args, then the pids.
func inPIDs(pids []string, args ...any) (string, []any) {
	for _, p := range pids {
		args = append(args, p)
	}
	return "(?" + strings.Repeat(", ?", len(pids)-1) + ")", args
}

// pidsOf lists the distinct pids of refs.
func pidsOf(refs ...[]Ref) []string {
	seen := map[string]bool{}
	var out []string
	for _, rs := range refs {
		for _, r := range rs {
			if !seen[r.PID] {
				seen[r.PID] = true
				out = append(out, r.PID)
			}
		}
	}
	return out
}

// use is one row to write.
type use struct {
	mediaID               int64
	path                  string
	draft, live, altEmpty bool
}

// mergeUses joins the uses of a draft and a live copy into rows: one per file and path.
func mergeUses(fs map[string]fileRow, draft, live []Ref) []*use {
	type key struct {
		id   int64
		path string
	}
	byKey := map[key]*use{}
	var out []*use
	add := func(r Ref, inDraft bool) {
		f, ok := fs[r.PID]
		if !ok {
			return
		}
		k := key{f.id, r.Path}
		u := byKey[k]
		if u == nil {
			u = &use{mediaID: f.id, path: r.Path}
			byKey[k] = u
			out = append(out, u)
		}
		// The draft's alt counts; a use only live keeps the live copy's.
		if inDraft || !u.draft {
			u.altEmpty = !r.Loose && r.MissingAlt(f.kind)
		}
		if inDraft {
			u.draft = true
		} else {
			u.live = true
		}
	}
	for _, r := range draft {
		add(r, true)
	}
	for _, r := range live {
		add(r, false)
	}
	return out
}

func insertEntry(ctx context.Context, q querier, o EntryOwner, draft, live []Ref) error {
	fs, err := files(ctx, q, o.SiteID, pidsOf(draft, live))
	if err != nil {
		return err
	}
	for _, u := range mergeUses(fs, draft, live) {
		if _, err := q.ExecContext(ctx, `INSERT INTO core_media_uses (site_id, media_id, owner, type, doc_id, entry_id, locale,
			path, in_draft, in_live, alt_empty) VALUES (?, ?, 'entry', ?, ?, ?, ?, ?, ?, ?, ?)`,
			o.SiteID, u.mediaID, o.Type, o.DocID, o.EntryID, o.Locale, u.path, u.draft, u.live, u.altEmpty); err != nil {
			return fmt.Errorf("media: index %s: %w", o.EntryID, err)
		}
	}
	return nil
}

// insertSettings records a group's uses; a setting is live at once, so each is in the draft and live.
func insertSettings(ctx context.Context, q querier, siteID int64, refs []Ref) error {
	fs, err := files(ctx, q, siteID, pidsOf(refs))
	if err != nil {
		return err
	}
	for _, u := range mergeUses(fs, refs, refs) {
		if _, err := q.ExecContext(ctx, `INSERT INTO core_media_uses (site_id, media_id, owner, path, in_draft, in_live, alt_empty)
			VALUES (?, ?, 'setting', ?, TRUE, TRUE, ?)`, siteID, u.mediaID, u.path, u.altEmpty); err != nil {
			return fmt.Errorf("media: index settings: %w", err)
		}
	}
	return nil
}

func deleteEntry(ctx context.Context, q querier, siteID int64, entryID string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM core_media_uses WHERE site_id = ? AND owner = 'entry' AND entry_id = ?`, siteID, entryID)
	if err != nil {
		return fmt.Errorf("media: unindex %s: %w", entryID, err)
	}
	return nil
}

// settingsPrefix is the path prefix of a group's uses.
func settingsPrefix(group string) string { return "/settings/" + group + "/" }

// IndexEntry replaces the uses of an entry with those of its draft and live copy, in one transaction.
func (s *Store) IndexEntry(ctx context.Context, o EntryOwner, draft, live []Ref) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := deleteEntry(ctx, tx, o.SiteID, o.EntryID); err != nil {
			return err
		}
		return insertEntry(ctx, tx, o, draft, live)
	})
}

// UnindexEntry forgets the uses of a deleted entry.
func (s *Store) UnindexEntry(ctx context.Context, siteID int64, entryID string) error {
	return deleteEntry(ctx, s.db, siteID, entryID)
}

// IndexSettings replaces the uses of a settings group on a site with refs (paths under /settings/<group>/).
func (s *Store) IndexSettings(ctx context.Context, siteID int64, group string, refs []Ref) error {
	p := settingsPrefix(group)
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// substr, not LIKE: "_" in a group id is a LIKE wildcard.
		if _, err := tx.ExecContext(ctx, `DELETE FROM core_media_uses WHERE site_id = ? AND owner = 'setting'
			AND substr(path, 1, ?) = ?`, siteID, len(p), p); err != nil {
			return fmt.Errorf("media: index settings: %w", err)
		}
		return insertSettings(ctx, tx, siteID, refs)
	})
}

// Reindex replaces every use of the site with the given ones, in one transaction (openholm media reindex). The uses of
// the entries in keep stay as they are: entries in the trash, which no read finds but which may come back.
func (s *Store) Reindex(ctx context.Context, siteID int64, entries []EntryUses, settings []SettingUses, keep []string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		q, args := `DELETE FROM core_media_uses WHERE site_id = ?`, []any{siteID}
		if len(keep) > 0 {
			q, args = q+` AND NOT (owner = 'entry' AND entry_id IN (?))`, append(args, bun.In(keep))
		}
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return fmt.Errorf("media: reindex: %w", err)
		}
		for _, e := range entries {
			if e.Owner.SiteID != siteID {
				return fmt.Errorf("media: reindex: entry %s is not of site %d", e.Owner.EntryID, siteID)
			}
			if err := insertEntry(ctx, tx, e.Owner, e.Draft, e.Live); err != nil {
				return err
			}
		}
		var refs []Ref
		for _, g := range settings {
			refs = append(refs, g.Refs...)
		}
		return insertSettings(ctx, tx, siteID, refs)
	})
}
