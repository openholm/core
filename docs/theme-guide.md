# Theme authoring guide

How to write, check and ship an Openholm theme. The lookup contract (template names, data, every func) is
[theme-reference.md](theme-reference.md); this guide is the path through it. The reference theme is `starter` in
`openholm.com/themes`: read its `README.md` and copy it.

A library theme needs an `ai.md` ([ai-md.md](ai-md.md)).

## 1. A theme is a Go package

```text
product/
├── product.go       # package product: embeds the files, returns the theme
├── theme.json       # id, name, version, requires, optional, menus, presets, preload, settings
├── templates/       # layouts, pages, partials, 404, 500, empty
├── blocks/          # theme blocks: <type>.schema.json + <type>.html; block overrides
├── modules/<mod>/   # templates that call funcs of module <mod> (see 3)
├── starters/        # page starters: <id>.json
├── patterns/        # block patterns: <id>.json
├── assets/          # css, js, images, fonts
└── i18n/            # en.json, uk.json
```

```go
package product

//go:embed *
var files embed.FS

func New() module.Theme { return themekit.New(files, register) } // register may be nil
```

- `//go:embed *` embeds the directory's files, `.go` sources included, so a copy keeps its Go logic. `theme check` warns
  when no `.go` source is embedded. It leaves out names starting with `_` or `.` below the top level
  (`templates/_card.html`, `assets/.well-known/`): production reads only the embedded files, while `openholm dev` and
  `theme check` read the source dir. `theme check` reports such a file as an error and `openholm dev` logs a warning; rename
  it.
- Pass the theme to `app.Run` next to the modules: `app.Run(blocks.New(), …, mytheme.New())`.
- Where themes live: `default` is in the core (`openholm.com/core/themes/default`), the shared themes are in
  `openholm.com/themes` (one Go module, one version, one package per theme), a site's own theme or a copy lives in the
  site's repository (`themes/<id>`).
- Copy to customise: `openholm theme copy <id> <dir> [--id NEW]` writes the embedded tree (no `_test.go`), renames the Go
  package, sets the id with `--id` and prints the `main.go` lines. The theme must be in the build, `<dir>` must be new
  or empty and inside a Go module (the copy is compiled into it). Without `--id` the copy keeps the id: for `default`
  it simply takes the original's place (the core registers its `default` only when no theme in the build has that id);
  for any other id, with the original still compiled in, two themes share the id and the start fails, so either remove
  the original from `main.go` or use `--id`. `starter` (in `openholm.com/themes`) is the reference theme and a good one
  to copy.
- With `--id` the copy is named "<name> (copy)" and its own block types, those starting with `<old id>-`, take the new
  id (`starter-pricing` → `mytheme-pricing`): the `blocks/` file names, their `{{define "block/<type>"}}` and the
  block types of the starters and patterns. Go code is not rewritten: when a `.go` file names such a type (`r.PrepareBlock("starter-pricing",
  …)`), the command prints a reminder to change it there too. A block type without that prefix keeps its name and
  collides with the original while both are in the build: rename it by hand (all the places above), or remove the
  original from `main.go`.
- A theme that is not in the build any more, while a site still uses it, stops the start naming the sites. Fix
  without starting the server: `openholm site theme --site S --theme ID`.

## 2. `theme.json`

| Field | Meaning |
|---|---|
| `id`, `name`, `version`, `description` | `version` is `MAJOR.MINOR.PATCH`. |
| `requires` | `{"core": "^0.1", "modules": {"blocks": "^0.1", "seo": ">=0.1.0"}}`. Required modules must be in the build. |
| `optional` | Modules the theme can do without; the constraint is checked only when the module is in the build. |
| `menus` | Menu slots: `[{"slot": "header", "label": "Header"}]`. |
| `presets` | Image presets: `{"cover": "fill 1200x630 webp q80"}`. A theme preset wins over a module's of the same name. |
| `preload` | Asset paths for `assetPreloads` (fonts, critical css). |
| `settings` | A JSON Schema of theme-specific values (see 5). |
| `supports` | The module block types and fields the theme renders (see 4.1). Absent: everything. |

Constraint grammar: `>=X.Y.Z`, `<X.Y.Z`, `^X.Y[.Z]`, terms separated by spaces are AND. `^X.Y.Z` is
`>=X.Y.Z <(X+1).0.0`; for `X = 0`, `^0.Y` is `<0.(Y+1).0`. There is no `>`, `<=` or `||`.

