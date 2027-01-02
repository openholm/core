package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/uptrace/bun"

	"openholm.com/core/adminapi"
	"openholm.com/core/catalog"
	"openholm.com/core/db"
	"openholm.com/core/events"
	"openholm.com/core/jobs"
	"openholm.com/core/mcpserver"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
	"openholm.com/core/notify"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// registrar collects one module's registrations into the App.
// Misuse is recorded in errs and reported by New.
type registrar struct {
	app       *App
	name      string
	funcs     template.FuncMap // shared across modules
	bound     *boundFuncs      // shared across modules
	templates []fs.FS
	migrated  bool
	strung    bool           // Strings was called
	public    bool           // PublicStrings was called
	extended  bool           // AdminExtension was called
	facts     *catalog.Facts // the module's permissions and commands, for the catalog
	errs      []error
}

func (r *registrar) DB() *bun.DB        { return r.app.db }
func (r *registrar) Sites() *site.Store { return r.app.sites }

func (r *registrar) Migrations(fsys fs.FS) {
	if r.migrated {
		r.errs = append(r.errs, errors.New("Migrations called more than once"))
		return
	}
	r.migrated = true
	if _, err := migrate.ForDialect(fsys, db.DialectOf(r.app.db)); err != nil {
		r.errs = append(r.errs, err)
		return
	}
	r.app.migrations = append(r.app.migrations, migrate.Set{Owner: r.name, FS: fsys})
}

func (r *registrar) PublicRoute(method, pattern string, h http.HandlerFunc) {
	r.app.routes = append(r.app.routes, route{method: method, pattern: pattern, h: h, module: r.name})
}

func (r *registrar) TemplateFuncs(funcs template.FuncMap) {
	for k, v := range funcs {
		if _, dup := r.funcs[k]; dup || r.bound.names[k] {
			r.errs = append(r.errs, fmt.Errorf("template func %q already registered", k))
			continue
		}
		r.funcs[k] = v
		r.app.funcBy[k] = r.name
	}
}

// boundFuncs collects theme-bound func builders from every module.
type boundFuncs struct {
	names    map[string]bool
	builders []func(theme.Handle) template.FuncMap
}

func newBoundFuncs() *boundFuncs { return &boundFuncs{names: map[string]bool{}} }

// probeHandle lets a builder run once at registration so its func names are known; it is never used to render.
type probeHandle struct{}

func (probeHandle) Has(string) bool                            { return false }
func (probeHandle) First(...string) (string, bool)             { return "", false }
func (probeHandle) Execute(string, any) (template.HTML, error) { return "", nil }
func (probeHandle) Warn(string, string)                        {}

func (r *registrar) ThemeFuncs(f func(theme.Handle) template.FuncMap) {
	if f == nil {
		r.errs = append(r.errs, errors.New("ThemeFuncs called with a nil func"))
		return
	}
	ok := true
	for k := range f(probeHandle{}) {
		if _, dup := r.funcs[k]; dup || r.bound.names[k] {
			r.errs = append(r.errs, fmt.Errorf("template func %q already registered", k))
			ok = false
			continue
		}
		r.bound.names[k] = true
		r.app.funcBy[k] = r.name
	}
	if ok {
		r.bound.builders = append(r.bound.builders, f)
	}
}

func (r *registrar) Fallback(order int, h func(w http.ResponseWriter, r *http.Request) bool) {
	if h == nil {
		r.errs = append(r.errs, errors.New("Fallback called with a nil handler"))
		return
	}
	r.app.fallbacks = append(r.app.fallbacks, fallback{order: order, h: h, module: r.name})
	// Stable, so equal orders keep the registration order.
	slices.SortStableFunc(r.app.fallbacks, func(a, b fallback) int { return cmp.Compare(a.order, b.order) })
}

func (r *registrar) LocaleGuard(f func(ctx context.Context, siteID int64, code string) error) {
	if f == nil {
		r.errs = append(r.errs, errors.New("LocaleGuard called with a nil func"))
		return
	}
	r.app.localeGuards = append(r.app.localeGuards, f)
}

