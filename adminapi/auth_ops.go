package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/site"
)

// fail logs an unexpected failure and answers 500.
func fail(ctx context.Context, what string, err error) error {
	slog.ErrorContext(ctx, "adminapi: "+what, "err", err)
	return internal()
}

// throttled reserves a password attempt for email from ip. It answers 429 with
// Retry-After (whole seconds, rounded up) when the caller must wait.
func throttled(d Deps, email, ip string) error {
	wait := d.Throttle.Reserve(email, ip)
	if wait <= 0 {
		return nil
	}
	secs := strconv.Itoa(int(math.Ceil(wait.Seconds())))
	return huma.ErrorWithHeaders(
		problem(http.StatusTooManyRequests, "throttled", "too many failed attempts, try again later"),
		http.Header{"Retry-After": {secs}})
}

// secureCookie is false only for a dev admin host (localhost, *.localhost).
func (d Deps) secureCookie() bool {
	return !site.IsDevHost(d.AdminHost)
}

func (d Deps) sessionCookie(token string) http.Cookie {
	return http.Cookie{
		Name: cookieName, Value: token, Path: "/", MaxAge: int(auth.SessionTTL / time.Second),
		HttpOnly: true, Secure: d.secureCookie(), SameSite: http.SameSiteLaxMode,
	}
}

func (d Deps) clearedCookie() http.Cookie {
	c := d.sessionCookie("")
	c.MaxAge = -1
	return c
}

// startSession opens a session for u and returns the cookie that carries it.
// A live session the request came with is revoked first, so it cannot outlive the new one.
func startSession(ctx context.Context, d Deps, u auth.User) (http.Cookie, error) {
	req := reqFrom(ctx)
	if req.cookie != "" {
		if err := d.Auth.RevokeSession(ctx, req.cookie); err != nil {
			return http.Cookie{}, fail(ctx, "revoke old session", err)
		}
	}
	token, err := d.Auth.NewSession(ctx, u.ID, req.ua, req.ip)
	if err != nil {
		return http.Cookie{}, fail(ctx, "new session", err)
	}
	return d.sessionCookie(token), nil
}

// cookieOut is the answer of an operation that sets the session cookie: 204.
type cookieOut struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
}

type stateOut struct {
	Body struct {
		HasUsers bool `json:"hasUsers"`
		SignedIn bool `json:"signedIn"`
		Mail     bool `json:"mail" doc:"The installation can send mail, so a password reset can be asked for by e-mail"`
		// Brand is public: the sign-in screen shows it before anyone is known.
		Brand BrandInfo `json:"brand" doc:"The installation's name, sign-in note and image addresses"`
	}
}

type signInIn struct {
	Body struct {
		Email    string `json:"email" minLength:"1" maxLength:"320"`
		Password string `json:"password" minLength:"1" maxLength:"1024"`
	}
}

type forgotIn struct {
	Body struct {
		Email string `json:"email" minLength:"1" maxLength:"320"`
	}
}

type resetIn struct {
	Body struct {
		Token    string `json:"token" minLength:"1" maxLength:"256"`
		Password string `json:"password" maxLength:"1024"`
	}
}

type inviteInfoIn struct {
	Token string `query:"token" minLength:"1" maxLength:"256"`
}

type inviteInfoOut struct {
	Body struct {
		Email    string   `json:"email"`
		SiteName string   `json:"siteName"`
		RoleName string   `json:"roleName"`
		Locales  []string `json:"locales" nullable:"false" doc:"The languages the invite limits the person to; empty: all"`
	}
}

type inviteAcceptIn struct {
	Body struct {
		Token    string `json:"token" minLength:"1" maxLength:"256"`
		Name     string `json:"name" minLength:"1" maxLength:"200"`
		Password string `json:"password" maxLength:"1024"`
	}
}

// tokenErr maps the errors of one-time links to answers.
func tokenErr(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, auth.ErrTokenInvalid):
		return problem(http.StatusBadRequest, "token_invalid", "this link is invalid, used or expired")
	case errors.Is(err, auth.ErrWeakPassword):
		return problem(http.StatusBadRequest, "weak_password", "password is too weak", fieldErr("/password", err.Error()))
	case errors.Is(err, auth.ErrEmailTaken):
		return problem(http.StatusConflict, "email_taken", "an account with this email already exists")
	}
	return fail(ctx, "one-time link", err)
}

