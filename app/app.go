// Package app wires the core and the modules into one runnable application.
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/uptrace/bun"

	"openholm.com/core/admin"
	"openholm.com/core/adminapi"
	"openholm.com/core/auth"
	"openholm.com/core/catalog"
	"openholm.com/core/changes"
	"openholm.com/core/config"
	"openholm.com/core/db"
	"openholm.com/core/events"
	"openholm.com/core/instances"
	"openholm.com/core/jobs"
	"openholm.com/core/live"
	"openholm.com/core/mcpserver"
	"openholm.com/core/media"
	"openholm.com/core/media/storage"
	"openholm.com/core/menus"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
	"openholm.com/core/notify"
	"openholm.com/core/preview"
	"openholm.com/core/rendercache"
	"openholm.com/core/schedule"
	"openholm.com/core/settings"
	"openholm.com/core/site"
	"openholm.com/core/texts"
	"openholm.com/core/theme"
	"openholm.com/core/views"
)

// App is the assembled core plus its modules.
type App struct {
	cfg      config.Config
	db       *bun.DB
	sites    *site.Store
	auth     *auth.Store
	previews *preview.Store
	views    *views.Store
	// texts keeps the sites' overrides of public texts; textCache holds them in memory for the renders.
	texts     *texts.Store
	textCache *textCache
	settings  *settings.Store
	menus     *menus.Store
	media     *media.Store
	// fetchURL fetches files "From URL" for the admin API and the media writer (public addresses only).
	// Tests in this package replace it with a client that reaches their loopback server.
	fetchURL *http.Client
	jobs     *jobs.Runner // background jobs; runs only in serve
	events   *events.Bus
	live     *live.Hub          // the open admin tabs that follow the changes
	cache    *rendercache.Cache // rendered public pages and fragments
	mailer   notify.Mailer      // from the config, built once
	telegram notify.Telegram
	// newS3 makes the driver of the S3 settings for the commands that reach the bucket whatever the storage is.
	newS3 func(config.S3Config) (storage.Driver, error)
	// mediaBase is publicBase of the configuration.
	mediaBase string
	// deletesWake tells the server that bucket deletes were queued; deletesDelay later it runs their job.
	deletesWake  chan struct{}
	deletesDelay time.Duration
	// hideTimeout is how long the daily purge may take to hide trashed files (jobs_core.go; tests shorten it).
	hideTimeout time.Duration
	// schedules are the entries' publish and unpublish times; the job adminapi.JobScheduledPublish runs each.
	schedules *schedule.Store
	// apiDeps are the Deps the admin API was built with (adminRouter); the scheduled runs act through them.
	apiDeps atomic.Pointer[adminapi.Deps]

	throttle    *auth.Throttle      // sign-in throttling, in the database (shared by the copies)
	migrations  []migrate.Set       // module sets, in module order
	perms       []module.Permission // core first, then modules in module order
	collections []regCollection
	deprecated  []regDeprecated   // DeprecatedFunc registrations
	funcs       template.FuncMap  // plain template funcs of every module
	bound       *boundFuncs       // theme-bound ones
	funcBy      map[string]string // template func name → the module that registered it (deprecated aliases too)
	menu        []regMenu
	groups      []regGroup     // declared by modules (Registrar.PanelGroup)
	extensions  []regExtension // module admin extensions (Registrar.AdminExtension), in module order
	extUnread   sync.Map       // names of modules whose dev build could not be read last time (extFiles)
	settingDefs []regSettings
	authz       auth.Authorizer // from Options; nil means the role-based default
	routes      []route
	fallbacks   []fallback // by ascending order
	// LocaleGuard registrations, in module order.
	localeGuards []func(ctx context.Context, siteID int64, code string) error
	commands     []command            // module commands
	changes      *changes.Log         // the change log of the caches across copies and CLI commands
	apiOps       []adminapi.ModuleOps // module admin API operations, in module order
	mcpTools     []regMCPTool         // module MCP tools, in module order
	uiStrings    map[string]string    // module admin strings (English)
	// publicStrings are the modules' strings for public pages (Registrar.PublicStrings), by locale.
	publicStrings theme.Strings
	// coreKeys are the keys of the core's own public strings (strings/<locale>.json).
	coreKeys  map[string]bool
	badges    []regBadge   // module menu badges, in module order
	rerenderH http.Handler // the public routes without the render cache (Registrar.Rerender)
	// drawShare draws 0 to 99 for a new visitor of a theme test; tests in this package replace it.
	drawShare func() int
	// pages resolves the page items of the menus; registered by one module (pagesBy).
	pages   module.PageResolver
	pagesBy string
	// themeSet are the loaded themes by id: a snapshot readers take without a lock (themes); a dev reload swaps in
	// a new map (setTheme).
	themeSet atomic.Pointer[map[string]*theme.Theme]
	themeMu  sync.Mutex // orders the swaps
	// dev is the dev server's reload, overlay and metrics state; nil outside dev.
	dev *devState
	// built names the modules of the build; versions are their versions; infos are theirs in module order.
	built    map[string]bool
	versions map[string]string
	infos    []module.Info
	// mods are the modules in module order; facts are what each one registered that no other record keeps with
	// its name (permissions, commands), by module name, for the catalog.
	mods  []module.Module
	facts map[string]*catalog.Facts
	// themeRegs keep what each theme registered (prepare steps, derived settings), by theme id.
	themeRegs map[string]*themeRegistrar
	// themeParts are the compiled themes as the build gave them, by theme id (theme copy reads their files).
	themeParts map[string]module.Theme
	// themeBlocks are the compiled themes' blocks, by theme id (Registrar.ThemeBlocks); nil until the themes load.
	themeBlocks []module.ThemeBlockSet
	// themeSupports are the compiled themes' theme.json supports, by theme id (Registrar.ThemeSupports).
	themeSupports map[string]*theme.Supports
	// ready are the modules' Ready funcs, in module order.
	ready []regReady
	// Image presets: the modules' (and which module declared each), then per theme the built-in, module and
	// theme presets together (sitePresets).
	presets      map[string]theme.Preset
	presetBy     map[string]string
	basePresets  map[string]theme.Preset
	themePresets map[string]map[string]theme.Preset
	themeImgs    themeImages // theme files read as image sources
	mediaWarned  onceLog     // missing files met while rendering, logged once
	handler      http.Handler
	// emptyDropWarned logs the first cache.drop event without tags.
	emptyDropWarned sync.Once
	// lastPoll is when the change log was last polled without an error (applyChanges; only its goroutine uses it).
	lastPoll time.Time
	// staleWarned is when applyChanges last warned of a stall; zero while the polls are in time.
	staleWarned time.Time
	// owedFlush: an append to the change log failed, so the other copies missed a change; the poll loop appends a
	// flush row until one gets through (payFlush).
	owedFlush atomic.Bool
	// replaced: a restore put another database file in place and closed the DB; the command appends no flush row.
	replaced bool
	// wroteNothing: the command only read (openholm migrate --status, openholm migrate with nothing pending); it appends no
	// flush row. RunCommand clears it.
	wroteNothing bool

	lock *dataLock // data dir lock held by the running command, if any
	// instances registers a serving process in the register of copies on the database.
	instances *instances.Registry
	// indexMu orders the reference index's read-then-write updates, so the last one reads the newest entry.
	indexMu sync.Mutex
	// switchMu orders module switches, theme switches and theme tests: each reads the site, then writes.
	switchMu sync.Mutex

	stdin          io.Reader
	stdout, stderr io.Writer
	now            func() time.Time
}

