package adminapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

const timeLayout = "2006-01-02T15:04:05Z"

func stamp(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(timeLayout)
	return &s
}

// Person is a user as the People list of one site shows them. An owner without a role
// on the site has roleId 0 and the role name "Owner".
type Person struct {
	ID           int64    `json:"id"`
	Email        string   `json:"email"`
	Name         string   `json:"name"`
	RoleID       int64    `json:"roleId"`
	RoleName     string   `json:"roleName"`
	IsOwner      bool     `json:"isOwner"`
	Disabled     bool     `json:"disabled"`
	LastActiveAt *string  `json:"lastActiveAt" doc:"UTC, 2006-01-02T15:04:05Z; null when never active"`
	Locales      []string `json:"locales" nullable:"false" doc:"The languages the person may edit on the site; empty: all of them"`
}

// UserRow is an account in the owner's list of all users.
type UserRow struct {
	ID           int64   `json:"id"`
	Email        string  `json:"email"`
	Name         string  `json:"name"`
	IsOwner      bool    `json:"isOwner"`
	Disabled     bool    `json:"disabled"`
	LastActiveAt *string `json:"lastActiveAt" doc:"UTC, 2006-01-02T15:04:05Z; null when never active"`
}

type siteParam struct {
	Site int64 `path:"site"`
}

type siteUserIn struct {
	Site int64 `path:"site"`
	User int64 `path:"user"`
}

type peopleOut struct{ Body []Person }

type addPersonIn struct {
	Site int64 `path:"site"`
	Body struct {
		Email  string `json:"email" minLength:"1" maxLength:"320"`
		RoleID int64  `json:"roleId"`
		// Locales limits the person to some languages of the site; [] lifts the limit and an absent field keeps
		// what an existing member has (nobody for a new invite).
		Locales []string `json:"locales,omitempty" nullable:"false" doc:"Languages of the site the person may edit; [] for all, absent keeps the current limit"`
	}
}

type addPersonOut struct {
	Body struct {
		Added     bool   `json:"added,omitempty" doc:"The account existed and got the role on this site"`
		InviteURL string `json:"inviteUrl,omitempty" doc:"A new email: the link to send, valid 7 days"`
		Mailed    bool   `json:"mailed" doc:"The invite link was sent to the address by mail"`
	}
}

type setRoleIn struct {
	Site int64 `path:"site"`
	User int64 `path:"user"`
	Body struct {
		RoleID  int64    `json:"roleId"`
		Locales []string `json:"locales,omitempty" nullable:"false" doc:"Languages of the site the person may edit; [] for all, absent keeps the current limit"`
	}
}

type usersOut struct{ Body []UserRow }

type userParam struct {
	User int64 `path:"user"`
}

type disabledIn struct {
	User int64 `path:"user"`
	Body struct {
		Disabled bool `json:"disabled"`
	}
}

type resetLinkOut struct {
	Body struct {
		URL    string `json:"url" doc:"One-time password reset link, valid 1 hour"`
		Mailed bool   `json:"mailed" doc:"The link was sent to the account's address by mail"`
	}
}

// perms returns the registered permissions; none when the API was built without them.
func (d Deps) perms() []module.Permission {
	if d.Perms == nil {
		return nil
	}
	return d.Perms()
}

// roleByID finds a role; ok is false for an unknown id.
func roleByID(ctx context.Context, d Deps, id int64) (r auth.Role, ok bool, err error) {
	roles, err := d.Auth.ListRoles(ctx)
	if err != nil {
		return auth.Role{}, false, err
	}
	for _, r := range roles {
		if r.ID == id {
			return r, true, nil
		}
	}
	return auth.Role{}, false, nil
}

// withinOwn reports whether every registered permission of r is among u's own on st.
// An owner is always within.
func withinOwn(ctx context.Context, d Deps, u auth.User, st site.Site, r auth.Role) (bool, error) {
	if u.IsOwner {
		return true, nil
	}
	own, err := d.Auth.SitePermissions(ctx, u, st.ID)
	if err != nil {
		return false, err
	}
	registered := map[string]bool{}
	for _, p := range d.perms() {
		registered[p.ID] = true
	}
	for _, p := range r.Permissions {
		if registered[p] && !slices.Contains(own, p) {
			return false, nil
		}
	}
	return true, nil
}

