package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"openholm.com/core/adminapi"
	"openholm.com/core/auth"
)

// seen is a request the fake API got.
type seen struct {
	method, path, query string
	header              http.Header
	body                string
}

// fakeAPI answers every call with {"ok":true} and keeps the last request.
func fakeAPI(t *testing.T) (*dispatcher, *seen) {
	t.Helper()
	_, api := adminapi.New(adminapi.Deps{})
	last := &seen{}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*last = seen{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, header: r.Header, body: string(b)}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	})
	return newDispatcher(h, api.OpenAPI()), last
}

func rawArgs(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDispatchMapsArgs(t *testing.T) {
	d, last := fakeAPI(t)
	c := caller{authz: "Bearer openholm_pat_X", ip: "203.0.113.9", ua: "agent"}
	ctx := context.Background()
	for _, tc := range []struct {
		op, args                  string
		method, path, query, body string
	}{
		// Path parameters fill the path, escaped.
		{"entries-get", `{"site": 3, "type": "pages.page", "id": "e 1"}`,
			"GET", "/api/v1/sites/3/collections/pages.page/entries/e%201", "", ""},
		// A GET takes the rest as its query.
		{"entries-list", `{"site": 3, "type": "pages.page", "locale": "uk", "q": "abo"}`,
			"GET", "/api/v1/sites/3/collections/pages.page/entries", "locale=uk&q=abo", ""},
		{"site-audit", `{"site": 3, "scope": "both", "kind": "seo", "limit": 20, "offset": 40}`,
			"GET", "/api/v1/sites/3/audit", "kind=seo&limit=20&offset=40&scope=both", ""},
		// Another method: query parameters of the operation to the query, the rest to the JSON body.
		{"entries-create", `{"site": 3, "type": "pages.page", "locale": "en", "slug": "about", "fields": {"title": "About"}}`,
			"POST", "/api/v1/sites/3/collections/pages.page/entries", "locale=en", `{"fields":{"title":"About"},"slug":"about"}`},
	} {
		status, body, err := d.call(ctx, c, tc.op, rawArgs(t, tc.args))
		if err != nil || status != 200 || string(body) != `{"ok":true}` {
			t.Fatalf("%s: call = %d %s %v", tc.op, status, body, err)
		}
		if last.method != tc.method || last.path != tc.path || last.query != tc.query || last.body != tc.body {
			t.Errorf("%s: request = %s %s ?%s %s, want %s %s ?%s %s", tc.op, last.method, last.path, last.query, last.body,
				tc.method, tc.path, tc.query, tc.body)
		}
		if got := last.header.Get("Authorization"); got != c.authz {
			t.Errorf("%s: Authorization = %q, want the caller's", tc.op, got)
		}
		if got := last.header.Get("X-Forwarded-For"); got != c.ip {
			t.Errorf("%s: X-Forwarded-For = %q, want the caller's address", tc.op, got)
		}
		if got := last.header.Get("Content-Type"); got != "application/json" {
			t.Errorf("%s: Content-Type = %q", tc.op, got)
		}
	}

	if _, _, err := d.call(ctx, c, "entries-get", rawArgs(t, `{"site": 3, "type": "pages.page"}`)); err == nil || !strings.Contains(err.Error(), `"id"`) {
		t.Errorf("missing path argument: err = %v", err)
	}
	if _, _, err := d.call(ctx, c, "no-such-op", rawArgs(t, `{}`)); err == nil {
		t.Error("unknown operation: no error")
	}
}

func toolText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) != 1 {
		t.Fatalf("content = %+v", res.Content)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content = %T", res.Content[0])
	}
	return tc.Text
}

