package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// Theme supports: theme.json names the module block types and the fields the theme uses. The names are
// checked against the build here, for theme check (with file:line) and for serve (refused on an error).

// supportsFinding is one problem of a theme's supports: in theme.json (file "theme.json", block -1) or in a block of
// one of its starters or patterns (file "starters/<id>.json" or "patterns/<id>.json", block its index).
type supportsFinding struct {
	file  string
	block int
	msg   string
	warn  bool
}

// supportsFindings checks the supports of theme id against the build: the block types and content types it names
// exist (a warning only when the theme has an optional module not in the build, which may define them), the fields
// exist, no block of the theme itself is listed, and its starters and patterns use only supported block types and used fields.
func (a *App) supportsFindings(id string) []supportsFinding {
	th := a.themes()[id]
	if th == nil || th.Manifest.Supports == nil {
		return nil
	}
	s := th.Manifest.Supports
	var out []supportsFinding
	add := func(file string, block int, warn bool, format string, args ...any) {
		out = append(out, supportsFinding{file: file, block: block, msg: fmt.Sprintf(format, args...), warn: warn})
	}
	maybeOptional := false
	for name := range th.Manifest.Optional {
		if !a.built[name] {
			maybeOptional = true
		}
	}
	unknown := func(format string, args ...any) {
		if maybeOptional {
			add("theme.json", -1, true, format+" (an optional module not in the build may define it)", args...)
		} else {
			add("theme.json", -1, false, format, args...)
		}
	}

	moduleBlocks := map[string]module.BlockSchema{}
	for _, rc := range a.collections {
		if rc.def.Blocks != nil {
			maps.Copy(moduleBlocks, rc.def.Blocks("")) // a site with no theme sees only the modules' blocks
		}
	}
	own := map[string]bool{}
	for _, b := range th.Blocks() {
		own[b.Type] = true
	}
	for _, typ := range slices.Sorted(maps.Keys(s.Blocks)) {
		key := "supports.blocks." + typ
		switch b, ok := moduleBlocks[typ]; {
		case own[typ]:
			add("theme.json", -1, false, "%s: a block of the theme itself; leave it out", key)
		case !ok:
			unknown("supports.blocks: unknown block type %q", typ)
		default:
			for _, f := range unknownFields(s.Blocks[typ], b.Schema) {
				add("theme.json", -1, false, "%s: unknown field %q", key, f)
			}
		}
	}
	for _, typ := range slices.Sorted(maps.Keys(s.Types)) {
		def, ok := a.collectionDef(typ)
		if !ok {
			unknown("supports.types: unknown content type %q", typ)
			continue
		}
		for _, f := range unknownFields(s.Types[typ], def.Fields) {
			add("theme.json", -1, false, "supports.types.%s: unknown field %q", typ, f)
		}
	}

	// The blocks of the starters and of the patterns, by file.
	type blockFile struct {
		file   string
		blocks json.RawMessage
	}
	var files []blockFile
	for _, st := range th.Starters() {
		files = append(files, blockFile{"starters/" + st.ID + ".json", st.Blocks})
	}
	for _, p := range th.Patterns() {
		files = append(files, blockFile{"patterns/" + p.ID + ".json", p.Blocks})
	}
	for _, bf := range files {
		var bs []struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(bf.blocks, &bs) != nil {
			continue // reported by the starters and patterns checks
		}
		file := bf.file
		for i, b := range bs {
			sch, ok := moduleBlocks[b.Type]
			if !ok || own[b.Type] {
				continue // a theme block, or a type the starters check reports
			}
			if !module.BlockSupported(s, b.Type) {
				add(file, i, false, "block %d (%s): block type %q is not in supports.blocks", i, b.Type, b.Type)
				continue
			}
			var data map[string]json.RawMessage
			_ = json.Unmarshal(b.Data, &data)
			for _, f := range module.UnusedBlockFields(s, b.Type, sch.Schema) {
				if _, set := data[f]; set {
					add(file, i, false, "block %d (%s): field %q is not used by the theme (supports.blocks.%s)", i, b.Type, f, b.Type)
				}
			}
		}
	}
	return out
}

// unknownFields are the names of list that are not top-level properties of schema, in list order.
func unknownFields(list theme.FieldList, schema json.RawMessage) []string {
	var root struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(schema, &root)
	var out []string
	for _, n := range list.Names {
		if _, ok := root.Properties[n]; !ok {
			out = append(out, n)
		}
	}
	return out
}

// checkSupports refuses to serve with an error in a theme's supports (theme check shows where); warnings are logged.
func (a *App) checkSupports() error {
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(a.themes())) {
		for _, f := range a.supportsFindings(id) {
			msg := f.msg
			if f.file != "theme.json" {
				msg = f.file + ": " + msg
			}
			if f.warn {
				slog.Warn("theme supports: "+msg, "theme", id)
				continue
			}
			errs = append(errs, fmt.Errorf("theme %q: %s", id, msg))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("%w\n(run theme check for the lines)", err)
	}
	return nil
}

// checkAlwaysUsed refuses a collection whose description field or a list field is neither required nor marked
// "x-openholm-always": a theme's supports could hide it, and the SEO head and the admin list read it themselves.
func checkAlwaysUsed(def module.CollectionDef) error {
	var root struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type   any  `json:"type"`
			Always bool `json:"x-openholm-always"`
		} `json:"properties"`
	}
	if len(def.Fields) == 0 || json.Unmarshal(def.Fields, &root) != nil {
		return nil
	}
	desc := def.DescriptionField
	if p, ok := root.Properties["description"]; desc == "" && ok && p.Type == "string" {
		desc = "description"
	}
	check := func(name, role string) error {
		p, ok := root.Properties[name]
		if !ok || name == def.TitleField || p.Always || slices.Contains(root.Required, name) {
			return nil
		}
		return fmt.Errorf("collection %q: field %q (%s) must be required or %q", def.Type, name, role, module.AlwaysMark)
	}
	if desc != "" {
		if err := check(desc, "description"); err != nil {
			return err
		}
	}
	for _, f := range def.ListFields {
		if err := check(f, "list"); err != nil {
			return err
		}
	}
	return nil
}