// assignable loads the role and checks that u may hand it out on st: a non-owner only
// gives roles whose registered permissions are all among their own on that site.
func assignable(ctx context.Context, d Deps, u auth.User, st site.Site, roleID int64) (auth.Role, error) {
	r, ok, err := roleByID(ctx, d, roleID)
	if err != nil {
		return r, fail(ctx, "role", err)
	}
	if !ok {
		return r, unknownRole()
	}
	within, err := withinOwn(ctx, d, u, st, r)
	if err != nil {
		return r, fail(ctx, "site permissions", err)
	}
	if !within {
		return r, problem(http.StatusForbidden, "role_too_strong", "that role grants more than you have on this site")
	}
	return r, nil
}

// canChangeCurrent refuses a non-owner u who would change or remove someone whose current
// role (roleID, 0 for none) on st grants more than u has there.
func canChangeCurrent(ctx context.Context, d Deps, u auth.User, st site.Site, roleID int64) error {
	if u.IsOwner || roleID == 0 {
		return nil
	}
	r, ok, err := roleByID(ctx, d, roleID)
	if err != nil {
		return fail(ctx, "role", err)
	}
	if !ok {
		return nil
	}
	within, err := withinOwn(ctx, d, u, st, r)
	if err != nil {
		return fail(ctx, "site permissions", err)
	}
	if !within {
		return problem(http.StatusForbidden, "role_too_strong", "that person's role grants more than you have on this site")
	}
	return nil
}

// checkLocales answers 422 locale_unknown for a code the site does not have. nil (absent) stays nil.
func checkLocales(st site.Site, locales []string) error {
	for _, l := range locales {
		if !slices.ContainsFunc(st.Locales, func(sl site.Locale) bool { return sl.Code == l }) {
			return problem(http.StatusUnprocessableEntity, "locale_unknown", "the site has no language "+strconv.Quote(l),
				fieldErr("/locales", "the site has no such language"))
		}
	}
	return nil
}

// callerScope is the languages u is limited to on st; nil for an owner and for an unlimited member.
func callerScope(ctx context.Context, d Deps, u auth.User, st site.Site) ([]string, error) {
	if u.IsOwner {
		return nil, nil
	}
	scope, err := d.Auth.SiteLocales(ctx, u.ID, st.ID)
	if err != nil {
		return nil, fail(ctx, "site locales", err) // fail closed
	}
	return scope, nil
}

// withinScope reports whether the limit l (empty: all languages) stays inside scope (the caller's limit, non-empty).
func withinScope(scope, l []string) bool {
	if len(l) == 0 {
		return false
	}
	for _, c := range l {
		if !slices.Contains(scope, c) {
			return false
		}
	}
	return true
}

func scopeDenied(scope []string) error {
	return problem(http.StatusForbidden, "locale_scope", "You can only give access to "+strings.Join(scope, ", ")+" on this site.")
}

// keepLocales is the limit a change stores for a person: the one the body sends (empty: none), else the member's
// current one (a new member of a limited caller gets the caller's own). A limited caller may not widen anyone's access
// past their own languages, nor touch a member whose current limit is wider than theirs.
func keepLocales(ctx context.Context, d Deps, u auth.User, st site.Site, targetID int64, member bool, sent []string) ([]string, error) {
	scope, err := callerScope(ctx, d, u, st)
	if err != nil {
		return nil, err
	}
	var cur []string
	if member {
		if cur, err = d.Auth.SiteLocales(ctx, targetID, st.ID); err != nil {
			return nil, fail(ctx, "site locales", err)
		}
	}
	if len(scope) > 0 {
		if (member && !withinScope(scope, cur)) || (sent != nil && !withinScope(scope, sent)) {
			return nil, scopeDenied(scope)
		}
		if sent == nil && !member {
			return scope, nil
		}
	}
	if sent != nil {
		return sent, nil
	}
	return cur, nil
}