// permThemes lets a role switch the site's theme and edit its settings.
const permThemes = adminapi.PermThemes

// renderCacheBytes caps the render cache's memory.
const renderCacheBytes = 32 << 20

// fallback is a handler tried for a request nothing served; it reports whether it answered. module registered it.
type fallback struct {
	order  int
	h      func(w http.ResponseWriter, r *http.Request) bool
	module string
}

// route is a module's public route; module registered it.
type route struct {
	method, pattern string
	h               http.HandlerFunc
	module          string
}

// Options tunes how the core runs.
type Options struct {
	// Authorizer replaces the role-based default.
	Authorizer auth.Authorizer
}

// New opens the database, registers the modules in dependency order and loads the themes. parts are the
// modules and the themes (module.Theme) of the build.
func New(ctx context.Context, cfg config.Config, parts ...module.Module) (*App, error) {
	return NewWith(ctx, cfg, Options{}, parts...)
}

// NewWith is New with options.
func NewWith(ctx context.Context, cfg config.Config, opts Options, parts ...module.Module) (*App, error) {
	mods, themes := splitParts(parts)
	ordered, err := module.Order(mods)
	if err != nil {
		return nil, err
	}
	dbo := db.Options{Path: cfg.DBPath(), URL: cfg.Database.URL, Schema: cfg.Database.Schema, MaxConns: cfg.Database.MaxConns}
	// Several copies of Openholm share a Postgres database but not a local disk. Tests that set no storage are let through
	// on the test-mode Postgres (an empty URL): they keep their media in their temp dir.
	if db.IsPostgres(dbo) && cfg.Storage != "s3" && !(dbo.URL == "" && cfg.Storage == "") {
		return nil, errors.New("postgres needs OPENHOLM_STORAGE=s3 (several copies cannot share a local disk)")
	}
	drv, err := mediaDriver(cfg)
	if err != nil {
		return nil, err
	}
	bdb, err := db.Open(ctx, dbo)
	if err != nil {
		return nil, err
	}
	cfg.AdminHost = site.NormalizeHost(cfg.AdminHost)
	a := &App{cfg: cfg, db: bdb, sites: site.NewStore(bdb), auth: auth.NewStore(bdb), authz: opts.Authorizer,
		events: events.New(), live: live.New(), cache: rendercache.New(renderCacheBytes),
		fetchURL: media.NewURLClient(media.PublicAddr, nil), mailer: notify.NewMailer(cfg.SMTP), telegram: notify.NewTelegram(cfg.TelegramToken, nil, ""),
		presets: map[string]theme.Preset{}, presetBy: map[string]string{}, themeRegs: map[string]*themeRegistrar{}, themeParts: map[string]module.Theme{},
		uiStrings: map[string]string{}, publicStrings: theme.Strings{}, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, now: time.Now}
	if err := a.seedCoreStrings(); err != nil {
		bdb.Close()
		return nil, err
	}
	a.newS3 = func(c config.S3Config) (storage.Driver, error) { return storage.NewS3(c) }
	a.mediaBase = publicBase(cfg)
	a.drawShare = drawShare
	a.deletesWake, a.deletesDelay, a.hideTimeout = make(chan struct{}, 1), deletesDelay, hideTimeout
	if cfg.Dev {
		a.dev = newDevState()
	}
	a.throttle = auth.NewThrottle(bdb, func() time.Time { return a.now() })
	a.previews = preview.NewStore(bdb, func() time.Time { return a.now() })
	a.views = views.NewStore(bdb, func() time.Time { return a.now() })
	a.texts = texts.NewStore(bdb, func() time.Time { return a.now() })
	a.textCache = newTextCache(a.texts.List)
	// The preview key lets the admin show a share link again. It lives in the database, which is not migrated yet:
	// the store asks for it on first use. Without it links still work, so a failure is logged, not fatal.
	a.previews.SetKeyFunc(func() ([]byte, error) { return a.keyNow(previewKeyName) })
	a.settings = settings.NewStore(bdb, func() time.Time { return a.now() })
	a.menus = menus.NewStore(bdb, func() time.Time { return a.now() })
	a.media = media.NewStore(bdb, drv, func() time.Time { return a.now() })
	a.media.SetCacheDir(filepath.Join(cfg.DataDir, "cache", "media"))
	if cfg.Storage == "s3" {
		a.media.SetRemote(a.mediaBase)
	}
	a.media.SetOnQueued(a.deletesQueued)
	a.media.SetOnBuilt(a.variantsBuilt)
	a.media.SetOnForgotten(a.dropMediaPages)
	a.jobs = jobs.NewRunner(bdb, func() time.Time { return a.now() })
	a.schedules = schedule.NewStore(bdb, func() time.Time { return a.now() })
	a.instances = instances.New(bdb, func() time.Time { return a.now() })
	// Once serve registers this process (on both databases: two SQLite servers overlap during a deploy), the runner
	// shares the queue with the other copies; until then (CLI commands) it is the only one.
	a.jobs.SetInstances(a.instances)
	a.jobs.SetModuleOn(a.moduleOn)
	a.jobs.SetOnChange(func(ctx context.Context) { a.events.Publish(ctx, events.Event{Name: events.JobsChanged}) })
	if err := a.defineCoreJobs(); err != nil {
		bdb.Close()
		return nil, err
	}
	a.settings.OnSiteChange(a.sites.Invalidate)
	// What drops cached data here is written to the change log for the other copies of Openholm on the database, and for
	// the server when this process is a CLI command (copies.go).
	a.changes = changes.New(bdb, func() time.Time { return a.now() }, a.instances.ID)
	a.events.SetOutbox(a.appendEvent)
	a.sites.SetOnInvalidate(func() { a.appendChange(context.Background(), changes.KindSites) })
	a.subscribeIndex()
	a.subscribeSchedules()
	a.subscribeCache()
	a.subscribeLive()
	a.subscribeTexts()
	a.subscribeVariants()
	if err := a.init(ordered, themes); err != nil {
		bdb.Close()
		return nil, err
	}
	return a, nil
}

