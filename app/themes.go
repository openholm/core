package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
	defaulttheme "openholm.com/core/themes/default"
	corever "openholm.com/core/version"
)

// coreDefault builds the core's own theme "default", loaded unless a part of the build has id "default"
// A variable so a test can swap it.
var coreDefault = defaulttheme.New

// splitParts separates the themes from the modules, keeping the order of each.
func splitParts(parts []module.Module) (mods []module.Module, themes []module.Theme) {
	for _, p := range parts {
		switch p := p.(type) {
		case module.Theme:
			themes = append(themes, p)
		default:
			mods = append(mods, p)
		}
	}
	return mods, themes
}

// partPackage names where a theme part comes from: its own answer (themekit), else the Go import path of its type.
func partPackage(t module.Theme) string {
	if p, ok := t.(interface{ Package() string }); ok && p.Package() != "" {
		return p.Package()
	}
	rt := reflect.TypeOf(t)
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	return rt.PkgPath()
}

// loadThemes registers and loads the themes of the build, after every module registered. Duplicate ids and themes
// whose requirements the build does not meet stop the start.
func (a *App) loadThemes(parts []module.Theme, defaults []fs.FS) error {
	byID := map[string]module.Theme{}
	for _, p := range parts {
		id := p.Info().Name
		if !theme.SlotName.MatchString(id) {
			return fmt.Errorf("theme %s: invalid id %q", partPackage(p), id)
		}
		if prev, dup := byID[id]; dup {
			return fmt.Errorf("duplicate theme %q: %s and %s", id, partPackage(prev), partPackage(p))
		}
		byID[id] = p
	}
	if _, own := byID["default"]; !own && coreDefault != nil {
		parts = append(parts, coreDefault())
	}

	type pending struct {
		part module.Theme
		dir  string
		reg  *themeRegistrar
	}
	var todo []pending
	var problems []error
	for _, p := range parts {
		id := p.Info().Name
		dir, err := a.themeDir(p)
		if err != nil {
			return fmt.Errorf("theme %q: %w", id, err)
		}
		m, err := theme.ReadManifest(os.DirFS(dir))
		if err != nil {
			return fmt.Errorf("theme %q: %w", id, err)
		}
		if m.ID != id { // a dev source dir edited after the build
			return fmt.Errorf("theme %q: theme.json in %s has id %q; the id comes from the build: rebuild after changing it",
				id, dir, m.ID)
		}
		problems = append(problems, checkRequires(id, m, a.versions)...)
		todo = append(todo, pending{part: p, dir: dir})
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}

	loaded := map[string]*theme.Theme{}
	if a.dev != nil {
		a.dev.defaults = defaults
	}
	for _, t := range todo {
		id := t.part.Info().Name
		// In dev a theme read from its source dir is reloaded on a change; the signature is taken before the load
		// reads the files, so an edit during it is not missed.
		var src *devSource
		if a.dev != nil && t.dir == t.part.SourceDir() {
			src = &devSource{dir: t.dir, sig: devThemeSig(t.dir)}
		}
		r := newThemeRegistrar(a)
		if err := t.part.RegisterTheme(r); err != nil {
			return fmt.Errorf("theme %q: %w", id, err)
		}
		if err := errors.Join(r.errs...); err != nil {
			return fmt.Errorf("theme %q: %w", id, err)
		}
		funcs, bound := r.loadFuncs()
		th, err := theme.Load(t.dir, a.built, defaults, funcs, bound)
		if err != nil {
			return fmt.Errorf("theme %q: %w", id, err)
		}
		if err := r.checkBlocks(th); err != nil {
			return fmt.Errorf("theme %q: %w", id, err)
		}
		if err := a.defineThemeSettings(id, th.Manifest); err != nil {
			return fmt.Errorf("theme %q: %w", id, err)
		}
		loaded[id] = th
		a.themeRegs[id] = r
		a.themeParts[id] = t.part
		if src != nil {
			src.reg = r
			a.dev.sources[id] = src
			for _, f := range notEmbedded(t.part) {
				slog.Warn("theme file "+notEmbeddedMsg, "theme", id, "file", f)
			}
		}
	}
	a.themeSet.Store(&loaded)
	a.themeSupports = map[string]*theme.Supports{}
	for _, id := range slices.Sorted(maps.Keys(loaded)) {
		a.themeSupports[id] = loaded[id].Manifest.Supports
		if set, ok := a.themeRegs[id].blockSet(id, loaded[id]); ok {
			a.themeBlocks = append(a.themeBlocks, set)
		}
	}
	return nil
}

// defineThemeSettings declares the settings group of theme id when its theme.json has a settings schema: one
// value per site and theme, edited with themes.manage.
func (a *App) defineThemeSettings(id string, m theme.Manifest) error {
	if !m.HasSettings() {
		return nil
	}
	return a.settings.Define(module.SettingsGroup{ID: theme.SettingsGroup(id), Label: cmp.Or(m.Name, id),
		Scope: module.ScopeSite, Perm: permThemes, Schema: m.Settings})
}

