package adminapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"openholm.com/core/auth"
	"openholm.com/core/module"
	"openholm.com/core/settings"
	"openholm.com/core/site"
)

type settingsEnv struct {
	*env
	s1      site.Site
	store   *settings.Store
	owner   *http.Cookie
	admin   *http.Cookie
	editor  *http.Cookie
	nobody  *http.Cookie
	siteURL string
	events  *eventLog
}

func newSettingsEnv(t *testing.T) *settingsEnv { return newSettingsEnvWith(t) }

// newSettingsEnvWith is newSettingsEnv with more registered permissions.
func newSettingsEnvWith(t *testing.T, more ...module.Permission) *settingsEnv {
	t.Helper()
	perms := append([]module.Permission{{ID: settings.PermSettings, Label: "Change the site settings", Group: "Site"}}, testPerms...)
	perms = append(perms, more...)
	log := &eventLog{}
	e := newEnvWith(t, "admin.x", perms, func(d *Deps) { d.Events = log.bus() })
	s := &settingsEnv{env: e, s1: e.site("one.localhost"), store: e.settings, events: log}
	e.user("owner@site.test", true)
	e.grant(e.user("admin@site.test", false), s.s1, "admin")
	e.grant(e.user("editor@site.test", false), s.s1, "editor")
	e.user("nobody@site.test", false)
	s.owner, s.admin = e.signIn("owner@site.test", goodPw), e.signIn("admin@site.test", goodPw)
	s.editor, s.nobody = e.signIn("editor@site.test", goodPw), e.signIn("nobody@site.test", goodPw)
	s.siteURL = fmt.Sprintf("/sites/%d/settings", s.s1.ID)
	return s
}

type groupRow struct {
	ID, Label, Scope string
	Schema, Value    json.RawMessage
}

func (s *settingsEnv) list(c *http.Cookie) []groupRow {
	s.t.Helper()
	rec := s.do("GET", s.siteURL, nil, withCookie(c))
	if rec.Code != 200 {
		s.t.Fatalf("GET settings = %d %s", rec.Code, rec.Body)
	}
	var rows []groupRow
	decode(s.t, rec, &rows)
	return rows
}

func ids(rows []groupRow) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return strings.Join(out, ",")
}