func (a *App) init(mods []module.Module, themes []module.Theme) error {
	var defaults []fs.FS
	funcs := template.FuncMap{}
	bound := newBoundFuncs()
	a.funcs, a.bound, a.funcBy = funcs, bound, map[string]string{}
	// The core's field, and its theme-bound cached and img; a module registering the name fails like any duplicate.
	funcs["field"] = module.FieldAttr
	bound.names["cached"] = true
	bound.names["img"] = true
	bound.builders = append(bound.builders, a.cachedFuncs, a.imgFuncs)
	// Core permissions come first, so a module reusing an id fails with its own name.
	if err := a.addPermission(module.Permission{ID: "users.manage", Label: "Manage people on the site", Group: "People", Defaults: []string{"site_owner"}}); err != nil {
		return err
	}
	if err := a.addPermission(module.Permission{ID: settings.PermSettings, Label: "Change the site settings", Group: "Site", Defaults: []string{"site_owner"}}); err != nil {
		return err
	}
	if err := a.addPermission(module.Permission{ID: menus.PermEdit, Label: "Edit the site menus", Group: "Site", Defaults: []string{"editor", "site_owner"}}); err != nil {
		return err
	}
	if err := a.addPermission(module.Permission{ID: permThemes, Label: "Change theme and its settings", Group: "Site", Defaults: []string{"site_owner"}}); err != nil {
		return err
	}
	if err := a.addPermission(module.Permission{ID: adminapi.PermModules, Label: "Turn modules on and off", Group: "Site"}); err != nil {
		return err
	}
	for _, p := range mediaPermissions {
		if err := a.addPermission(p); err != nil {
			return err
		}
	}
	a.built, a.versions, a.facts = map[string]bool{}, map[string]string{}, map[string]*catalog.Facts{}
	for _, m := range mods {
		a.built[m.Info().Name] = true
		a.versions[m.Info().Name] = m.Info().Version
		a.infos = append(a.infos, m.Info())
		a.mods = append(a.mods, m)
		f := &catalog.Facts{Requires: m.Info().Requires}
		a.facts[m.Info().Name] = f
		r := &registrar{app: a, name: m.Info().Name, funcs: funcs, bound: bound, facts: f}
		if err := m.Register(r); err != nil {
			return fmt.Errorf("module %q: %w", r.name, err)
		}
		if err := errors.Join(r.errs...); err != nil {
			return fmt.Errorf("module %q: %w", r.name, err)
		}
		defaults = append(defaults, r.templates...)
	}
	if err := a.checkRegistrations(); err != nil {
		return err
	}

	if err := a.loadThemes(themes, defaults); err != nil {
		return err
	}
	if err := a.checkWidgetNames(); err != nil {
		return err
	}
	if len(a.themes()) == 0 {
		slog.Warn("no themes in the build")
	}
	a.mergePresets()
	for _, r := range a.ready {
		if err := r.f(); err != nil {
			return fmt.Errorf("module %q: %w", r.module, err)
		}
	}
	if err := a.checkMCPTools(); err != nil {
		return err
	}

	if err := a.checkAdminHost(context.Background()); err != nil {
		return err
	}

	h, err := a.buildHandler()
	if err != nil {
		return err
	}
	a.handler = h
	return nil
}

