package site

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
)

const timeFormat = "2006-01-02T15:04:05Z"

// Store persists sites, their hosts and module switches. ByHost, Hosts and ModuleOn, read on every public
// request, are served from memory once read; every write method clears that memory (Invalidate), and so does a
// write made elsewhere in this process (the settings store renaming a site). Another copy of Openholm on the database
// clears its own through the change log: Invalidate calls the OnInvalidate hook, and that copy calls
// InvalidateLocal.
type Store struct {
	db           *bun.DB
	onInvalidate func()

	mu     sync.Mutex
	gen    uint64                    // bumped by every Invalidate, so a read that raced a write is not kept
	byHost map[string]Site           // normalized host -> site
	hosts  map[int64][]string        // site id -> its hosts, sorted
	mods   map[int64]map[string]bool // site id -> module -> enabled, for the modules that have a row
}

// NewStore returns a Store over db (core migrations must be applied).
func NewStore(db *bun.DB) *Store {
	return &Store{db: db, byHost: map[string]Site{}, hosts: map[int64][]string{}, mods: map[int64]map[string]bool{}}
}

// SetOnInvalidate sets f to run after each Invalidate: the app appends a change for the other copies. Call it before
// use.
func (s *Store) SetOnInvalidate(f func()) { s.onInvalidate = f }

// Invalidate drops the cached hosts, sites and module switches, here and (through the OnInvalidate hook) in the other
// copies of Openholm; the next reads go to the database. Call it after the change committed.
func (s *Store) Invalidate() {
	s.InvalidateLocal()
	if s.onInvalidate != nil {
		s.onInvalidate()
	}
}

// InvalidateLocal is Invalidate for this process only: what another copy's change asks for.
func (s *Store) InvalidateLocal() {
	s.mu.Lock()
	s.gen++
	clear(s.byHost)
	clear(s.hosts)
	clear(s.mods)
	s.mu.Unlock()
}

// cloneSite copies what a Site points to, so a caller cannot change the cached value.
func cloneSite(st Site) Site {
	st.Locales = slices.Clone(st.Locales)
	if st.Test != nil {
		t := *st.Test
		t.Arms = slices.Clone(t.Arms)
		st.Test = &t
	}
	return st
}

