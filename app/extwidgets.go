package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// widgetKey is the schema keyword naming the admin widget of a field.
const widgetKey = "x-openholm-widget"

// moduleWidgets lists every module widget name (one with a dot: "<module>.<name>"; core names have none) a schema
// gives in "x-openholm-widget", anywhere in it (properties, items, $defs, oneOf ...), in the order found.
func moduleWidgets(schema json.RawMessage) []string {
	var v any
	if len(schema) == 0 || json.Unmarshal(schema, &v) != nil {
		return nil
	}
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch n := v.(type) {
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(n)) {
				if s, ok := n[k].(string); ok && k == widgetKey && strings.Contains(s, ".") {
					out = append(out, s)
					continue
				}
				walk(n[k])
			}
		case []any:
			for _, e := range n {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

// widgetModule is the module part of a module widget name.
func widgetModule(name string) string {
	m, _, _ := strings.Cut(name, ".")
	return m
}

// checkWidgetNames runs once the themes are loaded: every module widget a module's schema names (its content types'
// fields, the module blocks on a site with each theme, its settings groups) must come from a module that serves an
// admin extension. Theme blocks and theme settings are theme check's (checker.widgets).
func (a *App) checkWidgetNames() error {
	var errs []error
	seen := map[string]bool{}
	check := func(module, what string, schema json.RawMessage) {
		for _, w := range moduleWidgets(schema) {
			if _, ok := a.extensionOf(widgetModule(w)); ok {
				continue
			}
			err := fmt.Errorf("module %q: %s: widget %q needs module %q to serve an admin extension", module, what, w, widgetModule(w))
			if !seen[err.Error()] {
				seen[err.Error()] = true
				errs = append(errs, err)
			}
		}
	}
	themes := append([]string{""}, slices.Sorted(maps.Keys(a.themes()))...)
	for _, c := range a.collections {
		check(c.module, fmt.Sprintf("collection %q", c.def.Type), c.def.Fields)
		if c.def.Blocks == nil {
			continue
		}
		for _, id := range themes {
			own := map[string]bool{}
			if th := a.themes()[id]; th != nil {
				for _, b := range th.Blocks() {
					own[b.Type] = true
				}
			}
			blocks := c.def.Blocks(id)
			for _, typ := range slices.Sorted(maps.Keys(blocks)) {
				if !own[typ] {
					check(c.module, fmt.Sprintf("block %q", typ), blocks[typ].Schema)
				}
			}
		}
	}
	for _, g := range a.settingDefs {
		check(g.module, fmt.Sprintf("settings group %q", g.def.ID), g.def.Schema)
	}
	return errors.Join(errs...)
}

// widgets reports the module widgets the theme's blocks and settings name: the theme must require the module, and
// the module must serve an admin extension.
func (c *checker) widgets() {
	report := func(file string, line int, schema json.RawMessage) {
		for _, w := range moduleWidgets(schema) {
			m := widgetModule(w)
			if _, req := c.th.Manifest.Requires.Modules[m]; !req {
				c.errorf(file, line, "widget %q needs module %q in \"requires\"", w, m)
			} else if _, ok := c.a.extensionOf(m); !ok {
				c.errorf(file, line, "widget %q: module %q serves no admin extension", w, m)
			}
		}
	}
	for _, b := range c.th.Blocks() {
		report("blocks/"+b.Type+".schema.json", 1, b.Schema)
	}
	report("theme.json", keyLines(c.read("theme.json"))["settings"], c.th.Manifest.Settings)
}