Names: a theme id (and a `--id` for `theme copy`), a starter id, a pattern id and a menu slot use lower-case letters, digits, `-` and
`_`, start with a letter and have at most 64 characters (`^[a-z][a-z0-9_-]{0,63}$`). A block type follows the same
rule without the length cap.

At start every compiled theme is checked against the core version and the built modules, one line per problem:
`theme "a": needs module "blocks" ^2.0, build has 3.1.0`. So every theme in the build can be switched on at any site
without a version problem. `default` requires core `^0.1`; its module requirements are all optional (the core cannot
import `openholm.com/modules`).

## 3. `ThemeRegistrar`: what a theme can and cannot do

`register func(module.ThemeRegistrar) error` is the only door to Go code. The interface is smaller than a module's
`Registrar` on purpose.

| Method | Use |
|---|---|
| `TemplateFuncs(funcs)` | Funcs only this theme's templates see: formatting, reading time, grouping cards into rows. A name any module or the core has is a registration error. |
| `ThemeFuncs(f)` | The same for funcs that need the theme's `Handle` (they find the theme's overrides). The core also calls `f` once with a probe handle to learn the func names, so `f` must only capture the Handle and do nothing else. |
| `PrepareBlock(type, f)` | Go step of a theme block: block data in, template data out. One per type; the type must be a block the theme declares. |
| `DeriveSettings(f)` | Computes values from the theme settings (accent colour → palette). Templates read them as `.Setting "theme.<key>"`. |

A theme cannot: own tables or migrations, get a DB handle, register permissions, admin API operations, MCP tools,
jobs, event subscriptions or public routes, write data, make network calls, read the environment or files outside its
own embedded tree. Anything from this list is a module the theme requires.

### Module-dependent templates

`html/template` rejects an unknown func while parsing, so a template that calls a func of an optional module cannot
sit in `templates/`. Put it in `modules/<module>/` (parsed only when the module is in the build) and reach it from the
rest of the theme with `.ModuleOn`:

```html
{{ if .ModuleOn "seo" }}{{ include "seo/head" . }}{{ end }}
```

`.ModuleOn` is true when the module is in the build and on for the request site. A func of an optional module called
outside `modules/<module>/` is a `theme check` error. A required module's funcs work anywhere.

A theme has no start hook: `ThemeRegistrar` has no `Ready`, and a theme never gets the module `Registrar`. Anything
that needs one (a start-time check, a hook on the build) belongs in a module the theme requires.

## 4. Theme blocks

- `blocks/<type>.schema.json` is `{"label": "Pricing", "schema": { … }}`: a JSON Schema in the same subset as module
  blocks; `x-openholm-*` marks and the media marks work as there. `blocks/<type>.html` is `{{define "block/<type>"}}`.
- Block type names are unique across all modules and all compiled themes; a collision is a start error. Prefix your
  own (`starter-pricing`). A `blocks/<type>.html` with no schema is only allowed when it overrides a module block.
