# Module author notes

What an openholm module must know beyond the `module.Registrar` doc comments.

A library module needs an `ai.md` ([ai-md.md](ai-md.md)).

A module that brings its own admin screens or field widgets ships an admin extension
([admin-extensions.md](admin-extensions.md)).

## Background jobs

A module defines jobs with `r.Job(jobs.Def{...})` in `Register` and adds runs with `r.Enqueue`. Only the server
runs them (`openholm serve`); a CLI command's enqueued run is picked up within 5 s.

- **Names** are `<module>.<job>` (`forms.deliver`); the core's are `core.<job>` (`core.scheduled_publish` runs one due
  scheduled publish or unpublish of an entry, enqueued with `EnqueueAt`). The core sets `Def.Module`.
- **Kinds:** a scheduled job has `Schedule` (`every 15m`, `every 1h`, `daily 03:30`, UTC) and runs at its times; the
  admin's Run now pulls the next run forward. A queued job has none and runs when `Enqueue` adds a run.
- **Enqueue inside the business transaction:** pass the `bun.Tx` of the change that needs the job, so a rollback drops
  the run too and a commit keeps it across restarts. Never run the job's work inside a transaction: on SQLite the
  database has one connection.
- **Jobs must tolerate running twice.** A crash, a stop during a run or a failed status write runs a job again, so
  make it idempotent (check before you send, write with upserts, key files by content).
- **Dedupe:** a non-empty dedupe key keeps one waiting run per (name, key): a second `Enqueue` with the same key while
  one waits is dropped. While one runs, the new run waits and starts after it, never beside it. A run that would be
  retried while a newer run of its key waits is skipped as superseded. Runs of the same job without a key never run at
  once either.
- **Failures** return an error: the run is retried after 30 s, 2 m, 10 m, 1 h and 6 h (a scheduled job no later than
  its next slot), then marked failed (the admin can retry it). A panic is a failure. Each run gets a context with
  `Def.Timeout` (default 10 min); honour it. On stop the server waits 30 s for runs in progress, then gives them back
  to run again (on another copy, or at the next start).
- A queued run of a job the build no longer defines (its module left the build) is marked failed; while a copy of
  Openholm of another release runs on the same database (a rollout), it waits for that copy instead.
- **Limits:** two runs at once per copy; `Heavy` jobs (image encoding) one at a time across all copies, and so are
  the runs of one job without a key and of one (job, key).
- **Several copies** of Openholm on one database share the queue: each run is taken by one copy. When a copy dies, its
  runs are queued again by another one within a minute or two (the run counts as an attempt). A run that needs a file
  only its copy has (an upload in `DataDir`) is enqueued with `r.EnqueueWith(..., jobs.EnqueueOpts{Pinned: true})`:
  on Postgres only that copy runs it, and it fails with "upload again" (its retry is refused) when that copy stops
  first, a restart or deploy included. On SQLite the copies share one data directory and the pin is ignored.
- **Sites:** a run for a site (`siteID` > 0) where the module is off is skipped and marked so; `siteID` 0 is
  installation-wide and always runs.
- History of done and skipped runs is kept 30 days.

## MCP tools

Agents (Claude Code, Codex, OpenCode) reach Openholm at `admin.<domain>/mcp` with a personal access token. Every tool runs
an admin API operation in process, through the same handler as the admin: the guard, the token's rights, validation,
version checks, events and history are the operation's own. A module adds a tool for one of its operations with
`r.MCPTool(module.MCPTool{...})` in `Register`:

```go
r.API(func(api huma.API) {
	adminapi.Register(api, adminapi.Access{SiteMember: true, Token: adminapi.TokenAllowed}, huma.Operation{
		OperationID: "forms-submissions", Method: http.MethodGet, Path: "/sites/{site}/forms/{form}/submissions",
	}, listSubmissions)
})
r.MCPTool(module.MCPTool{
	Name:        "forms_list_submissions",
	Description: "List the submissions of a form, newest first. ...",
	Op:          "forms-submissions",
	Input: json.RawMessage(`{"type": "object", "properties": {
		"site": {"type": "integer"}, "form": {"type": "string"}, "cursor": {"type": "string"}},
		"required": ["site", "form"]}`),
})
```

