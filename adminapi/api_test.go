package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/uptrace/bun"

	"openholm.com/core/auth"
	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/media"
	"openholm.com/core/media/storage"
	"openholm.com/core/menus"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
	"openholm.com/core/preview"
	"openholm.com/core/settings"
	"openholm.com/core/site"
)

const goodPw = "correct horse battery"

var testPerms = []module.Permission{
	{ID: "users.manage", Label: "Manage people", Group: "People"},
	{ID: "pages.edit", Label: "Edit pages", Group: "Pages", Defaults: []string{"editor"}},
	{ID: "pages.create", Label: "Create pages", Group: "Pages", Defaults: []string{"editor", "author"}},
}

type env struct {
	t        *testing.T
	h        http.Handler
	api      huma.API
	auth     *auth.Store
	sites    *site.Store
	throttle *auth.Throttle
	db       *bun.DB
	previews *preview.Store
	settings *settings.Store
	menus    *menus.Store
	media    *media.Store
	mem      *storage.Memory // the media's bytes
	// forgotJobs counts the detached reset-mail sends (set by envWithMail).
	forgotJobs *sync.WaitGroup
}

// newEnv builds the API over a migrated temp DB.
func newEnv(t *testing.T, adminHost string) *env {
	t.Helper()
	return newEnvWith(t, adminHost, testPerms, nil)
}

// newEnvWith is newEnv with its own registered permissions and a hook to set more Deps.
func newEnvWith(t *testing.T, adminHost string, perms []module.Permission, tweak func(*Deps)) *env {
	t.Helper()
	return newEnvDB(t, adminHost, perms, func(_ *bun.DB, d *Deps) {
		if tweak != nil {
			tweak(d)
		}
	})
}

// newEnvDB is newEnvWith whose hook also gets the database, for Deps built over it (the schedules and their jobs).
func newEnvDB(t *testing.T, adminHost string, perms []module.Permission, tweak func(*bun.DB, *Deps)) *env {
	t.Helper()
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	as := auth.NewStore(b)
	if err := as.SyncPermissions(ctx, perms); err != nil {
		t.Fatal(err)
	}
	ids := func() []string {
		out := make([]string, len(perms))
		for i, p := range perms {
			out[i] = p.ID
		}
		return out
	}
	mem := storage.NewMemory()
	e := &env{t: t, auth: as, sites: site.NewStore(b), throttle: auth.NewThrottle(b, time.Now), db: b, previews: preview.NewStore(b, time.Now), settings: settings.NewStore(b, nil), menus: menus.NewStore(b, nil),
		mem: mem, media: media.NewStore(b, mem, nil)}
	d := Deps{
		Auth: as, Sites: e.sites, Authz: auth.NewRoleAuthorizer(as, ids), Throttle: e.throttle,
		AdminHost: adminHost, Perms: func() []module.Permission { return perms }, Previews: e.previews, Settings: e.settings,
		Menus: e.menus, Media: e.media,
	}
	if tweak != nil {
		tweak(b, &d)
	}
	e.h, e.api = New(d)
	return e
}

