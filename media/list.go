package media

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ListQuery picks a site's live files for a picker or the library, or with Trashed the files in
// its trash. Zero fields filter nothing.
type ListQuery struct {
	SiteID int64
	// Library keeps hidden files too: they are left out of pickers only.
	Library bool
	// Trashed lists the trash instead, hidden files too: the file trashed last first, whatever Sort says.
	Trashed bool
	// Q matches the display name or an alt text in any language, ignoring ASCII case.
	Q     string
	Kinds []string
	// Unused keeps the files nothing uses; MissingAlt those used somewhere without alt text.
	Unused, MissingAlt bool
	// By keeps the files that user uploaded; From and To those uploaded at or after From and before To.
	By       int64
	From, To time.Time
	// Folder keeps the files of that folder; NoFolder those in none. Tag keeps the files with that tag.
	Folder   int64
	NoFolder bool
	Tag      int64
	// Sort is SortNewest (""), SortOldest, SortName or SortSize; After is the cursor of the previous page's last file.
	Sort  string
	After string
	Limit int
}

// Orders of List.
const (
	SortNewest = "newest"
	SortOldest = "oldest"
	SortName   = "name" // A to Z, ignoring ASCII case
	SortSize   = "size" // largest first
)

// DefaultListLimit and MaxListLimit bound a page of List.
const (
	DefaultListLimit = 50
	MaxListLimit     = 100
)

// ErrCursor is a cursor List did not make.
var ErrCursor = errors.New("media: not a cursor of this list")

// cursor is where a page ends: the last file's id, name, size and (in the trash) when it was trashed, so every sort can
// go on after it.
type cursor struct {
	ID      int64  `json:"i"`
	Name    string `json:"n"`
	Size    int64  `json:"s"`
	Trashed string `json:"t,omitempty"`
}

// Cursor is the cursor of a page that ends with it.
func (it Item) Cursor() string {
	c := cursor{ID: it.ID, Name: it.Name, Size: it.Size}
	if it.Trashed() {
		c.Trashed = it.TrashedAt.UTC().Format(timeFormat)
	}
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func parseCursor(s string) (cursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	var c cursor
	if err != nil || json.Unmarshal(b, &c) != nil || c.ID <= 0 {
		return cursor{}, ErrCursor
	}
	return c, nil
}

// likeEscape makes s a literal LIKE pattern part (escape character '\').
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// List returns one page of the files q picks and whether more follow. A bad After is ErrCursor.
func (s *Store) List(ctx context.Context, q ListQuery) (items []Item, more bool, err error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultListLimit
	}
	limit = min(limit, MaxListLimit)
	where := []string{"m.site_id = ?", "m.trashed_at IS NULL"}
	if q.Trashed {
		where[1] = "m.trashed_at IS NOT NULL"
	}
	args := []any{q.SiteID}
	add := func(cond string, a ...any) {
		where, args = append(where, cond), append(args, a...)
	}
	if !q.Library && !q.Trashed {
		add("m.hidden = FALSE")
	}
	if term := strings.TrimSpace(q.Q); term != "" {
		// The term is lowered in Go as lower() lowers the columns: ASCII only, in SQLite and in Postgres over COLLATE
		// "C" (lower(?) there follows the database locale, and "Ёж" would not find "Ёж").
		pat := "%" + likeEscape(asciiLower(term)) + "%"
		add(`(lower(m.name) LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM core_media_text t WHERE t.media_id = m.id AND lower(t.alt) LIKE ? ESCAPE '\'))`, pat, pat)
	}
	if len(q.Kinds) > 0 {
		kinds := make([]any, len(q.Kinds))
		for i, k := range q.Kinds {
			kinds[i] = k
		}
		add("m.kind IN (?"+strings.Repeat(", ?", len(kinds)-1)+")", kinds...)
	}
	if q.Unused {
		add("NOT " + usedSQL)
	}
	if q.MissingAlt {
		add(missingAltSQL)
	}
	if q.By != 0 {
		add("m.created_by = ?", q.By)
	}
	if !q.From.IsZero() {
		add("m.created_at >= ?", q.From.UTC().Format(timeFormat))
	}
	if !q.To.IsZero() {
		add("m.created_at < ?", q.To.UTC().Format(timeFormat))
	}
	if q.Folder != 0 {
		add("m.folder_id = ?", q.Folder)
	}
	if q.NoFolder {
		add("m.folder_id IS NULL")
	}
	if q.Tag != 0 {
		add("EXISTS (SELECT 1 FROM core_media_tag_links l WHERE l.media_id = m.id AND l.tag_id = ?)", q.Tag)
	}
	order := "m.id DESC"
	switch {
	case q.Trashed:
		order = "m.trashed_at DESC, m.id DESC"
	case q.Sort == SortOldest:
		order = "m.id"
	case q.Sort == SortName:
		order = "lower(m.name), m.id"
	case q.Sort == SortSize:
		order = "m.size DESC, m.id DESC"
	}
	if q.After != "" {
		c, err := parseCursor(q.After)
		if err != nil {
			return nil, false, err
		}
		switch {
		case q.Trashed:
			if c.Trashed == "" {
				return nil, false, ErrCursor
			}
			add("(m.trashed_at < ? OR (m.trashed_at = ? AND m.id < ?))", c.Trashed, c.Trashed, c.ID)
		case q.Sort == SortOldest:
			add("m.id > ?", c.ID)
		case q.Sort == SortName:
			name := asciiLower(c.Name) // as the search term above
			add("(lower(m.name) > ? OR (lower(m.name) = ? AND m.id > ?))", name, name, c.ID)
		case q.Sort == SortSize:
			add("(m.size < ? OR (m.size = ? AND m.id < ?))", c.Size, c.Size, c.ID)
		default:
			add("m.id < ?", c.ID)
		}
	}
	args = append(args, limit+1)
	// The bare column names are m's: the subqueries name their own tables.
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM core_media m WHERE `+strings.Join(where, " AND ")+
		` ORDER BY `+order+` LIMIT ?`, args...)
	if err != nil {
		return nil, false, fmt.Errorf("media: list: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, false, fmt.Errorf("media: list: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("media: list: %w", err)
	}
	if len(items) > limit {
		return items[:limit], true, nil
	}
	return items, false, nil
}

// SetCredit fills the credit of it with credit in every one of locales that has none yet ("From URL" credits the
// source host).
func (s *Store) SetCredit(ctx context.Context, it Item, locales []string, credit string) error {
	for _, loc := range locales {
		_, err := s.db.ExecContext(ctx, `INSERT INTO core_media_text (media_id, locale, credit) VALUES (?, ?, ?)
			ON CONFLICT (media_id, locale) DO UPDATE SET credit = excluded.credit WHERE core_media_text.credit = ''`, it.ID, loc, credit)
		if err != nil {
			return fmt.Errorf("media: credit of %s: %w", it.PID, err)
		}
	}
	return nil
}
