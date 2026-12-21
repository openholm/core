package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/adminapi"
	"openholm.com/core/auth"
	"openholm.com/core/module"
)

// draftColl keeps entries in memory: drafts on create, live on publish.
type draftColl struct {
	stubColl
	mu      sync.Mutex
	n       int
	entries map[string]module.Entry
	revs    map[string][]module.Revision // history of an entry, newest first
}

// record puts a version of e by the actor of ctx on top of its history.
func (c *draftColl) record(ctx context.Context, e module.Entry) {
	a := module.ActorFrom(ctx)
	r := module.Revision{ID: int64(len(c.revs[e.ID]) + 1), Kind: "version", N: len(c.revs[e.ID]) + 1, Slug: e.Slug}
	if a.UserID != 0 {
		r.CreatedBy = &a.UserID
	}
	if a.TokenID != 0 {
		r.CreatedByToken = &a.TokenID
	}
	c.revs[e.ID] = append([]module.Revision{r}, c.revs[e.ID]...)
}

func (c *draftColl) History(_ context.Context, siteID int64, id string) ([]module.Revision, error) {
	if _, err := c.Get(context.Background(), siteID, id); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.revs[id], nil
}

func (c *draftColl) Get(_ context.Context, siteID int64, id string) (module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok || e.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	return e, nil
}

