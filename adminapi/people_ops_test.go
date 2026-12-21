package adminapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/site"
)

// roleWith creates a role with the given permissions and returns its id.
func (e *env) roleWith(name string, perms ...string) int64 {
	e.t.Helper()
	r, err := e.auth.CreateRole(context.Background(), name, perms)
	if err != nil {
		e.t.Fatal(err)
	}
	return r.ID
}

func (e *env) setRole(u auth.User, s site.Site, roleID int64) {
	e.t.Helper()
	if err := e.auth.SetSiteRole(context.Background(), u.ID, s.ID, &roleID); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) siteRole(u auth.User, s site.Site) (int64, bool) {
	e.t.Helper()
	roles, err := e.auth.UserSiteRoles(context.Background(), u.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	id, ok := roles[s.ID]
	return id, ok
}

func peoplePath(s site.Site, rest string) string {
	return fmt.Sprintf("/sites/%d/people%s", s.ID, rest)
}

type personRow struct {
	ID           int64    `json:"id"`
	Email        string   `json:"email"`
	Name         string   `json:"name"`
	RoleID       int64    `json:"roleId"`
	RoleName     string   `json:"roleName"`
	IsOwner      bool     `json:"isOwner"`
	Disabled     bool     `json:"disabled"`
	LastActiveAt *string  `json:"lastActiveAt"`
	Locales      []string `json:"locales"`
}

func (e *env) people(s site.Site, c *http.Cookie) []personRow {
	e.t.Helper()
	rec := e.do("GET", peoplePath(s, ""), nil, withCookie(c))
	if rec.Code != 200 {
		e.t.Fatalf("people = %d %s", rec.Code, rec.Body)
	}
	var rows []personRow
	decode(e.t, rec, &rows)
	return rows
}

func emails(rows []personRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Email
	}
	sort.Strings(out)
	return out
}

func TestPeopleListScopedToSite(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1, s2 := e.site("one.localhost"), e.site("two.localhost")
	owner := e.user("owner@site.test", true)
	adm := e.user("adm@site.test", false)
	ed := e.user("ed@site.test", false)
	other := e.user("other@site.test", false)
	e.grant(adm, s1, "admin")
	e.grant(ed, s1, "editor")
	e.grant(other, s2, "author")
	_ = owner

	rows := e.people(s1, e.signIn("adm@site.test", goodPw))
	if got := strings.Join(emails(rows), ","); got != "adm@site.test,ed@site.test" {
		t.Errorf("admin sees %s", got)
	}
	for _, r := range rows {
		if r.Email == "ed@site.test" && (r.RoleName != "Editor" || r.RoleID != e.roleID("editor") || r.IsOwner || r.Disabled) {
			t.Errorf("row = %+v", r)
		}
	}

	// An owner sees the owners too, marked.
	rows = e.people(s1, e.signIn("owner@site.test", goodPw))
	if got := strings.Join(emails(rows), ","); got != "adm@site.test,ed@site.test,owner@site.test" {
		t.Errorf("owner sees %s", got)
	}
	for _, r := range rows {
		if r.IsOwner != (r.Email == "owner@site.test") {
			t.Errorf("isOwner wrong in %+v", r)
		}
	}

	// A site the caller has no say on.
	rec := e.do("GET", peoplePath(s2, ""), nil, withCookie(e.signIn("adm@site.test", goodPw)))
	wantProblem(t, rec, 403, "forbidden")
}

func TestInviteNewEmail(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	owner := e.user("owner@site.test", true)
	c := e.signIn("owner@site.test", goodPw)
	role := e.roleID("editor")

	rec := e.do("POST", peoplePath(s1, ""), map[string]any{"email": " New@Site.TEST ", "roleId": role}, withCookie(c))
	if rec.Code != 200 {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Added     bool   `json:"added"`
		InviteURL string `json:"inviteUrl"`
	}
	decode(t, rec, &out)
	tok, ok := strings.CutPrefix(out.InviteURL, "https://admin.x/invite?token=")
	if !ok || tok == "" || out.Added {
		t.Fatalf("out = %+v", out)
	}
	inv, err := e.auth.PeekInvite(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Email != "new@site.test" || inv.SiteID != s1.ID || inv.RoleID != role || inv.CreatedBy != owner.ID {
		t.Errorf("invite = %+v", inv)
	}

	// Bad input: unknown role and a non-address are domain errors on their field.
	p := wantProblem(t, e.do("POST", peoplePath(s1, ""), map[string]any{"email": "x@y.z", "roleId": 999}, withCookie(c)), 422, "unknown_role")
	wantLocation(t, p, "/roleId")
	p = wantProblem(t, e.do("POST", peoplePath(s1, ""), map[string]any{"email": "nobody", "roleId": role}, withCookie(c)), 422, "invalid_email")
	wantLocation(t, p, "/email")
}

func TestInviteLinkSchemeOnDevHost(t *testing.T) {
	e := newEnv(t, "admin.localhost")
	s1 := e.site("one.localhost")
	e.user("owner@site.test", true)
	c := e.signIn("owner@site.test", goodPw)
	rec := e.do("POST", peoplePath(s1, ""), map[string]any{"email": "a@b.c", "roleId": e.roleID("author")}, withCookie(c))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"inviteUrl":"http://admin.localhost/invite?token=`) {
		t.Errorf("invite = %d %s", rec.Code, rec.Body)
	}
}

