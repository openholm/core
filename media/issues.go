package media

import (
	"context"
	"fmt"
)

// MsgFileDeleted is the issue of a use whose file is in the trash or gone (a restored revision).
const MsgFileDeleted = "File deleted"

// AltMessage is the issue of an image use without alt text in an entry of locale.
func AltMessage(locale string) string { return "Alt text " + locale + " needed to publish" }

// Issue is a problem of a use that keeps a draft from going live; Pointer is a JSON pointer into the entry.
type Issue struct{ Pointer, Message string }

// Issues checks the uses of a draft of an entry in locale on the site: a file the site does not have, or has in
// the trash, is "File deleted" at the use; an image use without alt text needs one, at its "alt". A use found by
// shape only (Ref.Loose, in a block of a type no longer offered) is left out: the site does not render
// that block and the editor cannot edit it; it stays indexed as a use. The order is that of refs.
func (s *Store) Issues(ctx context.Context, siteID int64, locale string, refs []Ref) ([]Issue, error) {
	fs, err := files(ctx, s.db, siteID, pidsOf(refs))
	if err != nil {
		return nil, err
	}
	var out []Issue
	for _, r := range refs {
		if r.Loose {
			continue
		}
		f, ok := fs[r.PID]
		switch {
		case !ok || f.trashed:
			out = append(out, Issue{Pointer: r.Path, Message: MsgFileDeleted})
		case r.MissingAlt(f.kind):
			out = append(out, Issue{Pointer: r.Path + "/alt", Message: AltMessage(locale)})
		}
	}
	return out, nil
}

// Foreign returns the refs whose file belongs to another site: a structural error, never stored.
func (s *Store) Foreign(ctx context.Context, siteID int64, refs []Ref) ([]Ref, error) {
	pids := pidsOf(refs)
	if len(pids) == 0 {
		return nil, nil
	}
	in, args := inPIDs(pids, siteID)
	rows, err := s.db.QueryContext(ctx, `SELECT pid FROM core_media WHERE site_id != ? AND pid IN `+in, args...)
	if err != nil {
		return nil, fmt.Errorf("media: foreign files: %w", err)
	}
	defer rows.Close()
	foreign := map[string]bool{}
	for rows.Next() {
		var pid string
		if err := rows.Scan(&pid); err != nil {
			return nil, fmt.Errorf("media: foreign files: %w", err)
		}
		foreign[pid] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("media: foreign files: %w", err)
	}
	var out []Ref
	for _, r := range refs {
		if foreign[r.PID] {
			out = append(out, r)
		}
	}
	return out, nil
}
