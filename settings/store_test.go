package settings

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

func newStore(t *testing.T) (*Store, site.Site, *bun.DB) {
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
	s, err := site.NewStore(b).Create(ctx, site.CreateInput{Name: "My site", Host: "a.localhost", DefaultLocale: "en", Theme: "t"})
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(b, nil), s, b
}

func getMap(t *testing.T, s *Store, siteID int64, grp string) map[string]any {
	t.Helper()
	raw, err := s.Get(context.Background(), siteID, grp)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSettingsDefaultsFromSchema(t *testing.T) {
	s, st, _ := newStore(t)
	g := getMap(t, s, st.ID, "general")
	if g["timeZone"] != "UTC" || g["name"] != "My site" {
		t.Errorf("general = %v, want timeZone UTC and the site's name", g)
	}
	if tl, ok := g["tagline"].(map[string]any); !ok || len(tl) != 0 {
		t.Errorf("tagline = %v, want {}", g["tagline"])
	}
	c := getMap(t, s, st.ID, "contact")
	if c["email"] != "" {
		t.Errorf("contact.email = %v, want empty", c["email"])
	}
	if p, ok := c["profiles"].([]any); !ok || len(p) != 0 {
		t.Errorf("contact.profiles = %v, want []", c["profiles"])
	}
	if a := getMap(t, s, st.ID, "analytics"); a["snippet"] != "" {
		t.Errorf("analytics = %v", a)
	}
	if _, err := s.Get(context.Background(), st.ID, "nope"); !errors.Is(err, ErrUnknownGroup) {
		t.Errorf("unknown group err = %v", err)
	}
}

func TestSettingsPutKeepsDefaultsForMissingFields(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	if err := s.Put(ctx, st.ID, "general", json.RawMessage(`{"tagline":{"en":"Hi"}}`), 0); err != nil {
		t.Fatal(err)
	}
	g := getMap(t, s, st.ID, "general")
	if g["timeZone"] != "UTC" || g["tagline"].(map[string]any)["en"] != "Hi" || g["name"] != "My site" {
		t.Errorf("general = %v", g)
	}
	// Another site has its own value.
	other, err := site.NewStore(s.db).Create(ctx, site.CreateInput{Name: "Other", Host: "b.localhost", DefaultLocale: "en", Theme: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if tl := getMap(t, s, other.ID, "general")["tagline"].(map[string]any); len(tl) != 0 {
		t.Errorf("other site tagline = %v", tl)
	}
}

func TestSettingsInstallationScopeIgnoresSite(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	err := s.Define(module.SettingsGroup{ID: "global", Label: "Global", Scope: module.ScopeInstallation, Owner: true,
		Schema: json.RawMessage(`{"type":"object","properties":{"k":{"type":"string","default":"d"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, st.ID, "global", json.RawMessage(`{"k":"v"}`), 0); err != nil {
		t.Fatal(err)
	}
	if got := getMap(t, s, 999, "global")["k"]; got != "v" {
		t.Errorf("value on another site id = %v, want v (one value per installation)", got)
	}
	var n int
	s.db.QueryRowContext(ctx, "SELECT count(*) FROM core_settings WHERE site_id = 0 AND grp = 'global'").Scan(&n)
	if n != 1 {
		t.Errorf("rows under site 0 = %d, want 1", n)
	}
}

// Define fills the default section next to the default scope, so Groups always carries it.
func TestSettingsDefineDefaultSection(t *testing.T) {
	s, _, _ := newStore(t)
	obj := json.RawMessage(`{"type":"object"}`)
	for _, g := range []module.SettingsGroup{
		{ID: "plain", Label: "Plain", Perm: PermSettings, Schema: obj},
		{ID: "global", Label: "Global", Scope: module.ScopeInstallation, Owner: true, Schema: obj},
		{ID: "found", Label: "Found", Perm: PermSettings, Section: module.SectionSiteSearch, Schema: obj},
	} {
		if err := s.Define(g); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{"general": module.SectionSiteGeneral, "contact": module.SectionSiteGeneral, "analytics": module.SectionSiteSearch,
		"plain": module.SectionSiteGeneral, "global": module.SectionWorkspace, "found": module.SectionSiteSearch}
	for _, g := range s.Groups() {
		if w, ok := want[g.ID]; ok && g.Section != w {
			t.Errorf("group %s section = %q, want %q", g.ID, g.Section, w)
		}
	}
}

func TestInstallationGroupMustBeOwnerOnly(t *testing.T) {
	s, _, _ := newStore(t)
	err := s.Define(module.SettingsGroup{ID: "global", Label: "Global", Scope: module.ScopeInstallation, Perm: PermSettings,
		Schema: json.RawMessage(`{"type":"object"}`)})
	if err == nil || !strings.Contains(err.Error(), "owner-only") {
		t.Errorf("err = %v, want an owner-only refusal", err)
	}
	if _, ok := s.Group("global"); ok {
		t.Error("the refused group was registered")
	}
}

func TestSettingsDefineErrors(t *testing.T) {
	s, _, _ := newStore(t)
	obj := json.RawMessage(`{"type":"object"}`)
	for name, g := range map[string]module.SettingsGroup{
		"duplicate":    {ID: "general", Label: "x", Schema: obj},
		"bad id":       {ID: "Bad.id", Label: "x", Schema: obj},
		"no label":     {ID: "ok", Schema: obj},
		"bad scope":    {ID: "ok", Label: "x", Scope: "galaxy", Schema: obj},
		"not json":     {ID: "ok", Label: "x", Schema: json.RawMessage(`{`)},
		"not object":   {ID: "ok", Label: "x", Schema: json.RawMessage(`{"type":"string"}`)},
		"bad keyword":  {ID: "ok", Label: "x", Schema: json.RawMessage(`{"type":"object","properties":{"a":{"type":"nonsense"}}}`)},
		"empty schema": {ID: "ok", Label: "x"},
	} {
		if err := s.Define(g); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestSettingsPutRefusesInvalid(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	cases := []struct {
		grp, body, pointer string
	}{
		{"general", `{"timeZone":"Mars/Base"}`, "/timeZone"},
		{"general", `{"timeZone":"Local"}`, "/timeZone"},
		{"general", `{"name":"   "}`, "/name"},
		{"general", `{"tagline":{"English":"x"}}`, "/tagline/English"},
		{"general", `{"unknown":1}`, ""},
		{"contact", `{"email":"nobody"}`, "/email"},
		{"contact", `{"profiles":[{"label":"x","url":"javascript:alert(1)"}]}`, "/profiles/0/url"},
		{"contact", `{"profiles":[{"label":"","url":"https://a.b"}]}`, "/profiles/0/label"},
		{"analytics", `{"snippet":` + `"` + strings.Repeat("x", 20001) + `"}`, "/snippet"},
		{"general", `[]`, ""},
		{"general", `not json`, ""},
	}
	for _, c := range cases {
		err := s.Put(ctx, st.ID, c.grp, json.RawMessage(c.body), 0)
		var vv module.ValidationError
		if !errors.As(err, &vv) {
			t.Errorf("%s %.40s: err = %v, want a ValidationError", c.grp, c.body, err)
			continue
		}
		found := false
		for _, f := range vv.Errors {
			if f.Pointer == c.pointer {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %.40s: errors %v lack pointer %q", c.grp, c.body, vv.Errors, c.pointer)
		}
	}
	if c := getMap(t, s, st.ID, "contact"); c["email"] != "" {
		t.Errorf("a refused value was stored: %v", c)
	}
}

func TestSettingsLimitsProfiles(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	item := `{"label":"L","url":"https://example.com/me"}`
	ok := `{"profiles":[` + strings.TrimSuffix(strings.Repeat(item+",", 20), ",") + `]}`
	if err := s.Put(ctx, st.ID, "contact", json.RawMessage(ok), 0); err != nil {
		t.Fatalf("20 profiles: %v", err)
	}
	over := `{"profiles":[` + strings.TrimSuffix(strings.Repeat(item+",", 21), ",") + `]}`
	if err := s.Put(ctx, st.ID, "contact", json.RawMessage(over), 0); err == nil {
		t.Error("21 profiles accepted")
	}
}

func TestSettingsProfilesKeepOrder(t *testing.T) {
	s, st, _ := newStore(t)
	body := `{"email":"a@b.co","profiles":[{"label":"B","url":"https://b.example"},{"label":"A","url":"https://a.example"}]}`
	if err := s.Put(context.Background(), st.ID, "contact", json.RawMessage(body), 0); err != nil {
		t.Fatal(err)
	}
	p := getMap(t, s, st.ID, "contact")["profiles"].([]any)
	if p[0].(map[string]any)["label"] != "B" || p[1].(map[string]any)["label"] != "A" {
		t.Errorf("profiles = %v, want the saved order", p)
	}
}

func TestGeneralNameWritesSite(t *testing.T) {
	s, st, b := newStore(t)
	ctx := context.Background()
	if err := s.Put(ctx, st.ID, "general", json.RawMessage(`{"name":"  Renamed  ","timeZone":"Europe/Kyiv"}`), 0); err != nil {
		t.Fatal(err)
	}
	got, err := site.NewStore(b).ByID(ctx, st.ID)
	if err != nil || got.Name != "Renamed" {
		t.Errorf("site = %+v, %v; want the name Renamed", got, err)
	}
	var stored string
	b.QueryRowContext(ctx, "SELECT value FROM core_settings WHERE site_id = ? AND grp = 'general'", st.ID).Scan(&stored)
	if strings.Contains(stored, "name") || !strings.Contains(stored, "Europe/Kyiv") {
		t.Errorf("stored value %q must not keep the name", stored)
	}
	if g := getMap(t, s, st.ID, "general"); g["name"] != "Renamed" || g["timeZone"] != "Europe/Kyiv" {
		t.Errorf("general = %v", g)
	}
	// Without a name the site keeps its own.
	if err := s.Put(ctx, st.ID, "general", json.RawMessage(`{"timeZone":"UTC"}`), 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := site.NewStore(b).ByID(ctx, st.ID); got.Name != "Renamed" {
		t.Errorf("name = %q after a save without a name", got.Name)
	}
	// An unknown site is refused and nothing is written.
	if err := s.Put(ctx, 999, "general", json.RawMessage(`{"name":"X"}`), 0); !errors.Is(err, site.ErrNotFound) {
		t.Errorf("unknown site err = %v", err)
	}
}

func TestSettingsPutRecordsWho(t *testing.T) {
	s, st, b := newStore(t)
	ctx := context.Background()
	b.ExecContext(ctx, "INSERT INTO core_users (id, email, password_hash, created_at) VALUES (7, 'u@x.y', 'x', '2026-01-01T00:00:00Z')")
	if err := s.Put(ctx, st.ID, "analytics", json.RawMessage(`{"snippet":"<script></script>"}`), 7); err != nil {
		t.Fatal(err)
	}
	var by int64
	var at string
	if err := b.QueryRowContext(ctx, "SELECT updated_by, updated_at FROM core_settings WHERE grp = 'analytics'").Scan(&by, &at); err != nil || by != 7 || len(at) != len("2006-01-02T15:04:05Z") {
		t.Errorf("updated_by = %d, updated_at = %q, err = %v", by, at, err)
	}
}

// A violation behind a $ref is reported at its field with the schema's words, not as a bare "validation failed".
func TestSettingsPutRefRefusedAtField(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	if err := s.Define(module.SettingsGroup{ID: "links", Label: "Links", Schema: json.RawMessage(`{"type":"object",
		"$defs":{"code":{"type":"string","minLength":3}},
		"properties":{"site":{"$ref":"#/$defs/code"},
			"items":{"type":"array","items":{"type":"object","properties":{"site":{"$ref":"#/$defs/code"}}}}}}`)}); err != nil {
		t.Fatal(err)
	}
	for body, pointer := range map[string]string{`{"site":"x"}`: "/site", `{"items":[{"site":"x"}]}`: "/items/0/site"} {
		err := s.Put(ctx, st.ID, "links", json.RawMessage(body), 0)
		var vv module.ValidationError
		if !errors.As(err, &vv) {
			t.Fatalf("%s: err = %v, want a ValidationError", body, err)
		}
		found := false
		for _, f := range vv.Errors {
			if f.Pointer == pointer && f.Message != "" && !strings.Contains(f.Message, "validation failed") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: errors %+v lack a worded error at %q", body, vv.Errors, pointer)
		}
	}
}

// general.editorListItems: how many list items the editor shows under a closed block card (0 = all), 5 by default.
func TestGeneralEditorListItems(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	if g := getMap(t, s, st.ID, "general"); g["editorListItems"] != float64(5) {
		t.Errorf("editorListItems = %v, want 5", g["editorListItems"])
	}
	err := s.Put(ctx, st.ID, "general", json.RawMessage(`{"editorListItems":51}`), 0)
	var vv module.ValidationError
	if !errors.As(err, &vv) || len(vv.Errors) == 0 || vv.Errors[0].Pointer != "/editorListItems" {
		t.Errorf("51: err = %v, want a ValidationError at /editorListItems", err)
	}
	for _, n := range []int{0, 12} {
		body := fmt.Sprintf(`{"editorListItems":%d}`, n)
		if err := s.Put(ctx, st.ID, "general", json.RawMessage(body), 0); err != nil {
			t.Errorf("%d: %v", n, err)
		}
	}
}

func TestGeneralTelegramChatID(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	if g := getMap(t, s, st.ID, "general"); g["telegramChatId"] != "" {
		t.Errorf("default telegramChatId = %v, want empty", g["telegramChatId"])
	}
	for _, bad := range []string{"not-a-chat", "@ab", "123 abc"} {
		body := fmt.Sprintf(`{"telegramChatId":%q}`, bad)
		err := s.Put(ctx, st.ID, "general", json.RawMessage(body), 0)
		var vv module.ValidationError
		if !errors.As(err, &vv) || len(vv.Errors) == 0 || vv.Errors[0].Pointer != "/telegramChatId" {
			t.Errorf("%q: err = %v, want ValidationError at /telegramChatId", bad, err)
		}
	}
	for _, good := range []string{"", "42", "-1001234567890", "@editorial_chat", " @editorial_chat "} {
		body := fmt.Sprintf(`{"telegramChatId":%q}`, good)
		if err := s.Put(ctx, st.ID, "general", json.RawMessage(body), 0); err != nil {
			t.Errorf("%q: unexpected err = %v", good, err)
		}
	}
}

// A field hidden by its condition does not refuse a value, and what it holds is kept.
func TestSettingsPutHiddenField(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	if err := s.Define(module.SettingsGroup{ID: "push", Label: "Push", Schema: json.RawMessage(`{"type":"object","required":["key"],
		"properties":{"mode":{"type":"string","enum":["off","on"],"default":"off"},
			"key":{"type":"string","minLength":3,"x-openholm-visible-when":{"field":"mode","equals":"on"}}}}`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, st.ID, "push", json.RawMessage(`{}`), 0); err != nil {
		t.Errorf("hidden and missing: %v", err)
	}
	var vv module.ValidationError
	if err := s.Put(ctx, st.ID, "push", json.RawMessage(`{"mode":"on"}`), 0); !errors.As(err, &vv) {
		t.Errorf("visible and missing: err = %v, want a ValidationError", err)
	}
	if err := s.Put(ctx, st.ID, "push", json.RawMessage(`{"mode":"off","key":"k"}`), 0); err != nil {
		t.Errorf("hidden and too short: %v", err)
	}
	if got := getMap(t, s, st.ID, "push")["key"]; got != "k" {
		t.Errorf("stored key = %v, want k", got)
	}
}

func TestSettingsGroupCheck(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	err := s.Define(module.SettingsGroup{
		ID: "t", Label: "T", Perm: PermSettings,
		Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"a":{"type":"string","default":""}}}`),
		Check: func(v map[string]any) []module.FieldError {
			if v["a"] == "x" {
				return []module.FieldError{{Pointer: "/a", Message: "no x"}}
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Put(ctx, st.ID, "t", json.RawMessage(`{"a":"x"}`), 0)
	var vv module.ValidationError
	if !errors.As(err, &vv) || len(vv.Errors) != 1 || vv.Errors[0].Pointer != "/a" || vv.Errors[0].Message != "no x" {
		t.Fatalf("Put x: err = %v, want the group's check error at /a", err)
	}
	if err := s.Put(ctx, st.ID, "t", json.RawMessage(`{"a":"y"}`), 0); err != nil {
		t.Fatalf("Put y: %v", err)
	}
	if got := getMap(t, s, st.ID, "t")["a"]; got != "y" {
		t.Errorf("a = %v, want y", got)
	}
}

func TestBrandingDefaults(t *testing.T) {
	s, st, _ := newStore(t)
	want := `{"accent":"","accentDark":"","logoHasName":false,"name":"","signInNote":""}`
	raw, err := s.Get(context.Background(), st.ID, "branding")
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != want {
		t.Errorf("branding = %s, want %s (no image keys)", raw, want)
	}
	g, _ := s.Group("branding")
	if g.Scope != module.ScopeInstallation || !g.Owner || g.Section != module.SectionWorkspace || g.Order != 50 {
		t.Errorf("branding group = %+v", g)
	}
	if err := s.Put(context.Background(), st.ID, "branding", json.RawMessage(`{"name":"Acme"}`), 0); err != nil {
		t.Fatal(err)
	}
	if got := getMap(t, s, 999, "branding")["name"]; got != "Acme" {
		t.Errorf("name on another site id = %v, want Acme (one row for the installation)", got)
	}
	site, _ := s.Group("site_branding")
	if site.Scope == module.ScopeInstallation || !site.Owner || site.Section != module.SectionSiteLook || site.Order != 30 {
		t.Errorf("site_branding group = %+v", site)
	}
}

func TestBrandingCheck(t *testing.T) {
	s, st, _ := newStore(t)
	ctx := context.Background()
	bigPNG := "data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, 104000))
	webp := "data:image/webp;base64," + base64.StdEncoding.EncodeToString([]byte("RIFF....WEBPVP8 "))
	svg := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	tooDark := "This colour is too dark for the dark theme: it needs 4.5:1 against the background"
	for _, tc := range []struct {
		grp, value, pointer, message string // pointer "" = accepted
	}{
		{"branding", `{"logo":{"data":"` + bigPNG + `"}}`, "/logo", "over the limit"},
		{"branding", `{"favicon":{"data":"` + webp + `"}}`, "/favicon", "PNG or SVG"},
		{"branding", `{"logo":{"data":"` + svg + `"},"favicon":{"data":"` + svg + `"}}`, "", ""},
		{"branding", `{"accentDark":"#1d3557"}`, "/accentDark", tooDark},
		{"site_branding", `{"accentDark":"#1d3557"}`, "/accentDark", tooDark},
		{"branding", `{"accent":"#ffd600"}`, "", ""},
		{"branding", `{"accent":"#ffd600","accentDark":"#8ecae6"}`, "", ""},
		{"branding", `{"accent":"#fff"}`, "/accent", ""},
		{"branding", `{"accentDark":"red"}`, "/accentDark", ""},
		{"site_branding", `{"accent":"#fff"}`, "/accent", ""},
		{"branding", `{"name":"` + strings.Repeat("x", 41) + `"}`, "/name", ""},
		{"branding", `{"name":"` + strings.Repeat("x", 40) + `"}`, "", ""},
		{"branding", `{"signInNote":"` + strings.Repeat("x", 201) + `"}`, "/signInNote", ""},
		{"site_branding", `{"logo":{"id":"0123456789ab"},"accent":"#0a6f78"}`, "", ""},
	} {
		err := s.Put(ctx, st.ID, tc.grp, json.RawMessage(tc.value), 0)
		var vv module.ValidationError
		switch {
		case tc.pointer == "" && err != nil:
			t.Errorf("%s %.60s: %v, want saved", tc.grp, tc.value, err)
		case tc.pointer != "" && (!errors.As(err, &vv) || len(vv.Errors) == 0 || vv.Errors[0].Pointer != tc.pointer):
			t.Errorf("%s %.60s: err = %v, want a refusal at %s", tc.grp, tc.value, err, tc.pointer)
		case tc.pointer != "" && !strings.Contains(vv.Errors[0].Message, tc.message):
			t.Errorf("%s %.60s: message %q, want %q", tc.grp, tc.value, vv.Errors[0].Message, tc.message)
		}
	}
}
