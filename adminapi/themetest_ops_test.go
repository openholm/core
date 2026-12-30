package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"openholm.com/core/auth"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// themeTestEnv is the API with the themes "default", "b" (with settings) and "c"; the theme test funcs answer err.
type themeTestEnv struct {
	*env
	s     site.Site
	owner *http.Cookie
	err   error
}

func newThemeTestEnv(t *testing.T) *themeTestEnv {
	t.Helper()
	x := &themeTestEnv{}
	perms := append(slices.Clone(testPerms), module.Permission{ID: PermThemes, Label: "Themes", Group: "Site"},
		module.Permission{ID: PermModules, Label: "Modules", Group: "Site"})
	x.env = newEnvWith(t, "admin.example", perms, func(d *Deps) {
		d.Themes = func() []theme.Manifest {
			return []theme.Manifest{{ID: "b", Name: "Bee"}, {ID: "c"}, {ID: "default", Name: "Default"}}
		}
		d.SaveThemeTest = func(context.Context, int64, string, []site.Arm, int64) error { return x.err }
		d.StartThemeTest = func(context.Context, int64, []string, int64) error { return x.err }
		d.StopThemeTest = func(context.Context, int64, string, int64) error { return x.err }
		d.DeleteThemeTest = func(context.Context, int64) error { return x.err }
		d.SwitchTheme = func(context.Context, int64, string, []string, int64) error { return x.err }
	})
	if err := x.settings.Define(module.SettingsGroup{ID: theme.SettingsGroup("b"), Label: "Bee", Perm: PermThemes,
		Schema: json.RawMessage(`{"type":"object","properties":{"accent":{"type":"string","default":"#112233"}}}`)}); err != nil {
		t.Fatal(err)
	}
	x.s = x.site("t.example")
	x.user("owner@example.test", true)
	x.owner = x.signIn("owner@example.test", goodPw)
	return x
}

// path is p under the site.
func (x *themeTestEnv) path(p string) string { return "/sites/1" + p }

var themeTestWrites = []struct {
	method, path string
	body         any
}{
	{"PUT", "/theme/test", map[string]any{"name": "x", "arms": []site.Arm{{Theme: "b", Share: 10}}}},
	{"POST", "/theme/test/start", map[string]any{}},
	{"POST", "/theme/test/stop", map[string]any{"theme": "b"}},
	{"DELETE", "/theme/test", nil},
}