// inviteLocales is the limit an invite carries: what the body sends, and for a limited caller never wider than
// their own (absent: their own).
func inviteLocales(ctx context.Context, d Deps, u auth.User, st site.Site, sent []string) ([]string, error) {
	scope, err := callerScope(ctx, d, u, st)
	if err != nil || len(scope) == 0 {
		return sent, err
	}
	if sent == nil {
		return scope, nil
	}
	if !withinScope(scope, sent) {
		return nil, scopeDenied(scope)
	}
	return sent, nil
}

// canRemove refuses a limited caller removing a member whose languages go beyond their own.
func canRemove(ctx context.Context, d Deps, u auth.User, st site.Site, targetID int64) error {
	scope, err := callerScope(ctx, d, u, st)
	if err != nil || len(scope) == 0 {
		return err
	}
	cur, err := d.Auth.SiteLocales(ctx, targetID, st.ID)
	if err != nil {
		return fail(ctx, "site locales", err)
	}
	if !withinScope(scope, cur) {
		return scopeDenied(scope)
	}
	return nil
}

func unknownRole() error {
	return problem(http.StatusUnprocessableEntity, "unknown_role", "no such role", fieldErr("/roleId", "no such role"))
}

// setRoleErr answers a failed SetSiteRole; a role deleted since it was checked is an unknown role.
func setRoleErr(ctx context.Context, err error) error {
	if errors.Is(err, auth.ErrNotFound) {
		return unknownRole()
	}
	return fail(ctx, "set site role", err)
}

var (
	errOwnRole     = func() error { return problem(http.StatusForbidden, "own_role", "you cannot change your own role") }
	errOwnerTarget = func() error { return problem(http.StatusForbidden, "forbidden", "only an owner can change an owner") }
)

// validEmail is a light shape check; the invite link is the real verification.
func validEmail(e string) bool {
	at := strings.IndexByte(e, '@')
	return at > 0 && at < len(e)-1 && !strings.ContainsAny(e, " \t\r\n") && strings.Count(e, "@") == 1
}

// memberTarget loads the person a PUT/DELETE on /people/{user} is about. Someone without
// a role on the site is "not found", whoever asks (owners may also pick an owner without one).
// It also returns the target's current role id on the site (0 for none).
func memberTarget(ctx context.Context, d Deps, caller auth.User, st site.Site, id int64) (auth.User, int64, error) {
	t, err := d.Auth.UserByID(ctx, id)
	if errors.Is(err, auth.ErrNotFound) {
		return t, 0, problem(http.StatusNotFound, "not_found", "no such person")
	}
	if err != nil {
		return t, 0, fail(ctx, "user", err)
	}
	roles, err := d.Auth.UserSiteRoles(ctx, id)
	if err != nil {
		return t, 0, fail(ctx, "user roles", err)
	}
	cur, member := roles[st.ID]
	if !member && !(caller.IsOwner && t.IsOwner) {
		return t, 0, problem(http.StatusNotFound, "not_found", "no such person")
	}
	return t, cur, nil
}

// shownLocales is the limit as the API shows it: never null, and empty for an owner, who is never limited.
func shownLocales(owner bool, l []string) []string {
	if owner || l == nil {
		return []string{}
	}
	return l
}

