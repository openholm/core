// Package views keeps the personal saved views of the content lists: a person's named search,
// filters, sort and Table/Cards of one content type on one site. The server stores the view's params as is; the admin
// reads them.
package views

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
)

var (
	// ErrNotFound: no view with that id of that person on that site.
	ErrNotFound = errors.New("saved view not found")
	// ErrNameTaken: the person already has a view of that name for the type.
	ErrNameTaken = errors.New("saved view name taken")
	// ErrInvalid: an empty or too long name, or params that are not a JSON object of at most MaxParams bytes.
	ErrInvalid = errors.New("saved view invalid")
)

// MaxName is the longest name, in characters; MaxParams the largest params, in bytes.
const (
	MaxName   = 80
	MaxParams = 4096
)

// TimeLayout is how times are stored and sent: UTC text.
const TimeLayout = "2006-01-02T15:04:05Z"

// View is one saved view.
type View struct {
	ID, SiteID, UserID   int64
	Type, Name           string
	Params               json.RawMessage
	CreatedAt, UpdatedAt time.Time
}

type row struct {
	bun.BaseModel `bun:"table:core_saved_views"`
	ID            int64  `bun:"id,pk,autoincrement"`
	SiteID        int64  `bun:"site_id"`
	UserID        int64  `bun:"user_id"`
	Type          string `bun:"type"`
	Name          string `bun:"name"`
	Params        string `bun:"params"`
	CreatedAt     string `bun:"created_at"`
	UpdatedAt     string `bun:"updated_at"`
}

func (r row) view() View {
	c, _ := time.Parse(TimeLayout, r.CreatedAt)
	u, _ := time.Parse(TimeLayout, r.UpdatedAt)
	return View{ID: r.ID, SiteID: r.SiteID, UserID: r.UserID, Type: r.Type, Name: r.Name, Params: json.RawMessage(r.Params), CreatedAt: c, UpdatedAt: u}
}

// Store persists saved views.
type Store struct {
	db  *bun.DB
	now func() time.Time
}

// NewStore returns a Store over db (core migrations applied); now is the clock.
func NewStore(db *bun.DB, now func() time.Time) *Store { return &Store{db: db, now: now} }

// cleanName trims name and checks its length.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxName {
		return "", fmt.Errorf("%w: name must have 1 to %d characters", ErrInvalid, MaxName)
	}
	return name, nil
}

// checkParams refuses params that are not one JSON object of at most MaxParams bytes.
func checkParams(p json.RawMessage) error {
	t := bytes.TrimSpace(p)
	if len(t) > MaxParams {
		return fmt.Errorf("%w: params larger than %d bytes", ErrInvalid, MaxParams)
	}
	var obj map[string]json.RawMessage
	if len(t) == 0 || t[0] != '{' || json.Unmarshal(t, &obj) != nil {
		return fmt.Errorf("%w: params must be a JSON object", ErrInvalid)
	}
	return nil
}

func taken(err error) error {
	if db.IsUnique(err, "") {
		return ErrNameTaken
	}
	return err
}

// List returns the views of a person for a type on a site, by name.
func (s *Store) List(ctx context.Context, siteID, userID int64, typ string) ([]View, error) {
	var rows []row
	err := s.db.NewSelect().Model(&rows).
		Where("site_id = ? AND user_id = ? AND type = ?", siteID, userID, typ).
		OrderExpr("name ASC").Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.view())
	}
	return out, nil
}

// Create stores v (its ID and times are set here) and returns it.
func (s *Store) Create(ctx context.Context, v View) (View, error) {
	name, err := cleanName(v.Name)
	if err != nil {
		return View{}, err
	}
	if err := checkParams(v.Params); err != nil {
		return View{}, err
	}
	at := s.now().UTC().Format(TimeLayout)
	r := row{SiteID: v.SiteID, UserID: v.UserID, Type: v.Type, Name: name, Params: string(bytes.TrimSpace(v.Params)), CreatedAt: at, UpdatedAt: at}
	if _, err := s.db.NewInsert().Model(&r).Returning("id").Exec(ctx); err != nil {
		return View{}, taken(err)
	}
	return r.view(), nil
}

// Update renames the view (name non-nil) and/or replaces its params (non-empty) and returns it.
func (s *Store) Update(ctx context.Context, siteID, userID, id int64, name *string, params json.RawMessage) (View, error) {
	var r row
	err := s.db.NewSelect().Model(&r).Where("id = ? AND site_id = ? AND user_id = ?", id, siteID, userID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return View{}, ErrNotFound
	}
	if err != nil {
		return View{}, err
	}
	if name != nil {
		if r.Name, err = cleanName(*name); err != nil {
			return View{}, err
		}
	}
	if len(params) > 0 {
		if err := checkParams(params); err != nil {
			return View{}, err
		}
		r.Params = string(bytes.TrimSpace(params))
	}
	r.UpdatedAt = s.now().UTC().Format(TimeLayout)
	if _, err := s.db.NewUpdate().Model(&r).Column("name", "params", "updated_at").WherePK().Exec(ctx); err != nil {
		return View{}, taken(err)
	}
	return r.view(), nil
}

// Delete removes the view.
func (s *Store) Delete(ctx context.Context, siteID, userID, id int64) error {
	res, err := s.db.NewDelete().TableExpr("core_saved_views").Where("id = ? AND site_id = ? AND user_id = ?", id, siteID, userID).Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
