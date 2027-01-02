package adminapi

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/menus"
	"openholm.com/core/module"
)

// tokenClasses is the token class of every core operation. A new operation must be added here:
// that is the decision whether an API token may call it.
var tokenClasses = map[string]TokenUse{
	// Read
	"sites-list":       TokenAllowed,
	"site-audit":       TokenAllowed,
	"manifest-get":     TokenAllowed,
	"locales-list":     TokenAllowed,
	"entries-list":     TokenAllowed,
	"entries-get":      TokenAllowed,
	"entries-history":  TokenAllowed,
	"entries-revision": TokenAllowed,
	"entries-previews": TokenAllowed,
	"media-list":       TokenAllowed,
	"media-get":        TokenAllowed,
	"media-presets":    TokenAllowed,
	"media-uses":       TokenAllowed,
	"themes-list":      TokenAllowed,
	"theme-get":        TokenAllowed,
	"me-get":           TokenAllowed,
	// Write drafts
	"entries-create":     TokenAllowed,
	"entries-update":     TokenAllowed,
	"entries-translate":  TokenAllowed,
	"entries-duplicate":  TokenAllowed,
	"entries-up-to-date": TokenAllowed,
	"entries-preview":    TokenAllowed,
	// Media
	"media-upload":   TokenAllowed,
	"media-from-url": TokenAllowed,
	"media-update":   TokenAllowed,
	// Publish
	"entries-publish":       TokenPublish,
	"entries-unpublish":     TokenPublish,
	"entries-discard":       TokenPublish,
	"entries-restore":       TokenPublish,
	"entries-restore-block": TokenPublish,
	"entries-schedule":      TokenPublish,
	"entries-unschedule":    TokenPublish,
	"entries-bulk":          TokenPublish,
	// Never
	"auth-state":               TokenNever,
	"auth-sign-in":             TokenNever,
	"auth-forgot":              TokenNever,
	"auth-sign-out":            TokenNever,
	"auth-reset":               TokenNever,
	"auth-invite-info":         TokenNever,
	"auth-invite-accept":       TokenNever,
	"me-put":                   TokenNever,
	"me-password":              TokenNever,
	"me-revoke-others":         TokenNever,
	"people-list":              TokenNever,
	"people-add":               TokenNever,
	"people-set-role":          TokenNever,
	"people-remove":            TokenNever,
	"users-list":               TokenNever,
	"users-disable":            TokenNever,
	"users-reset-link":         TokenNever,
	"roles-list":               TokenNever,
	"permissions-list":         TokenNever,
	"roles-create":             TokenNever,
	"roles-update":             TokenNever,
	"roles-delete":             TokenNever,
	"entries-delete":           TokenNever,
	"trash-list":               TokenNever,
	"trash-restore":            TokenNever,
	"trash-purge":              TokenNever,
	"trash-empty":              TokenNever,
	"schedules-list":           TokenNever,
	"counts-get":               TokenNever, // the admin's bell; tokens read the manifest
	"views-list":               TokenNever, // personal saved views of the admin lists
	"views-create":             TokenNever,
	"views-update":             TokenNever,
	"views-delete":             TokenNever,
	"entries-preview-revoke":   TokenNever,
	"entries-ready-to-publish": TokenNever,
	"entries-menu-get":         TokenNever,
	"entries-menu-put":         TokenNever,
	"settings-list":            TokenSettings,
	"settings-put":             TokenSettings,
	"menus-get":                TokenSettings,
	"menus-put":                TokenSettings,
	"sites-create":             TokenNever,
	"locales-add":              TokenSettings,
	"locales-put":              TokenSettings,
	"sites-url-mode":           TokenSettings,
	"hosts-list":               TokenSettings,
	"hosts-add":                TokenSettings,
	"hosts-remove":             TokenNever,
	"hosts-primary":            TokenSettings,
	"live-events":              TokenNever, // the open admin tabs
	"media-raw":                TokenNever,
	"media-thumb":              TokenNever,
	"media-poster":             TokenNever,
	"media-use-alt":            TokenNever,
	"media-bulk":               TokenNever,
	"media-stats":              TokenNever,
	"media-download":           TokenNever,
	"media-delete":             TokenNever,
	"media-restore":            TokenNever,
	"media-trash":              TokenNever,
	"media-replace":            TokenNever,
	"media-folder-create":      TokenNever,
	"media-folders":            TokenNever,
	"media-tags":               TokenNever,
	"media-folder-rename":      TokenNever,
	"media-tag-rename":         TokenNever,
	"media-folder-delete":      TokenNever,
	"media-tag-delete":         TokenNever,
	"modules-list":             TokenSettings,
	"modules-put":              TokenSettings,
	"theme-impact":             TokenSettings,
	"theme-put":                TokenSettings,
	"theme-test-save":          TokenNever,
	"theme-test-start":         TokenNever,
	"theme-test-stop":          TokenNever,
	"theme-test-delete":        TokenNever,
	"strings-list":             TokenSettings,
	"strings-put":              TokenSettings,
	"jobs-list":                TokenNever,
	"job-runs":                 TokenNever,
	"job-run":                  TokenNever,
	"job-retry":                TokenNever,
	"release-get":              TokenNever,
	"tokens-list":              TokenNever,
	"tokens-create":            TokenNever,
	"tokens-revoke":            TokenNever,
}