func TestThemeTestRights(t *testing.T) {
	x := newThemeTestEnv(t)
	editor := x.user("editor@example.test", false)
	x.grant(editor, x.s, "editor")
	cookie := x.signIn("editor@example.test", goodPw)
	u, err := x.auth.UserByEmail(context.Background(), "owner@example.test")
	if err != nil {
		t.Fatal(err)
	}
	_, secret, err := x.auth.CreateAccessToken(context.Background(), auth.NewAccessToken{
		UserID: u.ID, Name: "agent", AllSites: true, MaySettings: true, MayPublish: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range themeTestWrites {
		wantProblem(t, x.do(w.method, x.path(w.path), w.body, withCookie(cookie)), 403, "forbidden")
		wantProblem(t, x.do(w.method, x.path(w.path), w.body, withHeader("Authorization", "Bearer "+secret)),
			403, "token_forbidden")
	}
}

func TestThemeTestRefusals(t *testing.T) {
	x := newThemeTestEnv(t)
	call := func(i int) (int, prob) {
		t.Helper()
		w := themeTestWrites[i]
		rec := x.do(w.method, x.path(w.path), w.body, withCookie(x.owner))
		var p prob
		if rec.Code >= 300 {
			decode(t, rec, &p)
		}
		return rec.Code, p
	}
	const save, start, stop, del = 0, 1, 2, 3
	for _, c := range []struct {
		name   string
		op     int
		err    error
		status int
		code   string
		at     string
	}{
		{"save invalid", save, module.ValidationError{Errors: []module.FieldError{{Pointer: "/arms/0/share", Message: "x"}}},
			422, "invalid_test", "/arms/0/share"},
		{"save running", save, site.ErrTestRunning, 409, "test_running", ""},
		{"start no test", start, site.ErrNoTest, 409, "no_test", ""},
		{"start running", start, site.ErrTestRunning, 409, "test_running", ""},
		{"start modules off", start, &ModulesOffError{Modules: []string{"seo"}}, 422, "modules_off", ""},
		{"start not needed", start, &NotNeededError{Modules: []string{"seo"}}, 422, "modules_not_needed", "/enableModules"},
		{"stop theme", stop, site.ErrUnknownTheme, 422, "invalid_theme", "/theme"},
		{"stop no test", stop, site.ErrNoTest, 409, "no_test", ""},
		{"delete running", del, site.ErrTestRunning, 409, "test_running", ""},
	} {
		x.err = c.err
		status, p := call(c.op)
		if status != c.status || p.Code != c.code {
			t.Errorf("%s: %d %q, want %d %q", c.name, status, p.Code, c.status, c.code)
		}
		if c.at != "" {
			wantLocation(t, p, c.at)
		}
	}
	x.err = nil
	for i, want := range []int{200, 200, 200, 204} {
		if status, p := call(i); status != want {
			t.Errorf("write %d = %d %q, want %d", i, status, p.Code, want)
		}
	}

	x.err = site.ErrTestRunning
	wantProblem(t, x.do("PUT", x.path("/theme"), map[string]any{"theme": "b"}, withCookie(x.owner)), 409, "test_running")

	// Switching modules on at the start needs modules.manage too.
	x.err = nil
	designer := x.user("designer@example.test", false)
	role, err := x.auth.CreateRole(context.Background(), "Designer", []string{PermThemes})
	if err != nil {
		t.Fatal(err)
	}
	if err := x.auth.SetSiteRole(context.Background(), designer.ID, x.s.ID, &role.ID); err != nil {
		t.Fatal(err)
	}
	cookie := x.signIn("designer@example.test", goodPw)
	wantProblem(t, x.do("POST", x.path("/theme/test/start"), map[string]any{"enableModules": []string{"seo"}},
		withCookie(cookie)), 403, "forbidden")
}

func TestThemeTestInThemeState(t *testing.T) {
	x := newThemeTestEnv(t)
	ctx := context.Background()
	get := func() (out ThemeState, raw map[string]any) {
		t.Helper()
		rec := x.do("GET", x.path("/theme"), nil, withCookie(x.owner))
		if rec.Code != http.StatusOK {
			t.Fatalf("theme-get = %d %s", rec.Code, rec.Body)
		}
		decode(t, rec, &out)
		decode(t, rec, &raw)
		return out, raw
	}
	out, raw := get()
	if v, ok := raw["test"]; !ok || v != nil || out.TestSettings == nil || len(out.TestSettings) != 0 {
		t.Errorf("without a test: test = %v, testSettings = %v", raw["test"], out.TestSettings)
	}
	arms := []site.Arm{{Theme: "b", Share: 30}, {Theme: "gone", Share: 5}}
	if err := x.sites.SaveTest(ctx, x.s.ID, "autumn", arms, 0); err != nil {
		t.Fatal(err)
	}
	out, _ = get()
	want := []ThemeTestArmOut{{Theme: "b", Name: "Bee", Share: 30}, {Theme: "gone", Name: "gone", Share: 5}}
	if test := out.Test; test == nil || test.Name != "autumn" || test.Running || test.StartedAt != "" ||
		!slices.Equal(test.Arms, want) || !slices.Equal(test.NotInBuild, []string{"gone"}) {
		t.Errorf("draft = %+v", out.Test)
	}
	// Only the theme with settings has a group.
	if g := out.TestSettings; len(g) != 1 || g[0].ID != theme.SettingsGroup("b") || g[0].Label != "Bee" ||
		!strings.Contains(string(g[0].Value), "#112233") {
		t.Errorf("testSettings = %+v", g)
	}
	at := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)
	if err := x.sites.StartTest(ctx, x.s.ID, at, 0); err != nil {
		t.Fatal(err)
	}
	out, _ = get()
	if test := out.Test; test == nil || !test.Running || test.StartedAt != "2026-12-01T10:30:00Z" {
		t.Errorf("running = %+v", out.Test)
	}
}
