package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"openholm.com/core/adminapi"
	"openholm.com/core/config"
	"openholm.com/core/module"
)

// stubColl is a Collection that stores nothing.
type stubColl struct{}

func (stubColl) List(context.Context, int64, string) ([]module.Entry, error) { return nil, nil }
func (stubColl) Get(context.Context, int64, string) (module.Entry, error)    { return module.Entry{}, nil }
func (stubColl) Create(context.Context, module.SaveInput) (module.Entry, error) {
	return module.Entry{}, nil
}
func (stubColl) Update(context.Context, string, module.SaveInput) (module.Entry, error) {
	return module.Entry{}, nil
}
func (stubColl) Publish(context.Context, int64, string, string, string, int64) (module.Entry, error) {
	return module.Entry{}, nil
}
func (stubColl) Unpublish(context.Context, int64, string, string, int64) (module.Entry, error) {
	return module.Entry{}, nil
}
func (stubColl) Discard(context.Context, int64, string, string, int64) (module.Entry, error) {
	return module.Entry{}, nil
}
func (stubColl) Restore(context.Context, int64, string, int64, string, int64) (module.Entry, error) {
	return module.Entry{}, nil
}
func (stubColl) History(context.Context, int64, string) ([]module.Revision, error) { return nil, nil }
func (stubColl) Revision(context.Context, int64, string, int64) (module.Revision, error) {
	return module.Revision{}, nil
}
func (stubColl) Delete(context.Context, int64, string, string, int64) (string, error) {
	return "", nil
}
func (stubColl) DeleteDocument(context.Context, int64, string, string, int64) (string, []module.Entry, error) {
	return "", nil, nil
}
func (stubColl) Trash(context.Context, int64) ([]module.TrashedDoc, error) { return nil, nil }
func (stubColl) RestoreTrash(context.Context, int64, string, map[string]string, int64) ([]module.Entry, error) {
	return nil, nil
}
func (stubColl) PurgeTrash(context.Context, int64, string) ([]module.Entry, error) { return nil, nil }
func (stubColl) PurgeTrashBefore(context.Context, time.Time) ([]module.Entry, error) {
	return nil, nil
}
func (stubColl) Translate(context.Context, int64, string, string, string, int64) (module.Entry, error) {
	return module.Entry{}, nil
}
func (stubColl) MarkUpToDate(context.Context, int64, string, string, int, int64) (module.Entry, error) {
	return module.Entry{}, nil
}

// regMod runs fn in Register.
type regMod struct {
	name string
	fn   func(r module.Registrar)
}

func (m regMod) Info() module.Info { return module.Info{Name: m.name, Version: "0.1.0"} }
func (m regMod) Register(r module.Registrar) error {
	m.fn(r)
	return nil
}

func pagesDef(perms module.CollectionPerms) module.CollectionDef {
	return module.CollectionDef{Type: "pages.page", Label: "Pages", Section: "content", Perms: perms, Impl: stubColl{}}
}

