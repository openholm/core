// Package adminapi is the core's admin HTTP API: one huma API under /api/v1 whose
// every operation goes through Register, which enforces who may call it.
package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"openholm.com/core/auth"
	"openholm.com/core/events"
	"openholm.com/core/live"
	"openholm.com/core/media"
	"openholm.com/core/menus"
	"openholm.com/core/module"
	"openholm.com/core/notify"
	"openholm.com/core/preview"
	"openholm.com/core/schedule"
	"openholm.com/core/settings"
	"openholm.com/core/site"
	"openholm.com/core/theme"
	"openholm.com/core/views"
)

// Deps are the services the operations use. Building the API never touches them,
// so Spec works with all of them nil.
type Deps struct {
	Auth  *auth.Store
	Sites *site.Store
	Authz auth.Authorizer
	// Throttle slows sign-in after failures (nil: a new one on the database of Auth).
	Throttle *auth.Throttle
	// TokenThrottle slows an address after failed access tokens; apart from Throttle, so a stale agent token never
	// slows sign-in (nil: a throttle named "token" on the database of Auth).
	TokenThrottle *auth.Throttle
	// ForgotThrottle limits reset mail per IP and per email; apart from Throttle, so failed sign-ins never block
	// a reset mail and reset requests never slow anyone's sign-in (nil: a throttle named "forgot" on the database of Auth).
	ForgotThrottle *auth.Throttle
	// ReadyThrottle limits repeated "Ready to publish" notices per entry (nil: a throttle named "ready" on the database of Auth).
	ReadyThrottle *auth.Throttle
	AdminHost     string
	Perms         func() []module.Permission
	// Collections and Menu list what modules registered; nil means none.
	Collections func() []module.CollectionDef
	Menu        func() []module.MenuItem
	// PanelGroups lists the Content panel groups modules declared (Registrar.PanelGroup); nil means none.
	PanelGroups func() []module.PanelGroup
	// Previews keeps preview tokens; SiteOrigin gives the origin a site host is reached on
	// (nil: site.Origin without a dev port).
	Previews *preview.Store
	// Views keeps the people's saved views of the content lists.
	Views    *views.Store
	Settings *settings.Store
	// Media keeps the sites' files. FetchURL copies files "From URL" (nil: media.NewURLClient(media.PublicAddr, nil), which
	// refuses every address that is not on the public internet).
	Media    *media.Store
	FetchURL *http.Client
	// MediaDriver names where the originals live, "local" or "s3", for the library's numbers ("": local).
	MediaDriver string
	// Presets gives the image presets of the sites using a theme, for the file drawer's crop previews (nil: the
	// built-in ones).
	Presets func(themeID string) map[string]theme.Preset
	// Starters lists a theme's page starters (nil: none).
	Starters func(themeID string) []theme.Starter
	// Patterns lists a theme's block patterns (nil: none).
	Patterns func(themeID string) []theme.Pattern
	// Menus keeps the site menus; MenuSlots lists the slots a theme declares and Pages resolves page items
	// (nil: none).
	Menus      *menus.Store
	MenuSlots  func(themeID string) []theme.MenuSlot
	Pages      module.PageResolver
	SiteOrigin func(host string) string
	Now        func() time.Time
	// CreateSite and AddLocale run the app's checks (nil: the site store's alone); Themes lists the
	// installed themes.
	CreateSite func(ctx context.Context, in site.CreateInput) (site.Site, error)
	AddLocale  func(ctx context.Context, siteID int64, code string) error
	Themes     func() []theme.Manifest
	// AddHost, RemoveHost and SetPrimaryHost run the app's host checks and announce site.changed (nil: the site
	// store's alone, announced through Events). AddHost returns the host as stored.
	AddHost        func(ctx context.Context, siteID int64, raw string) (string, error)
	RemoveHost     func(ctx context.Context, siteID int64, host string) error
	SetPrimaryHost func(ctx context.Context, siteID int64, host string) error
	// Events receives what the operations changed, after it committed (nil: nobody listens).
	Events *events.Bus
	// Live hands the changes to the streams of the open admin tabs (nil: no streams).
	Live *live.Hub
	// Strings are the modules' admin strings (Registrar.Strings); ModuleOps add the modules' operations
	// after the core's (Registrar.API).
	Strings   func() map[string]string
	ModuleOps []ModuleOps
	// Badges are the counts of the modules' menu items (Registrar.Badge).
	Badges []ModuleBadge
	// ModuleOf names the module behind a registration (kind OwnedCollection, OwnedMenu or OwnedSettings; "" is the
	// core's) and ModuleOn says whether a module is on for a site: what a module that is off registered is left out
	// of the site's admin (nil: everything is on).
	ModuleOf func(kind, id string) string
	ModuleOn func(ctx context.Context, siteID int64, module string) (bool, error)
	// Extensions lists the module admin extensions by module name, every module that serves one (the manifest keeps
	// those on for the site). Nil: none.
	Extensions func() map[string]ManifestExtension
	// Modules lists the build's modules as a site has them; SetModule switches one, refusing a locked one
	// (*LockedError) and an unknown one (ErrUnknownModule), and announces the change (nil: no modules).
	Modules   func(ctx context.Context, siteID int64) ([]ModuleOut, error)
	SetModule func(ctx context.Context, siteID int64, module string, on bool, by int64) error
	// SwitchTheme switches the site to a compiled theme after switching on the modules in enable, refusing an
	// unknown theme (site.ErrUnknownTheme), a running theme test (site.ErrTestRunning), a module in enable the theme
	// does not require or that is on already (*NotNeededError) and a theme needing a module still off
	// (*ModulesOffError); it announces the change (nil: no switch).
	SwitchTheme func(ctx context.Context, siteID int64, theme string, enable []string, by int64) error
	// SaveThemeTest stores the site's theme test as a draft (module.ValidationError with pointers inside the body,
	// site.ErrTestRunning); StartThemeTest starts it, with SwitchTheme's refusals of modules (site.ErrNoTest,
	// site.ErrTestRunning); StopThemeTest ends the running one and keeps a theme of it (site.ErrNoTest,
	// site.ErrUnknownTheme); DeleteThemeTest removes a draft (site.ErrTestRunning). Nil: none.
	SaveThemeTest   func(ctx context.Context, siteID int64, name string, arms []site.Arm, by int64) error
	StartThemeTest  func(ctx context.Context, siteID int64, enable []string, by int64) error
	StopThemeTest   func(ctx context.Context, siteID int64, keep string, by int64) error
	DeleteThemeTest func(ctx context.Context, siteID int64) error
	// StringsTable is the table of a site's public texts and their overrides, in one language ("": all; one the site
	// lacks is ErrStringsLocale); PutStrings saves overrides, refusing
	// bad entries with a module.ValidationError whose pointers are inside the body ({"strings": [...]}) (nil: none).
	StringsTable func(ctx context.Context, siteID int64, locale string) (StringsOut, error)
	PutStrings   func(ctx context.Context, siteID int64, in []StringIn, by int64) error
	// Jobs are the installation's background jobs for the jobs screen (nil: none).
	Jobs Jobs
	// Running gives the release this installation runs and since when, for the jobs screen (nil: unknown).
	Running func(ctx context.Context) (release string, since time.Time, err error)
	// Schedules keeps the entries' publish and unpublish times; Scheduler queues the job that runs each one, in the
	// transaction that writes it (nil: no scheduling; entries show no schedule).
	Schedules *schedule.Store
	Scheduler Scheduler
	// Mailer sends reset, invite and editorial notices; nil or unconfigured means mail is off.
	Mailer notify.Mailer
	// Telegram sends editorial notices to a site's Telegram chat; nil or unconfigured means Telegram is off.
	Telegram notify.Telegram
	// forgotJobs, when set, counts the detached reset-mail sends so tests can wait for them.
	forgotJobs *sync.WaitGroup
}