// Create inserts a site with its first host (the primary one) and its default language.
func (s *Store) Create(ctx context.Context, in CreateInput) (Site, error) {
	defer s.Invalidate() // after the commit, whatever the outcome
	host := NormalizeHost(in.Host)
	for _, f := range []struct{ name, val string }{
		{"Name", in.Name}, {"Host", host}, {"DefaultLocale", in.DefaultLocale}, {"Theme", in.Theme},
	} {
		if f.val == "" {
			return Site{}, fmt.Errorf("site: %s is required", f.name)
		}
	}
	if err := CheckLocale(in.DefaultLocale); err != nil {
		return Site{}, err
	}
	if in.URLMode == "" {
		in.URLMode = URLUnprefixed
	}
	if !in.URLMode.Valid() {
		return Site{}, fmt.Errorf("site: %q: %w", in.URLMode, ErrInvalidURLMode)
	}

	var out Site
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx,
			"INSERT INTO core_sites (name, default_locale, theme, url_mode, created_at) VALUES (?, ?, ?, ?, ?) RETURNING id",
			in.Name, in.DefaultLocale, in.Theme, in.URLMode, time.Now().UTC().Format(timeFormat)).Scan(&id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO core_site_hosts (host, site_id, "primary") VALUES (?, ?, TRUE)`, host, id); err != nil {
			if db.IsUnique(err, "host") {
				return fmt.Errorf("site: host %q: %w", host, ErrHostTaken)
			}
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO core_site_locales (site_id, locale, position) VALUES (?, ?, 0)", id, in.DefaultLocale); err != nil {
			return err
		}
		out = Site{ID: id, Name: in.Name, DefaultLocale: in.DefaultLocale, Theme: in.Theme, Host: host,
			PrimaryHost: host, Locales: []Locale{{Code: in.DefaultLocale}}, URLMode: in.URLMode}
		return nil
	})
	if err != nil {
		return Site{}, err
	}
	return out, nil
}

// primaryOf selects the primary host of the site s.id (the first by name if none is marked).
const primaryOf = `COALESCE(
	(SELECT p.host FROM core_site_hosts p WHERE p.site_id = s.id AND p."primary" = TRUE),
	(SELECT MIN(p.host) FROM core_site_hosts p WHERE p.site_id = s.id), '')`

// ByHost resolves the site serving host (any case, optional port, optional trailing dot).
func (s *Store) ByHost(ctx context.Context, host string) (Site, error) {
	host = NormalizeHost(host)
	s.mu.Lock()
	if st, ok := s.byHost[host]; ok {
		s.mu.Unlock()
		return cloneSite(st), nil
	}
	gen := s.gen
	s.mu.Unlock()

	var out Site
	err := s.db.QueryRowContext(ctx,
		`SELECT s.id, s.name, s.default_locale, s.theme, s.url_mode, h.host, `+primaryOf+`
		 FROM core_site_hosts h JOIN core_sites s ON s.id = h.site_id
		 WHERE h.host = ?`, host).
		Scan(&out.ID, &out.Name, &out.DefaultLocale, &out.Theme, &out.URLMode, &out.Host, &out.PrimaryHost)
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrNotFound
	}
	if err != nil {
		return Site{}, fmt.Errorf("site: by host: %w", err)
	}
	if err := s.withLocales(ctx, &out); err != nil {
		return Site{}, err
	}
	s.mu.Lock()
	if s.gen == gen { // no write since the read began
		s.byHost[host] = cloneSite(out)
	}
	s.mu.Unlock()
	return out, nil
}

// siteSelect lists sites with their primary host as Host; a site always has a host.
const siteSelect = `SELECT s.id, s.name, s.default_locale, s.theme, s.url_mode, ` + primaryOf + ` FROM core_sites s`

// ByID returns the site with the given id, or ErrNotFound.
func (s *Store) ByID(ctx context.Context, id int64) (Site, error) {
	var out Site
	err := s.db.QueryRowContext(ctx, siteSelect+" WHERE s.id = ?", id).
		Scan(&out.ID, &out.Name, &out.DefaultLocale, &out.Theme, &out.URLMode, &out.Host)
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrNotFound
	}
	if err != nil {
		return Site{}, fmt.Errorf("site: by id: %w", err)
	}
	out.PrimaryHost = out.Host
	if err := s.withLocales(ctx, &out); err != nil {
		return Site{}, err
	}
	return out, nil
}

// List returns every site, by id.
func (s *Store) List(ctx context.Context) ([]Site, error) {
	rows, err := s.db.QueryContext(ctx, siteSelect+" ORDER BY s.id")
	if err != nil {
		return nil, fmt.Errorf("site: list: %w", err)
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		var st Site
		if err := rows.Scan(&st.ID, &st.Name, &st.DefaultLocale, &st.Theme, &st.URLMode, &st.Host); err != nil {
			return nil, fmt.Errorf("site: list: %w", err)
		}
		st.PrimaryHost = st.Host
		out = append(out, st)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("site: list: %w", err)
	}
	rows.Close()
	for i := range out {
		if err := s.withLocales(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// withLocales fills st.Locales in the site's order, and st.Test.
func (s *Store) withLocales(ctx context.Context, st *Site) error {
	rows, err := s.db.QueryContext(ctx,
		"SELECT locale, hidden FROM core_site_locales WHERE site_id = ? ORDER BY position, locale", st.ID)
	if err != nil {
		return fmt.Errorf("site: locales: %w", err)
	}
	defer rows.Close()
	st.Locales = []Locale{}
	for rows.Next() {
		var l Locale
		if err := rows.Scan(&l.Code, &l.Hidden); err != nil {
			return fmt.Errorf("site: locales: %w", err)
		}
		st.Locales = append(st.Locales, l)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	return s.withTest(ctx, st)
}

// AddLocale adds a shown language at the end of the site's list. The code must be a short language tag
// (ErrInvalidLocale) the site does not have yet (ErrLocaleExists). Content checks are the caller's
// (the app's locale guards).
func (s *Store) AddLocale(ctx context.Context, siteID int64, code string) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	if err := CheckLocale(code); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO core_site_locales (site_id, locale, position)
		 SELECT id, ?, (SELECT COALESCE(MAX(position), -1) + 1 FROM core_site_locales WHERE site_id = ?)
		 FROM core_sites WHERE id = ?`, code, siteID, siteID)
	if db.IsUnique(err, "locale") {
		return fmt.Errorf("site: %q: %w", code, ErrLocaleExists)
	}
	if err != nil {
		return fmt.Errorf("site: add locale: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetLocaleHidden hides a language (its pages answer 404) or shows it again. The default language
// cannot be hidden.
func (s *Store) SetLocaleHidden(ctx context.Context, siteID int64, code string, hidden bool) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	st, err := s.ByID(ctx, siteID)
	if err != nil {
		return err
	}
	if hidden && code == st.DefaultLocale {
		return fmt.Errorf("site: %q is the default language and cannot be hidden", code)
	}
	res, err := s.db.ExecContext(ctx,
		"UPDATE core_site_locales SET hidden = ? WHERE site_id = ? AND locale = ?", hidden, siteID, code)
	if err != nil {
		return fmt.Errorf("site: set locale hidden: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("site: %q: %w", code, ErrNoLocale)
	}
	return nil
}

// SetTheme switches the site to the theme themeID and settles its theme test: a running one ends, a draft loses the
// arm that became the theme. Whether the theme is in the build is the caller's check.
func (s *Store) SetTheme(ctx context.Context, siteID int64, themeID string) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	if themeID == "" {
		return errors.New("site: Theme is required")
	}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE core_sites SET theme = ? WHERE id = ?", themeID, siteID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return settleTest(ctx, tx, siteID, themeID)
	})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("site: set theme: %w", err)
	}
	return err
}

