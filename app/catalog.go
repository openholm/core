package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"openholm.com/core/catalog"
	"openholm.com/core/module"
	"openholm.com/core/theme"
	corever "openholm.com/core/version"
)

// catalogCore is the name of the core's part in the catalog.
const catalogCore = "core"

// noAIDoc is the problem catalog.NewPart gives a part without an ai.md.
const noAIDoc = "no ai.md"

// Catalog builds the catalog of this build: the core, every module and every theme with what it registered and its
// ai.md. now gives Generated. It reads only what registration recorded and the parts' files, never the database.
func (a *App) Catalog(now time.Time) catalog.Catalog {
	c := catalog.Catalog{
		Generated: now.UTC().Format("2006-01-02 15:04"),
		Core:      catalog.NewPart(catalogCore, corever.Version, "", catalog.CoreDoc, catalog.KindModule),
	}
	c.Core.Facts = a.coreFacts()

	c.Modules = make([]catalog.Part, len(a.mods))
	idx := map[string]int{}
	for i, m := range a.mods {
		info := m.Info()
		var doc []byte
		if d, ok := m.(module.Described); ok {
			doc = d.AIDoc()
		}
		c.Modules[i] = catalog.NewPart(info.Name, info.Version, info.Description, doc, catalog.KindModule)
		c.Modules[i].Facts = a.moduleFacts(info.Name)
		idx[info.Name] = i
	}
	a.addProvided(c.Modules, idx)
	slices.SortFunc(c.Modules, func(x, y catalog.Part) int { return cmp.Compare(x.Name, y.Name) })

	for _, id := range slices.Sorted(maps.Keys(a.themeParts)) {
		c.Themes = append(c.Themes, a.themePart(id))
	}
	return c
}

// coreFacts are the core's permissions, commands and built-in image presets.
func (a *App) coreFacts() catalog.Facts {
	byModule := map[string]bool{}
	for _, f := range a.facts {
		for _, id := range f.Permissions {
			byModule[id] = true
		}
	}
	var f catalog.Facts
	for _, p := range a.perms {
		if !byModule[p.ID] {
			f.Permissions = append(f.Permissions, p.ID)
		}
	}
	all := a.allCommands()
	for _, c := range all[:len(all)-len(a.commands)] { // allCommands lists the core's first
		f.Commands = append(f.Commands, strings.Join(c.words, " "))
	}
	f.Presets = presetSpecs(theme.BuiltinPresets())
	return f
}

// moduleFacts is what module name registered: what registration recorded for it (requires, permissions, commands)
// and what the App's own records keep with its name.
func (a *App) moduleFacts(name string) catalog.Facts {
	f := *a.facts[name]
	f.Permissions = slices.Clone(f.Permissions)
	f.Commands = slices.Clone(f.Commands)
	for _, rt := range a.routes {
		if rt.module == name {
			f.Routes = append(f.Routes, rt.method+" "+rt.pattern)
		}
	}
	deprecated := map[string]bool{}
	for _, d := range a.deprecated {
		deprecated[d.old] = true
	}
	for _, fn := range slices.Sorted(maps.Keys(a.funcBy)) { // plain and theme-bound funcs, without deprecated aliases
		if a.funcBy[fn] == name && !deprecated[fn] {
			f.TemplateFuncs = append(f.TemplateFuncs, fn)
		}
	}
	for p, by := range a.presetBy {
		if by == name {
			if f.Presets == nil {
				f.Presets = map[string]string{}
			}
			f.Presets[p] = a.presets[p].String()
		}
	}
	for _, c := range a.collections {
		if c.module == name {
			f.Collections = append(f.Collections, catalog.Schema{Name: c.def.Type, Label: c.def.Label, Schema: c.def.Fields})
		}
	}
	for _, m := range a.menu {
		if m.module == name {
			f.AdminMenu = append(f.AdminMenu, m.item.Label+" ("+m.item.Section+")")
		}
	}
	for _, g := range a.settingDefs {
		if g.module == name {
			f.Settings = append(f.Settings, catalog.Schema{Name: g.def.ID, Label: g.def.Label, Schema: g.def.Schema})
		}
	}
	for _, t := range a.mcpTools {
		if t.module == name {
			f.MCPTools = append(f.MCPTools, t.tool.Name)
		}
	}
	return f
}

// addProvided adds to each module part the blocks and content types other modules hold for it (module.Provider):
// to the owner's part when the owner is a module of the build, else to the provider's own. A theme's blocks come
// from the theme itself, so items owned by a theme are left out.
func (a *App) addProvided(parts []catalog.Part, idx map[string]int) {
	for _, m := range a.mods {
		p, ok := m.(module.Provider)
		if !ok {
			continue
		}
		for _, it := range p.Provided() {
			i, ok := idx[it.Owner]
			if !ok {
				if _, isTheme := a.themeParts[it.Owner]; isTheme {
					continue
				}
				i = idx[m.Info().Name]
			}
			s := catalog.Schema{Name: it.Name, Label: it.Label, Schema: it.Schema}
			switch it.Kind {
			case "block":
				parts[i].Facts.Blocks = append(parts[i].Facts.Blocks, s)
			case "content-type":
				parts[i].Facts.ContentTypes = append(parts[i].Facts.ContentTypes, s)
			}
		}
	}
	byName := func(x, y catalog.Schema) int { return cmp.Compare(x.Name, y.Name) }
	for i := range parts {
		slices.SortFunc(parts[i].Facts.Blocks, byName)
		slices.SortFunc(parts[i].Facts.ContentTypes, byName)
	}
}

