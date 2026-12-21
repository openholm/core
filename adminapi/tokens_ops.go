package adminapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
)

// TokenSite is a site a token is limited to.
type TokenSite struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TokenUser is the person a token acts as.
type TokenUser struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TokenOut is a personal access token; the secret is only in the answer of its creation.
type TokenOut struct {
	ID          int64       `json:"id"`
	Name        string      `json:"name"`
	Prefix      string      `json:"prefix" doc:"The first characters of the secret, to tell tokens apart"`
	AllSites    bool        `json:"allSites" doc:"Every site the user can reach, now and later"`
	Sites       []TokenSite `json:"sites" nullable:"false" doc:"The sites it is limited to; empty when allSites"`
	MayPublish  bool        `json:"mayPublish"`
	MaySettings bool        `json:"mayChangeSettings" doc:"May change site settings, menus, modules and the like; never users or roles"`
	ExpiresAt   *string     `json:"expiresAt" nullable:"true" doc:"UTC, 2006-01-02T15:04:05Z; null: never"`
	LastUsedAt  *string     `json:"lastUsedAt" nullable:"true" doc:"UTC; null: never used"`
	RevokedAt   *string     `json:"revokedAt" nullable:"true" doc:"UTC; null: active"`
	CreatedAt   string      `json:"createdAt" doc:"UTC"`
	User        TokenUser   `json:"user"`
}

// TokenCreated is the answer of a creation: the secret is shown here once and never kept.
type TokenCreated struct {
	Token  TokenOut `json:"token"`
	Secret string   `json:"secret" doc:"The token to send as \"Authorization: Bearer <secret>\"; shown once"`
}

type tokensListIn struct {
	All bool `query:"all" doc:"Every user's tokens; owners only"`
}

type tokensListOut struct{ Body []TokenOut }

type tokenCreateIn struct {
	Body struct {
		Name        string  `json:"name" maxLength:"200" doc:"1 to 80 characters, unique among the user's tokens"`
		AllSites    bool    `json:"allSites"`
		Sites       []int64 `json:"sites" nullable:"false" maxItems:"1000" doc:"Needed unless allSites; each one the user can reach"`
		MayPublish  bool    `json:"mayPublish"`
		MaySettings bool    `json:"mayChangeSettings,omitempty" required:"false" doc:"May change site settings, menus, modules and the like; never users or roles; default false"`
		ExpiresAt   *string `json:"expiresAt" nullable:"true" doc:"UTC, 2006-01-02T15:04:05Z, in the future; null: never"`
	}
}

type tokenCreatedOut struct{ Body TokenCreated }

type tokenIDIn struct {
	ID int64 `path:"id"`
}

func optStamp(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(timeLayout)
	return &s
}

// tokenOuts builds the answers for tokens: site names from the sites list, user names from users.
func tokenOuts(ctx context.Context, d Deps, tokens []auth.AccessToken, users map[int64]string) ([]TokenOut, error) {
	sites, err := d.Sites.List(ctx)
	if err != nil {
		return nil, err
	}
	siteName := make(map[int64]string, len(sites))
	for _, s := range sites {
		siteName[s.ID] = s.Name
	}
	out := make([]TokenOut, len(tokens))
	for i, t := range tokens {
		o := TokenOut{
			ID: t.ID, Name: t.Name, Prefix: t.Prefix, AllSites: t.AllSites, Sites: []TokenSite{}, MayPublish: t.MayPublish, MaySettings: t.MaySettings,
			ExpiresAt: optStamp(t.ExpiresAt), LastUsedAt: optStamp(t.LastUsedAt), RevokedAt: optStamp(t.RevokedAt),
			CreatedAt: t.CreatedAt.UTC().Format(timeLayout), User: TokenUser{ID: t.UserID, Name: users[t.UserID]},
		}
		for _, id := range t.Sites {
			if name, ok := siteName[id]; ok {
				o.Sites = append(o.Sites, TokenSite{ID: id, Name: name})
			}
		}
		out[i] = o
	}
	return out, nil
}