func (e *env) user(email string, owner bool) auth.User {
	e.t.Helper()
	u, err := e.auth.CreateUser(context.Background(), email, "Name of "+email, goodPw, owner)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *env) site(host string) site.Site {
	e.t.Helper()
	s, err := e.sites.Create(context.Background(), site.CreateInput{Name: "Site " + host, Host: host, DefaultLocale: "en", Theme: "default"})
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *env) roleID(key string) int64 {
	e.t.Helper()
	roles, err := e.auth.ListRoles(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, r := range roles {
		if r.Key == key {
			return r.ID
		}
	}
	e.t.Fatalf("no role %q", key)
	return 0
}

func (e *env) grant(u auth.User, s site.Site, roleKey string) {
	e.t.Helper()
	id := e.roleID(roleKey)
	if err := e.auth.SetSiteRole(context.Background(), u.ID, s.ID, &id); err != nil {
		e.t.Fatal(err)
	}
}

type reqOpt func(*http.Request)

func noOpenholm(r *http.Request) { r.Header.Del("X-Openholm") }

func withCookie(c *http.Cookie) reqOpt {
	return func(r *http.Request) {
		if c != nil {
			r.AddCookie(c)
		}
	}
}

func withHeader(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }

// do sends a request with the CSRF header set (use noOpenholm to drop it).
func (e *env) do(method, path string, body any, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd *bytes.Reader
	switch b := body.(type) {
	case nil:
		rd = bytes.NewReader(nil)
	case string:
		rd = bytes.NewReader([]byte(b))
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, rd)
	req.Host = "admin.example"
	req.Header.Set("X-Openholm", "1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

// signIn returns the session cookie of a successful sign-in.
func (e *env) signIn(email, pw string) *http.Cookie {
	e.t.Helper()
	rec := e.do("POST", "/auth/sign-in", map[string]string{"email": email, "password": pw})
	if rec.Code != http.StatusNoContent {
		e.t.Fatalf("sign-in %s = %d %s", email, rec.Code, rec.Body)
	}
	return sessionCookie(e.t, rec)
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "openholm_session" {
			return c
		}
	}
	t.Fatalf("no openholm_session cookie in %v", rec.Header()["Set-Cookie"])
	return nil
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
}

type prob struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
	Errors []struct {
		Location string `json:"location"`
		Message  string `json:"message"`
		Value    any    `json:"value"`
	} `json:"errors"`
}

func wantProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) prob {
	t.Helper()
	var p prob
	decode(t, rec, &p)
	if rec.Code != status || p.Code != code || p.Status != status {
		t.Fatalf("got %d code=%q status=%d body=%s; want %d %q", rec.Code, p.Code, p.Status, rec.Body, status, code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	return p
}

func wantLocation(t *testing.T, p prob, loc string) {
	t.Helper()
	for _, e := range p.Errors {
		if e.Location == loc {
			return
		}
	}
	t.Errorf("no error at %q in %+v", loc, p.Errors)
}

func TestEveryOperationIsGuarded(t *testing.T) {
	e := newEnv(t, "admin.example")
	n := 0
	for path, item := range e.api.OpenAPI().Paths {
		path = strings.ReplaceAll(path, "{site}", "1")
		for method, op := range map[string]*huma.Operation{
			"GET": item.Get, "POST": item.Post, "PUT": item.Put, "PATCH": item.Patch, "DELETE": item.Delete,
		} {
			if op == nil {
				continue
			}
			n++
			acc, _ := op.Metadata["openholm.access"].(Access)
			public := acc.Public
			if method != "GET" {
				rec := e.do(method, path, "{}", noOpenholm)
				wantProblem(t, rec, 403, "csrf")
			}
			if public {
				continue
			}
			rec := e.do(method, path, "{}")
			if rec.Code != 401 {
				t.Errorf("%s %s without cookie = %d, want 401", method, path, rec.Code)
			}
			rec = e.do(method, path, "{}", withCookie(&http.Cookie{Name: "openholm_session", Value: "bogus"}))
			if rec.Code != 401 {
				t.Errorf("%s %s with a bogus cookie = %d, want 401", method, path, rec.Code)
			}
		}
	}
	if n < 10 {
		t.Errorf("walked %d operations, want at least 10", n)
	}
}

func TestAPINoStore(t *testing.T) {
	e := newEnv(t, "admin.example")
	for _, c := range []struct{ method, path string }{
		{"GET", "/auth/state"}, {"GET", "/me"}, {"GET", "/nope"}, {"POST", "/auth/sign-in"},
	} {
		rec := e.do(c.method, c.path, nil, noOpenholm)
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s %s (%d) Cache-Control = %q, want no-store", c.method, c.path, rec.Code, cc)
		}
	}
	if rec := e.do("GET", "/nope", nil); rec.Code != 404 {
		t.Errorf("unknown path = %d, want 404", rec.Code)
	}
}

func TestSignInFlow(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", true)
	rec := e.do("POST", "/auth/sign-in", map[string]string{"email": " Alex@Site.TEST ", "password": goodPw})
	if rec.Code != 204 {
		t.Fatalf("sign-in = %d %s", rec.Code, rec.Body)
	}
	raw := rec.Header().Get("Set-Cookie")
	for _, want := range []string{"openholm_session=", "HttpOnly", "Secure", "SameSite=Lax", "Path=/", "Max-Age=2592000"} {
		if !strings.Contains(raw, want) {
			t.Errorf("Set-Cookie %q lacks %q", raw, want)
		}
	}
	if strings.Contains(raw, "Domain") {
		t.Errorf("Set-Cookie %q has a Domain", raw)
	}
	c := sessionCookie(t, rec)
	if rec := e.do("GET", "/me", nil, withCookie(c)); rec.Code != 200 {
		t.Fatalf("GET /me = %d %s", rec.Code, rec.Body)
	}
	rec = e.do("POST", "/auth/sign-out", nil, withCookie(c))
	if rec.Code != 204 {
		t.Fatalf("sign-out = %d %s", rec.Code, rec.Body)
	}
	cleared := sessionCookie(t, rec)
	if cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Errorf("sign-out cookie = %+v, want an expired empty one", cleared)
	}
	if rec := e.do("GET", "/me", nil, withCookie(c)); rec.Code != 401 {
		t.Errorf("GET /me after sign-out = %d, want 401", rec.Code)
	}
}

// backdate moves every session's last_seen_at back by d, as if it had been idle that long.
func (e *env) backdate(d time.Duration) {
	e.t.Helper()
	old := time.Now().UTC().Add(-d).Format("2006-01-02T15:04:05Z")
	if _, err := e.db.Exec("UPDATE core_sessions SET last_seen_at = ?", old); err != nil {
		e.t.Fatal(err)
	}
}

func TestSessionCookieRefreshedOnUse(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", true)
	c := e.signIn("alex@site.test", goodPw)

	// Within the hour the server row is left alone and no cookie is sent.
	if rec := e.do("GET", "/me", nil, withCookie(c)); rec.Code != 200 || len(rec.Header().Values("Set-Cookie")) != 0 {
		t.Fatalf("fresh session: %d, Set-Cookie %q", rec.Code, rec.Header().Values("Set-Cookie"))
	}

	// After the threshold the cookie is extended with the sign-in attributes.
	e.backdate(61 * time.Minute)
	rec := e.do("GET", "/me", nil, withCookie(c))
	if rec.Code != 200 {
		t.Fatalf("GET /me = %d %s", rec.Code, rec.Body)
	}
	raws := rec.Header().Values("Set-Cookie")
	if len(raws) != 1 {
		t.Fatalf("Set-Cookie = %q, want exactly one", raws)
	}
	for _, want := range []string{"openholm_session=" + c.Value, "HttpOnly", "Secure", "SameSite=Lax", "Path=/", "Max-Age=2592000"} {
		if !strings.Contains(raws[0], want) {
			t.Errorf("Set-Cookie %q lacks %q", raws[0], want)
		}
	}
	if strings.Contains(raws[0], "Domain") {
		t.Errorf("Set-Cookie %q has a Domain", raws[0])
	}

	// The extension is recorded, so the next call in the hour sends nothing.
	if rec := e.do("GET", "/me", nil, withCookie(c)); len(rec.Header().Values("Set-Cookie")) != 0 {
		t.Errorf("second call Set-Cookie = %q, want none", rec.Header().Values("Set-Cookie"))
	}

	// Sign-out never refreshes: the only cookie is the cleared one.
	e.backdate(61 * time.Minute)
	rec = e.do("POST", "/auth/sign-out", nil, withCookie(c))
	raws = rec.Header().Values("Set-Cookie")
	if len(raws) != 1 || sessionCookie(t, rec).MaxAge >= 0 {
		t.Errorf("sign-out Set-Cookie = %q, want only the cleared cookie", raws)
	}
}

