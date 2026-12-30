package app

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"openholm.com/core/adminapi"
	"openholm.com/core/db"
	"openholm.com/core/events"
	"openholm.com/core/rendercache"
	"openholm.com/core/site"
)

// Modules per site. The core gates a module only at the edges it owns: the admin manifest, settings,
// collections and the module's API operations (adminapi), its public routes and fallbacks (here). Template funcs,
// subscribers, guards, the page resolver and commands stay installation-wide.

// moduleOf implements adminapi.Deps.ModuleOf: the module that registered a collection, a menu item, a Content panel
// group or a settings group; "" for the core's.
func (a *App) moduleOf(kind, id string) string {
	switch kind {
	case adminapi.OwnedCollection:
		for _, c := range a.collections {
			if c.def.Type == id {
				return c.module
			}
		}
	case adminapi.OwnedMenu:
		for _, m := range a.menu {
			if m.item.Section+"/"+m.item.ID == id {
				return m.module
			}
		}
	case adminapi.OwnedGroup:
		for _, g := range a.groups {
			if g.group.ID == id {
				return g.module
			}
		}
	case adminapi.OwnedSettings:
		for _, g := range a.settingDefs {
			if g.def.ID == id {
				return g.module
			}
		}
	}
	return ""
}

// moduleOnFor reports whether the module is on for the request's site (the effective state, see moduleStates). A
// switch that cannot be read counts as on, like .ModuleOn, and the answer is not kept in the render cache.
func (a *App) moduleOnFor(r *http.Request, name string) bool {
	s, ok := site.FromContext(r.Context())
	if name == "" || !ok {
		return true
	}
	on, err := a.moduleOn(r.Context(), s.ID, name)
	if err != nil {
		slog.ErrorContext(r.Context(), "read module switch", "site", s.ID, "module", name, "err", err)
		rendercache.NoStore(r.Context())
		return true
	}
	return on
}

// gateRoute serves rt on the sites where its module is on; elsewhere the request goes on as if no route matched
// (the fallbacks, the empty page at /, the 404).
func (a *App) gateRoute(rt route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.moduleOnFor(r, rt.module) {
			a.notFound(w, r)
			return
		}
		rt.h(w, r)
	}
}

// rawModuleStates are the stored switches of every module of the build on the site (no row is on).
func (a *App) rawModuleStates(ctx context.Context, siteID int64) (map[string]bool, error) {
	on := map[string]bool{}
	for _, m := range a.infos {
		v, err := a.sites.ModuleOn(ctx, siteID, m.Name)
		if err != nil {
			return nil, err
		}
		on[m.Name] = v
	}
	return on, nil
}

// moduleStates are the effective states of every module of the build on the site: a module is on when its switch is
// on and every module it requires is on, so one never counts as on while what it needs is off. A requirement that is
// not a module of the build ("core", the version range of the core) is no module and never counts as off.
func (a *App) moduleStates(ctx context.Context, siteID int64) (map[string]bool, error) {
	eff, err := a.rawModuleStates(ctx, siteID)
	if err != nil {
		return nil, err
	}
	// Module order puts what a module needs before it, so one pass settles the chains.
	for _, m := range a.infos {
		for r := range m.Requires {
			if a.built[r] && !eff[r] {
				eff[m.Name] = false
			}
		}
	}
	return eff, nil
}

// moduleOn reports whether the module is on for the site: in the build and effectively on (see moduleStates). It
// has the signature of site.Store.ModuleOn, which the jobs and the admin API take.
func (a *App) moduleOn(ctx context.Context, siteID int64, name string) (bool, error) {
	if !a.built[name] {
		return false, nil
	}
	state, err := a.moduleStates(ctx, siteID)
	if err != nil {
		return false, err
	}
	return state[name], nil
}

// moduleLock says what keeps the module on for a site shown in themeIDs (its theme, and those of a running theme
// test): the requires of one of them ("Needed by theme Product"), else the first module on there (by module order)
// that requires it ("Needed by pages"). Optional modules of a theme do not lock.
func (a *App) moduleLock(themeIDs []string, name string, on map[string]bool) *adminapi.ModuleLock {
	for _, id := range themeIDs {
		if t := a.themes()[id]; t != nil {
			if _, ok := t.Manifest.Requires.Modules[name]; ok {
				return &adminapi.ModuleLock{Kind: "theme", Name: cmp.Or(t.Manifest.Name, t.Manifest.ID)}
			}
		}
	}
	for _, m := range a.infos {
		if _, ok := m.Requires[name]; ok && m.Name != name && on[m.Name] {
			return &adminapi.ModuleLock{Kind: "module", Name: m.Name}
		}
	}
	return nil
}

// Modules lists the build's modules in module order as the site has them.
func (a *App) Modules(ctx context.Context, siteID int64) ([]adminapi.ModuleOut, error) {
	s, err := a.sites.ByID(ctx, siteID)
	if err != nil {
		return nil, err
	}
	on, err := a.moduleStates(ctx, siteID)
	if err != nil {
		return nil, err
	}
	out := make([]adminapi.ModuleOut, 0, len(a.infos))
	for _, m := range a.infos {
		out = append(out, adminapi.ModuleOut{Name: m.Name, Version: m.Version, Description: m.Description,
			Enabled: on[m.Name], LockedBy: a.moduleLock(shownThemes(s), m.Name, on)})
	}
	return out, nil
}