func registerAuthOps(api huma.API, d Deps) {
	Register(api, Access{Public: true}, huma.Operation{
		OperationID: "auth-state", Method: http.MethodGet, Path: "/auth/state", Tags: []string{"auth"},
		Summary: "Whether any user exists and whether the caller is signed in",
	}, func(ctx context.Context, _ *struct{}) (*stateOut, error) {
		n, err := d.Auth.CountUsers(ctx)
		if err != nil {
			return nil, fail(ctx, "count users", err)
		}
		out := &stateOut{}
		out.Body.HasUsers = n > 0
		_, out.Body.SignedIn = UserFrom(ctx)
		out.Body.Mail = d.mailOn()
		// A branding value that cannot be read must not lock people out of the sign-in screen.
		if v, err := loadBrand(ctx, d); err != nil {
			slog.WarnContext(ctx, "adminapi: brand unreadable", "err", err)
		} else {
			out.Body.Brand = brandInfo(v)
		}
		return out, nil
	})

	Register(api, Access{Public: true}, huma.Operation{
		OperationID: "auth-forgot", Method: http.MethodPost, Path: "/auth/forgot", Tags: []string{"auth"},
		Summary: "Mail a password reset link; the answer is the same for every address", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *forgotIn) (*struct{}, error) {
		if !d.mailOn() {
			return nil, problem(http.StatusNotFound, "mail_off", "this installation does not send mail")
		}
		email, ip := in.Body.Email, reqFrom(ctx).ip
		// Every request counts on the IP and the email in a throttle of its own, so from the 5th in the window
		// nothing is mailed. The answer never tells whether it was, and it never waits for the lookup or SMTP:
		// a known and an unknown address take the same path. A request while the keys wait already is not counted:
		// it would only queue a write on the keys a flood holds.
		if d.ForgotThrottle.Wait(email, ip) > 0 {
			return nil, nil
		}
		d.ForgotThrottle.Fail(email, ip)
		if d.ForgotThrottle.Wait(email, ip) > 0 {
			return nil, nil
		}
		d.mailReset(ctx, email)
		return nil, nil
	})

	Register(api, Access{Public: true}, huma.Operation{
		OperationID: "auth-sign-in", Method: http.MethodPost, Path: "/auth/sign-in", Tags: []string{"auth"},
		Summary: "Sign in with email and password", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *signInIn) (*cookieOut, error) {
		req := reqFrom(ctx)
		email, pw := in.Body.Email, in.Body.Password
		// The attempt is reserved before the password is checked, atomically, so a locked-out
		// or parallel caller costs no hash. A bad password leaves the reservation as a failure.
		if err := throttled(d, email, req.ip); err != nil {
			return nil, err
		}
		u, err := d.Auth.Authenticate(ctx, email, pw)
		if errors.Is(err, auth.ErrBadCredentials) {
			return nil, problem(http.StatusUnauthorized, "bad_credentials", "email or password is wrong")
		}
		if err != nil {
			return nil, fail(ctx, "authenticate", err)
		}
		d.Throttle.Success(email, req.ip)
		c, err := startSession(ctx, d, u)
		if err != nil {
			return nil, err
		}
		return &cookieOut{SetCookie: c}, nil
	})

	Register(api, Access{}, huma.Operation{
		OperationID: "auth-sign-out", Method: http.MethodPost, Path: "/auth/sign-out", Tags: []string{"auth"},
		Summary: "End the current session", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, _ *struct{}) (*cookieOut, error) {
		if err := d.Auth.RevokeSession(ctx, reqFrom(ctx).cookie); err != nil {
			return nil, fail(ctx, "revoke session", err)
		}
		return &cookieOut{SetCookie: d.clearedCookie()}, nil
	})

	Register(api, Access{Public: true}, huma.Operation{
		OperationID: "auth-reset", Method: http.MethodPost, Path: "/auth/reset", Tags: []string{"auth"},
		Summary: "Set a new password through a reset link and sign in", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *resetIn) (*cookieOut, error) {
		u, err := d.Auth.UseReset(ctx, in.Body.Token, in.Body.Password)
		if err != nil {
			return nil, tokenErr(ctx, err)
		}
		c, err := startSession(ctx, d, u)
		if err != nil {
			return nil, err
		}
		return &cookieOut{SetCookie: c}, nil
	})

	Register(api, Access{Public: true}, huma.Operation{
		OperationID: "auth-invite-info", Method: http.MethodGet, Path: "/auth/invite", Tags: []string{"auth"},
		Summary: "What an invite link is for",
	}, func(ctx context.Context, in *inviteInfoIn) (*inviteInfoOut, error) {
		inv, st, role, err := inviteParts(ctx, d, in.Token)
		if err != nil {
			return nil, err
		}
		out := &inviteInfoOut{}
		out.Body.Email, out.Body.SiteName, out.Body.RoleName = inv.Email, st.Name, role.Name
		out.Body.Locales = shownLocales(false, inv.Locales)
		return out, nil
	})

	Register(api, Access{Public: true}, huma.Operation{
		OperationID: "auth-invite-accept", Method: http.MethodPost, Path: "/auth/invite", Tags: []string{"auth"},
		Summary: "Accept an invite: create the account, give it the role and sign in", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *inviteAcceptIn) (*cookieOut, error) {
		// The role is checked before the link is used, so a vanished role leaves the link alive.
		inv, _, _, err := inviteParts(ctx, d, in.Body.Token)
		if err != nil {
			return nil, err
		}
		u, _, err := d.Auth.UseInvite(ctx, in.Body.Token, in.Body.Name, in.Body.Password)
		if err != nil {
			return nil, tokenErr(ctx, err)
		}
		if err := d.Auth.SetSiteMember(ctx, u.ID, inv.SiteID, inv.RoleID, inv.Locales); err != nil {
			return nil, fail(ctx, "set invited role", err)
		}
		c, err := startSession(ctx, d, u)
		if err != nil {
			return nil, err
		}
		return &cookieOut{SetCookie: c}, nil
	})
}

