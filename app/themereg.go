package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"slices"

	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// themeRegistrar collects one theme's registrations. Misuse is recorded in errs and reported by New.
type themeRegistrar struct {
	app     *App
	funcs   template.FuncMap                      // this theme's plain funcs
	bound   []func(theme.Handle) template.FuncMap // this theme's bound funcs
	names   map[string]bool                       // every name the theme registered
	prepare map[string]func(ctx context.Context, data map[string]any) (map[string]any, error)
	derive  func(values map[string]any) map[string]any
	errs    []error
}

func newThemeRegistrar(a *App) *themeRegistrar {
	return &themeRegistrar{app: a, funcs: template.FuncMap{}, names: map[string]bool{},
		prepare: map[string]func(context.Context, map[string]any) (map[string]any, error){}}
}

// coreFuncNames are the funcs theme.Load adds to every theme.
var coreFuncNames = map[string]bool{"asset": true, "assetTag": true, "assetPreloads": true, "defined": true, "include": true}

// claim records name for the theme; a name the core, a module or the theme itself has is an error.
func (r *themeRegistrar) claim(name string) bool {
	_, plain := r.app.funcs[name]
	if plain || r.app.bound.names[name] || coreFuncNames[name] || r.names[name] {
		r.errs = append(r.errs, fmt.Errorf("template func %q already registered", name))
		return false
	}
	r.names[name] = true
	return true
}

func (r *themeRegistrar) TemplateFuncs(funcs template.FuncMap) {
	for k, v := range funcs {
		if r.claim(k) {
			r.funcs[k] = v
		}
	}
}

func (r *themeRegistrar) ThemeFuncs(f func(theme.Handle) template.FuncMap) {
	if f == nil {
		r.errs = append(r.errs, errors.New("ThemeFuncs called with a nil func"))
		return
	}
	ok := true
	for k := range f(probeHandle{}) {
		ok = r.claim(k) && ok
	}
	if ok {
		r.bound = append(r.bound, f)
	}
}

func (r *themeRegistrar) PrepareBlock(typ string, f func(ctx context.Context, data map[string]any) (map[string]any, error)) {
	switch {
	case typ == "":
		r.errs = append(r.errs, errors.New("PrepareBlock called with an empty block type"))
	case f == nil:
		r.errs = append(r.errs, fmt.Errorf("PrepareBlock %q called with a nil func", typ))
	case r.prepare[typ] != nil:
		r.errs = append(r.errs, fmt.Errorf("PrepareBlock %q called twice", typ))
	default:
		r.prepare[typ] = f
	}
}

func (r *themeRegistrar) DeriveSettings(f func(values map[string]any) map[string]any) {
	switch {
	case f == nil:
		r.errs = append(r.errs, errors.New("DeriveSettings called with a nil func"))
	case r.derive != nil:
		r.errs = append(r.errs, errors.New("DeriveSettings called twice"))
	default:
		r.derive = f
	}
}

// checkBlocks refuses a prepare step for a block the loaded theme does not declare.
func (r *themeRegistrar) checkBlocks(th *theme.Theme) error {
	declared := map[string]bool{}
	for _, b := range th.Blocks() {
		declared[b.Type] = true
	}
	var errs []error
	for _, typ := range slices.Sorted(maps.Keys(r.prepare)) {
		if !declared[typ] {
			errs = append(errs, fmt.Errorf("PrepareBlock %q: the theme has no block %q (blocks/%s.schema.json)", typ, typ, typ))
		}
	}
	return errors.Join(errs...)
}

// blockSet is what the theme declares for the blocks module: its blocks with their prepare steps.
func (r *themeRegistrar) blockSet(id string, th *theme.Theme) (module.ThemeBlockSet, bool) {
	bs := th.Blocks()
	if len(bs) == 0 {
		return module.ThemeBlockSet{}, false
	}
	set := module.ThemeBlockSet{Theme: id, Name: cmp.Or(th.Manifest.Name, id), Blocks: make([]module.ThemeBlockDef, len(bs))}
	for i, b := range bs {
		set.Blocks[i] = module.ThemeBlockDef{Type: b.Type, Label: b.Label, Icon: b.Icon, Group: b.Group, Schema: b.Schema, Prepare: r.prepare[b.Type]}
	}
	return set, true
}

// deriveSettings is values with the theme's derived values merged on top; values itself is never changed.
func (r *themeRegistrar) deriveSettings(values map[string]any) map[string]any {
	if r == nil || r.derive == nil {
		return values
	}
	out := maps.Clone(values)
	if out == nil {
		out = map[string]any{}
	}
	maps.Copy(out, r.derive(deepCopy(out).(map[string]any)))
	return out
}

// deepCopy copies decoded JSON (objects and arrays at any depth), so a theme's func cannot change what it is given.
func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = deepCopy(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = deepCopy(x)
		}
		return out
	default:
		return v
	}
}

// loadFuncs are the funcs and bound builders the theme is loaded with: every module's, then the theme's own.
func (r *themeRegistrar) loadFuncs() (template.FuncMap, []func(theme.Handle) template.FuncMap) {
	funcs := make(template.FuncMap, len(r.app.funcs)+len(r.funcs))
	for k, v := range r.app.funcs {
		funcs[k] = v
	}
	for k, v := range r.funcs {
		funcs[k] = v
	}
	bound := append(append([]func(theme.Handle) template.FuncMap{}, r.app.bound.builders...), r.bound...)
	return funcs, bound
}