// SetModule switches a module on or off for the site and announces module.enabled / module.disabled, which drop the
// site's render cache. A module something on the site needs refuses to go off (*adminapi.LockedError); switching
// one on also switches on the modules it needs, so a module on never misses what it requires. by is the user.
// The events follow the stored switches, not the effective state: a module that comes back on because its requirement
// came on gets no event of its own.
func (a *App) SetModule(ctx context.Context, siteID int64, name string, on bool, by int64) error {
	a.switchMu.Lock()
	defer a.switchMu.Unlock()
	return db.Hold(ctx, a.db, switchLock(siteID), func() error {
		a.freshSwitches()
		return a.setModule(ctx, siteID, name, on, by)
	})
}

// switchLock is the row lock that orders a site's module and theme switches across the copies of Openholm;
// switchMu is the fast path inside a copy.
func switchLock(siteID int64) string { return "app.switch:" + strconv.FormatInt(siteID, 10) }

// freshSwitches drops this copy's cached sites and module switches; a switch calls it first under switchLock. The
// cache may lag another copy's switch until the next poll of the change log, and a switch decides from the switches
// and the theme it reads: from the database, they are the last ones written.
func (a *App) freshSwitches() { a.sites.InvalidateLocal() }

// needClosure is the named modules and every module they require, directly or not. It may hold "core" among the
// names; callers walk a.infos, so only modules of the build are acted on.
func (a *App) needClosure(names ...string) map[string]bool {
	need := map[string]bool{}
	for _, n := range names {
		need[n] = true
	}
	// Module order puts what a module needs before it, so going backwards reaches every requirement.
	for _, m := range slices.Backward(a.infos) {
		if need[m.Name] {
			for r := range m.Requires {
				need[r] = true
			}
		}
	}
	return need
}

// setModule is SetModule with switchMu held.
func (a *App) setModule(ctx context.Context, siteID int64, name string, on bool, by int64) error {
	if !a.built[name] {
		return adminapi.ErrUnknownModule
	}
	s, err := a.sites.ByID(ctx, siteID)
	if err != nil {
		return err
	}
	state, err := a.moduleStates(ctx, siteID)
	if err != nil {
		return err
	}
	if !on {
		raw, err := a.rawModuleStates(ctx, siteID)
		if err != nil {
			return err
		}
		// Already stored off: done, even when something needs it.
		if !raw[name] {
			return nil
		}
		// Off in effect because a requirement is off: store the off so it stays off once the requirement is back.
		// Nothing changes for the site, so nothing is announced.
		if !state[name] {
			return a.sites.SetModule(ctx, siteID, name, false, by)
		}
		if lock := a.moduleLock(shownThemes(s), name, state); lock != nil {
			return &adminapi.LockedError{By: *lock}
		}
		if err := a.sites.SetModule(ctx, siteID, name, false, by); err != nil {
			return err
		}
		a.events.Publish(ctx, events.Event{Name: events.ModuleDisabled, SiteID: siteID, Module: name})
		return nil
	}
	need := a.needClosure(name)
	for _, m := range a.infos {
		if !need[m.Name] || state[m.Name] {
			continue
		}
		if err := a.sites.SetModule(ctx, siteID, m.Name, true, by); err != nil {
			return err
		}
		a.events.Publish(ctx, events.Event{Name: events.ModuleEnabled, SiteID: siteID, Module: m.Name})
	}
	return nil
}

// enableThemeRequires switches on the modules the theme requires (not its optional ones) that are effectively off on
// the site, with what they need. It returns the modules it switched on itself, in module order; modules that only come
// back on as a side effect (a module whose switch is on, once its requirement is) are not listed. An unknown theme
// changes nothing. by is the user, 0 for the CLI.
func (a *App) enableThemeRequires(ctx context.Context, siteID int64, themeID string, by int64) ([]string, error) {
	t := a.themes()[themeID]
	if t == nil {
		return nil, nil
	}
	a.switchMu.Lock()
	defer a.switchMu.Unlock()
	var switched []string
	err := db.Hold(ctx, a.db, switchLock(siteID), func() error {
		a.freshSwitches()
		before, err := a.moduleStates(ctx, siteID)
		if err != nil {
			return err
		}
		need := a.needClosure(slices.Collect(maps.Keys(t.Manifest.Requires.Modules))...)
		for _, m := range a.infos {
			if !need[m.Name] || before[m.Name] {
				continue
			}
			switched = append(switched, m.Name)
		}
		for _, name := range slices.Sorted(maps.Keys(t.Manifest.Requires.Modules)) {
			if !a.built[name] {
				continue
			}
			if err := a.setModule(ctx, siteID, name, true, by); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return switched, nil
}

// fixSiteModules runs at start: it switches on, for every site, the modules its theme and the themes of a running test
// require, and warns about each module that stays off in effect though its switch is on (a module it needs is off).
func (a *App) fixSiteModules(ctx context.Context) error {
	all, err := a.sites.List(ctx)
	if err != nil {
		return err
	}
	for _, s := range all {
		for _, id := range shownThemes(s) {
			switched, err := a.enableThemeRequires(ctx, s.ID, id, 0)
			if err != nil {
				return err
			}
			for _, name := range switched {
				slog.Warn("module switched on for the site's theme", "site", s.ID, "theme", id, "module", name)
			}
		}
		raw, err := a.rawModuleStates(ctx, s.ID)
		if err != nil {
			return err
		}
		eff, err := a.moduleStates(ctx, s.ID)
		if err != nil {
			return err
		}
		for _, m := range a.infos {
			if !raw[m.Name] || eff[m.Name] {
				continue
			}
			for _, req := range slices.Sorted(maps.Keys(m.Requires)) {
				if a.built[req] && !eff[req] {
					slog.Warn("module off: a module it needs is off", "site", s.ID, "module", m.Name, "needs", req)
					break
				}
			}
		}
	}
	return nil
}
