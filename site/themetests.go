package site

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/uptrace/bun"
)

// Arm is one of the other themes of a theme test with its share of the visitors, in percent.
type Arm struct {
	Theme string `json:"theme"`
	Share int    `json:"share"`
}

// ThemeTest shows a share of a site's visitors another theme. The base theme gets the rest.
type ThemeTest struct {
	Name      string
	Base      string // the site's stored theme, whatever Site.Theme a request was given
	Arms      []Arm
	Running   bool
	StartedAt time.Time // zero in a draft
}

// Themes lists the themes the site is shown in: the base first, then the arms of its test, draft or running; the
// site's theme alone without a test.
func (s Site) Themes() []string {
	if s.Test == nil {
		return []string{s.Theme}
	}
	out := []string{s.Test.Base}
	for _, a := range s.Test.Arms {
		out = append(out, a.Theme)
	}
	return out
}

// Variant is the theme a request of a running test got.
type Variant struct{ Test, Theme string }

type variantKey struct{}

// WithVariant returns ctx carrying v.
func WithVariant(ctx context.Context, v Variant) context.Context {
	return context.WithValue(ctx, variantKey{}, v)
}

// VariantFrom returns the variant stored by WithVariant.
func VariantFrom(ctx context.Context) (Variant, bool) {
	v, ok := ctx.Value(variantKey{}).(Variant)
	return v, ok
}

var (
	// ErrTestRunning refuses a change that a running theme test does not allow.
	ErrTestRunning = errors.New("a theme test is running")
	// ErrNoTest says the site has no theme test to act on.
	ErrNoTest = errors.New("no theme test")
)

const (
	testDraft   = "draft"
	testRunning = "running"
)

// SaveTest stores the site's test as a draft, in place of an earlier draft. A running test is ErrTestRunning.
// by 0 is nobody. The rules of names, themes and shares are the caller's check.
func (s *Store) SaveTest(ctx context.Context, siteID int64, name string, arms []Arm, by int64) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	raw, err := json.Marshal(arms)
	if err != nil {
		return fmt.Errorf("site: save theme test: %w", err)
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO core_theme_tests (site_id, name, arms, status, started_at, updated_at, updated_by)
		 SELECT id, ?, ?, ?, NULL, ?, NULLIF(?, 0) FROM core_sites WHERE id = ?
		 ON CONFLICT (site_id) DO UPDATE SET name = excluded.name, arms = excluded.arms,
		   updated_at = excluded.updated_at, updated_by = excluded.updated_by
		 WHERE core_theme_tests.status = ?`,
		name, string(raw), testDraft, time.Now().UTC().Format(timeFormat), by, siteID, testDraft)
	if err != nil {
		return fmt.Errorf("site: save theme test: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	// Nothing written: there is no such site, or its test runs.
	if _, err := s.ByID(ctx, siteID); err != nil {
		return err
	}
	return ErrTestRunning
}

// StartTest starts the site's draft at now. Without a test it is ErrNoTest, with a running one ErrTestRunning.
func (s *Store) StartTest(ctx context.Context, siteID int64, now time.Time, by int64) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	at := now.UTC().Format(timeFormat)
	res, err := s.db.ExecContext(ctx,
		`UPDATE core_theme_tests SET status = ?, started_at = ?, updated_at = ?, updated_by = NULLIF(?, 0)
		 WHERE site_id = ? AND status = ?`, testRunning, at, at, by, siteID, testDraft)
	if err != nil {
		return fmt.Errorf("site: start theme test: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	var n int
	if err := s.db.QueryRowContext(ctx,
		"SELECT count(*) FROM core_theme_tests WHERE site_id = ?", siteID).Scan(&n); err != nil {
		return fmt.Errorf("site: start theme test: %w", err)
	}
	if n == 0 {
		return ErrNoTest
	}
	return ErrTestRunning
}

// DeleteTest removes the site's test, draft or running; without one it does nothing.
func (s *Store) DeleteTest(ctx context.Context, siteID int64) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	if _, err := s.db.ExecContext(ctx, "DELETE FROM core_theme_tests WHERE site_id = ?", siteID); err != nil {
		return fmt.Errorf("site: delete theme test: %w", err)
	}
	return nil
}

// settleTest fits the site's test to its new theme themeID: a running test ends; a draft loses the arm that became
// the theme, and ends when no arm is left.
func settleTest(ctx context.Context, tx bun.Tx, siteID int64, themeID string) error {
	var status, raw string
	err := tx.QueryRowContext(ctx, "SELECT status, arms FROM core_theme_tests WHERE site_id = ?", siteID).
		Scan(&status, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var arms []Arm
	if status != testRunning {
		if err := json.Unmarshal([]byte(raw), &arms); err != nil {
			return err
		}
		n := len(arms)
		arms = slices.DeleteFunc(arms, func(a Arm) bool { return a.Theme == themeID })
		if len(arms) == n {
			return nil
		}
	}
	if len(arms) == 0 {
		_, err = tx.ExecContext(ctx, "DELETE FROM core_theme_tests WHERE site_id = ?", siteID)
		return err
	}
	left, err := json.Marshal(arms)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE core_theme_tests SET arms = ? WHERE site_id = ?", string(left), siteID)
	return err
}

// withTest fills st.Test; st.Theme is the stored theme of the site.
func (s *Store) withTest(ctx context.Context, st *Site) error {
	var name, raw, status string
	var started sql.NullString
	err := s.db.QueryRowContext(ctx,
		"SELECT name, arms, status, started_at FROM core_theme_tests WHERE site_id = ?", st.ID).
		Scan(&name, &raw, &status, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("site: theme test: %w", err)
	}
	t := &ThemeTest{Name: name, Base: st.Theme, Running: status == testRunning}
	if err := json.Unmarshal([]byte(raw), &t.Arms); err != nil {
		return fmt.Errorf("site: theme test of site %d: %w", st.ID, err)
	}
	if started.Valid {
		if t.StartedAt, err = time.Parse(timeFormat, started.String); err != nil {
			return fmt.Errorf("site: theme test of site %d: %w", st.ID, err)
		}
	}
	st.Test = t
	return nil
}