// checkAdminHost warns when the admin is off and fails when a site owns the admin host.
// It runs before the migrations, so it reads only what core migration 00001 created.
func (a *App) checkAdminHost(ctx context.Context) error {
	if a.cfg.AdminHost == "" {
		slog.Warn("admin host not set; admin disabled")
		return nil
	}
	tables, err := db.Tables(ctx, a.db, "core_site_hosts")
	if err != nil {
		return fmt.Errorf("check admin host: %w", err)
	}
	if !slices.Contains(tables, "core_site_hosts") {
		return nil // not migrated yet, so no site exists
	}
	var siteID int64
	err = a.db.QueryRowContext(ctx, `SELECT site_id FROM core_site_hosts WHERE host = ?`, a.cfg.AdminHost).Scan(&siteID)
	switch {
	case err == nil:
		return fmt.Errorf("admin host %q belongs to site %d", a.cfg.AdminHost, siteID)
	case errors.Is(err, sql.ErrNoRows):
		return nil
	default:
		return fmt.Errorf("check admin host: %w", err)
	}
}

// Handler returns the HTTP handler serving every site.
func (a *App) Handler() http.Handler { return a.handler }

// Authorizer returns the effective Authorizer: the one from Options, else the role-based default.
func (a *App) Authorizer() auth.Authorizer {
	if a.authz != nil {
		return a.authz
	}
	return auth.NewRoleAuthorizer(a.auth, a.permissionIDs)
}