func (c *draftColl) List(_ context.Context, siteID int64, _ string) ([]module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []module.Entry{}
	for i := 1; i <= c.n; i++ {
		if e, ok := c.entries[fmt.Sprintf("e%d", i)]; ok && e.SiteID == siteID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (c *draftColl) Create(ctx context.Context, in module.SaveInput) (module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	by := in.By
	e := module.Entry{ID: fmt.Sprintf("e%d", c.n), SiteID: in.SiteID, Locale: in.Locale, Slug: in.Slug, Status: "draft",
		Fields: in.Fields, Blocks: in.Blocks, CreatedBy: &by, UpdatedBy: &by, Version: "1"}
	if tok := module.ActorFrom(ctx).TokenID; tok != 0 {
		e.UpdatedByToken = &tok
	}
	e.DocID = e.ID
	c.entries[e.ID] = e
	return e, nil
}

func (c *draftColl) Publish(ctx context.Context, siteID int64, id, _, _ string, _ int64) (module.Entry, error) {
	e, err := c.Get(ctx, siteID, id)
	if err != nil {
		return e, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e.Status, e.PublishedVersion = "published", 1
	e.Live = &module.LiveCopy{Slug: e.Slug, Fields: e.Fields, Blocks: e.Blocks}
	c.entries[id] = e
	c.record(ctx, e)
	return e, nil
}

type actorOut struct{ Body module.Actor }

// tokenParts are a pages collection the editor may create, edit, publish and delete in, and a module operation
// open to tokens that answers the actor of the call.
func tokenParts() []module.Module {
	coll := &draftColl{entries: map[string]module.Entry{}, revs: map[string][]module.Revision{}}
	return []module.Module{regMod{name: "pages", fn: func(r module.Registrar) {
		for _, p := range []string{"create", "edit", "publish", "delete"} {
			r.Permission(module.Permission{ID: "pages." + p, Label: p, Group: "Pages", Defaults: []string{"editor"}})
		}
		r.Collection(module.CollectionDef{Type: "pages.page", Label: "Pages", Section: "content", Impl: coll,
			Perms: module.CollectionPerms{Create: "pages.create", Edit: "pages.edit", Publish: "pages.publish", Delete: "pages.delete"}})
		r.API(func(api huma.API) {
			adminapi.Register(api, adminapi.Access{SiteMember: true, Token: adminapi.TokenAllowed}, huma.Operation{
				OperationID: "pages-actor", Method: http.MethodGet, Path: "/sites/{site}/pages-actor",
			}, func(ctx context.Context, _ *redirectsIn) (*actorOut, error) {
				return &actorOut{Body: module.ActorFrom(ctx)}, nil
			})
		})
	}}}
}

// userOf is the account of who in an adminEnv.
func (e *adminEnv) userOf(who string) auth.User {
	e.t.Helper()
	u, err := e.a.auth.UserByEmail(context.Background(), who+"@example.test")
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// pat makes an access token of who and returns its secret.
func (e *adminEnv) pat(who string, in auth.NewAccessToken) string {
	e.t.Helper()
	ctx := context.Background()
	in.UserID = e.userOf(who).ID
	if in.Name == "" {
		list, err := e.a.auth.ListAccessTokens(ctx, in.UserID)
		if err != nil {
			e.t.Fatal(err)
		}
		in.Name = fmt.Sprintf("agent %d", len(list)+1)
	}
	_, secret, err := e.a.auth.CreateAccessToken(ctx, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return secret
}

// apiCall is how a test request is sent: an Authorization header, a session cookie, the X-Openholm header and the
// client address (X-Forwarded-For).
type apiCall struct {
	authz, cookie, ip string
	openholm          bool
}

func (e *adminEnv) send(c apiCall, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var raw string
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		raw = string(b)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(raw))
	req.Host = "admin.localhost"
	req.Header.Set("Content-Type", "application/json")
	if c.authz != "" {
		req.Header.Set("Authorization", c.authz)
	}
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "openholm_session", Value: e.tokens[c.cookie]})
	}
	if c.openholm {
		req.Header.Set("X-Openholm", "1")
	}
	if c.ip != "" {
		req.Header.Set("X-Forwarded-For", c.ip)
	}
	rec := httptest.NewRecorder()
	e.a.Handler().ServeHTTP(rec, req)
	return rec
}

// bearer calls the admin API with the token secret only: no cookie, no X-Openholm header.
func (e *adminEnv) bearer(secret, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.send(apiCall{authz: "Bearer " + secret}, method, path, body)
}

func entriesPath(siteID int64) string {
	return fmt.Sprintf("/sites/%d/collections/pages.page/entries", siteID)
}

var draftBody = map[string]any{"slug": "about", "fields": map[string]any{}}

// createDraft creates a draft with secret and returns it.
func createDraft(t *testing.T, e *adminEnv, secret string) adminapi.EntryOut {
	t.Helper()
	rec := e.bearer(secret, "POST", entriesPath(e.s.ID), draftBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create draft = %d %s", rec.Code, rec.Body)
	}
	var out adminapi.EntryOut
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBearerFollowsUserRights(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	ctx := context.Background()
	secret := e.pat("editor", auth.NewAccessToken{AllSites: true})
	createDraft(t, e, secret)

	// Rights are the user's, live: the role gone, the token can no longer write.
	u := e.userOf("editor")
	if err := e.a.auth.SetSiteRole(ctx, u.ID, e.s.ID, nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, e.bearer(secret, "POST", entriesPath(e.s.ID), draftBody), 403, "forbidden")

	// A disabled user takes the token down.
	if err := e.a.auth.SetDisabled(ctx, u.ID, true); err != nil {
		t.Fatal(err)
	}
	wantCode(t, e.bearer(secret, "GET", "/me", nil), 401, "invalid_token")
}

func TestBearerAndCookie(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	secret := e.pat("editor", auth.NewAccessToken{AllSites: true})

	// A bad bearer never falls back to a live cookie.
	wantCode(t, e.send(apiCall{authz: "Bearer openholm_pat_WRONG", cookie: "owner", openholm: true}, "GET", "/me", nil), 401, "invalid_token")
	wantCode(t, e.send(apiCall{authz: "Basic b3duZXI6cHc=", cookie: "owner", openholm: true}, "GET", "/me", nil), 401, "invalid_token")
	wantCode(t, e.send(apiCall{authz: "Bearer ", cookie: "owner", openholm: true}, "GET", "/me", nil), 401, "invalid_token")

	// A good bearer wins over the cookie of someone else.
	rec := e.send(apiCall{authz: "Bearer " + secret, cookie: "owner", openholm: true}, "GET", "/me", nil)
	var me adminapi.Me
	json.Unmarshal(rec.Body.Bytes(), &me)
	if rec.Code != 200 || me.Email != "editor@example.test" {
		t.Fatalf("GET /me = %d %s, want the editor", rec.Code, rec.Body)
	}

	// A bearer write needs no X-Openholm header; a cookie one still does.
	createDraft(t, e, secret)
	wantCode(t, e.send(apiCall{cookie: "editor"}, "POST", entriesPath(e.s.ID), draftBody), 403, "csrf")
	if rec := e.send(apiCall{cookie: "editor", openholm: true}, "POST", entriesPath(e.s.ID), draftBody); rec.Code != 201 {
		t.Fatalf("cookie create = %d %s", rec.Code, rec.Body)
	}
}

func TestBearerSiteLimit(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	ctx := context.Background()
	b := createSite(t, e.a, "b.localhost", "t")
	// The editor holds a role on both sites; the token reaches only the first.
	roles, err := e.a.auth.UserSiteRoles(ctx, e.userOf("editor").ID)
	if err != nil {
		t.Fatal(err)
	}
	role := roles[e.s.ID]
	if err := e.a.auth.SetSiteRole(ctx, e.userOf("editor").ID, b.ID, &role); err != nil {
		t.Fatal(err)
	}

	for _, who := range []string{"editor", "owner"} {
		secret := e.pat(who, auth.NewAccessToken{Sites: []int64{e.s.ID}})
		rec := e.bearer(secret, "GET", "/sites", nil)
		var sites []adminapi.SiteOut
		json.Unmarshal(rec.Body.Bytes(), &sites)
		if rec.Code != 200 || len(sites) != 1 || sites[0].ID != e.s.ID {
			t.Errorf("%s: GET /sites = %d %s, want only site %d", who, rec.Code, rec.Body, e.s.ID)
		}
		rec = e.bearer(secret, "GET", "/me", nil)
		var me adminapi.Me
		json.Unmarshal(rec.Body.Bytes(), &me)
		if rec.Code != 200 || len(me.Sites) != 1 || me.Sites[0].ID != e.s.ID {
			t.Errorf("%s: GET /me = %d %s, want only site %d", who, rec.Code, rec.Body, e.s.ID)
		}
		if rec := e.bearer(secret, "GET", fmt.Sprintf("/sites/%d/manifest", e.s.ID), nil); rec.Code != 200 {
			t.Errorf("%s: manifest of site A = %d %s", who, rec.Code, rec.Body)
		}
		wantCode(t, e.bearer(secret, "GET", fmt.Sprintf("/sites/%d/manifest", b.ID), nil), 403, "forbidden")
		wantCode(t, e.bearer(secret, "GET", entriesPath(b.ID), nil), 403, "forbidden")
		wantCode(t, e.bearer(secret, "GET", fmt.Sprintf("/sites/%d/locales", b.ID), nil), 403, "forbidden")
	}
	// Without the token the owner still reaches both.
	if rec := e.do("owner", "GET", fmt.Sprintf("/sites/%d/manifest", b.ID), nil); rec.Code != 200 {
		t.Errorf("owner cookie: manifest of site B = %d %s", rec.Code, rec.Body)
	}
}

func TestBearerForbiddenOps(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	secret := e.pat("owner", auth.NewAccessToken{AllSites: true, MayPublish: true})
	for _, c := range []struct{ method, path string }{
		{"DELETE", entriesPath(e.s.ID) + "/e1"},
		{"PUT", fmt.Sprintf("/sites/%d/menus/main", e.s.ID)},
		{"POST", "/roles"},
		{"POST", "/auth/sign-out"},
	} {
		rec := e.bearer(secret, c.method, c.path, map[string]any{})
		var p apiProblem
		json.Unmarshal(rec.Body.Bytes(), &p)
		if rec.Code != 403 || p.Code != "token_forbidden" {
			t.Errorf("%s %s = %d %s, want 403 token_forbidden", c.method, c.path, rec.Code, rec.Body)
		}
	}
}

func TestBearerPublishGrant(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	drafts := e.pat("editor", auth.NewAccessToken{AllSites: true})
	publish := e.pat("editor", auth.NewAccessToken{AllSites: true, MayPublish: true})
	entry := createDraft(t, e, drafts)
	path := entriesPath(e.s.ID) + "/" + entry.ID + "/publish"
	body := map[string]any{"version": entry.Version}

	wantCode(t, e.bearer(drafts, "POST", path, body), 403, "token_forbidden")
	if rec := e.bearer(publish, "POST", path, body); rec.Code != 200 {
		t.Fatalf("publish with grant = %d %s", rec.Code, rec.Body)
	}
}

func TestBearerThrottle(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	secret := e.pat("editor", auth.NewAccessToken{AllSites: true})
	for range 5 {
		wantCode(t, e.bearer("openholm_pat_WRONG", "GET", "/me", nil), 401, "invalid_token")
	}
	// The address is slowed down: even the right secret answers as a wrong one.
	wantCode(t, e.bearer(secret, "GET", "/me", nil), 401, "invalid_token")
	if rec := e.send(apiCall{authz: "Bearer " + secret, ip: "198.51.100.7"}, "GET", "/me", nil); rec.Code != 200 {
		t.Errorf("another address = %d %s", rec.Code, rec.Body)
	}
	// Signing in from the same address is not slowed by token failures.
	rec := e.send(apiCall{openholm: true}, "POST", "/auth/sign-in",
		map[string]string{"email": "editor@example.test", "password": "correct horse battery staple"})
	if rec.Code != http.StatusNoContent {
		t.Errorf("sign-in = %d %s", rec.Code, rec.Body)
	}
}

func TestBearerTouch(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	secret := e.pat("editor", auth.NewAccessToken{AllSites: true})
	if rec := e.bearer(secret, "GET", "/me", nil); rec.Code != 200 {
		t.Fatalf("GET /me = %d %s", rec.Code, rec.Body)
	}
	list, err := e.a.auth.ListAccessTokens(context.Background(), e.userOf("editor").ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].LastUsedAt == nil || list[0].LastUsedIP != "192.0.2.1" {
		t.Fatalf("token after use = %+v", list)
	}
}

func TestBearerActor(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	in := auth.NewAccessToken{UserID: e.userOf("editor").ID, Name: "actor", AllSites: true}
	tok, secret, err := e.a.auth.CreateAccessToken(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/sites/%d/pages-actor", e.s.ID)
	actor := func(rec *httptest.ResponseRecorder) module.Actor {
		t.Helper()
		if rec.Code != 200 {
			t.Fatalf("actor = %d %s", rec.Code, rec.Body)
		}
		var a module.Actor
		json.Unmarshal(rec.Body.Bytes(), &a)
		return a
	}
	if got, want := actor(e.bearer(secret, "GET", path, nil)), (module.Actor{UserID: in.UserID, TokenID: tok.ID}); got != want {
		t.Errorf("bearer actor = %+v, want %+v", got, want)
	}
	if got, want := actor(e.do("editor", "GET", path, nil)), (module.Actor{UserID: in.UserID}); got != want {
		t.Errorf("cookie actor = %+v, want %+v", got, want)
	}
}

func TestBearerMediaUpdateLimited(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	secret := e.pat("editor", auth.NewAccessToken{AllSites: true})
	it := addMedia(t, e.a, e.s.ID, "cat.png", "image", "image/png", smallPNG(t, 10))
	path := fmt.Sprintf("/sites/%d/media/%s", e.s.ID, it.PID)
	load := func() adminapi.MediaItem {
		t.Helper()
		rec := e.bearer(secret, "GET", path, nil)
		var m adminapi.MediaItem
		if err := json.Unmarshal(rec.Body.Bytes(), &m); rec.Code != 200 || err != nil {
			t.Fatalf("GET media = %d %s", rec.Code, rec.Body)
		}
		return m
	}
	before := load()

	// Anything past alt texts and the focal point is refused and changes nothing.
	for _, body := range []map[string]any{
		{"updatedAt": before.UpdatedAt, "name": "dog.png"},
		{"updatedAt": before.UpdatedAt, "hidden": true},
		{"updatedAt": before.UpdatedAt, "tags": []string{}},
		{"updatedAt": before.UpdatedAt, "folder": 0},
		{"updatedAt": before.UpdatedAt, "text": map[string]any{"en": map[string]string{"alt": "A cat", "caption": "Mine"}}},
	} {
		wantCode(t, e.bearer(secret, "PATCH", path, body), 403, "token_forbidden")
	}
	if m := load(); m.Name != before.Name || m.UpdatedAt != before.UpdatedAt || m.Text["en"].Alt != "" {
		t.Fatalf("after refused changes: name %q, updatedAt %s, alt %q", m.Name, m.UpdatedAt, m.Text["en"].Alt)
	}

	rec := e.bearer(secret, "PATCH", path, map[string]any{"updatedAt": before.UpdatedAt,
		"text": map[string]any{"en": map[string]string{"alt": "A cat"}}, "focal": map[string]float64{"x": 0.3, "y": 0.4}})
	if rec.Code != 200 {
		t.Fatalf("alt and focal = %d %s", rec.Code, rec.Body)
	}
	if m := load(); m.Name != before.Name || m.Text["en"].Alt != "A cat" {
		t.Errorf("after alt change: name %q, alt %q", m.Name, m.Text["en"].Alt)
	}
}

func TestHistoryViaToken(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	ctx := context.Background()
	in := auth.NewAccessToken{UserID: e.userOf("editor").ID, Name: "ci bot", AllSites: true, MayPublish: true}
	tok, secret, err := e.a.auth.CreateAccessToken(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	entry := createDraft(t, e, secret)
	base := entriesPath(e.s.ID) + "/" + entry.ID
	if rec := e.bearer(secret, "POST", base+"/publish", map[string]any{"version": entry.Version}); rec.Code != 200 {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("editor", "POST", base+"/publish", map[string]any{"version": entry.Version}); rec.Code != 200 {
		t.Fatalf("publish by cookie = %d %s", rec.Code, rec.Body)
	}
	history := func() []adminapi.RevisionOut {
		t.Helper()
		rec := e.bearer(secret, "GET", base+"/history", nil)
		var out []adminapi.RevisionOut
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != 200 || err != nil {
			t.Fatalf("history = %d %s", rec.Code, rec.Body)
		}
		return out
	}
	check := func(when string) {
		t.Helper()
		got := history()
		if len(got) != 2 {
			t.Fatalf("%s: history = %+v, want 2 items", when, got)
		}
		// Newest first: the cookie publish, then the token's.
		if got[0].CreatedByToken != nil || got[0].CreatedByTokenName != "" {
			t.Errorf("%s: cookie write = token %v %q, want none", when, got[0].CreatedByToken, got[0].CreatedByTokenName)
		}
		if got[1].CreatedByToken == nil || *got[1].CreatedByToken != tok.ID || got[1].CreatedByTokenName != "ci bot" {
			t.Errorf("%s: token write = token %v %q, want %d \"ci bot\"", when, got[1].CreatedByToken, got[1].CreatedByTokenName, tok.ID)
		}
	}
	check("active")
	if err := e.a.auth.RevokeAccessToken(ctx, tok.ID, in.UserID); err != nil {
		t.Fatal(err)
	}
	// The revoked secret no longer works: read the history as the user.
	history = func() []adminapi.RevisionOut {
		t.Helper()
		rec := e.do("editor", "GET", base+"/history", nil)
		var out []adminapi.RevisionOut
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != 200 || err != nil {
			t.Fatalf("history = %d %s", rec.Code, rec.Body)
		}
		return out
	}
	check("revoked")
}

func TestEntryViaToken(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	in := auth.NewAccessToken{UserID: e.userOf("editor").ID, Name: "ci bot", AllSites: true}
	tok, secret, err := e.a.auth.CreateAccessToken(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	created := createDraft(t, e, secret)
	if created.UpdatedByToken == nil || *created.UpdatedByToken != tok.ID || created.UpdatedByTokenName != "ci bot" {
		t.Errorf("create answer: token %v %q, want %d \"ci bot\"", created.UpdatedByToken, created.UpdatedByTokenName, tok.ID)
	}
	got := decodeJSON[adminapi.EntryOut](t, e.do("editor", "GET", entriesPath(e.s.ID)+"/"+created.ID, nil), 200)
	if got.UpdatedByToken == nil || *got.UpdatedByToken != tok.ID || got.UpdatedByTokenName != "ci bot" {
		t.Errorf("GET: token %v %q, want %d \"ci bot\"", got.UpdatedByToken, got.UpdatedByTokenName, tok.ID)
	}
	// A cookie write carries no token; a list names the token of each row.
	if rec := e.send(apiCall{cookie: "editor", openholm: true}, "POST", entriesPath(e.s.ID),
		map[string]any{"slug": "contact", "fields": map[string]any{}}); rec.Code != 201 {
		t.Fatalf("cookie create = %d %s", rec.Code, rec.Body)
	}
	rows := decodeJSON[[]adminapi.EntryOut](t, e.do("editor", "GET", entriesPath(e.s.ID), nil), 200)
	if len(rows) != 2 {
		t.Fatalf("list = %+v, want 2 rows", rows)
	}
	if rows[0].UpdatedByTokenName != "ci bot" || rows[1].UpdatedByToken != nil || rows[1].UpdatedByTokenName != "" {
		t.Errorf("list tokens = %v %q / %v %q", rows[0].UpdatedByToken, rows[0].UpdatedByTokenName,
			rows[1].UpdatedByToken, rows[1].UpdatedByTokenName)
	}
}

func tokenBody(name string, sites ...int64) map[string]any {
	return map[string]any{"name": name, "allSites": false, "sites": append([]int64{}, sites...), "mayPublish": false, "expiresAt": nil}
}

func decodeJSON[T any](t *testing.T, rec *httptest.ResponseRecorder, want int) T {
	t.Helper()
	var out T
	if rec.Code != want {
		t.Fatalf("answer = %d %s, want %d", rec.Code, rec.Body, want)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTokensAPI(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)

	created := decodeJSON[adminapi.TokenCreated](t, e.do("editor", "POST", "/tokens", tokenBody("ci", e.s.ID)), 201)
	if !strings.HasPrefix(created.Secret, "openholm_pat_") || created.Token.Name != "ci" || created.Token.User.Name != "editor" ||
		created.Token.AllSites || len(created.Token.Sites) != 1 || created.Token.Sites[0].ID != e.s.ID || created.Token.Sites[0].Name != e.s.Name {
		t.Fatalf("created = %+v", created)
	}
	if rec := e.bearer(created.Secret, "GET", "/me", nil); rec.Code != 200 {
		t.Fatalf("new token on /me = %d %s", rec.Code, rec.Body)
	}

	// The list shows the prefix and never the secret.
	rec := e.do("editor", "GET", "/tokens", nil)
	if strings.Contains(rec.Body.String(), created.Secret) || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("list leaks the secret: %s", rec.Body)
	}
	list := decodeJSON[[]adminapi.TokenOut](t, rec, 200)
	if len(list) != 1 || list[0].ID != created.Token.ID || list[0].Prefix != created.Secret[:17] || list[0].LastUsedAt == nil {
		t.Fatalf("editor list = %+v", list)
	}

	// An owner's token, then who sees what.
	owners := decodeJSON[adminapi.TokenCreated](t, e.do("owner", "POST", "/tokens",
		map[string]any{"name": "all", "allSites": true, "sites": []int64{}, "mayPublish": true, "expiresAt": "2099-01-01T00:00:00Z"}), 201)
	if !owners.Token.AllSites || !owners.Token.MayPublish || owners.Token.ExpiresAt == nil || *owners.Token.ExpiresAt != "2099-01-01T00:00:00Z" {
		t.Fatalf("owner token = %+v", owners.Token)
	}
	if got := decodeJSON[[]adminapi.TokenOut](t, e.do("owner", "GET", "/tokens", nil), 200); len(got) != 1 || got[0].ID != owners.Token.ID {
		t.Errorf("owner own list = %+v", got)
	}
	wantCode(t, e.do("editor", "GET", "/tokens?all=true", nil), 403, "forbidden")
	all := decodeJSON[[]adminapi.TokenOut](t, e.do("owner", "GET", "/tokens?all=true", nil), 200)
	if len(all) != 2 || all[0].User.Name != "owner" || all[1].User.Name != "editor" {
		t.Errorf("owner all list = %+v", all)
	}

	// Revoking: not someone else's as an editor, any as an owner.
	path := fmt.Sprintf("/tokens/%d", owners.Token.ID)
	wantCode(t, e.do("editor", "DELETE", path, nil), 404, "not_found")
	wantCode(t, e.do("editor", "DELETE", "/tokens/9999", nil), 404, "not_found")
	if rec := e.do("owner", "DELETE", fmt.Sprintf("/tokens/%d", created.Token.ID), nil); rec.Code != 204 {
		t.Fatalf("owner revokes editor's token = %d %s", rec.Code, rec.Body)
	}
	wantCode(t, e.bearer(created.Secret, "GET", "/me", nil), 401, "invalid_token")
	if rec := e.do("owner", "DELETE", path, nil); rec.Code != 204 {
		t.Fatalf("owner revokes own token = %d %s", rec.Code, rec.Body)
	}
	revoked := decodeJSON[[]adminapi.TokenOut](t, e.do("owner", "GET", "/tokens", nil), 200)
	if len(revoked) != 1 || revoked[0].RevokedAt == nil {
		t.Errorf("revoked token in the list = %+v", revoked)
	}
}

// TestTokensSettingsGrant: mayChangeSettings is saved and listed; omitted, it is false.
func TestTokensSettingsGrant(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	with := decodeJSON[adminapi.TokenCreated](t, e.do("owner", "POST", "/tokens",
		map[string]any{"name": "with", "allSites": true, "sites": []int64{}, "mayPublish": false, "mayChangeSettings": true, "expiresAt": nil}), 201)
	without := decodeJSON[adminapi.TokenCreated](t, e.do("owner", "POST", "/tokens",
		map[string]any{"name": "without", "allSites": true, "sites": []int64{}, "mayPublish": false, "expiresAt": nil}), 201)
	if !with.Token.MaySettings || without.Token.MaySettings {
		t.Fatalf("created: with = %v, without = %v", with.Token.MaySettings, without.Token.MaySettings)
	}
	rec := e.do("owner", "GET", "/tokens", nil)
	if !strings.Contains(rec.Body.String(), `"mayChangeSettings":true`) || !strings.Contains(rec.Body.String(), `"mayChangeSettings":false`) {
		t.Errorf("list lacks the flag in both values: %s", rec.Body)
	}
	got := map[string]bool{}
	for _, tk := range decodeJSON[[]adminapi.TokenOut](t, rec, 200) {
		got[tk.Name] = tk.MaySettings
	}
	if len(got) != 2 || !got["with"] || got["without"] {
		t.Errorf("listed grants = %v", got)
	}
}

func TestTokensCreateValidation(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	other := createSite(t, e.a, "b.localhost", "t") // the editor has no role here
	post := func(who string, body map[string]any) *httptest.ResponseRecorder {
		return e.do(who, "POST", "/tokens", body)
	}
	with := func(k string, v any) map[string]any {
		b := tokenBody("x", e.s.ID)
		b[k] = v
		return b
	}

	problemAt(t, post("editor", tokenBody("x", e.s.ID, other.ID)), 422, "/sites/1", "reach")
	problemAt(t, post("editor", tokenBody("x", 9999)), 422, "/sites/0", "reach")
	problemAt(t, post("editor", tokenBody("x")), 422, "/sites", "at least one")
	problemAt(t, post("editor", with("expiresAt", "2000-01-01T00:00:00Z")), 422, "/expiresAt", "future")
	problemAt(t, post("editor", with("expiresAt", "tomorrow")), 422, "/expiresAt", "not a date")
	problemAt(t, post("editor", tokenBody("  ", e.s.ID)), 422, "/name", "80")
	problemAt(t, post("editor", tokenBody(strings.Repeat("n", 81), e.s.ID)), 422, "/name", "80")
	// An owner reaches every site.
	if rec := post("owner", tokenBody("x", e.s.ID, other.ID)); rec.Code != 201 {
		t.Fatalf("owner on two sites = %d %s", rec.Code, rec.Body)
	}

	if rec := post("editor", tokenBody("dup", e.s.ID)); rec.Code != 201 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	rec := post("editor", tokenBody("dup", e.s.ID))
	wantCode(t, rec, 409, "name_taken")
	problemAt(t, rec, 409, "/name", "taken")
	// The name is the user's own: another user may use it.
	if rec := post("owner", tokenBody("dup", e.s.ID)); rec.Code != 201 {
		t.Fatalf("same name for another user = %d %s", rec.Code, rec.Body)
	}
}

func TestTokensNotByToken(t *testing.T) {
	e := newAdminEnv(t, tokenParts()...)
	secret := e.pat("owner", auth.NewAccessToken{AllSites: true, MayPublish: true})
	for _, c := range []struct{ method, path string }{
		{"GET", "/tokens"}, {"POST", "/tokens"}, {"DELETE", "/tokens/1"},
	} {
		wantCode(t, e.bearer(secret, c.method, c.path, map[string]any{}), 403, "token_forbidden")
	}
}