const (
	cookieName = "openholm_session"
	// basePath is where the API is mounted; the OpenAPI document lists it as the server URL.
	basePath = "/api/v1"
	// accessKey is the Operation.Metadata key holding an operation's Access.
	accessKey = "openholm.access"
)

// New builds the huma API ("openholm admin API", version "1") on a chi router that answers
// under /api/v1. Operations are added with Register.
func New(d Deps) (http.Handler, huma.API) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.MediaDriver == "" {
		d.MediaDriver = "local"
	}
	if d.FetchURL == nil {
		d.FetchURL = media.NewURLClient(media.PublicAddr, nil)
	}
	if d.Throttle == nil {
		d.Throttle = auth.NewThrottle(d.Auth.DB(), d.Now)
	}
	if d.TokenThrottle == nil {
		d.TokenThrottle = auth.NewThrottle(d.Auth.DB(), d.Now).Named("token")
	}
	if d.ForgotThrottle == nil {
		d.ForgotThrottle = auth.NewThrottle(d.Auth.DB(), d.Now).Named("forgot")
	}
	if d.ReadyThrottle == nil {
		d.ReadyThrottle = auth.NewThrottle(d.Auth.DB(), d.Now).Named("ready")
	}

	inner := chi.NewRouter()
	inner.NotFound(notFound)
	inner.MethodNotAllowed(methodNotAllowed)

	cfg := huma.DefaultConfig("openholm admin API", "1")
	cfg.OpenAPIPath, cfg.DocsPath, cfg.SchemasPath = "", "", "" // served (signed in only) below
	// No "$schema" property and Link header on answers.
	cfg.CreateHooks = nil
	cfg.Servers = []*huma.Server{{URL: basePath}}
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"session": {Type: "apiKey", In: "cookie", Name: cookieName,
			Description: "Session cookie set by POST /auth/sign-in. Calls other than GET also need the header X-Openholm: 1."},
	}
	api := humachi.New(inner, cfg)
	api.UseMiddleware(dropForms, guard(api, d))

	inner.Get("/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		extended, ok := sessionUse(r, d)
		if !ok {
			WriteProblem(w, http.StatusUnauthorized, "unauthenticated", "sign in first")
			return
		}
		if extended {
			// Same as the guard: a row extended on this use extends the browser cookie too.
			c, _ := r.Cookie(cookieName)
			fresh := d.sessionCookie(c.Value)
			w.Header().Add("Set-Cookie", fresh.String())
		}
		raw, err := api.OpenAPI().MarshalJSON()
		if err != nil {
			WriteProblem(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		w.Header().Set("Content-Type", "application/openapi+json")
		w.Write(raw)
	})

	registerAuthOps(api, d)
	registerMeOps(api, d)
	registerPeopleOps(api, d)
	registerRolesOps(api, d)
	registerCollectionOps(api, d)
	registerTrashOps(api, d)
	registerScheduleOps(api, d)
	registerBulkEntriesOps(api, d)
	registerSettingsOps(api, d)
	registerMenusOps(api, d)
	registerManifestOps(api, d)
	registerCountsOps(api, d)
	registerLiveOps(api, d)
	registerViewsOps(api, d)
	registerSitesOps(api, d)
	registerAuditOps(api, d)
	registerHostsOps(api, d)
	registerMediaOps(api, d)
	registerModulesOps(api, d)
	registerThemeOps(api, d)
	registerThemeTestOps(api, d)
	registerStringsOps(api, d)
	registerJobsOps(api, d)
	registerTokensOps(api, d)
	for _, m := range d.ModuleOps {
		m.Register(ownedAPI{api, m.Module})
	}

	root := chi.NewRouter()
	root.Use(noStore)
	root.NotFound(notFound)
	root.MethodNotAllowed(methodNotAllowed)
	root.Mount(basePath, inner)
	return root, api
}

