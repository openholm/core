package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"openholm.com/core/adminapi"
	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// testParts are switchParts with the themes "b" and "c" besides "sample" (which needs seo).
func testParts(t *testing.T) []module.Module {
	return append(switchParts(t), testTheme(t, "b", nil), testTheme(t, "c", nil))
}

// testOf reads the test of the site; nil without one.
func (e *adminEnv) testOf(siteID int64) *site.ThemeTest {
	e.t.Helper()
	s, err := e.a.sites.ByID(context.Background(), siteID)
	if err != nil {
		e.t.Fatal(err)
	}
	return s.Test
}

// running saves and starts a test of the site with one arm per theme, 10 percent each.
func (e *adminEnv) running(siteID int64, name string, themes ...string) {
	e.t.Helper()
	ctx := context.Background()
	var arms []site.Arm
	for _, th := range themes {
		arms = append(arms, site.Arm{Theme: th, Share: 10})
	}
	if err := e.a.SaveThemeTest(ctx, siteID, name, arms, 0); err != nil {
		e.t.Fatal(err)
	}
	if err := e.a.StartThemeTest(ctx, siteID, nil, 0); err != nil {
		e.t.Fatal(err)
	}
}

func (e *adminEnv) storedTheme(siteID int64) string {
	e.t.Helper()
	return e.theme(siteID).Current.ID
}

func TestSaveThemeTestRules(t *testing.T) {
	e := newAdminEnv(t, testParts(t)...)
	ctx := context.Background()
	arm := func(theme string, share int) site.Arm { return site.Arm{Theme: theme, Share: share} }
	one := []site.Arm{arm("b", 10)}
	for _, c := range []struct {
		name string
		test string
		arms []site.Arm
		ptr  string
	}{
		{"empty name", "", one, "/name"},
		{"bad name", "Bad Name", one, "/name"},
		{"long name", strings.Repeat("a", 41), one, "/name"},
		{"no arms", "x", nil, "/arms"},
		{"four arms", "x", []site.Arm{arm("b", 1), arm("c", 1), arm("sample", 1), arm("default", 1)}, "/arms"},
		{"share 0", "x", []site.Arm{arm("b", 0)}, "/arms/0/share"},
		{"share 100", "x", []site.Arm{arm("b", 100)}, "/arms/0/share"},
		{"sum 100", "x", []site.Arm{arm("b", 60), arm("c", 40)}, "/arms"},
		{"twice", "x", []site.Arm{arm("b", 1), arm("b", 2)}, "/arms/1/theme"},
		{"current", "x", []site.Arm{arm("t", 10)}, "/arms/0/theme"},
		{"unknown", "x", []site.Arm{arm("nope", 10)}, "/arms/0/theme"},
	} {
		err := e.a.SaveThemeTest(ctx, e.s.ID, c.test, c.arms, 0)
		var ve module.ValidationError
		if !errors.As(err, &ve) || len(ve.Errors) != 1 || ve.Errors[0].Pointer != c.ptr {
			t.Errorf("%s: err = %v, want one error at %s", c.name, err, c.ptr)
		}
	}
	if test := e.testOf(e.s.ID); test != nil {
		t.Fatalf("a refused save stored %+v", test)
	}
	name := strings.Repeat("a", 40)
	if err := e.a.SaveThemeTest(ctx, e.s.ID, name, []site.Arm{arm("b", 50), arm("c", 49)}, 0); err != nil {
		t.Fatalf("shares 50+49 = %v", err)
	}
	if test := e.testOf(e.s.ID); test == nil || test.Name != name || test.Running || len(test.Arms) != 2 {
		t.Errorf("saved = %+v", test)
	}
}