// permissionIDs lists every registered permission id.
func (a *App) permissionIDs() []string {
	ids := make([]string, len(a.perms))
	for i, p := range a.perms {
		ids[i] = p.ID
	}
	return ids
}

// Sites returns the site store.
func (a *App) Sites() *site.Store { return a.sites }

// Menus returns the menu store.
func (a *App) Menus() *menus.Store { return a.menus }

// TemplateFuncNames lists, sorted, every func a theme template can call: the modules' plain and
// theme-bound funcs (deprecated aliases included) and the core's asset, assetTag, assetPreloads, cached, defined, field,
// img and include.
func (a *App) TemplateFuncNames() []string {
	names := []string{"asset", "assetPreloads", "assetTag", "defined", "include"}
	for k := range a.funcs {
		names = append(names, k)
	}
	for k := range a.bound.names {
		names = append(names, k)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// themes are the loaded themes by id. The map is never changed: a dev reload stores a new one.
func (a *App) themes() map[string]*theme.Theme {
	if m := a.themeSet.Load(); m != nil {
		return *m
	}
	return nil
}

// setTheme swaps in th as theme id (a dev reload).
func (a *App) setTheme(id string, th *theme.Theme) {
	a.themeMu.Lock()
	defer a.themeMu.Unlock()
	m := maps.Clone(a.themes())
	m[id] = th
	a.themeSet.Store(&m)
}

// menuSlots are the menu slots the theme declares; none for a theme that is not installed.
func (a *App) menuSlots(themeID string) []theme.MenuSlot {
	if t := a.themes()[themeID]; t != nil {
		return t.Manifest.Menus
	}
	return nil
}

// patterns are the block patterns the theme ships; none for a theme that is not installed.
func (a *App) patterns(themeID string) []theme.Pattern {
	if t := a.themes()[themeID]; t != nil {
		return t.Patterns()
	}
	return nil
}

// starters are the page starters the theme ships; none for a theme that is not installed.
func (a *App) starters(themeID string) []theme.Starter {
	if t := a.themes()[themeID]; t != nil {
		return t.Starters()
	}
	return nil
}

// resolvePage is the registered PageResolver; ok is false when no module registered one.
func (a *App) resolvePage(ctx context.Context, siteID int64, typ, doc, locale string) (string, string, bool) {
	if a.pages == nil {
		return "", "", false
	}
	return a.pages(ctx, siteID, typ, doc, locale)
}

// Close releases the database.
func (a *App) Close() error { return a.db.Close() }

// buildHandler assembles the router. chi panics on bad patterns; that becomes an error.
func (a *App) buildHandler() (h http.Handler, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("routes: %v", p)
		}
	}()
	// The core's host-independent paths; everything else belongs to the site of the host.
	core := chi.NewRouter()
	core.Use(middleware.GetHead) // HEAD is served wherever GET is
	core.Get("/_health", health)
	core.Get("/_tls/check", a.tlsCheck)

	// The site middleware runs before routing: it may strip a language prefix from the path.
	r := chi.NewRouter()
	r.Use(middleware.GetHead, withImagePage, a.withSiteRequest)
	if a.cfg.AdminHost != "" {
		r.Get("/admin", a.adminRedirect)
		r.Get("/admin/*", a.adminRedirect)
	}
	r.Get("/_assets/*", a.serveAssets)
	r.Get("/_preview/{token}", a.servePreview)
	r.Get("/_media/{pid}/{name}", a.serveMedia)
	r.Get("/_media/{pid}/v/{preset}/{file}", a.serveVariant)
	r.Get("/_openholm/bridge.js", serveBridge)
	r.Get(manifestPath, a.serveWebManifest)
	r.Get("/favicon.ico", a.serveFavicon)
	for _, rt := range a.routes {
		r.MethodFunc(rt.method, rt.pattern, a.gateRoute(rt))
	}
	r.NotFound(a.notFound)
	r.MethodNotAllowed(methodNotAllowed)
	// The render cache sits after the site middleware: its key needs the site and the language. The theme's 500
	// page comes right after it too (it needs the site and the language), outside the cache, which never sees it.
	// The visitor's theme of a theme test is chosen before both: the cache keys by it, the error pages show it.
	errs := errorPages(a)
	sites := site.Middleware(a.sites, a.chooseTheme(errs(http.HandlerFunc(renderer{a}.notFoundPage))))(
		a.chooseTheme(errs(a.cache.Middleware(r))))
	a.rerenderH = site.Middleware(a.sites, http.NotFoundHandler())(a.keepTheme(r))

	var adm http.Handler
	if a.cfg.AdminHost != "" {
		var err error
		if adm, err = a.adminRouter(); err != nil {
			return nil, err
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if a.cfg.Dev { // a page served from the render cache never reaches the renderer's check
			for _, t := range a.themes() {
				a.refreshAssets(t)
			}
		}
		switch {
		case a.dev != nil && req.URL.Path == devTemplatesPath: // the dev server's own page, on any host
			a.dev.metrics.serve(w, req)
		case adm != nil && site.NormalizeHost(req.Host) == a.cfg.AdminHost:
			adm.ServeHTTP(w, req)
		case req.URL.Path == "/_health" || req.URL.Path == "/_tls/check":
			core.ServeHTTP(w, req)
		default:
			sites.ServeHTTP(w, req)
		}
	}), nil
}

