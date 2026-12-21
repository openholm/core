package adminapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
)

// MeSite is a site the user can open and the role they hold there.
type MeSite struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	RoleName string `json:"roleName"`
}

// Me is the signed-in user with their sites (an owner has all of them, as "Owner").
type Me struct {
	ID      int64    `json:"id"`
	Email   string   `json:"email"`
	Name    string   `json:"name"`
	IsOwner bool     `json:"isOwner"`
	Sites   []MeSite `json:"sites" nullable:"false"`
}

type meOut struct{ Body Me }

func buildMe(ctx context.Context, d Deps, u auth.User) (*meOut, error) {
	me := Me{ID: u.ID, Email: u.Email, Name: u.Name, IsOwner: u.IsOwner, Sites: []MeSite{}}
	sites, err := d.Sites.List(ctx)
	if err != nil {
		return nil, fail(ctx, "list sites", err)
	}
	var roles map[int64]int64
	names := map[int64]string{}
	if !u.IsOwner {
		if roles, err = d.Auth.UserSiteRoles(ctx, u.ID); err != nil {
			return nil, fail(ctx, "user roles", err)
		}
		all, err := d.Auth.ListRoles(ctx)
		if err != nil {
			return nil, fail(ctx, "list roles", err)
		}
		for _, r := range all {
			names[r.ID] = r.Name
		}
	}
	for _, s := range sites {
		if !tokenReaches(ctx, s.ID) {
			continue
		}
		ms := MeSite{ID: s.ID, Name: s.Name, Host: s.Host, RoleName: "Owner"}
		if !u.IsOwner {
			rid, ok := roles[s.ID]
			if !ok {
				continue
			}
			ms.RoleName = names[rid]
		}
		me.Sites = append(me.Sites, ms)
	}
	return &meOut{Body: me}, nil
}

type putMeIn struct {
	Body struct {
		Name string `json:"name" maxLength:"200"`
	}
}

type putPasswordIn struct {
	Body struct {
		Current  string `json:"current" maxLength:"1024"`
		Password string `json:"password" maxLength:"1024"`
	}
}

type revokedOut struct {
	Body struct {
		Revoked int `json:"revoked"`
	}
}

func registerMeOps(api huma.API, d Deps) {
	Register(api, Access{Token: TokenAllowed}, huma.Operation{
		OperationID: "me-get", Method: http.MethodGet, Path: "/me", Tags: []string{"account"},
		Summary: "The signed-in user and their sites",
	}, func(ctx context.Context, _ *struct{}) (*meOut, error) {
		u, _ := UserFrom(ctx)
		return buildMe(ctx, d, u)
	})

	Register(api, Access{}, huma.Operation{
		OperationID: "me-put", Method: http.MethodPut, Path: "/me", Tags: []string{"account"},
		Summary: "Change the display name",
	}, func(ctx context.Context, in *putMeIn) (*meOut, error) {
		u, _ := UserFrom(ctx)
		if err := d.Auth.SetName(ctx, u.ID, in.Body.Name); err != nil {
			return nil, fail(ctx, "set name", err)
		}
		u, err := d.Auth.UserByID(ctx, u.ID)
		if err != nil {
			return nil, fail(ctx, "user", err)
		}
		return buildMe(ctx, d, u)
	})

	Register(api, Access{}, huma.Operation{
		OperationID: "me-password", Method: http.MethodPut, Path: "/me/password", Tags: []string{"account"},
		Summary: "Change the password; other sessions end", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *putPasswordIn) (*struct{}, error) {
		u, _ := UserFrom(ctx)
		ip := reqFrom(ctx).ip
		// Guessing the current password is throttled like signing in, per email and IP.
		if err := throttled(d, u.Email, ip); err != nil {
			return nil, err
		}
		if _, err := d.Auth.Authenticate(ctx, u.Email, in.Body.Current); errors.Is(err, auth.ErrBadCredentials) {
			return nil, problem(http.StatusBadRequest, "wrong_password", "current password is wrong",
				fieldErr("/current", "current password is wrong"))
		} else if err != nil {
			return nil, fail(ctx, "authenticate", err)
		}
		d.Throttle.Success(u.Email, ip)
		err := d.Auth.ChangePassword(ctx, u.ID, in.Body.Password, reqFrom(ctx).sessionID)
		if errors.Is(err, auth.ErrWeakPassword) {
			return nil, problem(http.StatusBadRequest, "weak_password", "password is too weak", fieldErr("/password", err.Error()))
		}
		if err != nil {
			return nil, fail(ctx, "change password", err)
		}
		return nil, nil
	})

	Register(api, Access{}, huma.Operation{
		OperationID: "me-revoke-others", Method: http.MethodPost, Path: "/me/sessions/revoke-others", Tags: []string{"account"},
		Summary: "Sign out every other device",
	}, func(ctx context.Context, _ *struct{}) (*revokedOut, error) {
		u, _ := UserFrom(ctx)
		n, err := d.Auth.RevokeOtherSessions(ctx, u.ID, reqFrom(ctx).sessionID)
		if err != nil {
			return nil, fail(ctx, "revoke others", err)
		}
		out := &revokedOut{}
		out.Body.Revoked = n
		return out, nil
	})
}