// inviteParts reads a live invite with its site and role; the role may have been deleted since.
func inviteParts(ctx context.Context, d Deps, token string) (auth.Invite, site.Site, auth.Role, error) {
	inv, err := d.Auth.PeekInvite(ctx, token)
	if err != nil {
		return inv, site.Site{}, auth.Role{}, tokenErr(ctx, err)
	}
	st, err := d.Sites.ByID(ctx, inv.SiteID)
	if errors.Is(err, site.ErrNotFound) {
		return inv, st, auth.Role{}, tokenErr(ctx, auth.ErrTokenInvalid)
	}
	if err != nil {
		return inv, st, auth.Role{}, fail(ctx, "invite site", err)
	}
	roles, err := d.Auth.ListRoles(ctx)
	if err != nil {
		return inv, st, auth.Role{}, fail(ctx, "invite role", err)
	}
	for _, r := range roles {
		if r.ID == inv.RoleID {
			return inv, st, r, inviteStillAllowed(ctx, d, inv, st, r)
		}
	}
	return inv, st, auth.Role{}, problem(http.StatusConflict, "role_gone", "the role of this invite no longer exists")
}

// inviteStillAllowed re-checks, when an invite is read or accepted, that its creator may still
// make it: an enabled account that is an owner or still holds users.manage on the site and
// whose permissions there cover the invited role. Otherwise the link is refused and stays unused.
func inviteStillAllowed(ctx context.Context, d Deps, inv auth.Invite, st site.Site, role auth.Role) error {
	revoked := problem(http.StatusConflict, "invite_revoked", "this invite is no longer valid")
	creator, err := d.Auth.UserByID(ctx, inv.CreatedBy)
	if errors.Is(err, auth.ErrNotFound) {
		return revoked
	}
	if err != nil {
		return fail(ctx, "invite creator", err)
	}
	if creator.DisabledAt != nil {
		return revoked
	}
	if creator.IsOwner {
		return nil
	}
	can, err := d.Authz.Can(ctx, creator, st.ID, "users.manage")
	if err != nil {
		return fail(ctx, "invite creator access", err)
	}
	if !can {
		return revoked
	}
	within, err := withinOwn(ctx, d, creator, st, role)
	if err != nil {
		return fail(ctx, "invite creator permissions", err)
	}
	if !within {
		return revoked
	}
	return nil
}