- **Name:** `<module>_<tool>`, lower-case letters, digits and `_` (`^[a-z][a-z0-9]*_[a-z0-9_]+$`): no dots, the
  Anthropic and OpenAI APIs refuse them, and at most 64 characters, their limit. A core tool's name or a second
  registration is an error.
- **Op** must be an operation the module registered through `adminapi.Register` with `Token` set to `TokenAllowed`,
  `TokenPublish` or `TokenSettings`. An unknown operation, another module's or the core's, or one with `TokenNever`
  stops the start (the check runs once every module registered).
- **Input** is the JSON Schema of the arguments, of type `object` (nil: any object). It is shown to the agent, not
  enforced: the operation validates. Mapping: an argument named like a path parameter fills the path, one named like
  a query parameter the query; the rest go to the query of a GET and into the JSON body of any other method.
- **Description:** one paragraph for an agent: what the tool does, when to use it, its pitfalls (pass the version you
  read, drafts are never live).
- **Results:** the operation's JSON answer as the tool's text; a refusal is a tool error `"<code>: <message>"` with
  its field errors, so the agent sees `conflict`, `validation`, `token_forbidden`.
- **Publishing:** a tool on a `TokenPublish` operation is listed only for a token that may publish. The core's
  `publish`, `unpublish` and `schedule` tools are of this kind.
- **Settings:** a tool on a `TokenSettings` operation is listed only for a token with the settings grant (**May
  change site settings**); for any other token the operation answers 403 `token_forbidden` ("this token may not
  change settings"). Use `TokenSettings` for site setup a module owns (its own settings, redirects, form
  definitions); keep operations that touch a person's inbox, recipients or addresses out of reach of tokens.
- **Module off:** a tool is not listed for a token that reaches no site where the module is on; on a site where it is
  off the operation answers 404 `module_off` as always.
- A token never deletes anything and never touches people, users, roles or tokens. Site settings, menus, the theme,
  modules, hosts and languages are reachable only with the settings grant (`TokenSettings`), and the owner-only and
  installation settings groups stay closed to every token. Give every other operation `TokenNever` and no tool.

## Mail and Telegram

The installation, not a site, owns the outgoing channels. `r.Mailer()` and `r.Telegram()` (`notify.Mailer`,
`notify.Telegram`) are never nil; `Configured()` says whether the owner set them up and `Send` answers
`notify.ErrNotConfigured` when not. Check `Configured()` before you promise a message to a person.

Settings (env wins over the YAML file, keys under `smtp:` and `telegram_token:`):

| Env | YAML | Meaning |
| --- | --- | --- |
| `OPENHOLM_SMTP_HOST` | `smtp.host` | mail server; mail is configured when host and from are both set |
| `OPENHOLM_SMTP_PORT` | `smtp.port` | default `587` (STARTTLS); `465` starts with TLS |
| `OPENHOLM_SMTP_USER` | `smtp.user` | sign-in name; empty means no sign-in |
| `OPENHOLM_SMTP_PASSWORD` | `smtp.password` | sign-in password |
| `OPENHOLM_SMTP_FROM` | `smtp.from` | sender, `site@example.com` or `Name <site@example.com>` |
| `OPENHOLM_TELEGRAM_BOT_TOKEN` | `telegram_token` | bot token; Telegram is configured when it is set |

- **Mail** is plain UTF-8 text (`Mail{To, ReplyTo, Subject, Text}`; the subject is RFC 2047-encoded). STARTTLS is used
  whenever the server offers it; the password is sent only over TLS (a server without TLS and a user set is an error).
  One `Send` takes at most 10 s. A line break in an address is refused.
- **Telegram** posts `sendMessage` with web previews off to the chat id you pass. One `Send` takes at most 10 s.
- Errors are short and never hold the password or the bot token. Do not put visitor data into them either. A
  transport error may name the recipient (a mail server refusing an address, a Telegram chat id): those are set by
  the owner, so such an error is fine to show in the admin and to keep as a delivery's last error.
- `openholm mail test <address>` sends a test mail and prints `sent to <address>`, or the error with exit code 1.

## Media addresses