func TestUploadCommandHasNoSecret(t *testing.T) {
	var up tool
	for _, tl := range coreTools {
		if tl.name == "upload_media_command" {
			up = tl
		}
	}
	if up.run == nil {
		t.Fatal("no upload_media_command tool")
	}
	e := &env{c: caller{authz: "Bearer openholm_pat_SECRET"}, origin: "https://admin.example.com"}
	for _, tc := range []struct{ path, want string }{
		{"/tmp/my photo.png", `-F 'file=@"/tmp/my photo.png"'`},
		{`/tmp/it's "x".png`, `-F 'file=@"/tmp/it'\''s \"x\".png"'`},
	} {
		res := up.run(context.Background(), e, rawArgs(t, `{"site": 2, "path": `+mustJSON(t, tc.path)+`}`))
		text := toolText(t, res)
		if res.IsError {
			t.Fatalf("%s: tool error %s", tc.path, text)
		}
		if strings.Contains(text, "openholm_pat_SECRET") || !strings.Contains(text, `-H "Authorization: Bearer $OPENHOLM_TOKEN"`) {
			t.Errorf("command carries the secret or misses $OPENHOLM_TOKEN: %s", text)
		}
		want := `curl -sS -X POST -H "Authorization: Bearer $OPENHOLM_TOKEN" ` + tc.want + ` https://admin.example.com/api/v1/sites/2/media`
		if !strings.Contains(text, want) {
			t.Errorf("command = %s\nwant %s", text, want)
		}
	}
	if res := up.run(context.Background(), e, rawArgs(t, `{"site": 2}`)); !res.IsError {
		t.Error("no path: no tool error")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// settingsToolNames are the core tools behind the settings grant.
var settingsToolNames = []string{"get_settings", "update_settings", "get_menu", "set_menu", "get_theme", "theme_impact",
	"set_theme", "list_modules", "set_module", "list_hosts", "add_host", "set_primary_host", "list_languages",
	"add_language", "update_language", "get_strings", "set_strings"}

func TestSettingsToolsListedOnlyWithGrant(t *testing.T) {
	h := &handler{}
	names := func(c caller) []string {
		var out []string
		for _, tl := range h.tools(context.Background(), c) {
			out = append(out, tl.name)
		}
		return out
	}
	// A token without the grant lists none of them, with or without the right to publish.
	for _, c := range []caller{{}, {token: auth.AccessToken{MayPublish: true}}} {
		got := names(c)
		for _, want := range settingsToolNames {
			if slices.Contains(got, want) {
				t.Errorf("token %+v lists %s", c.token, want)
			}
		}
		if !slices.Contains(got, "list_sites") {
			t.Errorf("token %+v: no list_sites in %v", c.token, got)
		}
	}
	got := names(caller{token: auth.AccessToken{MaySettings: true}})
	for _, want := range settingsToolNames {
		if !slices.Contains(got, want) {
			t.Errorf("settings token: no %s in %v", want, got)
		}
	}
	// The grant is not the right to publish.
	if slices.Contains(got, "publish") {
		t.Errorf("settings token lists publish: %v", got)
	}
	// Every settings tool is a tool of the core: a module cannot take its name.
	for _, n := range settingsToolNames {
		if !IsCoreTool(n) {
			t.Errorf("%s is not a core tool", n)
		}
	}
}

// TestInstructionsNameTheProduct: the instructions start with the product's name as a name, capitalised.
func TestInstructionsNameTheProduct(t *testing.T) {
	if got := instructionsFor(caller{}); !strings.HasPrefix(got, "Openholm is the content management system") {
		t.Errorf("instructions start %q", got[:min(len(got), 60)])
	}
}

// TestInstructionsWarnOnLiveTools: the grant token's instructions say the settings tools act on the live site at
// once, and the "everything is a draft" line is about content only; a token without the grant gets neither.
func TestInstructionsWarnOnLiveTools(t *testing.T) {
	const live = "settings, menu, theme, module, host, language, redirect and form tools act on the live site at once"
	if got := instructionsFor(caller{token: auth.AccessToken{MaySettings: true}}); !strings.Contains(got, live) ||
		!strings.Contains(got, "only when the person asked") {
		t.Errorf("grant instructions lack the live-site warning: %s", got)
	}
	for _, c := range []caller{{}, {token: auth.AccessToken{MayPublish: true}}} {
		if got := instructionsFor(c); strings.Contains(got, "live site") {
			t.Errorf("token %+v instructions carry the warning: %s", c.token, got)
		}
	}
}

// scheduleTool is the schedule tool of the core.
func scheduleTool(t *testing.T) tool {
	t.Helper()
	for _, tl := range coreTools {
		if tl.name == "schedule" {
			return tl
		}
	}
	t.Fatal("no schedule tool")
	return tool{}
}

// scheduleEnv is an env over a fake API that answers the manifest with the zone and every other call with
// {"ok":true}; calls are the requests it got, in order.
func scheduleEnv(t *testing.T, zone string) (*env, *[]seen) {
	t.Helper()
	_, api := adminapi.New(adminapi.Deps{})
	var calls []seen
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, seen{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, header: r.Header, body: string(b)})
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/manifest") {
			w.Write([]byte(`{"site":{"id":3,"timeZone":` + mustJSON(t, zone) + `}}`))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	})
	return &env{d: newDispatcher(h, api.OpenAPI()), c: caller{authz: "Bearer openholm_pat_X"}}, &calls
}

