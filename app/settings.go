package app

import (
	"context"
	"encoding/json"
	"html/template"
	"log/slog"
	"strconv"
	"strings"
	"sync"

	"openholm.com/core/media"
	"openholm.com/core/menus"
	"openholm.com/core/module"
	"openholm.com/core/rendercache"
	"openholm.com/core/settings"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// viewHelpers is module.Helpers for one request: it reads the settings of the request site, each group
// once.
type viewHelpers struct {
	ctx    context.Context
	store  *settings.Store
	siteID int64
	// preview hides the owner-only groups (analytics): a page in a preview never carries them.
	preview bool
	// theme holds the strings for T and the menu slots; nil in a test that builds helpers by hand.
	theme *theme.Theme
	// site, menus and pages serve Menu; set with theme.
	site  site.Site
	menus *menus.Store
	pages module.PageResolver
	// app resolves media for Media and Favicons; nil in a test that builds helpers by hand.
	app *App
	// requestPath serves RequestPath.
	requestPath string

	mu     sync.Mutex
	groups map[string]map[string]any // nil value: the group could not be read
	failed map[string]bool           // groups whose read failed: every use marks the render NoStore, a memo hit too
	// derived memoises themeSettings: the theme's values with its derived ones on top.
	derived     map[string]any
	derivedDone bool

	menuMu sync.Mutex
	links  map[menuKey]builtMenu // Menu results of this request
}

// builtMenu is one Menu result with the tags of its page items' documents, for the render cache.
type builtMenu struct {
	links  []module.MenuLink
	docs   []string
	failed bool // the menu could not be read: the render must not be stored
}

// menuKey identifies one Menu call; current is part of it because it sets the Active flags.
type menuKey struct{ slot, locale, current string }

func newViewHelpers(ctx context.Context, store *settings.Store, siteID int64, preview bool) *viewHelpers {
	return &viewHelpers{ctx: ctx, store: store, siteID: siteID, preview: preview, groups: map[string]map[string]any{}}
}

// Setting implements module.Helpers: "group.field", with more dots to go into an object.
func (h *viewHelpers) Setting(key string) any {
	grp, path, _ := strings.Cut(key, ".")
	if h.preview {
		if g, ok := h.store.Group(grp); ok && g.Owner {
			return nil
		}
	}
	var cur any
	if grp == theme.SettingsKey {
		cur = h.themeSettings()
	} else {
		cur = h.group(grp)
	}
	if path == "" {
		return nil // a group alone is not a setting
	}
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[part]
	}
	return cur
}

// Media implements module.Helpers: a settings key ("general.logo") is read first; anything else is resolved as is.
func (h *viewHelpers) Media(v any) *module.MediaRef {
	if h.app == nil {
		return nil
	}
	if key, ok := v.(string); ok && !media.ValidPID(key) && strings.Contains(key, ".") {
		if v = h.Setting(key); v == nil {
			return nil
		}
	}
	return h.app.resolveMedia(h.ctx, h.siteID, v)
}

// RequestPath implements module.Helpers.
func (h *viewHelpers) RequestPath() string { return h.requestPath }

// ModuleOn implements module.Helpers: the module is in the build and on for the request site, and so is every module
// it requires. A switch that cannot be read counts as on (no row is on too), and the render is not stored.
func (h *viewHelpers) ModuleOn(name string) bool {
	if h.app == nil || !h.app.built[name] {
		return false
	}
	on, err := h.app.moduleOn(h.ctx, h.siteID, name)
	if err != nil {
		slog.ErrorContext(h.ctx, "read module switch", "site", h.siteID, "module", name, "err", err)
		rendercache.NoStore(h.ctx)
		return true
	}
	return on
}

// Favicons implements module.Helpers: the tags of the site icon (general.icon).
func (h *viewHelpers) Favicons() template.HTML { return faviconTags(h.Media("general.icon")) }

