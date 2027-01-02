package auth

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/module"
)

var (
	// ErrRoleInUse means the role is still assigned to someone.
	ErrRoleInUse = errors.New("auth: role is in use")
	// ErrRoleName means the role name is empty or taken.
	ErrRoleName = errors.New("auth: role name is empty or already taken")
)

// Role is a named set of permissions. Key is set for the default roles only.
type Role struct {
	ID          int64
	Key, Name   string
	Permissions []string // sorted
	Users       int      // assignments (user x site) using the role
}

// Member is a user with a role on one site.
type Member struct {
	User
	RoleID  int64
	Locales []string // languages the member is limited to; nil is all
}

// encodeLocales stores locale codes as a sorted, de-duplicated JSON array; nil is "[]".
func encodeLocales(locales []string) string {
	l := slices.Clone(locales)
	slices.Sort(l)
	l = slices.Compact(l)
	if l == nil {
		l = []string{}
	}
	b, _ := json.Marshal(l) // a string slice always marshals
	return string(b)
}

// decodeLocales reads a stored array; an empty one is nil (all languages). Unreadable text is an
// error, so a damaged limit never widens into access to every language.
func decodeLocales(raw string) ([]string, error) {
	var l []string
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		return nil, fmt.Errorf("bad locales %q: %w", raw, err)
	}
	if len(l) == 0 {
		return nil, nil
	}
	return l, nil
}

// SyncPermissions registers the permission ids and grants each one to admin and to the default roles it names,
// once per role and permission: a removed grant stays removed, a deleted default role gets nothing, and a default
// role added later still gets the permissions that name it.
func (s *Store) SyncPermissions(ctx context.Context, perms []module.Permission) error {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for _, p := range perms {
			// core_permissions_seen is what an older build reads.
			if _, err := tx.ExecContext(ctx, "INSERT INTO core_permissions_seen (permission) VALUES (?) ON CONFLICT DO NOTHING", p.ID); err != nil {
				return err
			}
			for _, k := range append([]string{"admin"}, p.Defaults...) {
				res, err := tx.ExecContext(ctx, "INSERT INTO core_role_grants_seen (role_key, permission) VALUES (?, ?) ON CONFLICT DO NOTHING", k, p.ID)
				if err != nil {
					return err
				}
				if n, err := res.RowsAffected(); err != nil {
					return err
				} else if n == 0 {
					continue
				}
				if _, err := tx.ExecContext(ctx,
					"INSERT INTO core_role_permissions (role_id, permission) SELECT id, ? FROM core_roles WHERE key = ? ON CONFLICT DO NOTHING",
					p.ID, k); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("auth: sync permissions: %w", err)
	}
	ids := make([]string, len(perms))
	for i, p := range perms {
		ids[i] = p.ID
	}
	slices.Sort(ids)
	s.mu.Lock()
	s.registered = ids
	s.mu.Unlock()
	return nil
}

// registeredIDs returns the permission ids of the last sync.
func (s *Store) registeredIDs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.registered)
}

// ListRoles returns every role with its permissions and usage, by id.
func (s *Store) ListRoles(ctx context.Context) ([]Role, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.key, r.name,
		(SELECT count(*) FROM core_user_site_roles u WHERE u.role_id = r.id) FROM core_roles r ORDER BY r.id`)
	if err != nil {
		return nil, fmt.Errorf("auth: list roles: %w", err)
	}
	var roles []Role
	idx := map[int64]int{}
	for rows.Next() {
		var r Role
		var key sql.NullString
		if err := rows.Scan(&r.ID, &key, &r.Name, &r.Users); err != nil {
			rows.Close()
			return nil, fmt.Errorf("auth: list roles: %w", err)
		}
		r.Key = key.String
		r.Permissions = []string{}
		idx[r.ID] = len(roles)
		roles = append(roles, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close() // one connection: finish this query before the next

	prows, err := s.db.QueryContext(ctx, "SELECT role_id, permission FROM core_role_permissions ORDER BY permission")
	if err != nil {
		return nil, fmt.Errorf("auth: list roles: %w", err)
	}
	defer prows.Close()
	for prows.Next() {
		var id int64
		var perm string
		if err := prows.Scan(&id, &perm); err != nil {
			return nil, fmt.Errorf("auth: list roles: %w", err)
		}
		if i, ok := idx[id]; ok { // a role created after the first query has no row here
			roles[i].Permissions = append(roles[i].Permissions, perm)
		}
	}
	return roles, prows.Err()
}

// role reads one role inside tx.
func role(ctx context.Context, tx bun.Tx, id int64) (Role, error) {
	r := Role{ID: id, Permissions: []string{}}
	var key sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT key, name,
		(SELECT count(*) FROM core_user_site_roles WHERE role_id = ?) FROM core_roles WHERE id = ?`, id, id).Scan(&key, &r.Name, &r.Users)
	if errors.Is(err, sql.ErrNoRows) {
		return Role{}, ErrNotFound
	}
	if err != nil {
		return Role{}, err
	}
	r.Key = key.String
	rows, err := tx.QueryContext(ctx, "SELECT permission FROM core_role_permissions WHERE role_id = ? ORDER BY permission", id)
	if err != nil {
		return Role{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return Role{}, err
		}
		r.Permissions = append(r.Permissions, p)
	}
	return r, rows.Err()
}

