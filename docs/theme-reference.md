# Theme reference

Every template name the core and the modules look up, the data each one receives and every template func, with the
module that provides it. This file is the contract for theme authors; [theme-guide.md](theme-guide.md) is the guide
that walks through it (layout, `ThemeRegistrar`, blocks, settings, starters, patterns, security rules, `openholm dev`, `theme check`).

**Keep it in step with the code.** Any change that adds, renames or removes a name below updates this file in the same
commit. A test in the site repo (`cmd/server/reference_test.go`) fails when a registered func or a `module.View` method
is missing here: each func and each view method is a table row that starts with its name in backticks, as `name`
(funcs) and `.Name` (methods).

## Theme layout

```text
<theme package>/            # a Go package embedding its files (the core's own: openholm.com/core/themes/default)
├── theme.json              # id, name, version, description, requires, optional, menus, preload, presets, settings, supports
├── templates/*.html        # {{define "name"}} files: pages, 404, 500, empty, layout partials
├── blocks/*.html           # {{define "block/<type>"}} files: block overrides and theme blocks
├── blocks/*.schema.json    # theme blocks: {"label", "schema"}, one per blocks/<type>.html of a new type
├── starters/*.json         # page starters: {"label", "type", "blocks"}
├── patterns/*.json         # block patterns: {"label", "description", "blocks"}
├── i18n/*.json             # strings for .T "key", one file per language
├── modules/<module>/*.html # templates that call <module>'s funcs; parsed only when <module> is in the build
└── assets/                 # built at start into fingerprinted files, served at /_assets/…; link with assetTag or asset
```

Templates are `html/template` files made of `{{define "name"}}` blocks. The core parses, in order, the default templates
of every module, then `templates/*.html`, then `blocks/*.html`, then `modules/<module>/*.html` for each module in the
build; a later definition of a name replaces an earlier one, so a theme overrides a module default by defining the
same name.

- A module the theme can do without goes under `optional` in `theme.json`, and the parts that need it are reached
  through `.ModuleOn`: `{{ if .ModuleOn "seo" }}{{ include "seo/head" . }}{{ end }}`. `html/template` rejects an
  unknown func while parsing, so a file that calls a module's funcs must live in `modules/<module>/`.

- Theme blocks: `blocks/<type>.schema.json` (`{"label": "Pricing", "schema": {…}}`, the same JSON Schema subset and
  `x-openholm-*` marks as a module block) plus `blocks/<type>.html` (`{{define "block/<type>"}}`) add a block type for the
  sites that use the theme. Type names are unique across all modules and all compiled themes (a collision is a start
  error). A Go prepare step is registered with `ThemeRegistrar.PrepareBlock`. After a theme switch a block the new
  theme lacks renders nothing on the public site (logged once per theme and block type) and is a locked card in the
  editor. A field with `x-openholm-visible-when` shows only while its condition on a sibling holds; its value is kept and
  reaches the template also while hidden ([modules.md](modules.md#fields-that-depend-on-another-field)).
- Theme settings: `settings` in `theme.json` is a JSON Schema of theme-specific values. Templates read the active
  theme's values with `.Setting "theme.<field>"` (saved value, else the schema default); values computed by the
  theme's `DeriveSettings` are merged over them. They are stored per site and per theme.
- Starters: `starters/<id>.json` is `{"label": …, "type": "pages.page", "blocks": [{"type": …, "data": {…}}]}`. The
  editor offers the active theme's starters for the content type on an empty page; `theme check` validates every block
  against the block schemas.
- Patterns: `patterns/<id>.json` is `{"label": …, "description": …, "blocks": [{"type": …, "data": {…}}]}`
  (`description` optional). The editor's "/" menu offers them, as copies inserted at the cursor, in every content type
  that offers all of their block types; `theme check` validates them like starters; MCP `list_patterns` lists them.

- An override with an empty body, only whitespace or only `{{/* */}}` comments does not replace the default. To blank a
  default, use an HTML comment body: `{{define "block/hero"}}<!-- off -->{{end}}`.
- Request-dependent helpers (the site, locale or page of the request) are methods of the view every template receives,
  not funcs: `html/template` funcs cannot see the request.

## Template names

### Looked up by the core

| Name | Used for | Data |
|---|---|---|
| `404` | Any unmatched route and any page that does not exist (status 404). Optional: without it the core answers with a plain 404. | `module.View`, `.Data` is nil |
| `empty` | `/` when no module answers it (no pages module, or none switched on): the site has no content yet (status 200, never kept in the render cache). Optional: without it `/` is a 404. | `module.View`, `.Data` is nil |
| `500` | A page that failed (status 500, `Cache-Control: no-store`, never kept in the render cache, never with analytics): a template that fails, a module that answers 500 before sending anything (`http.Error`), a panic. Optional: without it, or when it fails itself, the core answers with the plain text `internal error`. In `openholm dev` a template that fails shows the dev error page instead. | `errorView` (below), not `module.View` |
| `preview-expired` | A draft preview link that expired, was revoked or names nothing any more (status 410). Optional: without it the core answers with its own "This preview link has expired" page. | `module.View`, `.Data` is nil |
| `preview-bar` | The bar a guest sees at the top of a share link to a draft (never in the admin panel preview). Optional: without it the core inserts its own bar right after `<body>`, with classes `openholm-preview-bar`, `openholm-preview-bar__text` and `openholm-preview-bar__contact` and a default style a theme rule always beats. If the template fails, the core bar is used. | `.ExpiresAt` (`2006-01-02 15:04` in the site time zone), `.ExpiresAtTime` (UTC), `.Name`, `.Email` (both empty when the author hides the contact), `.Locale`, `.T`. The core strings `preview.bar.draft` (`{expiresAt}`) and `preview.bar.contact` (`{contact}`) fill their placeholders only in the core bar: a theme can override their text, but its own `preview-bar` template should use its own keys with `.ExpiresAt`, `.Name` and `.Email` |

The `500` page must not depend on what may have failed, the database first: it gets an `errorView` with only
`.Locale` (the request language, as in `module.View`), `.SiteName` and `.T "key"` (same lookup and fallbacks as
`module.View`), plus the funcs `asset`, `assetTag` and `assetPreloads`. The view has nothing else: `.Setting`, `.Menu`,
`.Media`, `.Favicons`, `.ModuleOn`, `.Site`, `.Data`, `include "seo/head"` or a layout that calls them is an
execution error, and the visitor gets the plain text. Keep it a self-contained page without the site layout.

### The frame

A module that renders its own pages (the blog's first) can show them inside the theme's page frame, so they look like
the rest of the site. A theme takes part by defining two templates under fixed names:

| Name | Prints | Data |
|---|---|---|
| `frame/start` | The document from the doctype to the opening of the page's main area: `<!doctype html>`, `<html lang>`, `<head>` with the meta tags, the site icon, `{{ include "seo/head" . }}` while the seo module is on (it prints the page's feed links too; a plain `<title>` while it is off, as `layout/top` does), the theme's CSS and JS (`assetTag`) and `assetPreloads`, then `</head>`, `<body>`, the site header (name or logo, header menu) and the language switcher when the page has two languages, and last the opening `<main>`. | `module.View` |
| `frame/end` | The rest: the closing `</main>`, the footer (footer menu, site name), `</body>` and `</html>`. | `module.View` |

- `start` and `end` come as a pair: a module puts its page between them. A page that calls one must call the other.
- The module's page is the `.Data` of the view. `frame/start` of a theme may read from `.Data` what the module promises
  to give every page it frames. The core's `default` theme reads `.Data.Translations` (a list of `.Locale`, `.URL`,
  `.Current`, as in `PageView`, for the language switcher); a module that frames its pages with a theme that reads it
  gives its views that field.
- Ask the theme with `defined`, then reach them with `include`:
  `{{ if and (defined "frame/start") (defined "frame/end") }}{{ include "frame/start" . }} … {{ include "frame/end" . }}{{ else }} … a bare document … {{ end }}`.
  A module's default templates fall back to bare, standalone documents (as the portfolio's do) when the theme defines
  only one of the two, or neither: a theme that knows nothing of the frame still renders every page of the module.
- The core's `default` theme defines both and its own `page` uses them, so a page and a framed module page share the
  head, the header and the footer.

### Looked up by the pages module

The module serves published pages at `/` (slug `home`) and `/<slug>` in the default language, and at `/<locale>/`
and `/<locale>/<slug>` in the site's other languages (each language has its own slugs). It renders the first defined
name of this chain, most specific first:

1. `page/pages.page/<slug>`: one page, for example `page/pages.page/home` for the home page;
2. `page/pages.page`: every page;
3. `page`: the fallback; the pages module ships a default, so a theme that defines nothing still renders.

Data: `module.View` with `.Data` a `PageView`. Default templates: `page`, `404`. The default `page` shows the cover
through the preset `cover` (`fill 1200x630 webp q80`, declared by the pages module) above the blocks, and the title
as `<h1 class="page-title">`, cover or not, unless the first block is a hero (which brings its own h1).