// Spec returns the OpenAPI 3.1 document of the core operations as JSON.
func Spec(d Deps) ([]byte, error) {
	_, api := New(d)
	return json.MarshalIndent(api.OpenAPI(), "", "  ")
}

// dropForms removes the temp files a multipart body was spooled to once the call is over, also when the
// operation never ran (a refused or invalid form). The form is parsed on a copy of the request made deeper
// down, so the context handed on records it.
func dropForms(ctx huma.Context, next func(huma.Context)) {
	var form *multipart.Form
	next(formCtx{ctx, &form})
	if form != nil {
		form.RemoveAll()
	}
}

// humaCtx names the embedded context: huma.Context has a method called Context.
type humaCtx = huma.Context

// formCtx is a huma.Context that records the multipart form parsed through it or any copy of it.
type formCtx struct {
	humaCtx
	form **multipart.Form
}

// Unwrap lets humachi.Unwrap reach the adapter's context.
func (c formCtx) Unwrap() huma.Context { return c.humaCtx }

func (c formCtx) WithContext(ctx context.Context) huma.Context {
	return formCtx{huma.WithContext(c.humaCtx, ctx), c.form}
}

func (c formCtx) GetMultipartForm() (*multipart.Form, error) {
	f, err := c.humaCtx.GetMultipartForm()
	if f != nil {
		*c.form = f
	}
	return f, err
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	WriteProblem(w, http.StatusNotFound, "not_found", "not found")
}

func methodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	WriteProblem(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
}

// WriteProblem answers outside huma (router misses, openapi.json, the MCP endpoint) in the same shape.
func WriteProblem(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(&Problem{
		ErrorModel: huma.ErrorModel{Title: http.StatusText(status), Status: status, Detail: msg},
		Code:       code,
	})
}

// TokenUse says whether a call with a personal access token may run an operation.
type TokenUse int

const (
	TokenNever    TokenUse = iota // browser sessions only
	TokenAllowed                  // any token, within its user's rights and its sites
	TokenPublish                  // only a token that may publish
	TokenSettings                 // only a token that may change settings
)

// Access says who may call an operation. The zero value means any signed-in user, without tokens.
type Access struct {
	Public      bool     // no session needed
	Owner       bool     // owners only
	SitePerm    string   // permission needed on the site named by the path parameter {site}
	SiteMember  bool     // any role on the site named by {site} (an owner always has one); the handler checks the rest
	AnySitePerm string   // owner, or the permission on at least one site
	Token       TokenUse // whether an access token may call it
}

// Register adds op with the access check, the X-Openholm check for non-GET, and problem
// errors; every operation goes through it. An operation put on the API without it is
// still guarded: the guard defaults to "signed in".
func Register[I, O any](api huma.API, a Access, op huma.Operation, h func(ctx context.Context, in *I) (*O, error)) {
	if op.Metadata == nil {
		op.Metadata = map[string]any{}
	}
	op.Metadata[accessKey] = a
	if !a.Public {
		op.Security = []map[string][]string{{"session": {}}}
	}
	if op.MaxBodyBytes == 0 {
		// Above huma's 1 MiB default so an oversized field is refused by its schema (400), not by the size cap.
		op.MaxBodyBytes = 2 << 20
	}
	if a.Token == TokenSettings && op.Method != http.MethodGet && op.Method != http.MethodHead {
		h = logTokenWrite(op.OperationID, h)
	}
	huma.Register(api, op, h)
}

// logTokenWrite wraps the handler of a TokenSettings write so a call through an access token leaves one log line
// naming the operation, site, user and token. It logs when the handler returns without error; a browser session logs
// nothing.
func logTokenWrite[I, O any](opID string, h func(ctx context.Context, in *I) (*O, error)) func(ctx context.Context, in *I) (*O, error) {
	return func(ctx context.Context, in *I) (*O, error) {
		out, err := h(ctx, in)
		if err == nil {
			if t, ok := TokenFrom(ctx); ok {
				st, _ := SiteFrom(ctx)
				u, _ := UserFrom(ctx)
				slog.InfoContext(ctx, "adminapi: settings write via token", "op", opID, "site", st.ID, "user", u.ID, "token", t.ID)
			}
		}
		return out, err
	}
}

type ctxKey int

const (
	userKey ctxKey = iota
	siteKey
	reqKey
)

// request is what the guard learns about a call; handlers read it through helpers.
type request struct {
	user      auth.User
	signedIn  bool
	sessionID string
	cookie    string            // the session secret of a browser call
	token     *auth.AccessToken // the access token of a bearer call
	authz     auth.Authorizer   // what Can asks
	deps      *Deps             // the API's dependencies, for module helpers (DocUses)
	ip, ua    string
}

// UserFrom returns the signed-in user of the call.
func UserFrom(ctx context.Context) (auth.User, bool) {
	r, _ := ctx.Value(reqKey).(*request)
	if r == nil || !r.signedIn {
		return auth.User{}, false
	}
	return r.user, true
}

// TokenFrom returns the access token of a bearer call; false for a browser session.
func TokenFrom(ctx context.Context) (auth.AccessToken, bool) {
	r, _ := ctx.Value(reqKey).(*request)
	if r == nil || r.token == nil {
		return auth.AccessToken{}, false
	}
	return *r.token, true
}