// regSettings remembers the module of a settings group, for the permission check after registration.
type regSettings struct {
	module string
	def    module.SettingsGroup
}

func (r *registrar) Settings(g module.SettingsGroup) {
	if g.ID == theme.SettingsKey || theme.IsSettingsGroup(g.ID) {
		r.errs = append(r.errs, fmt.Errorf("settings group id %q is reserved for themes", g.ID))
		return
	}
	if g.Section != "" && !adminapi.IsSection(g.Section) {
		r.errs = append(r.errs, fmt.Errorf("settings group %q: unknown section %q", g.ID, g.Section))
		return
	}
	// A site group belongs to a site section, an installation group to the workspace; the main area is for content.
	if g.Section != "" {
		area, _ := adminapi.AreaOf(g.Section)
		scope := g.Scope
		if scope == "" {
			scope = module.ScopeSite
		}
		fits := (scope == module.ScopeInstallation && area == adminapi.AreaWorkspace) ||
			(scope == module.ScopeSite && area == adminapi.AreaSite)
		if !fits && (scope == module.ScopeSite || scope == module.ScopeInstallation) {
			r.errs = append(r.errs, fmt.Errorf("settings group %q: section %q does not fit scope %q", g.ID, g.Section, scope))
			return
		}
	}
	if err := r.app.settings.Define(g); err != nil {
		r.errs = append(r.errs, err)
		return
	}
	r.app.settingDefs = append(r.app.settingDefs, regSettings{module: r.name, def: g})
}

func (r *registrar) Setting(ctx context.Context, siteID int64, key string) any {
	return newViewHelpers(ctx, r.app.settings, siteID, false).Setting(key)
}

func (r *registrar) PageResolver(f module.PageResolver) {
	switch {
	case f == nil:
		r.errs = append(r.errs, errors.New("PageResolver called with a nil func"))
	case r.app.pages != nil:
		r.errs = append(r.errs, fmt.Errorf("page resolver already registered by module %q", r.app.pagesBy))
	default:
		r.app.pages, r.app.pagesBy = f, r.name
	}
}

func (r *registrar) API(register func(api huma.API)) {
	if register == nil {
		r.errs = append(r.errs, errors.New("API called with a nil func"))
		return
	}
	r.app.apiOps = append(r.app.apiOps, adminapi.ModuleOps{Module: r.name, Register: register})
}

func (r *registrar) Strings(fsys fs.FS) {
	if r.strung {
		r.errs = append(r.errs, errors.New("Strings called more than once"))
		return
	}
	r.strung = true
	raw, err := fs.ReadFile(fsys, "en.json")
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("strings: %w", err))
		return
	}
	var msgs map[string]string
	if err := json.Unmarshal(raw, &msgs); err != nil {
		r.errs = append(r.errs, fmt.Errorf("strings: en.json: %w", err))
		return
	}
	// The module prefix keeps keys apart from the core's and from other modules'.
	prefix := r.name + "."
	for k, v := range msgs {
		if !strings.HasPrefix(k, prefix) || len(k) == len(prefix) {
			r.errs = append(r.errs, fmt.Errorf("strings: key %q does not start with %q", k, prefix))
			continue
		}
		r.app.uiStrings[k] = v
	}
}

