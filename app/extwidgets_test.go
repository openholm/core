package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"openholm.com/core/module"
)

func TestModuleWidgets(t *testing.T) {
	schema := `{"type":"object","properties":{
  "logo": {"type":"string","x-openholm-widget":"media"},
  "hours": {"type":"array","items":{"$ref":"#/$defs/row"}},
  "map": {"type":"object","x-openholm-widget":"geo.map"},
  "alt": {"oneOf":[{"type":"string","x-openholm-widget":"geo.map"},{"type":"null"}]}
},
"$defs":{"row":{"type":"object","properties":{"opens":{"type":"string","x-openholm-widget":"organization.time"}}}}}`
	got := moduleWidgets(json.RawMessage(schema))
	slices.Sort(got)
	want := []string{"geo.map", "geo.map", "organization.time"}
	if !slices.Equal(got, want) {
		t.Errorf("moduleWidgets = %v, want %v", got, want)
	}
	if got := moduleWidgets(nil); len(got) != 0 {
		t.Errorf("nil schema: %v", got)
	}
}

func TestCheckWidgetNames(t *testing.T) {
	quietLogs(t)
	const field = `{"type":"object","properties":{"hours":{"type":"array","x-openholm-widget":"shop.hours"},"logo":{"type":"string","x-openholm-widget":"media"}}}`
	settingsMod := extMod{"x", nil, func(r module.Registrar) {
		r.Settings(module.SettingsGroup{ID: "g", Label: "G", Owner: true, Schema: json.RawMessage(field)})
	}}
	collMod := extMod{"x", nil, func(r module.Registrar) {
		d := pagesDef(module.CollectionPerms{})
		d.Fields = json.RawMessage(field)
		r.Collection(d)
	}}
	blockMod := extMod{"x", nil, func(r module.Registrar) {
		d := pagesDef(module.CollectionPerms{})
		d.Blocks = func(string) map[string]module.BlockSchema {
			return map[string]module.BlockSchema{"hero": {Label: "Hero", Schema: json.RawMessage(field)}}
		}
		r.Collection(d)
	}}
	shop := extMod{"shop", sdkReq, func(r module.Registrar) { r.AdminExtension(viteDist(), "src/index.tsx") }}
	plainShop := extMod{"shop", nil, func(module.Registrar) {}}
	for name, c := range map[string]struct {
		mods []module.Module
		want string // "" passes
	}{
		"settings group":        {[]module.Module{settingsMod}, `module "x": settings group "g": widget "shop.hours" needs module "shop" to serve an admin extension`},
		"collection fields":     {[]module.Module{collMod}, `module "x": collection "pages.page": widget "shop.hours" needs module "shop" to serve an admin extension`},
		"module block":          {[]module.Module{blockMod}, `module "x": block "hero": widget "shop.hours" needs module "shop" to serve an admin extension`},
		"module without bundle": {[]module.Module{plainShop, settingsMod}, `widget "shop.hours" needs module "shop" to serve an admin extension`},
		"settings, served":      {[]module.Module{shop, settingsMod}, ""},
		"collection, served":    {[]module.Module{shop, collMod}, ""},
		"module block, served":  {[]module.Module{shop, blockMod}, ""},
	} {
		_, err := New(context.Background(), testConfig(t), c.mods...)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: New = %v", name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: New = %v, want %q", name, err, c.want)
		}
	}
}