func TestSessionCookieRefreshNotSecureOnLocalhost(t *testing.T) {
	e := newEnv(t, "admin.localhost")
	e.user("alex@site.test", true)
	c := e.signIn("alex@site.test", goodPw)
	e.backdate(2 * time.Hour)
	raw := e.do("GET", "/me", nil, withCookie(c)).Header().Get("Set-Cookie")
	if !strings.Contains(raw, "HttpOnly") || strings.Contains(raw, "Secure") || !strings.Contains(raw, "Max-Age=2592000") {
		t.Errorf("Set-Cookie = %q, want HttpOnly, Max-Age 2592000, no Secure", raw)
	}
}

func TestCookieNotSecureOnLocalhost(t *testing.T) {
	for _, host := range []string{"admin.localhost", "localhost"} {
		e := newEnv(t, host)
		e.user("alex@site.test", true)
		rec := e.do("POST", "/auth/sign-in", map[string]string{"email": "alex@site.test", "password": goodPw})
		if rec.Code != 204 {
			t.Fatalf("%s: sign-in = %d", host, rec.Code)
		}
		if raw := rec.Header().Get("Set-Cookie"); strings.Contains(raw, "Secure") || !strings.Contains(raw, "HttpOnly") {
			t.Errorf("%s: Set-Cookie = %q, want HttpOnly without Secure", host, raw)
		}
	}
	// A host that merely contains "localhost" is not a dev host.
	e := newEnv(t, "notlocalhost.example")
	e.user("alex@site.test", true)
	rec := e.do("POST", "/auth/sign-in", map[string]string{"email": "alex@site.test", "password": goodPw})
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "Secure") {
		t.Errorf("Set-Cookie = %q, want Secure", rec.Header().Get("Set-Cookie"))
	}
}

func TestSignInBadCredentials(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	wrong := e.do("POST", "/auth/sign-in", map[string]string{"email": "alex@site.test", "password": "wrong horse battery"})
	unknown := e.do("POST", "/auth/sign-in", map[string]string{"email": "nobody@site.test", "password": "wrong horse battery"})
	wantProblem(t, wrong, 401, "bad_credentials")
	wantProblem(t, unknown, 401, "bad_credentials")
	if wrong.Body.String() != unknown.Body.String() {
		t.Errorf("bodies differ:\n%s\n%s", wrong.Body, unknown.Body)
	}
	if wrong.Header().Get("Set-Cookie") != "" {
		t.Errorf("failed sign-in set a cookie")
	}
}

func TestSignInThrottled(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	body := map[string]string{"email": "alex@site.test", "password": "wrong horse battery"}
	for i := 1; i <= 5; i++ {
		wantProblem(t, e.do("POST", "/auth/sign-in", body), 401, "bad_credentials")
	}
	rec := e.do("POST", "/auth/sign-in", body)
	wantProblem(t, rec, 429, "throttled")
	if ra := rec.Header().Get("Retry-After"); ra != "15" {
		t.Errorf("Retry-After = %q, want 15", ra)
	}
	// Even the right password waits.
	rec = e.do("POST", "/auth/sign-in", map[string]string{"email": "alex@site.test", "password": goodPw})
	wantProblem(t, rec, 429, "throttled")
}

func TestSignInThrottleKeysOnForwardedIP(t *testing.T) {
	e := newEnv(t, "admin.example")
	for i := 1; i <= 5; i++ {
		e.do("POST", "/auth/sign-in", map[string]string{"email": "x" + string(rune('a'+i)) + "@site.test", "password": "wrong horse battery"},
			withHeader("X-Forwarded-For", "198.51.100.9, 203.0.113.7"))
	}
	// The same last XFF entry is throttled whatever the email is; another is not.
	rec := e.do("POST", "/auth/sign-in", map[string]string{"email": "fresh@site.test", "password": "wrong horse battery"},
		withHeader("X-Forwarded-For", "10.0.0.1, 203.0.113.7"))
	wantProblem(t, rec, 429, "throttled")
	rec = e.do("POST", "/auth/sign-in", map[string]string{"email": "fresh@site.test", "password": "wrong horse battery"},
		withHeader("X-Forwarded-For", "203.0.113.8"))
	wantProblem(t, rec, 401, "bad_credentials")
}