func TestSettingsListByPermission(t *testing.T) {
	s := newSettingsEnv(t)
	if got := ids(s.list(s.owner)); got != "general,contact,analytics,site_branding,branding" {
		t.Errorf("owner groups = %s", got)
	}
	if got := ids(s.list(s.admin)); got != "general,contact" {
		t.Errorf("admin groups = %s, want no analytics", got)
	}
	if got := ids(s.list(s.editor)); got != "" {
		t.Errorf("editor groups = %s, want none", got)
	}
	// A person with no role on the site is refused, as is an anonymous call.
	wantProblem(t, s.do("GET", s.siteURL, nil, withCookie(s.nobody)), 403, "forbidden")
	wantProblem(t, s.do("GET", s.siteURL, nil), 401, "unauthenticated")
	wantProblem(t, s.do("GET", "/sites/99/settings", nil, withCookie(s.owner)), 404, "not_found")

	g := s.list(s.admin)[0]
	var schema struct {
		Description string `json:"description"`
		Properties  map[string]struct{ Title, Description string }
	}
	if err := json.Unmarshal(g.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	if g.Label != "General" || g.Scope != "site" || schema.Properties["name"].Title != "Site name" ||
		!strings.HasPrefix(schema.Properties["tagline"].Title, "Tagline") || !strings.Contains(schema.Description, "no drafts") {
		t.Errorf("general = %+v schema = %+v", g, schema)
	}
	var v map[string]any
	json.Unmarshal(g.Value, &v)
	if v["name"] != s.s1.Name || v["timeZone"] != "UTC" {
		t.Errorf("general value = %v", v)
	}
}

func TestSettingsPutAndReadBack(t *testing.T) {
	s := newSettingsEnv(t)
	rec := s.do("PUT", s.siteURL+"/contact", `{"email":"me@site.test","profiles":[{"label":"GitHub","url":"https://github.com/x"}]}`, withCookie(s.admin))
	if rec.Code != 200 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	var g groupRow
	decode(t, rec, &g)
	if g.ID != "contact" || !strings.Contains(string(g.Value), "me@site.test") {
		t.Errorf("answer = %+v", g)
	}
	for _, r := range s.list(s.admin) {
		if r.ID == "contact" && !strings.Contains(string(r.Value), "GitHub") {
			t.Errorf("list value = %s", r.Value)
		}
	}
	wantProblem(t, s.do("PUT", s.siteURL+"/nope", `{}`, withCookie(s.admin)), 404, "not_found")
	wantProblem(t, s.do("PUT", s.siteURL+"/contact", `{}`, withCookie(s.editor)), 403, "forbidden")
	wantProblem(t, s.do("PUT", s.siteURL+"/contact", `{}`, withCookie(s.nobody)), 403, "forbidden")
	wantProblem(t, s.do("PUT", s.siteURL+"/contact", `{}`, withCookie(s.admin), noOpenholm), 403, "csrf")
}

func TestSettingsValidation422(t *testing.T) {
	s := newSettingsEnv(t)
	p := wantProblem(t, s.do("PUT", s.siteURL+"/contact",
		`{"email":"nobody","profiles":[{"label":"x","url":"ftp://x"}]}`, withCookie(s.admin)), 422, "invalid_settings")
	wantLocation(t, p, "/email")
	wantLocation(t, p, "/profiles/0/url")
	p = wantProblem(t, s.do("PUT", s.siteURL+"/general", `{"timeZone":"Mars/Base"}`, withCookie(s.admin)), 422, "invalid_settings")
	wantLocation(t, p, "/timeZone")
	wantProblem(t, s.do("PUT", s.siteURL+"/general", `{"name":""}`, withCookie(s.admin)), 422, "invalid_settings")
	// Nothing was saved.
	v, _ := s.store.Get(context.Background(), s.s1.ID, "contact")
	if strings.Contains(string(v), "nobody") {
		t.Errorf("refused value saved: %s", v)
	}
}

func TestAnalyticsOwnerOnly(t *testing.T) {
	s := newSettingsEnv(t)
	body := `{"snippet":"<script defer src=\"https://stats.example/a.js\"></script>"}`
	wantProblem(t, s.do("PUT", s.siteURL+"/analytics", body, withCookie(s.admin)), 403, "forbidden")
	wantProblem(t, s.do("PUT", s.siteURL+"/analytics", body, withCookie(s.editor)), 403, "forbidden")
	if v, _ := s.store.Get(context.Background(), s.s1.ID, "analytics"); strings.Contains(string(v), "stats.example") {
		t.Fatalf("a non-owner saved the snippet: %s", v)
	}
	if rec := s.do("PUT", s.siteURL+"/analytics", body, withCookie(s.owner)); rec.Code != 200 {
		t.Fatalf("owner PUT = %d %s", rec.Code, rec.Body)
	}
	if v, _ := s.store.Get(context.Background(), s.s1.ID, "analytics"); !strings.Contains(string(v), "stats.example") {
		t.Errorf("snippet = %s", v)
	}
}

func TestGeneralNameWritesSiteViaAPI(t *testing.T) {
	s := newSettingsEnv(t)
	if rec := s.do("PUT", s.siteURL+"/general", `{"name":"Site","timeZone":"Europe/Kyiv","tagline":{"en":"Hi","uk":"Привіт"}}`, withCookie(s.admin)); rec.Code != 200 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	got, err := s.sites.ByID(context.Background(), s.s1.ID)
	if err != nil || got.Name != "Site" {
		t.Errorf("site = %+v, %v", got, err)
	}
}

func TestInstallationGroupsAreOwnerOnly(t *testing.T) {
	s := newSettingsEnv(t)
	err := s.store.Define(module.SettingsGroup{ID: "global", Label: "Global", Scope: module.ScopeInstallation, Owner: true,
		Perm: settings.PermSettings, Schema: json.RawMessage(`{"type":"object","properties":{"k":{"type":"string"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(s.list(s.admin)); strings.Contains(got, "global") {
		t.Errorf("admin sees the installation group: %s", got)
	}
	if got := ids(s.list(s.owner)); !strings.Contains(got, "global") {
		t.Errorf("owner groups = %s", got)
	}
	wantProblem(t, s.do("PUT", s.siteURL+"/global", `{"k":"v"}`, withCookie(s.admin)), 403, "forbidden")
	if rec := s.do("PUT", s.siteURL+"/global", `{"k":"v"}`, withCookie(s.owner)); rec.Code != 200 {
		t.Errorf("owner PUT = %d %s", rec.Code, rec.Body)
	}
}

// The rule holds even for a group that slipped in with a Perm and no Owner flag.
func TestCanEditSettingsInstallationScope(t *testing.T) {
	s := newSettingsEnv(t)
	g := module.SettingsGroup{ID: "g", Scope: module.ScopeInstallation, Perm: settings.PermSettings}
	d := Deps{Authz: auth.NewRoleAuthorizer(s.auth, func() []string { return []string{settings.PermSettings} })}
	adminUser, _ := s.auth.UserByEmail(context.Background(), "admin@site.test")
	if ok, err := canEditSettings(context.Background(), d, adminUser, s.s1.ID, g); err != nil || ok {
		t.Errorf("site admin may edit an installation group: %v, %v", ok, err)
	}
	ownerUser, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	if ok, _ := canEditSettings(context.Background(), d, ownerUser, s.s1.ID, g); !ok {
		t.Error("owner may not edit an installation group")
	}
}

// TestTokenSkipsOwnerOnlyGroups: a token never sees or saves an owner-only or installation group, though its owner
// does by session.
func TestTokenSkipsOwnerOnlyGroups(t *testing.T) {
	s := newSettingsEnv(t)
	err := s.store.Define(module.SettingsGroup{ID: "global", Label: "Global", Scope: module.ScopeInstallation, Owner: true,
		Perm: settings.PermSettings, Schema: json.RawMessage(`{"type":"object","properties":{"k":{"type":"string"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	tok := s.bearerOf(owner, true)

	rec := s.do("GET", s.siteURL, nil, tok)
	if rec.Code != 200 {
		t.Fatalf("token GET = %d %s", rec.Code, rec.Body)
	}
	var rows []groupRow
	decode(t, rec, &rows)
	if got := ids(rows); got != "general,contact" {
		t.Errorf("token groups = %s, want no analytics or global", got)
	}
	if got := ids(s.list(s.owner)); got != "global,general,contact,analytics,site_branding,branding" {
		t.Errorf("session groups = %s", got)
	}

	for group, body := range map[string]string{"analytics": `{"snippet":"<script src=\"https://stats.example/a.js\"></script>"}`, "global": `{"k":"v"}`} {
		rec := s.do("PUT", s.siteURL+"/"+group, body, tok)
		wantProblem(t, rec, 403, "token_forbidden")
		if !strings.Contains(rec.Body.String(), "owner-only settings are not open to tokens") {
			t.Errorf("%s message: %s", group, rec.Body)
		}
		if v, _ := s.store.Get(context.Background(), s.s1.ID, group); strings.Contains(string(v), "stats.example") || strings.Contains(string(v), `"v"`) {
			t.Errorf("token saved %s: %s", group, v)
		}
		if rec := s.do("PUT", s.siteURL+"/"+group, body, withCookie(s.owner)); rec.Code != 200 {
			t.Errorf("owner session PUT %s = %d %s", group, rec.Code, rec.Body)
		}
	}
}

// TestSettingsPutRecordsToken: updated_by_token is the token behind the write, NULL for a session.
func TestSettingsPutRecordsToken(t *testing.T) {
	s := newSettingsEnv(t)
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	tok, secret, err := s.auth.CreateAccessToken(context.Background(),
		auth.NewAccessToken{UserID: owner.ID, Name: "w", AllSites: true, MaySettings: true})
	if err != nil {
		t.Fatal(err)
	}
	by := func() (user, token sql.NullInt64) {
		err := s.db.QueryRow(`SELECT updated_by, updated_by_token FROM core_settings WHERE site_id = ? AND grp = 'contact'`, s.s1.ID).Scan(&user, &token)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	body := `{"profiles":[]}`
	if rec := s.do("PUT", s.siteURL+"/contact", body, withHeader("Authorization", "Bearer "+secret)); rec.Code != 200 {
		t.Fatalf("token PUT = %d %s", rec.Code, rec.Body)
	}
	if u, k := by(); u.Int64 != owner.ID || !k.Valid || k.Int64 != tok.ID {
		t.Errorf("after token: updated_by = %v, updated_by_token = %v, want %d and %d", u, k, owner.ID, tok.ID)
	}
	if rec := s.do("PUT", s.siteURL+"/contact", body, withCookie(s.owner)); rec.Code != 200 {
		t.Fatalf("session PUT = %d %s", rec.Code, rec.Body)
	}
	if u, k := by(); u.Int64 != owner.ID || k.Valid {
		t.Errorf("after session: updated_by = %v, updated_by_token = %v, want token NULL", u, k)
	}
}

// TestContactEmailNotForTokens: a token may not change contact.email (a form added later copies it into its
// recipients); omitting it keeps the stored value, the same value passes, a session changes it freely.
func TestContactEmailNotForTokens(t *testing.T) {
	s := newSettingsEnv(t)
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	tok := s.bearerOf(owner, true)
	email := func() string {
		v, err := s.store.Get(context.Background(), s.s1.ID, "contact")
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Email    string            `json:"email"`
			Profiles []json.RawMessage `json:"profiles"`
		}
		if err := json.Unmarshal(v, &c); err != nil {
			t.Fatal(err)
		}
		return c.Email
	}
	url := s.siteURL + "/contact"

	if rec := s.do("PUT", url, `{"email":"owner@site.test"}`, withCookie(s.owner)); rec.Code != 200 {
		t.Fatalf("session set = %d %s", rec.Code, rec.Body)
	}
	rec := s.do("PUT", url, `{"email":"thief@x.test"}`, tok)
	wantProblem(t, rec, 403, "token_forbidden")
	if !strings.Contains(rec.Body.String(), "contact.email can only be changed in the admin") {
		t.Errorf("message: %s", rec.Body)
	}
	if got := email(); got != "owner@site.test" {
		t.Errorf("after refused change email = %q", got)
	}

	if rec := s.do("PUT", url, `{"profiles":[{"label":"Site","url":"https://site.test"}]}`, tok); rec.Code != 200 {
		t.Fatalf("token omitting email = %d %s", rec.Code, rec.Body)
	}
	if got := email(); got != "owner@site.test" {
		t.Errorf("omitted email not kept: %q", got)
	}
	if rec := s.do("PUT", url, `{"email":" owner@site.test ","profiles":[]}`, tok); rec.Code != 200 {
		t.Errorf("token with the same email = %d %s", rec.Code, rec.Body)
	}

	if rec := s.do("PUT", url, `{"email":"new@site.test"}`, withCookie(s.owner)); rec.Code != 200 {
		t.Fatalf("session change = %d %s", rec.Code, rec.Body)
	}
	if got := email(); got != "new@site.test" {
		t.Errorf("session change email = %q", got)
	}
}

func TestGeneralTelegramChatIDNotForTokens(t *testing.T) {
	s := newSettingsEnv(t)
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	tok := s.bearerOf(owner, true)
	chatID := func() string {
		v, err := s.store.Get(context.Background(), s.s1.ID, "general")
		if err != nil {
			t.Fatal(err)
		}
		var g struct {
			TelegramChatID string `json:"telegramChatId"`
		}
		if err := json.Unmarshal(v, &g); err != nil {
			t.Fatal(err)
		}
		return g.TelegramChatID
	}
	url := s.siteURL + "/general"

	if rec := s.do("PUT", url, `{"name":"One","telegramChatId":"-100123"}`, withCookie(s.owner)); rec.Code != 200 {
		t.Fatalf("session set = %d %s", rec.Code, rec.Body)
	}
	rec := s.do("PUT", url, `{"name":"One","telegramChatId":"@attacker"}`, tok)
	wantProblem(t, rec, 403, "token_forbidden")
	if !strings.Contains(rec.Body.String(), "general.telegramChatId can only be changed in the admin") {
		t.Errorf("message: %s", rec.Body)
	}
	if got := chatID(); got != "-100123" {
		t.Errorf("after refused change telegramChatId = %q", got)
	}

	if rec := s.do("PUT", url, `{"name":"Renamed"}`, tok); rec.Code != 200 {
		t.Fatalf("token omitting telegramChatId = %d %s", rec.Code, rec.Body)
	}
	if got := chatID(); got != "-100123" {
		t.Errorf("omitted telegramChatId not kept: %q", got)
	}
	if rec := s.do("PUT", url, `{"name":"Renamed","telegramChatId":" -100123 "}`, tok); rec.Code != 200 {
		t.Errorf("token with same telegramChatId = %d %s", rec.Code, rec.Body)
	}

	if rec := s.do("PUT", url, `{"name":"Renamed","telegramChatId":"@newsdesk"}`, withCookie(s.owner)); rec.Code != 200 {
		t.Fatalf("session change = %d %s", rec.Code, rec.Body)
	}
	if got := chatID(); got != "@newsdesk" {
		t.Errorf("session change telegramChatId = %q", got)
	}
}