func TestStartNeedsModules(t *testing.T) {
	e := newAdminEnv(t, testParts(t)...)
	ctx := context.Background()
	if err := e.a.StartThemeTest(ctx, e.s.ID, nil, 0); !errors.Is(err, site.ErrNoTest) {
		t.Fatalf("start without a test = %v", err)
	}
	e.switchModule(e.s.ID, "seo", false)
	arms := []site.Arm{{Theme: "b", Share: 10}, {Theme: "sample", Share: 10}}
	if err := e.a.SaveThemeTest(ctx, e.s.ID, "x", arms, 0); err != nil {
		t.Fatal(err)
	}
	var off *adminapi.ModulesOffError
	err := e.a.StartThemeTest(ctx, e.s.ID, nil, 0)
	if !errors.As(err, &off) || !slices.Equal(off.Modules, []string{"seo"}) {
		t.Fatalf("start with seo off = %v, want modules off [seo]", err)
	}
	var stray *adminapi.NotNeededError
	if err := e.a.StartThemeTest(ctx, e.s.ID, []string{"seo", "pages"}, 0); !errors.As(err, &stray) {
		t.Fatalf("start enabling pages = %v, want not needed", err)
	}
	if e.testOf(e.s.ID).Running || e.modules(e.s.ID)["seo"].Enabled {
		t.Fatal("a refused start changed something")
	}
	if err := e.a.StartThemeTest(ctx, e.s.ID, []string{"seo"}, 0); err != nil {
		t.Fatal(err)
	}
	if !e.testOf(e.s.ID).Running || !e.modules(e.s.ID)["seo"].Enabled {
		t.Error("want seo on and the test running")
	}
	if err := e.a.StartThemeTest(ctx, e.s.ID, nil, 0); !errors.Is(err, site.ErrTestRunning) {
		t.Errorf("second start = %v", err)
	}
	if err := e.a.SaveThemeTest(ctx, e.s.ID, "y", arms, 0); !errors.Is(err, site.ErrTestRunning) {
		t.Errorf("save while running = %v", err)
	}
	if err := e.a.DeleteThemeTest(ctx, e.s.ID); !errors.Is(err, site.ErrTestRunning) {
		t.Errorf("delete while running = %v", err)
	}
	if test := e.testOf(e.s.ID); test == nil || !test.Running || test.Name != "x" {
		t.Errorf("test = %+v", test)
	}
}