func TestRegistrarCollectionErrors(t *testing.T) {
	quietLogs(t)
	perm := func(id string) func(r module.Registrar) {
		return func(r module.Registrar) { r.Permission(module.Permission{ID: id}) }
	}
	cases := map[string]struct {
		mods []module.Module
		want string // part of the message, besides the module name
	}{
		"duplicate type": {[]module.Module{
			regMod{"a", func(r module.Registrar) { r.Collection(pagesDef(module.CollectionPerms{})) }},
			regMod{"b", func(r module.Registrar) { r.Collection(pagesDef(module.CollectionPerms{})) }},
		}, `"pages.page"`},
		"unknown section": {[]module.Module{regMod{"b", func(r module.Registrar) {
			d := pagesDef(module.CollectionPerms{})
			d.Section = "nowhere"
			r.Collection(d)
		}}}, `"nowhere"`},
		"description field not always used": {[]module.Module{regMod{"b", func(r module.Registrar) {
			d := pagesDef(module.CollectionPerms{})
			d.Fields = json.RawMessage(`{"type":"object","properties":{"description":{"type":"string"}}}`)
			r.Collection(d)
		}}}, `collection "pages.page": field "description" (description) must be required or "x-openholm-always"`},
		"list field not always used": {[]module.Module{regMod{"b", func(r module.Registrar) {
			d := pagesDef(module.CollectionPerms{})
			d.Fields = json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string"},"cover":{"type":"object","x-openholm-always":true}}}`)
			d.ListFields = []string{"cover", "summary"}
			r.Collection(d)
		}}}, `collection "pages.page": field "summary" (list) must be required or "x-openholm-always"`},
		"unregistered permission": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.Collection(pagesDef(module.CollectionPerms{Edit: "pages.edit"}))
		}}}, `"pages.edit"`},
		"unregistered menu permission": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.AdminMenu(module.MenuItem{Section: module.SectionSiteGeneral, ID: "x", Label: "X", Route: "/x", Perm: "x.manage"})
		}}}, `"x.manage"`},
		"unknown menu section": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.AdminMenu(module.MenuItem{Section: "nowhere", ID: "x", Label: "X", Route: "/x"})
		}}}, `"nowhere"`},
		"unknown menu group": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.AdminMenu(module.MenuItem{Section: module.SectionContent, Group: "saved", ID: "x", Label: "X", Route: "/x"})
		}}}, `menu item "x": unknown group "saved" in section "content"`},
		"group outside content": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.AdminMenu(module.MenuItem{Section: module.SectionSiteGeneral, Group: module.GroupTypes, ID: "x", Label: "X", Route: "/x"})
		}}}, `menu item "x": unknown group "types" in section "site.general"`},
		"panel group bad id": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.PanelGroup(module.PanelGroup{ID: "Blog", Label: "Blog"})
		}}}, `panel group "Blog": id must be`},
		"panel group foreign id": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.PanelGroup(module.PanelGroup{ID: "blog", Label: "Blog"})
		}}}, `panel group "blog": id must be "b" or start with "b_"`},
		"panel group fixed id": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.PanelGroup(module.PanelGroup{ID: "workflow", Label: "W"})
		}}}, `panel group "workflow": reserved`},
		"panel group no label": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.PanelGroup(module.PanelGroup{ID: "b"})
		}}}, `panel group "b": needs a label`},
		"duplicate panel group": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.PanelGroup(module.PanelGroup{ID: "b", Label: "B"})
			r.PanelGroup(module.PanelGroup{ID: "b", Label: "B"})
		}}}, `panel group "b" already declared`},
		"unknown collection group": {[]module.Module{regMod{"b", func(r module.Registrar) {
			d := pagesDef(module.CollectionPerms{})
			d.Group = "blgo"
			r.Collection(d)
		}}}, `collection "pages.page": unknown group "blgo" in section "content"`},
		"collection group outside content": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.PanelGroup(module.PanelGroup{ID: "b", Label: "B"})
			d := pagesDef(module.CollectionPerms{})
			d.Section, d.Group = module.SectionSiteGeneral, "b"
			r.Collection(d)
		}}}, `collection "pages.page": unknown group "b" in section "site.general"`},
		"unknown collection icon": {[]module.Module{regMod{"b", func(r module.Registrar) {
			d := pagesDef(module.CollectionPerms{})
			d.Icon = "fil"
			r.Collection(d)
		}}}, `collection "pages.page": unknown icon "fil"`},
		"unknown menu icon": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.AdminMenu(module.MenuItem{Section: module.SectionContent, ID: "x", Label: "X", Route: "/x", Icon: "x"})
		}}}, `menu item "x": unknown icon "x"`},
		"old settings section": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.AdminMenu(module.MenuItem{Section: "settings", ID: "x", Label: "X", Route: "/x"})
		}}}, `unknown section "settings"`},
		"settings group in an unknown section": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.Settings(module.SettingsGroup{ID: "x", Label: "X", Section: "nowhere", Schema: json.RawMessage(`{"type":"object"}`)})
		}}}, `settings group "x": unknown section "nowhere"`},
		"installation group in a site section": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.Settings(module.SettingsGroup{ID: "x", Label: "X", Scope: module.ScopeInstallation, Owner: true, Section: module.SectionSiteGeneral, Schema: json.RawMessage(`{"type":"object"}`)})
		}}}, `settings group "x": section "site.general" does not fit scope "installation"`},
		"installation group in a main section": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.Settings(module.SettingsGroup{ID: "x", Label: "X", Scope: module.ScopeInstallation, Owner: true, Section: module.SectionContent, Schema: json.RawMessage(`{"type":"object"}`)})
		}}}, `settings group "x": section "content" does not fit scope "installation"`},
		"site group in the workspace section": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.Settings(module.SettingsGroup{ID: "x", Label: "X", Section: module.SectionWorkspace, Schema: json.RawMessage(`{"type":"object"}`)})
		}}}, `settings group "x": section "workspace" does not fit scope "site"`},
		"site group in a main section": {[]module.Module{regMod{"b", func(r module.Registrar) {
			r.Settings(module.SettingsGroup{ID: "x", Label: "X", Scope: module.ScopeSite, Section: module.SectionMessages, Schema: json.RawMessage(`{"type":"object"}`)})
		}}}, `settings group "x": section "messages" does not fit scope "site"`},
		"duplicate menu item": {[]module.Module{regMod{"b", func(r module.Registrar) {
			it := module.MenuItem{Section: module.SectionWorkspace, ID: "people", Label: "X", Route: "/x"}
			r.AdminMenu(it)
			r.AdminMenu(it)
		}}}, `workspace/people`},
		"no implementation": {[]module.Module{regMod{"b", func(r module.Registrar) {
			d := pagesDef(module.CollectionPerms{})
			d.Impl = nil
			r.Collection(d)
		}}}, `no implementation`},
		"permission registered by nobody, even after a later module": {[]module.Module{
			regMod{"b", func(r module.Registrar) { r.Collection(pagesDef(module.CollectionPerms{Publish: "pages.publish"})) }},
			regMod{"c", perm("pages.edit")},
		}, `"pages.publish"`},
	}
	for name, c := range cases {
		cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
		_, err := New(context.Background(), cfg, c.mods...)
		if err == nil {
			t.Errorf("%s: New succeeded", name)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, `module "b"`) || !strings.Contains(msg, c.want) {
			t.Errorf("%s: error = %v; want module name \"b\" and %s", name, err, c.want)
		}
	}
}

