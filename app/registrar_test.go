package app

import (
	"context"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/db/dbtest"
	"openholm.com/core/module"
)

// A module without the migrations directory of the database's dialect fails to register.
func TestRegistrarMigrationsNeedDialectDir(t *testing.T) {
	dir, other := "sqlite", "postgres"
	if dbtest.Postgres() {
		dir, other = other, dir
	}
	files := fstest.MapFS{other + "/00001_t.sql": {Data: []byte("-- +goose Up\nCREATE TABLE m_t (x INTEGER);\n")}}
	_, err := New(context.Background(), testConfig(t), regMod{"m", func(r module.Registrar) { r.Migrations(files) }})
	if want := `module "m": no ` + dir + ` migrations`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("New = %v, want %q", err, want)
	}

	// A directory without SQL files counts as missing.
	for name, empty := range map[string]*fstest.MapFile{
		"empty dir":   {Mode: fs.ModeDir},
		"no sql file": {Data: []byte("notes\n")},
	} {
		path := dir
		if empty.Mode&fs.ModeDir == 0 {
			path = dir + "/README"
		}
		files := fstest.MapFS{other + "/00001_t.sql": files[other+"/00001_t.sql"], path: empty}
		_, err := New(context.Background(), testConfig(t), regMod{"m", func(r module.Registrar) { r.Migrations(files) }})
		if want := `module "m": no ` + dir + ` migrations`; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: New = %v, want %q", name, err, want)
		}
	}
}

// peopleMod keeps the core's people lookup and registers two permissions.
type peopleMod struct{ p module.People }

func (m *peopleMod) Info() module.Info { return module.Info{Name: "pplmod", Version: "0.1.0"} }
func (m *peopleMod) Register(r module.Registrar) error {
	r.Permission(module.Permission{ID: "pplmod.edit", Label: "Edit", Group: "Ppl"})
	r.Permission(module.Permission{ID: "pplmod.view", Label: "View", Group: "Ppl"})
	m.p = r.People()
	return nil
}

func TestRegistrarPeople(t *testing.T) {
	ctx := context.Background()
	m := &peopleMod{}
	a, _, _ := newApp(t, m)
	s := createSite(t, a, "p.localhost", "t")
	other := createSite(t, a, "q.localhost", "t")

	owner, err := a.auth.CreateUser(ctx, "owner@site.test", "Owner", "correct horse battery", true)
	if err != nil {
		t.Fatal(err)
	}
	user := func(email string, perms ...string) int64 {
		t.Helper()
		u, err := a.auth.CreateUser(ctx, email, "N "+email, "correct horse battery", false)
		if err != nil {
			t.Fatal(err)
		}
		r, err := a.auth.CreateRole(ctx, "R "+email, perms)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.auth.SetSiteRole(ctx, u.ID, s.ID, &r.ID); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	tr := user("tr@site.test", "pplmod.edit")
	if err := a.auth.SetSiteLocales(ctx, tr, s.ID, []string{"en"}); err != nil {
		t.Fatal(err)
	}
	au := user("au@site.test", "pplmod.view")

	got, err := m.p.Members(ctx, s.ID, "pplmod.edit")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, g := range got {
		ids = append(ids, g.ID)
		switch g.ID {
		case owner.ID:
			if g.Locales != nil || g.Email != "owner@site.test" || g.Role != "Owner" {
				t.Errorf("owner = %+v, want unscoped, role Owner", g)
			}
		case tr:
			if !slices.Equal(g.Locales, []string{"en"}) || g.Name == "" || g.Role != "R tr@site.test" {
				t.Errorf("translator = %+v, want locales [en], role R tr@site.test", g)
			}
		}
	}
	if !slices.Equal(ids, []int64{owner.ID, tr}) {
		t.Errorf("members with pplmod.edit = %v, want owner %d and translator %d (not author %d)", ids, owner.ID, tr, au)
	}
	// An owner who also has a role row on the site is still "Owner".
	owner2, err := a.auth.CreateUser(ctx, "owner2@site.test", "Owner Two", "correct horse battery", true)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := a.auth.CreateRole(ctx, "Custom", []string{"pplmod.edit"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.auth.SetSiteRole(ctx, owner2.ID, s.ID, &r2.ID); err != nil {
		t.Fatal(err)
	}
	got, err = m.p.Members(ctx, s.ID, "pplmod.edit")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range got {
		if g.ID == owner2.ID && g.Role != "Owner" {
			t.Errorf("owner with a role row = %+v, want role Owner", g)
		}
	}
	// Another site: the translator has no role there; the owner still holds every permission.
	if got, _ := m.p.Members(ctx, other.ID, "pplmod.edit"); len(got) != 2 || got[0].ID != owner.ID || got[1].ID != owner2.ID {
		t.Errorf("members on the other site = %+v, want the owners only", got)
	}

	// Can matches the Authorizer.
	authz := a.Authorizer()
	for _, c := range []struct {
		id   int64
		site int64
		perm string
	}{{owner.ID, s.ID, "pplmod.edit"}, {tr, s.ID, "pplmod.edit"}, {tr, s.ID, "pplmod.view"}, {au, s.ID, "pplmod.edit"},
		{au, s.ID, "pplmod.view"}, {tr, other.ID, "pplmod.edit"}, {tr, s.ID, "nobody.registered"}} {
		u, err := a.auth.UserByID(ctx, c.id)
		if err != nil {
			t.Fatal(err)
		}
		want, err := authz.Can(ctx, u, c.site, c.perm)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.p.Can(ctx, c.id, c.site, c.perm); err != nil || got != want {
			t.Errorf("Can(%d, %d, %s) = %v, %v; authorizer says %v", c.id, c.site, c.perm, got, err, want)
		}
	}
	if ok, err := m.p.Can(ctx, 9999, s.ID, "pplmod.edit"); err != nil || ok {
		t.Errorf("Can of an unknown user = %v, %v; want false, nil", ok, err)
	}

	// Locales and Person.
	if l, err := m.p.Locales(ctx, tr, s.ID); err != nil || !slices.Equal(l, []string{"en"}) {
		t.Errorf("Locales(translator) = %v, %v", l, err)
	}
	if l, err := m.p.Locales(ctx, owner.ID, s.ID); err != nil || l != nil {
		t.Errorf("Locales(owner) = %v, %v; want nil", l, err)
	}
	if l, err := m.p.Locales(ctx, au, s.ID); err != nil || l != nil {
		t.Errorf("Locales(author) = %v, %v; want nil", l, err)
	}
	if p, ok, err := m.p.Person(ctx, tr); err != nil || !ok || p.Email != "tr@site.test" || p.Disabled {
		t.Errorf("Person = %+v, %v, %v", p, ok, err)
	}
	if _, ok, err := m.p.Person(ctx, 9999); err != nil || ok {
		t.Errorf("Person(unknown) ok = %v, err = %v; want false, nil", ok, err)
	}
}