func (r *registrar) PublicStrings(fsys fs.FS) {
	if r.public {
		r.errs = append(r.errs, errors.New("PublicStrings called more than once"))
		return
	}
	r.public = true
	files, err := fs.Glob(fsys, "*.json")
	if err != nil || len(files) == 0 {
		r.errs = append(r.errs, errors.New("public strings: no <locale>.json at the root"))
		return
	}
	prefix := r.name + "."
	for _, name := range files {
		locale := strings.TrimSuffix(name, ".json")
		if site.CheckLocale(locale) != nil {
			r.errs = append(r.errs, fmt.Errorf("public strings: %s: the name is not a language code", name))
			continue
		}
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			r.errs = append(r.errs, fmt.Errorf("public strings: %w", err))
			continue
		}
		msgs, err := theme.ParseMessages(raw)
		if err != nil {
			r.errs = append(r.errs, fmt.Errorf("public strings: %s: %w", name, err))
			continue
		}
		if r.app.publicStrings[locale] == nil {
			r.app.publicStrings[locale] = map[string]theme.Message{}
		}
		for k, v := range msgs {
			if !strings.HasPrefix(k, prefix) || len(k) == len(prefix) {
				r.errs = append(r.errs, fmt.Errorf("public strings: %s: key %q does not start with %q", name, k, prefix))
				continue
			}
			r.app.publicStrings[locale][k] = v
		}
	}
}

func (r *registrar) Rerender(w http.ResponseWriter, req *http.Request, path string, status int, state any) bool {
	return r.app.rerender(w, req, path, status, state)
}

// regBadge is a module's Badge registration.
type regBadge struct {
	module, item string
	count        func(ctx context.Context, siteID, userID int64) (int, string)
}

func (r *registrar) Badge(itemID string, f func(ctx context.Context, siteID, userID int64) (int, string)) {
	if f == nil {
		r.errs = append(r.errs, fmt.Errorf("Badge %q called with a nil func", itemID))
		return
	}
	for _, b := range r.app.badges {
		if b.module == r.name && b.item == itemID {
			r.errs = append(r.errs, fmt.Errorf("Badge for menu item %q set twice", itemID))
			return
		}
	}
	r.app.badges = append(r.app.badges, regBadge{module: r.name, item: itemID, count: f})
}

func (r *registrar) Publish(ctx context.Context, e events.Event) { r.app.events.Publish(ctx, e) }

func (r *registrar) Subscribe(pattern string, priority int, h events.Handler) {
	switch {
	case !events.ValidPattern(pattern):
		r.errs = append(r.errs, fmt.Errorf("Subscribe: invalid event pattern %q (use a name, a prefix like \"content.*\" or \"*\")", pattern))
	case h == nil:
		r.errs = append(r.errs, errors.New("Subscribe called with a nil handler"))
	default:
		r.app.events.Subscribe(pattern, priority, h)
	}
}

func (r *registrar) SubscribeEverywhere(pattern string, priority int, h events.Handler) {
	switch {
	case !events.ValidPattern(pattern):
		r.errs = append(r.errs, fmt.Errorf("SubscribeEverywhere: invalid event pattern %q (use a name, a prefix like \"content.*\" or \"*\")", pattern))
	case h == nil:
		r.errs = append(r.errs, errors.New("SubscribeEverywhere called with a nil handler"))
	default:
		r.app.events.SubscribeEverywhere(pattern, priority, h)
	}
}

func (r *registrar) Preset(name, spec string) {
	switch {
	case !theme.PresetName.MatchString(name):
		r.errs = append(r.errs, fmt.Errorf("preset %q: names use lower-case letters, digits, - and _", name))
		return
	case theme.IsBuiltinPreset(name):
		r.errs = append(r.errs, fmt.Errorf("preset %q is built in; choose another name", name))
		return
	}
	if by, dup := r.app.presetBy[name]; dup {
		r.errs = append(r.errs, fmt.Errorf("preset %q already registered by module %q", name, by))
		return
	}
	p, err := theme.ParsePreset(spec)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("preset %q: %w", name, err))
		return
	}
	r.app.presets[name], r.app.presetBy[name] = p, r.name
}

func (r *registrar) Media() module.MediaLookup { return mediaLookup{r.app} }

func (r *registrar) MediaWriter() module.MediaWriter { return mediaWriter{r.app} }

func (r *registrar) People() module.People { return peopleLookup{r.app} }

// regReady is a module's Ready func.
type regReady struct {
	module string
	f      func() error
}

func (r *registrar) Ready(f func() error) {
	if f == nil {
		r.errs = append(r.errs, errors.New("Ready called with a nil func"))
		return
	}
	r.app.ready = append(r.app.ready, regReady{module: r.name, f: f})
}