func TestScheduleToolSetsAndCancels(t *testing.T) {
	tl := scheduleTool(t)
	if !tl.publish || tl.hint != entryHint {
		t.Errorf("schedule: publish = %v, hint = %q", tl.publish, tl.hint)
	}
	ctx := context.Background()
	const path = "/api/v1/sites/3/collections/pages.page/entries/e1/schedule"

	// RFC 3339 passes through to the minute in UTC; a null clears; languages defaults to this.
	e, calls := scheduleEnv(t, "Europe/Kyiv")
	res := tl.run(ctx, e, rawArgs(t, `{"site":3,"type":"pages.page","id":"e1","publishAt":"2026-12-20T09:00:00+02:00","unpublishAt":null}`))
	if res.IsError || toolText(t, res) != `{"ok":true}` {
		t.Fatalf("set: %v %s", res.IsError, toolText(t, res))
	}
	if len(*calls) != 1 {
		t.Fatalf("set: %d requests, want 1 (no manifest for RFC 3339)", len(*calls))
	}
	if c := (*calls)[0]; c.method != "PUT" || c.path != path || c.body != `{"languages":"this","publishAt":"2026-12-20T07:00:00Z","unpublishAt":null}` {
		t.Errorf("set: request = %s %s %s", c.method, c.path, c.body)
	}

	// languages all goes through.
	e, calls = scheduleEnv(t, "UTC")
	tl.run(ctx, e, rawArgs(t, `{"site":3,"type":"pages.page","id":"e1","unpublishAt":"2026-12-21T10:00:00Z","languages":"all"}`))
	if c := (*calls)[0]; c.body != `{"languages":"all","unpublishAt":"2026-12-21T10:00:00Z"}` {
		t.Errorf("all: body = %s", c.body)
	}

	// cancel is the unschedule operation with the action in the query.
	e, calls = scheduleEnv(t, "UTC")
	res = tl.run(ctx, e, rawArgs(t, `{"site":3,"type":"pages.page","id":"e1","cancel":"unpublish"}`))
	if res.IsError || len(*calls) != 1 {
		t.Fatalf("cancel: %v %s, %d requests", res.IsError, toolText(t, res), len(*calls))
	}
	if c := (*calls)[0]; c.method != "DELETE" || c.path != path || c.query != "action=unpublish" {
		t.Errorf("cancel: request = %s %s ?%s", c.method, c.path, c.query)
	}

	// Bad calls are tool errors and reach no operation.
	for name, args := range map[string]string{
		"cancel with a time":     `{"site":3,"type":"pages.page","id":"e1","cancel":"publish","publishAt":"2026-12-20T09:00:00Z"}`,
		"cancel with null time":  `{"site":3,"type":"pages.page","id":"e1","cancel":"publish","unpublishAt":null}`,
		"unknown cancel":         `{"site":3,"type":"pages.page","id":"e1","cancel":"both"}`,
		"nothing asked":          `{"site":3,"type":"pages.page","id":"e1"}`,
		"unknown languages":      `{"site":3,"type":"pages.page","id":"e1","publishAt":"2026-12-20T09:00:00Z","languages":"some"}`,
		"cancel for all":         `{"site":3,"type":"pages.page","id":"e1","cancel":"publish","languages":"all"}`,
		"time of another format": `{"site":3,"type":"pages.page","id":"e1","publishAt":"20 Dec 2026 9am"}`,
		"time with seconds":      `{"site":3,"type":"pages.page","id":"e1","publishAt":"2026-12-20 09:00:00"}`,
		"time not a string":      `{"site":3,"type":"pages.page","id":"e1","publishAt":1766214000}`,
		"local time of no day":   `{"site":3,"type":"pages.page","id":"e1","publishAt":"2026-02-30 09:00"}`,
	} {
		e, calls := scheduleEnv(t, "UTC")
		res := tl.run(ctx, e, rawArgs(t, args))
		if !res.IsError || !strings.HasPrefix(toolText(t, res), "invalid_arguments: ") {
			t.Errorf("%s: want an invalid_arguments tool error, got %v %s", name, res.IsError, toolText(t, res))
		}
		if len(*calls) != 0 {
			t.Errorf("%s: %d requests made", name, len(*calls))
		}
	}
}