// Can reports whether the signed-in user of the call holds perm on the site of the request, for a module's handler
// that decides on a permission of its own. False without a user, a site (an operation with Access.SitePerm or
// SiteMember) or a perm, and for an access token that does not reach the site; the user's rights bound a token's.
func Can(ctx context.Context, perm string) (bool, error) {
	u, ok := UserFrom(ctx)
	if !ok || perm == "" {
		return false, nil
	}
	st, ok := SiteFrom(ctx)
	if !ok || !tokenReaches(ctx, st.ID) {
		return false, nil
	}
	// A token never goes beyond its class: what its user may do, narrowed to what the token may.
	if t, ok := TokenFrom(ctx); ok && !tokenMay(t, perm) {
		return false, nil
	}
	az := reqFrom(ctx).authz
	if az == nil {
		return false, nil
	}
	return az.Can(ctx, u, st.ID, perm)
}

// CanEditBlocks reports whether the caller of the API call in ctx may edit, or edit their own, the entries of some
// collection with blocks on the site of the request (one of a module on there): what a module needs to show a page editor the things they place on
// a page (global blocks). False outside an API call.
func CanEditBlocks(ctx context.Context) (bool, error) {
	r := reqFrom(ctx)
	st, ok := SiteFrom(ctx)
	if r.deps == nil || !ok {
		return false, nil
	}
	for _, def := range r.deps.collections() {
		if def.Blocks == nil {
			continue
		}
		// The collection of a module that is off on the site is not there: its permissions open nothing.
		if on, err := r.deps.moduleOn(ctx, st.ID, OwnedCollection, def.Type); err != nil || !on {
			if err != nil {
				return false, err
			}
			continue
		}
		for _, p := range []string{def.Perms.Edit, def.Perms.EditOwn} {
			if p == "" {
				continue
			}
			ok, err := Can(ctx, p)
			if err != nil || ok {
				return ok, err
			}
		}
	}
	return false, nil
}

// tokenMay says whether the access token t may use permission perm at all, the per-permission side of the
// operation classes of bearer: publishing needs MayPublish, the permissions of the settings-class operations
// (settings, menus, themes, modules) need MaySettings, and people, roles and deleting (".delete": the trash is the
// browser's) are never a token's.
func tokenMay(t auth.AccessToken, perm string) bool {
	switch {
	case perm == "users.manage" || strings.HasPrefix(perm, "roles."):
		return false
	case strings.HasSuffix(perm, ".delete"):
		return false
	case strings.HasSuffix(perm, ".publish"):
		return t.MayPublish
	case perm == settings.PermSettings || perm == menus.PermEdit || perm == PermThemes || perm == PermModules:
		return t.MaySettings
	}
	return true
}

// tokenReaches reports whether the call may act on the site: always for a browser session, else when its token
// reaches it.
func tokenReaches(ctx context.Context, siteID int64) bool {
	t, ok := TokenFrom(ctx)
	return !ok || t.Reaches(siteID)
}

// SiteFrom returns the site named by {site}, for operations with Access.SitePerm.
func SiteFrom(ctx context.Context) (site.Site, bool) {
	s, ok := ctx.Value(siteKey).(site.Site)
	return s, ok
}

func reqFrom(ctx context.Context) *request {
	r, _ := ctx.Value(reqKey).(*request)
	if r == nil {
		return &request{}
	}
	return r
}

// ClientIP is the address of r's caller as the guard sees it (clientIP of its last X-Forwarded-For header).
func ClientIP(r *http.Request) string {
	xff := r.Header.Values("X-Forwarded-For")
	if len(xff) == 0 {
		return clientIP("", r.RemoteAddr)
	}
	return clientIP(xff[len(xff)-1], r.RemoteAddr)
}

// clientIP is the last X-Forwarded-For entry (the proxy replaces untrusted incoming
// values, so the last one is the address it saw) or else the connection's address.
// It is never empty.
func clientIP(xff, remote string) string {
	if xff != "" {
		parts := strings.Split(xff, ",")
		if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
			return ip
		}
	}
	if host, _, err := net.SplitHostPort(remote); err == nil && host != "" {
		return host
	}
	if remote != "" {
		return remote
	}
	return "unknown"
}

