package app

import (
	"context"
	"strings"
	"testing"

	"openholm.com/core/auth"
	"openholm.com/core/config"
	"openholm.com/core/module"
)

// permMod registers the given permissions.
type permMod struct {
	name  string
	perms []module.Permission
}

func (m permMod) Info() module.Info { return module.Info{Name: m.name, Version: "0.1.0"} }

func (m permMod) Register(r module.Registrar) error {
	for _, p := range m.perms {
		r.Permission(p)
	}
	return nil
}

func TestRegistrarPermissionErrors(t *testing.T) {
	quietLogs(t)
	cases := map[string][]module.Permission{
		"duplicate": {{ID: "pages.edit"}, {ID: "pages.edit"}},
		"core":      {{ID: "users.manage"}},
		"Bad.ID":    {{ID: "Bad.ID"}},
		"nodot":     {{ID: "pages"}},
		"empty":     {{ID: ""}},
	}
	for name, perms := range cases {
		cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
		_, err := New(context.Background(), cfg, permMod{name: "perm", perms: perms})
		if err == nil {
			t.Errorf("%s: New succeeded", name)
			continue
		}
		if msg := err.Error(); !strings.Contains(msg, `module "perm"`) {
			t.Errorf("%s: error lacks module name: %v", name, err)
		}
	}
}

func TestMigrateSyncsCoreAndModulePermissions(t *testing.T) {
	a, _, _ := newApp(t, permMod{name: "perm", perms: []module.Permission{
		{ID: "pages.edit", Label: "Edit", Group: "Pages", Defaults: []string{"editor"}},
	}})
	roles, err := a.auth.ListRoles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, r := range roles {
		got[r.Key] = r.Permissions
	}
	if strings.Join(got["admin"], ",") != "media.manage,media.upload,menus.edit,modules.manage,pages.edit,site.settings,themes.manage,users.manage" {
		t.Errorf("admin perms = %v", got["admin"])
	}
	// The core's menus.edit and media permissions go to editors by default, media.upload to authors too.
	if strings.Join(got["editor"], ",") != "media.manage,media.upload,menus.edit,pages.edit" {
		t.Errorf("editor perms = %v", got["editor"])
	}
	if strings.Join(got["author"], ",") != "media.upload" {
		t.Errorf("author perms = %v", got["author"])
	}
	// Site owner gets the core's permissions but modules.manage; the test module's pages.edit names only editor.
	if strings.Join(got["site_owner"], ",") != "media.manage,media.upload,menus.edit,site.settings,themes.manage,users.manage" {
		t.Errorf("site owner perms = %v", got["site_owner"])
	}
}

// denyAll is a custom Authorizer.
type denyAll struct{}

func (denyAll) Can(context.Context, auth.User, int64, string) (bool, error) { return false, nil }

func TestRunWithAuthorizer(t *testing.T) {
	quietLogs(t)
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
	custom := denyAll{}
	a, err := NewWith(context.Background(), cfg, Options{Authorizer: custom})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.Authorizer() != auth.Authorizer(custom) {
		t.Error("custom authorizer not returned")
	}

	d, err := NewWith(context.Background(), config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Authorizer() == nil {
		t.Error("default authorizer is nil")
	}
}