func TestScheduleToolLocalTime(t *testing.T) {
	tl := scheduleTool(t)
	for _, tc := range []struct{ zone, in, want string }{
		{"Europe/Kyiv", "2026-12-20 09:00", "2026-12-20T07:00:00Z"}, // winter, UTC+2
		{"Europe/Kyiv", "2026-07-20 09:00", "2026-07-20T06:00:00Z"}, // summer, UTC+3
		{"UTC", "2026-12-20 09:00", "2026-12-20T09:00:00Z"},
	} {
		e, calls := scheduleEnv(t, tc.zone)
		res := tl.run(context.Background(), e, rawArgs(t, `{"site":3,"type":"pages.page","id":"e1","publishAt":"`+tc.in+`","unpublishAt":"2027-01-02 00:00"}`))
		if res.IsError {
			t.Fatalf("%s %s: %s", tc.zone, tc.in, toolText(t, res))
		}
		// One manifest read, then the PUT.
		if len(*calls) != 2 || (*calls)[0].method != "GET" || (*calls)[0].path != "/api/v1/sites/3/manifest" {
			t.Fatalf("%s: requests = %+v", tc.zone, *calls)
		}
		var body map[string]string
		if err := json.Unmarshal([]byte((*calls)[1].body), &body); err != nil {
			t.Fatal(err)
		}
		if body["publishAt"] != tc.want {
			t.Errorf("%s %s: publishAt = %s, want %s", tc.zone, tc.in, body["publishAt"], tc.want)
		}
	}
}

func TestPreviewLinkShowContact(t *testing.T) {
	var tl tool
	for _, x := range coreTools {
		if x.name == "preview_link" {
			tl = x
		}
	}
	if tl.run == nil {
		t.Fatal("no preview_link tool")
	}
	ctx := context.Background()
	e, calls := scheduleEnv(t, "UTC")
	tl.run(ctx, e, rawArgs(t, `{"site":3,"type":"pages.page","id":"e1","showContact":false}`))
	if len(*calls) != 1 || (*calls)[0].body != `{"kind":"share","showContact":false,"ttl":"24h"}` {
		t.Errorf("hidden: requests = %+v", *calls)
	}
	e, calls = scheduleEnv(t, "UTC")
	tl.run(ctx, e, rawArgs(t, `{"site":3,"type":"pages.page","id":"e1"}`))
	if len(*calls) != 1 || (*calls)[0].body != `{"kind":"share","ttl":"24h"}` {
		t.Errorf("default: requests = %+v", *calls)
	}
}

// list_patterns gives each theme pattern once, with the content types that can hold it.
func TestListPatterns(t *testing.T) {
	var tl tool
	for _, x := range coreTools {
		if x.name == "list_patterns" {
			tl = x
		}
	}
	if tl.run == nil {
		t.Fatal("no list_patterns tool")
	}
	_, api := adminapi.New(adminapi.Deps{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"site":{"id":3},"collections":{
			"pages.page":{"patterns":[{"id":"faq","label":"FAQ","description":"","blocks":[{"type":"heading","data":{}}]}]},
			"blog.post":{"patterns":[{"id":"faq","label":"FAQ","description":"","blocks":[{"type":"heading","data":{}}]}]},
			"blog.author":{"patterns":[]}}}`))
	})
	e := &env{d: newDispatcher(h, api.OpenAPI()), c: caller{authz: "Bearer openholm_pat_X"}}
	res := tl.run(context.Background(), e, rawArgs(t, `{"site":3}`))
	want := `[{"id":"faq","label":"FAQ","description":"","blocks":[{"type":"heading","data":{}}],"types":["blog.post","pages.page"]}]`
	if res.IsError || toolText(t, res) != want {
		t.Errorf("list_patterns = %v %s, want %s", res.IsError, toolText(t, res), want)
	}
}