// sessionUse reports whether r carries a live session cookie and whether this use
// extended the session row (the caller then refreshes the cookie).
func sessionUse(r *http.Request, d Deps) (extended, ok bool) {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return false, false
	}
	_, _, extended, err = d.Auth.SessionUse(r.Context(), c.Value)
	return extended, err == nil
}

// setsOwnCookie lists the operations that answer with their own session cookie, so the
// guard must not add a second one.
var setsOwnCookie = map[string]bool{
	"auth-sign-out": true, "auth-sign-in": true, "auth-reset": true, "auth-invite-accept": true,
}

// guard runs before every operation: an access token (Authorization header) or the CSRF header and the session
// cookie, then the operation's Access.
func guard(api huma.API, d Deps) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		ctx.SetHeader("Cache-Control", "no-store")
		var a Access
		var opID string
		if op := ctx.Operation(); op != nil {
			a, _ = op.Metadata[accessKey].(Access)
			opID = op.OperationID
		}
		deny := func(status int, code, msg string) {
			huma.WriteErr(api, ctx, status, msg, codeErr(code))
		}

		req := &request{ip: clientIP(lastHeader(ctx, "X-Forwarded-For"), ctx.RemoteAddr()), ua: truncate(ctx.Header("User-Agent"), 256), authz: d.Authz, deps: &d}
		if h := ctx.Header("Authorization"); h != "" {
			// A token call ignores the cookie and needs no X-Openholm: a browser never sends a bearer on its own.
			if status, code, msg := bearer(ctx.Context(), d, req, h, a.Token); status != 0 {
				deny(status, code, msg)
				return
			}
		} else if m := ctx.Method(); m != http.MethodGet && m != http.MethodHead && ctx.Header("X-Openholm") != "1" {
			deny(http.StatusForbidden, "csrf", "missing X-Openholm header")
			return
		} else if c, err := huma.ReadCookie(ctx, cookieName); err == nil && c.Value != "" {
			u, sid, extended, err := d.Auth.SessionUse(ctx.Context(), c.Value)
			switch {
			case err == nil:
				req.user, req.signedIn, req.sessionID, req.cookie = u, true, sid, c.Value
				if extended && !setsOwnCookie[opID] {
					// The server row was extended: extend the browser cookie to match.
					fresh := d.sessionCookie(c.Value)
					ctx.AppendHeader("Set-Cookie", fresh.String())
				}
			case errors.Is(err, auth.ErrNoSession):
			default:
				slog.ErrorContext(ctx.Context(), "adminapi: session", "err", err)
				deny(http.StatusInternalServerError, "internal", "internal error")
				return
			}
		}
		if !a.Public && !req.signedIn {
			deny(http.StatusUnauthorized, "unauthenticated", "sign in first")
			return
		}

		c := huma.WithValue(ctx, reqKey, req)
		if req.signedIn {
			actor := module.Actor{UserID: req.user.ID}
			if req.token != nil {
				actor.TokenID = req.token.ID
			}
			c = huma.WithContext(c, module.WithActor(c.Context(), actor))
		}
		if a.Owner && !req.user.IsOwner {
			deny(http.StatusForbidden, "forbidden", "owners only")
			return
		}
		if a.SitePerm != "" {
			s, ok, status := siteAccess(ctx, d, req.user, req.token, a.SitePerm)
			if !ok {
				if status == http.StatusInternalServerError {
					deny(status, "internal", "internal error")
				} else if status == http.StatusNotFound {
					deny(status, "not_found", "site not found")
				} else {
					deny(status, "forbidden", "not allowed")
				}
				return
			}
			c = huma.WithValue(c, siteKey, s)
		}
		if a.SiteMember {
			s, ok, status := siteMember(ctx, d, req.user, req.token)
			if !ok {
				switch status {
				case http.StatusInternalServerError:
					deny(status, "internal", "internal error")
				case http.StatusNotFound:
					deny(status, "not_found", "site not found")
				default:
					deny(status, "forbidden", "not allowed")
				}
				return
			}
			c = huma.WithValue(c, siteKey, s)
		}
		if a.AnySitePerm != "" {
			ok, err := anySite(ctx.Context(), d, req.user, req.token, a.AnySitePerm)
			if err != nil {
				slog.ErrorContext(ctx.Context(), "adminapi: access", "err", err)
				deny(http.StatusInternalServerError, "internal", "internal error")
				return
			}
			if !ok {
				deny(http.StatusForbidden, "forbidden", "not allowed")
				return
			}
		}
		// A module's operation answers 404 on a site where the module is off.
		if owner, _ := opMeta(ctx, ownerKey).(string); owner != "" && d.ModuleOn != nil {
			if id, err := strconv.ParseInt(ctx.Param("site"), 10, 64); err == nil && id > 0 {
				on, err := d.ModuleOn(ctx.Context(), id, owner)
				if err != nil {
					slog.ErrorContext(ctx.Context(), "adminapi: module switch", "err", err)
					deny(http.StatusInternalServerError, "internal", "internal error")
					return
				}
				if !on {
					deny(http.StatusNotFound, "module_off", "the module is off on this site")
					return
				}
			}
		}
		if req.token != nil && d.Auth.TouchDue(*req.token) {
			if err := d.Auth.TouchAccessToken(ctx.Context(), req.token.ID, req.ip); err != nil {
				slog.ErrorContext(ctx.Context(), "adminapi: touch token", "err", err)
			}
		}
		next(c)
	}
}