func TestRunningTestLocksModules(t *testing.T) {
	e := newAdminEnv(t, testParts(t)...)
	ctx := context.Background()
	if err := e.a.SaveThemeTest(ctx, e.s.ID, "x", []site.Arm{{Theme: "sample", Share: 10}}, 0); err != nil {
		t.Fatal(err)
	}
	// A draft locks nothing.
	if err := e.a.SetModule(ctx, e.s.ID, "seo", false, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.a.StartThemeTest(ctx, e.s.ID, []string{"seo"}, 0); err != nil {
		t.Fatal(err)
	}
	var locked *adminapi.LockedError
	if err := e.a.SetModule(ctx, e.s.ID, "seo", false, 0); !errors.As(err, &locked) || locked.By.Name != "Sample" {
		t.Fatalf("seo off while running = %v, want locked by Sample", err)
	}
	if r := e.modules(e.s.ID)["seo"]; r.LockedBy == nil || r.LockedBy.Name != "Sample" {
		t.Errorf("seo = %+v, want locked by Sample", r)
	}
	if err := e.a.sites.SetModule(ctx, e.s.ID, "seo", false, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.a.fixSiteModules(ctx); err != nil {
		t.Fatal(err)
	}
	if !e.modules(e.s.ID)["seo"].Enabled {
		t.Error("fixSiteModules did not switch seo on for the running test")
	}
}

func TestSwitchRefusedWhileRunning(t *testing.T) {
	e := newAdminEnv(t, testParts(t)...)
	ctx := context.Background()
	if err := e.a.SaveThemeTest(ctx, e.s.ID, "x", []site.Arm{{Theme: "b", Share: 10}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.a.SwitchTheme(ctx, e.s.ID, "c", nil, 0); err != nil {
		t.Fatalf("switch with a draft = %v", err)
	}
	if err := e.a.StartThemeTest(ctx, e.s.ID, nil, 0); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"default", "b", "c"} {
		if err := e.a.SwitchTheme(ctx, e.s.ID, id, nil, 0); !errors.Is(err, site.ErrTestRunning) {
			t.Errorf("switch to %s while running = %v", id, err)
		}
	}
	if cur := e.storedTheme(e.s.ID); cur != "c" {
		t.Errorf("theme = %q, want c", cur)
	}
}

func TestStop(t *testing.T) {
	e := newAdminEnv(t, testParts(t)...)
	ctx := context.Background()
	var got []string
	for _, name := range []string{events.ThemeSwitched, events.SiteChanged} {
		e.a.events.Subscribe(name, 0, func(_ context.Context, ev events.Event) { got = append(got, ev.Name) })
	}
	if err := e.a.StopThemeTest(ctx, e.s.ID, "t", 0); !errors.Is(err, site.ErrNoTest) {
		t.Fatalf("stop without a test = %v", err)
	}
	if err := e.a.DeleteThemeTest(ctx, e.s.ID); err != nil || len(got) != 0 {
		t.Fatalf("delete without a test = %v, events %v", err, got)
	}

	// A draft is not stopped: it would switch the theme without the start's module check.
	if err := e.a.SaveThemeTest(ctx, e.s.ID, "x", []site.Arm{{Theme: "b", Share: 10}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.a.StopThemeTest(ctx, e.s.ID, "b", 0); !errors.Is(err, site.ErrNoTest) {
		t.Errorf("stop of a draft = %v", err)
	}
	got = nil
	if err := e.a.DeleteThemeTest(ctx, e.s.ID); err != nil {
		t.Fatal(err)
	}
	if e.testOf(e.s.ID) != nil || !slices.Equal(got, []string{events.SiteChanged}) {
		t.Errorf("delete of a draft: test %+v, events %v", e.testOf(e.s.ID), got)
	}

	e.running(e.s.ID, "x", "b")
	got = nil
	if err := e.a.StopThemeTest(ctx, e.s.ID, "c", 0); !errors.Is(err, site.ErrUnknownTheme) {
		t.Errorf("keep another theme = %v", err)
	}
	if test := e.testOf(e.s.ID); test == nil || !test.Running || len(got) != 0 {
		t.Fatalf("refused stop: test %+v, events %v", test, got)
	}
	if err := e.a.StopThemeTest(ctx, e.s.ID, "t", 0); err != nil {
		t.Fatal(err)
	}
	if e.testOf(e.s.ID) != nil || e.storedTheme(e.s.ID) != "t" || !slices.Equal(got, []string{events.SiteChanged}) {
		t.Errorf("keep base: test %+v, theme %s, events %v", e.testOf(e.s.ID), e.storedTheme(e.s.ID), got)
	}

	e.running(e.s.ID, "x", "b")
	got = nil
	if err := e.a.StopThemeTest(ctx, e.s.ID, "b", 0); err != nil {
		t.Fatal(err)
	}
	if e.testOf(e.s.ID) != nil || e.storedTheme(e.s.ID) != "b" ||
		!slices.Equal(got, []string{events.ThemeSwitched, events.SiteChanged}) {
		t.Errorf("keep arm: test %+v, theme %s, events %v", e.testOf(e.s.ID), e.storedTheme(e.s.ID), got)
	}
}

func TestCLISiteThemeEndsTheTest(t *testing.T) {
	e := newAdminEnv(t, testParts(t)...)
	e.running(e.s.ID, "autumn", "b")
	var out bytes.Buffer
	e.a.stdout = &out
	if err := e.a.siteTheme(context.Background(), []string{"--site", fmt.Sprint(e.s.ID), "--theme", "c"}); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("site %[1]d: theme test \"autumn\" stopped\nsite %[1]d: theme c\n", e.s.ID)
	if out.String() != want {
		t.Errorf("stdout = %q, want %q", out.String(), want)
	}
	if e.testOf(e.s.ID) != nil || e.storedTheme(e.s.ID) != "c" {
		t.Errorf("test %+v, theme %s", e.testOf(e.s.ID), e.storedTheme(e.s.ID))
	}
}

func TestThemeOfATestMissing(t *testing.T) {
	e := newAdminEnv(t, testParts(t)...)
	logs := quietLogs(t)
	ctx := context.Background()
	active := func() bool {
		s, err := e.a.sites.ByID(ctx, e.s.ID)
		if err != nil {
			t.Fatal(err)
		}
		return e.a.testActive(s)
	}
	if active() {
		t.Error("active without a test")
	}
	e.running(e.s.ID, "x", "b")
	if !active() {
		t.Error("a running test with its themes in the build is not active")
	}
	if err := e.a.StopThemeTest(ctx, e.s.ID, "t", 0); err != nil {
		t.Fatal(err)
	}
	// An arm a later build dropped.
	arms := []site.Arm{{Theme: "b", Share: 10}, {Theme: "gone", Share: 10}}
	if err := e.a.sites.SaveTest(ctx, e.s.ID, "x", arms, 0); err != nil {
		t.Fatal(err)
	}
	if active() {
		t.Error("a draft is active")
	}
	if err := e.a.sites.StartTest(ctx, e.s.ID, t0, 0); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if err := e.a.checkSiteThemes(ctx); err != nil {
		t.Fatalf("checkSiteThemes = %v", err)
	}
	if err := e.a.fixSiteModules(ctx); err != nil {
		t.Fatalf("fixSiteModules = %v", err)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "gone") {
		t.Errorf("log = %q, want a warning naming the theme", logs.String())
	}
	if active() {
		t.Error("a test with an arm not in the build is active")
	}
}