func TestAddExistingAccount(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1, s2 := e.site("one.localhost"), e.site("two.localhost")
	adm := e.user("adm@site.test", false)
	e.grant(adm, s1, "admin")
	pat := e.user("pat@site.test", false)
	e.grant(pat, s2, "author") // has another site: must not show
	c := e.signIn("adm@site.test", goodPw)

	rec := e.do("POST", peoplePath(s1, ""), map[string]any{"email": "PAT@site.test", "roleId": e.roleID("editor")}, withCookie(c))
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"added":true,"mailed":false}` {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	if id, ok := e.siteRole(pat, s1); !ok || id != e.roleID("editor") {
		t.Errorf("role on site 1 = %d, %v", id, ok)
	}
	if id, _ := e.siteRole(pat, s2); id != e.roleID("author") {
		t.Errorf("role on site 2 changed to %d", id)
	}

	// An account without any site answers the same.
	e.user("lone@site.test", false)
	rec = e.do("POST", peoplePath(s1, ""), map[string]any{"email": "lone@site.test", "roleId": e.roleID("author")}, withCookie(c))
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"added":true,"mailed":false}` {
		t.Errorf("add lone = %d %s", rec.Code, rec.Body)
	}
}

func TestChangeAndRemoveRole(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	adm := e.user("adm@site.test", false)
	ed := e.user("ed@site.test", false)
	outsider := e.user("out@site.test", false)
	e.grant(adm, s1, "admin")
	e.grant(ed, s1, "editor")
	c := e.signIn("adm@site.test", goodPw)

	rec := e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", ed.ID)), map[string]any{"roleId": e.roleID("author")}, withCookie(c))
	if rec.Code != 204 {
		t.Fatalf("put = %d %s", rec.Code, rec.Body)
	}
	if id, _ := e.siteRole(ed, s1); id != e.roleID("author") {
		t.Errorf("role = %d", id)
	}
	p := wantProblem(t, e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", ed.ID)), map[string]any{"roleId": 999}, withCookie(c)), 422, "unknown_role")
	wantLocation(t, p, "/roleId")

	// Someone without a role here, or nobody at all, is not found.
	wantProblem(t, e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", outsider.ID)), map[string]any{"roleId": e.roleID("author")}, withCookie(c)), 404, "not_found")
	wantProblem(t, e.do("DELETE", peoplePath(s1, "/999"), nil, withCookie(c)), 404, "not_found")

	if rec := e.do("DELETE", peoplePath(s1, fmt.Sprintf("/%d", ed.ID)), nil, withCookie(c)); rec.Code != 204 {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if _, ok := e.siteRole(ed, s1); ok {
		t.Error("role still set after delete")
	}
	if _, err := e.auth.UserByID(context.Background(), ed.ID); err != nil {
		t.Errorf("account gone: %v", err)
	}
}

func TestCannotGrantStrongerRole(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	mgr := e.user("mgr@site.test", false)
	target := e.user("target@site.test", false)
	e.user("known@site.test", false)
	// The manager has users.manage and pages.edit but not pages.create.
	e.setRole(mgr, s1, e.roleWith("Manager", "users.manage", "pages.edit"))
	e.setRole(target, s1, e.roleWith("Reviewer", "pages.edit"))
	c := e.signIn("mgr@site.test", goodPw)
	editor := e.roleID("editor") // pages.edit + pages.create

	wantProblem(t, e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", target.ID)), map[string]any{"roleId": editor}, withCookie(c)), 403, "role_too_strong")
	wantProblem(t, e.do("POST", peoplePath(s1, ""), map[string]any{"email": "new@site.test", "roleId": editor}, withCookie(c)), 403, "role_too_strong")
	wantProblem(t, e.do("POST", peoplePath(s1, ""), map[string]any{"email": "known@site.test", "roleId": editor}, withCookie(c)), 403, "role_too_strong")
	wantProblem(t, e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", target.ID)), map[string]any{"roleId": e.roleID("admin")}, withCookie(c)), 403, "role_too_strong")
	if id, _ := e.siteRole(target, s1); id == editor {
		t.Error("target got the stronger role")
	}

	// A role within his own permissions is fine, his own role included.
	inside := e.roleWith("Inside", "pages.edit")
	if rec := e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", target.ID)), map[string]any{"roleId": inside}, withCookie(c)); rec.Code != 204 {
		t.Errorf("assign weaker = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("POST", peoplePath(s1, ""), map[string]any{"email": "new@site.test", "roleId": inside}, withCookie(c)); rec.Code != 200 {
		t.Errorf("invite weaker = %d %s", rec.Code, rec.Body)
	}
}

func TestCannotChangeOwnRole(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	adm := e.user("adm@site.test", false)
	e.grant(adm, s1, "admin")
	c := e.signIn("adm@site.test", goodPw)
	own := peoplePath(s1, fmt.Sprintf("/%d", adm.ID))

	wantProblem(t, e.do("PUT", own, map[string]any{"roleId": e.roleID("author")}, withCookie(c)), 403, "own_role")
	wantProblem(t, e.do("DELETE", own, nil, withCookie(c)), 403, "own_role")
	wantProblem(t, e.do("POST", peoplePath(s1, ""), map[string]any{"email": "ADM@site.test", "roleId": e.roleID("author")}, withCookie(c)), 403, "own_role")
	if id, _ := e.siteRole(adm, s1); id != e.roleID("admin") {
		t.Errorf("own role changed to %d", id)
	}
}

func TestNonOwnerCannotTouchOwner(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	owner := e.user("owner@site.test", true)
	adm := e.user("adm@site.test", false)
	e.grant(owner, s1, "editor")
	e.grant(adm, s1, "admin")
	c := e.signIn("adm@site.test", goodPw)
	path := peoplePath(s1, fmt.Sprintf("/%d", owner.ID))

	wantProblem(t, e.do("PUT", path, map[string]any{"roleId": e.roleID("author")}, withCookie(c)), 403, "forbidden")
	wantProblem(t, e.do("DELETE", path, nil, withCookie(c)), 403, "forbidden")
	// POST by email answers like for any account and changes nothing.
	rec := e.do("POST", peoplePath(s1, ""), map[string]any{"email": "owner@site.test", "roleId": e.roleID("author")}, withCookie(c))
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"added":true,"mailed":false}` {
		t.Errorf("post owner = %d %s", rec.Code, rec.Body)
	}
	if id, ok := e.siteRole(owner, s1); !ok || id != e.roleID("editor") {
		t.Errorf("owner role = %d, %v", id, ok)
	}

	// An owner may change another owner's role.
	owner2 := e.user("owner2@site.test", true)
	e.grant(owner2, s1, "editor")
	co := e.signIn("owner@site.test", goodPw)
	if rec := e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", owner2.ID)), map[string]any{"roleId": e.roleID("author")}, withCookie(co)); rec.Code != 204 {
		t.Errorf("owner edits owner = %d %s", rec.Code, rec.Body)
	}
}

func TestPeopleNeedUsersManage(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	au := e.user("au@site.test", false)
	e.grant(au, s1, "author")
	c := e.signIn("au@site.test", goodPw)
	wantProblem(t, e.do("GET", peoplePath(s1, ""), nil, withCookie(c)), 403, "forbidden")
	wantProblem(t, e.do("POST", peoplePath(s1, ""), map[string]any{"email": "a@b.c", "roleId": 1}, withCookie(c)), 403, "forbidden")
}

func TestOwnerOnlyUserOps(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	owner := e.user("owner@site.test", true)
	adm := e.user("adm@site.test", false)
	e.grant(adm, s1, "admin")
	ca := e.signIn("adm@site.test", goodPw)
	id := fmt.Sprint(owner.ID)

	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/users", nil},
		{"PUT", "/users/" + id + "/disabled", map[string]any{"disabled": true}},
		{"POST", "/users/" + id + "/reset-link", nil},
		{"POST", "/roles", map[string]any{"name": "X", "permissions": []string{}}},
		{"PUT", "/roles/1", map[string]any{"name": "X", "permissions": []string{}}},
		{"DELETE", "/roles/1", nil},
	} {
		if rec := e.do(c.method, c.path, c.body, withCookie(ca)); rec.Code != 403 {
			t.Errorf("%s %s as admin = %d, want 403 (%s)", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if u, _ := e.auth.UserByID(context.Background(), owner.ID); u.DisabledAt != nil {
		t.Error("owner was disabled by a non-owner")
	}

	// The owner may.
	co := e.signIn("owner@site.test", goodPw)
	rec := e.do("GET", "/users", nil, withCookie(co))
	if rec.Code != 200 {
		t.Fatalf("GET /users = %d %s", rec.Code, rec.Body)
	}
	var users []personRow
	decode(t, rec, &users)
	if got := strings.Join(emails(users), ","); got != "adm@site.test,owner@site.test" {
		t.Errorf("users = %s", got)
	}

	rec = e.do("POST", fmt.Sprintf("/users/%d/reset-link", adm.ID), nil, withCookie(co))
	var link struct {
		URL string `json:"url"`
	}
	decode(t, rec, &link)
	tok, ok := strings.CutPrefix(link.URL, "https://admin.x/reset?token=")
	if rec.Code != 200 || !ok {
		t.Fatalf("reset-link = %d %s", rec.Code, rec.Body)
	}
	if _, err := e.auth.UseReset(context.Background(), tok, "a brand new password"); err != nil {
		t.Errorf("link does not work: %v", err)
	}
	wantProblem(t, e.do("POST", "/users/999/reset-link", nil, withCookie(co)), 404, "not_found")
}

func TestDisableUser(t *testing.T) {
	e := newEnv(t, "admin.x")
	e.user("owner@site.test", true)
	adm := e.user("adm@site.test", false)
	co := e.signIn("owner@site.test", goodPw)
	ca := e.signIn("adm@site.test", goodPw)
	path := fmt.Sprintf("/users/%d/disabled", adm.ID)

	if rec := e.do("PUT", path, map[string]any{"disabled": true}, withCookie(co)); rec.Code != 204 {
		t.Fatalf("disable = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("GET", "/me", nil, withCookie(ca)); rec.Code != 401 {
		t.Errorf("session of a disabled user = %d, want 401", rec.Code)
	}
	var users []personRow
	decode(t, e.do("GET", "/users", nil, withCookie(co)), &users)
	for _, u := range users {
		if u.Email == "adm@site.test" && !u.Disabled {
			t.Errorf("row = %+v", u)
		}
	}
	if rec := e.do("PUT", path, map[string]any{"disabled": false}, withCookie(co)); rec.Code != 204 {
		t.Errorf("enable = %d", rec.Code)
	}
	wantProblem(t, e.do("PUT", "/users/999/disabled", map[string]any{"disabled": true}, withCookie(co)), 404, "not_found")
}

func TestDisableLastOwner(t *testing.T) {
	e := newEnv(t, "admin.x")
	owner := e.user("owner@site.test", true)
	c := e.signIn("owner@site.test", goodPw)
	path := fmt.Sprintf("/users/%d/disabled", owner.ID)
	wantProblem(t, e.do("PUT", path, map[string]any{"disabled": true}, withCookie(c)), 409, "last_owner")
	if u, _ := e.auth.UserByID(context.Background(), owner.ID); u.DisabledAt != nil {
		t.Error("last owner was disabled")
	}
}

func TestWeakManagerCannotTouchStrongerMember(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	weak := e.user("weak@site.test", false)
	boss := e.user("boss@site.test", false)
	peer := e.user("peer@site.test", false)
	e.user("lone@site.test", false)
	weakRole := e.roleWith("Weak", "users.manage")
	e.setRole(weak, s1, weakRole)
	e.grant(boss, s1, "admin")
	e.setRole(peer, s1, e.roleWith("Peer", "users.manage"))
	c := e.signIn("weak@site.test", goodPw)
	adminRole := e.roleID("admin")
	bossPath := peoplePath(s1, fmt.Sprintf("/%d", boss.ID))

	wantProblem(t, e.do("PUT", bossPath, map[string]any{"roleId": weakRole}, withCookie(c)), 403, "role_too_strong")
	wantProblem(t, e.do("DELETE", bossPath, nil, withCookie(c)), 403, "role_too_strong")
	wantProblem(t, e.do("POST", peoplePath(s1, ""), map[string]any{"email": "boss@site.test", "roleId": weakRole}, withCookie(c)), 403, "role_too_strong")
	if id, ok := e.siteRole(boss, s1); !ok || id != adminRole {
		t.Errorf("boss role = %d, %v; want unchanged", id, ok)
	}

	// Someone within his own permissions can be changed, removed and re-added.
	peerPath := peoplePath(s1, fmt.Sprintf("/%d", peer.ID))
	if rec := e.do("PUT", peerPath, map[string]any{"roleId": weakRole}, withCookie(c)); rec.Code != 204 {
		t.Errorf("change peer = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("DELETE", peerPath, nil, withCookie(c)); rec.Code != 204 {
		t.Errorf("remove peer = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("POST", peoplePath(s1, ""), map[string]any{"email": "peer@site.test", "roleId": weakRole}, withCookie(c)); rec.Code != 200 {
		t.Errorf("re-add peer = %d %s", rec.Code, rec.Body)
	}
	// An account without a role here has nothing stronger to protect.
	if rec := e.do("POST", peoplePath(s1, ""), map[string]any{"email": "lone@site.test", "roleId": weakRole}, withCookie(c)); rec.Code != 200 {
		t.Errorf("add lone = %d %s", rec.Code, rec.Body)
	}

	// An owner is not limited.
	e.user("owner@site.test", true)
	co := e.signIn("owner@site.test", goodPw)
	if rec := e.do("PUT", bossPath, map[string]any{"roleId": weakRole}, withCookie(co)); rec.Code != 204 {
		t.Errorf("owner changes boss = %d %s", rec.Code, rec.Body)
	}
}

func TestSetRoleErrUnknownRole(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	u := e.user("a@site.test", false)
	gone := int64(999)
	err := setRoleErr(context.Background(), e.auth.SetSiteRole(context.Background(), u.ID, s1.ID, &gone))
	var se huma.StatusError
	if !errors.As(err, &se) || se.GetStatus() != 422 || !strings.Contains(err.Error(), "no such role") {
		t.Errorf("err = %v", err)
	}
	if p, ok := err.(*Problem); !ok || p.Code != "unknown_role" || len(p.Errors) != 1 || p.Errors[0].Location != "/roleId" {
		t.Errorf("problem = %+v", err)
	}
}

// inviteBy makes an invite of role for new@site.test on s as creator and returns its token.
func (e *env) inviteBy(creator auth.User, s site.Site, roleID int64) string {
	e.t.Helper()
	tok, err := e.auth.NewInviteToken(context.Background(), auth.Invite{Email: "new@site.test", SiteID: s.ID, RoleID: roleID, CreatedBy: creator.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

func TestInviteRevokedWhenCreatorLosesStanding(t *testing.T) {
	e := newEnv(t, "admin.x")
	ctx := context.Background()
	s1 := e.site("one.localhost")
	e.user("owner@site.test", true)
	reviewer := e.roleWith("Reviewer", "pages.edit")
	manager := e.roleWith("Manager", "users.manage", "pages.edit")

	cases := []struct {
		name   string
		break_ func(creator auth.User)
	}{
		{"creator disabled", func(u auth.User) {
			if err := e.auth.SetDisabled(ctx, u.ID, true); err != nil {
				t.Fatal(err)
			}
		}},
		{"role on the site removed", func(u auth.User) {
			if err := e.auth.SetSiteRole(ctx, u.ID, s1.ID, nil); err != nil {
				t.Fatal(err)
			}
		}},
		{"lost users.manage", func(u auth.User) { e.setRole(u, s1, reviewer) }},
		{"role now weaker than the invited one", func(u auth.User) { e.setRole(u, s1, e.roleWith("Thin", "users.manage")) }},
	}
	for i, c := range cases {
		creator := e.user(fmt.Sprintf("creator%d@site.test", i), false)
		e.setRole(creator, s1, manager)
		tok := e.inviteBy(creator, s1, reviewer)
		if rec := e.do("GET", "/auth/invite?token="+tok, nil); rec.Code != 200 {
			t.Fatalf("%s: info before = %d %s", c.name, rec.Code, rec.Body)
		}
		c.break_(creator)
		wantProblem(t, e.do("GET", "/auth/invite?token="+tok, nil), 409, "invite_revoked")
		wantProblem(t, e.do("POST", "/auth/invite", map[string]string{"token": tok, "name": "X", "password": goodPw}), 409, "invite_revoked")
		if _, err := e.auth.PeekInvite(ctx, tok); err != nil {
			t.Errorf("%s: token used up: %v", c.name, err)
		}
		if _, err := e.auth.UserByEmail(ctx, "new@site.test"); err == nil {
			t.Errorf("%s: an account was created", c.name)
		}
	}

	// A creator that is gone (no account) is refused too.
	tok, err := e.auth.NewInviteToken(ctx, auth.Invite{Email: "new@site.test", SiteID: s1.ID, RoleID: reviewer})
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, e.do("GET", "/auth/invite?token="+tok, nil), 409, "invite_revoked")

	// An owner's invite stays good, even with no role of his own on the site.
	owner, _ := e.auth.UserByEmail(ctx, "owner@site.test")
	tok = e.inviteBy(owner, s1, e.roleID("admin"))
	if rec := e.do("POST", "/auth/invite", map[string]string{"token": tok, "name": "X", "password": goodPw}); rec.Code != 204 {
		t.Errorf("owner invite = %d %s", rec.Code, rec.Body)
	}
}

func TestResetMailedAndLinkShown(t *testing.T) {
	logs := captureLogs(t)
	m := &fakeMailer{}
	e := envWithMail(t, m)
	e.user("owner@site.test", true)
	adm := e.user("adm@site.test", false)
	co := e.signIn("owner@site.test", goodPw)
	path := fmt.Sprintf("/users/%d/reset-link", adm.ID)

	var out struct {
		URL    string `json:"url"`
		Mailed bool   `json:"mailed"`
	}
	rec := e.do("POST", path, nil, withCookie(co))
	decode(t, rec, &out)
	if rec.Code != 200 || !out.Mailed || !strings.HasPrefix(out.URL, "https://admin.x/reset?token=") {
		t.Fatalf("reset = %d %s", rec.Code, rec.Body)
	}
	got := m.mails()
	if len(got) != 1 || got[0].To[0] != "adm@site.test" || got[0].Subject != "Reset your Openholm password" || !strings.Contains(got[0].Text, out.URL) {
		t.Errorf("mails = %+v", got)
	}
	// An owner's reset says who started it and never tells the person to ignore it.
	if len(got) == 1 && (!strings.Contains(got[0].Text, "An owner of the Openholm installation at admin.x started a password reset") ||
		strings.Contains(got[0].Text, "ignore")) {
		t.Errorf("owner reset text = %q", got[0].Text)
	}

	// A disabled account gets the link but no mail.
	gone := e.user("gone@site.test", false)
	if err := e.auth.SetDisabled(context.Background(), gone.ID, true); err != nil {
		t.Fatal(err)
	}
	out.Mailed = true
	rec = e.do("POST", fmt.Sprintf("/users/%d/reset-link", gone.ID), nil, withCookie(co))
	decode(t, rec, &out)
	if rec.Code != 200 || out.Mailed || out.URL == "" || len(m.mails()) != 1 {
		t.Errorf("disabled: %d %s, %d mails", rec.Code, rec.Body, len(m.mails()))
	}

	// A failing mailer still gives the link.
	m.err = errors.New("smtp down")
	out.Mailed = true
	rec = e.do("POST", path, nil, withCookie(co))
	decode(t, rec, &out)
	if rec.Code != 200 || out.Mailed || out.URL == "" {
		t.Errorf("failing mailer: %d %s", rec.Code, rec.Body)
	}

	wantMailFailureLogged(t, logs)

	// No mail configured: the link, mailed false.
	e2 := newEnv(t, "admin.x")
	e2.user("owner@site.test", true)
	adm2 := e2.user("adm@site.test", false)
	rec = e2.do("POST", fmt.Sprintf("/users/%d/reset-link", adm2.ID), nil, withCookie(e2.signIn("owner@site.test", goodPw)))
	decode(t, rec, &out)
	if rec.Code != 200 || out.Mailed || out.URL == "" {
		t.Errorf("no mail: %d %s", rec.Code, rec.Body)
	}
}

func TestInviteMailed(t *testing.T) {
	logs := captureLogs(t)
	m := &fakeMailer{}
	e := envWithMail(t, m)
	s1 := e.site("one.localhost")
	e.user("owner@site.test", true)
	known := e.user("known@site.test", false)
	c := e.signIn("owner@site.test", goodPw)
	role := e.roleID("editor")

	var out struct {
		Added     bool   `json:"added"`
		InviteURL string `json:"inviteUrl"`
		Mailed    bool   `json:"mailed"`
	}
	rec := e.do("POST", peoplePath(s1, ""), map[string]any{"email": "New@Site.TEST", "roleId": role}, withCookie(c))
	decode(t, rec, &out)
	if rec.Code != 200 || !out.Mailed || !strings.HasPrefix(out.InviteURL, "https://admin.x/invite?token=") {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	got := m.mails()
	if len(got) != 1 || got[0].To[0] != "new@site.test" || !strings.Contains(got[0].Text, out.InviteURL) || !strings.Contains(got[0].Subject, s1.Name) {
		t.Fatalf("mails = %+v", got)
	}

	// An existing account that only gets a role is not mailed.
	rec = e.do("POST", peoplePath(s1, ""), map[string]any{"email": known.Email, "roleId": role}, withCookie(c))
	out.Mailed = true
	decode(t, rec, &out)
	if rec.Code != 200 || !out.Added || out.Mailed || len(m.mails()) != 1 {
		t.Errorf("existing account: %d %s, mails = %d", rec.Code, rec.Body, len(m.mails()))
	}

	// A failing mailer still gives the link.
	m.err = errors.New("smtp down")
	rec = e.do("POST", peoplePath(s1, ""), map[string]any{"email": "other@site.test", "roleId": role}, withCookie(c))
	out.Mailed = true
	decode(t, rec, &out)
	if rec.Code != 200 || out.Mailed || out.InviteURL == "" {
		t.Errorf("failing mailer: %d %s", rec.Code, rec.Body)
	}
	wantMailFailureLogged(t, logs)
}

// rowOf finds the person with the given e-mail in the list.
func rowOf(t *testing.T, rows []personRow, email string) personRow {
	t.Helper()
	for _, r := range rows {
		if r.Email == email {
			return r
		}
	}
	t.Fatalf("no %s in %v", email, emails(rows))
	return personRow{}
}

func TestPeopleAddWithLocales(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	e.user("owner@site.test", true)
	c := e.signIn("owner@site.test", goodPw)
	role := e.roleWith("Language editor", "pages.edit")
	pat := e.user("pat@site.test", false)

	// An existing account gets the role and the languages in one call.
	rec := e.do("POST", peoplePath(s1, ""), map[string]any{"email": "pat@site.test", "roleId": role, "locales": []string{"en"}}, withCookie(c))
	if rec.Code != 200 {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	rows := e.people(s1, c)
	if got := rowOf(t, rows, "pat@site.test").Locales; len(got) != 1 || got[0] != "en" {
		t.Errorf("pat locales = %v, want [en]", got)
	}
	if got := rowOf(t, rows, "owner@site.test").Locales; got == nil || len(got) != 0 {
		t.Errorf("owner locales = %#v, want []", got)
	}

	// A new e-mail: the invite carries the languages, and accepting it stores them on the membership.
	rec = e.do("POST", peoplePath(s1, ""), map[string]any{"email": "new@site.test", "roleId": role, "locales": []string{"en"}}, withCookie(c))
	if rec.Code != 200 {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		InviteURL string `json:"inviteUrl"`
	}
	decode(t, rec, &out)
	tok := strings.TrimPrefix(out.InviteURL, "https://admin.x/invite?token=")
	inv, err := e.auth.PeekInvite(context.Background(), tok)
	if err != nil || len(inv.Locales) != 1 || inv.Locales[0] != "en" {
		t.Fatalf("invite = %+v, %v", inv, err)
	}
	rec = e.do("GET", "/auth/invite?token="+tok, nil)
	var info struct {
		Locales []string `json:"locales"`
	}
	decode(t, rec, &info)
	if len(info.Locales) != 1 || info.Locales[0] != "en" {
		t.Errorf("invite info locales = %v, want [en]", info.Locales)
	}
	if rec := e.do("POST", "/auth/invite", map[string]string{"token": tok, "name": "Newcomer", "password": goodPw}); rec.Code != 204 {
		t.Fatalf("accept = %d %s", rec.Code, rec.Body)
	}
	nu, err := e.auth.UserByEmail(context.Background(), "new@site.test")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.auth.SiteLocales(context.Background(), nu.ID, s1.ID); err != nil || len(got) != 1 || got[0] != "en" {
		t.Errorf("membership locales = %v, %v; want [en]", got, err)
	}

	// Changing the role keeps the languages unless the body sends them; an empty list lifts the limit.
	other := e.roleWith("Other", "pages.create")
	if rec := e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", pat.ID)), map[string]any{"roleId": other}, withCookie(c)); rec.Code != 204 {
		t.Fatalf("set role = %d %s", rec.Code, rec.Body)
	}
	if got := rowOf(t, e.people(s1, c), "pat@site.test").Locales; len(got) != 1 {
		t.Errorf("locales after a role change without locales = %v, want kept [en]", got)
	}
	if rec := e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", pat.ID)), map[string]any{"roleId": other, "locales": []string{}}, withCookie(c)); rec.Code != 204 {
		t.Fatalf("set role = %d %s", rec.Code, rec.Body)
	}
	if got := rowOf(t, e.people(s1, c), "pat@site.test").Locales; len(got) != 0 {
		t.Errorf("locales after [] = %v, want none", got)
	}
}

func TestPeopleLocaleUnknown(t *testing.T) {
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	e.user("owner@site.test", true)
	c := e.signIn("owner@site.test", goodPw)
	role := e.roleID("editor")
	pat := e.user("pat@site.test", false)
	e.grant(pat, s1, "author")

	p := wantProblem(t, e.do("POST", peoplePath(s1, ""), map[string]any{"email": "new@site.test", "roleId": role, "locales": []string{"fr"}}, withCookie(c)), 422, "locale_unknown")
	wantLocation(t, p, "/locales")
	wantProblem(t, e.do("POST", peoplePath(s1, ""), map[string]any{"email": "pat@site.test", "roleId": role, "locales": []string{"en", ""}}, withCookie(c)), 422, "locale_unknown")
	wantProblem(t, e.do("PUT", peoplePath(s1, fmt.Sprintf("/%d", pat.ID)), map[string]any{"roleId": role, "locales": []string{"fr"}}, withCookie(c)), 422, "locale_unknown")
	// Nothing changed.
	if id, _ := e.siteRole(pat, s1); id != e.roleID("author") {
		t.Errorf("role = %d after a refused call", id)
	}
}

// A manager limited to some languages cannot hand out more than their own.
func TestPeopleLocaleGrantBoundedByCallerScope(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "admin.x")
	s1 := e.site("one.localhost")
	if err := e.sites.AddLocale(ctx, s1.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	e.user("owner@site.test", true)
	oc := e.signIn("owner@site.test", goodPw)
	mgr := e.user("mgr@site.test", false)
	mgrRole := e.roleWith("Language manager", "users.manage", "pages.edit")
	e.setRole(mgr, s1, mgrRole)
	if err := e.auth.SetSiteLocales(ctx, mgr.ID, s1.ID, []string{"en"}); err != nil {
		t.Fatal(err)
	}
	mc := e.signIn("mgr@site.test", goodPw)
	role := e.roleWith("Language editor", "pages.edit")

	add := func(c *http.Cookie, email string, locales any) *httptest.ResponseRecorder {
		body := map[string]any{"email": email, "roleId": role}
		if locales != nil {
			body["locales"] = locales
		}
		return e.do("POST", peoplePath(s1, ""), body, withCookie(c))
	}
	tokenOf := func(rec *httptest.ResponseRecorder) auth.Invite {
		t.Helper()
		if rec.Code != 200 {
			t.Fatalf("invite = %d %s", rec.Code, rec.Body)
		}
		var out struct {
			InviteURL string `json:"inviteUrl"`
		}
		decode(t, rec, &out)
		inv, err := e.auth.PeekInvite(ctx, strings.TrimPrefix(out.InviteURL, "https://admin.x/invite?token="))
		if err != nil {
			t.Fatal(err)
		}
		return inv
	}

	wantProblem(t, add(mc, "a@site.test", []string{}), 403, "locale_scope")
	wantProblem(t, add(mc, "b@site.test", []string{"uk"}), 403, "locale_scope")
	wantProblem(t, add(mc, "c@site.test", []string{"en", "uk"}), 403, "locale_scope")
	if inv := tokenOf(add(mc, "d@site.test", []string{"en"})); len(inv.Locales) != 1 || inv.Locales[0] != "en" {
		t.Errorf("invite with [en] carries %v", inv.Locales)
	}
	if inv := tokenOf(add(mc, "e@site.test", nil)); len(inv.Locales) != 1 || inv.Locales[0] != "en" {
		t.Errorf("invite without locales carries %v, want the caller's [en]", inv.Locales)
	}

	// An existing account that is not a member yet: absent locales are the caller's own, [] is refused.
	free := e.user("free@site.test", false)
	wantProblem(t, add(mc, "free@site.test", []string{}), 403, "locale_scope")
	if rec := add(mc, "free@site.test", nil); rec.Code != 200 {
		t.Fatalf("add free = %d %s", rec.Code, rec.Body)
	}
	if got, _ := e.auth.SiteLocales(ctx, free.ID, s1.ID); len(got) != 1 || got[0] != "en" {
		t.Errorf("new member locales = %v, want [en]", got)
	}

	// Changing a member: an unlimited one is out of reach, a member of [en] stays within it.
	wide := e.user("wide@site.test", false)
	e.setRole(wide, s1, role)
	path := func(u auth.User) string { return peoplePath(s1, fmt.Sprintf("/%d", u.ID)) }
	wantProblem(t, e.do("PUT", path(wide), map[string]any{"roleId": role, "locales": []string{"en"}}, withCookie(mc)), 403, "locale_scope")
	wantProblem(t, e.do("PUT", path(wide), map[string]any{"roleId": role}, withCookie(mc)), 403, "locale_scope")
	wantProblem(t, e.do("DELETE", path(wide), nil, withCookie(mc)), 403, "locale_scope")
	wantProblem(t, add(mc, "wide@site.test", []string{"en"}), 403, "locale_scope")
	if got, _ := e.auth.SiteLocales(ctx, wide.ID, s1.ID); got != nil {
		t.Errorf("unlimited member changed to %v by a refused call", got)
	}
	wantProblem(t, e.do("PUT", path(free), map[string]any{"roleId": role, "locales": []string{}}, withCookie(mc)), 403, "locale_scope")
	wantProblem(t, e.do("PUT", path(free), map[string]any{"roleId": role, "locales": []string{"uk"}}, withCookie(mc)), 403, "locale_scope")
	if rec := e.do("PUT", path(free), map[string]any{"roleId": role, "locales": []string{"en"}}, withCookie(mc)); rec.Code != 204 {
		t.Errorf("set-role within the scope = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("PUT", path(free), map[string]any{"roleId": role}, withCookie(mc)); rec.Code != 204 {
		t.Errorf("set-role keeping the limit = %d %s", rec.Code, rec.Body)
	}
	// A member limited to uk alone is out of reach too.
	uk := e.user("uk@site.test", false)
	e.setRole(uk, s1, role)
	if err := e.auth.SetSiteLocales(ctx, uk.ID, s1.ID, []string{"uk"}); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, e.do("DELETE", path(uk), nil, withCookie(mc)), 403, "locale_scope")
	if rec := e.do("DELETE", path(free), nil, withCookie(mc)); rec.Code != 204 {
		t.Errorf("remove a member within the scope = %d %s", rec.Code, rec.Body)
	}

	// An owner is not bound: [] and any language go through.
	if rec := e.do("PUT", path(wide), map[string]any{"roleId": role, "locales": []string{"uk"}}, withCookie(oc)); rec.Code != 204 {
		t.Errorf("owner set-role = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("PUT", path(wide), map[string]any{"roleId": role, "locales": []string{}}, withCookie(oc)); rec.Code != 204 {
		t.Errorf("owner set-role [] = %d %s", rec.Code, rec.Body)
	}
	if inv := tokenOf(add(oc, "f@site.test", []string{})); len(inv.Locales) != 0 {
		t.Errorf("owner invite with [] carries %v", inv.Locales)
	}
	if inv := tokenOf(add(oc, "g@site.test", []string{"uk"})); len(inv.Locales) != 1 || inv.Locales[0] != "uk" {
		t.Errorf("owner invite with [uk] carries %v", inv.Locales)
	}
}