func (r *registrar) ThemeBlocks() []module.ThemeBlockSet { return r.app.themeBlocks }

func (r *registrar) ThemeSupports() map[string]*theme.Supports { return r.app.themeSupports }

func (r *registrar) Job(d jobs.Def) {
	d.Module = r.name
	if err := r.app.jobs.Define(d); err != nil {
		r.errs = append(r.errs, err)
	}
}

func (r *registrar) Enqueue(ctx context.Context, db bun.IDB, name string, siteID int64, payload any, dedupe string) error {
	return r.app.jobs.Enqueue(ctx, db, name, siteID, payload, dedupe)
}

func (r *registrar) EnqueueWith(ctx context.Context, db bun.IDB, name string, siteID int64, payload any, dedupe string, o jobs.EnqueueOpts) error {
	return r.app.jobs.EnqueueWith(ctx, db, name, siteID, payload, dedupe, o)
}

func (r *registrar) Templates(fsys fs.FS) { r.templates = append(r.templates, fsys) }

func (r *registrar) Command(name, usage string, run func(ctx context.Context, args []string) error) {
	words := strings.Fields(name)
	if len(words) == 0 {
		r.errs = append(r.errs, errors.New("command name is empty"))
		return
	}
	if c, ok := r.app.findCommand(words); ok && len(c.words) == len(words) {
		r.errs = append(r.errs, fmt.Errorf("command %q already registered", name))
		return
	}
	r.app.commands = append(r.app.commands, command{words: words, usage: usage, migrate: true, lock: lockShared, run: run})
	r.facts.Commands = append(r.facts.Commands, strings.Join(words, " "))
}

func (r *registrar) Mailer() notify.Mailer     { return r.app.mailer }
func (r *registrar) Telegram() notify.Telegram { return r.app.telegram }
func (r *registrar) DataDir() string           { return r.app.cfg.DataDir }

