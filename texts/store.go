// Package texts keeps a site's overrides of the public texts (the strings a theme, a module or the core reads with
// .T): one value per site, language and key. The store does not check what it keeps; the app does before a save.
package texts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/module"
)

// TimeLayout is how times are stored and sent: UTC text.
const TimeLayout = "2006-01-02T15:04:05Z"

// Row is one override. Value is what a strings file holds for the key: a JSON string or a plural object.
type Row struct {
	Locale, Key string
	Value       json.RawMessage
	UpdatedAt   time.Time
}

// Change sets the override of Key in Locale to Value; an Empty value removes it.
type Change struct {
	Locale, Key string
	Value       json.RawMessage
}

type row struct {
	bun.BaseModel `bun:"table:core_strings"`
	Locale        string `bun:"locale"`
	Key           string `bun:"key"`
	Value         string `bun:"value"`
	UpdatedAt     string `bun:"updated_at"`
}

// Store persists the overrides.
type Store struct {
	db  *bun.DB
	now func() time.Time
}

// NewStore returns a Store over db (core migrations applied); now is the clock.
func NewStore(db *bun.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, now: now}
}

// Empty reports whether v removes an override: nothing, null, "" or {}.
func Empty(v json.RawMessage) bool {
	t := bytes.TrimSpace(v)
	if len(t) == 0 || string(t) == "null" || string(t) == `""` {
		return true
	}
	var obj map[string]json.RawMessage
	return t[0] == '{' && json.Unmarshal(t, &obj) == nil && len(obj) == 0
}

// List returns the overrides of a site, by language, then key.
func (s *Store) List(ctx context.Context, siteID int64) ([]Row, error) {
	var rows []row
	if err := s.db.NewSelect().Model(&rows).Where("site_id = ?", siteID).OrderExpr("locale ASC, key ASC").Scan(ctx); err != nil {
		return nil, fmt.Errorf("texts: list: %w", err)
	}
	out := make([]Row, len(rows))
	for i, r := range rows {
		at, _ := time.Parse(TimeLayout, r.UpdatedAt)
		out[i] = Row{Locale: r.Locale, Key: r.Key, Value: json.RawMessage(r.Value), UpdatedAt: at}
	}
	return out, nil
}

// Put applies changes in one transaction: each sets or removes one override; other overrides stay. by is the user
// (0: none); the token behind the write comes from ctx (module.ActorFrom).
func (s *Store) Put(ctx context.Context, siteID int64, changes []Change, by int64) error {
	at := s.now().UTC().Format(TimeLayout)
	token := module.ActorFrom(ctx).TokenID
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for _, c := range changes {
			var err error
			if Empty(c.Value) {
				_, err = tx.ExecContext(ctx, "DELETE FROM core_strings WHERE site_id = ? AND locale = ? AND key = ?", siteID, c.Locale, c.Key)
			} else {
				_, err = tx.ExecContext(ctx,
					`INSERT INTO core_strings (site_id, locale, key, value, updated_at, updated_by, updated_by_token)
					 VALUES (?, ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0))
					 ON CONFLICT (site_id, locale, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at,
					   updated_by = excluded.updated_by, updated_by_token = excluded.updated_by_token`,
					siteID, c.Locale, c.Key, string(bytes.TrimSpace(c.Value)), at, by, token)
			}
			if err != nil {
				return fmt.Errorf("texts: put %s/%s: %w", c.Locale, c.Key, err)
			}
		}
		return nil
	})
}