// themeDir is where a theme is read from: in dev its source dir when it exists (edits show without a
// rebuild), else its files copied under <DataDir>/cache.
func (a *App) themeDir(p module.Theme) (string, error) {
	if src := p.SourceDir(); a.cfg.Dev && src != "" {
		if st, err := os.Stat(src); err == nil && st.IsDir() {
			return src, nil
		}
	}
	return theme.Materialise(p.Files(), p.Info().Name, filepath.Join(a.cfg.DataDir, "cache"))
}

// pruneThemeSources removes the theme copies under <DataDir>/cache/themesrc that no theme of this build reads
// (older builds' files). serve runs it while it holds the exclusive lock, but a CLI process of another build may have
// materialised its copy before that lock and still read from it, so this is a best-effort cleanup. A failure is
// logged: stale copies only take disk space.
func (a *App) pruneThemeSources() {
	root := filepath.Join(a.cfg.DataDir, "cache", "themesrc")
	keep := map[string]bool{}
	for _, t := range a.themes() {
		if rel, err := filepath.Rel(root, t.Dir); err == nil && filepath.IsLocal(rel) {
			keep[strings.Split(filepath.ToSlash(rel), "/")[0]] = true
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("prune theme copies", "err", err)
		}
		return
	}
	for _, e := range entries {
		if keep[e.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
			slog.Warn("prune theme copies", "dir", e.Name(), "err", err)
		}
	}
}

// checkRequires lists, one error each, what the build lacks for theme id: the core version, the required
// modules (in the build, at an allowed version) and the optional ones that are in the build.
func checkRequires(id string, m theme.Manifest, versions map[string]string) []error {
	var out []error
	check := func(what, constraint, have string) {
		c, err := module.ParseConstraint(constraint)
		if err != nil {
			out = append(out, fmt.Errorf("theme %q: %s has invalid constraint %q: %v", id, what, constraint, err))
			return
		}
		if !c.Allows(have) {
			out = append(out, fmt.Errorf("theme %q: needs %s %s, build has %s", id, what, constraint, have))
		}
	}
	if m.Requires.Core != "" {
		check("core", m.Requires.Core, corever.Version)
	}
	for _, name := range slices.Sorted(maps.Keys(m.Requires.Modules)) {
		constraint := m.Requires.Modules[name]
		have, ok := versions[name]
		if !ok {
			out = append(out, fmt.Errorf("theme %q: needs module %q, which is not in the build", id, name))
			continue
		}
		check(fmt.Sprintf("module %q", name), constraint, have)
	}
	for _, name := range slices.Sorted(maps.Keys(m.Optional)) {
		if have, ok := versions[name]; ok {
			check(fmt.Sprintf("module %q", name), m.Optional[name], have)
		}
	}
	return out
}

// checkSiteThemes refuses a site whose theme is not in the build, one line per site, with the fix. A theme of a test
// that is not in the build is only warned about: the site then shows its current theme alone (testActive).
func (a *App) checkSiteThemes(ctx context.Context) error {
	all, err := a.sites.List(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, s := range all {
		if a.themes()[s.Theme] == nil {
			problems = append(problems, fmt.Errorf(
				"site %q (id %d) uses theme %q, which is not in the build — run: openholm site theme --site %d --theme <id>",
				s.Name, s.ID, s.Theme, s.ID))
		}
		if s.Test == nil {
			continue
		}
		for _, arm := range s.Test.Arms {
			if a.themes()[arm.Theme] == nil {
				slog.Warn("theme test uses a theme that is not in the build: only the current theme is shown",
					"site", s.ID, "test", s.Test.Name, "theme", arm.Theme)
			}
		}
	}
	return errors.Join(problems...)
}

// siteTheme runs "site theme": it switches a site to a theme of the build, also while serve refuses to start. It is
// the way out of a running theme test too: the switch ends it.
func (a *App) siteTheme(ctx context.Context, args []string) error {
	s, id, err := a.siteFlags(ctx, "site theme", "theme", args)
	if err != nil {
		return err
	}
	if a.themes()[id] == nil {
		return fmt.Errorf("theme %q is %w", id, site.ErrUnknownTheme)
	}
	switched, err := a.enableThemeRequires(ctx, s.ID, id, 0)
	if err != nil {
		return err
	}
	for _, name := range switched {
		fmt.Fprintf(a.stdout, "site %d: module %s on\n", s.ID, name)
	}
	// Under the lock, so that a test saved or started meanwhile by a running server is settled with this theme. The
	// lock is not reentrant: enableThemeRequires takes and releases its own.
	return a.underSwitchLock(ctx, s.ID, func(s site.Site) error {
		if err := a.sites.SetTheme(ctx, s.ID, id); err != nil {
			return err
		}
		a.cache.DropAll()
		if s.Test != nil && s.Test.Running {
			fmt.Fprintf(a.stdout, "site %d: theme test %q stopped\n", s.ID, s.Test.Name)
		}
		fmt.Fprintf(a.stdout, "site %d: theme %s\n", s.ID, id)
		return nil
	})
}