func TestRegistrarCollectionPermissionMayComeLater(t *testing.T) {
	quietLogs(t)
	// The collection is declared before its permissions are registered, and in another module.
	a, _, _ := newApp(t,
		regMod{"pages", func(r module.Registrar) {
			r.Collection(pagesDef(module.CollectionPerms{Edit: "pages.edit", Publish: "pages.publish"}))
			r.AdminMenu(module.MenuItem{Section: module.SectionSiteGeneral, ID: "pages", Label: "Pages", Route: "/pages", Perm: "pages.edit"})
			r.Permission(module.Permission{ID: "pages.edit"})
			r.Permission(module.Permission{ID: "pages.publish"})
		}},
	)
	if got := a.collectionDefs(); len(got) != 1 || got[0].Type != "pages.page" {
		t.Errorf("collections = %+v", got)
	}
	if got := a.menuItems(); len(got) != 1 || got[0].ID != "pages" {
		t.Errorf("menu = %+v", got)
	}
}

func TestRegistrarMenuGroupAccepted(t *testing.T) {
	quietLogs(t)
	a, _, _ := newApp(t, regMod{"m", func(r module.Registrar) {
		r.AdminMenu(module.MenuItem{Section: module.SectionContent, Group: module.GroupWorkflow, ID: "review", Label: "Review", Route: "/review"})
	}})
	if got := a.menuItems(); len(got) != 1 || got[0].Group != module.GroupWorkflow {
		t.Errorf("menu = %+v, want review in workflow", got)
	}
}

// A collection and a menu item may name a group a later module declares: taxonomy registers blog's vocabularies
// before blog declares its group.
func TestRegistrarGroupDeclaredLater(t *testing.T) {
	quietLogs(t)
	a, _, _ := newApp(t,
		regMod{"a", func(r module.Registrar) {
			d := pagesDef(module.CollectionPerms{})
			d.Group = "b"
			r.Collection(d)
			r.AdminMenu(module.MenuItem{Section: module.SectionContent, Group: "b", ID: "extra", Label: "Extra", Route: "/extra"})
		}},
		regMod{"b", func(r module.Registrar) { r.PanelGroup(module.PanelGroup{ID: "b", Label: "B", Order: 15}) }},
	)
	if got := a.panelGroups(); len(got) != 1 || got[0] != (module.PanelGroup{ID: "b", Label: "B", Order: 15}) {
		t.Errorf("panel groups = %+v", got)
	}
	if got := a.collectionDefs(); len(got) != 1 || got[0].Group != "b" {
		t.Errorf("collections = %+v", got)
	}
	if got := a.menuItems(); len(got) != 1 || got[0].Group != "b" {
		t.Errorf("menu = %+v", got)
	}
	if got := a.moduleOf(adminapi.OwnedGroup, "b"); got != "b" {
		t.Errorf("group owner = %q, want b", got)
	}
}
