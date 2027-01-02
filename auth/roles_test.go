package auth

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"openholm.com/core/module"
)

// mustSite inserts a bare site row and returns its id.
func mustSite(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	var id int64
	err := s.db.QueryRowContext(context.Background(),
		"INSERT INTO core_sites (name, default_locale, theme, created_at) VALUES (?, 'en', 'x', ?) RETURNING id", name, s.stamp()).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// roleByKey finds a role among ListRoles by its stable key.
func roleByKey(t *testing.T, s *Store, key string) Role {
	t.Helper()
	roles, err := s.ListRoles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no role with key %q", key)
	return Role{}
}

func has(r Role, perm string) bool {
	for _, p := range r.Permissions {
		if p == perm {
			return true
		}
	}
	return false
}

func TestDefaultRolesSeeded(t *testing.T) {
	s, _, _ := testStore(t)
	for key, name := range map[string]string{"admin": "Admin", "editor": "Editor", "author": "Author", "site_owner": "Site owner"} {
		if r := roleByKey(t, s, key); r.Name != name {
			t.Errorf("role %q name = %q, want %q", key, r.Name, name)
		}
	}
}

func TestSyncGrantsOnFirstSight(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	perms := []module.Permission{{ID: "pages.edit", Label: "Edit pages", Group: "Pages", Defaults: []string{"editor"}}}
	if err := s.SyncPermissions(ctx, perms); err != nil {
		t.Fatal(err)
	}
	if !has(roleByKey(t, s, "admin"), "pages.edit") || !has(roleByKey(t, s, "editor"), "pages.edit") {
		t.Error("admin and editor must have pages.edit")
	}
	if has(roleByKey(t, s, "author"), "pages.edit") {
		t.Error("author must not have pages.edit")
	}
}

func TestSyncRespectsRemoval(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	perms := []module.Permission{{ID: "pages.edit", Defaults: []string{"editor"}}}
	if err := s.SyncPermissions(ctx, perms); err != nil {
		t.Fatal(err)
	}
	ed := roleByKey(t, s, "editor")
	if _, err := s.UpdateRole(ctx, ed.ID, ed.Name, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncPermissions(ctx, perms); err != nil {
		t.Fatal(err)
	}
	if has(roleByKey(t, s, "editor"), "pages.edit") {
		t.Error("removed grant came back after a second sync")
	}
}

// Site owner gets what names it in Defaults on first sight, never what does not (admin gets everything).
func TestSyncGrantsSiteOwnerOnFirstSight(t *testing.T) {
	s, _, _ := testStore(t)
	perms := []module.Permission{{ID: "pages.edit", Defaults: []string{"editor", "site_owner"}}, {ID: "modules.manage"}}
	if err := s.SyncPermissions(context.Background(), perms); err != nil {
		t.Fatal(err)
	}
	if so := roleByKey(t, s, "site_owner"); !has(so, "pages.edit") || has(so, "modules.manage") {
		t.Errorf("site owner = %v; want pages.edit without modules.manage", so.Permissions)
	}
	if a := roleByKey(t, s, "admin"); !has(a, "pages.edit") || !has(a, "modules.manage") {
		t.Errorf("admin = %v", a.Permissions)
	}
}

func TestSyncRespectsSiteOwnerRemoval(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	perms := []module.Permission{{ID: "pages.edit", Defaults: []string{"site_owner"}}}
	if err := s.SyncPermissions(ctx, perms); err != nil {
		t.Fatal(err)
	}
	so := roleByKey(t, s, "site_owner")
	if _, err := s.UpdateRole(ctx, so.ID, so.Name, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncPermissions(ctx, perms); err != nil {
		t.Fatal(err)
	}
	if has(roleByKey(t, s, "site_owner"), "pages.edit") {
		t.Error("removed grant came back after a second sync")
	}
}

// A deleted Site owner is not re-created, and a permission that names it still syncs.
func TestSyncAfterSiteOwnerDeleted(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	if err := s.DeleteRole(ctx, roleByKey(t, s, "site_owner").ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncPermissions(ctx, []module.Permission{{ID: "pages.edit", Defaults: []string{"site_owner"}}}); err != nil {
		t.Fatal(err)
	}
	roles, err := s.ListRoles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		if r.Key == "site_owner" {
			t.Errorf("site owner came back: %+v", r)
		}
	}
}

func TestRoleCRUD(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	r, err := s.CreateRole(ctx, "Proofreader", []string{"b.x", "a.y", "a.y"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Key != "" || r.Name != "Proofreader" || !reflect.DeepEqual(r.Permissions, []string{"a.y", "b.x"}) {
		t.Errorf("created = %+v", r)
	}
	if _, err := s.CreateRole(ctx, "Proofreader", nil); !errors.Is(err, ErrRoleName) {
		t.Errorf("duplicate create: %v", err)
	}
	if _, err := s.CreateRole(ctx, "  ", nil); !errors.Is(err, ErrRoleName) {
		t.Errorf("blank name: %v", err)
	}
	r, err = s.UpdateRole(ctx, r.ID, "Localizer", []string{"c.z"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "Localizer" || !reflect.DeepEqual(r.Permissions, []string{"c.z"}) {
		t.Errorf("updated = %+v", r)
	}
	if _, err := s.UpdateRole(ctx, r.ID, "Editor", nil); !errors.Is(err, ErrRoleName) {
		t.Errorf("rename to taken name: %v", err)
	}
	if _, err := s.UpdateRole(ctx, 9999, "Nope", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("update unknown: %v", err)
	}
	if got := roleByKey(t, s, "admin"); got.Name != "Admin" {
		t.Errorf("admin = %+v", got)
	}
}

func TestDeleteRoleInUse(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "a@site.test", false)
	site := mustSite(t, s, "one")
	used, _ := s.CreateRole(ctx, "Used", []string{"a.b"})
	free, _ := s.CreateRole(ctx, "Free", nil)
	if err := s.SetSiteRole(ctx, u.ID, site, &used.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRole(ctx, used.ID); !errors.Is(err, ErrRoleInUse) {
		t.Errorf("assigned role: %v", err)
	}
	if got := roleByKey(t, s, "admin"); got.Users != 0 {
		t.Errorf("admin users = %d", got.Users)
	}
	roles, _ := s.ListRoles(ctx)
	for _, r := range roles {
		if r.ID == used.ID && r.Users != 1 {
			t.Errorf("used role users = %d", r.Users)
		}
	}
	if err := s.DeleteRole(ctx, free.ID); err != nil {
		t.Errorf("unassigned role: %v", err)
	}
	if err := s.DeleteRole(ctx, free.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("already deleted: %v", err)
	}
}

func TestOneRolePerSite(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "a@site.test", false)
	site := mustSite(t, s, "one")
	ed, au := roleByKey(t, s, "editor"), roleByKey(t, s, "author")
	for _, id := range []int64{ed.ID, au.ID} {
		id := id
		if err := s.SetSiteRole(ctx, u.ID, site, &id); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.UserSiteRoles(ctx, u.ID)
	if err != nil || !reflect.DeepEqual(got, map[int64]int64{site: au.ID}) {
		t.Errorf("roles = %v, %v", got, err)
	}
	members, err := s.SiteMembers(ctx, site)
	if err != nil || len(members) != 1 || members[0].ID != u.ID || members[0].RoleID != au.ID {
		t.Errorf("members = %+v, %v", members, err)
	}
	if err := s.SetSiteRole(ctx, u.ID, site, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.UserSiteRoles(ctx, u.ID); len(got) != 0 {
		t.Errorf("after removal: %v", got)
	}
	if err := s.SetSiteRole(ctx, u.ID, 9999, &ed.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown site: %v", err)
	}
}

func TestCan(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	perms := []module.Permission{
		{ID: "pages.edit", Defaults: []string{"editor"}},
		{ID: "pages.publish"},
	}
	if err := s.SyncPermissions(ctx, perms); err != nil {
		t.Fatal(err)
	}
	az := NewRoleAuthorizer(s, func() []string { return []string{"pages.edit", "pages.publish"} })
	site1, site2 := mustSite(t, s, "one"), mustSite(t, s, "two")
	owner := mustUser(t, s, "o@site.test", true)
	ed := mustUser(t, s, "e@site.test", false)
	nobody := mustUser(t, s, "n@site.test", false)
	er := roleByKey(t, s, "editor")
	if err := s.SetSiteRole(ctx, ed.ID, site1, &er.ID); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		u    User
		site int64
		perm string
		want bool
	}{
		{"owner any perm site1", owner, site1, "pages.publish", true},
		{"owner any perm site2", owner, site2, "pages.edit", true},
		{"owner unknown perm", owner, site1, "no.such", false},
		{"editor allowed", ed, site1, "pages.edit", true},
		{"editor not granted", ed, site1, "pages.publish", false},
		{"editor other site", ed, site2, "pages.edit", false},
		{"no role", nobody, site1, "pages.edit", false},
		{"unknown perm", ed, site1, "no.such", false},
	}
	for _, c := range cases {
		got, err := az.Can(ctx, c.u, c.site, c.perm)
		if err != nil || got != c.want {
			t.Errorf("%s: Can = %v, %v; want %v", c.name, got, err, c.want)
		}
	}
	if got, err := s.SitePermissions(ctx, ed, site1); err != nil || !reflect.DeepEqual(got, []string{"pages.edit"}) {
		t.Errorf("editor perms = %v, %v", got, err)
	}
	if got, err := s.SitePermissions(ctx, nobody, site1); err != nil || len(got) != 0 {
		t.Errorf("no-role perms = %v, %v", got, err)
	}
	if got, err := s.SitePermissions(ctx, owner, site2); err != nil || !reflect.DeepEqual(got, []string{"pages.edit", "pages.publish"}) {
		t.Errorf("owner perms = %v, %v", got, err)
	}
}

// memberFixture makes a user with a membership on a fresh site.
func memberFixture(t *testing.T, s *Store) (userID, siteID int64) {
	t.Helper()
	ctx := context.Background()
	u := mustUser(t, s, "tr@b.c", false)
	site := mustSite(t, s, "s")
	role := roleByKey(t, s, "editor")
	if err := s.SetSiteRole(ctx, u.ID, site, &role.ID); err != nil {
		t.Fatal(err)
	}
	return u.ID, site
}

func TestSiteLocalesRoundTrip(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	uid, sid := memberFixture(t, s)

	if got, err := s.SiteLocales(ctx, uid, sid); err != nil || got != nil {
		t.Fatalf("fresh membership: %v, %v; want nil", got, err)
	}
	if err := s.SetSiteLocales(ctx, uid, sid, []string{"en", "de", "en"}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SiteLocales(ctx, uid, sid); err != nil || !reflect.DeepEqual(got, []string{"de", "en"}) {
		t.Fatalf("after set: %v, %v; want [de en]", got, err)
	}
	members, err := s.SiteMembers(ctx, sid)
	if err != nil || len(members) != 1 || !reflect.DeepEqual(members[0].Locales, []string{"de", "en"}) {
		t.Fatalf("members: %+v, %v", members, err)
	}
	if err := s.SetSiteLocales(ctx, uid, sid, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SiteLocales(ctx, uid, sid); err != nil || got != nil {
		t.Fatalf("after clear: %v, %v; want nil", got, err)
	}
	if got, err := s.SiteLocales(ctx, uid, sid+99); err != nil || got != nil {
		t.Fatalf("non-member: %v, %v; want nil", got, err)
	}
	if err := s.SetSiteLocales(ctx, uid, sid+99, []string{"en"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("no membership: %v, want ErrNotFound", err)
	}
}

func TestSiteLocalesClearedWithMembership(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	uid, sid := memberFixture(t, s)
	if err := s.SetSiteLocales(ctx, uid, sid, []string{"de"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSiteRole(ctx, uid, sid, nil); err != nil {
		t.Fatal(err)
	}
	role := roleByKey(t, s, "editor")
	if err := s.SetSiteRole(ctx, uid, sid, &role.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SiteLocales(ctx, uid, sid); err != nil || got != nil {
		t.Fatalf("re-added membership: %v, %v; want nil", got, err)
	}
}

func TestSiteLocalesBadJSONFailsClosed(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	uid, sid := memberFixture(t, s)
	if _, err := s.db.ExecContext(ctx, "UPDATE core_user_site_roles SET locales = 'not json' WHERE user_id = ?", uid); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SiteLocales(ctx, uid, sid); err == nil {
		t.Errorf("SiteLocales = %v, nil; want an error", got)
	}
	if _, err := s.SiteMembers(ctx, sid); err == nil {
		t.Error("SiteMembers: want an error")
	}
}

func TestSitePublishers(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	if err := s.SyncPermissions(ctx, []module.Permission{
		{ID: "pages.edit", Label: "Edit", Group: "Pages", Defaults: []string{"editor"}},
		{ID: "pages.publish", Label: "Publish", Group: "Pages", Defaults: []string{"editor"}},
	}); err != nil {
		t.Fatal(err)
	}
	sid := mustSite(t, s, "one")
	otherSite := mustSite(t, s, "two")
	editorRole := roleByKey(t, s, "editor")
	authorRole := roleByKey(t, s, "author")

	owner, err := s.CreateUser(ctx, "owner@x.test", "Owner", goodPw, true)
	if err != nil {
		t.Fatal(err)
	}
	// Owner also has a site role: must not be duplicated.
	if err := s.SetSiteRole(ctx, owner.ID, sid, &editorRole.ID); err != nil {
		t.Fatal(err)
	}
	disabledOwner, err := s.CreateUser(ctx, "off-owner@x.test", "Off", goodPw, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetDisabled(ctx, disabledOwner.ID, true); err != nil {
		t.Fatal(err)
	}
	pubAll, err := s.CreateUser(ctx, "pub@x.test", "Pub", goodPw, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSiteRole(ctx, pubAll.ID, sid, &editorRole.ID); err != nil {
		t.Fatal(err)
	}
	pubUK, err := s.CreateUser(ctx, "pub-uk@x.test", "Pub UK", goodPw, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSiteMember(ctx, pubUK.ID, sid, editorRole.ID, []string{"uk"}); err != nil {
		t.Fatal(err)
	}
	pubOtherSite, err := s.CreateUser(ctx, "other@x.test", "Other", goodPw, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSiteRole(ctx, pubOtherSite.ID, otherSite, &editorRole.ID); err != nil {
		t.Fatal(err)
	}
	author, err := s.CreateUser(ctx, "author@x.test", "Author", goodPw, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSiteRole(ctx, author.ID, sid, &authorRole.ID); err != nil {
		t.Fatal(err)
	}

	gotEN, err := s.SitePublishers(ctx, sid, "pages.publish", "en")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{owner.ID, pubAll.ID}; !reflect.DeepEqual(userIDs(gotEN), want) {
		t.Errorf("en publishers = %v, want %v", userIDs(gotEN), want)
	}

	gotUK, err := s.SitePublishers(ctx, sid, "pages.publish", "uk")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{owner.ID, pubAll.ID, pubUK.ID}; !reflect.DeepEqual(userIDs(gotUK), want) {
		t.Errorf("uk publishers = %v, want %v", userIDs(gotUK), want)
	}

	if empty, err := s.SitePublishers(ctx, sid, "", "en"); err != nil || len(empty) != 0 {
		t.Errorf("empty perm = %v, %v; want empty", empty, err)
	}
}

func userIDs(us []User) []int64 {
	out := make([]int64, len(us))
	for i, u := range us {
		out[i] = u.ID
	}
	return out
}
