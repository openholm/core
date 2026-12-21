package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
)

var (
	// ErrNoFolder is a folder the site does not have.
	ErrNoFolder = errors.New("media: no such folder")
	// ErrEmptyName is a display name with nothing in it.
	ErrEmptyName = errors.New("media: empty name")
)

// MaxGroupName caps a folder or tag name, in characters.
const MaxGroupName = 64

// TextPatch changes a file's texts in one language; nil leaves a text as it is.
type TextPatch struct{ Alt, Caption, Credit *string }

// Patch is a change to a file of the library; nil and empty fields change nothing.
type Patch struct {
	// UpdatedAt is the updated_at of the file the change was made on: another one is ErrChanged. Zero skips the
	// check (bulk actions, which carry no version).
	UpdatedAt time.Time
	By        int64
	Name      *string
	Focal     *[2]float64 // x, y in 0…1
	Hidden    *bool
	Folder    *int64 // 0 takes the file out of its folder
	// Tags replaces the file's tags when not nil; AddTags and RemoveTags change some. Tags are named, created on
	// the fly, one per name on the site whatever the ASCII case.
	Tags, AddTags, RemoveTags []string
	Text                      map[string]TextPatch
}

// Update applies p to the site's file pid in one transaction and stamps it when something changed. It returns the
// file, the languages whose default alt text became a new non-empty text (it then fills the uses that have
// none), and whether anything changed: a patch that changes nothing leaves updated_at as it is. A pid the site does
// not have is ErrNotFound; a trashed file ErrTrashed; a stale UpdatedAt ErrChanged; another site's folder
// ErrNoFolder; a blank name ErrEmptyName.
func (s *Store) Update(ctx context.Context, siteID int64, pid string, p Patch) (it Item, newAlts []string, changed bool, err error) {
	if !ValidPID(pid) {
		return Item{}, nil, false, ErrNotFound
	}
	if p.Name != nil && cleanName(*p.Name) == "" {
		return Item{}, nil, false, ErrEmptyName
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newAlts, changed = nil, false // a retried transaction starts over
		cur, err := scanItem(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM core_media WHERE site_id = ? AND pid = ?`, siteID, pid))
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return err
		case cur.Trashed():
			return ErrTrashed
		case !p.UpdatedAt.IsZero() && !cur.UpdatedAt.Equal(p.UpdatedAt):
			return ErrChanged
		}
		var set []string
		var args []any
		if p.Name != nil && displayName(*p.Name) != cur.Name {
			set, args = append(set, "name = ?"), append(args, displayName(*p.Name))
		}
		if p.Focal != nil && (p.Focal[0] != cur.FocalX || p.Focal[1] != cur.FocalY) {
			set, args = append(set, "focal_x = ?", "focal_y = ?"), append(args, p.Focal[0], p.Focal[1])
		}
		if p.Hidden != nil && *p.Hidden != cur.Hidden {
			set, args = append(set, "hidden = ?"), append(args, *p.Hidden)
		}
		if p.Folder != nil && *p.Folder != cur.FolderID {
			if *p.Folder != 0 {
				var n int
				if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM core_media_folders WHERE id = ? AND site_id = ?`, *p.Folder, siteID).Scan(&n); err != nil {
					return err
				}
				if n == 0 {
					return ErrNoFolder
				}
			}
			set, args = append(set, "folder_id = ?"), append(args, nullInt(*p.Folder))
		}
		var textsChanged, tagsChanged bool
		if newAlts, textsChanged, err = setTexts(ctx, tx, cur.ID, p.Text); err != nil {
			return err
		}
		if tagsChanged, err = setTags(ctx, tx, siteID, cur.ID, p); err != nil {
			return err
		}
		if changed = len(set) > 0 || textsChanged || tagsChanged; !changed {
			return nil
		}
		set = append(set, "updated_at = ?", "updated_by = ?", "updated_by_token = ?")
		args = append(args, bump(s.now(), cur.UpdatedAt).Format(timeFormat), nullInt(p.By), tokenOf(ctx), cur.ID)
		_, err = tx.ExecContext(ctx, `UPDATE core_media SET `+strings.Join(set, ", ")+` WHERE id = ?`, args...)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrTrashed) || errors.Is(err, ErrChanged) || errors.Is(err, ErrNoFolder) {
			return Item{}, nil, false, err
		}
		return Item{}, nil, false, fmt.Errorf("media: update %s: %w", pid, err)
	}
	it, err = s.Get(ctx, siteID, pid)
	return it, newAlts, changed, err
}