`r.Media()` (`module.MediaLookup`) resolves files for a page. With storage `s3` and a public URL, the URLs it gives on
published pages (`MediaInfo.URL`, `MediaVariant.URL` of `Src` and `Sizes`) may be absolute and cross-origin:
`https://media.example.com/openholm/3/v/…`. An original is public as soon as the storage is `s3` with a public URL; a
variant only once it is recorded as uploaded, so one srcset may mix both kinds. Everything else is `/_media/…` on the
site's hosts, and so is every URL in a draft preview and, whatever the storage, in the admin API and MCP. So:

- Print a URL as it is: never put an origin or a path before it, never build a `/_media/…` address by hand, never take
  one apart. Where an absolute address is needed (JSON-LD, `og:image`), add the site's origin only to a URL that does
  not start with `https://` or `http://`.
- Resolve per request and do not store the result: an address changes when the file is replaced or restored, or when
  its variants are uploaded, and the pages tagged `media:<pid>` (every call of the lookup tags its page) are dropped
  then.
- A file of the site is never an external link: an inline `mediaref` has `External` false, also on the media host.

Settings (env wins over the YAML file):

| Env | YAML | Meaning |
| --- | --- | --- |
| `OPENHOLM_STORAGE` | `storage` | `local` (default: originals in `<data dir>/media`) or `s3` |
| `OPENHOLM_S3_ENDPOINT` | `s3.endpoint` | `https://host` or `http://host:port`; no scheme means https |
| `OPENHOLM_S3_BUCKET` | `s3.bucket` | bucket name |
| `OPENHOLM_S3_REGION` | `s3.region` | region (`auto` for Cloudflare R2) |
| `OPENHOLM_S3_ACCESS_KEY`, `OPENHOLM_S3_SECRET_KEY` | `s3.access_key`, `s3.secret_key` | credentials |
| `OPENHOLM_S3_PREFIX` | `s3.prefix` | put before every key (`openholm/`); nothing outside it is listed, read or changed |
| `OPENHOLM_S3_PATH_STYLE` | `s3.path_style` | `true`: the bucket is in the path, not in the host name |
| `OPENHOLM_S3_PUBLIC_URL` | `s3.public_url` | the http(s) origin that serves the bucket's root to browsers (`https://media.example.com`, no path); empty: the core serves all media. Ignored, with a warning, with storage `local` |

With a public URL the bucket is readable by anyone who knows a key. `openholm storage test` checks the settings.

## Media writer

`r.MediaWriter()` (`module.MediaWriter`) is the write side of the library, for a module that moves files in or out
(import, export). Read-only lookups stay with `r.Media()`.

- `Upload(ctx, siteID, name, body, by)` stores `body` as a new file of the site, through the checks of the admin's upload:
  the type comes from the bytes, JPEG/PNG/WebP lose their metadata, SVG is sanitised, and the limits apply
  (`media.ErrTooLarge` over 32 MB, `media.ErrTooManyPixels`, `media.ErrUnsupported`). When the site already has the same
  bytes among its live files nothing is stored: `dup` is true and `pid` is the existing file's.
- `FromURL(ctx, siteID, rawURL, by)` fetches an https address and uploads the bytes as `Upload` does. The policy is the
  admin's "From URL": public addresses only, also after redirects (`media.ErrURLRefused` for a refused address,
  `media.ErrURLFailed` for a network failure, an answer other than 200 or a body that breaks off), at most 10 seconds,
  at most 32 MB. The file is named by the last segment of the final address and credited with the host in every
  language of the site.
- `Open(ctx, siteID, pid)` reads the original, whether the storage is the local disk or the bucket; `name` is the
  display name. Close `body`. An unknown pid, a trashed file and another site's file are `media.ErrNotFound`.
- Both uploads publish `media.uploaded` for a new file (so its variants are queued) and not for a duplicate. `by` is
  the uploader's user id, 0 for none. A module may call these without a signed-in user, so it checks its own caller's
  permission (for example `media.upload`) first.

## People

`r.People()` (`module.People`) is a read-only lookup of accounts and their access to a site. It asks the same
Authorizer as the admin, so a custom one applies.

- `Person(ctx, id)` gives the account (name, e-mail, disabled); `ok` is false for an unknown id.
- `Members(ctx, siteID, perm)` lists, by id, who holds `perm` on the site: members with a role that grants it, and every
  owner. Each has `Locales`, the languages the person is limited to there (nil: all), and `Role`, the name of their
  role on the site ("Owner" for an owner, even one with a role row there).