- `"x-openholm-visible-when": {"field": "kind", "equals": "video"}` shows a field only while a sibling has that value
  ([modules.md](modules.md#fields-that-depend-on-another-field)). A hidden value is kept and reaches the template, so
  check the controlling field: `{{ if eq .kind "video" }}`.
- `"x-openholm-text": true` counts on top-level properties of the block's schema and on the properties of the objects
  inside a top-level array (`items[].title`; what the text helpers read, item by item); a mark deeper than that is
  ignored.
- A site can use module blocks and the blocks of its active theme. After a theme switch the data stays: on the public
  site an unavailable block renders nothing (logged once per theme and block type).
- Admin: in the editor an unavailable block is a locked card "Block from theme {theme} — not available with the
  current theme" whose only action is Delete; the publish checklist lists it as a suggestion and publishing stays
  possible; the theme switch confirm names the pages and the blocks the new theme lacks.
- Optional Go prepare step: `r.PrepareBlock("starter-pricing", f)` where `f(ctx, data) (data, error)`.
- Content shared by several themes belongs in a module block, not in a theme block: another theme shows nothing for a
  theme's own block, so a page built from them empties on a theme switch. A theme block is for content only this theme
  will ever show. Whole page sections (an opening, services, projects, reviews, a call to action) are the blocks of the
  module `sections`; a theme draws them with its own `block/<type>` templates and hides the fields it does not use with
  `supports`.

### Fields in the preview

In the editor's preview a click selects the block. Mark the elements that show one stored field, and the click goes on
to that field:

```html
{{ range .Data.items }}<li><h3{{ field . "title" }}>{{ .title }}</h3>{{ with .link }}<a{{ field . "label" }} href="{{ .href }}">{{ .label }}</a>{{ end }}</li>{{ end }}
```

- No space before `{{ field`: it prints its own, and nothing on the public site.
- Mark an element whose whole content is one field. A picture is marked on the element around it. Do not add an element
  only for the mark.
- Inside `with` and `range` the dot is the object, so shared parts need nothing else. `{{ with .title }}` makes the dot
  the text: name the object from outside, `{{ range $it := .Data.items }}{{ with .text }}<p{{ field $it "text" }}>`.
- A `dict` is a new object and knows no place. Pass the original along: `(dict "Title" .title "Of" .)`, then
  `{{ field .Of "title" }}`.
- Text blocks (`paragraph`, `heading`, `list`) need no marks: a click already puts the caret there.
- In a preview each object of the data holds one more key for this. Read fields by name; do not `range` over an object
  or print it whole.
- `themetest.CheckMarks` compares a block's preview with its public markup: test each block with it.

### Content and layout

A template does not change content text and does not infer structure from block order. The person who edits sees a list
of blocks; what a block shows must follow from its own fields, so moving one block never changes another.

- Text is printed as entered: no characters removed or added, no capitals, no text replaced by a theme string. Allowed is
  what the reader cannot see in the text itself: holding a number range on one line, or a font or size picked by the
  length or the alphabet of a title. Labels of the interface (a status word, "Shown in") are theme strings.
- A field the theme hides through `supports` is never printed, also not in place of an empty one.
- One section of a page is one block. A template never looks at the neighbours of a block to decide what it is.

The place of a block on the page may do three things only:

- alternate the backgrounds of the bands;
- alternate the side of consecutive bands of one kind (the picture left, then right);
- join running text to the page's opening right before it.

### A text for one theme

An editor can give a block's text another value for one theme (the block stores `themes` beside `data`). A template
sees one plain value: the text of the theme being rendered, else the common one. Nothing in a template changes, and
`Prepare` gets the same merged data. A text may therefore be present for your theme while the common field is empty, so
test the field itself (`{{ with .eyebrow }}`).

- A module block takes such a text in its top-level string fields marked `"x-openholm-text": true` or
  `"x-openholm-theme-text": true` ([modules.md](modules.md#texts-for-one-theme)). Rich text, lists, links, numbers and
  pictures are the same in every theme, and a theme's own blocks take none.
- Cards of other pages, `llms.txt` and search use the common text; what a page works out from its rendered blocks (a
  generated description, a reading time) follows the text it shows.

### 4.1 `supports`: the module blocks and fields the theme renders

Every module block type renders on every theme: without an override it falls back to the module's default markup,
which the theme may not style. `supports` says what the theme actually renders, so the editor offers nothing else:

```json
"supports": {
  "blocks": {
    "paragraph": "*",
    "timeline": ["items"],
    "feature": ["anchor", "title", "text", "points", "note"]
  },
  "types": {
    "portfolio.project": ["summary", "categories", "cover"]
  }
}
```

- `supports` absent: every module block type and every field (third-party themes keep working).
- `blocks` absent: every module block type. Present: only the listed module types; each takes `"*"` (every field) or
  the list of the top-level data properties the theme uses. The theme's own blocks are always supported and are not
  listed (listing one is an error).
- `types`: per content type, the top-level fields the theme uses; a type not listed uses every field.
- Always used, whatever the list says: required properties, the content type's title field, and the properties a
  module marks `"x-openholm-always": true` because the core or the module reads them itself (the `seo` object, the meta
  description, the cover, the list columns, what a module's structured data, sorting or feeds read: a project's kind,
  stack, platforms and links, a post's date, an author's role, photo, links and user). A module's `DescriptionField` and `ListFields` must be required or marked:
  the start refuses the collection otherwise.
- List what the theme's templates **and its Go code** use: a field never printed may still drive output (the
  portfolio's `categories` pick the projects of a `feature` block).
- A block type of a module the theme does not require must come from an `optional` module (`"optional": {"forms":
  "^0.1"}`); a name nothing in the build defines is an error, a warning only when an optional module is missing.

What the site and the admin do with an unsupported block type: it is not rendered (logged once per theme and type),
not offered in the insert and `/` menus, and an existing one is a locked card "Not shown by the current theme" whose
only action is Delete; publishing stays possible (a warning). An unused field is hidden in the admin form, in the
field rows and in the card summary, and left out of MCP `get_schema` / `list_blocks`; its stored value is kept on every
save, and a schema error inside it is a warning, not a publish blocker. A theme switch brings both back as they were;
the switch confirm names the pages with blocks the new theme does not render, and those blocks.

Because a value the theme does not show is not checked before publishing, a live page may hold a hidden field or an
unsupported block with data its schema refuses. The switch confirm (and MCP `theme_impact`, `pagesWithHiddenErrors`)
names the documents whose draft holds such a value the new theme shows: fix them before switching. Widening a theme's
`supports` has no such check: look at the publish checklists of the pages that use the newly listed blocks and fields.

### Media on another host

With the installation's media on a public media host, `.URL` of a file, `.Src` and the addresses `img` prints may be
absolute and cross-origin, some of one srcset and not others. What that changes for a theme:

- `img` works unchanged, and so do `<video src>`, `poster` and links: print the address as it is. Images need no
  `crossorigin` attribute. Do not print a `preconnect` either: the core adds it to the pages that show such media.
- Never build a `/_media/…` address in a template or a script, and never test one by its beginning.
- `fetch`, a canvas that is read back, a CSS `mask-image` and WebGL see a cross-origin file: they need CORS headers
  the media host may not send. Use an asset of the theme there (`/_assets/` stays on the site).
- The `download` attribute works for files of the site's own host only: elsewhere the browser opens the file.
- A draft preview loads everything from the site, so check the published page.

## 5. Settings and starters

**Theme settings.** `theme.json` `settings` is a JSON Schema for theme-specific values only (accents, layout options,
theme texts). Site identity (`general.logo`, `general.icon`, `contact.profiles`, name) stays in core settings; read it
as today. Values are stored per site and per theme, so switching away and back keeps them. Templates read
`.Setting "theme.<field>"`: the saved value, else the schema default. `DeriveSettings` values are merged over them.
Saving drops the site's rendered pages.

**Site content.** Theme strings are interface labels only; anything a site owner would
change is a setting, a menu or content. A label such as "Menu", "Read more" or "Page not found" is a theme string
(`i18n/<locale>.json`, read with `.T`). The owner's name, a link to one of the site's pages, the logo text or a
contact address is not. A site owner can override any `.T` text per language in the admin (Theme texts), but that is
for wording, not for content: do not make an owner type a page link or a name into a label, and do not rely on the
exact text of a label (its length, a word in it) in the layout.

- Links the theme places (a header button, the links of the 404 page) are menu slots, declared in `theme.json`
  `menus` and filled by the owner in Menus. Menus give per-language labels, links to pages of the site (they survive
  a slug change and resolve per language) and external links. The convention: slot `action` ("Header button"), its
  first item is the header button, an empty slot prints no button; slot `notfound` ("Links on the 404 page"), shown
  after the theme's own Home link. The 500 page links Home only: it must not depend on menus, which may be what
  failed.

  ```
  Before: <a class="btn" href="{{ localePath . "contacts" }}">{{ .T "chrome.cta" }}</a>
  After:  {{ with .Menu "action" }}{{ with index . 0 }}<a class="btn" href="{{ .URL }}"{{ if .External }} rel="external"{{ end }}>{{ .Label }}</a>{{ end }}{{ end }}
  ```

- The logo is the `general.logo` image when set (`{{ with .Media "general.logo" }}…{{ end }}`) plus the site name
  (`.SiteName`), not a theme string.
- The owner's name (a footer line, a hero) is the `seo.publisherName` setting in the request language, else in the
  default language, else the site name.
- Data about the theme's own assets (a map from technology names to the logos it bundles) is theme code, not site
  content: what is shown still comes from content.

`theme check` warns about a literal site path in a template (8).

**Starters.** `starters/<id>.json`: `{"label": …, "type": "pages.page", "blocks": [{"type": "hero", "data": {…}}]}`.
Every block needs `data` (it may be `{}` only if the schema allows it) and must validate against the block schemas of
the theme's environment; `theme check` verifies it.

Admin: on an empty page the hint "Type / to add a block — or start from a template" lists the active theme's starters
for that content type (without starters it is "Type / to add a block"); choosing one inserts its blocks as one undo
step.

**Patterns.** `patterns/<id>.json`: `{"label": …, "description": …, "blocks": [{"type": "heading", "data": {…}}]}`, with
`description` optional. A pattern is a ready set of blocks an editor inserts, as a copy, at the cursor of any entry
with blocks: the "/" menu's Patterns tab lists the active theme's patterns whose every block type the content type
offers. The sub line is `description`, or the block labels when it is empty ("Heading + Card (3)"). Once inserted the
blocks are ordinary blocks of the entry; editing the pattern file later changes no page. `label` and `description`
are admin string keys or plain text. The blocks follow the starters' rules, and `theme check` verifies them the same
way. Agents read them with MCP `list_patterns`.

## 6. Security rules

- Templates are trusted code. They are the theme author's, not content.
- Theme Go code may not make raw markup: no `template.HTML`, `HTMLAttr`, `JS`, `JSStr`, `CSS`, `URL`, `Srcset` in a
  func's result, directly or through pointers, struct fields, slices, maps or channels. Raw HTML comes only from the
  modules' block and inline renderers. `theme check` sees this only through a func's declared result type: an `any`
  result or the data a `PrepareBlock` returns is invisible to it, so never put `template.HTML` (or the other raw
  types) into data either.
- Imports of theme Go code are an allow-list: the standard library except `net`, `net/*` (`net/http` is denied; `net/url` is fine), `os`, `os/*`,
  `io/ioutil`, `path/filepath`, `database/*`, `syscall`, `unsafe`, `plugin`, `runtime/cgo`, `debug/*`, `crypto/tls`,
  `log/syslog`, `expvar`, `runtime/pprof`, `runtime/debug`, `go/build`, `C`; plus
  `openholm.com/core/{module,theme,themekit}` and `openholm.com/modules/...`.
- No network, environment or file access. The types cannot stop it; `theme check` does.

## 7. `openholm dev` (`make dev`)

Runs in Docker like every dev target. Theme files are read from the source tree, not the embedded copy.

| You change | What happens |
|---|---|
| template, `i18n/*.json`, `theme.json` text, starter, pattern | Theme reloaded from disk, no restart; the site's rendered pages dropped; the browser reloads itself |
| block schema, settings schema, presets, requirements | Server restarts without a rebuild (these are read at start); the browser reloads |
| CSS | Asset rebuilt; the stylesheet is swapped in the page, no reload |
| JS, images, fonts | Asset rebuilt; the browser reloads |
| Go code (theme, module, core) | Rebuild and restart, about 1 s typical; the browser reloads after |

- **Error overlay.** A template parse or exec error shows in the browser with file, line, a code excerpt and a message
  (`blocks/hero.html:14: function "imgg" not defined — did you mean "img"?`). Go build errors use the same overlay.
  The old theme keeps serving until the error is fixed.
- **`/_dev/templates`**: per template the calls, total and max time, and a hint when one template prints identical
  output many times on a page (wrap it in `cached`).
- None of this exists outside dev: no injected script, no `/_dev/*` routes in production.

## 8. `openholm theme check [<id>|--all]`

Prints `file:line: message` per finding and one summary line per theme; any error gives a non-zero exit, warnings do
not. It runs by hand, in the installation's `make test`, and in `make deploy` right after the VPS, clean-tree and lock
checks and before the image is built: a failure stops the deploy before anything is built or shipped.

A theme that does not load at all (a template parse error such as an unknown func, a bad manifest) stops the start and
`theme check` with its own `file:line` before any finding below is made.

- `theme.json`: unknown fields (warning), name, version format, requires and optional against the build, a module both
  required and optional (warning).
- Templates: module funcs only from required modules or from `modules/<module>/` (error); deprecated funcs (warning);
  an `include` of a `modules/<m>/` template outside `{{ if .ModuleOn "m" }}` (warning); every literal `.T "key"`
  exists in every language file of the theme (error). An unknown func is not a finding: it is a parse error at load.
  A literal path of the site (`href="/contacts"`, `localePath . "projects"`, `.URL .Locale "/about"`; the home `""`
  or `"/"`, anchors and external links are fine) is a warning: `a site path "/contacts" in the theme: use a menu slot
  or a setting` (5).
- Blocks: each schema compiles and has a template; no template without a schema (unless it overrides a module block);
  no name collisions with modules or other themes; a warning when the theme has blocks but the `blocks` module is not
  in the build.
- Starters: every block validates against the block schemas and has `data`; a content type that is not in the build is
  a warning (the starter is never offered), a content type without blocks is an error.
- Patterns: every block validates against the block schemas some content type offers on a site with the theme and has
  `data`.
- `supports` (4.1): every block type, content type and field it names exists (a warning instead of an error when an
  optional module is missing from the build); no block of the theme itself is listed; starters and patterns use
  only supported block types and leave unused fields empty. An error here also stops `serve`.
- Fields: the `block/<type>` templates (the theme's and the module defaults it does not override) and the
  `page/<content type>[/<slug>]` templates are walked with what their dot means, through variables, `with`, `range`,
  `index`, `template`/`include` calls and `dict`:
  - a read of a block data field (or a nested one) or of an entry field (`.Data.Fields.x`) the schema does not have
    is an error at the read: `blocks/hero.html:2: block hero: field "titel" is not in the schema (did you mean
    "title"?)`;
  - a top-level field the editor offers that nothing reads is a warning at `supports` (module blocks; content types
    only when listed in `supports.types`) or at `blocks/<type>.schema.json` (the theme's own blocks):
    `block timeline: field "caption" is offered in the editor but nothing renders it`. Required fields, fields marked
    `"x-openholm-always": true` and fields hidden by `supports` are left out. Fix it by rendering the field or by leaving
    it out of `supports`.
  - Not followed, so never an error: data given whole to a func, a block type with a prepare step (a module's, a
    theme's `PrepareBlock`, the listing) — all its fields count as read —, what is below a media field (a
    `MediaRef` at render) or `spans`, a non-literal `index` key or template name, the generic `page` template.
  - A string used as a map key in the theme's Go code (`d.Data["eyebrow"]`) counts as read for every type.
  - `openholm dev` logs the field findings on start (ERROR / WARN) and keeps serving. A theme's Go test runs the whole
    check with `themetest.Check(t, a, "<id>")` on an App built with its modules (package `openholm.com/core/themetest`):
    errors fail the test, warnings are logged.
- Files: a file of the source dir that `//go:embed *` left out (a name starting with `_` or `.` below the top level) is
  an error: it works in `openholm dev` and fails in production.
- Go package: imports against the allow-list (6); no `.go` source embedded is a warning; funcs that return raw markup.

## 9. Versions and deprecation

- Bump `theme.json` `version` in the commit that changes the theme's public surface: patch = fix, minor = additive,
  major = breaking. Modules and themes keep their own numbers.
- The core version is the release tag of `openholm.com/core`: tag `v0.1.0` is core `0.1.0`, the number a theme's
  `requires.core` is checked against.
- Below 1.0 the minor is the breaking digit: `^0.2` allows `0.2.x` only. So on `0.x` an additive change is a patch bump
  (`0.2.0` → `0.2.1`) and a minor bump (`0.3.0`) is breaking: it fails every `^0.2` requirement. The same holds for
  module versions a theme requires.
- A renamed or removed func, template name or block type lives at least one minor version. The deprecation mechanisms
  (`Registrar.DeprecatedFunc`, `theme.Alias`) are module and core level; a theme has none of its own yet. To retire a
  name of your theme, keep the old one working (a second `define`, a kept block type) for a version and say so in the
  theme's changelog. `theme check` shows deprecated uses of core and module names as warnings; fix them before the next
  major.
- A change to the contract in [theme-reference.md](theme-reference.md) goes in the same commit as the code.

## 10. Theme test

A site's owner can show a share of the visitors another theme (Settings → Theme, "Theme test"): one to three themes
beside the current one, each with a share. A visitor keeps the theme they got. A theme needs no code to take part.

**What is swapped.** Everything the site's theme selects: templates, theme strings, theme settings, menu slots, which
blocks and fields are shown (`supports`) and image presets. The test does not swap content: page titles, descriptions,
addresses, menus' items and media are the same in every theme. Text overrides of the Texts screen belong to the site and
apply to every theme of the test.

**Link files through the asset helpers.** A theme for a test links its files through the asset helpers: `asset`,
`assetTag`, `assetPreloads`, and `url()` in CSS. They give fingerprinted addresses, and those load from the right theme
even when the request carries no test cookie (cookies blocked, a preview, an image proxy). A plain name such as
`/_assets/css/site.css` that two tested themes both have comes from the current theme then.

**Plain names across themes.** Use one preset name for one purpose. Two themes may give a preset name different sizes:
both are built and kept. Give blocks, settings and menu slots names that mean the same thing in every theme.

**Before the start.** The admin lists what each theme would not show, and the preview renders any draft in any theme of
the test (`/_preview/<token>?theme=<id>`; a theme outside the test is ignored). While a test is set up, the editor
offers what any of its themes shows.

What the visitor's cookie holds, what bots get and how the result is counted:
[self-hosting.md](self-hosting.md#theme-test).
