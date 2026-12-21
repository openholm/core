package adminapi

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/views"
)

type viewJSON struct {
	ID        int64          `json:"id"`
	Type      string         `json:"type"`
	Name      string         `json:"name"`
	Params    map[string]any `json:"params"`
	CreatedAt string         `json:"createdAt"`
	UpdatedAt string         `json:"updatedAt"`
}

func newViewsEnv(t *testing.T) *collEnv {
	t.Helper()
	return newCollEnvFull(t, collPerms, nil, func(b *bun.DB, d *Deps) {
		d.Views = views.NewStore(b, func() time.Time { return time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC) })
	})
}

func (c *collEnv) viewsPath(rest string) string {
	return fmt.Sprintf("/sites/%d/views%s", c.s1.ID, rest)
}

func (c *collEnv) createView(who, typ, name, params string) viewJSON {
	c.t.Helper()
	rec := c.do("POST", c.viewsPath(""), fmt.Sprintf(`{"type":%q,"name":%q,"params":%s}`, typ, name, params), withCookie(c.cookies[who]))
	if rec.Code != 201 {
		c.t.Fatalf("%s create view = %d %s", who, rec.Code, rec.Body)
	}
	var v viewJSON
	decode(c.t, rec, &v)
	return v
}

func (c *collEnv) listViews(who, typ string) []viewJSON {
	c.t.Helper()
	rec := c.do("GET", c.viewsPath("?type="+typ), nil, withCookie(c.cookies[who]))
	if rec.Code != 200 {
		c.t.Fatalf("%s list views = %d %s", who, rec.Code, rec.Body)
	}
	var out []viewJSON
	decode(c.t, rec, &out)
	return out
}

func TestViewsCRUD(t *testing.T) {
	c := newViewsEnv(t)
	v := c.createView("editor", "pages.page", "Drafts", `{"v":1,"status":["draft"]}`)
	if v.ID == 0 || v.Type != "pages.page" || v.Name != "Drafts" || v.CreatedAt != "2026-12-14T10:00:00Z" {
		t.Errorf("created %+v", v)
	}
	if st, _ := v.Params["status"].([]any); len(st) != 1 || st[0] != "draft" {
		t.Errorf("params %+v", v.Params)
	}
	got := c.listViews("editor", "pages.page")
	if len(got) != 1 || got[0].ID != v.ID {
		t.Fatalf("list %+v", got)
	}
	rec := c.do("PUT", c.viewsPath(fmt.Sprintf("/%d", v.ID)), `{"name":"Old drafts"}`, withCookie(c.cookies["editor"]))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"Old drafts"`) || !strings.Contains(rec.Body.String(), `"draft"`) {
		t.Errorf("rename = %d %s", rec.Code, rec.Body)
	}
	rec = c.do("PUT", c.viewsPath(fmt.Sprintf("/%d", v.ID)), `{"params":{"v":1,"q":"about"}}`, withCookie(c.cookies["editor"]))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"q":"about"`) || !strings.Contains(rec.Body.String(), `"name":"Old drafts"`) {
		t.Errorf("params update = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do("DELETE", c.viewsPath(fmt.Sprintf("/%d", v.ID)), nil, withCookie(c.cookies["editor"])); rec.Code != 204 {
		t.Errorf("delete = %d %s", rec.Code, rec.Body)
	}
	if got := c.listViews("editor", "pages.page"); len(got) != 0 {
		t.Errorf("after delete %+v", got)
	}
}

func TestViewsNameTaken(t *testing.T) {
	c := newViewsEnv(t)
	c.createView("editor", "pages.page", "Drafts", `{"v":1}`)
	rec := c.do("POST", c.viewsPath(""), `{"type":"pages.page","name":"Drafts","params":{"v":1}}`, withCookie(c.cookies["editor"]))
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "name_taken") {
		t.Errorf("same name = %d %s", rec.Code, rec.Body)
	}
}

func TestViewsInvalid(t *testing.T) {
	c := newViewsEnv(t)
	big := `{"q":"` + strings.Repeat("x", views.MaxParams) + `"}`
	for _, body := range []string{
		`{"type":"pages.page","name":"  ","params":{"v":1}}`,
		`{"type":"pages.page","name":"a","params":[1]}`,
		`{"type":"pages.page","name":"a","params":` + big + `}`,
	} {
		rec := c.do("POST", c.viewsPath(""), body, withCookie(c.cookies["editor"]))
		if rec.Code != 422 {
			t.Errorf("%.60s = %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestViewsOtherUser(t *testing.T) {
	c := newViewsEnv(t)
	v := c.createView("editor", "pages.page", "Drafts", `{"v":1}`)
	if got := c.listViews("author", "pages.page"); len(got) != 0 {
		t.Errorf("author sees %+v", got)
	}
	path := c.viewsPath(fmt.Sprintf("/%d", v.ID))
	if rec := c.do("PUT", path, `{"name":"Mine"}`, withCookie(c.cookies["author"])); rec.Code != 404 {
		t.Errorf("author rename = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do("DELETE", path, nil, withCookie(c.cookies["author"])); rec.Code != 404 {
		t.Errorf("author delete = %d %s", rec.Code, rec.Body)
	}
	if got := c.listViews("editor", "pages.page"); len(got) != 1 || got[0].Name != "Drafts" {
		t.Errorf("editor's view changed: %+v", got)
	}
}

func TestViewsUnknownType(t *testing.T) {
	c := newViewsEnv(t)
	if rec := c.do("GET", c.viewsPath("?type=nope.nope"), nil, withCookie(c.cookies["editor"])); rec.Code != 404 {
		t.Errorf("unknown type list = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do("POST", c.viewsPath(""), `{"type":"nope.nope","name":"a","params":{}}`, withCookie(c.cookies["editor"])); rec.Code != 404 {
		t.Errorf("unknown type create = %d %s", rec.Code, rec.Body)
	}
	// The clerk may not see pages at all.
	if rec := c.do("GET", c.viewsPath("?type=pages.page"), nil, withCookie(c.cookies["clerk"])); rec.Code != 403 {
		t.Errorf("clerk list = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do("POST", c.viewsPath(""), `{"type":"pages.page","name":"a","params":{}}`, withCookie(c.cookies["clerk"])); rec.Code != 403 {
		t.Errorf("clerk create = %d %s", rec.Code, rec.Body)
	}
}

func TestViewsTokenRefused(t *testing.T) {
	c := newViewsEnv(t)
	bearer := c.bearerOf(c.users["owner"], true)
	rec := c.do("GET", c.viewsPath("?type=pages.page"), nil, bearer)
	if rec.Code != 401 && rec.Code != 403 {
		t.Errorf("token list = %d %s", rec.Code, rec.Body)
	}
}