- `Locales(ctx, userID, siteID)` is that limit alone; nil for all languages, for an owner and for someone without a role.
- `Can(ctx, userID, siteID, perm)` is the Authorizer's answer; false for an unknown id.

A limited person may change entries only in their languages (the admin answers 403 `locale_scope`); a module that
writes entries for someone else checks `Locales` itself.

## Request context

The site middleware puts the request in the context of every site request: `module.RequestFrom(ctx)` gives it back
(the query, the host, the language-free path) to code that only has a context, like a block's prepare step. It is
nil outside a site request (a command, a job, the admin API). Use it to read, never to answer.

## Data directory

`r.DataDir()` is the installation's data directory (`OPENHOLM_DATA_DIR`). A module that needs a file of its own keeps it
at the root named after the module; `cache/`, `media/` and `backups/` belong to the core. Data belongs in the
database: a file here is not in the database backups, and not shared by the copies of Openholm on one database.

## Secret keys

`r.Secret("forms.key")` returns an installation secret (32 bytes; the name is `<module>.<what>`). It is created once
in the database (`core_secrets`), so every copy of Openholm on that database signs with the same key. A file of that name
at the root of the data directory, which older releases kept, is imported the first time and stays on disk. The
database is migrated after `Register` and `Ready` have run: call `Secret` from a request, a job or a command, and keep
the key for later (forms reads it on first use). Anyone with access to the database can read the keys.

## Two databases

Openholm runs on SQLite and on PostgreSQL, so a module's SQL must work on both:

- **Migrations** live in two directories of the module's FS, `sqlite/` and `postgres/`, goose files with the same
  versions. A module that had SQLite files before PostgreSQL starts its `postgres/` directory with a baseline: one file,
  numbered as the last SQLite file, that creates the whole schema of all of them (types: `BIGINT GENERATED BY DEFAULT
  AS IDENTITY` ids, `BOOLEAN` flags, `TEXT COLLATE "C"`, foreign keys `DEFERRABLE INITIALLY IMMEDIATE`). From then on
  every new version has a file in both. A parity test runs `migrate.CheckParity(FS)` (see
  `forms/migrations/parity_test.go`): it checks the versions, and that a file starts with `-- openholm:contract` in both
  directories or in neither.
- **Booleans:** pass Go `bool` arguments and compare with `TRUE`/`FALSE`, never `1`/`0`.
- **New ids:** `INSERT … RETURNING id`, not `LastInsertId`. A row written with an explicit id needs
  `db.SyncIdentity` before the next insert takes one from the sequence.
- **Upserts:** `ON CONFLICT (cols) DO NOTHING` or `DO UPDATE`, not `INSERT OR IGNORE`/`REPLACE`.
- **Errors:** `db.IsUnique(err, column or index)` and `db.IsForeignKey(err)`, not the driver's codes or messages.
- **Case-insensitive matches:** `lower(col) = ?` (or `LIKE`) with the term lowered in Go the ASCII way (as media's
  `asciiLower`), not `COLLATE NOCASE`.
- **No limit** is no `LIMIT` clause: PostgreSQL refuses SQLite's `LIMIT -1`.
- **Dialect helpers** in package `db` for what the two spell apart: `StringAgg`, `JSONField`, `JSONPath`,
  `JSONArrayElements`; `db.DialectOf(conn)` for the rest.
- **Sort order:** text columns are `COLLATE "C"` on PostgreSQL, so `ORDER BY` sorts bytes as SQLite does.
- **Caches and events:** never call `Publish` or a store's `Invalidate` inside a transaction. On SQLite the one
  connection is taken by it, and the other copies learn of a change from a row written after the commit.

Run `make test-pg` beside `make test`: the same tests on a fresh PostgreSQL schema each.

## Migrations: expand, then contract

During a rollout two releases serve from one database, the older on the newer schema. So a release's migrations
only expand: new tables, nullable or defaulted columns. Dropping or renaming what the previous release reads comes one
release later, in a file whose first line is `-- openholm:contract` (before `-- +goose Up`). An older build refuses to start
on a schema with a contract migration above its own, and `openholm migrate` (or the start of `openholm serve`) refuses to apply
one while a copy of an older release runs, naming it (`--force` overrides). Installations upgrade through every release
that has a contract migration, or stop the old copies first.