func (r *registrar) Secret(name string) ([]byte, error) {
	if !strings.HasPrefix(name, r.name+".") || len(name) == len(r.name)+1 || strings.ContainsAny(name, `/\`) {
		return nil, fmt.Errorf("secret %q: the name must be %q followed by a plain word", name, r.name+".")
	}
	return r.app.keyNow(name)
}

func (r *registrar) AdminURL(pathAndQuery string) string {
	if o := r.app.adminOrigin(); o != "" {
		return o + pathAndQuery
	}
	return ""
}

func (r *registrar) Renderer() module.Renderer { return renderer{r.app} }

// mcpToolName is a module tool's name: "<module>_<tool>", no dots (the Anthropic and OpenAI APIs take
// ^[a-zA-Z0-9_-]+$ only).
var mcpToolName = regexp.MustCompile(`^[a-z][a-z0-9]*_[a-z0-9_]+$`)

// mcpToolNameMax is the longest tool name the Anthropic and OpenAI APIs accept.
const mcpToolNameMax = 64

// regMCPTool remembers the module of an MCP tool, for the operation check at the end of the start.
type regMCPTool struct {
	module string
	tool   module.MCPTool
}

func (r *registrar) MCPTool(t module.MCPTool) {
	if !mcpToolName.MatchString(t.Name) || !strings.HasPrefix(t.Name, r.name+"_") {
		r.errs = append(r.errs, fmt.Errorf("MCP tool %q: name it %s<tool> in lower-case letters, digits and _", t.Name, r.name+"_"))
		return
	}
	if len(t.Name) > mcpToolNameMax {
		r.errs = append(r.errs, fmt.Errorf("MCP tool %q: name longer than %d characters", t.Name, mcpToolNameMax))
		return
	}
	if mcpserver.IsCoreTool(t.Name) {
		r.errs = append(r.errs, fmt.Errorf("MCP tool %q is a core tool", t.Name))
		return
	}
	for _, x := range r.app.mcpTools {
		if x.tool.Name == t.Name {
			r.errs = append(r.errs, fmt.Errorf("MCP tool %q already registered", t.Name))
			return
		}
	}
	if len(t.Input) > 0 {
		var schema struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(t.Input, &schema); err != nil || schema.Type != "object" {
			r.errs = append(r.errs, fmt.Errorf("MCP tool %q: Input must be a JSON Schema of type object", t.Name))
			return
		}
	}
	r.app.mcpTools = append(r.app.mcpTools, regMCPTool{module: r.name, tool: t})
}

// checkMCPTools checks the operation of every module tool once all of them are registered: it must exist, be the
// tool's module's and be open to tokens.
func (a *App) checkMCPTools() error {
	if len(a.mcpTools) == 0 {
		return nil
	}
	_, api := adminapi.New(adminapi.Deps{ModuleOps: a.apiOps})
	ops := adminapi.Operations(api.OpenAPI())
	var errs []error
	for _, x := range a.mcpTools {
		op, ok := ops[x.tool.Op]
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("module %q: MCP tool %q runs unknown operation %q", x.module, x.tool.Name, x.tool.Op))
		case op.Module == "":
			errs = append(errs, fmt.Errorf("module %q: MCP tool %q runs %q, the core's operation", x.module, x.tool.Name, x.tool.Op))
		case op.Module != x.module:
			errs = append(errs, fmt.Errorf("module %q: MCP tool %q runs %q of module %q", x.module, x.tool.Name, x.tool.Op, op.Module))
		case op.Token == adminapi.TokenNever:
			errs = append(errs, fmt.Errorf("module %q: MCP tool %q runs %q, which API tokens may not call", x.module, x.tool.Name, x.tool.Op))
		}
	}
	return errors.Join(errs...)
}

// mcpToolList lists the module tools in registration order.
func (a *App) mcpToolList() []module.MCPTool {
	out := make([]module.MCPTool, len(a.mcpTools))
	for i, x := range a.mcpTools {
		out[i] = x.tool
	}
	return out
}

var permissionID = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

func (r *registrar) Permission(p module.Permission) {
	if err := r.app.addPermission(p); err != nil {
		r.errs = append(r.errs, err)
		return
	}
	r.facts.Permissions = append(r.facts.Permissions, p.ID)
}

// addPermission records p; a malformed or already registered ID is an error.
func (a *App) addPermission(p module.Permission) error {
	if !permissionID.MatchString(p.ID) {
		return fmt.Errorf("permission id %q is invalid", p.ID)
	}
	for _, q := range a.perms {
		if q.ID == p.ID {
			return fmt.Errorf("permission %q already registered", p.ID)
		}
	}
	a.perms = append(a.perms, p)
	return nil
}

// collectionType is a type id: dot-separated lower-case words, safe in a URL path.
var collectionType = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

// regCollection and regMenu remember which module made a registration, so the check
// that runs once every module has registered can name it.
type regCollection struct {
	module string
	def    module.CollectionDef
}

type regMenu struct {
	module string
	item   module.MenuItem
}

func (r *registrar) Collection(def module.CollectionDef) {
	switch {
	case !collectionType.MatchString(def.Type):
		r.errs = append(r.errs, fmt.Errorf("collection type %q is invalid", def.Type))
		return
	case def.Impl == nil:
		r.errs = append(r.errs, fmt.Errorf("collection %q has no implementation", def.Type))
		return
	case !adminapi.IsSection(def.Section):
		r.errs = append(r.errs, fmt.Errorf("collection %q: unknown menu section %q", def.Type, def.Section))
		return
	case def.Icon != "" && !slices.Contains(module.ItemIcons, def.Icon):
		r.errs = append(r.errs, fmt.Errorf("collection %q: unknown icon %q", def.Type, def.Icon))
		return
	}
	if err := checkAlwaysUsed(def); err != nil {
		r.errs = append(r.errs, err)
		return
	}
	for _, c := range r.app.collections {
		if c.def.Type == def.Type {
			r.errs = append(r.errs, fmt.Errorf("collection %q already registered by module %q", def.Type, c.module))
			return
		}
	}
	r.app.collections = append(r.app.collections, regCollection{module: r.name, def: def})
}

func (r *registrar) AdminMenu(item module.MenuItem) {
	switch {
	case !adminapi.IsSection(item.Section):
		r.errs = append(r.errs, fmt.Errorf("menu item %q: unknown section %q", item.ID, item.Section))
		return
	case item.ID == "" || item.Label == "" || !strings.HasPrefix(item.Route, "/"):
		r.errs = append(r.errs, fmt.Errorf("menu item %q needs an id, a label and a route starting with /", item.ID))
		return
	case item.Icon != "" && !slices.Contains(module.ItemIcons, item.Icon):
		r.errs = append(r.errs, fmt.Errorf("menu item %q: unknown icon %q", item.ID, item.Icon))
		return
	case item.Screen != "" && !screenRoute(r.name, item.Route):
		r.errs = append(r.errs, fmt.Errorf("menu item %q: a screen's route must be /x/%s or start with /x/%s/", item.ID, r.name, r.name))
		return
	}
	for _, m := range r.app.menu {
		if m.item.Section == item.Section && m.item.ID == item.ID {
			r.errs = append(r.errs, fmt.Errorf("menu item %s/%s already registered by module %q", item.Section, item.ID, m.module))
			return
		}
	}
	r.app.menu = append(r.app.menu, regMenu{module: r.name, item: item})
}

// regGroup is a declared Content panel group with the module that declared it (its switch shows or hides the group).
type regGroup struct {
	module string
	group  module.PanelGroup
}

// panelGroupID is the form of a panel group id; the module's name or "<module>_<name>" is checked besides.
var panelGroupID = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func (r *registrar) PanelGroup(g module.PanelGroup) {
	switch {
	case g.ID == module.GroupTypes || g.ID == module.GroupWorkflow || g.ID == module.GroupFooter:
		r.errs = append(r.errs, fmt.Errorf("panel group %q: reserved", g.ID))
		return
	case !panelGroupID.MatchString(g.ID):
		r.errs = append(r.errs, fmt.Errorf("panel group %q: id must be lower case letters, digits and _", g.ID))
		return
	case g.ID != r.name && !strings.HasPrefix(g.ID, r.name+"_"):
		r.errs = append(r.errs, fmt.Errorf("panel group %q: id must be %q or start with %q", g.ID, r.name, r.name+"_"))
		return
	case g.Label == "":
		r.errs = append(r.errs, fmt.Errorf("panel group %q: needs a label", g.ID))
		return
	}
	for _, d := range r.app.groups {
		if d.group.ID == g.ID {
			r.errs = append(r.errs, fmt.Errorf("panel group %q already declared", g.ID))
			return
		}
	}
	r.app.groups = append(r.app.groups, regGroup{module: r.name, group: g})
}

// knownGroup reports whether group may hold an item of section: a fixed group of the content section or one a module
// declared (only the content section has groups).
func (a *App) knownGroup(section, group string) bool {
	if adminapi.IsGroup(section, group) {
		return true
	}
	return section == module.SectionContent && slices.ContainsFunc(a.groups, func(g regGroup) bool { return g.group.ID == group })
}

// checkRegistrations runs after every module registered, so a module may register a
// permission after it declared the collection or menu item that uses it.
func (a *App) checkRegistrations() error {
	known := map[string]bool{}
	for _, p := range a.perms {
		known[p.ID] = true
	}
	var errs []error
	alias := map[string]string{}
	for _, d := range a.deprecated {
		alias[d.old] = d.replacement
		if _, plain := a.funcs[d.replacement]; !plain && !a.bound.names[d.replacement] {
			errs = append(errs, fmt.Errorf("module %q: deprecated func %q points to %q that nobody registered", d.module, d.old, d.replacement))
		}
	}
	// Aliases pointing back to themselves would call each other forever; each cycle is reported once.
	inCycle := map[string]bool{}
	for _, d := range a.deprecated {
		path := []string{d.old}
		for next, ok := alias[d.old]; ok && !inCycle[d.old]; next, ok = alias[next] {
			if next == d.old {
				for _, n := range path {
					inCycle[n] = true
				}
				errs = append(errs, fmt.Errorf("module %q: deprecated funcs form a cycle: %q", d.module, append(path, next)))
				break
			}
			if slices.Contains(path, next) {
				break // a cycle further on, reported from one of its own names
			}
			path = append(path, next)
		}
	}
	for _, c := range a.collections {
		p := c.def.Perms
		for _, id := range []string{p.Create, p.Edit, p.EditOwn, p.Publish, p.Delete} {
			if id != "" && !known[id] {
				errs = append(errs, fmt.Errorf("module %q: collection %q uses permission %q that nobody registered", c.module, c.def.Type, id))
			}
		}
	}
	for _, c := range a.collections {
		if c.def.Group != "" && !a.knownGroup(c.def.Section, c.def.Group) {
			errs = append(errs, fmt.Errorf("module %q: collection %q: unknown group %q in section %q", c.module, c.def.Type, c.def.Group, c.def.Section))
		}
	}
	for _, m := range a.menu {
		if m.item.Group != "" && !a.knownGroup(m.item.Section, m.item.Group) {
			errs = append(errs, fmt.Errorf("module %q: menu item %q: unknown group %q in section %q", m.module, m.item.ID, m.item.Group, m.item.Section))
		}
		if m.item.Perm != "" && !known[m.item.Perm] {
			errs = append(errs, fmt.Errorf("module %q: menu item %s/%s uses permission %q that nobody registered", m.module, m.item.Section, m.item.ID, m.item.Perm))
		}
	}
	for _, m := range a.menu {
		if _, ok := a.extensionOf(m.module); m.item.Screen != "" && !ok {
			errs = append(errs, fmt.Errorf("module %q: menu item %q names screen %q but the module serves no admin extension", m.module, m.item.ID, m.item.Screen))
		}
	}
	errs = append(errs, a.checkExtensions()...)
	for _, b := range a.badges {
		if !slices.ContainsFunc(a.menu, func(m regMenu) bool { return m.module == b.module && m.item.ID == b.item }) {
			errs = append(errs, fmt.Errorf("module %q: badge for menu item %q the module did not add", b.module, b.item))
		}
	}
	for _, g := range a.settingDefs {
		if g.def.Perm != "" && !known[g.def.Perm] {
			errs = append(errs, fmt.Errorf("module %q: settings group %q uses permission %q that nobody registered", g.module, g.def.ID, g.def.Perm))
		}
	}
	return errors.Join(errs...)
}

// collectionDefs lists the registered collections in registration order.
func (a *App) collectionDefs() []module.CollectionDef {
	out := make([]module.CollectionDef, len(a.collections))
	for i, c := range a.collections {
		out[i] = c.def
	}
	return out
}

// moduleBadges lists the badges of the module menu items for the admin manifest.
func (a *App) moduleBadges() []adminapi.ModuleBadge {
	var out []adminapi.ModuleBadge
	for _, b := range a.badges {
		for _, m := range a.menu {
			if m.module == b.module && m.item.ID == b.item {
				out = append(out, adminapi.ModuleBadge{Section: m.item.Section, Item: b.item, Label: b.module + ".badge." + b.item, Count: b.count})
			}
		}
	}
	return out
}

// panelGroups lists the declared Content panel groups in registration order.
func (a *App) panelGroups() []module.PanelGroup {
	out := make([]module.PanelGroup, len(a.groups))
	for i, g := range a.groups {
		out[i] = g.group
	}
	return out
}

// menuItems lists the module menu items in registration order.
func (a *App) menuItems() []module.MenuItem {
	out := make([]module.MenuItem, len(a.menu))
	for i, m := range a.menu {
		out[i] = m.item
	}
	return out
}