func registerPeopleOps(api huma.API, d Deps) {
	const manage = "users.manage"

	Register(api, Access{SitePerm: manage}, huma.Operation{
		OperationID: "people-list", Method: http.MethodGet, Path: "/sites/{site}/people", Tags: []string{"people"},
		Summary: "People with a role on the site (an owner also sees the owners)",
	}, func(ctx context.Context, _ *siteParam) (*peopleOut, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		members, err := d.Auth.SiteMembers(ctx, st.ID)
		if err != nil {
			return nil, fail(ctx, "site members", err)
		}
		roles, err := d.Auth.ListRoles(ctx)
		if err != nil {
			return nil, fail(ctx, "list roles", err)
		}
		names := map[int64]string{}
		for _, r := range roles {
			names[r.ID] = r.Name
		}
		out := &peopleOut{Body: []Person{}}
		seen := map[int64]bool{}
		for _, m := range members {
			seen[m.ID] = true
			out.Body = append(out.Body, Person{
				ID: m.ID, Email: m.Email, Name: m.Name, RoleID: m.RoleID, RoleName: names[m.RoleID],
				IsOwner: m.IsOwner, Disabled: m.DisabledAt != nil, LastActiveAt: stamp(m.LastActiveAt),
				Locales: shownLocales(m.IsOwner, m.Locales),
			})
		}
		if u.IsOwner {
			all, err := d.Auth.ListUsers(ctx)
			if err != nil {
				return nil, fail(ctx, "list users", err)
			}
			for _, o := range all {
				if o.IsOwner && !seen[o.ID] {
					out.Body = append(out.Body, Person{
						ID: o.ID, Email: o.Email, Name: o.Name, RoleName: "Owner",
						IsOwner: true, Disabled: o.DisabledAt != nil, LastActiveAt: stamp(o.LastActiveAt), Locales: []string{},
					})
				}
			}
			slices.SortFunc(out.Body, func(a, b Person) int { return int(a.ID - b.ID) })
		}
		return out, nil
	})

	Register(api, Access{SitePerm: manage}, huma.Operation{
		OperationID: "people-add", Method: http.MethodPost, Path: "/sites/{site}/people", Tags: []string{"people"},
		Summary: "Give an account a role on the site, or make an invite link for a new email",
	}, func(ctx context.Context, in *addPersonIn) (*addPersonOut, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		email := auth.NormalizeEmail(in.Body.Email)
		if !validEmail(email) {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_email", "not an email address", fieldErr("/email", "not an email address"))
		}
		if err := checkLocales(st, in.Body.Locales); err != nil {
			return nil, err
		}
		role, err := assignable(ctx, d, u, st, in.Body.RoleID)
		if err != nil {
			return nil, err
		}
		out := &addPersonOut{}

		target, err := d.Auth.UserByEmail(ctx, email)
		switch {
		case err == nil:
			if target.ID == u.ID {
				return nil, errOwnRole()
			}
			// An owner already has every permission on every site: nothing to change,
			// and the answer is the same as for any account.
			if !target.IsOwner || u.IsOwner {
				roles, err := d.Auth.UserSiteRoles(ctx, target.ID)
				if err != nil {
					return nil, fail(ctx, "user roles", err)
				}
				if err := canChangeCurrent(ctx, d, u, st, roles[st.ID]); err != nil {
					return nil, err
				}
				locales, err := keepLocales(ctx, d, u, st, target.ID, roles[st.ID] != 0, in.Body.Locales)
				if err != nil {
					return nil, err
				}
				if err := d.Auth.SetSiteMember(ctx, target.ID, st.ID, role.ID, locales); err != nil {
					return nil, setRoleErr(ctx, err)
				}
			}
			out.Body.Added = true
		case errors.Is(err, auth.ErrNotFound):
			if d.AdminHost == "" {
				return nil, fail(ctx, "invite link", errors.New("admin host not set"))
			}
			invLocales, err := inviteLocales(ctx, d, u, st, in.Body.Locales)
			if err != nil {
				return nil, err
			}
			tok, err := d.Auth.NewInviteToken(ctx, auth.Invite{Email: email, SiteID: st.ID, RoleID: role.ID, CreatedBy: u.ID, Locales: invLocales})
			if err != nil {
				return nil, fail(ctx, "new invite", err)
			}
			out.Body.InviteURL = site.AdminURL(d.AdminHost, "/invite?token="+tok)
			out.Body.Mailed = d.sendUserMail(ctx, "invite", inviteMail(u, st, role, email, out.Body.InviteURL, d.brandName(ctx)))
		default:
			return nil, fail(ctx, "user by email", err)
		}
		return out, nil
	})

	Register(api, Access{SitePerm: manage}, huma.Operation{
		OperationID: "people-set-role", Method: http.MethodPut, Path: "/sites/{site}/people/{user}", Tags: []string{"people"},
		Summary: "Change someone's role on the site", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *setRoleIn) (*struct{}, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		if in.User == u.ID {
			return nil, errOwnRole()
		}
		t, cur, err := memberTarget(ctx, d, u, st, in.User)
		if err != nil {
			return nil, err
		}
		if t.IsOwner && !u.IsOwner {
			return nil, errOwnerTarget()
		}
		if err := canChangeCurrent(ctx, d, u, st, cur); err != nil {
			return nil, err
		}
		if err := checkLocales(st, in.Body.Locales); err != nil {
			return nil, err
		}
		role, err := assignable(ctx, d, u, st, in.Body.RoleID)
		if err != nil {
			return nil, err
		}
		locales, err := keepLocales(ctx, d, u, st, t.ID, cur != 0, in.Body.Locales)
		if err != nil {
			return nil, err
		}
		if err := d.Auth.SetSiteMember(ctx, t.ID, st.ID, role.ID, locales); err != nil {
			return nil, setRoleErr(ctx, err)
		}
		return nil, nil
	})

	Register(api, Access{SitePerm: manage}, huma.Operation{
		OperationID: "people-remove", Method: http.MethodDelete, Path: "/sites/{site}/people/{user}", Tags: []string{"people"},
		Summary: "Remove someone's role on the site; the account stays", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *siteUserIn) (*struct{}, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		if in.User == u.ID {
			return nil, errOwnRole()
		}
		t, cur, err := memberTarget(ctx, d, u, st, in.User)
		if err != nil {
			return nil, err
		}
		if t.IsOwner && !u.IsOwner {
			return nil, errOwnerTarget()
		}
		if err := canChangeCurrent(ctx, d, u, st, cur); err != nil {
			return nil, err
		}
		if err := canRemove(ctx, d, u, st, t.ID); err != nil {
			return nil, err
		}
		if err := d.Auth.SetSiteRole(ctx, t.ID, st.ID, nil); err != nil {
			return nil, fail(ctx, "remove site role", err)
		}
		return nil, nil
	})

	Register(api, Access{Owner: true}, huma.Operation{
		OperationID: "users-list", Method: http.MethodGet, Path: "/users", Tags: []string{"people"},
		Summary: "Every account",
	}, func(ctx context.Context, _ *struct{}) (*usersOut, error) {
		all, err := d.Auth.ListUsers(ctx)
		if err != nil {
			return nil, fail(ctx, "list users", err)
		}
		out := &usersOut{Body: make([]UserRow, 0, len(all))}
		for _, u := range all {
			out.Body = append(out.Body, UserRow{
				ID: u.ID, Email: u.Email, Name: u.Name, IsOwner: u.IsOwner,
				Disabled: u.DisabledAt != nil, LastActiveAt: stamp(u.LastActiveAt),
			})
		}
		return out, nil
	})

	Register(api, Access{Owner: true}, huma.Operation{
		OperationID: "users-disable", Method: http.MethodPut, Path: "/users/{user}/disabled", Tags: []string{"people"},
		Summary: "Disable or re-enable an account; disabling ends its sessions", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *disabledIn) (*struct{}, error) {
		err := d.Auth.SetDisabled(ctx, in.User, in.Body.Disabled)
		switch {
		case errors.Is(err, auth.ErrNotFound):
			return nil, problem(http.StatusNotFound, "not_found", "no such user")
		case errors.Is(err, auth.ErrLastOwner):
			return nil, problem(http.StatusConflict, "last_owner", "the last enabled owner cannot be disabled")
		case err != nil:
			return nil, fail(ctx, "set disabled", err)
		}
		return nil, nil
	})

	Register(api, Access{Owner: true}, huma.Operation{
		OperationID: "users-reset-link", Method: http.MethodPost, Path: "/users/{user}/reset-link", Tags: []string{"people"},
		Summary: "Make a password reset link for an account",
	}, func(ctx context.Context, in *userParam) (*resetLinkOut, error) {
		target, err := d.Auth.UserByID(ctx, in.User)
		if errors.Is(err, auth.ErrNotFound) {
			return nil, problem(http.StatusNotFound, "not_found", "no such user")
		}
		if err != nil {
			return nil, fail(ctx, "reset link user", err)
		}
		url, mailed, err := resetMail(ctx, d, target, true)
		if err != nil {
			return nil, fail(ctx, "reset link", err)
		}
		out := &resetLinkOut{}
		out.Body.URL, out.Body.Mailed = url, mailed
		return out, nil
	})
}