// setTexts writes the texts of a file by language; it returns the languages whose alt became a new non-empty text
// and whether any text changed.
func setTexts(ctx context.Context, tx bun.Tx, mediaID int64, texts map[string]TextPatch) (newAlts []string, changed bool, err error) {
	for _, loc := range sortedKeys(texts) {
		tp := texts[loc]
		var cur Text
		err := tx.QueryRowContext(ctx, `SELECT alt, caption, credit FROM core_media_text WHERE media_id = ? AND locale = ?`, mediaID, loc).
			Scan(&cur.Alt, &cur.Caption, &cur.Credit)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, false, err
		}
		next := cur
		for _, f := range []struct {
			v   *string
			dst *string
		}{{tp.Alt, &next.Alt}, {tp.Caption, &next.Caption}, {tp.Credit, &next.Credit}} {
			if f.v != nil {
				*f.dst = strings.TrimSpace(*f.v)
			}
		}
		if next == cur {
			continue
		}
		changed = true
		if next.Alt != cur.Alt && next.Alt != "" {
			newAlts = append(newAlts, loc)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO core_media_text (media_id, locale, alt, caption, credit) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (media_id, locale) DO UPDATE SET alt = excluded.alt, caption = excluded.caption, credit = excluded.credit`,
			mediaID, loc, next.Alt, next.Caption, next.Credit); err != nil {
			return nil, false, err
		}
	}
	return newAlts, changed, nil
}

// setTags applies the tag changes of p to a file and reports whether its tags changed.
func setTags(ctx context.Context, tx bun.Tx, siteID, mediaID int64, p Patch) (bool, error) {
	if p.Tags == nil && len(p.AddTags) == 0 && len(p.RemoveTags) == 0 {
		return false, nil
	}
	linked := func() (string, error) {
		var ids string
		agg := db.StringAgg(db.DialectOf(tx), "CAST(t.tag_id AS TEXT)", ",", "t.tag_id")
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(`+agg+`, '') FROM (SELECT tag_id FROM core_media_tag_links
			WHERE media_id = ? ORDER BY tag_id) t`, mediaID).Scan(&ids)
		return ids, err
	}
	before, err := linked()
	if err != nil {
		return false, err
	}
	if p.Tags != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM core_media_tag_links WHERE media_id = ?`, mediaID); err != nil {
			return false, err
		}
	}
	for _, name := range groupNames(append(slices.Clone(p.Tags), p.AddTags...)) {
		id, err := groupID(ctx, tx, tagGroups, siteID, name)
		if err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO core_media_tag_links (media_id, tag_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, mediaID, id); err != nil {
			return false, err
		}
	}
	for _, name := range groupNames(p.RemoveTags) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM core_media_tag_links WHERE media_id = ?
			AND tag_id IN (SELECT id FROM core_media_tags WHERE site_id = ? AND lower(name) = ?)`, mediaID, siteID, asciiLower(name)); err != nil {
			return false, err
		}
	}
	after, err := linked()
	return before != after, err
}

// groupNames trims names, drops blank ones and those equal but for ASCII case to one before, and cuts each to
// MaxGroupName characters.
func groupNames(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		n = GroupName(n)
		if k := asciiLower(n); n != "" && !seen[k] {
			seen[k] = true
			out = append(out, n)
		}
	}
	return out
}

// GroupName is a folder or tag name as kept: trimmed, at most MaxGroupName characters.
func GroupName(n string) string {
	n = cleanName(n)
	if utf8.RuneCountInString(n) > MaxGroupName {
		n = strings.TrimSpace(string([]rune(n)[:MaxGroupName]))
	}
	return n
}

// asciiLower lowers ASCII letters only, as SQLite's NOCASE does.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