// bearer signs req in with the access token of the Authorization header h, for an operation of token class use.
// A refusal returns its status, code and message; status 0 means signed in.
func bearer(ctx context.Context, d Deps, req *request, h string, use TokenUse) (int, string, string) {
	u, t, err := VerifyBearer(ctx, d.Auth, d.TokenThrottle, req.ip, h)
	if errors.Is(err, auth.ErrInvalidToken) {
		return http.StatusUnauthorized, "invalid_token", MsgInvalidToken
	}
	if errors.Is(err, ErrThrottleUnavailable) {
		slog.ErrorContext(ctx, "adminapi: access token", "err", err)
		return http.StatusServiceUnavailable, "unavailable", MsgUnavailable
	}
	if err != nil {
		slog.ErrorContext(ctx, "adminapi: access token", "err", err)
		return http.StatusInternalServerError, "internal", "internal error"
	}
	switch {
	case use == TokenNever:
		return http.StatusForbidden, "token_forbidden", "API tokens cannot call this operation"
	case use == TokenPublish && !t.MayPublish:
		return http.StatusForbidden, "token_forbidden", "this token may not publish"
	case use == TokenSettings && !t.MaySettings:
		return http.StatusForbidden, "token_forbidden", "this token may not change settings"
	}
	req.user, req.signedIn, req.token = u, true, &t
	return 0, "", ""
}

// MsgInvalidToken is the message of every 401 invalid_token: a wrong, revoked, expired or throttled token alike.
const MsgInvalidToken = "the token is invalid, revoked or expired"

// ErrThrottleUnavailable means the token throttle could not be read (the database failed): the call is refused
// without checking the token, and answered 503, not as a wrong token.
var ErrThrottleUnavailable = errors.New("the sign-in throttle cannot be read")

// MsgUnavailable is the message of a 503 unavailable for a token call.
const MsgUnavailable = "the server cannot check the token right now; try again shortly"

// VerifyBearer checks the Authorization header h of a call from ip: auth.ErrInvalidToken for a header that is not
// "Bearer <secret>", an address throttle slows down, or a wrong, revoked or expired token (counted against ip);
// ErrThrottleUnavailable when the throttle cannot be read.
func VerifyBearer(ctx context.Context, store *auth.Store, throttle *auth.Throttle, ip, h string) (auth.User, auth.AccessToken, error) {
	scheme, secret, _ := strings.Cut(strings.TrimSpace(h), " ")
	secret = strings.TrimSpace(secret)
	if !strings.EqualFold(scheme, "Bearer") || secret == "" {
		return auth.User{}, auth.AccessToken{}, auth.ErrInvalidToken
	}
	// A throttled address answers like a wrong token, without checking it; a throttle that cannot be read refuses
	// too (fails closed), as unavailable.
	wait, err := throttle.CheckIP(ip)
	if err != nil {
		return auth.User{}, auth.AccessToken{}, fmt.Errorf("%w: %w", ErrThrottleUnavailable, err)
	}
	if wait > 0 {
		return auth.User{}, auth.AccessToken{}, auth.ErrInvalidToken
	}
	u, t, err := store.VerifyAccessToken(ctx, secret)
	if errors.Is(err, auth.ErrInvalidToken) {
		throttle.FailIP(ip)
	}
	return u, t, err
}