func health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, "ok\n")
}

// adminRouter serves the admin host: health, the API, the module admin extensions and the SPA.
func (a *App) adminRouter() (http.Handler, error) {
	spa, err := admin.Handler(a.siteOrigins)
	if err != nil {
		return nil, err
	}
	r := chi.NewRouter()
	r.Use(middleware.GetHead) // HEAD is served wherever GET is
	r.Get("/_health", health)
	r.Get("/_tls/check", a.tlsCheck)
	d := a.adminDeps()
	a.apiDeps.Store(&d)
	api, doc := adminapi.New(d)
	// The sign-in screen needs the brand before a session exists: public, read-only, outside the API.
	bh := adminapi.BrandHandler(d)
	r.Handle("/api/brand.css", bh)
	r.Handle("/api/brand/{kind}", bh)
	r.Handle("/api/v1", api)
	r.Handle("/api/v1/*", api)
	r.Handle("/mcp", mcpserver.New(mcpserver.Deps{
		API: api, OpenAPI: doc.OpenAPI, Auth: a.auth, Throttle: d.TokenThrottle,
		AdminOrigin: site.Origin(a.cfg.AdminHost, a.cfg.DevSitePort),
		Modules:     a.mcpToolList(), ModuleOn: a.moduleOn,
	}))
	// MCP clients probe /.well-known/oauth-* after a 401: a plain 404 says there is no OAuth, where the SPA's HTML
	// would look like a document.
	r.Handle("/.well-known/*", http.NotFoundHandler())
	r.Get("/assets/ext/{module}/*", a.serveExtension)
	r.NotFound(spa.ServeHTTP)
	r.MethodNotAllowed(spa.ServeHTTP)
	return r, nil
}

