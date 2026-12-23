package app

import (
	"encoding/json"
	"strings"
	"testing"

	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// supportsMod is a content type "pages.page" (title required, summary, cover always used) whose module blocks are hero
// (title required, caption) and quote, plus theme "sp"'s pricing on a site with that theme.
func supportsMod() module.Module {
	schema := func(s string) module.BlockSchema { return module.BlockSchema{Label: "x", Schema: json.RawMessage(s)} }
	return regMod{"blocks", func(r module.Registrar) {
		def := pagesDef(module.CollectionPerms{})
		def.TitleField = "title"
		def.Fields = json.RawMessage(`{"type":"object","required":["title"],"properties":{"title":{"type":"string"},` +
			`"summary":{"type":"string"},"cover":{"type":"object","x-openholm-always":true}}}`)
		def.Blocks = func(th string) map[string]module.BlockSchema {
			m := map[string]module.BlockSchema{
				"hero":  schema(`{"type":"object","required":["title"],"properties":{"title":{"type":"string"},"caption":{"type":"string"}}}`),
				"quote": schema(`{"type":"object","properties":{"text":{"type":"string"}}}`),
			}
			if th == "sp" { // the theme's own block, as the blocks module adds it
				m["pricing"] = schema(`{"type":"object"}`)
			}
			return m
		}
		r.Collection(def)
	}}
}

// supportsTheme is theme "sp" with theme.json carrying supports and a block of its own, "pricing".
func supportsTheme(t *testing.T, supports string, files map[string]string) module.Theme {
	t.Helper()
	all := map[string]string{
		"theme.json":                 `{"id":"sp","name":"sp","version":"0.1.0","optional":{"extra":"^0.1"},` + "\n" + `"supports": ` + supports + "}",
		"blocks/pricing.schema.json": `{"label":"Pricing","schema":{"type":"object"}}`,
		"blocks/pricing.html":        `{{define "block/pricing"}}<p>p</p>{{end}}`,
	}
	for k, v := range files {
		all[k] = v
	}
	return goTheme(t, "sp", all, nil)
}

func supportsLines(t *testing.T, supports string, files map[string]string) []string {
	t.Helper()
	withoutCoreDefault(t)
	a := checkApp(t, supportsMod(), supportsTheme(t, supports, files))
	var out []string
	for _, l := range checkLines(t, a, "sp") {
		if strings.Contains(l, "supports") || strings.HasPrefix(l, "starters/") || strings.HasPrefix(l, "patterns/") {
			out = append(out, l)
		}
	}
	return out
}

func TestSupportsClean(t *testing.T) {
	sameLines(t, supportsLines(t, `{"blocks":{"hero":["caption"],"quote":"*"},"types":{"pages.page":["summary"]}}`, nil), nil)
}

func TestSupportsUnknownBlock(t *testing.T) {
	sameLines(t, supportsLines(t, `{"blocks":{"nope":"*"}}`, nil), []string{
		`theme.json:2: warning: supports.blocks: unknown block type "nope" (an optional module not in the build may define it)`,
	})
}

func TestSupportsUnknownBlockError(t *testing.T) {
	withoutCoreDefault(t)
	th := goTheme(t, "sp", map[string]string{"theme.json": `{"id":"sp","name":"sp","version":"0.1.0",` + "\n" + `"supports": {"blocks":{"nope":"*"}}}`}, nil)
	a := checkApp(t, supportsMod(), th)
	sameLines(t, checkLines(t, a, "sp"), []string{`theme.json:2: supports.blocks: unknown block type "nope"`})
}

func TestSupportsUnknownField(t *testing.T) {
	sameLines(t, supportsLines(t, `{"blocks":{"hero":["nope"]},"types":{"pages.page":["nada"]}}`, nil), []string{
		`theme.json:2: supports.blocks.hero: unknown field "nope"`,
		`theme.json:2: supports.types.pages.page: unknown field "nada"`,
	})
}

func TestSupportsThemeBlockListed(t *testing.T) {
	sameLines(t, supportsLines(t, `{"blocks":{"pricing":"*"}}`, nil), []string{
		`theme.json:2: supports.blocks.pricing: a block of the theme itself; leave it out`,
	})
}

func TestSupportsUnknownType(t *testing.T) {
	sameLines(t, supportsLines(t, `{"types":{"x.y":"*"}}`, nil), []string{
		`theme.json:2: warning: supports.types: unknown content type "x.y" (an optional module not in the build may define it)`,
	})
}

func TestSupportsStarter(t *testing.T) {
	starter := `{
  "label": "Landing",
  "type": "pages.page",
  "blocks": [
    {"type": "hero", "data": {"title": "Hi", "caption": "c"}},
    {"type": "quote", "data": {}},
    {"type": "pricing", "data": {}}
  ]
}`
	sameLines(t, supportsLines(t, `{"blocks":{"hero":[]}}`, map[string]string{"starters/landing.json": starter}), []string{
		`starters/landing.json:5: block 0 (hero): field "caption" is not used by the theme (supports.blocks.hero)`,
		`starters/landing.json:6: block 1 (quote): block type "quote" is not in supports.blocks`,
	})
}

func TestSupportsPattern(t *testing.T) {
	pattern := `{
  "label": "Offer",
  "blocks": [
    {"type": "hero", "data": {"title": "Hi", "caption": "c"}},
    {"type": "quote", "data": {}}
  ]
}`
	sameLines(t, supportsLines(t, `{"blocks":{"hero":[]}}`, map[string]string{"patterns/offer.json": pattern}), []string{
		`patterns/offer.json:4: block 0 (hero): field "caption" is not used by the theme (supports.blocks.hero)`,
		`patterns/offer.json:5: block 1 (quote): block type "quote" is not in supports.blocks`,
	})
}

func TestSupportsServeRefused(t *testing.T) {
	withoutCoreDefault(t)
	th := goTheme(t, "sp", map[string]string{"theme.json": `{"id":"sp","name":"sp","version":"0.1.0","supports":{"blocks":{"nope":"*"}}}`}, nil)
	a := checkApp(t, supportsMod(), th)
	err := a.checkSupports()
	if err == nil || !strings.Contains(err.Error(), `theme "sp": supports.blocks: unknown block type "nope"`) {
		t.Errorf("checkSupports = %v, want the unknown block type", err)
	}
	ok := checkApp(t, supportsMod(), supportsTheme(t, `{"blocks":{"hero":"*"}}`, nil))
	if err := ok.checkSupports(); err != nil {
		t.Errorf("clean theme: checkSupports = %v", err)
	}
}

func TestThemeSupportsRegistrar(t *testing.T) {
	withoutCoreDefault(t)
	var got map[string]bool
	mod := regMod{"reader", func(r module.Registrar) {
		r.Ready(func() error {
			got = map[string]bool{}
			for id, s := range r.ThemeSupports() {
				got[id] = s != nil && s.Blocks["hero"].All
			}
			return nil
		})
	}}
	checkApp(t, supportsMod(), mod, supportsTheme(t, `{"blocks":{"hero":"*"}}`, nil))
	if !got["sp"] {
		t.Errorf("ThemeSupports = %v, want sp with hero", got)
	}
}

// In openholm dev an edit of supports restarts the server: the modules read the supports once, at Ready.
func TestDevRestartOnSupportsChange(t *testing.T) {
	m := theme.Manifest{ID: "sp"}
	withSup := m
	withSup.Supports = &theme.Supports{Blocks: map[string]theme.FieldList{"hero": {All: true}}}
	other := m
	other.Supports = &theme.Supports{Blocks: map[string]theme.FieldList{"hero": {Names: []string{"title"}}}}
	if devNeedsRestart(&theme.Theme{Manifest: m}, &theme.Theme{Manifest: m}) {
		t.Error("restart without a change")
	}
	if !devNeedsRestart(&theme.Theme{Manifest: m}, &theme.Theme{Manifest: withSup}) {
		t.Error("no restart when supports appears")
	}
	if !devNeedsRestart(&theme.Theme{Manifest: withSup}, &theme.Theme{Manifest: other}) {
		t.Error("no restart when supports changes")
	}
}