// setPermissions replaces the role's grants with perms (deduplicated).
func setPermissions(ctx context.Context, tx bun.Tx, id int64, perms []string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM core_role_permissions WHERE role_id = ?", id); err != nil {
		return err
	}
	for _, p := range perms {
		if _, err := tx.ExecContext(ctx, "INSERT INTO core_role_permissions (role_id, permission) VALUES (?, ?) ON CONFLICT DO NOTHING", id, p); err != nil {
			return err
		}
	}
	return nil
}

// CreateRole adds a role. Whether the permission ids exist is the caller's check.
func (s *Store) CreateRole(ctx context.Context, name string, perms []string) (Role, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Role{}, ErrRoleName
	}
	var out Role
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, "INSERT INTO core_roles (name) VALUES (?) RETURNING id", name).Scan(&id)
		if err != nil {
			return err
		}
		if err := setPermissions(ctx, tx, id, perms); err != nil {
			return err
		}
		out, err = role(ctx, tx, id)
		return err
	})
	return out, roleErr("create", err)
}

// UpdateRole renames a role and replaces its permissions.
func (s *Store) UpdateRole(ctx context.Context, id int64, name string, perms []string) (Role, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Role{}, ErrRoleName
	}
	var out Role
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := affected(tx.ExecContext(ctx, "UPDATE core_roles SET name = ? WHERE id = ?", name, id)); err != nil {
			return err
		}
		if err := setPermissions(ctx, tx, id, perms); err != nil {
			return err
		}
		var err error
		out, err = role(ctx, tx, id)
		return err
	})
	return out, roleErr("update", err)
}

// roleErr maps a unique-name violation to ErrRoleName and wraps other failures.
func roleErr(op string, err error) error {
	switch {
	case err == nil, errors.Is(err, ErrNotFound):
		return err
	case db.IsUnique(err, "name"):
		return ErrRoleName
	}
	return fmt.Errorf("auth: %s role: %w", op, err)
}

// DeleteRole removes a role that nobody uses; ErrRoleInUse otherwise.
func (s *Store) DeleteRole(ctx context.Context, id int64) error {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM core_user_site_roles WHERE role_id = ?", id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrRoleInUse
		}
		return affected(tx.ExecContext(ctx, "DELETE FROM core_roles WHERE id = ?", id))
	})
	if errors.Is(err, ErrRoleInUse) || errors.Is(err, ErrNotFound) || err == nil {
		return err
	}
	return fmt.Errorf("auth: delete role: %w", err)
}

// SetSiteRole gives the user a role on the site, replacing any earlier one;
// nil removes the user's access to the site.
func (s *Store) SetSiteRole(ctx context.Context, userID, siteID int64, roleID *int64) error {
	if roleID == nil {
		_, err := s.db.ExecContext(ctx, "DELETE FROM core_user_site_roles WHERE user_id = ? AND site_id = ?", userID, siteID)
		if err != nil {
			return fmt.Errorf("auth: remove site role: %w", err)
		}
		return nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO core_user_site_roles (user_id, site_id, role_id) VALUES (?, ?, ?)
		ON CONFLICT (user_id, site_id) DO UPDATE SET role_id = excluded.role_id`, userID, siteID, *roleID)
	if db.IsForeignKey(err) {
		return ErrNotFound // unknown user, site or role
	}
	if err != nil {
		return fmt.Errorf("auth: set site role: %w", err)
	}
	return nil
}

// SetSiteMember gives the user the role on the site and limits them to the languages in one transaction;
// nil locales lifts the limit. ErrNotFound for an unknown user, site or role.
func (s *Store) SetSiteMember(ctx context.Context, userID, siteID, roleID int64, locales []string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO core_user_site_roles (user_id, site_id, role_id, locales) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, site_id) DO UPDATE SET role_id = excluded.role_id, locales = excluded.locales`,
		userID, siteID, roleID, encodeLocales(locales))
	if db.IsForeignKey(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("auth: set site member: %w", err)
	}
	return nil
}

// SetSiteLocales limits the member to the given languages on the site; nil lifts the limit.
// ErrNotFound when the user has no role on the site.
func (s *Store) SetSiteLocales(ctx context.Context, userID, siteID int64, locales []string) error {
	err := affected(s.db.ExecContext(ctx, "UPDATE core_user_site_roles SET locales = ? WHERE user_id = ? AND site_id = ?",
		encodeLocales(locales), userID, siteID))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("auth: set site locales: %w", err)
	}
	return err
}

// SiteLocales returns the languages the member is limited to on the site, sorted; nil when
// the member is not limited or has no role there.
func (s *Store) SiteLocales(ctx context.Context, userID, siteID int64) ([]string, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT locales FROM core_user_site_roles WHERE user_id = ? AND site_id = ?",
		userID, siteID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("auth: site locales: %w", err)
	}
	l, err := decodeLocales(raw)
	if err != nil {
		return nil, fmt.Errorf("auth: site locales: %w", err)
	}
	return l, nil
}

