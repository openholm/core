package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// Authorizer decides whether a user may use a permission on a site.
type Authorizer interface {
	Can(ctx context.Context, u User, siteID int64, perm string) (bool, error)
}

type roleAuthorizer struct {
	s   *Store
	all func() []string
}

// NewRoleAuthorizer returns the default Authorizer: an owner has every registered
// permission (all lists them) on every site, anyone else has what the role on
// that site grants. A permission id nobody registered is always refused.
func NewRoleAuthorizer(s *Store, all func() []string) Authorizer {
	return roleAuthorizer{s: s, all: all}
}

func (a roleAuthorizer) Can(ctx context.Context, u User, siteID int64, perm string) (bool, error) {
	if !slices.Contains(a.all(), perm) {
		return false, nil
	}
	if u.IsOwner {
		return true, nil
	}
	var one int
	err := a.s.db.QueryRowContext(ctx, `SELECT 1 FROM core_user_site_roles r
		JOIN core_role_permissions rp ON rp.role_id = r.role_id
		WHERE r.user_id = ? AND r.site_id = ? AND rp.permission = ?`, u.ID, siteID, perm).Scan(&one)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("auth: can: %w", err)
	}
	return true, nil
}
