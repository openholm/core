package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"openholm.com/core/adminapi"
	"openholm.com/core/auth"
	"openholm.com/core/config"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// mcpColl keeps entries in memory with versions, translations and a history of every write.
type mcpColl struct {
	stubColl
	mu      sync.Mutex
	prefix  string
	n       int
	entries map[string]module.Entry
	revs    map[string][]module.Revision
}

func newMCPColl(prefix string) *mcpColl {
	return &mcpColl{prefix: prefix, entries: map[string]module.Entry{}, revs: map[string][]module.Revision{}}
}

// write stores e as a new version by the actor of ctx and records it in the history.
func (c *mcpColl) write(ctx context.Context, e module.Entry) module.Entry {
	a := module.ActorFrom(ctx)
	e.Version = strconv.Itoa(len(c.revs[e.ID]) + 1)
	e.UpdatedBy = &a.UserID
	r := module.Revision{ID: int64(len(c.revs[e.ID]) + 1), Kind: "checkpoint", Slug: e.Slug, CreatedBy: &a.UserID}
	if a.TokenID != 0 {
		r.CreatedByToken = &a.TokenID
	}
	c.revs[e.ID] = append([]module.Revision{r}, c.revs[e.ID]...)
	c.entries[e.ID] = e
	return e
}

func (c *mcpColl) List(_ context.Context, siteID int64, locale string) ([]module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []module.Entry
	for _, e := range c.entries {
		if e.SiteID == siteID && e.Locale == locale {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b module.Entry) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (c *mcpColl) Get(_ context.Context, siteID int64, id string) (module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok || e.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	return e, nil
}

func (c *mcpColl) Create(ctx context.Context, in module.SaveInput) (module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	e := module.Entry{ID: fmt.Sprintf("%s%d", c.prefix, c.n), SiteID: in.SiteID, Locale: in.Locale, Slug: in.Slug,
		Status: "draft", Fields: in.Fields, Blocks: in.Blocks, CreatedBy: &in.By}
	e.DocID = e.ID
	return c.write(ctx, e), nil
}

func (c *mcpColl) Update(ctx context.Context, id string, in module.SaveInput) (module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok || e.SiteID != in.SiteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	if in.Version != e.Version {
		return module.Entry{}, module.ConflictError{UpdatedBy: e.UpdatedBy, UpdatedAt: time.Now()}
	}
	e.Slug, e.Fields, e.Blocks = in.Slug, in.Fields, in.Blocks
	return c.write(ctx, e), nil
}

func (c *mcpColl) Translate(ctx context.Context, siteID int64, id, locale, mode string, by int64) (module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	src, ok := c.entries[id]
	if !ok || src.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	c.n++
	e := module.Entry{ID: fmt.Sprintf("%s%d", c.prefix, c.n), DocID: src.DocID, SiteID: siteID, Locale: locale, Slug: src.Slug,
		Status: "draft", CreatedBy: &by, SourceLocale: src.Locale}
	if mode == "copy" {
		e.Fields, e.Blocks = src.Fields, src.Blocks
	}
	return c.write(ctx, e), nil
}

func (c *mcpColl) Publish(ctx context.Context, siteID int64, id, version, _ string, _ int64) (module.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok || e.SiteID != siteID {
		return module.Entry{}, module.ErrEntryNotFound
	}
	if version != e.Version {
		return module.Entry{}, module.ErrConflict
	}
	e.Status, e.PublishedVersion = "published", 1
	e.Live = &module.LiveCopy{Slug: e.Slug, Fields: e.Fields, Blocks: e.Blocks}
	return c.write(ctx, e), nil
}

func (c *mcpColl) History(_ context.Context, siteID int64, id string) ([]module.Revision, error) {
	if _, err := c.Get(context.Background(), siteID, id); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.revs[id], nil
}

// mcpParts are pages and posts with a title field, a preview, and the permissions the editor holds.
func mcpParts() []module.Module {
	return []module.Module{regMod{name: "pages", fn: func(r module.Registrar) {
		for _, p := range []string{"create", "edit", "publish", "delete"} {
			r.Permission(module.Permission{ID: "pages." + p, Label: p, Group: "Pages", Defaults: []string{"editor"}})
		}
		perms := module.CollectionPerms{Create: "pages.create", Edit: "pages.edit", Publish: "pages.publish", Delete: "pages.delete"}
		fields := json.RawMessage(`{"type": "object", "properties": {"title": {"type": "string"}}}`)
		preview := func(w http.ResponseWriter, _ *http.Request, _ module.Entry) {}
		blocks := func(string) map[string]module.BlockSchema {
			return map[string]module.BlockSchema{"text": {Label: "Text", Schema: json.RawMessage(`{"type": "object"}`)}}
		}
		r.Collection(module.CollectionDef{Type: "pages.page", Label: "Pages", Section: "content", Impl: newMCPColl("p"),
			TitleField: "title", Fields: fields, Blocks: blocks, Perms: perms, Preview: preview})
		r.Collection(module.CollectionDef{Type: "pages.post", Label: "Posts", Section: "content", Impl: newMCPColl("b"),
			TitleField: "title", Fields: fields, Perms: perms, Preview: preview})
	}}}
}

// hostTransport sends every request to the admin host with the bearer secret (none when empty).
type hostTransport struct{ host, secret string }

func (h hostTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = h.host
	if h.secret != "" {
		r.Header.Set("Authorization", "Bearer "+h.secret)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// mcpSession connects the SDK's client to the app's /mcp with secret.
func mcpSession(t *testing.T, e *adminEnv, secret string) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(e.a.Handler())
	t.Cleanup(srv.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: hostTransport{"admin.localhost", secret}},
		DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	return names
}

// callTool calls name with args and returns its text and whether it is a tool error.
func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: content = %+v", name, res.Content)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

// callOK calls name and decodes its result into T, failing on a tool error.
func callOK[T any](t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	text, isErr := callTool(t, cs, name, args)
	if isErr {
		t.Fatalf("%s: tool error %s", name, text)
	}
	var out T
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: %v in %s", name, err, text)
	}
	return out
}

// mcpPost sends a tools/list to /mcp on host with the Authorization header authz (none when empty).
func mcpPost(e *adminEnv, host, authz string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if authz != "" {
		req.Header.Set("Authorization", authz)
	}
	// A session cookie does not stand in for a token.
	req.AddCookie(&http.Cookie{Name: "openholm_session", Value: e.tokens["owner"]})
	rec := httptest.NewRecorder()
	e.a.Handler().ServeHTTP(rec, req)
	return rec
}

func TestMCPBodyLimit(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	secret := e.pat("editor", auth.NewAccessToken{AllSites: true})
	pad := strings.Repeat("a", 4<<20)
	req := httptest.NewRequest("POST", "/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"pad":"`+pad+`"}}`))
	req.Host = "admin.localhost"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	e.a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("body over 4 MiB = %d %s, want 413", rec.Code, rec.Body)
	}
	// A normal call still works.
	if rec := mcpPost(e, "admin.localhost", "Bearer "+secret); rec.Code != 200 {
		t.Errorf("tools/list = %d %s", rec.Code, rec.Body)
	}
}

// OAuth discovery on the admin host answers a plain 404, not the SPA's HTML; other paths still get the SPA.
func TestAdminWellKnown404(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Host = "admin.localhost"
		rec := httptest.NewRecorder()
		e.a.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server", "/.well-known/openid-configuration"} {
		rec := get(path)
		if rec.Code != 404 || strings.Contains(rec.Header().Get("Content-Type"), "html") {
			t.Errorf("%s = %d %q, want a plain 404", path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	if rec := get("/settings"); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "html") {
		t.Errorf("SPA route = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestMCPNoToken(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	secret := e.pat("editor", auth.NewAccessToken{AllSites: true})
	for _, authz := range []string{"", "Bearer openholm_pat_WRONG", "Basic b3duZXI6cHc="} {
		rec := mcpPost(e, "admin.localhost", authz)
		if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer error="invalid_token"` {
			t.Errorf("%q: WWW-Authenticate = %q", authz, got)
		}
		wantCode(t, rec, 401, "invalid_token")
	}

	// Wrong tokens on /mcp slow the address on the API too: they share one throttle.
	for range 4 {
		wantCode(t, mcpPost(e, "admin.localhost", "Bearer openholm_pat_WRONG"), 401, "invalid_token")
	}
	wantCode(t, e.bearer(secret, "GET", "/me", nil), 401, "invalid_token")
	wantCode(t, mcpPost(e, "admin.localhost", "Bearer "+secret), 401, "invalid_token")
}

func TestMCPToolsList(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	drafts := toolNames(t, mcpSession(t, e, e.pat("editor", auth.NewAccessToken{AllSites: true})))
	for _, want := range []string{"list_sites", "list_content_types", "get_schema", "list_blocks", "search", "audit_site", "get_entry",
		"create_draft", "update_draft", "translate", "preview_link", "list_media", "upload_media_from_url",
		"upload_media_command", "update_media"} {
		if !slices.Contains(drafts, want) {
			t.Errorf("draft-only token: no %s in %v", want, drafts)
		}
	}
	if slices.Contains(drafts, "publish") || slices.Contains(drafts, "unpublish") {
		t.Errorf("draft-only token lists publishing: %v", drafts)
	}
	publish := toolNames(t, mcpSession(t, e, e.pat("editor", auth.NewAccessToken{AllSites: true, MayPublish: true})))
	if !slices.Contains(publish, "publish") || !slices.Contains(publish, "unpublish") {
		t.Errorf("publish token: %v", publish)
	}
}

func TestMCPDraftFlow(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	ctx := context.Background()
	if err := e.a.AddLocale(ctx, e.s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	tok, secret, err := e.a.auth.CreateAccessToken(ctx, auth.NewAccessToken{UserID: e.userOf("editor").ID, Name: "agent", AllSites: true})
	if err != nil {
		t.Fatal(err)
	}
	cs := mcpSession(t, e, secret)

	sites := callOK[[]map[string]any](t, cs, "list_sites", nil)
	if len(sites) != 1 || sites[0]["id"] != float64(e.s.ID) {
		t.Fatalf("list_sites = %v", sites)
	}
	created := callOK[adminapi.EntryOut](t, cs, "create_draft", map[string]any{
		"site": e.s.ID, "type": "pages.page", "slug": "about", "fields": map[string]any{"title": "About"}})
	if created.Status != "draft" || created.Live != nil || created.Locale != "en" {
		t.Fatalf("create_draft = %+v", created)
	}
	got := callOK[adminapi.EntryOut](t, cs, "get_entry", map[string]any{"site": e.s.ID, "type": "pages.page", "id": created.ID})
	if got.Status != "draft" || got.Live != nil || got.Title != "About" {
		t.Fatalf("get_entry = %+v, want a draft that is not live", got)
	}
	uk := callOK[adminapi.EntryOut](t, cs, "translate", map[string]any{"site": e.s.ID, "type": "pages.page", "id": created.ID, "locale": "uk"})
	if uk.Locale != "uk" || uk.DocID != created.DocID || uk.Status != "draft" || uk.Title != "About" {
		t.Fatalf("translate = %+v", uk)
	}
	link := callOK[adminapi.PreviewLinkOut](t, cs, "preview_link", map[string]any{"site": e.s.ID, "type": "pages.page", "id": uk.ID})
	if !strings.HasPrefix(link.URL, "http://t.localhost/_preview/") {
		t.Fatalf("preview_link = %+v", link)
	}

	rec := e.do("editor", "GET", entriesPath(e.s.ID)+"/"+created.ID+"/history", nil)
	var hist []adminapi.RevisionOut
	if err := json.Unmarshal(rec.Body.Bytes(), &hist); rec.Code != 200 || err != nil || len(hist) == 0 {
		t.Fatalf("history = %d %s", rec.Code, rec.Body)
	}
	if hist[0].CreatedByToken == nil || *hist[0].CreatedByToken != tok.ID || hist[0].CreatedByTokenName != "agent" {
		t.Errorf("history item = %+v, want via token agent", hist[0])
	}
}

func TestMCPSchemaTools(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := mcpSession(t, e, e.pat("editor", auth.NewAccessToken{AllSites: true}))
	site := map[string]any{"site": e.s.ID}

	type typeOut struct {
		Type  string
		Perms adminapi.ManifestPerms
	}
	types := callOK[[]typeOut](t, cs, "list_content_types", site)
	// The editor may publish and delete; a draft-only token does neither.
	want := adminapi.ManifestPerms{Create: true, Edit: true}
	if len(types) != 2 || types[0].Type != "pages.page" || types[1].Type != "pages.post" || types[0].Perms != want {
		t.Errorf("list_content_types = %+v", types)
	}
	schema := callOK[struct {
		Type, TitleField string
		Fields           json.RawMessage
		Blocks           map[string]adminapi.ManifestBlock
	}](t, cs, "get_schema", map[string]any{"site": e.s.ID, "type": "pages.page"})
	if schema.TitleField != "title" || !strings.Contains(string(schema.Fields), `"title"`) || schema.Blocks["text"].Label != "Text" {
		t.Errorf("get_schema = %+v", schema)
	}
	if text, isErr := callTool(t, cs, "get_schema", map[string]any{"site": e.s.ID, "type": "no.such"}); !isErr || !strings.HasPrefix(text, "not_found: ") {
		t.Errorf("get_schema of an unknown type = %v %q", isErr, text)
	}
	blocks := callOK[map[string]struct{ Types []string }](t, cs, "list_blocks", site)
	if len(blocks) != 1 || !slices.Equal(blocks["text"].Types, []string{"pages.page"}) {
		t.Errorf("list_blocks = %+v", blocks)
	}
}

func TestMCPMedia(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := mcpSession(t, e, e.pat("editor", auth.NewAccessToken{AllSites: true}))
	addMedia(t, e.a, e.s.ID, "cat.png", "image", "image/png", smallPNG(t, 10))

	page := callOK[adminapi.MediaPage](t, cs, "list_media", map[string]any{"site": e.s.ID, "q": "cat", "kind": "image"})
	if len(page.Items) != 1 || page.Items[0].Name != "cat.png" {
		t.Fatalf("list_media = %+v", page)
	}
	it := page.Items[0]
	patched := callOK[adminapi.MediaPatched](t, cs, "update_media", map[string]any{"site": e.s.ID, "pid": it.PID,
		"updatedAt": it.UpdatedAt, "alt": map[string]string{"en": "A cat"}, "focal": map[string]float64{"x": 0.3, "y": 0.4}})
	if patched.Item.Text["en"].Alt != "A cat" || patched.Item.Focal.X != 0.3 {
		t.Errorf("update_media = %+v", patched.Item)
	}
	// The updatedAt read before that change is stale now.
	text, isErr := callTool(t, cs, "update_media", map[string]any{"site": e.s.ID, "pid": it.PID, "updatedAt": it.UpdatedAt,
		"alt": map[string]string{"en": "A dog"}})
	if !isErr || !strings.HasPrefix(text, "conflict: ") || !strings.Contains(text, "list_media") {
		t.Errorf("stale update_media = %v %q", isErr, text)
	}
	if text, isErr := callTool(t, cs, "upload_media_from_url", map[string]any{"site": e.s.ID, "url": "http://example.com/a.png"}); !isErr || !strings.HasPrefix(text, "url_refused: ") {
		t.Errorf("upload_media_from_url over http = %v %q", isErr, text)
	}
}

func TestMCPUpdateConflict(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := mcpSession(t, e, e.pat("editor", auth.NewAccessToken{AllSites: true}))
	at := func(id string) map[string]any { return map[string]any{"site": e.s.ID, "type": "pages.page", "id": id} }
	created := callOK[adminapi.EntryOut](t, cs, "create_draft", map[string]any{
		"site": e.s.ID, "type": "pages.page", "slug": "about", "fields": map[string]any{"title": "About"}})
	update := func(title, version string) map[string]any {
		a := at(created.ID)
		a["slug"], a["fields"], a["version"] = "about", map[string]any{"title": title}, version
		return a
	}
	saved := callOK[adminapi.EntryOut](t, cs, "update_draft", update("About us", created.Version))
	if saved.Title != "About us" || saved.Version == created.Version {
		t.Fatalf("update_draft = %+v", saved)
	}

	// The version read before that save is stale now.
	text, isErr := callTool(t, cs, "update_draft", update("Stale", created.Version))
	if !isErr || !strings.HasPrefix(text, "conflict: ") || !strings.Contains(text, "Read the entry again with get_entry and redo your change on the new version.") {
		t.Fatalf("stale update = %v %q, want a conflict tool error with the hint", isErr, text)
	}
	if got := callOK[adminapi.EntryOut](t, cs, "get_entry", at(created.ID)); got.Title != "About us" || got.Version != saved.Version {
		t.Errorf("after the stale update = %+v, want it unchanged", got)
	}

	// A refused draft names the fields.
	text, isErr = callTool(t, cs, "update_draft", map[string]any{"site": e.s.ID, "type": "pages.page", "id": created.ID,
		"slug": "about", "version": strings.Repeat("v", 101)})
	if !isErr || !strings.HasPrefix(text, "validation: ") || !strings.Contains(text, "/version") {
		t.Errorf("invalid update = %v %q", isErr, text)
	}
}

func TestMCPForbidden(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := mcpSession(t, e, e.pat("editor", auth.NewAccessToken{AllSites: true}))
	created := callOK[adminapi.EntryOut](t, cs, "create_draft", map[string]any{
		"site": e.s.ID, "type": "pages.page", "slug": "about", "fields": map[string]any{"title": "About"}})

	// publish is not listed for a draft-only token: calling it anyway fails as an unknown tool.
	_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "publish",
		Arguments: map[string]any{"site": e.s.ID, "type": "pages.page", "id": created.ID, "version": created.Version}})
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("publish with a draft-only token: err = %v, want unknown tool", err)
	}
	if got := callOK[adminapi.EntryOut](t, cs, "get_entry", map[string]any{"site": e.s.ID, "type": "pages.page", "id": created.ID}); got.Status != "draft" || got.Live != nil {
		t.Errorf("entry after the refused publish = %+v", got)
	}
}

func TestMCPSearch(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := mcpSession(t, e, e.pat("editor", auth.NewAccessToken{AllSites: true}))
	for _, c := range []struct{ typ, slug, title string }{
		{"pages.page", "about", "About"}, {"pages.page", "home", "Home"}, {"pages.post", "first", "Abolish meetings"},
	} {
		callOK[adminapi.EntryOut](t, cs, "create_draft", map[string]any{"site": e.s.ID, "type": c.typ, "slug": c.slug,
			"fields": map[string]any{"title": c.title}})
	}
	type hit struct{ Type, ID, Locale, Slug, Title, Status string }
	hits := callOK[[]hit](t, cs, "search", map[string]any{"site": e.s.ID, "q": "abo"})
	var got []string
	for _, h := range hits {
		got = append(got, h.Type+" "+h.Title)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"pages.page About", "pages.post Abolish meetings"}) {
		t.Errorf("search abo = %v", got)
	}
	if hits := callOK[[]hit](t, cs, "search", map[string]any{"site": e.s.ID, "q": "ABO", "type": "pages.post", "locale": "en"}); len(hits) != 1 || hits[0].Slug != "first" {
		t.Errorf("search in posts = %+v", hits)
	}
}

// formsOp registers operation id at /sites/{site}/<id> with token class use; it answers its q and whether a token called.
func formsOp(api huma.API, id string, use adminapi.TokenUse) {
	adminapi.Register(api, adminapi.Access{SiteMember: true, Token: use}, huma.Operation{
		OperationID: id, Method: http.MethodGet, Path: "/sites/{site}/" + id,
	}, func(ctx context.Context, in *struct {
		Site int64  `path:"site"`
		Q    string `query:"q"`
	}) (*struct{ Body map[string]any }, error) {
		return &struct{ Body map[string]any }{map[string]any{"q": in.Q, "token": module.ActorFrom(ctx).TokenID != 0}}, nil
	})
}

func TestModuleMCPToolChecks(t *testing.T) {
	quietLogs(t)
	// pages registers pages-actor; forms registers forms-list (tokens) and forms-secret (browser only).
	start := func(tools ...module.MCPTool) error {
		pages := regMod{name: "pages", fn: func(r module.Registrar) {
			r.API(func(api huma.API) { formsOp(api, "pages-actor", adminapi.TokenAllowed) })
		}}
		forms := regMod{name: "forms", fn: func(r module.Registrar) {
			r.API(func(api huma.API) {
				formsOp(api, "forms-list", adminapi.TokenAllowed)
				formsOp(api, "forms-secret", adminapi.TokenNever)
			})
			for _, tl := range tools {
				r.MCPTool(tl)
			}
		}}
		a, err := New(context.Background(), config.Config{DataDir: t.TempDir(), AdminHost: "admin.localhost"}, pages, forms, testdataTheme())
		if err == nil {
			a.Close()
		}
		return err
	}
	if err := start(module.MCPTool{Name: "forms_list", Description: "d", Op: "forms-list"}); err != nil {
		t.Fatalf("good tool: %v", err)
	}
	// 64 characters is the longest name the model APIs take.
	if err := start(module.MCPTool{Name: "forms_" + strings.Repeat("x", 58), Op: "forms-list"}); err != nil {
		t.Errorf("64-character name: %v", err)
	}
	for _, c := range []struct {
		tool module.MCPTool
		want string
	}{
		{module.MCPTool{Name: "forms.list", Op: "forms-list"}, "forms.list"},
		{module.MCPTool{Name: "pages_list", Op: "forms-list"}, "pages_list"},
		{module.MCPTool{Name: "forms_", Op: "forms-list"}, "forms_"},
		{module.MCPTool{Name: "forms_" + strings.Repeat("x", 59), Op: "forms-list"}, "64"},
		{module.MCPTool{Name: "forms_x", Op: "pages-actor"}, "module \"pages\""},
		{module.MCPTool{Name: "forms_x", Op: "entries-list"}, "the core's"},
		{module.MCPTool{Name: "forms_x", Op: "forms-secret"}, "tokens"},
		{module.MCPTool{Name: "forms_x", Op: "no-such-op"}, "unknown"},
		{module.MCPTool{Name: "forms_x", Op: "forms-list", Input: json.RawMessage(`{"type": "string"}`)}, "object"},
	} {
		err := start(c.tool)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: err = %v, want one naming %q", c.tool, err, c.want)
		}
	}
	err := start(module.MCPTool{Name: "forms_x", Op: "forms-list"}, module.MCPTool{Name: "forms_x", Op: "forms-list"})
	if err == nil || !strings.Contains(err.Error(), "forms_x") {
		t.Errorf("duplicate tool: err = %v", err)
	}
}

func TestMCPModuleTool(t *testing.T) {
	forms := regMod{name: "forms", fn: func(r module.Registrar) {
		r.API(func(api huma.API) {
			formsOp(api, "forms-list", adminapi.TokenAllowed)
			formsOp(api, "forms-publish", adminapi.TokenPublish)
		})
		r.MCPTool(module.MCPTool{Name: "forms_list_submissions", Description: "The form submissions.", Op: "forms-list",
			Input: json.RawMessage(`{"type": "object", "properties": {"site": {"type": "integer"}, "q": {"type": "string"}}}`)})
		r.MCPTool(module.MCPTool{Name: "forms_publish", Description: "Publish a form.", Op: "forms-publish"})
	}}
	e := newAdminEnv(t, append(mcpParts(), forms)...)
	secret := e.pat("editor", auth.NewAccessToken{AllSites: true})
	cs := mcpSession(t, e, secret)
	names := toolNames(t, cs)
	if !slices.Contains(names, "forms_list_submissions") {
		t.Fatal("module tool not listed")
	}
	// A tool on a publishing operation is for tokens that may publish only.
	if slices.Contains(names, "forms_publish") {
		t.Error("draft-only token lists forms_publish")
	}
	publisher := mcpSession(t, e, e.pat("editor", auth.NewAccessToken{AllSites: true, MayPublish: true}))
	if !slices.Contains(toolNames(t, publisher), "forms_publish") {
		t.Error("publish token does not list forms_publish")
	}
	out := callOK[map[string]any](t, cs, "forms_list_submissions", map[string]any{"site": e.s.ID, "q": "x"})
	if out["q"] != "x" || out["token"] != true {
		t.Errorf("module tool = %v", out)
	}

	// Off on the only site the token reaches: not listed, and the operation answers module_off.
	if err := e.a.SetModule(context.Background(), e.s.ID, "forms", false, e.userOf("owner").ID); err != nil {
		t.Fatal(err)
	}
	cs = mcpSession(t, e, secret)
	if slices.Contains(toolNames(t, cs), "forms_list_submissions") {
		t.Error("module tool listed while the module is off")
	}
	wantCode(t, e.bearer(secret, "GET", fmt.Sprintf("/sites/%d/forms-list", e.s.ID), nil), 404, "module_off")
}

func TestMCPMounted(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	secret := e.pat("editor", auth.NewAccessToken{AllSites: true})
	for _, host := range []string{"admin.localhost", "t.localhost"} {
		rec := mcpPost(e, host, "Bearer "+secret)
		want := http.StatusOK
		if host != "admin.localhost" {
			want = http.StatusNotFound
		}
		if rec.Code != want {
			t.Errorf("%s: POST /mcp = %d %s, want %d", host, rec.Code, rec.Body, want)
		}
		if host == "admin.localhost" && !strings.Contains(rec.Body.String(), `"create_draft"`) {
			t.Errorf("admin host: tools/list = %s", rec.Body)
		}
	}
}

// settingsToolNames are the core's tools behind the settings grant.
var settingsToolNames = []string{"get_settings", "update_settings", "get_menu", "set_menu", "get_theme", "theme_impact",
	"set_theme", "list_modules", "set_module", "list_hosts", "add_host", "set_primary_host", "list_languages",
	"add_language", "update_language", "get_strings", "set_strings"}

// settingsSession is an MCP session of the owner's token with the settings grant.
func settingsSession(t *testing.T, e *adminEnv) *mcp.ClientSession {
	t.Helper()
	return mcpSession(t, e, e.pat("owner", auth.NewAccessToken{AllSites: true, MaySettings: true}))
}

func TestMCPSettingsToolsListed(t *testing.T) {
	forms := regMod{name: "forms", fn: func(r module.Registrar) {
		r.API(func(api huma.API) {
			formsOp(api, "forms-list", adminapi.TokenAllowed)
			formsOp(api, "forms-config", adminapi.TokenSettings)
		})
		r.MCPTool(module.MCPTool{Name: "forms_list", Description: "The forms.", Op: "forms-list"})
		r.MCPTool(module.MCPTool{Name: "forms_config", Description: "The form settings.", Op: "forms-config"})
	}}
	e := newAdminEnv(t, append(mcpParts(), forms)...)

	plain := toolNames(t, mcpSession(t, e, e.pat("owner", auth.NewAccessToken{AllSites: true, MayPublish: true})))
	for _, n := range append([]string{"forms_config"}, settingsToolNames...) {
		if slices.Contains(plain, n) {
			t.Errorf("token without the grant lists %s", n)
		}
	}
	if !slices.Contains(plain, "forms_list") {
		t.Errorf("token without the grant: no forms_list in %v", plain)
	}

	with := toolNames(t, settingsSession(t, e))
	for _, n := range append([]string{"forms_config", "forms_list"}, settingsToolNames...) {
		if !slices.Contains(with, n) {
			t.Errorf("token with the grant: no %s in %v", n, with)
		}
	}
	if slices.Contains(with, "publish") {
		t.Errorf("the grant lists publish: %v", with)
	}
}

// The admin appearance groups are owner-only (branding is also installation-wide): a token never lists them.
func TestGetSettingsSkipsBranding(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := settingsSession(t, e)
	groups := callOK[[]adminapi.SettingsGroupOut](t, cs, "get_settings", map[string]any{"site": e.s.ID})
	for _, g := range groups {
		if g.ID == "branding" || g.ID == "site_branding" {
			t.Errorf("get_settings lists %s", g.ID)
		}
	}
	if len(groups) == 0 {
		t.Error("get_settings lists nothing")
	}
}

func TestMCPUpdateSettingsRuns(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := settingsSession(t, e)
	at := func(a map[string]any) map[string]any { a["site"] = e.s.ID; return a }

	groups := callOK[[]adminapi.SettingsGroupOut](t, cs, "get_settings", at(map[string]any{}))
	var ids []string
	for _, g := range groups {
		ids = append(ids, g.ID)
	}
	if !slices.Contains(ids, "general") || slices.Contains(ids, "analytics") {
		t.Errorf("get_settings = %v, want general and not the owner-only analytics", ids)
	}

	// The value is the group's whole body, not a field of the request.
	saved := callOK[adminapi.SettingsGroupOut](t, cs, "update_settings", at(map[string]any{
		"group": "general", "value": map[string]any{"name": "Renamed", "tagline": map[string]string{"en": "Hello"}}}))
	if saved.ID != "general" || !strings.Contains(string(saved.Value), `"Renamed"`) {
		t.Errorf("update_settings = %+v", saved)
	}
	v, err := e.a.settings.Get(context.Background(), e.s.ID, "general")
	if err != nil || !strings.Contains(string(v), `"Renamed"`) || !strings.Contains(string(v), `"Hello"`) {
		t.Errorf("stored general = %s, %v", v, err)
	}

	// A refused value names the field.
	text, isErr := callTool(t, cs, "update_settings", at(map[string]any{"group": "general", "value": map[string]any{"name": 5}}))
	if !isErr || !strings.HasPrefix(text, "invalid_settings: ") {
		t.Errorf("invalid value = %v %q", isErr, text)
	}

	// Owner-only groups are barred for every token, the owner's too.
	text, isErr = callTool(t, cs, "update_settings", at(map[string]any{"group": "analytics",
		"value": map[string]any{"snippet": "<script src=\"https://stats.example/a.js\"></script>"}}))
	if !isErr || !strings.HasPrefix(text, "token_forbidden: ") {
		t.Errorf("analytics = %v %q, want token_forbidden", isErr, text)
	}
	if v, _ := e.a.settings.Get(context.Background(), e.s.ID, "analytics"); strings.Contains(string(v), "stats.example") {
		t.Errorf("a token saved analytics: %s", v)
	}
}

func TestMCPSetMenuRuns(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := settingsSession(t, e)
	menu := func(slot string) adminapi.MenuOut {
		return callOK[adminapi.MenuOut](t, cs, "get_menu", map[string]any{"site": e.s.ID, "slot": slot})
	}
	before := menu("header")
	if !before.Declared || len(before.Items) != 0 {
		t.Fatalf("header before = %+v", before)
	}
	items := []map[string]any{
		{"id": -1, "kind": "link", "url": "/about", "labels": map[string]string{"en": "About"}},
		{"id": -2, "parent": -1, "kind": "link", "url": "https://example.com/", "labels": map[string]string{"en": "Example"}},
	}
	saved := callOK[adminapi.MenuOut](t, cs, "set_menu", map[string]any{"site": e.s.ID, "slot": "header", "items": items,
		"version": before.Version})
	if len(saved.Items) != 2 || saved.Items[0].Labels["en"] != "About" || saved.Items[1].Parent != saved.Items[0].ID {
		t.Fatalf("set_menu = %+v", saved)
	}
	if got := menu("header"); len(got.Items) != 2 || got.Version != saved.Version {
		t.Errorf("get_menu = %+v, want what set_menu saved", got)
	}

	// The version read before is stale now.
	text, isErr := callTool(t, cs, "set_menu", map[string]any{"site": e.s.ID, "slot": "header", "items": []any{},
		"version": before.Version})
	if !isErr || !strings.HasPrefix(text, "menu_changed: ") {
		t.Errorf("stale set_menu = %v %q", isErr, text)
	}
	if got := menu("header"); len(got.Items) != 2 {
		t.Errorf("header after the refused save = %+v", got)
	}
}

func TestMCPSettingsToolsRun(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := settingsSession(t, e)
	site := func(a map[string]any) map[string]any { a["site"] = e.s.ID; return a }

	// Theme: the active one with its settings, the impact of a switch, the switch.
	th := callOK[adminapi.ThemeState](t, cs, "get_theme", site(map[string]any{}))
	if th.Current.ID != "t" {
		t.Errorf("get_theme = %+v", th.Current)
	}
	if impact := callOK[adminapi.ThemeImpact](t, cs, "theme_impact", site(map[string]any{"theme": "t"})); impact.PagesWithUnavailableBlocks != 0 {
		t.Errorf("theme_impact = %+v", impact)
	}
	if text, isErr := callTool(t, cs, "theme_impact", site(map[string]any{"theme": "nope"})); !isErr || !strings.HasPrefix(text, "not_found: ") {
		t.Errorf("theme_impact of an unknown theme = %v %q", isErr, text)
	}
	if got := callOK[adminapi.ThemeState](t, cs, "set_theme", site(map[string]any{"theme": "t"})); got.Current.ID != "t" {
		t.Errorf("set_theme = %+v", got.Current)
	}

	// Modules: off, then on again (the first module nothing locks).
	type moduleRow struct {
		Name     string
		Enabled  bool
		LockedBy *struct{}
	}
	var name string
	for _, m := range callOK[[]moduleRow](t, cs, "list_modules", site(map[string]any{})) {
		if m.LockedBy == nil && name == "" {
			name = m.Name
		}
	}
	if name == "" {
		t.Fatal("list_modules has no module to switch")
	}
	for _, on := range []bool{false, true} {
		callOK[moduleRow](t, cs, "set_module", site(map[string]any{"name": name, "enabled": on}))
		for _, m := range callOK[[]moduleRow](t, cs, "list_modules", site(map[string]any{})) {
			if m.Name == name && m.Enabled != on {
				t.Errorf("after set_module %s %v: %+v", name, on, m)
			}
		}
	}

	// Hosts.
	type hostRow struct {
		Host    string
		Primary bool
	}
	type hostList struct{ Hosts []hostRow }
	hosts := callOK[hostList](t, cs, "add_host", site(map[string]any{"host": "www.example.com"}))
	if len(hosts.Hosts) != 2 {
		t.Fatalf("add_host = %+v", hosts)
	}
	hosts = callOK[hostList](t, cs, "set_primary_host", site(map[string]any{"host": "www.example.com"}))
	if hosts.Hosts[0].Host != "www.example.com" || !hosts.Hosts[0].Primary {
		t.Errorf("set_primary_host = %+v", hosts)
	}
	if got := callOK[hostList](t, cs, "list_hosts", site(map[string]any{})); len(got.Hosts) != 2 || !got.Hosts[0].Primary {
		t.Errorf("list_hosts = %+v", got)
	}

	// Languages: a new one has no content; hiding it keeps it listed.
	type localeRow struct {
		Code   string
		Hidden bool
	}
	callOK[[]localeRow](t, cs, "add_language", site(map[string]any{"code": "uk"}))
	got := callOK[[]localeRow](t, cs, "update_language", site(map[string]any{"code": "uk", "hidden": true}))
	if len(got) != 2 || got[1].Code != "uk" || !got[1].Hidden {
		t.Errorf("update_language = %+v", got)
	}
	if got := callOK[[]localeRow](t, cs, "list_languages", site(map[string]any{})); len(got) != 2 || got[1].Code != "uk" {
		t.Errorf("list_languages = %+v", got)
	}
}

// list_sites shows each site's URL mode, so an agent knows whether to write /en/… in links.
func TestMCPListSitesURLMode(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	if _, err := e.a.Sites().Create(context.Background(), site.CreateInput{
		Name: "P", Host: "p.localhost", DefaultLocale: "en", Theme: "t", URLMode: site.URLPrefixed}); err != nil {
		t.Fatal(err)
	}
	cs := mcpSession(t, e, e.pat("owner", auth.NewAccessToken{AllSites: true}))
	sites := callOK[[]map[string]any](t, cs, "list_sites", nil)
	got := map[string]any{}
	for _, s := range sites {
		got[s["host"].(string)] = s["url_mode"]
	}
	if len(sites) != 2 || got["t.localhost"] != "unprefixed" || got["p.localhost"] != "prefixed" {
		t.Errorf("list_sites url_mode = %v (%v)", got, sites)
	}
}

// get_strings reads the site's texts; set_strings saves overrides of given keys and answers the new table; a refused
// entry names its field.
func TestMCPStringsRun(t *testing.T) {
	e := newAdminEnv(t, mcpParts()...)
	cs := settingsSession(t, e)
	find := func(out adminapi.StringsOut, key string) adminapi.StringKeyOut {
		for _, k := range out.Keys {
			if k.Key == key {
				return k
			}
		}
		t.Fatalf("no %s in %+v", key, out.Keys)
		return adminapi.StringKeyOut{}
	}
	got := callOK[adminapi.StringsOut](t, cs, "get_strings", map[string]any{"site": e.s.ID})
	if k := find(got, "preview.bar.contact"); k.Source != "core" || k.Langs["en"].Override != nil {
		t.Errorf("get_strings = %+v", k)
	}
	saved := callOK[adminapi.StringsOut](t, cs, "set_strings", map[string]any{"site": e.s.ID,
		"strings": []map[string]any{{"locale": "en", "key": "preview.bar.contact", "text": "Questions: {contact}"}}})
	if k := find(saved, "preview.bar.contact"); string(k.Langs["en"].Override) != `"Questions: {contact}"` {
		t.Errorf("set_strings = %+v", k)
	}
	text, isErr := callTool(t, cs, "set_strings", map[string]any{"site": e.s.ID,
		"strings": []map[string]any{{"locale": "en", "key": "no.such", "text": "x"}}})
	if !isErr || !strings.HasPrefix(text, "invalid_strings: ") {
		t.Errorf("unknown key = %v %q", isErr, text)
	}
}