func TestSignInRejectsHugePassword(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	huge := strings.Repeat("a", 1<<20)
	// More refusals than the throttle allows: none may count as a failed sign-in.
	for i := 0; i < 7; i++ {
		rec := e.do("POST", "/auth/sign-in", map[string]string{"email": "alex@site.test", "password": huge})
		if rec.Code != 400 {
			t.Fatalf("huge password = %d, want 400 (%.200s)", rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "aaaaaaaa") {
			t.Fatalf("the refusal echoes the password")
		}
		var p prob
		decode(t, rec, &p)
		wantLocation(t, p, "/password")
	}
	if w := e.throttle.Wait("alex@site.test", "192.0.2.1"); w != 0 {
		t.Errorf("throttle wait = %v after refused requests", w)
	}
	e.signIn("alex@site.test", goodPw)
}

func TestAuthStateNoUsers(t *testing.T) {
	e := newEnv(t, "admin.example")
	rec := e.do("GET", "/auth/state", nil)
	var got map[string]any
	decode(t, rec, &got)
	if rec.Code != 200 || len(got) != 4 || got["hasUsers"] != false || got["signedIn"] != false || got["mail"] != false {
		t.Errorf("state = %d %s, want hasUsers=false signedIn=false", rec.Code, rec.Body)
	}
	e.user("alex@site.test", true)
	c := e.signIn("alex@site.test", goodPw)
	decode(t, e.do("GET", "/auth/state", nil, withCookie(c)), &got)
	if got["hasUsers"] != true || got["signedIn"] != true {
		t.Errorf("state with session = %v", got)
	}
	decode(t, e.do("GET", "/auth/state", nil), &got)
	if got["hasUsers"] != true || got["signedIn"] != false {
		t.Errorf("state without session = %v", got)
	}
}

func TestResetFlow(t *testing.T) {
	e := newEnv(t, "admin.example")
	u := e.user("alex@site.test", false)
	tok, err := e.auth.NewResetToken(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A weak password is refused at /password and leaves the link usable.
	rec := e.do("POST", "/auth/reset", map[string]string{"token": tok, "password": "short"})
	p := wantProblem(t, rec, 400, "weak_password")
	wantLocation(t, p, "/password")

	rec = e.do("POST", "/auth/reset", map[string]string{"token": tok, "password": "a brand new passphrase"})
	if rec.Code != 204 {
		t.Fatalf("reset = %d %s", rec.Code, rec.Body)
	}
	c := sessionCookie(t, rec)
	if rec := e.do("GET", "/me", nil, withCookie(c)); rec.Code != 200 {
		t.Errorf("GET /me after reset = %d", rec.Code)
	}
	wantProblem(t, e.do("POST", "/auth/reset", map[string]string{"token": tok, "password": "yet another passphrase"}), 400, "token_invalid")
	wantProblem(t, e.do("POST", "/auth/reset", map[string]string{"token": "nonsense", "password": "yet another passphrase"}), 400, "token_invalid")
	e.signIn("alex@site.test", "a brand new passphrase")
}

func TestInviteFlow(t *testing.T) {
	e := newEnv(t, "admin.example")
	owner := e.user("owner@site.test", true)
	s := e.site("site.localhost")
	editor := e.roleID("editor")
	tok, err := e.auth.NewInviteToken(context.Background(), auth.Invite{Email: "New@Site.test", SiteID: s.ID, RoleID: editor, CreatedBy: owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	rec := e.do("GET", "/auth/invite?token="+tok, nil)
	var info struct{ Email, SiteName, RoleName string }
	decode(t, rec, &info)
	if rec.Code != 200 || info.Email != "new@site.test" || info.SiteName != s.Name || info.RoleName != "Editor" {
		t.Fatalf("invite info = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, e.do("GET", "/auth/invite?token=nonsense", nil), 400, "token_invalid")

	p := wantProblem(t, e.do("POST", "/auth/invite", map[string]string{"token": tok, "name": "Newcomer", "password": "short"}), 400, "weak_password")
	wantLocation(t, p, "/password")

	rec = e.do("POST", "/auth/invite", map[string]string{"token": tok, "name": "Newcomer", "password": goodPw})
	if rec.Code != 204 {
		t.Fatalf("accept = %d %s", rec.Code, rec.Body)
	}
	c := sessionCookie(t, rec)
	var me struct {
		Email, Name string
		IsOwner     bool
		Sites       []struct {
			ID                   int64
			Name, Host, RoleName string
		}
	}
	decode(t, e.do("GET", "/me", nil, withCookie(c)), &me)
	if me.Email != "new@site.test" || me.Name != "Newcomer" || me.IsOwner || len(me.Sites) != 1 ||
		me.Sites[0].ID != s.ID || me.Sites[0].RoleName != "Editor" {
		t.Errorf("me = %+v", me)
	}
	u, _ := e.auth.UserByEmail(context.Background(), "new@site.test")
	if ok, _ := auth.NewRoleAuthorizer(e.auth, func() []string { return []string{"pages.edit"} }).Can(context.Background(), u, s.ID, "pages.edit"); !ok {
		t.Error("the new user is not an editor on the site")
	}
	wantProblem(t, e.do("POST", "/auth/invite", map[string]string{"token": tok, "name": "Again", "password": goodPw}), 400, "token_invalid")
}

func TestInviteEmailTakenAndRoleGone(t *testing.T) {
	e := newEnv(t, "admin.example")
	owner := e.user("owner@site.test", true)
	e.user("taken@site.test", false)
	s := e.site("site.localhost")
	editor := e.roleID("editor")
	ctx := context.Background()

	tok, _ := e.auth.NewInviteToken(ctx, auth.Invite{Email: "taken@site.test", SiteID: s.ID, RoleID: editor, CreatedBy: owner.ID})
	wantProblem(t, e.do("POST", "/auth/invite", map[string]string{"token": tok, "name": "X", "password": goodPw}), 409, "email_taken")
	if _, err := e.auth.PeekInvite(ctx, tok); err != nil {
		t.Errorf("link consumed by the refused accept: %v", err)
	}

	tmp, err := e.auth.CreateRole(ctx, "Temporary", []string{"pages.edit"})
	if err != nil {
		t.Fatal(err)
	}
	tok, _ = e.auth.NewInviteToken(ctx, auth.Invite{Email: "late@site.test", SiteID: s.ID, RoleID: tmp.ID, CreatedBy: owner.ID})
	if err := e.auth.DeleteRole(ctx, tmp.ID); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, e.do("POST", "/auth/invite", map[string]string{"token": tok, "name": "X", "password": goodPw}), 409, "role_gone")
	if _, err := e.auth.PeekInvite(ctx, tok); err != nil {
		t.Errorf("link consumed although the role is gone: %v", err)
	}
	if _, err := e.auth.UserByEmail(ctx, "late@site.test"); err == nil {
		t.Error("an account was created although the role is gone")
	}
}

func TestMePasswordRevokesOthers(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	a := e.signIn("alex@site.test", goodPw)
	b := e.signIn("alex@site.test", goodPw)

	p := wantProblem(t, e.do("PUT", "/me/password", map[string]string{"current": "not the password", "password": "a brand new passphrase"}, withCookie(a)), 400, "wrong_password")
	wantLocation(t, p, "/current")
	p = wantProblem(t, e.do("PUT", "/me/password", map[string]string{"current": goodPw, "password": "short"}, withCookie(a)), 400, "weak_password")
	wantLocation(t, p, "/password")

	rec := e.do("PUT", "/me/password", map[string]string{"current": goodPw, "password": "a brand new passphrase"}, withCookie(a))
	if rec.Code != 204 {
		t.Fatalf("change = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("GET", "/me", nil, withCookie(a)); rec.Code != 200 {
		t.Errorf("the changing session = %d, want 200", rec.Code)
	}
	if rec := e.do("GET", "/me", nil, withCookie(b)); rec.Code != 401 {
		t.Errorf("the other session = %d, want 401", rec.Code)
	}
	e.signIn("alex@site.test", "a brand new passphrase")
}

func TestMeRevokeOthers(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	a := e.signIn("alex@site.test", goodPw)
	b := e.signIn("alex@site.test", goodPw)
	e.signIn("alex@site.test", goodPw)
	rec := e.do("POST", "/me/sessions/revoke-others", nil, withCookie(a))
	var got struct{ Revoked int }
	decode(t, rec, &got)
	if rec.Code != 200 || got.Revoked != 2 {
		t.Fatalf("revoke-others = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("GET", "/me", nil, withCookie(a)); rec.Code != 200 {
		t.Errorf("own session = %d", rec.Code)
	}
	if rec := e.do("GET", "/me", nil, withCookie(b)); rec.Code != 401 {
		t.Errorf("other session = %d", rec.Code)
	}
}

func TestMeSitesOwnerAndMember(t *testing.T) {
	e := newEnv(t, "admin.example")
	s1, s2 := e.site("one.localhost"), e.site("two.localhost")
	owner := e.user("owner@site.test", true)
	ed := e.user("ed@site.test", false)
	e.user("nobody@site.test", false)
	e.grant(ed, s2, "editor")
	_ = owner

	type me struct {
		ID      int64
		Email   string
		IsOwner bool
		Sites   []struct {
			ID                   int64
			Name, Host, RoleName string
		}
	}
	var got me
	decode(t, e.do("GET", "/me", nil, withCookie(e.signIn("owner@site.test", goodPw))), &got)
	if !got.IsOwner || len(got.Sites) != 2 || got.Sites[0].ID != s1.ID || got.Sites[1].ID != s2.ID ||
		got.Sites[0].RoleName != "Owner" || got.Sites[1].RoleName != "Owner" || got.Sites[0].Host != "one.localhost" {
		t.Errorf("owner me = %+v", got)
	}
	got = me{}
	decode(t, e.do("GET", "/me", nil, withCookie(e.signIn("ed@site.test", goodPw))), &got)
	if got.IsOwner || len(got.Sites) != 1 || got.Sites[0].ID != s2.ID || got.Sites[0].RoleName != "Editor" || got.Sites[0].Host != "two.localhost" {
		t.Errorf("editor me = %+v", got)
	}
	got = me{}
	rec := e.do("GET", "/me", nil, withCookie(e.signIn("nobody@site.test", goodPw)))
	decode(t, rec, &got)
	if got.Sites == nil || len(got.Sites) != 0 || !strings.Contains(rec.Body.String(), `"sites":[]`) {
		t.Errorf("member without roles: %s", rec.Body)
	}
}

func TestPutMeName(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	c := e.signIn("alex@site.test", goodPw)
	rec := e.do("PUT", "/me", map[string]string{"name": "  Alex K  "}, withCookie(c))
	var got struct{ Name string }
	decode(t, rec, &got)
	if rec.Code != 200 || got.Name != "Alex K" {
		t.Errorf("PUT /me = %d %s", rec.Code, rec.Body)
	}
	rec = e.do("PUT", "/me", map[string]string{"name": strings.Repeat("x", 201)}, withCookie(c))
	p := wantProblem(t, rec, 400, "validation")
	wantLocation(t, p, "/name")
}

func TestSpecIsValid(t *testing.T) {
	raw, err := Spec(Deps{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OpenAPI string                    `json:"openapi"`
		Paths   map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.1.0" {
		t.Errorf("openapi = %q", doc.OpenAPI)
	}
	for _, p := range []string{"/auth/sign-in", "/auth/state", "/me", "/me/password", "/me/sessions/revoke-others", "/auth/invite", "/auth/reset", "/auth/sign-out"} {
		if _, ok := doc.Paths[p]; !ok {
			t.Errorf("spec lacks %s", p)
		}
	}
	if !strings.Contains(string(raw), `"/api/v1"`) {
		t.Errorf("spec lacks the /api/v1 server")
	}
}

func TestOpenAPIEndpointNeedsSession(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	if rec := e.do("GET", "/openapi.json", nil); rec.Code != 401 {
		t.Errorf("anonymous openapi.json = %d, want 401", rec.Code)
	}
	rec := e.do("GET", "/openapi.json", nil, withCookie(e.signIn("alex@site.test", goodPw)))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"3.1.0"`) {
		t.Errorf("openapi.json = %d %.100s", rec.Code, rec.Body)
	}
	if rec := e.do("GET", "/docs", nil); rec.Code != 404 {
		t.Errorf("/docs = %d, want 404", rec.Code)
	}
}

type siteIn struct {
	Site int64 `path:"site"`
}
type siteOut struct {
	Body struct {
		Site int64 `json:"site"`
	}
}

func TestSitePermAccess(t *testing.T) {
	e := newEnv(t, "admin.example")
	s1, s2 := e.site("one.localhost"), e.site("two.localhost")
	owner := e.user("owner@site.test", true)
	_ = owner
	ed := e.user("ed@site.test", false)
	au := e.user("author@site.test", false)
	e.grant(ed, s1, "editor")
	e.grant(au, s1, "author")

	Register(e.api, Access{SitePerm: "pages.edit"}, huma.Operation{OperationID: "t-site", Method: "GET", Path: "/t/{site}/ping"},
		func(ctx context.Context, in *siteIn) (*siteOut, error) {
			s, ok := SiteFrom(ctx)
			if !ok || s.ID != in.Site {
				t.Errorf("SiteFrom = %+v, %v", s, ok)
			}
			if _, ok := UserFrom(ctx); !ok {
				t.Error("UserFrom empty")
			}
			out := &siteOut{}
			out.Body.Site = s.ID
			return out, nil
		})
	Register(e.api, Access{AnySitePerm: "pages.edit"}, huma.Operation{OperationID: "t-any", Method: "GET", Path: "/t/any"},
		func(ctx context.Context, in *struct{}) (*siteOut, error) { return &siteOut{}, nil })
	Register(e.api, Access{Owner: true}, huma.Operation{OperationID: "t-owner", Method: "POST", Path: "/t/owner"},
		func(ctx context.Context, in *struct{}) (*siteOut, error) { return &siteOut{}, nil })

	cOwner := e.signIn("owner@site.test", goodPw)
	cEd := e.signIn("ed@site.test", goodPw)
	cAu := e.signIn("author@site.test", goodPw)
	_ = s2

	for _, c := range []struct {
		name   string
		method string
		path   string
		cookie *http.Cookie
		want   int
	}{
		{"anonymous", "GET", "/t/1/ping", nil, 401},
		{"owner", "GET", "/t/1/ping", cOwner, 200},
		{"owner other site", "GET", "/t/2/ping", cOwner, 200},
		{"editor on own site", "GET", "/t/1/ping", cEd, 200},
		{"editor on other site", "GET", "/t/2/ping", cEd, 403},
		{"author lacks the permission", "GET", "/t/1/ping", cAu, 403},
		{"unknown site", "GET", "/t/99/ping", cEd, 404},
		{"unknown site for owner", "GET", "/t/99/ping", cOwner, 404},
		{"non-numeric site", "GET", "/t/abc/ping", cEd, 404},
		{"any: owner", "GET", "/t/any", cOwner, 200},
		{"any: editor on one site", "GET", "/t/any", cEd, 200},
		{"any: author", "GET", "/t/any", cAu, 403},
		{"owner-only: owner", "POST", "/t/owner", cOwner, 200},
		{"owner-only: editor", "POST", "/t/owner", cEd, 403},
	} {
		if rec := e.do(c.method, c.path, nil, withCookie(c.cookie)); rec.Code != c.want {
			t.Errorf("%s: %s %s = %d, want %d (%s)", c.name, c.method, c.path, rec.Code, c.want, rec.Body)
		}
	}
	_ = s1
}

func TestUnregisteredMetadataIsGuarded(t *testing.T) {
	// An operation put on the API with plain huma.Register, bypassing adminapi.Register, is still guarded.
	e := newEnv(t, "admin.example")
	huma.Register(e.api, huma.Operation{OperationID: "raw", Method: "POST", Path: "/t/raw"},
		func(ctx context.Context, in *struct{}) (*struct{}, error) { return &struct{}{}, nil })
	wantProblem(t, e.do("POST", "/t/raw", nil, noOpenholm), 403, "csrf")
	wantProblem(t, e.do("POST", "/t/raw", nil), 401, "unauthenticated")
}

func TestSignInParallelBurstIsThrottled(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	const n = 20
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- e.do("POST", "/auth/sign-in", map[string]string{"email": "alex@site.test", "password": "wrong horse battery"}).Code
		}()
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[401] != 5 || got[429] != n-5 {
		t.Errorf("status counts = %v, want 5x401 and %dx429", got, n-5)
	}
}

func TestMePasswordGuessesThrottled(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	c := e.signIn("alex@site.test", goodPw)
	body := map[string]string{"current": "not the password", "password": "a brand new passphrase"}
	for i := 1; i <= 5; i++ {
		p := wantProblem(t, e.do("PUT", "/me/password", body, withCookie(c)), 400, "wrong_password")
		wantLocation(t, p, "/current")
	}
	rec := e.do("PUT", "/me/password", body, withCookie(c))
	wantProblem(t, rec, 429, "throttled")
	if ra := rec.Header().Get("Retry-After"); ra != "15" {
		t.Errorf("Retry-After = %q, want 15", ra)
	}
	// The right current password waits too.
	wantProblem(t, e.do("PUT", "/me/password", map[string]string{"current": goodPw, "password": "a brand new passphrase"}, withCookie(c)), 429, "throttled")
}

func TestDomainErrorsKeep422(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	type in struct {
		Body struct {
			A string `json:"a" maxLength:"3"`
		}
	}
	Register(e.api, Access{}, huma.Operation{OperationID: "t-422", Method: "POST", Path: "/t/domain"},
		func(ctx context.Context, in *in) (*struct{}, error) {
			return nil, problem(422, "x", "m", fieldErr("/a", "taken"))
		})
	c := e.signIn("alex@site.test", goodPw)
	p := wantProblem(t, e.do("POST", "/t/domain", map[string]string{"a": "ok"}, withCookie(c)), 422, "x")
	wantLocation(t, p, "/a")
	// A request-schema violation is still 400 "validation".
	p = wantProblem(t, e.do("POST", "/t/domain", map[string]string{"a": "too long"}, withCookie(c)), 400, "validation")
	wantLocation(t, p, "/a")
}

func TestSignInWithLiveCookieRevokesOld(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", true)
	old := e.signIn("alex@site.test", goodPw)

	// A live cookie, idle past the refresh threshold: the guard would extend it, sign-in must not.
	e.backdate(61 * time.Minute)
	rec := e.do("POST", "/auth/sign-in", map[string]string{"email": "alex@site.test", "password": goodPw}, withCookie(old))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("sign-in = %d %s", rec.Code, rec.Body)
	}
	if raws := rec.Header().Values("Set-Cookie"); len(raws) != 1 {
		t.Fatalf("Set-Cookie = %q, want exactly one", raws)
	}
	fresh := sessionCookie(t, rec)
	if fresh.Value == old.Value {
		t.Fatal("sign-in kept the old token")
	}
	if rec := e.do("GET", "/me", nil, withCookie(old)); rec.Code != 401 {
		t.Errorf("old cookie after sign-in = %d, want 401", rec.Code)
	}
	if rec := e.do("GET", "/me", nil, withCookie(fresh)); rec.Code != 200 {
		t.Errorf("new cookie = %d, want 200", rec.Code)
	}

	// A fresh (not idle) old cookie is revoked too.
	rec = e.do("POST", "/auth/sign-in", map[string]string{"email": "alex@site.test", "password": goodPw}, withCookie(fresh))
	if raws := rec.Header().Values("Set-Cookie"); len(raws) != 1 {
		t.Fatalf("Set-Cookie = %q, want exactly one", raws)
	}
	if rec := e.do("GET", "/me", nil, withCookie(fresh)); rec.Code != 401 {
		t.Errorf("second old cookie = %d, want 401", rec.Code)
	}
}

func TestResetAndInviteSingleSetCookie(t *testing.T) {
	e := newEnv(t, "admin.example")
	owner := e.user("owner@site.test", true)
	u := e.user("alex@site.test", false)
	old := e.signIn("owner@site.test", goodPw)
	e.backdate(61 * time.Minute)

	tok, err := e.auth.NewResetToken(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	rec := e.do("POST", "/auth/reset", map[string]string{"token": tok, "password": "a brand new passphrase"}, withCookie(old))
	if rec.Code != 204 {
		t.Fatalf("reset = %d %s", rec.Code, rec.Body)
	}
	if raws := rec.Header().Values("Set-Cookie"); len(raws) != 1 {
		t.Fatalf("reset Set-Cookie = %q, want exactly one", raws)
	}
	if rec := e.do("GET", "/me", nil, withCookie(old)); rec.Code != 401 {
		t.Errorf("old cookie after reset = %d, want 401", rec.Code)
	}

	old = e.signIn("owner@site.test", goodPw)
	e.backdate(61 * time.Minute)
	s := e.site("site.localhost")
	itok, err := e.auth.NewInviteToken(context.Background(), auth.Invite{Email: "new@site.test", SiteID: s.ID, RoleID: e.roleID("editor"), CreatedBy: owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	rec = e.do("POST", "/auth/invite", map[string]string{"token": itok, "name": "Newcomer", "password": goodPw}, withCookie(old))
	if rec.Code != 204 {
		t.Fatalf("accept = %d %s", rec.Code, rec.Body)
	}
	if raws := rec.Header().Values("Set-Cookie"); len(raws) != 1 {
		t.Fatalf("invite Set-Cookie = %q, want exactly one", raws)
	}
	if rec := e.do("GET", "/me", nil, withCookie(old)); rec.Code != 401 {
		t.Errorf("old cookie after invite = %d, want 401", rec.Code)
	}
}

func TestOpenAPIExtendsWithCookie(t *testing.T) {
	e := newEnv(t, "admin.example")
	e.user("alex@site.test", false)
	c := e.signIn("alex@site.test", goodPw)
	e.backdate(61 * time.Minute)

	rec := e.do("GET", "/openapi.json", nil, withCookie(c))
	if rec.Code != 200 {
		t.Fatalf("openapi.json = %d", rec.Code)
	}
	raws := rec.Header().Values("Set-Cookie")
	if len(raws) != 1 || !strings.Contains(raws[0], "openholm_session="+c.Value) || !strings.Contains(raws[0], "Max-Age=2592000") {
		t.Fatalf("Set-Cookie = %q, want one extended session cookie", raws)
	}
	// The row was extended with the cookie, so the next call in the hour sends nothing.
	if rec := e.do("GET", "/me", nil, withCookie(c)); len(rec.Header().Values("Set-Cookie")) != 0 {
		t.Errorf("row not extended: next call Set-Cookie = %q", rec.Header().Values("Set-Cookie"))
	}

	// A fresh session gets no cookie.
	if rec := e.do("GET", "/openapi.json", nil, withCookie(c)); len(rec.Header().Values("Set-Cookie")) != 0 {
		t.Errorf("fresh session Set-Cookie = %q, want none", rec.Header().Values("Set-Cookie"))
	}
}

func TestCanReportsSitePermission(t *testing.T) {
	c := newCollEnv(t)
	type canOut struct {
		Body struct {
			Can bool `json:"can"`
		}
	}
	Register(c.api, Access{SiteMember: true, Token: TokenAllowed}, huma.Operation{
		OperationID: "test-can", Method: http.MethodGet, Path: "/sites/{site}/test-can",
	}, func(ctx context.Context, in *struct {
		Site int64  `path:"site"`
		Perm string `query:"perm"`
	}) (*canOut, error) {
		ok, err := Can(ctx, in.Perm)
		if err != nil {
			return nil, err
		}
		out := &canOut{}
		out.Body.Can = ok
		return out, nil
	})
	can := func(who, site string, perm string) (bool, int) {
		rec := c.do("GET", "/sites/"+site+"/test-can?perm="+perm, nil, withCookie(c.cookies[who]))
		var o struct{ Can bool }
		if rec.Code == 200 {
			decode(t, rec, &o)
		}
		return o.Can, rec.Code
	}
	s1 := strconv.FormatInt(c.s1.ID, 10)
	for _, tc := range []struct {
		who, perm string
		want      bool
	}{
		{"editor", "pages.edit", true},
		{"editor", "pages.publish", true},
		{"editor", "users.manage", false},
		{"editor", "", false},
		{"author", "pages.edit", false},
		{"author", "pages.edit.own", true},
		{"clerk", "pages.edit", false},
		{"clerk", "users.manage", true},
		{"owner", "pages.delete", true},
	} {
		if got, code := can(tc.who, s1, tc.perm); code != 200 || got != tc.want {
			t.Errorf("%s Can(%q) = %v (status %d), want %v", tc.who, tc.perm, got, code, tc.want)
		}
	}
	// No user: an operation outside the guard's reach has none, so false and no error.
	if ok, err := Can(context.Background(), "pages.edit"); ok || err != nil {
		t.Errorf("Can without a user = %v, %v", ok, err)
	}
}

// TestCanNarrowsByToken: with an access token Can answers by the user's rights, cut to what the token's class may.
func TestCanNarrowsByToken(t *testing.T) {
	c := newCollEnv(t)
	type canOut struct {
		Body struct {
			Can bool `json:"can"`
		}
	}
	Register(c.api, Access{SiteMember: true, Token: TokenAllowed}, huma.Operation{
		OperationID: "test-can-token", Method: http.MethodGet, Path: "/sites/{site}/test-can-token",
	}, func(ctx context.Context, in *struct {
		Site int64  `path:"site"`
		Perm string `query:"perm"`
	}) (*canOut, error) {
		ok, err := Can(ctx, in.Perm)
		out := &canOut{}
		out.Body.Can = ok
		return out, err
	})
	n := 0
	mk := func(who string, in auth.NewAccessToken) reqOpt {
		n++
		in.UserID, in.Name = c.users[who].ID, fmt.Sprintf("t%d", n)
		_, secret, err := c.auth.CreateAccessToken(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		return withHeader("Authorization", "Bearer "+secret)
	}
	// can asks on site 1; a refused call (a token that does not reach the site) counts as false.
	can := func(bearer reqOpt, perm string) bool {
		rec := c.do("GET", fmt.Sprintf("/sites/%d/test-can-token?perm=%s", c.s1.ID, perm), nil, bearer)
		if rec.Code != 200 {
			return false
		}
		var o struct{ Can bool }
		decode(t, rec, &o)
		return o.Can
	}

	plain := mk("editor", auth.NewAccessToken{AllSites: true})
	publisher := mk("editor", auth.NewAccessToken{AllSites: true, MayPublish: true})
	settingsTok := mk("owner", auth.NewAccessToken{AllSites: true, MaySettings: true})
	plainOwner := mk("owner", auth.NewAccessToken{AllSites: true})
	otherSite := mk("editor", auth.NewAccessToken{Sites: []int64{c.s2.ID}, MayPublish: true})
	clerk := mk("clerk", auth.NewAccessToken{AllSites: true, MayPublish: true, MaySettings: true})

	for _, tc := range []struct {
		name   string
		bearer reqOpt
		perm   string
		want   bool
	}{
		{"draft permission", plain, "pages.edit", true},
		{"publish without MayPublish", plain, "pages.publish", false},
		{"publish with MayPublish", publisher, "pages.publish", true},
		{"a perm the user lacks, even with MayPublish", publisher, "users.manage", false},
		{"token of another site", otherSite, "pages.edit", false},
		{"settings perm without MaySettings", plainOwner, "menus.edit", false},
		{"settings perm with MaySettings", settingsTok, "menus.edit", true},
		{"people, whatever the grants", clerk, "users.manage", false},
		// Delete and trash stay in the browser: a token never holds a ".delete" permission.
		{"delete, whatever the grants", clerk, "pages.delete", false},
		{"delete with MayPublish", publisher, "pages.delete", false},
		{"delete of a plain token", plain, "pages.delete", false},
	} {
		if got := can(tc.bearer, tc.perm); got != tc.want {
			t.Errorf("%s: Can(%q) = %v, want %v", tc.name, tc.perm, got, tc.want)
		}
	}
	// The same user in a browser session keeps the right the token lost.
	rec := c.do("GET", fmt.Sprintf("/sites/%d/test-can-token?perm=users.manage", c.s1.ID), nil, withCookie(c.cookies["clerk"]))
	var o struct{ Can bool }
	decode(t, rec, &o)
	if !o.Can {
		t.Error("clerk in a session: Can(users.manage) = false, want true")
	}
}