// UserSiteRoles maps site id to role id for the user.
func (s *Store) UserSiteRoles(ctx context.Context, userID int64) (map[int64]int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT site_id, role_id FROM core_user_site_roles WHERE user_id = ?", userID)
	if err != nil {
		return nil, fmt.Errorf("auth: user roles: %w", err)
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var site, role int64
		if err := rows.Scan(&site, &role); err != nil {
			return nil, fmt.Errorf("auth: user roles: %w", err)
		}
		out[site] = role
	}
	return out, rows.Err()
}

// SiteMembers lists the users with a role on the site, by user id.
func (s *Store) SiteMembers(ctx context.Context, siteID int64) ([]Member, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.email, u.name, u.is_owner, u.disabled_at, u.created_at, u.last_active_at, r.role_id, r.locales
		FROM core_user_site_roles r JOIN core_users u ON u.id = r.user_id WHERE r.site_id = ? ORDER BY u.id`, siteID)
	if err != nil {
		return nil, fmt.Errorf("auth: site members: %w", err)
	}
	defer rows.Close()
	var out []Member
	for rows.Next() {
		var m Member
		var disabled, created, active sql.NullString
		var locales string
		if err := rows.Scan(&m.ID, &m.Email, &m.Name, &m.IsOwner, &disabled, &created, &active, &m.RoleID, &locales); err != nil {
			return nil, fmt.Errorf("auth: site members: %w", err)
		}
		if m.Locales, err = decodeLocales(locales); err != nil {
			return nil, fmt.Errorf("auth: site members: %w", err)
		}
		m.CreatedAt = parseTime(created.String)
		if disabled.Valid {
			t := parseTime(disabled.String)
			m.DisabledAt = &t
		}
		if active.Valid {
			t := parseTime(active.String)
			m.LastActiveAt = &t
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SitePermissions lists what the user may do on the site, sorted: an owner has every
// registered permission, a user without a role on the site has none.
func (s *Store) SitePermissions(ctx context.Context, u User, siteID int64) ([]string, error) {
	all := s.registeredIDs()
	if u.IsOwner {
		return all, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT rp.permission FROM core_user_site_roles r
		JOIN core_role_permissions rp ON rp.role_id = r.role_id
		WHERE r.user_id = ? AND r.site_id = ? ORDER BY rp.permission`, u.ID, siteID)
	if err != nil {
		return nil, fmt.Errorf("auth: site permissions: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("auth: site permissions: %w", err)
		}
		if _, known := slices.BinarySearch(all, p); known {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// SitePublishers returns the enabled users who hold perm on the site (including enabled installation owners)
// and are allowed to act in locale (empty locale skips the language filter), ordered by user id.
func (s *Store) SitePublishers(ctx context.Context, siteID int64, perm, locale string) ([]User, error) {
	if perm == "" {
		return nil, nil
	}
	seen := map[int64]bool{}
	var out []User

	ownerRows, err := s.db.QueryContext(ctx,
		"SELECT "+userCols+" FROM core_users WHERE is_owner = TRUE AND disabled_at IS NULL ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("auth: site publishers: %w", err)
	}
	for ownerRows.Next() {
		u, err := scanUser(ownerRows)
		if err != nil {
			ownerRows.Close()
			return nil, fmt.Errorf("auth: site publishers: %w", err)
		}
		seen[u.ID] = true
		out = append(out, u)
	}
	if err := ownerRows.Err(); err != nil {
		ownerRows.Close()
		return nil, fmt.Errorf("auth: site publishers: %w", err)
	}
	ownerRows.Close() // one connection: finish this query before the next

	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.email, u.name, u.is_owner, u.disabled_at, u.created_at, u.last_active_at, r.locales
		FROM core_user_site_roles r
		JOIN core_users u ON u.id = r.user_id
		JOIN core_role_permissions rp ON rp.role_id = r.role_id
		WHERE r.site_id = ? AND rp.permission = ? AND u.disabled_at IS NULL
		ORDER BY u.id`, siteID, perm)
	if err != nil {
		return nil, fmt.Errorf("auth: site publishers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var u User
		var disabled, created, active sql.NullString
		var locales string
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.IsOwner, &disabled, &created, &active, &locales); err != nil {
			return nil, fmt.Errorf("auth: site publishers: %w", err)
		}
		if seen[u.ID] {
			continue
		}
		locs, err := decodeLocales(locales)
		if err != nil {
			return nil, fmt.Errorf("auth: site publishers: %w", err)
		}
		if locale != "" && len(locs) > 0 && !slices.Contains(locs, locale) {
			continue
		}
		u.CreatedAt = parseTime(created.String)
		if disabled.Valid {
			t := parseTime(disabled.String)
			u.DisabledAt = &t
		}
		if active.Valid {
			t := parseTime(active.String)
			u.LastActiveAt = &t
		}
		seen[u.ID] = true
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: site publishers: %w", err)
	}
	slices.SortFunc(out, func(a, b User) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}