// adminDeps are what the admin API is built with. The throttle of access tokens is shared with /mcp
// (Deps.TokenThrottle).
func (a *App) adminDeps() adminapi.Deps {
	return adminapi.Deps{
		Auth: a.auth, Sites: a.sites, Authz: a.Authorizer(), Throttle: a.throttle,
		TokenThrottle: auth.NewThrottle(a.db, time.Now).Named("token"), ForgotThrottle: auth.NewThrottle(a.db, time.Now).Named("forgot"),
		AdminHost: a.cfg.AdminHost, Perms: func() []module.Permission { return a.perms },
		Collections: a.collectionDefs, Menu: a.menuItems, PanelGroups: a.panelGroups,
		AddHost: a.AddHost, RemoveHost: a.RemoveHost, SetPrimaryHost: a.SetPrimaryHost,
		Previews:     a.previews,
		Views:        a.views,
		Settings:     a.settings,
		Menus:        a.menus,
		Media:        a.media,
		MediaDriver:  a.cfg.Storage,
		FetchURL:     a.fetchURL,
		Presets:      a.sitePresets,
		MenuSlots:    a.menuSlots,
		Starters:     a.starters,
		Patterns:     a.patterns,
		Pages:        a.resolvePage,
		SiteOrigin:   func(host string) string { return site.Origin(host, a.cfg.DevSitePort) },
		Now:          func() time.Time { return a.now() },
		CreateSite:   a.CreateSite,
		AddLocale:    a.AddLocale,
		Themes:       a.themeList,
		Events:       a.events,
		Live:         a.live,
		Strings:      func() map[string]string { return a.uiStrings },
		ModuleOps:    a.apiOps,
		Badges:       a.moduleBadges(),
		Extensions:   a.extensionURLs,
		ModuleOf:     a.moduleOf,
		ModuleOn:     a.moduleOn,
		Modules:      a.Modules,
		SetModule:    a.SetModule,
		SwitchTheme:  a.SwitchTheme,
		StringsTable: a.stringsTableFor,
		PutStrings:   a.putStrings,
		Jobs:         a.jobs,
		Running:      a.instances.Running,
		Schedules:    a.schedules,
		Scheduler:    a.jobs,
		Mailer:       a.mailer,
		Telegram:     a.telegram,

		SaveThemeTest:   a.SaveThemeTest,
		StartThemeTest:  a.StartThemeTest,
		StopThemeTest:   a.StopThemeTest,
		DeleteThemeTest: a.DeleteThemeTest,
	}
}

// scheduleDeps are the Deps the admin API was built with, for the scheduled runs; a process that built no API (no
// admin router yet) gets its own.
func (a *App) scheduleDeps() adminapi.Deps {
	if d := a.apiDeps.Load(); d != nil {
		return *d
	}
	return a.adminDeps()
}

// adminRedirect sends a site's /admin to the admin host, keeping the request's port.
func (a *App) adminRedirect(w http.ResponseWriter, r *http.Request) {
	s, _ := site.FromContext(r.Context())
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	host := a.cfg.AdminHost
	// The port comes from the client; keep it only when it is a valid number.
	if _, port, err := net.SplitHostPort(r.Host); err == nil && validPort(port) {
		host = net.JoinHostPort(host, port)
	}
	http.Redirect(w, r, fmt.Sprintf("%s://%s/?site=%d", scheme, host, s.ID), http.StatusFound)
}

// validPort reports whether p is all digits and in 1..65535.
func validPort(p string) bool {
	n, err := strconv.ParseUint(p, 10, 16)
	return err == nil && n >= 1 && p[0] != '+'
}