// opMeta is the operation's metadata value at key; nil without one.
func opMeta(ctx huma.Context, key string) any {
	if op := ctx.Operation(); op != nil {
		return op.Metadata[key]
	}
	return nil
}

func lastHeader(ctx huma.Context, name string) string {
	var v string
	ctx.EachHeader(func(n, val string) {
		if strings.EqualFold(n, name) {
			v = val // the last occurrence wins
		}
	})
	return v
}

func truncate(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// resolveSite finds the site named by {site}; status is the refusal (0 when ok).
func resolveSite(ctx huma.Context, d Deps) (site.Site, int) {
	id, err := strconv.ParseInt(ctx.Param("site"), 10, 64)
	if err != nil || id <= 0 {
		return site.Site{}, http.StatusNotFound
	}
	s, err := d.Sites.ByID(ctx.Context(), id)
	if errors.Is(err, site.ErrNotFound) {
		return site.Site{}, http.StatusNotFound
	}
	if err != nil {
		slog.ErrorContext(ctx.Context(), "adminapi: site", "err", err)
		return site.Site{}, http.StatusInternalServerError
	}
	return s, 0
}

// siteAccess resolves {site} and checks perm on it, and that tok (nil for a browser session) reaches it; status is
// the refusal (0 when ok).
func siteAccess(ctx huma.Context, d Deps, u auth.User, tok *auth.AccessToken, perm string) (site.Site, bool, int) {
	s, status := resolveSite(ctx, d)
	if status != 0 {
		return site.Site{}, false, status
	}
	if tok != nil && !tok.Reaches(s.ID) {
		return site.Site{}, false, http.StatusForbidden
	}
	can, err := d.Authz.Can(ctx.Context(), u, s.ID, perm)
	if err != nil {
		slog.ErrorContext(ctx.Context(), "adminapi: can", "err", err)
		return site.Site{}, false, http.StatusInternalServerError
	}
	if !can {
		return site.Site{}, false, http.StatusForbidden
	}
	return s, true, 0
}

// siteMember resolves {site} and requires u to hold a role there (owners always do) and tok (nil for a browser
// session) to reach it.
func siteMember(ctx huma.Context, d Deps, u auth.User, tok *auth.AccessToken) (site.Site, bool, int) {
	s, status := resolveSite(ctx, d)
	if status != 0 {
		return site.Site{}, false, status
	}
	// Before the owner's pass: an owner's token is limited to its sites too.
	if tok != nil && !tok.Reaches(s.ID) {
		return site.Site{}, false, http.StatusForbidden
	}
	member, err := isMember(ctx.Context(), d, u, s.ID)
	if err != nil {
		slog.ErrorContext(ctx.Context(), "adminapi: roles", "err", err)
		return site.Site{}, false, http.StatusInternalServerError
	}
	if !member {
		return site.Site{}, false, http.StatusForbidden
	}
	return s, true, 0
}

// isMember reports whether u holds a role on the site; an owner always does.
func isMember(ctx context.Context, d Deps, u auth.User, siteID int64) (bool, error) {
	if u.IsOwner {
		return true, nil
	}
	roles, err := d.Auth.UserSiteRoles(ctx, u.ID)
	if err != nil {
		return false, err
	}
	_, ok := roles[siteID]
	return ok, nil
}

// anySite reports whether u is an owner or has perm on some site; with tok (nil for a browser session), only the
// sites it reaches count, for an owner too.
func anySite(ctx context.Context, d Deps, u auth.User, tok *auth.AccessToken, perm string) (bool, error) {
	if u.IsOwner && (tok == nil || tok.AllSites) {
		return true, nil
	}
	sites, err := d.Sites.List(ctx)
	if err != nil {
		return false, err
	}
	for _, s := range sites {
		if tok != nil && !tok.Reaches(s.ID) {
			continue
		}
		if u.IsOwner {
			return true, nil
		}
		ok, err := d.Authz.Can(ctx, u, s.ID, perm)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}
