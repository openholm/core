package adminapi

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

type roleRow struct {
	ID          int64    `json:"id"`
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	Users       int      `json:"users"`
}

func TestRoleUnknownPermission(t *testing.T) {
	e := newEnv(t, "admin.x")
	e.user("owner@site.test", true)
	c := e.signIn("owner@site.test", goodPw)

	body := map[string]any{"name": "Reviewer", "permissions": []string{"pages.edit", "nope.such"}}
	p := wantProblem(t, e.do("POST", "/roles", body, withCookie(c)), 422, "unknown_permission")
	wantLocation(t, p, "/permissions/1")
	p = wantProblem(t, e.do("PUT", fmt.Sprintf("/roles/%d", e.roleID("author")), body, withCookie(c)), 422, "unknown_permission")
	wantLocation(t, p, "/permissions/1")

	roles, _ := e.auth.ListRoles(t.Context())
	for _, r := range roles {
		if r.Name == "Reviewer" {
			t.Error("role was created despite the unknown permission")
		}
	}
}

func TestRoleCrud(t *testing.T) {
	e := newEnv(t, "admin.x")
	e.user("owner@site.test", true)
	c := e.signIn("owner@site.test", goodPw)

	rec := e.do("POST", "/roles", map[string]any{"name": " Reviewer ", "permissions": []string{"pages.edit", "pages.create"}}, withCookie(c))
	if rec.Code != 201 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var r roleRow
	decode(t, rec, &r)
	if r.Name != "Reviewer" || !reflect.DeepEqual(r.Permissions, []string{"pages.create", "pages.edit"}) || r.Users != 0 || r.Key != "" {
		t.Errorf("role = %+v", r)
	}

	path := fmt.Sprintf("/roles/%d", r.ID)
	rec = e.do("PUT", path, map[string]any{"name": "Proofreader", "permissions": []string{}}, withCookie(c))
	if rec.Code != 200 {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	decode(t, rec, &r)
	if r.Name != "Proofreader" || r.Permissions == nil || len(r.Permissions) != 0 {
		t.Errorf("role = %+v", r)
	}

	// Taken and blank names.
	wantProblem(t, e.do("POST", "/roles", map[string]any{"name": "Editor", "permissions": []string{}}, withCookie(c)), 409, "role_name_taken")
	p := wantProblem(t, e.do("POST", "/roles", map[string]any{"name": "   ", "permissions": []string{}}, withCookie(c)), 422, "invalid_name")
	wantLocation(t, p, "/name")
	wantProblem(t, e.do("PUT", "/roles/999", map[string]any{"name": "Z", "permissions": []string{}}, withCookie(c)), 404, "not_found")

	if rec := e.do("DELETE", path, nil, withCookie(c)); rec.Code != 204 {
		t.Errorf("delete = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, e.do("DELETE", path, nil, withCookie(c)), 404, "not_found")
}

func TestDeleteRoleInUseAPI(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	e.user("owner@site.test", true)
	ed := e.user("ed@site.test", false)
	e.grant(ed, s1, "editor")
	c := e.signIn("owner@site.test", goodPw)

	wantProblem(t, e.do("DELETE", fmt.Sprintf("/roles/%d", e.roleID("editor")), nil, withCookie(c)), 409, "role_in_use")
	if rec := e.do("DELETE", fmt.Sprintf("/roles/%d", e.roleID("author")), nil, withCookie(c)); rec.Code != 204 {
		t.Errorf("delete unused = %d %s", rec.Code, rec.Body)
	}
}

func TestRolesAndPermissionsLists(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1, s2 := e.site("one.localhost"), e.site("two.localhost")
	mgr := e.user("mgr@site.test", false)
	au := e.user("au@site.test", false)
	ed := e.user("ed@site.test", false)
	e.grant(mgr, s2, "admin") // users.manage on one site is enough
	e.grant(au, s1, "author")
	e.grant(ed, s1, "editor")
	cm := e.signIn("mgr@site.test", goodPw)

	rec := e.do("GET", "/roles", nil, withCookie(cm))
	if rec.Code != 200 {
		t.Fatalf("GET /roles = %d %s", rec.Code, rec.Body)
	}
	var roles []roleRow
	decode(t, rec, &roles)
	byKey := map[string]roleRow{}
	for _, r := range roles {
		byKey[r.Key] = r
	}
	if len(roles) != 4 || byKey["admin"].Users != 1 || byKey["author"].Users != 1 || byKey["editor"].Users != 1 || byKey["site_owner"].Users != 0 {
		t.Errorf("roles = %+v", roles)
	}
	if !reflect.DeepEqual(byKey["editor"].Permissions, []string{"pages.create", "pages.edit"}) {
		t.Errorf("editor = %+v", byKey["editor"])
	}

	rec = e.do("GET", "/permissions", nil, withCookie(cm))
	if rec.Code != 200 {
		t.Fatalf("GET /permissions = %d %s", rec.Code, rec.Body)
	}
	var perms []struct{ ID, Label, Group string }
	decode(t, rec, &perms)
	var ids []string
	for _, p := range perms {
		ids = append(ids, p.ID)
	}
	if got := strings.Join(ids, ","); got != "users.manage,pages.edit,pages.create" {
		t.Errorf("permissions order = %s", got)
	}
	if perms[0].Label != "Manage people" || perms[0].Group != "People" {
		t.Errorf("perm = %+v", perms[0])
	}

	// Without users.manage anywhere: refused.
	e.user("lone@site.test", false)
	ca := e.signIn("au@site.test", goodPw)
	wantProblem(t, e.do("GET", "/roles", nil, withCookie(ca)), 403, "forbidden")
	wantProblem(t, e.do("GET", "/permissions", nil, withCookie(ca)), 403, "forbidden")
}