// themePart is theme id as loaded: its manifest, blocks and starters, the module templates it ships (modules/ and
// blocks/<type>.html overrides of module blocks) and its ai.md.
func (a *App) themePart(id string) catalog.Part {
	part, th := a.themeParts[id], a.themes()[id]
	files := part.Files()
	doc, err := fs.ReadFile(files, "ai.md")
	if err != nil {
		doc = nil // no ai.md: catalog.NewPart says so
	}
	info := part.Info()
	p := catalog.NewPart(id, info.Version, info.Description, doc, catalog.KindTheme)
	if th == nil {
		return p
	}

	m := th.Manifest
	f := &p.Facts
	if m.Requires.Core != "" || len(m.Requires.Modules) > 0 {
		f.Requires = maps.Clone(m.Requires.Modules)
		if f.Requires == nil {
			f.Requires = map[string]string{}
		}
		if m.Requires.Core != "" {
			f.Requires[catalogCore] = m.Requires.Core
		}
	}
	f.Optional, f.Presets = m.Optional, m.Presets
	if m.HasSettings() {
		f.Settings = []catalog.Schema{{Name: theme.SettingsGroup(id), Label: cmp.Or(m.Name, id), Schema: m.Settings}}
	}
	for _, s := range m.Menus {
		f.MenuSlots = append(f.MenuSlots, s.Slot)
	}
	for _, b := range th.Blocks() {
		f.Blocks = append(f.Blocks, catalog.Schema{Name: b.Type, Label: b.Label, Schema: b.Schema})
	}
	for _, s := range th.Starters() {
		var bs []struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(s.Blocks, &bs) // the theme loaded, so the starter's blocks parse
		st := catalog.Starter{ID: s.ID, Type: s.Type}
		for _, b := range bs {
			st.Blocks = append(st.Blocks, b.Type)
		}
		f.Starters = append(f.Starters, st)
	}
	// A blocks/<type>.html without blocks/<type>.schema.json overrides a module block's template.
	htmls, _ := fs.Glob(files, "blocks/*.html")
	for _, h := range htmls {
		if _, err := fs.Stat(files, strings.TrimSuffix(h, ".html")+".schema.json"); err != nil {
			f.ModuleTemplates = append(f.ModuleTemplates, h)
		}
	}
	_ = fs.WalkDir(files, "modules", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			f.ModuleTemplates = append(f.ModuleTemplates, path)
		}
		return nil // a theme without modules/ has none
	})
	return p
}

// presetSpecs turns presets into name → spec in the theme.json grammar.
func presetSpecs(in map[string]theme.Preset) map[string]string {
	out := make(map[string]string, len(in))
	for name, p := range in {
		out[name] = p.String()
	}
	return out
}

// catalogCmd runs "catalog": it prints the catalog of this build, or writes it to the files named. Strict, any
// missing or malformed ai.md fails it and nothing is written; otherwise a malformed one is a warning and the part
// shows as "no description". It touches no site data: no migration, no lock, no cache-gen. (app.New may still write
// content-hashed theme copies and asset bundles under <DataDir>/cache.)
func (a *App) catalogCmd(_ context.Context, args []string) error {
	flags := flag.NewFlagSet("catalog", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	mdPath := flags.String("md", "", "write the Markdown catalog to this file")
	jsonPath := flags.String("json", "", "write the JSON catalog to this file")
	strict := flags.Bool("strict", false, "fail on any missing or malformed ai.md and write nothing")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("catalog: unexpected arguments %q", flags.Args())
	}

	c := a.Catalog(a.now())
	if *strict {
		if problems := c.Problems(); len(problems) > 0 {
			for _, p := range problems {
				fmt.Fprintln(a.stderr, p)
			}
			return fmt.Errorf("catalog: %d problems", len(problems))
		}
	} else {
		for _, p := range append(append([]catalog.Part{c.Core}, c.Modules...), c.Themes...) {
			for _, pr := range p.Problems {
				if pr != noAIDoc {
					fmt.Fprintf(a.stderr, "warning: %s: %s\n", p.Name, pr)
				}
			}
		}
	}

	md := c.Markdown()
	if *mdPath == "" && *jsonPath == "" {
		_, err := a.stdout.Write(md)
		return err
	}
	var js []byte
	if *jsonPath != "" {
		var err error
		if js, err = c.JSON(); err != nil {
			return fmt.Errorf("catalog: %w", err)
		}
	}
	var errs []error
	if *mdPath != "" {
		errs = append(errs, os.WriteFile(*mdPath, md, 0o644))
	}
	if *jsonPath != "" {
		errs = append(errs, os.WriteFile(*jsonPath, js, 0o644))
	}
	return errors.Join(errs...)
}