## Locks across copies

A process mutex orders read-then-write work inside one copy of Openholm only. Work that reads the database and then
writes from what it read (a tree's places, an index rebuilt from entries) also takes a row lock, named
`<module>.<what>:<site>` (`taxonomy.tree:12`), and keeps the mutex as the fast path:

- `db.Lock(ctx, tx, name)` inside the transaction, first, before its reads. The lock is transaction-scoped: it ends
  with the commit or rollback. On SQLite it takes the database's write lock.
- `db.Hold(ctx, r.DB(), name, f)` when the work is not one transaction (it reads through other modules, or publishes
  events, which never run inside a transaction). On PostgreSQL the lock is held in a transaction of its own while `f`
  runs; on SQLite `f` runs at once, ordered by the mutex. It needs a pool of at least 4 connections, which
  `OPENHOLM_DATABASE_MAX_CONNS` enforces on PostgreSQL.
- `db.LockKeys(ctx, tx, names...)` for names without bound (keys an outsider picks, like the sign-in throttle's
  addresses): no row per name; advisory locks of the transaction on PostgreSQL.

## Deleted sites

`openholm site delete --site S [--yes]` (with the server stopped; it takes a backup first on SQLite, none on PostgreSQL) deletes, in one transaction,
every row whose `site_id` is the site's in every table that has a `site_id` column (a module's tables included, found
by the column, not by a foreign key), then the `core_sites` row, which cascades to the rest. So give each table of
per-site rows a `site_id` column, or hang its rows on such a row with `ON DELETE CASCADE` (as `forms_deliveries` on
`forms_submissions`). A key to `core_sites` without a cascade is fine. A table pointing at a site through a column of
another name, without a cascade, fails the delete at commit and nothing is deleted. Files a module keeps in the data
directory are not touched, and no event is published: the server is not running.

## Admin menu sections

`r.AdminMenu` items, `r.Collection` types (`Section`) and `r.Settings` groups (`Section`) name a section by its
`module.Section*` constant; an unknown one is a registration error. The sections belong to an area of the admin:

- main: `SectionContent` (`content`), `SectionMedia` (`media`), `SectionMessages` (`messages`, shown as Inbox)
- site settings: `SectionSiteGeneral` (`site.general`), `SectionSiteLook` (`site.look`), `SectionSiteSearch`
  (`site.search`), `SectionSiteAccess` (`site.access`)
- workspace: `SectionWorkspace` (`workspace`)

Items sort by `Order` within their section. A settings group with no `Section` goes to `site.general` (a site group) or
`workspace` (an installation group); its `Order` is the item's. The old `settings` section no longer exists.

A settings group checks its value with its JSON Schema. What a schema cannot say (unique keys in a list, a date after
another) goes in `SettingsGroup.Check`, `func(v map[string]any) []module.FieldError`: it runs on every save after the
schema passed (admin, MCP and CLI), and its errors refuse the save field by field (`Pointer` "/locations/1/key").
Numbers in `v` are `json.Number`.

Two form widgets fit settings that hold days and dates: a list of short enum strings with `"x-openholm-widget":
"checks"` shows one toggle per value (labels from the list's `x-openholm-enum-labels`) and stores the chosen values in
enum order; a string with `"format": "date"` is the browser's date input, `YYYY-MM-DD` (give it the pattern
`^$|^\d{4}-\d{2}-\d{2}$` too: the server checks patterns, not formats). Clearing a field drops it from the value, so
its default applies.

