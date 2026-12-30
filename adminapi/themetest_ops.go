package adminapi

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// ThemeTestOut is a site's theme test: the themes shown beside the current one.
type ThemeTestOut struct {
	_          struct{}          `json:"-" nullable:"true"` // ThemeState.Test is null without one
	Name       string            `json:"name"`
	Arms       []ThemeTestArmOut `json:"arms" nullable:"false"`
	Running    bool              `json:"running"`
	StartedAt  string            `json:"startedAt" doc:"RFC 3339; empty in a draft"`
	NotInBuild []string          `json:"notInBuild" nullable:"false" doc:"Themes of the test this build lacks: the test shows only the current theme"`
}

// ThemeTestArmOut is one theme of a test with its share of the visitors, in percent.
type ThemeTestArmOut struct {
	Theme string `json:"theme"`
	Name  string `json:"name"`
	Share int    `json:"share"`
}

// themeTestOut is t over the compiled themes all.
func themeTestOut(t site.ThemeTest, all map[string]theme.Manifest) *ThemeTestOut {
	out := &ThemeTestOut{Name: t.Name, Running: t.Running, Arms: []ThemeTestArmOut{}, NotInBuild: []string{}}
	if !t.StartedAt.IsZero() {
		out.StartedAt = t.StartedAt.UTC().Format(time.RFC3339)
	}
	for _, a := range t.Arms {
		m, ok := all[a.Theme]
		if !ok {
			out.NotInBuild = append(out.NotInBuild, a.Theme)
		}
		out.Arms = append(out.Arms, ThemeTestArmOut{Theme: a.Theme, Name: cmp.Or(m.Name, a.Theme), Share: a.Share})
	}
	return out
}

type putThemeTestIn struct {
	Site int64 `path:"site"`
	Body struct {
		Name string     `json:"name"`
		Arms []site.Arm `json:"arms"`
	}
}

type startThemeTestIn struct {
	Site int64 `path:"site"`
	Body struct {
		EnableModules []string `json:"enableModules,omitempty" maxItems:"50" doc:"Modules to switch on first, for themes that need them"`
	}
}

type stopThemeTestIn struct {
	Site int64 `path:"site"`
	Body struct {
		Theme string `json:"theme" minLength:"1" maxLength:"100" doc:"The theme that stays: the current one or one of the test"`
	}
}

func testRunningProblem() error {
	return problem(http.StatusConflict, "test_running", "a theme test is running: stop it first")
}

func noTestProblem() error {
	return problem(http.StatusConflict, "no_test", "there is no theme test for this")
}

func registerThemeTestOps(api huma.API, d Deps) {
	access := Access{SitePerm: PermThemes, Token: TokenNever}
	tags := []string{"theme"}
	absent := func() error { return problem(http.StatusNotFound, "not_found", "no theme tests") }
	state := func(ctx context.Context, siteID int64) (*themeStateOut, error) {
		out, err := d.themeState(ctx, siteID)
		if err != nil {
			return nil, fail(ctx, "theme", err)
		}
		return &themeStateOut{Body: out}, nil
	}

	Register(api, access, huma.Operation{
		OperationID: "theme-test-save", Method: http.MethodPut, Path: "/sites/{site}/theme/test", Tags: tags,
		Summary: "Save the site's theme test as a draft: one to three other themes, each with its share of the visitors. " +
			"Refused (409 test_running) while a test runs",
	}, func(ctx context.Context, in *putThemeTestIn) (*themeStateOut, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		if d.SaveThemeTest == nil {
			return nil, absent()
		}
		err := d.SaveThemeTest(ctx, st.ID, in.Body.Name, in.Body.Arms, u.ID)
		var invalid module.ValidationError
		switch {
		case errors.As(err, &invalid):
			errs := make([]error, len(invalid.Errors))
			for i, f := range invalid.Errors {
				errs[i] = fieldErr(f.Pointer, f.Message)
			}
			return nil, problem(http.StatusUnprocessableEntity, "invalid_test", "the theme test is not valid", errs...)
		case errors.Is(err, site.ErrTestRunning):
			return nil, testRunningProblem()
		case err != nil:
			return nil, fail(ctx, "save theme test", err)
		}
		return state(ctx, st.ID)
	})

	Register(api, access, huma.Operation{
		OperationID: "theme-test-start", Method: http.MethodPost, Path: "/sites/{site}/theme/test/start", Tags: tags,
		Summary: "Start the saved theme test; the modules listed are switched on first, with the rules and refusals of " +
			"theme-put",
	}, func(ctx context.Context, in *startThemeTestIn) (*themeStateOut, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		if d.StartThemeTest == nil {
			return nil, absent()
		}
		if err := d.mayEnableModules(ctx, u, st.ID, in.Body.EnableModules); err != nil {
			return nil, err
		}
		switch err := d.StartThemeTest(ctx, st.ID, in.Body.EnableModules, u.ID); {
		case errors.Is(err, site.ErrNoTest):
			return nil, noTestProblem()
		case errors.Is(err, site.ErrTestRunning):
			return nil, testRunningProblem()
		case err != nil:
			return nil, moduleRefusal(ctx, "start theme test", err)
		}
		return state(ctx, st.ID)
	})

	Register(api, access, huma.Operation{
		OperationID: "theme-test-stop", Method: http.MethodPost, Path: "/sites/{site}/theme/test/stop", Tags: tags,
		Summary: "End the running theme test and keep the current theme or one of the test",
	}, func(ctx context.Context, in *stopThemeTestIn) (*themeStateOut, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		if d.StopThemeTest == nil {
			return nil, absent()
		}
		switch err := d.StopThemeTest(ctx, st.ID, in.Body.Theme, u.ID); {
		case errors.Is(err, site.ErrNoTest):
			return nil, noTestProblem()
		case errors.Is(err, site.ErrUnknownTheme):
			return nil, problem(http.StatusUnprocessableEntity, "invalid_theme", "the theme cannot be used",
				fieldErr("/theme", "neither the current theme nor one of the test"))
		case err != nil:
			return nil, fail(ctx, "stop theme test", err)
		}
		return state(ctx, st.ID)
	})

	Register(api, access, huma.Operation{
		OperationID: "theme-test-delete", Method: http.MethodDelete, Path: "/sites/{site}/theme/test", Tags: tags,
		Summary: "Remove the draft theme test; refused (409 test_running) while it runs", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, _ *siteParam) (*struct{}, error) {
		st, _ := SiteFrom(ctx)
		if d.DeleteThemeTest == nil {
			return nil, absent()
		}
		switch err := d.DeleteThemeTest(ctx, st.ID); {
		case errors.Is(err, site.ErrTestRunning):
			return nil, testRunningProblem()
		case err != nil:
			return nil, fail(ctx, "delete theme test", err)
		}
		return nil, nil
	})
}