A draft preview renders the draft through the same chain (by the draft's slug), with `.Preview` true and every
block of `renderBlock` / `renderBlocks` wrapped in `<div data-openholm-block="<id>" style="display:contents">`, so a
click in the preview selects the block in the editor. Blocks rendered with `include` get no marks.
A click on an element marked with `field` (below) also focuses that field: the block's card opens and scrolls to it. A
field of the entry itself (title, summary, cover) is focused in the editor's head or panel.
On load the bridge script tells the editor how many marks the page has (`{kind: "openholm-ready", marks: <n>}`); with
0 the editor shows "Clicking here doesn't select blocks — edit from the form".
The bridge outlines the block under the pointer (dashed) and the block selected in the editor (solid), and puts a
small tag on the top left corner of the selected block's first element: its type label, "Insert block above",
"Move" and "Delete block". The tag lives in a closed shadow root, so theme CSS does not reach it; the editor asks
before it deletes a block. Outlines go on the children of the mark, so a block's first element should be its box.

### Looked up by the blocks module

| Name | Used for | Data |
|---|---|---|
| `block/<type>` | One block of that type, rendered by `renderBlock` and `renderBlocks`. A type the theme does not define renders as nothing (logged once per theme), and so does a module type left out of the theme's `supports` (theme guide 4.1). | `blocks.View` |
| `render/link` | Hook: every inline link rendered by `inline`. | `blocks.LinkHook` |
| `render/code` | Hook: every inline `code` mark rendered by `inline`. | `blocks.CodeHook` |

Default templates: `block/paragraph`, `block/heading`, `block/hero`, `block/quote`, `block/code`, `block/divider`,
`block/image`, `block/gallery`, `block/video`, `block/listing`, `block/section`, `block/cards`, `block/stats`,
`block/timeline`, `block/facts`, `block/button`, `render/link`, `render/code`. The media blocks' defaults
use presets the blocks module declares with the default theme's specs: `content` (`fit 1200x webp q80`; image, hero
image, video poster), `thumb` (`fit 600x webp q75`; gallery) and `card` (`fill 800x500 webp q80`; listing covers). A
theme that declares a preset of the same name replaces it on its sites.

Hooks go through `html/template`, so the default hooks escape like any template: a `+` in code or in an href becomes
`&#43;`, and non-ASCII characters in an href are percent-encoded. A browser reads both back as the same text or URL.
If a hook fails, `inline` falls back to the escaped plain text of the whole value (logged once per theme).

A block template may print its own JSON-LD (a `<script type="application/ld+json">` with the `jsonld` func, for
example a block that describes a software release). It lands in the page body next to the `seo/jsonld` graph of the
head; the two are independent, so the block should not repeat the `WebSite` and `WebPage` nodes.

### Looked up by the portfolio module