func registerTokensOps(api huma.API, d Deps) {
	tags := []string{"tokens"}
	// Any signed-in user, browser only: a token never manages tokens.
	access := Access{Token: TokenNever}

	Register(api, access, huma.Operation{
		OperationID: "tokens-list", Method: http.MethodGet, Path: "/tokens", Tags: tags,
		Summary: "The user's access tokens; every user's with all=true (owners)",
	}, func(ctx context.Context, in *tokensListIn) (*tokensListOut, error) {
		u, _ := UserFrom(ctx)
		if in.All && !u.IsOwner {
			return nil, problem(http.StatusForbidden, "forbidden", "owners only")
		}
		users := map[int64]string{u.ID: u.Name}
		owner := u.ID
		if in.All {
			owner = 0
			all, err := d.Auth.ListUsers(ctx)
			if err != nil {
				return nil, fail(ctx, "list users", err)
			}
			for _, p := range all {
				users[p.ID] = p.Name
			}
		}
		tokens, err := d.Auth.ListAccessTokens(ctx, owner)
		if err != nil {
			return nil, fail(ctx, "list access tokens", err)
		}
		list, err := tokenOuts(ctx, d, tokens, users)
		if err != nil {
			return nil, fail(ctx, "list access tokens", err)
		}
		return &tokensListOut{Body: list}, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "tokens-create", Method: http.MethodPost, Path: "/tokens", Tags: tags,
		Summary: "Create an access token; its secret is in the answer only", DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *tokenCreateIn) (*tokenCreatedOut, error) {
		u, _ := UserFrom(ctx)
		b := in.Body
		name := strings.TrimSpace(b.Name)
		if n := len([]rune(name)); n < 1 || n > 80 {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_name", "name must be 1 to 80 characters",
				fieldErr("/name", "1 to 80 characters"))
		}
		var errs []error
		if !b.AllSites {
			if len(b.Sites) == 0 {
				errs = append(errs, fieldErr("/sites", "choose at least one site, or all sites"))
			} else {
				reach, err := visibleSites(ctx, d, u)
				if err != nil {
					return nil, fail(ctx, "list sites", err)
				}
				ok := map[int64]bool{}
				for _, s := range reach {
					ok[s.ID] = true
				}
				for i, id := range b.Sites {
					if !ok[id] {
						errs = append(errs, fieldErr("/sites/"+strconv.Itoa(i), "not a site you can reach"))
					}
				}
			}
		}
		var expires *time.Time
		if b.ExpiresAt != nil {
			at, err := time.Parse(time.RFC3339, *b.ExpiresAt)
			switch {
			case err != nil:
				errs = append(errs, fieldErr("/expiresAt", "not a date and time, e.g. 2026-12-31T00:00:00Z"))
			case !at.After(d.Now()):
				errs = append(errs, fieldErr("/expiresAt", "must be in the future"))
			default:
				expires = &at
			}
		}
		if len(errs) > 0 {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_token", "the token is not valid", errs...)
		}
		sites := b.Sites
		if b.AllSites {
			sites = nil
		}
		tok, secret, err := d.Auth.CreateAccessToken(ctx, auth.NewAccessToken{
			UserID: u.ID, Name: name, AllSites: b.AllSites, MayPublish: b.MayPublish, MaySettings: b.MaySettings, Sites: sites, ExpiresAt: expires,
		})
		switch {
		case errors.Is(err, auth.ErrTokenNameTaken):
			return nil, problem(http.StatusConflict, "name_taken", "you already have a token with this name",
				fieldErr("/name", "already taken"))
		case errors.Is(err, auth.ErrTokenName):
			return nil, problem(http.StatusUnprocessableEntity, "invalid_name", "name must be 1 to 80 characters",
				fieldErr("/name", "1 to 80 characters"))
		case err != nil:
			return nil, fail(ctx, "create access token", err)
		}
		list, err := tokenOuts(ctx, d, []auth.AccessToken{tok}, map[int64]string{u.ID: u.Name})
		if err != nil {
			return nil, fail(ctx, "create access token", err)
		}
		return &tokenCreatedOut{Body: TokenCreated{Token: list[0], Secret: secret}}, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "tokens-revoke", Method: http.MethodDelete, Path: "/tokens/{id}", Tags: tags,
		Summary: "Revoke a token of the user's; any token for owners", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *tokenIDIn) (*struct{}, error) {
		u, _ := UserFrom(ctx)
		owner := u.ID
		if u.IsOwner {
			owner = 0
		}
		switch err := d.Auth.RevokeAccessToken(ctx, in.ID, owner); {
		case errors.Is(err, auth.ErrTokenNotFound):
			return nil, problem(http.StatusNotFound, "not_found", "no such token")
		case err != nil:
			return nil, fail(ctx, "revoke access token", err)
		}
		return nil, nil
	})
}
