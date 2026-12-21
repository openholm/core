package app

import (
	"context"
	"errors"
	"slices"

	"openholm.com/core/auth"
	"openholm.com/core/module"
)

// peopleLookup is module.People over the auth store and the installation's Authorizer.
type peopleLookup struct{ a *App }

func personOf(u auth.User) module.Person {
	return module.Person{ID: u.ID, Name: u.Name, Email: u.Email, Disabled: u.DisabledAt != nil}
}

func (p peopleLookup) Person(ctx context.Context, id int64) (module.Person, bool, error) {
	u, err := p.a.auth.UserByID(ctx, id)
	if errors.Is(err, auth.ErrNotFound) {
		return module.Person{}, false, nil
	}
	if err != nil {
		return module.Person{}, false, err
	}
	return personOf(u), true, nil
}

func (p peopleLookup) Members(ctx context.Context, siteID int64, perm string) ([]module.Member, error) {
	members, err := p.a.auth.SiteMembers(ctx, siteID)
	if err != nil {
		return nil, err
	}
	all, err := p.a.auth.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	roles, err := p.a.auth.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	roleName := map[int64]string{}
	for _, r := range roles {
		roleName[r.ID] = r.Name
	}
	authz := p.a.Authorizer()
	var out []module.Member
	seen := map[int64]bool{}
	for _, m := range members {
		seen[m.ID] = true
		ok, err := authz.Can(ctx, m.User, siteID, perm)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		loc, role := m.Locales, roleName[m.RoleID]
		if m.IsOwner {
			loc, role = nil, "Owner"
		}
		out = append(out, module.Member{Person: personOf(m.User), Locales: loc, Role: role})
	}
	// An owner is on every site without a role there.
	for _, u := range all {
		if !u.IsOwner || seen[u.ID] {
			continue
		}
		ok, err := authz.Can(ctx, u, siteID, perm)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, module.Member{Person: personOf(u), Role: "Owner"})
		}
	}
	slices.SortFunc(out, func(a, b module.Member) int { return int(a.ID - b.ID) })
	return out, nil
}

func (p peopleLookup) Locales(ctx context.Context, userID, siteID int64) ([]string, error) {
	u, err := p.a.auth.UserByID(ctx, userID)
	if errors.Is(err, auth.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if u.IsOwner {
		return nil, nil
	}
	return p.a.auth.SiteLocales(ctx, userID, siteID)
}

func (p peopleLookup) Can(ctx context.Context, userID, siteID int64, perm string) (bool, error) {
	u, err := p.a.auth.UserByID(ctx, userID)
	if errors.Is(err, auth.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return p.a.Authorizer().Can(ctx, u, siteID, perm)
}