// TestTokenAllowlist checks every registered operation has the token class decided for it, so a new operation
// cannot become reachable with a token by default.
func TestTokenAllowlist(t *testing.T) {
	_, api := New(Deps{})
	seen := map[string]bool{}
	for path, item := range api.OpenAPI().Paths {
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put, item.Patch, item.Delete} {
			if op == nil {
				continue
			}
			id := op.OperationID
			seen[id] = true
			want, ok := tokenClasses[id]
			if !ok {
				t.Errorf("decide the token class of %s (%s)", id, path)
				continue
			}
			acc, ok := op.Metadata[accessKey].(Access)
			if !ok {
				t.Errorf("%s: no Access", id)
				continue
			}
			if acc.Token != want {
				t.Errorf("%s: token class %d, want %d", id, acc.Token, want)
			}
		}
	}
	var gone []string
	for id := range tokenClasses {
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	slices.Sort(gone)
	if len(gone) > 0 {
		t.Errorf("listed but not registered: %v", gone)
	}
}

// TestTokenSettingsClass: an operation of class TokenSettings needs the grant of a token; a session is unaffected.
func TestTokenSettingsClass(t *testing.T) {
	e := newEnv(t, "admin.example")
	Register(e.api, Access{Token: TokenSettings},
		huma.Operation{OperationID: "t-settings", Method: "POST", Path: "/t/settings-class"},
		func(ctx context.Context, in *struct{}) (*struct{}, error) { return &struct{}{}, nil })

	u := e.user("o@x.test", true)
	mk := func(name string, settings bool) string {
		_, secret, err := e.auth.CreateAccessToken(context.Background(),
			auth.NewAccessToken{UserID: u.ID, Name: name, AllSites: true, MaySettings: settings})
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	call := func(opts ...reqOpt) *httptest.ResponseRecorder {
		return e.do("POST", "/t/settings-class", nil, opts...)
	}
	bearer := func(secret string) reqOpt { return withHeader("Authorization", "Bearer "+secret) }

	rec := call(bearer(mk("plain", false)))
	wantProblem(t, rec, 403, "token_forbidden")
	if !strings.Contains(rec.Body.String(), "this token may not change settings") {
		t.Errorf("message: %s", rec.Body)
	}
	if rec := call(bearer(mk("grant", true))); rec.Code != 204 {
		t.Errorf("token with the grant = %d %s", rec.Code, rec.Body)
	}
	if rec := call(withCookie(e.signIn("o@x.test", goodPw))); rec.Code != 204 {
		t.Errorf("session cookie = %d %s", rec.Code, rec.Body)
	}
}

// bearerOf is the Authorization option of a new token of u, with or without the settings grant.
func (e *env) bearerOf(u auth.User, settings bool) reqOpt {
	e.t.Helper()
	_, secret, err := e.auth.CreateAccessToken(context.Background(),
		auth.NewAccessToken{UserID: u.ID, Name: fmt.Sprintf("t%v", settings), AllSites: true, MaySettings: settings})
	if err != nil {
		e.t.Fatal(err)
	}
	return withHeader("Authorization", "Bearer "+secret)
}

type apiCall struct{ op, method, path, body string }

func (c apiCall) payload() any {
	if c.body == "" {
		return nil
	}
	return c.body
}

// settingsCalls is one call of each operation that is TokenSettings, for site id.
func settingsCalls(id int64) []apiCall {
	s := fmt.Sprintf("/sites/%d", id)
	return []apiCall{
		{"settings-list", "GET", s + "/settings", ""},
		{"settings-put", "PUT", s + "/settings/contact", `{"profiles":[]}`},
		{"menus-get", "GET", s + "/menus/header", ""},
		{"menus-put", "PUT", s + "/menus/header", `{"items":[]}`},
		{"theme-impact", "GET", s + "/theme/impact?to=none", ""},
		{"theme-put", "PUT", s + "/theme", `{"theme":"none"}`},
		{"modules-list", "GET", s + "/modules", ""},
		{"modules-put", "PUT", s + "/modules/seo", `{"enabled":true}`},
		{"hosts-list", "GET", s + "/hosts", ""},
		{"hosts-add", "POST", s + "/hosts", `{"host":"alias.example"}`},
		{"hosts-primary", "PUT", s + "/hosts/primary", `{"host":"one.localhost"}`},
		{"locales-add", "POST", s + "/locales", `{"code":"uk"}`},
		{"locales-put", "PUT", s + "/locales/en", `{"hidden":false}`},
		{"sites-url-mode", "PUT", s + "/url-mode", `{"urlMode":"unprefixed"}`},
		{"strings-list", "GET", s + "/strings", ""},
		{"strings-put", "PUT", s + "/strings", `{"strings":[{"locale":"en","key":"a.b","text":""}]}`},
	}
}

// newGrantEnv is a settings env that also knows the permissions of the theme, modules and menus operations.
func newGrantEnv(t *testing.T) *settingsEnv {
	t.Helper()
	return newSettingsEnvWith(t,
		module.Permission{ID: PermThemes, Label: "Switch the theme", Group: "Site"},
		module.Permission{ID: PermModules, Label: "Switch modules", Group: "Site"},
		module.Permission{ID: menus.PermEdit, Label: "Edit menus", Group: "Site"})
}

// TestSettingsOpsNeedGrant: a token without the grant is refused on every settings-area operation; with it the
// owner's token passes the guard.
func TestSettingsOpsNeedGrant(t *testing.T) {
	s := newGrantEnv(t)
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	plain, grant := s.bearerOf(owner, false), s.bearerOf(owner, true)
	calls := settingsCalls(s.s1.ID)
	if len(calls) != 16 {
		t.Fatalf("%d calls, want 16", len(calls))
	}
	for _, c := range calls {
		t.Run(c.op, func(t *testing.T) {
			rec := s.do(c.method, c.path, c.payload(), plain)
			wantProblem(t, rec, 403, "token_forbidden")
			if !strings.Contains(rec.Body.String(), "this token may not change settings") {
				t.Errorf("message: %s", rec.Body)
			}
			if rec := s.do(c.method, c.path, c.payload(), grant); rec.Code == 403 || rec.Code == 401 {
				t.Errorf("with the grant = %d %s", rec.Code, rec.Body)
			}
		})
	}
}

// TestSettingsOpsStillNeverForTokens: the grant opens nothing else.
func TestSettingsOpsStillNeverForTokens(t *testing.T) {
	s := newGrantEnv(t)
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	grant := s.bearerOf(owner, true)
	id := fmt.Sprint(s.s1.ID)
	for _, c := range []apiCall{
		{"hosts-remove", "DELETE", "/sites/" + id + "/hosts/one.localhost", ""},
		{"people-list", "GET", "/sites/" + id + "/people", ""},
		{"people-add", "POST", "/sites/" + id + "/people", `{}`},
		{"users-list", "GET", "/users", ""},
		{"roles-list", "GET", "/roles", ""},
		{"sites-create", "POST", "/sites", `{}`},
		{"jobs-list", "GET", "/jobs", ""},
		{"job-run", "POST", "/jobs/1/run", ""},
	} {
		t.Run(c.op, func(t *testing.T) {
			wantProblem(t, s.do(c.method, c.path, c.payload(), grant), 403, "token_forbidden")
		})
	}
}

// TestGrantDoesNotLiftUserRights: the grant never gives a user more than their role.
func TestGrantDoesNotLiftUserRights(t *testing.T) {
	s := newSettingsEnv(t)
	editor, _ := s.auth.UserByEmail(context.Background(), "editor@site.test")
	grant := s.bearerOf(editor, true)
	wantProblem(t, s.do("POST", fmt.Sprintf("/sites/%d/locales", s.s1.ID), `{"code":"uk"}`, grant), 403, "forbidden")
	got, err := s.sites.ByID(context.Background(), s.s1.ID)
	if err != nil || got.HasLocale("uk") {
		t.Errorf("language written: %+v, %v", got.Locales, err)
	}
}

// TestUnchangedTokenReads: the reads that were open to every token stay open without the grant.
func TestUnchangedTokenReads(t *testing.T) {
	s := newGrantEnv(t)
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	plain := s.bearerOf(owner, false)
	for _, path := range []string{fmt.Sprintf("/sites/%d/theme", s.s1.ID), "/themes", fmt.Sprintf("/sites/%d/locales", s.s1.ID)} {
		if rec := s.do("GET", path, nil, plain); rec.Code != 200 {
			t.Errorf("GET %s = %d %s", path, rec.Code, rec.Body)
		}
	}
}

// logBuf routes slog to a buffer for the test.
func logBuf(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// TestSettingsOpsLogTokenWrite: a successful write of a TokenSettings operation through a token logs one line naming
// the operation, site, user and token; reads, failures and session calls log none. Register's wrapper does it, so a
// module's operation gets it too.
func TestSettingsOpsLogTokenWrite(t *testing.T) {
	s := newSettingsEnv(t)
	Register(s.api, Access{SiteMember: true, Token: TokenSettings},
		huma.Operation{OperationID: "t-mod-put", Method: "PUT", Path: "/sites/{site}/t-mod"},
		func(ctx context.Context, in *siteParam) (*struct{}, error) { return &struct{}{}, nil })
	Register(s.api, Access{SiteMember: true, Token: TokenSettings},
		huma.Operation{OperationID: "t-mod-fail", Method: "PUT", Path: "/sites/{site}/t-mod-fail"},
		func(ctx context.Context, in *siteParam) (*struct{}, error) { return nil, problem(422, "invalid", "no") })
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	tok, secret, err := s.auth.CreateAccessToken(context.Background(),
		auth.NewAccessToken{UserID: owner.ID, Name: "log", AllSites: true, MaySettings: true})
	if err != nil {
		t.Fatal(err)
	}
	bearer := withHeader("Authorization", "Bearer "+secret)
	count := func(buf *bytes.Buffer) int { return strings.Count(buf.String(), "adminapi: settings write via token") }

	base := fmt.Sprintf("/sites/%d", s.s1.ID)
	buf := logBuf(t)
	if rec := s.do("PUT", base+"/settings/contact", `{"profiles":[]}`, bearer); rec.Code != 200 {
		t.Fatalf("settings-put = %d %s", rec.Code, rec.Body)
	}
	if rec := s.do("PUT", base+"/t-mod", nil, bearer); rec.Code != 204 {
		t.Fatalf("module op = %d %s", rec.Code, rec.Body)
	}
	for _, want := range []string{
		"op=settings-put", "op=t-mod-put", fmt.Sprintf("site=%d", s.s1.ID), fmt.Sprintf("user=%d", owner.ID), fmt.Sprintf("token=%d", tok.ID),
	} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("log lacks %q: %s", want, buf)
		}
	}
	if n := count(buf); n != 2 {
		t.Errorf("%d lines, want 2: %s", n, buf)
	}

	buf.Reset()
	s.do("GET", base+"/settings", nil, bearer)                                             // read
	s.do("PUT", base+"/t-mod-fail", nil, bearer)                                           // handler error
	s.do("PUT", base+"/settings/contact", `{"profiles":"x"}`, bearer)                      // refused value
	s.do("PUT", base+"/t-mod", nil, withCookie(s.owner))                                   // session
	s.do("PUT", base+"/settings/contact", `{"email":"me@site.test"}`, withCookie(s.owner)) // session
	if n := count(buf); n != 0 {
		t.Errorf("%d lines, want none: %s", n, buf)
	}
}

// A token call whose throttle cannot be read (the database failed) answers 503, not 401 invalid_token: the token may
// be fine, the client should try again rather than drop it.
func TestTokenThrottleReadErrorIs503(t *testing.T) {
	s := newGrantEnv(t)
	logBuf(t)
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	plain := s.bearerOf(owner, false)
	if _, err := s.db.ExecContext(context.Background(), `DROP TABLE core_throttle`); err != nil {
		t.Fatal(err)
	}
	rec := s.do("GET", "/themes", nil, plain)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unavailable") {
		t.Errorf("GET /themes with the throttle table gone = %d %s, want 503 unavailable", rec.Code, rec.Body)
	}
}