// SetURLMode switches the site to mode (ErrInvalidURLMode if it is neither unprefixed nor prefixed). Nothing
// else changes: redirects for the old addresses are the caller's.
func (s *Store) SetURLMode(ctx context.Context, siteID int64, mode URLMode) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	if !mode.Valid() {
		return fmt.Errorf("site: %q: %w", mode, ErrInvalidURLMode)
	}
	res, err := s.db.ExecContext(ctx, "UPDATE core_sites SET url_mode = ? WHERE id = ?", mode, siteID)
	if err != nil {
		return fmt.Errorf("site: set URL mode: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AddHost adds a host (not primary) to the site; a host of any site is ErrHostTaken.
func (s *Store) AddHost(ctx context.Context, siteID int64, host string) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	host = NormalizeHost(host)
	if host == "" {
		return errors.New("site: Host is required")
	}
	res, err := s.db.ExecContext(ctx,
		"INSERT INTO core_site_hosts (host, site_id) SELECT ?, id FROM core_sites WHERE id = ?", host, siteID)
	if db.IsUnique(err, "host") {
		return fmt.Errorf("site: host %q: %w", host, ErrHostTaken)
	}
	if err != nil {
		return fmt.Errorf("site: add host: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RemoveHost removes a host of the site. The last host and the primary one cannot be removed.
func (s *Store) RemoveHost(ctx context.Context, siteID int64, host string) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	host = NormalizeHost(host)
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var primary bool
		var n int
		err := tx.QueryRowContext(ctx,
			`SELECT "primary", (SELECT count(*) FROM core_site_hosts WHERE site_id = ?)
			 FROM core_site_hosts WHERE host = ? AND site_id = ?`, siteID, host, siteID).Scan(&primary, &n)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("site: %q is %w", host, ErrNoSuchHost)
		case err != nil:
			return fmt.Errorf("site: remove host: %w", err)
		case n == 1:
			return fmt.Errorf("site: %q is %w", host, ErrLastHost)
		case primary:
			return fmt.Errorf("site: %q is %w", host, ErrPrimaryHost)
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM core_site_hosts WHERE host = ?", host)
		return err
	})
}

// SetPrimaryHost makes host, a host of the site, its primary one.
func (s *Store) SetPrimaryHost(ctx context.Context, siteID int64, host string) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	host = NormalizeHost(host)
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx,
			"SELECT count(*) FROM core_site_hosts WHERE host = ? AND site_id = ?", host, siteID).Scan(&n); err != nil {
			return fmt.Errorf("site: set primary host: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("site: %q is %w", host, ErrNoSuchHost)
		}
		// Two statements: the unique index allows one primary per site at any moment.
		if _, err := tx.ExecContext(ctx, `UPDATE core_site_hosts SET "primary" = FALSE WHERE site_id = ?`, siteID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE core_site_hosts SET "primary" = TRUE WHERE host = ?`, host)
		return err
	})
}

// Hosts lists every host of the site, sorted.
func (s *Store) Hosts(ctx context.Context, id int64) ([]string, error) {
	s.mu.Lock()
	if hs, ok := s.hosts[id]; ok {
		s.mu.Unlock()
		return slices.Clone(hs), nil
	}
	gen := s.gen
	s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, "SELECT host FROM core_site_hosts WHERE site_id = ? ORDER BY host", id)
	if err != nil {
		return nil, fmt.Errorf("site: hosts: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, fmt.Errorf("site: hosts: %w", err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.gen == gen { // no write since the read began
		s.hosts[id] = slices.Clone(out)
	}
	s.mu.Unlock()
	return out, nil
}

// AllHosts lists the hosts of every site, sorted.
func (s *Store) AllHosts(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT host FROM core_site_hosts ORDER BY host")
	if err != nil {
		return nil, fmt.Errorf("site: all hosts: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, fmt.Errorf("site: all hosts: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
