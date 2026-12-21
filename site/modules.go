package site

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"openholm.com/core/internal/actor"
)

// ModuleOn reports the raw switch of module for the site. A module without a row is on: existing and new sites get
// every module. Whether the module is in the build, and whether the modules it requires are on, is the caller's
// (app's effective state). A site's switches are read once and kept in memory like its hosts, until a write.
func (s *Store) ModuleOn(ctx context.Context, siteID int64, module string) (bool, error) {
	s.mu.Lock()
	if m, ok := s.mods[siteID]; ok {
		s.mu.Unlock()
		on, set := m[module]
		return on || !set, nil
	}
	gen := s.gen
	s.mu.Unlock()

	rows, err := s.db.QueryContext(ctx, "SELECT module, enabled FROM core_site_modules WHERE site_id = ?", siteID)
	if err != nil {
		return false, fmt.Errorf("site: modules: %w", err)
	}
	defer rows.Close()
	m := map[string]bool{}
	for rows.Next() {
		var name string
		var on bool
		if err := rows.Scan(&name, &on); err != nil {
			return false, fmt.Errorf("site: modules: %w", err)
		}
		m[name] = on
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("site: modules: %w", err)
	}
	s.mu.Lock()
	if s.gen == gen { // no write since the read began
		s.mods[siteID] = m
	}
	s.mu.Unlock()
	on, set := m[module]
	return on || !set, nil
}

// SetModule switches module on or off for the site; by is the user who did it (0: none, a CLI run); the
// token of the actor in ctx is stored with it.
// The data of the module is not touched.
func (s *Store) SetModule(ctx context.Context, siteID int64, module string, on bool, by int64) error {
	defer s.Invalidate() // after the commit, whatever the outcome
	if module == "" {
		return errors.New("site: module is required")
	}
	tok := actor.From(ctx).TokenID // the access token behind the call, if any (0: a session or the CLI)
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO core_site_modules (site_id, module, enabled, updated_at, updated_by, updated_by_token)
		 SELECT id, ?, ?, ?, ?, ? FROM core_sites WHERE id = ?
		 ON CONFLICT (site_id, module) DO UPDATE SET
		   enabled = excluded.enabled, updated_at = excluded.updated_at, updated_by = excluded.updated_by,
		   updated_by_token = excluded.updated_by_token`,
		module, on, time.Now().UTC().Format(timeFormat), sql.NullInt64{Int64: by, Valid: by != 0},
		sql.NullInt64{Int64: tok, Valid: tok != 0}, siteID)
	if err != nil {
		return fmt.Errorf("site: set module: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