// tlsCheck is the on-demand TLS ask endpoint: 200 when ?domain= is a known site host or the admin host.
func (a *App) tlsCheck(w http.ResponseWriter, r *http.Request) {
	domain := r.URL.Query().Get("domain")
	if domain == "" {
		http.Error(w, "missing domain", http.StatusBadRequest)
		return
	}
	if a.cfg.AdminHost != "" && site.NormalizeHost(domain) == a.cfg.AdminHost {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "ok\n")
		return
	}
	_, err := a.sites.ByHost(r.Context(), site.NormalizeHost(domain))
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "ok\n")
	case errors.Is(err, site.ErrNotFound):
		http.Error(w, "unknown domain", http.StatusNotFound)
	default:
		slog.Error("tls check", "domain", domain, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

// buildAssets builds the asset pipeline of every theme into <DataDir>/cache. Only the server does it
// (serve): another command never renders a page, and a CLI run must not pay for esbuild.
// A theme that does not build stops the server, so a bad deploy fails its health check; in dev it is logged
// and the server starts, and the next change to the files rebuilds.
func (a *App) buildAssets() error {
	cacheDir := filepath.Join(a.cfg.DataDir, "cache")
	for _, t := range a.themes() {
		if err := t.BuildAssets(cacheDir); err != nil {
			if !a.cfg.Dev {
				return err
			}
			slog.Error("theme assets build failed", "theme", t.Manifest.ID, "err", err)
		}
	}
	return nil
}

// refreshAssets is the dev-mode check: it rebuilds a theme whose assets changed, drops the rendered pages, which
// link the old fingerprinted URLs, and tells the browsers (a stylesheet swap, a reload or the build error). A no-op
// outside dev.
func (a *App) refreshAssets(t *theme.Theme) {
	if a.dev == nil {
		return
	}
	switch r := t.CheckAssets(a.now()); {
	case r.Err != nil:
		a.dev.notify("error", fmt.Sprintf("Theme %q assets: %v", t.Manifest.ID, r.Err))
	case r.Built:
		a.cache.DropAll()
		a.notifyAssets(t, r.Changed)
	}
}

// serveAssets serves files from the request site's theme, then from the other themes of its test: the first that has
// the file answers.
func (a *App) serveAssets(w http.ResponseWriter, r *http.Request) {
	s, _ := site.FromContext(r.Context())
	ts := a.themesOf(s)
	if len(ts) == 0 {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, themeImagePrefix) {
		a.serveThemeImage(w, r, ts)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/_assets")
	var t *theme.Theme
	for _, t = range ts {
		a.refreshAssets(t)
		if len(ts) == 1 || t.HasAsset(name) {
			break
		}
	}
	// In a running test the cookie picks the theme, so what a plain name gives depends on it: a shared cache must not
	// give one visitor's file to another.
	if a.testActive(s) && !t.HasBuilt(name) {
		w.Header().Add("Vary", "Cookie")
	}
	http.StripPrefix("/_assets", t.Assets()).ServeHTTP(w, r)
}

// notFound answers a request no route matched.
func (a *App) notFound(w http.ResponseWriter, r *http.Request) { renderer{a}.noRoute(w, r) }

// allowMethods are the methods methodNotAllowed reports in Allow.
var allowMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}

// methodNotAllowed answers 405 with an Allow header built from the router.
func methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	rctx := chi.RouteContext(r.Context())
	path := r.URL.Path
	if r.URL.RawPath != "" {
		path = r.URL.RawPath
	}
	var allow []string
	for _, m := range allowMethods {
		// HEAD is served by GET routes (middleware.GetHead).
		probe := m
		if m == "HEAD" {
			probe = "GET"
		}
		if rctx.Routes.Match(chi.NewRouteContext(), probe, path) {
			allow = append(allow, m)
		}
	}
	w.Header().Set("Allow", strings.Join(allow, ", "))
	w.WriteHeader(http.StatusMethodNotAllowed)
}

// Run is the main entry point of an Openholm binary. parts are the modules and the themes of the build.
func Run(parts ...module.Module) { RunWith(Options{}, parts...) }

// RunWith is Run with options.
func RunWith(opts Options, parts ...module.Module) {
	err := run(opts, parts)
	var code exitCode
	switch {
	case errors.As(err, &code):
		os.Exit(int(code))
	case err != nil:
		fmt.Fprintln(os.Stderr, "openholm:", err)
		os.Exit(1)
	}
}

func run(opts Options, parts []module.Module) error {
	ctx := context.Background()
	cfg, err := config.Load(os.Getenv("OPENHOLM_CONFIG"), os.LookupEnv)
	if err != nil {
		return err
	}
	// The supervisor needs neither the database nor the themes: a theme that fails to load must not stop it.
	if len(os.Args) > 1 && os.Args[1] == devCommand {
		return runDev(ctx, cfg, os.Args[2:])
	}
	a, err := NewWith(ctx, cfg, opts, parts...)
	if err != nil {
		return err
	}
	defer a.Close()
	return a.RunCommand(ctx, os.Args[1:])
}
