package app

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/module"
)

// extMod is a module with requirements whose Register runs fn.
type extMod struct {
	name     string
	requires map[string]string
	fn       func(r module.Registrar)
}

func (m extMod) Info() module.Info {
	return module.Info{Name: m.name, Version: "0.1.0", Requires: m.requires}
}
func (m extMod) Register(r module.Registrar) error {
	m.fn(r)
	return nil
}

var sdkReq = map[string]string{"admin-sdk": "^0.1"}

// viteDist is a Vite build of an extension: entry src/index.tsx imports a shared chunk, both with CSS.
func viteDist() fstest.MapFS {
	return fstest.MapFS{
		".vite/manifest.json": {Data: []byte(`{
  "src/index.tsx": {"file": "assets/index-3f2a.js", "src": "src/index.tsx", "isEntry": true,
    "imports": ["_part-1.js", "_part-2.js"], "css": ["assets/index-aa.css"]},
  "_part-1.js": {"file": "assets/part-1.js", "imports": ["_part-2.js"], "css": ["assets/part-1.css", "assets/index-aa.css"]},
  "_part-2.js": {"file": "assets/part-2.js", "css": ["assets/part-2.css"]},
  "src/other.tsx": {"file": "assets/other.js", "src": "src/other.tsx"}
}`)},
		"assets/index-3f2a.js": {Data: []byte("export default {}")},
	}
}

func TestParseViteManifest(t *testing.T) {
	js, css, err := parseViteManifest(viteDist(), "src/index.tsx")
	if err != nil {
		t.Fatal(err)
	}
	if js != "assets/index-3f2a.js" {
		t.Errorf("js = %q", js)
	}
	want := []string{"assets/index-aa.css", "assets/part-1.css", "assets/part-2.css"}
	if !reflect.DeepEqual(css, want) {
		t.Errorf("css = %v, want %v", css, want)
	}

	// An entry without CSS has an empty, not nil, list.
	files := fstest.MapFS{".vite/manifest.json": {Data: []byte(`{"src/index.tsx": {"file": "a.js", "isEntry": true}}`)}}
	if _, css, err := parseViteManifest(files, "src/index.tsx"); err != nil || css == nil || len(css) != 0 {
		t.Errorf("no css: %v, %v", css, err)
	}

	for name, c := range map[string]struct {
		files fstest.MapFS
		entry string
		want  string
	}{
		"missing":   {fstest.MapFS{}, "src/index.tsx", ".vite/manifest.json"},
		"bad json":  {fstest.MapFS{".vite/manifest.json": {Data: []byte("{")}}, "src/index.tsx", ".vite/manifest.json"},
		"absent":    {viteDist(), "src/none.tsx", `entry "src/none.tsx" is not in the Vite manifest`},
		"not entry": {viteDist(), "src/other.tsx", `"src/other.tsx" is not an entry of the Vite manifest`},
	} {
		if _, _, err := parseViteManifest(c.files, c.entry); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}

func TestAdminExtensionErrors(t *testing.T) {
	quietLogs(t)
	for name, c := range map[string]struct {
		mod  module.Module
		want string
	}{
		"second call": {extMod{"x", sdkReq, func(r module.Registrar) {
			r.AdminExtension(viteDist(), "src/index.tsx")
			r.AdminExtension(viteDist(), "src/index.tsx")
		}}, `module "x": AdminExtension called more than once`},
		"nil fs": {extMod{"x", sdkReq, func(r module.Registrar) {
			r.AdminExtension(nil, "src/index.tsx")
		}}, `module "x": AdminExtension needs the files of the build`},
		"no manifest": {extMod{"x", sdkReq, func(r module.Registrar) {
			r.AdminExtension(fstest.MapFS{}, "src/index.tsx")
		}}, `module "x": admin extension: `},
		"entry absent": {extMod{"x", sdkReq, func(r module.Registrar) {
			r.AdminExtension(viteDist(), "src/main.tsx")
		}}, `entry "src/main.tsx" is not in the Vite manifest`},
		"no admin-sdk requirement": {extMod{"x", nil, func(r module.Registrar) {
			r.AdminExtension(viteDist(), "src/index.tsx")
		}}, `module "x" serves an admin extension but does not require "admin-sdk"`},
	} {
		_, err := New(context.Background(), testConfig(t), c.mod)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: New = %v, want %q", name, err, c.want)
		}
	}
}

func TestAdminExtensionRegistered(t *testing.T) {
	quietLogs(t)
	a, _, _ := newApp(t, extMod{"seo", sdkReq, func(r module.Registrar) {
		r.AdminExtension(viteDist(), "src/index.tsx")
	}})
	ext, ok := a.extensionOf("seo")
	if !ok {
		t.Fatal("no extension for seo")
	}
	if ext.js != "assets/index-3f2a.js" || len(ext.css) != 3 || ext.entry != "src/index.tsx" {
		t.Errorf("extension = %+v", ext)
	}
	// The source dir is the calling module's dir, so dev can read a rebuilt dist from it: here the
	// caller is this test file's dir, which holds the core's admin/ one level up.
	if !strings.HasSuffix(ext.srcDir, "/core") && ext.srcDir != "" {
		t.Errorf("srcDir = %q", ext.srcDir)
	}
	if _, ok := a.extensionOf("other"); ok {
		t.Error("extension for a module that serves none")
	}
}

func TestScreenItemRules(t *testing.T) {
	quietLogs(t)
	item := func(route, screen string) module.MenuItem {
		return module.MenuItem{Section: module.SectionSiteGeneral, ID: "r", Label: "R", Route: route, Screen: screen}
	}
	withExt := func(it module.MenuItem) module.Module {
		return extMod{"seo", sdkReq, func(r module.Registrar) {
			r.AdminExtension(viteDist(), "src/index.tsx")
			r.AdminMenu(it)
		}}
	}
	for name, c := range map[string]struct {
		mod  module.Module
		want string // "" passes
	}{
		"no extension": {extMod{"seo", nil, func(r module.Registrar) {
			r.AdminMenu(item("/x/seo/redirects", "redirects"))
		}}, `module "seo": menu item "r" names screen "redirects" but the module serves no admin extension`},
		"route outside /x": {withExt(item("/settings/x", "x")), `menu item "r": a screen's route must be /x/seo or start with /x/seo/`},
		"other module":     {withExt(item("/x/forms/inbox", "x")), `a screen's route must be /x/seo`},
		"prefix only":      {withExt(item("/x/seox", "x")), `a screen's route must be /x/seo`},
		"module root":      {withExt(item("/x/seo", "home")), ""},
		"nested":           {withExt(item("/x/seo/redirects", "redirects")), ""},
	} {
		_, err := New(context.Background(), testConfig(t), c.mod)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: New = %v", name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: New = %v, want %q", name, err, c.want)
		}
	}
}
