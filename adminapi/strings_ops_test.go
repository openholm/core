package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"openholm.com/core/module"
)

type stringsFake struct {
	got   []StringIn
	by    int64
	puts  int
	fails []module.FieldError
}

// stringsEnv has an owner and an editor of site one without themes.manage; StringsTable answers one key,
// PutStrings records its input.
func stringsEnv(t *testing.T) (*settingsEnv, *stringsFake) {
	t.Helper()
	f := &stringsFake{}
	perms := append([]module.Permission{{ID: PermThemes, Label: "Switch the theme", Group: "Site"}}, testPerms...)
	e := newEnvWith(t, "admin.x", perms, func(d *Deps) {
		d.StringsTable = func(_ context.Context, siteID int64, locale string) (StringsOut, error) {
			if locale == "de" {
				return StringsOut{}, ErrStringsLocale
			}
			return StringsOut{Theme: "T", Locales: []string{"en"}, Keys: []StringKeyOut{{Key: "a.b", Source: "theme",
				Langs: map[string]StringLangOut{"en": {Default: json.RawMessage(`"A"`)}}}}}, nil
		}
		d.PutStrings = func(_ context.Context, siteID int64, in []StringIn, by int64) error {
			if len(f.fails) > 0 {
				return module.ValidationError{Errors: f.fails}
			}
			f.got, f.by = in, by
			f.puts++
			return nil
		}
	})
	s := &settingsEnv{env: e, s1: e.site("one.localhost")}
	e.user("owner@site.test", true)
	e.grant(e.user("editor@site.test", false), s.s1, "editor")
	s.owner, s.editor = e.signIn("owner@site.test", goodPw), e.signIn("editor@site.test", goodPw)
	return s, f
}

func TestStringsOpsPerm(t *testing.T) {
	s, f := stringsEnv(t)
	url := fmt.Sprintf("/sites/%d/strings", s.s1.ID)
	wantProblem(t, s.do("GET", url, nil, withCookie(s.editor)), 403, "forbidden")
	wantProblem(t, s.do("PUT", url, `{"strings":[{"locale":"en","key":"a.b","text":"x"}]}`, withCookie(s.editor)), 403, "forbidden")
	if f.puts != 0 {
		t.Errorf("a refused put reached the app")
	}
}

func TestStringsPutRoundTrip(t *testing.T) {
	s, f := stringsEnv(t)
	url := fmt.Sprintf("/sites/%d/strings", s.s1.ID)
	rec := s.do("GET", url, nil, withCookie(s.owner))
	if rec.Code != 200 {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	var out StringsOut
	decode(t, rec, &out)
	if out.Theme != "T" || len(out.Keys) != 1 || string(out.Keys[0].Langs["en"].Default) != `"A"` {
		t.Errorf("GET = %+v", out)
	}
	rec = s.do("PUT", url, `{"strings":[{"locale":"en","key":"a.b","text":"x"},{"locale":"en","key":"c.d","text":{"one":"a","other":"b"}}]}`, withCookie(s.owner))
	if rec.Code != 200 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	owner, _ := s.auth.UserByEmail(context.Background(), "owner@site.test")
	if len(f.got) != 2 || f.got[0].Key != "a.b" || string(f.got[0].Text) != `"x"` || string(f.got[1].Text) != `{"one":"a","other":"b"}` || f.by != owner.ID {
		t.Errorf("app got %+v by %d", f.got, f.by)
	}
	wantProblem(t, s.do("PUT", url, `{"strings":[]}`, withCookie(s.owner)), 400, "validation")
}

func TestStringsPut422(t *testing.T) {
	s, f := stringsEnv(t)
	f.fails = []module.FieldError{{Pointer: "/strings/0/text", Message: "at most 1000 characters"}}
	rec := s.do("PUT", fmt.Sprintf("/sites/%d/strings", s.s1.ID), `{"strings":[{"locale":"en","key":"a.b","text":"x"}]}`, withCookie(s.owner))
	p := wantProblem(t, rec, 422, "invalid_strings")
	found := false
	for _, e := range p.Errors {
		found = found || (e.Location == "/strings/0/text" && e.Message == "at most 1000 characters")
	}
	if !found {
		t.Errorf("errors = %+v", p.Errors)
	}
}

func TestStringsListUnknownLocale(t *testing.T) {
	s, _ := stringsEnv(t)
	wantProblem(t, s.do("GET", fmt.Sprintf("/sites/%d/strings?locale=de", s.s1.ID), nil, withCookie(s.owner)), 422, "invalid_locale")
}
