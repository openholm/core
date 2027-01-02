// Package module defines the contract between the core and feature modules.
package module

import (
	"context"
	"encoding/json"
	"html/template"
	"io/fs"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/uptrace/bun"
	"openholm.com/core/events"
	"openholm.com/core/jobs"
	"openholm.com/core/notify"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// Info describes a module.
type Info struct {
	Name        string            // ^[a-z][a-z0-9_]*$
	Version     string            // semver without "v": "0.1.0"
	Description string            // one English line for the Modules screen
	Requires    map[string]string // module name or "core" -> constraint (see ParseConstraint)
}

// Module is a unit of functionality registered at startup.
type Module interface {
	Info() Info
	Register(r Registrar) error
}

// Theme is a compiled-in theme. app.Run separates parts implementing Theme from modules and calls only
// RegisterTheme on them: Register is never called, so a theme never reaches the module Registrar.
// Info().Name is the theme id and Info().Version its version, as in theme.json (themekit.New does it).
type Theme interface {
	Module
	// Files is the package dir: theme.json, templates/, blocks/, modules/, starters/, assets/, i18n/, *.go.
	Files() fs.FS
	// SourceDir is the absolute package dir at build time; "" when unknown. In dev the theme is read from it.
	SourceDir() string
	RegisterTheme(r ThemeRegistrar) error
}

// ThemeRegistrar is what the core hands to a theme during RegisterTheme. It is smaller than Registrar on
// purpose: a theme presents data, it owns no tables, routes, permissions or jobs.
type ThemeRegistrar interface {
	// TemplateFuncs adds funcs only this theme's templates see. A name any module or the core registered,
	// or one the theme registered already, is a registration error.
	TemplateFuncs(funcs template.FuncMap)
	// ThemeFuncs is TemplateFuncs for funcs that act on the theme (see Registrar.ThemeFuncs).
	ThemeFuncs(f func(theme.Handle) template.FuncMap)
	// PrepareBlock sets the Go prepare step of the theme block typ (blocks/<typ>.schema.json of the theme): it
	// gets the block data and returns what the block template sees. A nil f, an empty typ, a second call for
	// typ or a typ the theme declares no block for is a registration error.
	PrepareBlock(typ string, f func(ctx context.Context, data map[string]any) (map[string]any, error))
	// DeriveSettings computes values from the theme settings (an accent colour → a palette): templates read
	// them with .Setting "theme.<key>", merged over the saved values. A nil f or a second call is a
	// registration error.
	DeriveSettings(f func(values map[string]any) map[string]any)
}

// Registrar is what the core hands to a module during Register.
//
// A module can be switched off per site (Settings → Modules). There the core skips what the module registered with
// PublicRoute and Fallback, leaves its AdminMenu items, Collections and Settings groups out of the admin, and answers
// its API operations with 404 "module_off"; the data stays. Template funcs, subscribers, LocaleGuard, PageResolver
// and commands stay installation-wide; templates ask with .ModuleOn.
type Registrar interface {
	DB() *bun.DB
	Sites() *site.Store
	// Migrations registers the module's goose SQL files; owner = module name. fsys holds a directory per dialect:
	// sqlite/ and postgres/ (from the Postgres baseline on, both with the same versions; migrate.CheckParity checks
	// it). The directory of the database's dialect must hold SQL files: a module without them in postgres/ fails
	// to register on Postgres with "no postgres migrations".
	Migrations(fsys fs.FS)
	PublicRoute(method, pattern string, h http.HandlerFunc) // chi pattern, served on every site host
	TemplateFuncs(funcs template.FuncMap)
	// ThemeFuncs registers funcs that act on the theme they run in: f is called once per theme with
	// that theme's Handle. A name already registered by any module (plain or bound) is a registration error.
	// f must only capture the Handle: the core also calls it once with a stub to learn the func names.
	ThemeFuncs(f func(theme.Handle) template.FuncMap)
	// DeprecatedFunc keeps a renamed or removed template func working for at least one minor core version:
	// old calls replacement (a func registered by any module, checked once every module registered) and
	// logs, once per theme, `theme "<id>": "<old>" is deprecated since <since>, use "<replacement>"`.
	// old must be a name nobody registered; since is the version that deprecated it, like "0.4.0".
	DeprecatedFunc(old, replacement, since string)
	// Fallback adds a handler tried when a public request matches no route or its module found nothing
	// (Renderer.NotFound). Handlers run in ascending order, registration order among equals; the first to
	// return true has answered and the rest are skipped. A handler must write nothing when it returns false.
	Fallback(order int, h func(w http.ResponseWriter, r *http.Request) bool)
	Templates(fsys fs.FS) // default templates: *.html at fsys root, {{define}}-named
	Command(name, usage string, run func(ctx context.Context, args []string) error)
	Renderer() Renderer
	Permission(p Permission) // duplicate or malformed ID is a registration error
	// Collection declares an editable type served by the core's admin API. A duplicate type,
	// an unknown section or a permission nobody registered (checked after every module
	// registered) is a registration error.
	Collection(def CollectionDef)
	// AdminMenu adds an entry to a core section of the admin menu (the Section* constants: SectionContent,
	// SectionMessages, SectionSiteGeneral ...). An unknown section is a registration error.
	AdminMenu(item MenuItem)
	// PanelGroup declares a group of the Content panel (a module's own, shown between Types and Workflow); the
	// module's content types and menu items name it in Group. Its ID is the module's name or "<module>_<name>"; a
	// malformed, reserved (types, workflow, footer) or duplicate ID, or an empty Label, is a registration error.
	PanelGroup(g PanelGroup)
	// AdminExtension serves the module's prebuilt admin bundle, whose screens (MenuItem.Screen) and field widgets
	// ("x-openholm-widget": "<module>.<name>") the admin loads: fsys is its Vite build (the dist dir, with
	// .vite/manifest.json), entry the source path of its entry in that manifest ("src/index.tsx"). The module must
	// require "admin-sdk". A second call, a nil fsys, a missing or broken manifest or an entry not in it is a
	// registration error.
	AdminExtension(fsys fs.FS, entry string)
	// LocaleGuard adds a check the core runs before a language is added to a site (CLI and admin); the
	// first error stops it. A guard refuses with site.Refused(reason) (the admin shows the reason at the
	// code, 422); any other error is a failure (logged, 500). Guards get valid codes the site does not have
	// yet. A nil guard is a registration error.
	LocaleGuard(f func(ctx context.Context, siteID int64, code string) error)
	// Settings declares a group of settings served by the core's settings API and read by templates with
	// View.Setting. The group's item goes to the menu section g.Section names. A duplicate id, a bad schema, an
	// unknown section or a permission nobody registered (checked after every module registered) is a registration error.
	Settings(g SettingsGroup)
	// Setting reads one setting of a site by "group.field" like View.Setting, for a handler that renders
	// no template (robots.txt): the saved value, else the schema default; nil when there is none.
	// "theme.<field>" (the site's theme, as templates read it) is always nil here: read
	// "theme_<id>.<field>" with the theme id instead. Call it while serving requests, not during Register.
	Setting(ctx context.Context, siteID int64, key string) any
	// PageResolver gives the core the address and title of a page in a language, for the page items of the site
	// menus. One module provides it (content); a second registration or a nil func is a registration error.
	PageResolver(f PageResolver)
	// API adds the module's admin API operations: register is called once with the admin API, after the
	// core operations. Operations must go through adminapi.Register (an operation added without it is still
	// guarded as "signed in"). A nil func is a registration error.
	API(register func(api huma.API))
	// Strings adds the module's admin strings: "en.json" at the fsys root, a flat object of string values
	// whose keys start with "<module>." ("pages.new"). The manifest delivers them and the admin merges
	// them into its dictionary; schemas (x-openholm-label, x-openholm-help) and CollectionDef.Labels name them.
	// A missing or malformed file, a key outside the module's prefix or a second call is a registration error.
	// "<module>.job.<name>" names the job "<module>.<name>" on the Background jobs screen.
	Strings(fsys fs.FS)
	// Publish announces a change on the core's event bus. Call it after the change committed (never inside a
	// transaction): handlers run before Publish returns, on the caller's goroutine. The core's cache drops reach
	// the other copies of Openholm through the change log; a CLI command also appends a flush row after every
	// write command, which reaches the running servers.
	Publish(ctx context.Context, e events.Event)
	// Subscribe calls h for the events named by pattern: an exact name ("content.saved"), a prefix ending in
	// ".*" ("content.*") or "*" for every event. Lower priority runs first, equal ones in subscription order.
	// A malformed pattern or a nil h is a registration error.
	Subscribe(pattern string, priority int, h events.Handler)
	// Preset declares a named image preset for the module's own images, in the theme.json grammar
	// ("fill 800x500 webp q80", see theme.ParsePreset). A malformed name or spec, a built-in name (social,
	// admin-thumb, icon-32/180/192/512) or a name another module declared is a registration error. A theme
	// that declares the same name wins on its sites (logged once).
	Preset(name, spec string)
	// Media is the core's read-only lookup of the sites' files (URL, size, colour, focal point, variants,
	// default alt, hidden/trashed) and the resolver of media field values for templates.
	Media() MediaLookup
	// MediaWriter is the core's writer of the sites' files: upload from bytes or from an https address, and read
	// the originals back (docs/modules.md, "Media writer").
	MediaWriter() MediaWriter
	// People is the core's read-only lookup of accounts and their access to a site: who holds a permission, and
	// the languages a person is limited to.
	People() People
	// Ready adds f, run once at the end of the start, after every module and theme registered and the themes
	// loaded, before any command or request. An error stops the start like a registration error. A nil f is a
	// registration error.
	Ready(f func() error)
	// ThemeBlocks lists the theme blocks of every compiled theme, by theme id. Read it from Ready on: during
	// Register the themes are not loaded yet and it is nil.
	ThemeBlocks() []ThemeBlockSet
	// ThemeSupports is the theme.json "supports" of every compiled theme, by theme id; nil (or a missing id) supports
	// every module block type and field (helpers in supports.go). Read it from Ready on: nil before.
	ThemeSupports() map[string]*theme.Supports
	// Job defines a background job of the module (docs/modules.md): Name "<module>.<job>"; Module is set by the
	// core. A scheduled job (Schedule set) runs at its times, a queued one when Enqueue adds a run. A malformed
	// name or schedule, a nil Run or a second definition of the name is a registration error.
	Job(d jobs.Def)
	// Enqueue adds a run of the queued job name for siteID (0 = installation-wide) with payload as JSON. Pass the
	// transaction of the change that needs the job, so both commit or neither. With a dedupe key, a run of name with
	// the same key that is still waiting absorbs this one; while one runs, this one starts after it. A run for a site where the job's module is
	// off is skipped. Jobs must tolerate running twice.
	Enqueue(ctx context.Context, db bun.IDB, name string, siteID int64, payload any, dedupe string) error
	// EnqueueWith is Enqueue with options. Pinned keeps the run on the copy of Openholm that enqueued it (one that holds
	// an upload in its data directory): on Postgres only that copy runs it, and when that copy stops first (a restart
	// or deploy included) the run fails with "upload again". On SQLite, where the copies share one data directory, and
	// in a CLI command it pins nothing.
	EnqueueWith(ctx context.Context, db bun.IDB, name string, siteID int64, payload any, dedupe string, o jobs.EnqueueOpts) error
	// MCPTool adds a tool of the MCP server (docs/modules.md). It is not listed for a token that reaches no site where
	// the module is on. A name not "<module>_<tool>" (lower-case letters, digits, _) or taken, an Input that is not a
	// JSON Schema object, and (checked at the end of the start) an Op that is unknown, another module's or closed to
	// tokens are registration errors.
	MCPTool(t MCPTool)
	// Mailer and Telegram send from the installation's own settings (OPENHOLM_SMTP_* and OPENHOLM_TELEGRAM_BOT_TOKEN in the
	// config, docs/modules.md). They are never nil; Configured() tells whether the installation set them up, and
	// Send answers notify.ErrNotConfigured when not.
	Mailer() notify.Mailer
	Telegram() notify.Telegram
	// DataDir is the installation's data directory (OPENHOLM_DATA_DIR): a module keeps a file of its own at its root,
	// named after the module. cache/, media/ and backups/ are the core's. A secret key belongs in Secret, not here.
	DataDir() string
	// Secret returns the installation's secret key name (32 bytes; "<module>.<what>", like "forms.key"). It is created
	// once in the database, so every copy of Openholm on that database gets the same bytes; a file of that name at the
	// root of DataDir (what an older release kept) is imported the first time and stays on disk. The keys live in the
	// database, which is migrated after Register and Ready: call it from a request, a job or a command, not from
	// those two. A name that is not the module's own is an error.
	Secret(name string) ([]byte, error)
	// AdminURL is the absolute address of pathAndQuery ("/inbox?m=7", starting with "/") on the admin host, for a link
	// in a message to the owner; "" when the installation serves no admin.
	AdminURL(pathAndQuery string) string
	// PublicStrings adds the module's strings for public pages: "<locale>.json" files at the fsys root ("en.json",
	// "uk.json"), flat objects whose keys start with "<module>." ("forms.send"); a value is a string or a plural object
	// keyed by CLDR category, as in a theme's i18n. Text and View.T read
	// them after the theme's own strings, so a theme overrides one by defining the same key. No file, a malformed
	// one, a bad language code, a key outside the module's prefix or a second call is a registration error.
	PublicStrings(fsys fs.FS)
	// Rerender answers r with the page at path (a public path of r's site, with its language prefix and maybe a
	// query: "/uk/contacts?x=1") as a GET through the public routes would, but with status and Cache-Control:
	// no-store, and with state reachable by RerenderState from the page's context (a form's values and errors after a
	// failed POST). The render cache is neither read nor filled. It returns false and writes nothing when no page
	// answers path with 200 (unknown, a redirect, another host) and when called from a page being re-rendered.
	Rerender(w http.ResponseWriter, r *http.Request, path string, status int, state any) bool
	// Badge sets the count on the module's admin menu item itemID (AdminMenu): f is asked for every manifest the
	// item is in, with the site and the signed-in person, and the item shows count when it is above 0, with the
	// label "<module>.badge.<itemID>" (Strings) and route (the item's own when ""). A nil f, a second call for
	// itemID or (checked once every module registered) an item the module did not add is a registration error.
	Badge(itemID string, f func(ctx context.Context, siteID, userID int64) (count int, route string))
}

// ThemeBlockSet is the blocks one theme declares (blocks/<type>.schema.json + blocks/<type>.html).
type ThemeBlockSet struct {
	Theme  string
	Name   string          // the theme's name, for people ("Block from theme Product"); the id when it has none
	Blocks []ThemeBlockDef // by type
}

// ThemeBlockDef is one theme block: its type, label, data schema and the theme's Go prepare step.
type ThemeBlockDef struct {
	Type, Label string
	Icon, Group string // see BlockSchema
	Schema      json.RawMessage
	// Prepare turns the block data into what the block template sees; nil = identity.
	Prepare func(ctx context.Context, data map[string]any) (map[string]any, error)
}

// PageResolver returns the public path of the live entry of document doc of type typ in locale, with the language
// prefix (site.PublicURL), and its title; ok is false when the document has no live entry in that language.
type PageResolver func(ctx context.Context, siteID int64, typ, doc, locale string) (url, title string, ok bool)

// Permission is a capability a role can grant; permissions are code, roles are data.
type Permission struct {
	ID       string   // ^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$
	Label    string   // English label for the roles matrix
	Group    string   // matrix group, e.g. "Pages", "People"
	Defaults []string // default role keys to grant on first sight ("editor", "author"); "admin" always gets it
}

// Renderer renders templates of the request site's theme.
type Renderer interface {
	// Render executes the named template of the request site's theme with View{Site, data}.
	// It buffers the whole output, so a failing template writes no partial HTML: the answer is
	// then a 500 with a short plain-text message ("internal error", or a missing-theme notice).
	Render(w http.ResponseWriter, r *http.Request, status int, name string, data any)
	// RenderFirst is Render with a lookup chain: the first name the theme defines is executed.
	// When none is defined the answer is the same 500 as Render gives for a missing template.
	RenderFirst(w http.ResponseWriter, r *http.Request, status int, names []string, data any)
	// NotFound answers a request nothing served: the registered Fallbacks in order, the first to return
	// true wins; else the theme's "404" template, or a plain 404 when the theme has none.
	NotFound(w http.ResponseWriter, r *http.Request)
}

// EverywhereSubscriber is an optional capability of Registrar: SubscribeEverywhere runs h in every copy of Openholm
// sharing the database (replayed from the change log), for keeping in-process caches in step across instances.
type EverywhereSubscriber interface {
	SubscribeEverywhere(pattern string, priority int, h events.Handler)
}