Each main section with items is one entry of the admin's icon rail; Settings opens the site and workspace sections.
The Content section's panel has groups: `MenuItem.Group` and `CollectionDef.Group` take `module.GroupTypes`
(`types`), `module.GroupWorkflow` (`workflow`), `module.GroupFooter` (`footer`, pinned to the panel's bottom) or a group
a module declares with `r.PanelGroup(module.PanelGroup{ID: "blog", Label: "Blog", Order: 15})`. A content item that
names no group is in `types`; the manifest gives each content item its `group`, and the content section's `groups` lists
the declared groups that hold an item the person sees (by `Order`, then id). The admin shows them, headed by `Label`,
between Types and Workflow, every item one level. A group id is the module's name or `<module>_<name>` (lower case,
digits, `_`); `types`, `workflow` and `footer` are reserved. An item may name a group a later module declares (taxonomy
registers blog's vocabularies before blog declares `blog`): the check runs after every module registered. Groups exist
in `content` only: a group in another section, or an unknown one, is a registration error (core 0.7.5; menu nesting by
`Parent` is gone).

`CollectionDef.Icon` and `MenuItem.Icon` name the item's panel icon, one of `module.ItemIcons` (`file`, `newspaper`,
`package`, `folder-tree`, `tag`, `user`, `box`; lucide FileText, Newspaper, Package, FolderTree, Tag, UserRound, Box); empty shows
the group's own icon (a document in Types and module groups). An unknown name is a registration error.

A `r.Collection` type's item opens `/c/<type>` unless `CollectionDef.Route` names another admin route.
`CollectionDef.Kind` is a free tag the admin gets in the manifest (`collections.<type>.kind`) to pick a screen
(`taxonomy` for vocabularies, `global` for the global blocks of the `globals` module); empty is a generic type.

A block schema with `module.BlockSchema.Kind` `module.BlockKindGlobal` ("global") places a global block (the `globals`
module defines the only one, type `global`, data `{doc}`): the manifest offers it whatever the theme's `supports`, with
`kind: "global"`, and the editor leaves it out of the "/" menu's Blocks list (it comes from the Patterns tab). A
collection's `Delete` or `DeleteDocument` may refuse with `module.InUseError{Uses}`: the API answers 409 `in_use` with
`pages`, the entries that use the document, as the caller may see them (an entry of a type the caller cannot open keeps
only its type, language and draft/live marks). A module operation lists uses the same way with `adminapi.DocUses`; `adminapi.CanEditBlocks` tells whether the caller edits
some type with blocks (the globals module opens its list to page editors with it).

The editor reads three more things of a type from the manifest. `collections.<type>.preview` is whether
`CollectionDef.Preview` is set: without one the editor offers no Split, Preview or preview link. `hasBlocks` is whether
`CollectionDef.Blocks` is set: without it the entries are fields only, the editor shows no block canvas and sends no
blocks. `addressBase` and each entry's `address` (list, get and trash rows) come from the collection when it
implements `module.Addresser` (content's collections do, by the type's `Path`, or its `AdminPaths` for an address that
needs a lookup): the entry's public path by its draft slug, with the language prefix the site uses (`/uk/blog/hello`),
and the start of a new entry's (`/blog/`). The admin shows these addresses; a type without an Addresser shows none.