// T implements module.Helpers: a string of the request site's theme, else a module's public string.
func (h *viewHelpers) T(locale, defaultLocale, key string, count []int) string {
	var over, extra theme.Strings
	if h.app != nil {
		over, extra = h.app.overrides(h.ctx, h.siteID), h.app.publicStrings
	}
	return h.theme.TLookup(over, extra, locale, defaultLocale, key, count...)
}

// Menu implements module.Helpers: the slot's menu of the request site in locale. A layout may ask for the
// same menu several times, so each (slot, locale, current) is computed once per request. Every call tags
// the render with "menus" and the page items' documents, a memo hit too: it may run inside a cached
// fragment that must carry them.
func (h *viewHelpers) Menu(slot, locale, current string) []module.MenuLink {
	if h.theme == nil || h.menus == nil {
		return nil
	}
	key := menuKey{slot, locale, current}
	h.menuMu.Lock()
	defer h.menuMu.Unlock()
	m, ok := h.links[key]
	if !ok {
		m = h.buildMenu(slot, locale, current)
		if h.links == nil {
			h.links = map[menuKey]builtMenu{}
		}
		h.links[key] = m
	}
	rendercache.Tag(h.ctx, "menus")
	rendercache.Tag(h.ctx, m.docs...)
	if m.failed {
		// A memo hit too: it may run inside another fragment, which must not keep the empty menu either.
		rendercache.NoStore(h.ctx)
	}
	return m.links
}

func (h *viewHelpers) buildMenu(slot, locale, current string) builtMenu {
	if !h.theme.Manifest.HasMenu(slot) {
		h.theme.Warn("menu:"+slot, "theme.json declares no menu slot "+strconv.Quote(slot))
		return builtMenu{}
	}
	tree, err := h.menus.Tree(h.ctx, h.siteID, slot)
	if err != nil {
		slog.ErrorContext(h.ctx, "menus: read for a template", "slot", slot, "err", err)
		return builtMenu{failed: true}
	}
	var docs []string
	links := menus.Links(tree, h.site, locale, current, func(typ, doc, loc string) (string, string, bool) {
		docs = append(docs, "doc:"+doc) // a page not live yet shows up when it is published
		return h.pages(h.ctx, h.siteID, typ, doc, loc)
	})
	return builtMenu{links: links, docs: docs}
}

// themeSettings are the values of the request theme's settings group ("theme.<field>"; schema defaults when
// unsaved) with what the theme's DeriveSettings computes from them merged on top; nil without a theme.
func (h *viewHelpers) themeSettings() map[string]any {
	if h.theme == nil {
		return nil
	}
	id := h.theme.Manifest.ID
	values := h.group(theme.SettingsGroup(id)) // every call: a failed read keeps the render out of the cache
	h.mu.Lock()
	if h.derivedDone {
		defer h.mu.Unlock()
		return h.derived
	}
	h.mu.Unlock()
	var reg *themeRegistrar
	if h.app != nil {
		reg = h.app.themeRegs[id]
	}
	out := reg.deriveSettings(values)
	h.mu.Lock()
	h.derived, h.derivedDone = out, true
	h.mu.Unlock()
	return out
}

func (h *viewHelpers) group(id string) map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m, done := h.groups[id]; done {
		if h.failed[id] {
			rendercache.NoStore(h.ctx) // a memo hit too, see Menu
		}
		return m
	}
	var m map[string]any
	raw, err := h.store.Get(h.ctx, h.siteID, id)
	switch {
	case err == settings.ErrUnknownGroup:
	case err != nil:
		slog.ErrorContext(h.ctx, "settings: read for a template", "group", id, "err", err)
		h.fail(id)
	default:
		if err := json.Unmarshal(raw, &m); err != nil {
			slog.ErrorContext(h.ctx, "settings: decode", "group", id, "err", err)
			m = nil
			h.fail(id)
		}
	}
	h.groups[id] = m
	return m
}

// fail records that group id could not be read and keeps the render out of the cache. The caller holds h.mu.
func (h *viewHelpers) fail(id string) {
	if h.failed == nil {
		h.failed = map[string]bool{}
	}
	h.failed[id] = true
	rendercache.NoStore(h.ctx)
}