The portfolio module serves the projects listing at `/projects` and a case page at `/projects/<slug>` (with the
language prefix in the site's other languages). Each page renders the first defined name of its chain:

| Page | Chain, most specific first | `.Data` |
|---|---|---|
| Listing | `page/portfolio.project/index`, `page/portfolio.index` | `ListingView` |
| Case | `page/portfolio.project/<slug>`, `page/portfolio.project`, `page` | `ProjectView` |

The slug `index` has no case chain of its own: `page/portfolio.project/index` is the listing's. Data is `module.View`
with the view below as `.Data`; both views provide `seo.Head` as `.Data.SEO`, so `seo/head` works on them.

`ListingView`:

| Field | Type | Meaning |
|---|---|---|
| `.Data.Title` | string | The title of the pages entry `projects`, else the public string `portfolio.projects`. |
| `.Data.Page` | `*content.View` | The pages entry `projects` of the request language that heads the listing (`Title`, `Description`, `Cover`, `Blocks`, `Fields`); nil when none is live. |
| `.Data.Projects` | `[]ProjectCard` | The live projects of the request language, in listing order. |
| `.Data.Translations` | `[]content.Translation` | The languages of the listing, for the language switcher and hreflang. |
| `.Data.SEO` | `seo.Head` | What the `seo/*` templates print. |

`ProjectView`:

| Field | Type | Meaning |
|---|---|---|
| `.Data.Entry` | `content.Entry` | The stored entry. |
| `.Data.Title`, `.Data.Summary` | string | The project's title and summary. |
| `.Data.Status`, `.Data.StatusLabel` | string | The stored status (`released`, `soon`, `in_development`) and its public string `portfolio.status.<status>` in the request language. |
| `.Data.Role` | string | The project's role. |
| `.Data.Platforms`, `.Data.Stack`, `.Data.Categories` | `[]string` | Platforms, tech stack and categories. |
| `.Data.Cover` | `*module.MediaRef` | The cover, resolved for `img` (the main image); nil when the project has none. |
| `.Data.DownloadURL`, `.Data.SourceURL` | string | The download and source links; may be empty. |
| `.Data.Blocks` | `[]blocks.View` | The case's blocks, ready for `renderBlocks`. |
| `.Data.Translations` | `[]content.Translation` | The published languages of the project's document. |
| `.Data.SEO` | `seo.Head` | What the `seo/*` templates print. |
| `.Data.Next` | `*ProjectCard` | The project after this one in listing order among the live projects of its language (the first after the last); nil when there are fewer than two. |
| `.Data.DocID` | string | The project's document id (a method), shared by its languages. |

`ProjectCard` (an item of `.Data.Projects`, of `block/feature`'s `.Data.projects` and `.Data.Next`):

| Field | Type | Meaning |
|---|---|---|
| `.Title`, `.Summary` | string | Title and summary. |
| `.Status`, `.StatusLabel` | string | As in `ProjectView`. |
| `.URL` | string | The public path with the language prefix. |
| `.Platforms`, `.Stack` | `[]string` | Platforms and tech stack. |
| `.Cover` | `*module.MediaRef` | The cover; nil when the project has none. |

`content.Translation` (an item of `.Data.Translations` here and in `PageView`): `.Locale`, `.URL` (path with the
language prefix), `.Permalink` (the same on the primary host), `.Title`, `.Current` and `.Fields`
(`json.RawMessage`, the language's live fields; the seo module reads them, a theme normally does not).

The module also defines the block `block/feature`: a part of a page about one kind of work. Its `.Data` is
`.Data.anchor` (the in-page id, and the category whose projects it lists), optional `.Data.eyebrow`, `.Data.title`,
`.Data.text`, `.Data.pointsTitle` (the title over the points; empty: the theme's own words), `.Data.points` (objects
with `.text`) and `.Data.note`, plus `.Data.projects`: a `[]ProjectCard` of the
live projects of the request language whose categories include the anchor, in listing order (empty for none). The
page is dropped from the render cache when any project is published, unpublished or deleted.

### Blocks of the sections module

Each block of the module `sections` is a whole section of a page: `showcase`, `intro`, `offers`, `projects`, `experience`,
`reviews`, `career`, `fact-sheet`, `text-section`, `cta`. A template `block/<type>` gets the stored fields in `.Data`
(`openholm catalog` lists them). Two things are prepared:

- `showcase` and `projects`: `.Data.projects`, a `[]ProjectCard` of the first live projects of the request language
  (`limit`, three without it); empty with the portfolio module off. The covers take part in the page's main-image mark.
- `intro`: `.Data.form`, the view of the form block for the chosen form, printed with `renderBlock`; absent without one.

`.Data.file` is the name a theme with tabs gives the section. A theme that does not use it leaves it out of `supports`.

### Looked up by the blog module

The blog module serves, under its base path (`/blog` unless the build sets another; the language prefix comes first:
`/en/blog/…`), the feed, posts, the pages of a tag, a category and an author, and an RSS feed per language. Each page
renders the first defined name of its chain; there is no fallback to `page`, the module ships a default for each.

| Page | Address | Chain, most specific first | `.Data` |
|---|---|---|---|
| Feed | `<base>`, `<base>/page/<n>` | `page/blog.index` | `FeedView` |
| Post | `<base>/<slug>` | `page/blog.post/<slug>`, `page/blog.post` | `PostView` |
| Tag | `<base>/tag/<slug>` (+`/page/<n>`) | `page/blog.tag` | `TermView` |
| Category | `<base>/category/<path>` (+`/page/<n>`) | `page/blog.category` | `TermView` |
| Author | `<base>/author/<slug>` (+`/page/<n>`) | `page/blog.author` | `AuthorView` |

`/page/1` answers 301 to the first page; 0, a leading zero, not a number or past the last page is a 404. A tag,
category or author without a live row in the request language is a 404; one with no live posts there is a page with
an empty `.Data.Posts` and `noindex`. `<path>` is the category's slug (flat) or the slugs from the top down
(`tutorials/go/generics`, nested), by the site's blog setting; other addresses answer 301 to it.

The default templates print their content inside the theme's frame when it defines both `frame/start` and
`frame/end` ([The frame](#the-frame)), else as bare documents. Every view provides `seo.Head` as `.Data.SEO` and has
`.Data.Translations` (`[]content.Translation`, as in `ListingView`), so `seo/head` and a frame's language switcher work
on all of them. hreflang is on first pages only.

`FeedView`:

| Field | Type | Meaning |
|---|---|---|
| `.Data.Title` | string | The title of the pages entry `blog`, else the public string `blog.title`. |
| `.Data.Page` | `*content.View` | The pages entry `blog` of the request language that heads the feed (its blocks print on page 1 only); nil when none is live. |
| `.Data.Posts` | `[]PostCard` | The posts of this page, newest first (effective date, then id); empty for none. |
| `.Data.Pager` | `Pager` | Where the page is among the pages. |
| `.Data.Categories` | `[]CategoryLink` | The categories with live posts of the request language (on them or below them) in tree order, for a sidebar; a parent with posts only below it stays. |
| `.Data.Translations`, `.Data.SEO` | | As above. |
| `.Data.JSONLD` | any | The feed's `Blog` node, for `jsonld`. |

`PostView`:

| Field | Type | Meaning |
|---|---|---|
| `.Data.Entry` | `content.Entry` | The stored entry. |
| `.Data.Title`, `.Data.Summary` | string | Title and summary. |
| `.Data.Date`, `.Data.DateText` | `time.Time`, string | The effective date (the `date` field, else the first publication) and it as `YYYY-MM-DD` in the site's time zone. |
| `.Data.ReadingTime` | int | Minutes to read (200 words a minute, at least 1). |
| `.Data.Cover` | `*module.MediaRef` | The cover; nil for none. |
| `.Data.Blocks` | `[]blocks.View` | The body, for `renderBlocks`. |
| `.Data.Category` | `*TermLink` | The category; nil for none. |
| `.Data.Crumbs` | `[]TermLink` | The categories above it, the top-level one first. |
| `.Data.Tags` | `[]TermLink` | The tags in this language. |
| `.Data.Author` | `*AuthorCard` | The author; nil for none. |
| `.Data.Related` | `[]PostCard` | At most 3: the chosen related posts in their order, then the posts sharing most tags and categories, newest first; only posts live in the language, never the post itself. |
| `.Data.Translations`, `.Data.SEO` | | As above. |
| `.Data.JSONLD` | any | The post's `BlogPosting` and `BreadcrumbList`, for `jsonld`. |
| `.Data.DocID` | string | The post's document id (a method). |

`TermView` (tag and category):

| Field | Type | Meaning |
|---|---|---|
| `.Data.Title`, `.Data.Description` | string | The term's, in the request language. |
| `.Data.Kind` | string | `tag` or `category`. |
| `.Data.Crumbs` | `[]TermLink` | The categories above a category, the top-level one first; empty for a tag. |
| `.Data.Children` | `[]TermLink` | The categories right under a category that have live posts of the request language on them or below them, in tree order; empty for a tag. |
| `.Data.Categories` | `[]CategoryLink` | A category page: the category tree as in `FeedView.Categories` (categories with live posts of the language), for a sidebar; nil for a tag. The current category is the one whose `.URL` is the `.URL` of the `.Current` item of `.Data.Translations`. |
| `.Data.Posts` | `[]PostCard` | The posts of this page with the term (a category: or a category below it). |
| `.Data.Pager` | `Pager` | As in the feed. |
| `.Data.Translations`, `.Data.SEO` | | As above; the addresses follow the category address mode. |

`AuthorView`:

| Field | Type | Meaning |
|---|---|---|
| `.Data.Name`, `.Data.Role`, `.Data.Bio` | string | The author's, in the request language. |
| `.Data.Photo` | `*module.MediaRef` | The photo; nil for none. |
| `.Data.Links` | `[]Link` | The author's links: `.Label`, `.URL`. |
| `.Data.Posts`, `.Data.Pager` | | Their posts of this page, as in the feed. |
| `.Data.Translations`, `.Data.SEO` | | As above. |
| `.Data.JSONLD` | any | A `ProfilePage` about a `Person`, for `jsonld`. |

The smaller types:

| Type | Fields |
|---|---|
| `PostCard` | `.Title`, `.Summary`, `.URL` (with the language prefix), `.Date`, `.DateText`, `.ReadingTime`, `.ReadingText` (the reading time as the public string `blog.minutes`), `.Cover` (nil for none), `.Category` (`*TermLink`, nil for none). |
| `TermLink` | `.Title`, `.URL`: a tag or category. `.URL` is empty when it has no live row in the page's language: print the title (its default-language one) without a link. |
| `AuthorCard` | `.Name`, `.Role`, `.URL` (empty as for `TermLink`), `.Photo`. |
| `CategoryLink` | The fields of `taxonomy.TreeTerm` (`.Doc`, `.Title`, `.Slug`, `.Locale`, `.Path`, `.Parent`, `.Depth`, `.Count`, `.Children`) and `.URL` (as for `TermLink`). |
| `Pager` | `.Page`, `.Pages` (at least 1), `.Prev`, `.Next` (addresses; empty at the ends). |

`.Data.JSONLD` is printed by the defaults as `{{ with .Data.JSONLD }}<script type="application/ld+json">{{ jsonld . }}</script>{{ end }}`,
a script of its own next to the `seo/jsonld` graph; its nodes point at the page's `WebPage` (`<canonical>#webpage`) and
never repeat `WebSite` or `WebPage`. A theme that replaces a page keeps that line.

Parts of the defaults a theme may call or override: `blog/start`, `blog/end` (the frame or a bare document),
`blog/cards`, `blog/pager`, `blog/jsonld` (take the page's View), `blog/term-page` (the tag and category page),
`blog/card` and `blog/card-h3` (one `PostCard` as an `<li class="post-card">`, its title an `<h2>` under a page's
`<h1>` (feed, tag, category, author) or an `<h3>` under a section's `<h2>` (related posts, the block); both made of
`blog/card-cover` and `blog/card-meta`), `blog/date` (a post or card), `blog/term` (a `TermLink`),
`blog/author` (an `AuthorCard`). Class names of the defaults, for CSS: `.blog-feed`, `.blog-term` with `.blog-tag` or
`.blog-category` (`.term-crumbs`, `.term-description`, `.term-children`), `.blog-author` (`.author-profile`,
`.author-photo`, `.author-name`, `.author-role`, `.author-bio`, `.author-links`), `.post` (`.post-cover`,
`.post-summary`), `.post-meta` (`.reading-time`, `.post-category`), `.post-tags`, `.author-card`, `.post-related`,
`.post-list`, `.post-card` (`.post-card-cover`, `.post-card-title`, `.post-card-summary`), `.blog-empty`, `.pager`
(`.pager-page`), `.latest-posts` (`.latest-posts-title`, `.latest-posts-more`). Public strings: `blog.title`,
`blog.empty`, `blog.minutes`, `blog.tags`, `blog.pages`, `blog.newer`, `blog.older`, `blog.related`, `blog.all`,
`blog.breadcrumbs`, `blog.subcategories`.

The module also defines the block `block/latest-posts`: the newest posts of the page's language. Its `.Data` is the
stored `.Data.title` (optional, at most 120 characters), `.Data.count` (1–12, 3 when unset) and at most one filter,
`.Data.category` or `.Data.tag` (a list of one term id; a category takes the ones below it too), plus
`.Data.posts` (`[]PostCard`, newest first, empty for none), `.Data.more` (the address of all of them: the feed, or the
filter term's page; empty when that term has no page in the language) and `.Data.moreText` (`blog.all`). The
default prints the title as `<h2>` and the cards with `blog/card-h3`, and nothing at all when `.Data.posts` is empty.
The page is dropped from the render cache when any post is published, unpublished or deleted.

### Provided by the seo module

The seo module ships these templates; a theme calls `{{ template "seo/head" . }}` once inside `<head>` of a page. They
read the head data with `seoHead .Data` (a `seo.Head`, below; pages' `PageView` provides it): for data that provides
none (a 404, another module's page) they print only `<title>` with the site name and, while the site is hidden from
search engines, the noindex meta. Each part can be overridden alone by
defining the same name in the theme: an override of `seo/opengraph` changes only the Open Graph tags.

| Name | Output |
|---|---|
| `seo/head` | `seo/meta`, `seo/opengraph`, `seo/twitter`, `seo/hreflang` and `seo/jsonld`, in this order. |
| `seo/meta` | `<title>` (`seoTitle` with the `seo.titlePattern` setting; the site name alone on the home page), `<meta name="description">` when there is one, `<link rel="canonical">`, one `<link rel="alternate" type="application/rss+xml" title="…" href="…">` per feed in `.Data.SEO.Feeds` (a blog page links its language's feed), and `<meta name="robots" content="noindex">` when the page hides itself (`seo.noindex`) or the site is not visible to search engines (`seo.visible` off). |
| `seo/opengraph` | `og:title`, `og:description`, `og:url` (the canonical address), `og:type` (`.Data.SEO.OGType`: `website`, `article` on a blog post), `og:image` with `og:image:width`, `og:image:height` and `og:image:alt` when the page has a social image (`.Image`), `og:locale` and one `og:locale:alternate` per other hreflang language in Open Graph form (`en_US`, `uk_UA`; a language without one gets no tag), `og:site_name`. |
| `seo/twitter` | `twitter:card` (`summary_large_image` with a social image, else `summary`), `twitter:title`, `twitter:description`, and `twitter:image` with `twitter:image:alt` when there is an image. |
| `seo/hreflang` | `<link rel="alternate" hreflang="…">` for every language in `.Data.SEO.Alternates`, and `x-default` to the default language's page when it is among them. Nothing when the page has no other indexable language. |
| `seo/jsonld` | `<script type="application/ld+json">` with a `WebSite` (its `publisher` a `Person` or `Organization` by the `seo.publisher` setting, named by the `seo.publisherName` setting in the page's language (else the default language's name, else the site name), `sameAs` = the `contact.profiles` URLs, `logo` an `ImageObject` of the site logo through `icon-512` when `general.logo` is set) and a `WebPage` (its `image` an `ImageObject` of the social image when there is one). |

Default templates: all six. The settings group `seo` holds `defaultImage` ("Default social image"), a use of its
file like any other (it cannot be deleted while set).

The seo module also answers, on the site's primary host and in the default language only (`/uk/sitemap.xml` is a
404), two addresses that are not templates:

- `/sitemap.xml`: every live entry of every type with SEO (pages) in a shown language, unless it hides itself from
  search engines or its canonical URL names another address, with `<lastmod>` (its last publication) and, when its document is live and indexable in another
  language too, `xhtml:link` alternates for all of them. Absolute URLs on the primary host.
- `/robots.txt`: `User-agent: *`, `Allow: /` and `Sitemap: https://<host>/sitemap.xml` when the site is visible to
  search engines; `User-agent: *`, `Disallow: /` when it is not (new sites start hidden).

The visibility setting changes only `robots.txt` and the noindex meta: the sitemap, hreflang and `.Data.Translations`
stay the same, so a hidden site is ready the day it is turned on.

## Data

### `module.View`

What every template receives (`openholm.com/core`, package `module`).

| Field | Type | Meaning |
|---|---|---|
| `.Site` | `site.Site` | The site of the request. |
| `.Data` | any | What the module that renders the template passes; see the template tables above. |
| `.Preview` | bool | True when the page is a draft preview at `/_preview/<token>`: leave out analytics and other third-party snippets. The core then also adds `<meta name="robots" content="noindex">` and `<meta name="referrer" content="no-referrer">` after `<head>` and the admin's bridge script before `</body>`. A theme must not add its own referrer meta: a later one overrides the core's and the secret preview address can leak to linked sites. |
| `.Locale` | string | The language of the request: `uk` for `/uk/…`, the site's default language otherwise; in a preview, the language of the previewed entry. Use it for `<html lang="…">`. |
| `.H` | `module.Helpers` | Internal: what the core gives the view methods below. Templates do not use it. |

Methods of `module.View` (request-dependent helpers; `html/template` funcs cannot see the request):

| Method | Returns | Meaning |
|---|---|---|
| `.Setting "group.field"` | any | A setting of the request site: what was saved in the admin, else the default of its schema (`.Setting "theme.<field>"` is the active theme's own settings, see Theme layout); empty (nil) for a group or field that does not exist. Go deeper into an object with more dots: `.Setting "general.tagline.uk"`. Inside `range` use `$.Setting`. |
| `.ModuleOn "name"` | bool | True when the module is in the build, switched on for the request site and every module it requires is on (a module with no switch saved is on). Wrap every part that needs an optional module in it: `{{ if .ModuleOn "seo" }}{{ include "seo/head" . }}{{ end }}`. Inside `range` use `$.ModuleOn`. |
| `.SiteName` | string | The site's name (same as `.Site.Name`). |
| `.RequestPath` | string | The path of the request as the visitor sent it: unescaped, without the query, the language prefix included (`/uk/no such page` for `/uk/no%20such%20page?x=1`). For the 404 page; print it as any value (escaped), and cut it if the design needs a short one. |
| `.Tagline` | string | The site's tagline in the request language (`.Locale`); when that one is empty, the default language's; empty when neither is set. |
| `.T "key"` / `.T "key" 5` | string | A string of the theme's `i18n/<locale>.json` in the request language (`.Locale`), else a module's public string (below). With a count, a plural object picks the form by the language's CLDR rule (uk: `one` / `few` / `many` / `other`; en: `one` / `other`) and `{{.Count}}` becomes the number; without one it gives `other`. A site override of the key (Theme texts in the admin) comes first in each language. A key the language lacks falls back to the site's default language, then to the key itself; each fallback is logged once per language and key. Plain text (escaped like any value): no HTML in strings. Inside `range` use `$.T`. |
| `.Date .Time "YYYY-MM-DD HH:mm"` | string | A time in the site's time zone (`general.timeZone`, UTC until set). Tokens `YYYY MM DD HH mm ss`; other characters stay as written. Not Go reference-date layouts. |
| `.Menu "slot"` | `[]module.MenuLink` | The site's menu of a slot the theme declares in `theme.json` (below), in the request language. Page items link to the page's live entry in that language and are left out (with their children) when it has none; link items keep their path or URL as typed: a path is never given a language prefix. Siblings come by weight, then label. An unknown slot gives an empty list and one warning per theme. Inside `range` use `$.Menu`. |
| `.DateLong .Time` | string | A long date in the site's time zone and the request language: `15 November 2026` (en), `15 листопада 2026` (uk, genitive month). Any other language gets the English form. |
| `.Media X` | `*module.MediaRef` | A file of the request site ready for `img`: X is a settings key (`"general.logo"`, `"general.icon"`), a media field value (`{"id", "alt", "dark"?}`), a media id, or a value a module already resolved. nil when there is none, or the file is unknown, in the trash or another site's (logged once per file): `{{ with .Media "general.logo" }}{{ img . "logo" }}{{ end }}`. The page is kept in the render cache until that file changes. Inside `range` use `$.Media`. |
| `.Favicons` | HTML | The site icon's tags (setting `general.icon`): `<link rel="icon" type="image/png" sizes="32x32">`, `<link rel="apple-touch-icon" sizes="180x180">` (built-in presets `icon-32`, `icon-180`) and `<link rel="manifest" href="/_openholm/manifest.webmanifest">`. An SVG icon is linked as is. Empty when the site has no icon. Put it in `<head>`. The server also answers `/favicon.ico` (which browsers ask for anyway) with the icon's 32 px PNG, `Cache-Control: no-cache` with an ETag (its address never changes, so a new icon shows at once); 404 without an icon or for an SVG one. |

Theme strings live in `i18n/<locale>.json` next to `templates/`: each key maps to a string, or to a plural object with
the CLDR categories `zero` `one` `two` `few` `many` `other` (`other` is the one every language needs):

```json
{"home": "Головна", "projects.count": {"one": "{{.Count}} проєкт", "few": "{{.Count}} проєкти", "many": "{{.Count}} проєктів", "other": "{{.Count}} проєкту"}}
```

A missing `i18n/` folder or language file just means no strings; a file that is not valid JSON, or has a value of any
other shape, stops the theme from loading and names the file.

Modules ship their own public strings with keys under their name (`forms.send`, `forms.required`), in `en` and often
`uk`; their templates and blocks read them through `module.Text`. `.T` finds them too. The order for a key: the
site's override, the theme's `i18n/<locale>.json`, the modules' strings in that language, then the same three in the
site's default language, then the key. To change a module's text for every site of the theme, put the same key in the
theme's file: `{"forms.send": "Написати нам"}`. The theme check does not ask a theme to define module keys it uses.

Site overrides: in the admin (Site look → Theme texts, permission `themes.manage`) or over MCP (`get_strings`,
`set_strings`) a site owner replaces any text of the theme, of a module that is on or of the core, per language, and
fills a language the files lack. Overrides belong to the site, not the theme: they stay after a theme upgrade or
switch, and a key no file ships any more is listed as unused until removed. A plural key takes an override per CLDR
form. They apply on public pages, in previews and on the error page; a save drops the site's rendered pages.

Menus: `theme.json` declares the slots the theme renders, and the admin edits one menu per slot (Content → Menus,
permission `menus.edit`; a page's editor also has "Show in menu"). Items of a slot the theme does not declare are kept
(a theme switch loses nothing) and not shown.

```json
{"id": "default", "name": "Default", "version": "0.1.0",
 "menus": [{"slot": "header", "label": "Header"}, {"slot": "footer", "label": "Footer"}]}
```

A slot is lower-case letters, digits, `-` and `_`; the label (shown in the admin) defaults to the slot. Each item of
`.Menu` is a `module.MenuLink`; `.Children` has the same shape, at most three levels, so a recursive template renders
them all:

```text
{{ define "menu" }}{{ range . }}
  <li><a href="{{ .URL }}"{{ if .Active }} aria-current="page"{{ end }}{{ if .External }} rel="external"{{ end }}
         class="{{ if .ActiveChild }}is-open{{ end }}">{{ .Label }}</a>
  {{ with .Children }}<ul>{{ template "menu" . }}</ul>{{ end }}</li>
{{ end }}{{ end }}
<ul>{{ template "menu" ($.Menu "header") }}</ul>
```

| Field | Type | Meaning |
|---|---|---|
| `.Label` | string | The item's label in the request language; a page item without one shows the page's title in that language, a link item without one the default language's label. |
| `.URL` | string | A page's address in the request language (`/uk/pro-mene`), or a link item's path or `https://` URL as typed. |
| `.External` | bool | A link to another host. |
| `.Active` | bool | The item points to the page being rendered (by document, so it survives a slug change). Needs `.Data` with a `DocID` method, as the pages module's `PageView` has. |
| `.ActiveChild` | bool | An item below this one, at any depth, is `.Active`: highlight the whole trail. |
| `.Children` | `[]module.MenuLink` | The items under this one, in order. |

Settings the core declares (modules add their own groups; each group's fields are in its schema):

| Setting | Type | Meaning |
|---|---|---|
| `general.name` | string | The site's name. |
| `general.tagline` | object | Tagline per language: `.Setting "general.tagline.uk"`; prefer `.Tagline`. |
| `general.timeZone` | string | IANA zone, `UTC` until set. |
| `contact.email` | string | Contact e-mail; empty when unset. |
| `contact.profiles` | list | Social links in the order the site's owner set: each `{label, url}`; link them with `rel="me"`. |
| `analytics.snippet` | string | Markup the core already adds before `</head>` of public pages; a theme does not print it. |
| `seo.publisher` | string | `person` (default) or `organization`: the JSON-LD publisher of the site. |
| `seo.titlePattern` | string | The `<title>` pattern, `{page} — {site}` until set; the home page uses the site name alone. |
| `seo.visible` | bool | Visible to search engines; false until the owner turns it on. Off: `robots.txt` disallows everything and every page carries `noindex`. |

The core adds the analytics snippet itself, before the first `</head>`, to successful public pages only: never to a
draft preview, a 404 or 500 page or any other error page. To those of them that name the public media host it adds
`<link rel="preconnect" href="https://media.example.com">` there too, before the snippet; a theme prints none.

### `site.Site`

| Field | Type | Meaning |
|---|---|---|
| `.Site.ID` | int64 | Site id. |
| `.Site.Name` | string | Display name. |
| `.Site.DefaultLocale` | string | Short lower-case BCP 47 code, for example `en`. |
| `.Site.Theme` | string | Theme id. |
| `.Site.Host` | string | A host of the site: the one of the request. |
| `.Site.PrimaryHost` | string | The host absolute URLs use; a request on another host of the site is redirected to it (301). |
| `.Site.Locales` | `[]site.Locale` | The site's languages in their order, the default included: `.Code` (`en`, `uk`; also the URL prefix) and `.Hidden` (its pages answer 404). |

### `PageView` (pages module)

`.Data` of the `page` chain.

| Field | Type | Meaning |
|---|---|---|
| `.Data.Entry` | `content.Entry` | The stored entry: `ID`, `SiteID`, `Type`, `Locale`, `Slug`, `Status`, `Fields`, `Blocks`, `CreatedAt`, `UpdatedAt`, `PublishedAt`. |
| `.Data.Title` | string | The `title` field. |
| `.Data.Description` | string | The `description` field; may be empty (`.Data.SEO.Description` then holds the text generated from the content). |
| `.Data.Cover` | `*module.MediaRef` | The `cover` field (Cover image), resolved for `img`; nil when the page has none or its file is gone. It is the page's main image (`.LCP` set): it loads eagerly and no other image takes the first-image priority. Without a cover the first picture of the blocks is the main image (hero image, image block, gallery item, listing cover, in block order). |
| `.Data.Blocks` | `[]blocks.View` | The page's blocks, ready for `renderBlocks`. |
| `.Data.Translations` | `[]pages.Translation` | The languages the page's document is published in, in the site's language order, the current one included: `.Locale`, `.URL` (path with the language prefix, `/uk/pro-mene`), `.Permalink` (the same on the primary host, `https://site.test/uk/pro-mene`), `.Title`, `.Current` (the language of the page shown). Hidden languages and pages hidden from search engines are left out. For the language switcher and hreflang (M4c `translations`). |
| `.Data.DocID` | string | The page's document id, shared by its languages. |
| `.Data.SEO` | `seo.Head` | What the `seo/*` templates print (below). |

A page's fields hold an `seo` object (the seo module's fields fragment): `title` (SEO title), `noindex` (Hide from
search engines), `canonical`, `socialTitle`, `socialDescription`, `image` (Social image). Read them through `.Data.SEO`.

### `seo.Head` (seo module)

`.Data.SEO` of a page.

| Field | Type | Meaning |
|---|---|---|
| `.Title` | string | The SEO title, else the entry title; before the title pattern. |
| `.Description` | string | The description field, else `summary` of the blocks, 160 characters ("generated from content"). |
| `.SocialTitle` / `.SocialDescription` | string | The social texts, else `.Title` / `.Description`. |
| `.URL` | string | The page's absolute address on the primary host. |
| `.Canonical` | string | The canonical URL set on the page, else `.URL`. |
| `.NoIndex` | bool | The page hides itself from search engines (`seo.noindex`; malformed fields count as hidden). The site visibility is not in it. |
| `.Home` | bool | The site's home page. |
| `.Locale` | string | The page's language. |
| `.OGLocale` | string | `.Locale` in Open Graph form (`en_US`, `uk_UA`); empty for a language without one. |
| `.Alternates` | list | The hreflang languages, this one included, in the site's order: `.Locale`, `.OGLocale`, `.URL` (absolute), `.Current`. Empty unless the page is indexable and at least one other language is. A language whose canonical URL names another address is left out (and a page doing so itself gets none). |
| `.XDefault` | string | The default language's address when it is among `.Alternates`; else empty. |
| `.Image` | `*seo.HeadImage` | The social image: the page's `seo.image`, else its cover, else the site's default social image (setting `seo.defaultImage`), through the built-in `social` preset (1200×630): `.URL` (absolute, on the primary host, or on the public media host when the picture is uploaded there), `.Width`, `.Height`, `.Alt` (the use's alt text). An SVG is passed over (social sites do not show it). nil when there is none. |
| `.Feeds` | list | The RSS feeds the page links, `.Title` and `.URL` (absolute). Empty for most pages; a blog page has its language's feed. `seo/meta` prints them. |
| `.OGType` | string | The `og:type` of the page: `website`, or `article` for a blog post. |
| `.Logo` | `*seo.HeadImage` | The site logo (`general.logo`) through `icon-512`, for the JSON-LD publisher; nil when unset. |
| `.SiteName` / `.SiteURL` | string | The site's name and the absolute address of its home in the default language. |
| `.Fields` | `seo.Fields` | The stored seo fields: `.Title`, `.NoIndex`, `.Canonical`, `.SocialTitle`, `.SocialDescription`. |
| `.Graph publisher publisherName profiles` | map | The JSON-LD graph for `jsonld`: `.Graph ($.Setting "seo.publisher") ($.Setting "seo.publisherName") ($.Setting "contact.profiles")`. The publisher is named by `seo.publisherName` (`{locale: name}`) in the page's language, else in the default language, else after the site. The older two-argument form `.Graph ($.Setting "seo.publisher") ($.Setting "contact.profiles")` is still accepted and names the publisher after the site; any other number of arguments is an error. |

### `blocks.View` (blocks module)

`.` of a `block/<type>` template.

| Field | Type | Meaning |
|---|---|---|
| `.ID` | string | Stable block id, unique on the page. A block a global block places (module `globals`) has `<reference id>-<its own id>`: build DOM ids from it as from any other, and wrap it in `data-openholm-block` with it; the preview maps it to the reference. |
| `.Type` | string | Block type, for example `paragraph`. |
| `.Anchor` | string | Optional anchor, `^[a-z0-9]+(-[a-z0-9]+)*$`; empty when unset. |
| `.Data` | `map[string]any` | The block's data; its shape depends on the type (below). A text the editor gave for the rendered theme is already in place of the common one ([theme guide](theme-guide.md#a-text-for-one-theme)). |
| `.Preview` | bool | True when rendered for the admin preview; `renderBlock` then wraps the output itself. |

Data of the built-in block types:

| Type | `.Data` |
|---|---|
| `paragraph` | `.Data.spans`: a list of spans, for `inline`. |
| `heading` | `.Data.level` (2 to 4), `.Data.spans`. |
| `hero` | `.Data.title`, optional `.Data.eyebrow`, `.Data.lead`, `.Data.action` and `.Data.secondary` (each `.label`, `.href`), `.Data.image` (`*module.MediaRef`, light/dark pair; nil when unset). Default: the image below the text through `content`; the action as `<p class="hero-action">`, the secondary as `<p class="hero-secondary">`. |
| `image` | `.Data.image` (`*module.MediaRef`: an image, SVG or GIF, light/dark pair), optional `.Data.caption` (plain text, up to 300 characters; when empty use the file's `.Caption`), `.Data.link` (`/path` or `https://…`). Default: `<figure class="image"><a href="…"><img …></a><figcaption>…</figcaption></figure>`; nothing at all when the file is gone. |
| `gallery` | `.Data.items`: 1 to 50 `*module.MediaRef` in the order the editor added them, each with its own alt; an item whose file is gone (or whose stored value is malformed, in a draft) is nil (skip it with `with`). Every media field of a block is resolved or nil: a template never sees the stored value. Default: `<div class="gallery"><figure><img …></figure>…</div>` through `thumb`. |
| `video` | `.Data.video` (`*module.MediaRef` of an MP4); its `.Poster` is the poster set on the file in the media library. Default: `<figure class="video"><video controls preload="none" playsinline poster="…" width="…" height="…" src="…"></video></figure>`, the poster through `content` and its size as the video's box; nothing when the file is not a video. |
| `listing` | `.Data.type` (a content type with an address, `pages.page`), `.Data.limit` (1 to 48, 12 by default; page size when `paging` is on), optional `.Data.search`, `.Data.categories`, `.Data.tags`, `.Data.paging` (booleans, all `false` by default), optional `.Data.empty` (up to 200 characters, `x-openholm-theme-text`), `.Data.items`: `[]blocks.ListCard` with `.Title`, `.Description`, `.URL` (in the page's language), `.Cover` (`*module.MediaRef` or nil) and `.Fields` (`map[string]any`, the entry's decoded fields as stored, e.g. `.Fields.status`; nil when none), and `.Data.listing` (`*blocks.ListingView`, nil for a plain non-interactive listing without a custom empty state): carries `.ID`, `.Interactive`, `.Active`, `.Search`, `.Action`, `.QueryParam`, `.Query`, `.Hidden`, `.Filters` (`[]blocks.ListFilter` with `.Field`, `.Param`, `.Label`, `.Tree`, `.Selected`, `.AllURL`, `.Options`), `.ResetURL`, `.Pager` (`*blocks.ListPager`: `.Page`, `.Pages`, `.Total`, `.Prev`, `.Next`), `.Total`, `.EmptyText` and pre-resolved public labels (`blocks.listing.*`). First interactive listing on a page reads unprefixed GET parameters (`q`, `category`, `tag`, `page`); subsequent ones use `<anchor>_` or `l2_`, `l3_`. Active filters, search or `page > 1` add `<meta name="robots" content="noindex">` while keeping `canonical` on the clean page URL. Themes can restrict options via `supports.blocks.listing`. Plain default: `<ul class="listing">…</ul>`; interactive default wraps in `<div class="listing-block">` with `.listing-controls`, `.listing-search`, `.listing-filter`, `.listing-reset`, `.listing-empty` and `.pager.listing-pager`. |
| `quote` | `.Data.spans` (for `inline`), optional `.Data.attribution` (plain text, up to 200 characters). Default: `<blockquote><p>…</p><footer>…</footer></blockquote>`. |
| `code` | `.Data.text` (plain text, up to 20000 characters; no highlighting), optional `.Data.language` (a label, up to 40 characters). Default: `<pre><code data-lang="go">…</code></pre>`; `data-lang` is left out when there is no language. |
| `divider` | No data. Default: `<hr>`. |
| `section` | Optional `.Data.eyebrow` (up to 60 characters), `.Data.title` (up to 200), `.Data.lead` (up to 300), `.Data.link` (`.label`, `.href`; `/path` or `https://…`). Default: `<header class="block-section"><p class="eyebrow">…</p><h2>…</h2><p>…</p><a href="…">…</a></header>`. |
| `cards` | `.Data.items`: 1 to 12 objects with `.title` (up to 120), optional `.eyebrow` (up to 60) and `.text` (up to 400). Default: `<ul class="block-cards"><li><p class="eyebrow">…</p><h3>…</h3><p>…</p></li>…</ul>`. |
| `stats` | `.Data.items`: 1 to 6 objects with `.value` (up to 40) and `.label` (up to 160), both plain strings. Default: `<dl class="block-stats"><div><dt>value</dt><dd>label</dd></div>…</dl>`. |
| `timeline` | Optional `.Data.caption` (up to 120), `.Data.items`: 1 to 30 objects with `.when` (up to 40), `.text` (up to 200) and optional `.detail` (up to 200). Default: `<div class="block-timeline"><p class="caption">…</p><ol><li><span class="when">…</span><p>…</p><p class="detail">…</p></li>…</ol></div>`. |
| `facts` | `.Data.items`: 1 to 20 objects with `.label` (up to 60) and `.value` (up to 300). Default: `<dl class="block-facts"><div><dt>label</dt><dd>value</dd></div>…</dl>`. |
| `button` | `.Data.label` (up to 60), `.Data.href` (`/path` or `https://…`), `.Data.style` (`primary` or `secondary`; empty means `primary`). Default: `<p class="block-button"><a class="button button-primary" href="…">…</a></p>`. |

Text helpers (`plain`, `summary`, `wordCount`, `readingTime`) read the text of a block: every `spans` list plus the
string properties its schema marks `"x-openholm-text": true` (built-in: `hero` eyebrow, title and lead, `quote`
attribution, `image` caption, `section` title and lead, and per item `cards` title and text, `stats` value and label,
`timeline` when, text and detail, `facts` label and value), in schema order. Top-level properties count, and so do the
properties of the objects inside a top-level array (`items[].title`), read item by item; a mark deeper than that is
ignored. Hrefs, anchors, the `code` block's text and blocks of undefined types never count.

A span is `{text, marks, href, docref, mediaref, external}`: `marks` holds `strong`, `em` or `code`; `href` is
`/path`, `https://…` or `mailto:…`; `external` is set on `https` links to a host that is none of the site's hosts. A
span links to one target: `href`, `docref` and `mediaref` are exclusive (saving a span with two is refused). `docref`
(`{type, doc}`) links to another document of the site by its document id, of any content type with an address: the page module resolves
it to the live address in the page's language when it builds the blocks, so the link follows renames; a document not
live in that language links to its default-language page. A document link without any live page renders as plain
text and does not reach `render/link`. `mediaref` (`{id}`, a file's pid) links to a file of the site, any kind: it is
resolved through the request's media lookup like a media field (the page is tagged `media:<pid>`, so a replace or a
trash of the file drops it from the render cache) to the file's address (`.URL` of `module.MediaRef`:
`/_media/<pid>/<file name>`, or absolute on the public media host), so the link follows a replaced file. It is never
`external`. A hidden file still links; a file in the trash (or purged) renders the text without a link
and does not reach `render/link` (the editor shows "File deleted" and publishing is refused). Templates reading
`.Data.spans` directly should use `inline`; the resolved address is in the span's `href`.

### `blocks.LinkHook`

`.` of `render/link`.

| Field | Type | Meaning |
|---|---|---|
| `.Href` | string | The link target. |
| `.Text` | `template.HTML` | The link's inner HTML, already escaped. |
| `.External` | bool | An `https` link to a host that is not one of the site's hosts; false for a file of the site, also on the public media host. |
| `.DocRef` | `*blocks.DocRefView` | Set for links to site documents (`Type`, `Doc`, `URL`, `Locale`); nil for other links. `.Href` and `.DocRef.URL` are the same resolved address. |
| `.Media` | `*blocks.MediaRefView` | Set for links to files of the site (`PID`, `URL`, `Name`: the display name as uploaded, `Kind`: `image`, `gif`, `svg`, `pdf` or `video`); nil for other links. `.Href` and `.Media.URL` are the same address. A theme may add a file-type label with it, or `download` (which browsers ignore for a file on the public media host). |

### `blocks.CodeHook`

`.` of `render/code`.

| Field | Type | Meaning |
|---|---|---|
| `.Text` | string | The code text, not escaped yet. |

### `module.MediaRef`

A file resolved for one request: what `.Media` returns and what modules put in their data for media fields (the
blocks module's views, the pages cover). Pass it to `img`; the fields are there for anything else a template prints.

| Field | Type | Meaning |
|---|---|---|
| `.PID` | string | The file's id (12 hex digits). |
| `.URL` | string | The original: `/_media/<pid>/<file name>`, or on a published page its absolute address on the public media host (`https://media.example.com/…`), when the installation has one. Print it as it is. |
| `.Kind` | string | `image`, `gif`, `svg`, `pdf` or `video`. |
| `.MIME` | string | The file's type, for example `image/webp` or `video/mp4`. |
| `.Name` | string | The display name, as uploaded. |
| `.Width`, `.Height` | int | The original's size in pixels; 0 when unknown (PDF, video). |
| `.Color` | string | The dominant colour `#rrggbb`, or empty. |
| `.FocalX`, `.FocalY` | float64 | The focal point, 0…1 from the left and the top (0.5 each by default). `fill` presets crop around it. |
| `.Hidden` | bool | Left out of pickers; still served. |
| `.Trashed` | bool | In the trash. A media field whose file is in the trash resolves to nil, so a template rarely sees it set. |
| `.DefaultAlt` | `map[string]string` | The file's default alt text by language code; `.Alt` already picks one. |
| `.PosterPID` | string | A video's poster image id, or empty; `.Poster` is the resolved poster. |
| `.Alt` | string | The use's alt text, else the file's default alt in the request language, else empty. |
| `.Caption` | string | The file's caption in the request language, else in the site's default language, else empty. It shadows the embedded `.MediaInfo.Caption`, the captions by language code (`map[string]string`). |
| `.Poster` | `*module.MediaRef` | A video's poster image (set in the media library); nil for none. |
| `.Src "preset"` | `module.MediaVariant` | The size `img` would put in `src` through the preset: `.URL`, `.Width`, `.Height` (the original for an SVG or GIF; zero for a preset the site does not have). `.URL` may be absolute, as above. For an attribute that takes one URL, like a video's `poster`. |
| `.Picture` | bool | The file can be shown by `img` (an image, GIF or SVG). |
| `.LCP` | bool | The page's main image (a module marks it): it loads eagerly with high priority. |
| `.Dark` | `*module.MediaRef` | The dark version of a light/dark pair, or nil. |

## Assets

The server builds `assets/` once when it starts, into `<data dir>/cache/assets/<theme id>/`; the other commands do not.

- Every `assets/**/*.css` and `*.js` whose file name does not start with `_` is an entry: esbuild bundles and minifies it.
  `@import "./_partial.css"` (and a JS import of `_lib.js`) is bundled into the entry; a file starting with `_` is never
  served by itself in its built form.
- A JS entry is bundled into a classic script (an IIFE): its top-level names are not globals and are renamed by the
  minifier, and an `import` of another entry is bundled in, not loaded at run time. An inline `onclick="fn()"` or another
  script that needs a name must get it from `window`: assign it there explicitly (`window.fn = fn`).
- Every other file (fonts, images, ...) is copied as is.
- Each built file is named `<dir>/<name>.<hash>.<ext>`: the hash is the first 10 hex digits of the SHA-256 of its bytes. A
  file has exactly one such URL: `asset`, `assetTag`, `assetPreloads` and the `url()` of a font or image in your CSS (for
  example `url(../fonts/a.woff2)`, or `url(/_assets/fonts/a.woff2)`) all resolve to it. Keep font and image files inside
  `assets/`.
- A fingerprinted URL answers with `Cache-Control: public, max-age=31536000, immutable`. The plain URL of a file
  (`/_assets/css/site.css`, as an older page or a link out there may have) still answers, with the unbuilt source file
  and `Cache-Control: public, max-age=300`.
- A CSS or JS file esbuild cannot build stops the server from starting and the message names the file.
- Local dev (`OPENHOLM_DEV=1`) rebuilds when any file under `assets/` changes, checked at most once a second on a page or an
  `/_assets/` request: edit `site.css` and reload.

`theme.json` also takes `"preload": ["fonts/a.woff2"]`, the assets `assetPreloads` announces in `<head>`, and
`"presets"`, the image presets (next section).

## Image presets

`theme.json` names the image sizes the theme shows; only these are ever built, a URL cannot ask for any other size:

```json
"presets": {"cover": "fill 1200x630 webp q80", "card": "fill 800x500 webp q80", "thumb": "fit 600x webp q75"}
```

```text
preset  = op SP size [SP format] [SP quality]
op      = "fit" | "fill" | "resize"
size    = [W] "x" [H]          ; at least one of W, H; fill needs both, resize one; 1…4000
format  = "webp" | "png" | "jpeg"   ; default webp
quality = "q" 1…100                 ; default 80; ignored for png
```

- `fit` keeps the image's aspect inside W×H (or within the width or height given); `fill` crops to W:H around the
  file's focal point, kept inside the image; `resize` sets the width (or the height).
- A name is lower-case letters, digits, `-` and `_`. A malformed preset stops Openholm from starting (every command, backup and
  restore included), and the message names it.
- Built in, and reserved: `social` = `fill 1200x630 jpeg q85`, `admin-thumb` = `fit 480x webp q75`, `icon-32`,
  `icon-180`, `icon-192`, `icon-512` = `fill NxN png`. A module may add presets for its own images; a theme preset of
  the same name wins on the theme's sites (logged once at start when the two specs differ). The blocks module
  declares `content`, `thumb` and `card`, the pages module `cover`, with the specs of the default theme's presets.
- Sizes (the `srcset`): for a preset width W and an original width O, `{W/2, W, 1.5·W, 2·W}` up to O, sorted; just O
  when none fits (a height-only preset counts heights the same way; `fill` counts the widest crop of its aspect). A
  variant is never larger than its original, and never more than 4 megapixels.
- Variants are WebP (or the preset's format) from `github.com/gen2brain/webp`, resized with CatmullRom. The server
  builds them in the background after an upload (every size of the site's theme and module presets; of `social` and
  `admin-thumb` only the size used, 1200 and 480; no icons), one at a time, and finds at start any image still
  missing one; any other variant is built while its first request waits. When a variant that shows the whole image
  would have more bytes than an original of the same format, the original is served in its place (a `fill` crop is
  always the crop).
- A file's variant is `/_media/<pid>/v/<preset>/<size>.<hash8>.<ext>`. The hash covers the original's bytes, the
  preset, the size and the focal point, so a new file or focal point gives a new URL, and the answer is
  `Cache-Control: public, max-age=31536000, immutable`. A preset the site does not have, a size not in its srcset or
  an old hash is 404.
- With a public media host (storage `s3` and `OPENHOLM_S3_PUBLIC_URL`, see [modules.md](modules.md)) a published page names
  a variant at its absolute address there once it is uploaded, `https://<host>/<prefix>/…`, and at the one above until
  then; one `srcset` may mix both. Both answer; the core's stays for old links. Admin thumbnails, draft previews,
  `/favicon.ico` and theme images are always the site's own.
- A theme image goes through presets the same way: `/_assets/_img/<preset>/<size>.<hash8>/<asset path>.<ext>`, for
  example `/_assets/_img/card/600.1a2b3c4d/images/hero.jpg.webp` from `assets/images/hero.jpg` (JPEG, PNG or WebP,
  at most 32 MB and 25 megapixels).
  `assets/_img/` is therefore not served as a plain folder.
- Variants live in `<data dir>/cache/media/` and `<data dir>/cache/themeimg/`: rebuilt when missing, never backed up.
  With a public media host a file's variants leave the disk once they are uploaded (admin thumbnails stay).

## Images

`img` prints a picture through a preset (above) and only computes addresses: a variant not built yet is built when the
browser first asks for it.

```html
{{ with .Media "general.logo" }}{{ img . "logo" "lazy" }}{{ end }}
{{ img .Data.image "content" }}                       <!-- a module's resolved value -->
{{ img (asset "images/hero.jpg") "cover" "lcp" "alt=Our team" }}
```

REF is one of:

- a resolved file: what `.Media` returns, or a value a module resolved for its data (the blocks' `image`, a page's
  `cover`). A raw media field value or a media id prints nothing and warns once per theme: a template func cannot
  see the request, so pass it through `.Media` first. nil prints nothing (an empty optional field).
- a theme image: a path under `assets/` (`"images/hero.jpg"`) or the URL `asset` returns for it. JPEG, PNG and WebP go
  through the preset (`/_assets/_img/…`); any other file (an SVG) is printed as is, without a size, and warned once.

The markup:

```html
<img src="/_media/<pid>/v/card/400.<hash>.webp" srcset="…/200.<hash>.webp 200w, …/400.<hash>.webp 400w, …"
  sizes="(max-width: 400px) 100vw, 400px" width="400" height="280" alt="…" loading="lazy" decoding="async"
  style="background-color:#a1b2c3">
```

- `src`, `width` and `height` are the preset's own size (the largest srcset size up to its width); `srcset` lists every
  size of the preset for that file; `background-color` is the file's dominant colour while it loads.
- **Eager:** the first file image of the page loads with `loading="eager" fetchpriority="high"` (no `decoding`),
  every other one lazily, unless the page marks its main image (a module sets `LCP`: the pages module marks the cover,
  else the first picture of the blocks): then only the marked one is eager, even when the layout prints another image
  (a logo) before it. Theme images are always lazy unless an option says otherwise. The state is per request.
- **Light/dark pair:** a file with a dark version prints
  `<picture><source media="(prefers-color-scheme: dark)" srcset="…" sizes="…"><img …></picture>`.
- **Addresses** may be absolute on the public media host (previous section); the markup is the same and carries no
  `crossorigin`.
- **SVG and GIF** have no variants: `<img src="/_media/<pid>/<name>">` (or the public address) with the file's own width and height (an SVG's
  from its viewBox), no `srcset`.
- **Nothing printed** (one warning): a file that is unknown, in the trash or another site's; a PDF or video; a preset
  the site does not have. The page still renders.
- `alt` is the use's alt text (else the file's default alt in the request language, else `alt=""`); every attribute
  value is escaped.

Options, any order:

| Option | Effect |
|---|---|
| `"eager"` or `"lcp"` | `loading="eager" fetchpriority="high"`. |
| `"lazy"` | Always lazy; the image does not take the first-image priority (use it for a logo above the main image). |
| `"alt=…"` | The alt text (a theme image's only source of one). |
| `"class=…"` | A `class` attribute. |
| `"sizes=…"` | Replaces the default `sizes`. |

Inside a `cached` fragment an image takes no part in the page's first-image state: it is lazy unless an option
(`"eager"`, `"lcp"`) or its own mark says otherwise, on every page that shows the fragment, and the page's own first
image keeps its priority.

A theme image's path is escaped per segment in `src` and `srcset` (`images/my hero.png` → `images/my%20hero.png`).

## Template funcs

Funcs are shared by every theme. A "theme-bound" func acts on the theme it runs in, so it finds that theme's overrides.

| Func | Provided by | Arguments | Result |
|---|---|---|---|
| `asset` | core, theme-bound | `asset "css/site.css"` | The one URL of a file in the theme's `assets/` folder, fingerprinted: `/_assets/css/site.<hash>.css`. A path the theme does not have gives the plain `/_assets/<path>` and one warning per theme. |
| `assetTag` | core, theme-bound | `assetTag "css/site.css"` | The tag for a `.css` (`<link rel="stylesheet" href=… integrity=… crossorigin="anonymous">`) or `.js` (`<script src=… integrity=… defer></script>`) file, with its subresource integrity value. Any other extension is an error. |
| `assetPreloads` | core, theme-bound | `assetPreloads` | One `<link rel="preload" …>` per path of the `preload` list in `theme.json` (`as` from the extension; fonts get `type` and `crossorigin`). Empty when the list is. |
| `cached` | core, theme-bound | `cached "footer" . .Locale` | Executes the template like `include` with the page's View (`.`) and keeps its HTML per site, theme, name and the extra keys; the next page takes it from memory. Pass as keys everything the fragment shows beyond the site: the language when it prints text or a menu, the document when it shows one (its id, not the View: a menu's Active flags depend on the page). Keys are compared by their printed value (`%#v`): pass strings, numbers and booleans; a pointer, a struct holding one, or `.` itself prints differently on every page, never hits again and only churns the cache. Any change of public output (publish, menus, settings, files) clears every fragment; a module's own events (a form sent) do not. In a preview, or with data that is not the page's View, it executes every time. |
| `defined` | core, theme-bound | `defined "frame/start"` | `true` when the theme (with the modules' default templates) defines a template of that name, else `false`. For a template that may be missing: `{{ if defined "frame/start" }}{{ include "frame/start" . }}{{ end }}`. |
| `img` | core, theme-bound | `img REF "preset" [options…]` | The picture markup of a file through a preset of the site; see [Images](#images). |
| `field` | core | `<h3{{ field . "title" }}>` | In a draft preview the attribute ` data-openholm-field="/items/2/title"` (with its space), so a click on the element focuses that field in the editor; on the public site nothing. The first argument is the object that holds the field: `.Data` of a block, an item of a list, a link; or the page's View (`$` in a page template) for a field of the entry. The second is the stored field name; more arguments go on into a list whose items are no objects: `{{ field .Data "items" $i }}` for a picture of a gallery. Anything else gives nothing, never an error. See [theme-guide.md](theme-guide.md#fields-in-the-preview). |
| `include` | core, theme-bound | `include "name" data` | Executes another template of the theme and returns its HTML. A missing `block/…` template gives nothing (logged once per theme); any other missing name is an error. Nesting is capped at 32 levels. |
| `renderBlock` | blocks, theme-bound | `renderBlock .` (a `blocks.View`) | The HTML of one block, from the first defined `block/<type>`. |
| `renderBlocks` | blocks, theme-bound | `renderBlocks .Data.Blocks` | The HTML of a list of blocks, one after another. |
| `inline` | blocks, theme-bound | `inline .Data.spans` | The HTML of a list of spans, through the `render/code` and `render/link` hooks. |
| `plain` | blocks | `plain .Data.Blocks` | The text of the blocks: a block's text properties one per line, blocks separated by a blank line. |
| `summary` | blocks | `summary .Data.Blocks 160` | At most N characters of `plain` on one line, cut at a word boundary with `…` (counted in N) when longer. |
| `wordCount` | blocks | `wordCount .Data.Blocks` | The number of words in `plain`. |
| `readingTime` | blocks | `readingTime .Data.Blocks` | Minutes to read at 200 words a minute, rounded up, at least 1. |
| `sectionGroups` | blocks | `sectionGroups .Data.Blocks` | The blocks as `[]blocks.SectionGroup`, each with `.Head` (the `section` block as a `blocks.View`, or nil) and `.Blocks` (`[]blocks.View`, the head excluded): a `section` starts a group that lasts until the next `section`; blocks before the first `section` form a group with a nil `.Head`; a `hero` always ends the group before it and is a group of its own with a nil `.Head`; a group with a head or blocks is kept (a `section` with nothing after it too). No block is dropped or reordered. |
| `seoTitle` | seo | `seoTitle pattern page site home` | `pattern` with `{page}` and `{site}` replaced; the site name alone when `home` is true or the page title is empty; the page title alone when the pattern is empty. |
| `seoHead` | seo | `seoHead .Data` | The page's `seo.Head` when the data provides one (`SEOHead()`), else nil: `{{ with seoHead .Data }}…{{ end }}`. |
| `jsonld` | seo | `jsonld .Data.SEO.Graph …` | The value as JSON for `<script type="application/ld+json">` (`<`, `>`, `&` escaped). |
| `org` | organization | `org .` (a `module.View`) | The business of the site in the page's language (`*organization.Org`: `.Type`, `.LegalName`, `.Phones`, `.Email`, `.Locations`, `.Location "key"`, …; a location's `.Name`, `.Address`, `.Phones` with `.Href` tel: links, `.Hours` rows `.Days`/`.Time`/`.Closed`, `.Exceptions`), or nil when the module is off for the site or the site is not published by an organization: `{{ with org . }}…{{ end }}`. Call it only in templates under the theme's `modules/organization/` (parsed only when the module is in the build; a build without it has no such func). See the module's README. |

## Render cache

The server keeps each rendered public page in memory (32 MB at most, least recently used out first) under its site, host,
language and path, and answers the next request for it without running the template. Publishing, unpublishing or
deleting a page drops the pages that show it or link to it; a menu change drops the pages that show a menu; a settings,
language or site change drops the whole site; a file's new bytes, focal point, hiding or trashing drops the pages
that show it. A request with a query string (`/?utm_source=x`) is rendered every time
and never kept, and so is a preview.

Public HTML answers with `Cache-Control: no-cache` and a strong `ETag`; a browser that sends it back in
`If-None-Match` gets `304 Not Modified` without a body. Previews answer `Cache-Control: no-store`.

While a theme test runs ([theme-guide.md](theme-guide.md#10-theme-test)), pages are kept per theme of the test: a
visitor in the test gets the page of their theme, with the test's script before the analytics snippet, and everybody
else (a bot, a feed reader) the page of the current theme without it. Public HTML then also carries `Vary: Cookie`, and
saving, starting or stopping a test drops the site's pages in every copy.

A template needs nothing for this. Use `cached` for a costly part repeated on every page (footer, menus, JSON-LD).

## Deprecations

A renamed or removed func, template name or view field keeps working for at least one minor core version. The first use
in a theme logs one warning, for example:

```text
theme "default": "oldName" is deprecated since 0.4.0, use "newName"
```

| Kind | How the old name is kept |
|---|---|
| Func | `Registrar.DeprecatedFunc(old, replacement, since)`: the old func calls the replacement. |
| Template name | `theme.Alias(old, new, since)`: a lookup of the old name (`First`, `include`) finds the new template unless the theme defines the old name itself. |
| View field | An old-name method on the struct. |

Currently deprecated: nothing.