The editor edits the title as the canvas heading and one string field as the lead line under it: the top-level string
field marked `"x-openholm-widget": "lead"` (blog's post `summary`), else `description` when the schema has a
string one (pages). A marked field may name its placeholder and tooltip as admin string keys, `"x-openholm-placeholder"`
and `"x-openholm-help"` (else its label shows); the side panel leaves it out.

## Fields that depend on another field

A property of a block, a content type or a settings group may show only while a sibling (a property of the same object)
has a certain value:

```json
"kind":  {"type": "string", "enum": ["image", "video"], "default": "image"},
"url":   {"type": "string", "x-openholm-visible-when": {"field": "kind", "equals": "video"}},
"ratio": {"type": "string", "x-openholm-visible-when": {"field": "kind", "in": ["image", "video"]}},
"note":  {"type": "string", "x-openholm-visible-when": {"field": "url"}}
```

- `{"field": …}` alone holds while the sibling is set: not absent, `null`, `false`, `0`, `""`, an empty list or an object
  of only such values.
- An absent sibling counts as its `default`. A hidden sibling hides the fields that depend on it.
- It works at the top level, in nested objects, in the rows of a list and behind a local `$ref`; not inside `allOf`,
  `anyOf`, `oneOf`, `if`/`then`/`else` and the like, where a condition is refused.
- While hidden, the field is not in the form and nothing about it stops a save or a publish: neither `required` nor a
  picture without alt text. The server applies the same rule (`formschema`).
- A build does not start with a condition that names an unknown field or the field itself, makes a cycle, or asks for a
  value the sibling's `enum` lacks. `theme check` reports the same for a theme's blocks.
- The title, the lead and `seo` are edited outside the form: a condition on them does not hide them there, and a field
  should not depend on a lead that has a `default` or a condition.
- **The value of a hidden field is kept and still reaches the template.** A template checks the controlling field, not
  the hidden one (`{{ if eq .kind "video" }}`), and a required field that is hidden may be absent. A field nobody touched
  is absent too: the template gets no `default`, so write the default case as the `else`.
- Hidden text marked `x-openholm-text` still counts in the generated summaries, the word count and the reading time.

## Texts for one theme

A block of a module may hold a text of its own for single themes, beside its data:

```json
{"id": "k3v9x2ab", "type": "showcase",
 "data": {"eyebrow": "Products I build", "title": "Software that ships"},
 "themes": {"<theme id>": {"eyebrow": "$ whoami"}}}
```

- A field takes such a text when it is a top-level property of the block's data schema with `"type": "string"` and
  `"x-openholm-text": true` or `"x-openholm-theme-text": true`. Use the second for a short line that must not count in
  summaries, generated descriptions and reading times (an eyebrow).
- The blocks module puts the texts of the rendered theme over the common ones before media, field marks and `Prepare`.
  Code that reads stored blocks sees the common text.
- A theme's own block type and a reference to a global block take none; the blocks inside a global block do.
- A write that leaves `themes` out keeps the stored ones (same block id and type); `{}` or `null` removes them. An
  empty text stands for the common one and is not stored.
- A text is checked like the common value. An error stops a publish when the theme is the site's current one or in its
  theme test, and the block and field show there; else it is a warning.

## Permission check in an API handler

`adminapi.Can(ctx, perm)` tells whether the signed-in user of the request holds `perm` on the site of the request, for
an operation registered with `Access{SiteMember: true}` or `SitePerm` (the site comes from `{site}`). It is false with
no user, no site, an empty `perm`, or an access token that does not reach the site. A token never has more than its
user's rights, and less by its class: a `*.publish` permission needs a token that may publish, the settings, menus,
themes and modules permissions one that may change settings, and `users.manage`, `roles.*` and any `*.delete`
(deleting and the trash stay in the browser) are never a token's. The error is a failed lookup: answer 500.

## Admin links

`r.AdminURL("/inbox?m=7")` is the absolute address of a path on the admin host (`https://admin.example.com/inbox?m=7`;
`http` for a dev host), for a link in a mail or a Telegram message to the owner. It is `""` when the installation has
no admin host: leave the link out then.

## Public strings

`r.PublicStrings(fsys)` ships the module's texts for public pages: `<locale>.json` files at the root (`en.json`,
`uk.json`), flat objects whose keys start with `<module>.` (`forms.send`); a value is a string or, as in a theme's
i18n, a plural object keyed by CLDR category (`{"one": "{{.Count}} file", "other": "{{.Count}} files"}`). `module.Text(ctx, key[, count])` resolves
one for the request site and language: the theme's `i18n/<locale>.json`, then the modules' strings in that language,
then both in the site's default language, then the key. `.T` in templates uses the same chain, so a theme overrides a
module string by defining the same key. With a count it gives what `{{ .T key count }}` does: the plural form for
the count (the theme's or the module's) and `{{.Count}}` replaced (`module.Text(ctx, "blog.minutes", 3)`). Ship at least `en`; outside a site request
`Text` gives the key.

## Re-render

`r.Rerender(w, r, path, status, state)` answers with the public page at `path` (as the visitor sees it, language
prefix and query included: `/uk/contacts?x=1`), as a GET through the public routes would, but with `status` and
`Cache-Control: no-store`; the render cache is neither read nor filled. The page's code reads `state` with
`module.RerenderState(ctx)` (nil on an ordinary request): a POST handler passes the visitor's values and errors and the
form block shows them. It returns false and writes nothing when no page answers `path` with 200 (unknown, a redirect,
an address of another host or under `/_`) and when called from a page that is itself being re-rendered; answer 400
then.

## Menu badges

