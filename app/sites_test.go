package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/adminapi"
	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// adminEnv is an app with the admin host, one site and signed-in people: an owner, an editor of the
// site and a person with no role there.
type adminEnv struct {
	t      *testing.T
	a      *App
	s      site.Site
	tokens map[string]string
}

func newAdminEnv(t *testing.T, mods ...module.Module) *adminEnv {
	t.Helper()
	a, _, _ := newAppAdmin(t, "admin.localhost", append([]module.Module{&helloMod{}}, mods...)...)
	return adminOn(t, a, createSite(t, a, "t.localhost", "t"))
}

// adminOn signs the people of an adminEnv in on a, an app with the admin host.
func adminOn(t *testing.T, a *App, s site.Site) *adminEnv {
	t.Helper()
	e := &adminEnv{t: t, a: a, s: s, tokens: map[string]string{}}
	ctx := context.Background()
	roles, err := a.auth.ListRoles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var editor int64
	for _, r := range roles {
		if r.Key == "editor" {
			editor = r.ID
		}
	}
	for _, p := range []struct {
		who   string
		owner bool
		role  int64
	}{{"owner", true, 0}, {"editor", false, editor}, {"nobody", false, 0}} {
		u, err := a.auth.CreateUser(ctx, p.who+"@example.test", p.who, "correct horse battery staple", p.owner)
		if err != nil {
			t.Fatal(err)
		}
		if p.role != 0 {
			if err := a.auth.SetSiteRole(ctx, u.ID, e.s.ID, &p.role); err != nil {
				t.Fatal(err)
			}
		}
		if e.tokens[p.who], err = a.auth.NewSession(ctx, u.ID, "test", "127.0.0.1"); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// do calls the admin API as who ("" for nobody signed in).
func (e *adminEnv) do(who, method, path string, body any) *httptest.ResponseRecorder {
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
	req.Header.Set("X-Openholm", "1")
	req.Header.Set("Content-Type", "application/json")
	if who != "" {
		req.AddCookie(&http.Cookie{Name: "openholm_session", Value: e.tokens[who]})
	}
	rec := httptest.NewRecorder()
	e.a.Handler().ServeHTTP(rec, req)
	return rec
}

type apiProblem struct {
	Code   string
	Errors []struct{ Location, Message string }
}

// problemAt checks the answer is status with a field error at loc whose message contains msg.
func problemAt(t *testing.T, rec *httptest.ResponseRecorder, status int, loc, msg string) {
	t.Helper()
	var p apiProblem
	json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != status {
		t.Fatalf("status = %d %s, want %d", rec.Code, rec.Body, status)
	}
	for _, f := range p.Errors {
		if f.Location == loc && strings.Contains(f.Message, msg) {
			return
		}
	}
	t.Errorf("no error at %s containing %q in %s", loc, msg, rec.Body)
}

func newSite(name, host, locale, theme string) map[string]string {
	return map[string]string{"name": name, "host": host, "defaultLocale": locale, "theme": theme}
}

func TestCreateSiteGuards(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()

	problemAt(t, e.do("owner", "POST", "/sites", newSite("A", "Admin.Localhost", "en", "t")), 422, "/host", "admin host")
	problemAt(t, e.do("owner", "POST", "/sites", newSite("A", "t.localhost", "en", "t")), 422, "/host", "This address is taken. Pick another.")
	problemAt(t, e.do("owner", "POST", "/sites", newSite("A", "a.localhost", "en", "nope")), 422, "/theme", "not installed")
	problemAt(t, e.do("owner", "POST", "/sites", newSite("A", "a.localhost", "EN", "t")), 422, "/defaultLocale", "language code")
	for _, host := range []string{"https://a.example", "a.example/x", "a b.example", "*.example", "a.example:8080", " ", "-a.example", "user@a.example"} {
		problemAt(t, e.do("owner", "POST", "/sites", newSite("A", host, "en", "t")), 422, "/host", "not a host name")
	}
	for _, who := range []string{"editor", "nobody"} {
		if rec := e.do(who, "POST", "/sites", newSite("A", "a.localhost", "en", "t")); rec.Code != 403 {
			t.Errorf("%s POST /sites = %d %s, want 403", who, rec.Code, rec.Body)
		}
	}
	if all, _ := e.a.Sites().List(ctx); len(all) != 1 {
		t.Errorf("sites = %+v, want only the first", all)
	}

	// The CLI runs the same checks.
	err := e.a.RunCommand(ctx, []string{"site", "create", "--name", "x", "--host", "x.localhost", "--locale", "en", "--theme", "nope"})
	if err == nil || err.Error() != `theme "nope" is not installed` {
		t.Errorf("CLI unknown theme: %v", err)
	}
	err = e.a.RunCommand(ctx, []string{"site", "create", "--name", "x", "--host", "http://x.localhost", "--locale", "en", "--theme", "t"})
	if !errors.Is(err, site.ErrInvalidHost) {
		t.Errorf("CLI host with a scheme: %v", err)
	}
	err = e.a.RunCommand(ctx, []string{"site", "create", "--name", "x", "--host", "t.localhost", "--locale", "en", "--theme", "t"})
	if !errors.Is(err, site.ErrHostTaken) {
		t.Errorf("CLI taken host: %v", err)
	}
}

func TestCreateSiteLiveAtOnce(t *testing.T) {
	e := newAdminEnv(t)
	if rec := get(e.a, "admin.localhost", "/_tls/check?domain=new.localhost"); rec.Code != 404 {
		t.Fatalf("TLS check before = %d", rec.Code)
	}
	rec := e.do("owner", "POST", "/sites", newSite("New", " New.Localhost. ", "uk", "t"))
	if rec.Code != 201 {
		t.Fatalf("POST /sites = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		ID            int64
		Name, Host    string
		DefaultLocale string
		Theme         string
		Locales       []struct {
			Code   string
			Hidden bool
		}
		LastPublishedAt *string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Name != "New" || out.Host != "new.localhost" || out.DefaultLocale != "uk" || out.Theme != "t" ||
		len(out.Locales) != 1 || out.Locales[0].Code != "uk" || out.LastPublishedAt != nil {
		t.Errorf("created = %s", rec.Body)
	}
	if rec := get(e.a, "admin.localhost", "/_tls/check?domain=new.localhost"); rec.Code != 200 {
		t.Errorf("TLS check after = %d, want 200", rec.Code)
	}
	if rec := get(e.a, "new.localhost", "/hello"); rec.Code != 200 {
		t.Errorf("new host /hello = %d %s, want 200", rec.Code, rec.Body)
	}
	s, err := e.a.Sites().ByHost(context.Background(), "new.localhost")
	if err != nil || s.ID != out.ID {
		t.Errorf("ByHost = %+v, %v", s, err)
	}
	// Nothing is saved for the new site: every setting keeps its default (seo visibility off).
	var n int
	if err := e.a.db.QueryRow("SELECT count(*) FROM core_settings WHERE site_id = ?", out.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("settings rows = %d, %v", n, err)
	}
}

// lastPubColl lists entries of every locale published at a fixed time per locale.
type lastPubColl struct {
	stubColl
	at map[string]time.Time
}

func (c lastPubColl) List(_ context.Context, _ int64, locale string) ([]module.Entry, error) {
	out := []module.Entry{{ID: "missing", Status: "missing"}}
	if at, ok := c.at[locale]; ok {
		out = append(out, module.Entry{ID: "e-" + locale, Locale: locale, Status: "published", LastPublishedAt: &at},
			module.Entry{ID: "d-" + locale, Locale: locale, Status: "draft"})
	}
	return out, nil
}

func TestSitesListLocalesAndLastPublish(t *testing.T) {
	coll := lastPubColl{at: map[string]time.Time{
		"en": time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC),
		"uk": time.Date(2026, 11, 12, 9, 30, 0, 0, time.UTC),
	}}
	mod := regMod{"notes", func(r module.Registrar) {
		r.Permission(module.Permission{ID: "notes.edit", Label: "Edit", Group: "Notes"})
		r.Collection(module.CollectionDef{Type: "notes.note", Label: "Notes", Section: "content",
			Perms: module.CollectionPerms{Edit: "notes.edit"}, Impl: coll})
	}}
	e := newAdminEnv(t, mod)
	ctx := context.Background()
	if err := e.a.AddLocale(ctx, e.s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	if err := e.a.Sites().SetLocaleHidden(ctx, e.s.ID, "uk", true); err != nil {
		t.Fatal(err)
	}
	other := createSite(t, e.a, "o.localhost", "t")

	type siteOut struct {
		ID      int64
		Name    string
		Locales []struct {
			Code   string
			Hidden bool
		}
		LastPublishedAt *string
	}
	var list []siteOut
	rec := e.do("owner", "GET", "/sites", nil)
	if rec.Code != 200 {
		t.Fatalf("owner GET /sites = %d %s", rec.Code, rec.Body)
	}
	json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 2 || list[0].ID != e.s.ID || list[1].ID != other.ID {
		t.Fatalf("owner sites = %s", rec.Body)
	}
	got := list[0]
	if len(got.Locales) != 2 || got.Locales[0].Code != "en" || got.Locales[1].Code != "uk" || !got.Locales[1].Hidden {
		t.Errorf("locales = %+v", got.Locales)
	}
	if got.LastPublishedAt == nil || *got.LastPublishedAt != "2026-11-12T09:30:00Z" {
		t.Errorf("last publish = %v, want the newest of every language", got.LastPublishedAt)
	}

	// A member sees only the sites they have a role on; nobody sees none.
	rec = e.do("editor", "GET", "/sites", nil)
	list = nil
	json.Unmarshal(rec.Body.Bytes(), &list)
	if rec.Code != 200 || len(list) != 1 || list[0].ID != e.s.ID {
		t.Errorf("editor sites = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("nobody", "GET", "/sites", nil); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("nobody sites = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("", "GET", "/sites", nil); rec.Code != 401 {
		t.Errorf("anonymous sites = %d", rec.Code)
	}

	// Themes for the new-site form: owners only.
	rec = e.do("owner", "GET", "/themes", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `{"id":"t","name":"T","version":"0.1.0"`) {
		t.Errorf("themes = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("editor", "GET", "/themes", nil); rec.Code != 403 {
		t.Errorf("editor themes = %d", rec.Code)
	}
}

func TestLanguagesAPI(t *testing.T) {
	guard := regMod{"guard", func(r module.Registrar) {
		r.LocaleGuard(func(_ context.Context, _ int64, code string) error {
			switch code {
			case "de":
				return site.Refused(errors.New(`the page "Deutsch" is at /de`))
			case "fr":
				return errors.New("database is locked")
			}
			return nil
		})
	}}
	e := newAdminEnv(t, guard)
	path := fmt.Sprintf("/sites/%d/locales", e.s.ID)
	type locale struct {
		Code            string
		Default, Hidden bool
		Documents       int
	}
	list := func(rec *httptest.ResponseRecorder, status int) []locale {
		t.Helper()
		if rec.Code != status {
			t.Fatalf("= %d %s, want %d", rec.Code, rec.Body, status)
		}
		var out []locale
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	if got := list(e.do("owner", "GET", path, nil), 200); len(got) != 1 || got[0].Code != "en" || !got[0].Default || got[0].Hidden {
		t.Errorf("languages = %+v", got)
	}
	got := list(e.do("owner", "POST", path, map[string]string{"code": "uk"}), 201)
	if len(got) != 2 || got[1].Code != "uk" || got[1].Default || got[1].Hidden {
		t.Errorf("after add = %+v", got)
	}
	problemAt(t, e.do("owner", "POST", path, map[string]string{"code": "de"}), 422, "/code", `"Deutsch"`)
	problemAt(t, e.do("owner", "POST", path, map[string]string{"code": "uk"}), 422, "/code", "already")
	// A guard's failure is the server's: 500 without its text.
	if rec := e.do("owner", "POST", path, map[string]string{"code": "fr"}); rec.Code != 500 || strings.Contains(rec.Body.String(), "locked") {
		t.Errorf("guard failure = %d %s, want a plain 500", rec.Code, rec.Body)
	}
	problemAt(t, e.do("owner", "POST", path, map[string]string{"code": "EN-gb"}), 422, "/code", "language code")

	got = list(e.do("owner", "PUT", path+"/uk", map[string]bool{"hidden": true}), 200)
	if !got[1].Hidden {
		t.Errorf("after hide = %+v", got)
	}
	if rec := get(e.a, "t.localhost", "/uk/hello"); rec.Code != 404 {
		t.Errorf("hidden language page = %d, want 404", rec.Code)
	}
	if got = list(e.do("owner", "PUT", path+"/uk", map[string]bool{"hidden": false}), 200); got[1].Hidden {
		t.Errorf("after show = %+v", got)
	}
	problemAt(t, e.do("owner", "PUT", path+"/en", map[string]bool{"hidden": true}), 422, "/hidden", "default language")
	if rec := e.do("owner", "PUT", path+"/fr", map[string]bool{"hidden": true}); rec.Code != 404 {
		t.Errorf("unknown language = %d %s, want 404", rec.Code, rec.Body)
	}
	// The editor role does not hold site.settings.
	for _, who := range []string{"editor", "nobody"} {
		if rec := e.do(who, "GET", path, nil); rec.Code != 403 {
			t.Errorf("%s GET languages = %d", who, rec.Code)
		}
		if rec := e.do(who, "POST", path, map[string]string{"code": "fr"}); rec.Code != 403 {
			t.Errorf("%s POST languages = %d", who, rec.Code)
		}
	}
}

// echoMod adds an admin API operation guarded by its own permission.
func echoMod() module.Module {
	return regMod{"echo", func(r module.Registrar) {
		r.Permission(module.Permission{ID: "echo.use", Label: "Echo", Group: "Echo", Defaults: []string{"editor"}})
		r.API(func(api huma.API) {
			adminapi.Register(api, adminapi.Access{SitePerm: "echo.use"}, huma.Operation{
				OperationID: "echo-get", Method: http.MethodGet, Path: "/sites/{site}/echo", Tags: []string{"echo"},
			}, func(ctx context.Context, in *struct {
				Site int64 `path:"site"`
			}) (*struct{ Body struct{ Site string } }, error) {
				s, _ := adminapi.SiteFrom(ctx)
				out := &struct{ Body struct{ Site string } }{}
				out.Body.Site = s.Name
				return out, nil
			})
		})
	}}
}

func TestModuleAPI(t *testing.T) {
	e := newAdminEnv(t, echoMod())
	path := fmt.Sprintf("/sites/%d/echo", e.s.ID)
	if rec := e.do("editor", "GET", path, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"Site":"Test Site"`) {
		t.Errorf("editor echo = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("nobody", "GET", path, nil); rec.Code != 403 {
		t.Errorf("nobody echo = %d", rec.Code)
	}
	if rec := e.do("", "GET", path, nil); rec.Code != 401 {
		t.Errorf("anonymous echo = %d", rec.Code)
	}

	quietLogs(t)
	_, err := New(context.Background(), testConfig(t), regMod{"n", func(r module.Registrar) { r.API(nil) }})
	if err == nil || !strings.Contains(err.Error(), "API") {
		t.Errorf("nil API func: %v", err)
	}
}

func stringsMod(name string, files fstest.MapFS) module.Module {
	return regMod{name, func(r module.Registrar) { r.Strings(files) }}
}

func TestManifestStrings(t *testing.T) {
	notes := regMod{"notes", func(r module.Registrar) {
		r.Strings(fstest.MapFS{"en.json": {Data: []byte(`{"notes.new": "New note", "notes.title": "Note title"}`)}})
		r.Permission(module.Permission{ID: "notes.edit", Label: "Edit", Group: "Notes", Defaults: []string{"editor"}})
		r.Collection(module.CollectionDef{Type: "notes.note", Label: "Notes", Section: "content",
			Perms: module.CollectionPerms{Edit: "notes.edit"}, Impl: stubColl{},
			Labels: module.CollectionLabels{Singular: "notes.one", Plural: "notes.many", New: "notes.new", Empty: "notes.none", EmptyBody: "notes.none.body"}})
	}}
	e := newAdminEnv(t, notes, stringsMod("more", fstest.MapFS{"en.json": {Data: []byte(`{"more.x": "X"}`)}}))
	rec := e.do("editor", "GET", fmt.Sprintf("/sites/%d/manifest", e.s.ID), nil)
	var m struct {
		Strings     map[string]string
		Collections map[string]struct{ Labels map[string]string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || rec.Code != 200 {
		t.Fatalf("manifest = %d %s", rec.Code, rec.Body)
	}
	if len(m.Strings) != 3 || m.Strings["notes.new"] != "New note" || m.Strings["more.x"] != "X" {
		t.Errorf("strings = %v", m.Strings)
	}
	want := map[string]string{"singular": "notes.one", "plural": "notes.many", "new": "notes.new", "empty": "notes.none", "emptyBody": "notes.none.body"}
	if got := m.Collections["notes.note"].Labels; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("labels = %v, want %v", got, want)
	}

	// Registration errors.
	quietLogs(t)
	for name, files := range map[string]fstest.MapFS{
		"missing file":      {},
		"not json":          {"en.json": {Data: []byte(`{`)}},
		"not strings":       {"en.json": {Data: []byte(`{"bad.x": 1}`)}},
		"outside prefix":    {"en.json": {Data: []byte(`{"list.new": "New"}`)}},
		"prefix not dotted": {"en.json": {Data: []byte(`{"badx": "x"}`)}},
	} {
		if _, err := New(context.Background(), testConfig(t), stringsMod("bad", files)); err == nil {
			t.Errorf("%s: registered", name)
		}
	}
	twice := regMod{"twice", func(r module.Registrar) {
		f := fstest.MapFS{"en.json": {Data: []byte(`{}`)}}
		r.Strings(f)
		r.Strings(f)
	}}
	if _, err := New(context.Background(), testConfig(t), twice); err == nil || !strings.Contains(err.Error(), "Strings") {
		t.Errorf("Strings twice: %v", err)
	}
}

type hostOut struct {
	Host    string
	Primary bool
}

// hostList decodes a hosts answer of the given status.
func (e *adminEnv) hostList(rec *httptest.ResponseRecorder, status int) []hostOut {
	e.t.Helper()
	if rec.Code != status {
		e.t.Fatalf("= %d %s, want %d", rec.Code, rec.Body, status)
	}
	var out struct{ Hosts []hostOut }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return out.Hosts
}

func hostsString(hs []hostOut) string {
	var b strings.Builder
	for _, h := range hs {
		b.WriteString(h.Host)
		if h.Primary {
			b.WriteString("*")
		}
		b.WriteString(" ")
	}
	return strings.TrimSpace(b.String())
}

// Review Focus 5: what a person types is normalised or refused with a field error on /host; never a 500, never a
// duplicate. The CLI runs the same checks.
func TestAddHostInputs(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	createSite(t, e.a, "o.localhost", "t")
	changed := 0
	e.a.events.Subscribe(events.SiteChanged, 0, func(_ context.Context, ev events.Event) {
		if ev.SiteID == e.s.ID {
			changed++
		}
	})
	path := fmt.Sprintf("/sites/%d/hosts", e.s.ID)
	add := func(host string) *httptest.ResponseRecorder {
		return e.do("owner", "POST", path, map[string]string{"host": host})
	}

	if got := hostsString(e.hostList(e.do("owner", "GET", path, nil), 200)); got != "t.localhost*" {
		t.Fatalf("hosts = %s", got)
	}
	for _, c := range []struct{ in, want string }{
		{"WWW.Site.test.", "www.site.test"},
		{"  site.test  ", "site.test"},
		{"blog.site.test:443", "blog.site.test"},
		{"Shop.Site.Test.:80", "shop.site.test"},
	} {
		hs := e.hostList(add(c.in), 201)
		found := false
		for _, h := range hs {
			found = found || (h.Host == c.want && !h.Primary)
		}
		if !found {
			t.Errorf("add %q: hosts = %s, want %s among them", c.in, hostsString(hs), c.want)
		}
		if rec := get(e.a, "admin.localhost", "/_tls/check?domain="+c.want); rec.Code != 200 {
			t.Errorf("TLS check %s = %d, want 200 at once", c.want, rec.Code)
		}
	}
	if changed != 4 {
		t.Errorf("site.changed = %d, want 4", changed)
	}

	// A short code per refusal (the admin says it in its own words) and a plain message without the typed text.
	for _, c := range []struct{ in, code string }{
		{"www.site.test", "host_here"},
		{" WWW.SITE.TEST.:443 ", "host_here"},
		{"o.localhost", "host_taken"},
		{"O.Localhost:80", "host_taken"},
		{"Admin.Localhost", "host_admin"},
		{"admin.localhost.:443", "host_admin"},
		{"x.site.test:8080", "host_invalid"},
		{"https://x.site.test", "host_invalid"},
		{"x.site.test/path", "host_invalid"},
		{"a b.site.test", "host_invalid"},
		{"*.site.test", "host_invalid"},
		{"user@x.site.test", "host_invalid"},
		{"   ", "host_invalid"},
		{"x.site.test:", "host_invalid"},
		{"[::1]:443", "host_invalid"},
		{"admin.localhost..", "host_invalid"},
		{"x.site.test . ", "host_invalid"},
		{"a..b", "host_invalid"},
		{" .x.dev", "host_invalid"},
	} {
		rec := add(c.in)
		var p apiProblem
		json.Unmarshal(rec.Body.Bytes(), &p)
		if rec.Code != 422 || p.Code != c.code || len(p.Errors) != 1 || p.Errors[0].Location != "/host" ||
			strings.Contains(p.Errors[0].Message, `"`) {
			t.Errorf("add %q = %d %s, want 422 %s at /host without quotes", c.in, rec.Code, rec.Body, c.code)
		}
	}
	if changed != 4 {
		t.Errorf("site.changed after refusals = %d, want 4", changed)
	}
	want := "t.localhost* blog.site.test shop.site.test site.test www.site.test" // the primary first
	if got := hostsString(e.hostList(e.do("owner", "GET", path, nil), 200)); got != want {
		t.Errorf("hosts = %s, want %s", got, want)
	}
	if hs, _ := e.a.Sites().Hosts(ctx, e.s.ID); len(hs) != 5 {
		t.Errorf("stored hosts = %v", hs)
	}

	// Owners only; an unknown site is 404.
	for _, who := range []string{"editor", "nobody"} {
		if rec := e.do(who, "GET", path, nil); rec.Code != 403 {
			t.Errorf("%s GET hosts = %d", who, rec.Code)
		}
		if rec := e.do(who, "POST", path, map[string]string{"host": "z.site.test"}); rec.Code != 403 {
			t.Errorf("%s POST hosts = %d", who, rec.Code)
		}
	}
	if rec := e.do("owner", "GET", "/sites/99/hosts", nil); rec.Code != 404 {
		t.Errorf("unknown site = %d", rec.Code)
	}

	// The CLI: same normalising, same refusals.
	run := func(host string) error {
		return e.a.RunCommand(ctx, []string{"site", "host", "add", "--site", "1", "--host", host})
	}
	if err := run(" Api.Site.test.:443 "); err != nil {
		t.Fatal(err)
	}
	if s, err := e.a.Sites().ByHost(ctx, "api.site.test"); err != nil || s.ID != e.s.ID {
		t.Errorf("CLI host = %+v, %v", s, err)
	}
	for in, want := range map[string]error{
		"admin.localhost:443": site.ErrAdminHost,
		"o.localhost.":        site.ErrHostTaken,
		"x.site.test:8080":    site.ErrInvalidHost,
	} {
		if err := run(in); !errors.Is(err, want) {
			t.Errorf("CLI add %q: %v, want %v", in, err, want)
		}
	}
}

// Making a host primary moves the site to it: the other hosts answer 301 there. The primary and the last host
// cannot be removed.
func TestPrimaryChangeRedirects(t *testing.T) {
	e := newAdminEnv(t)
	path := fmt.Sprintf("/sites/%d/hosts", e.s.ID)
	e.hostList(e.do("owner", "POST", path, map[string]string{"host": "new.localhost"}), 201)
	if rec := get(e.a, "new.localhost", "/hello?x=1"); rec.Code != 301 || rec.Header().Get("Location") != "http://t.localhost/hello?x=1" {
		t.Fatalf("alias before = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := get(e.a, "t.localhost", "/hello"); rec.Code != 200 {
		t.Fatalf("primary before = %d", rec.Code)
	}

	changed := 0
	e.a.events.Subscribe(events.SiteChanged, 0, func(context.Context, events.Event) { changed++ })
	hs := e.hostList(e.do("owner", "PUT", path+"/primary", map[string]string{"host": " New.Localhost. "}), 200)
	if got := hostsString(hs); got != "new.localhost* t.localhost" {
		t.Errorf("after primary = %s", got)
	}
	if changed != 1 {
		t.Errorf("site.changed = %d, want 1", changed)
	}
	if rec := get(e.a, "t.localhost", "/hello?x=1"); rec.Code != 301 || rec.Header().Get("Location") != "http://new.localhost/hello?x=1" {
		t.Errorf("old host after = %d %q, want 301 to the new primary", rec.Code, rec.Header().Get("Location"))
	}
	if rec := get(e.a, "new.localhost", "/hello"); rec.Code != 200 {
		t.Errorf("new primary = %d", rec.Code)
	}

	// Another site's host or an unknown one cannot become primary.
	createSite(t, e.a, "o.localhost", "t")
	for _, h := range []string{"o.localhost", "nope.localhost"} {
		if rec := e.do("owner", "PUT", path+"/primary", map[string]string{"host": h}); rec.Code != 404 {
			t.Errorf("primary %s = %d %s, want 404", h, rec.Code, rec.Body)
		}
	}

	// The primary host stays; the old one goes.
	var p apiProblem
	rec := e.do("owner", "DELETE", path+"/new.localhost", nil)
	json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != 409 || p.Code != "host_primary" {
		t.Errorf("remove primary = %d %s, want 409 with the reason", rec.Code, rec.Body)
	}
	if rec := e.do("owner", "DELETE", path+"/o.localhost", nil); rec.Code != 404 {
		t.Errorf("remove another site's host = %d, want 404", rec.Code)
	}
	if rec := e.do("editor", "DELETE", path+"/t.localhost", nil); rec.Code != 403 {
		t.Errorf("editor remove = %d", rec.Code)
	}
	if got := hostsString(e.hostList(e.do("owner", "DELETE", path+"/T.Localhost", nil), 200)); got != "new.localhost*" {
		t.Errorf("after remove = %s", got)
	}
	if changed != 2 {
		t.Errorf("site.changed = %d, want 2", changed)
	}
	p = apiProblem{}
	rec = e.do("owner", "DELETE", path+"/new.localhost", nil)
	json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != 409 || p.Code != "host_last" {
		t.Errorf("remove last = %d %s, want 409 with the reason", rec.Code, rec.Body)
	}
	if rec := get(e.a, "t.localhost", "/hello"); rec.Code != 404 {
		t.Errorf("removed host = %d, want 404", rec.Code)
	}
	if rec := get(e.a, "admin.localhost", "/_tls/check?domain=t.localhost"); rec.Code != 404 {
		t.Errorf("TLS check removed host = %d, want 404", rec.Code)
	}
}

// TestSiteCreatePrefixAllFlag: the CLI picks the URL mode with --prefix-all; without it the site is unprefixed.
func TestSiteCreatePrefixAllFlag(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	err := e.a.RunCommand(ctx, []string{"site", "create", "--name", "a", "--host", "a.test", "--locale", "en", "--theme", "t", "--prefix-all"})
	if err != nil {
		t.Fatal(err)
	}
	err = e.a.RunCommand(ctx, []string{"site", "create", "--name", "b", "--host", "b.test", "--locale", "en", "--theme", "t"})
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]site.URLMode{"a.test": site.URLPrefixed, "b.test": site.URLUnprefixed} {
		s, err := e.a.Sites().ByHost(ctx, host)
		if err != nil || s.URLMode != want {
			t.Errorf("%s: mode %q, %v, want %q", host, s.URLMode, err, want)
		}
	}
}