`r.Badge(itemID, f)` puts a count on one of the module's admin menu items (`r.AdminMenu`). The manifest asks
`f(ctx, siteID, userID)` for every person and site that see the item (never for a site where the module is off) and
shows the count when it is above 0, with the label `<module>.badge.<itemID>` from the module's admin strings
(`r.Strings`) and the route `f` returns (the item's own when empty). Keep `f` cheap: it runs on every manifest load.

## Job labels

The Background jobs screen names job `<module>.<job>` with the module's admin string `<module>.job.<job>`
(`forms.job.notify` for `forms.notify`), else shows the name itself.

## Collections and the trash

A delete in the admin moves entries to the trash; nothing is erased at once. A `module.Collection` implements:

- `Delete(ctx, site, id, version, by)` moves one language entry to the trash and returns its trash id (the restore
  handle); `DeleteDocument` moves every language of the document under one trash id and returns the entries moved.
  A trashed entry is off every read of the collection at once (lists, `Get`, public pages, old addresses, sitemap,
  hreflang, menus); its address and its language are free for another entry.
- `Trash(ctx, site)` lists the site's trash rows (`module.TrashedDoc`), newest first, each entry with its real
  address and what it was before (`published`, `changed`, `draft`).
- `RestoreTrash(ctx, site, trashID, slugs, by)` brings a row back whole as drafts, nothing live, or not at all: an
  address or a language taken meanwhile is a `*module.RestoreConflictError` (with a proposed free address per taken
  one) and nothing is written; `slugs` gives entries new addresses.
- `PurgeTrash(ctx, site, trashID)` erases a row for good, with its history; `PurgeTrashBefore(ctx, cutoff)` erases
  this type's rows older than cutoff on every site. The core's daily job `core.content_trash_purge` (04:15 UTC)
  calls it on every collection with now minus `module.TrashDays` (30).

The core announces `content.trashed` for each entry moved to the trash (caches drop it as on `content.unpublished`;
the media index keeps its uses, as it may come back), `content.saved` for each entry restored and `content.deleted`
for each entry erased.

## Events and the fragment cache

The cached template fragments (`cached`) are dropped by the core events that change public output (`content.published`,
`content.unpublished`, `content.trashed`, `content.deleted`, `menus.changed`, `settings.changed`, `site.changed`, `theme.switched`,
`module.enabled`, `module.disabled`, `media.replaced`, `media.updated`, `media.deleted`). A module's own events
(`forms.submitted`) drop nothing: a module whose change shows on public pages publishes the core event that says so.

### Module data in cached pages

Pages that show data the content store does not hold (GitHub releases, a feed) tag themselves with the data's key:
`rendercache.Tag(ctx, "releases:app")` in the handler or block that reads it. When the data changes, the module
publishes

```go
r.Publish(ctx, events.Event{Name: events.CacheDrop, SiteID: id, Tag: "releases:app"})
```

and the core drops the site's cached pages that carry the tag (and, as `Cache.Drop` does, the site's untagged
ones), and every cached fragment. `SiteID` 0 drops the tag on every site. An event carries one tag (`events.Event`
stays comparable); a module that changed several things publishes one event per tag. An event without `Tag` drops
nothing and is logged once at warn. Pick tag names that cannot meet the core's (`doc:`, `type:`, `menus`, `media:`).

## Block icons and slash groups

A block type may name its icon (`blocks.Def.Icon`, or `"icon"` next to `"label"` in a theme's
`blocks/<type>.schema.json`), one of `module.BlockIcons` (lucide names such as `panel-top`, `layout-grid`,
`chart-column`), and its group in the editor's "/" menu (`Group`, `"group"`): `text`, `media` or `sections`; empty
means `sections`. The editor shows the icon on the block's card and in the menu; a type without one gets a generic
box. The blocks module (0.2.9 and later) refuses any other name when the type is defined, so a typo stops the start.

## Block prepare steps

A block type the module defines through the blocks module (0.2.3 and later) may set `blocks.Def.Prepare`: it gets the
request's context and the stored data and returns what the template sees as `.Data`. It is where a block reads the
request (`module.RequestFrom`), marks the page `rendercache.NoStore` (a form) and resolves `module.Text`. An error
fails the page. In a draft preview each non-empty object of the data also holds the reserved key of its field mark
([theme-guide.md](theme-guide.md#fields-in-the-preview)): read fields by name, and keep the stored objects when you build
new lists from them, so a click still finds their fields.
