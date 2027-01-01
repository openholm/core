package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"openholm.com/core/adminapi"
	"openholm.com/core/module"
)

// tool is a tool of the server: its listing and what a call runs.
type tool struct {
	name, desc string
	input      string // JSON Schema of the arguments, an object
	publish    bool   // listed only for a token that may publish
	settings   bool   // listed only for a token with the settings grant
	module     string // the module of a module's tool; "" for the core's
	hint       string // added to a conflict error
	run        func(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult
}

// env is what a tool call runs with.
type env struct {
	d      *dispatcher
	c      caller
	origin string // the admin origin, for upload_media_command
	hint   string // the tool's conflict hint
}

// Conflict hints: what an agent does when its version is stale.
const (
	entryHint   = "Read the entry again with get_entry and redo your change on the new version."
	mediaHint   = "Read the file again with list_media and redo your change with its new updatedAt."
	genericHint = "Read it again and redo your change on what is there now."
)

// instructions are the server's instructions for the agent.
const instructions = "Openholm is the content management system of the user's websites. Start with list_sites, then " +
	"search or list_content_types and get_schema. Content you create or change is a draft that readers never see " +
	"until it is published; always pass the version you read. Use translate for another language of an entry, " +
	"upload_media_from_url for images on the web, upload_media_command for local files and audit_site to check a site " +
	"for SEO warnings, missing alt text, broken internal links and outdated translations before publishing."

// settingsInstructions is added for a token with the settings grant: its tools skip the draft step.
const settingsInstructions = " The settings, menu, theme, module, host, language, redirect and form tools act on the live site at once, " +
	"with no draft: use them only when the person asked for the change."

// instructionsFor is the server's instructions for c's token.
func instructionsFor(c caller) string {
	if c.token.MaySettings {
		return instructions + settingsInstructions
	}
	return instructions
}

// Arguments shared by several tools.
const (
	siteArg    = `"site": {"type": "integer", "description": "Site id, from list_sites"}`
	typeArg    = `"type": {"type": "string", "description": "Content type id, like pages.page, from list_content_types"}`
	idArg      = `"id": {"type": "string", "description": "Entry id: one language of a document, from search or get_entry"}`
	versionArg = `"version": {"type": "string", "description": "The entry's version from your last get_entry or save"}`
	slugArg    = `"slug": {"type": "string", "description": "The address of the entry on the site, like about or team/jobs"}`
	fieldsArg  = `"fields": {"type": "object", "description": "The entry's fields, as get_schema describes them"}`
	blocksArg  = `"blocks": {"type": "array", "items": {"type": "object"}, "description": "The entry's blocks, [{id, type, data}]: ` +
		`types and data as get_schema lists them; a new block may leave out its id, keep the ids of the others"}`
)

// object is the schema of an object with props, required naming the required ones.
func object(required []string, props ...string) string {
	req, _ := json.Marshal(required)
	if required == nil {
		req = []byte("[]")
	}
	return `{"type": "object", "properties": {` + strings.Join(props, ", ") + `}, "required": ` + string(req) + `}`
}

// coreTools are the core's tools, in listing order.
var coreTools = []tool{
	{
		name: "list_sites",
		desc: "List the sites this token can reach: id, name, primary host, default language, languages and url_mode (prefixed: every language, the default too, has a prefix in addresses, so a hand-made link is /en/about; unprefixed: only the other languages, /about and /uk/about). " +
			"Start here: the other tools take the site id.",
		input: object(nil), run: listSites,
	},
	{
		name: "list_content_types",
		desc: "List the content types of a site (pages, posts and others) with what you may do with each: create, " +
			"edit, publish. Use the type id with get_schema, search and create_draft.",
		input: object([]string{"site"}, siteArg), run: listContentTypes,
	},
	{
		name: "get_schema",
		desc: "Get one content type of a site: the JSON Schema of its fields and the blocks its entries may hold, each " +
			"with the JSON Schema of its data, and its title field. Read it before create_draft or update_draft: fields " +
			"and blocks must match it. A media field holds a file of the library by its pid, as the schema says. Fields, " +
			"block types and block fields the site's theme does not use are left out; a save keeps their stored values. A " +
			"block text field marked x-openholm-text or x-openholm-theme-text can differ per theme (a block's themes).",
		input: object([]string{"site", "type"}, siteArg, typeArg), run: getSchema,
	},
	{
		name: "list_blocks",
		desc: "List the block types available on a site (the modules' the theme renders and the theme's own) with the JSON " +
			"Schema of their data and the content types that take each.",
		input: object([]string{"site"}, siteArg), run: listBlocks,
	},
	{
		name: "list_patterns",
		desc: "List the site theme's block patterns: ready sets of blocks (id, label, description, blocks as [{type, data}]) and " +
			"the content types that can hold each. To use one, copy its blocks into an entry's blocks with update_draft; " +
			"they become ordinary blocks of the entry.",
		input: object([]string{"site"}, siteArg), run: listPatterns,
	},
	{
		name: "search",
		desc: "Find entries whose title or slug contains q, ignoring case, in one content type or all of a site, in one " +
			"language or all. Returns type, id, language, slug, title and status of each; read one with get_entry. The " +
			"text of fields and blocks is not searched.",
		input: object([]string{"site", "q"}, siteArg,
			`"q": {"type": "string", "description": "Text the title or the slug contains"}`,
			`"type": {"type": "string", "description": "Only this content type; all when left out"}`,
			`"locale": {"type": "string", "description": "Only this language, like en; all of the site's when left out"}`),
		run: search,
	},
	{
		name: "audit_site",
		desc: "Read-only audit of a site before launch or after a migration: finds SEO warnings (missing description, long " +
			"title, missing social image), missing alt text, deleted media files (including inline mediaref links), broken " +
			"internal links (docref spans, reference fields, global blocks and menu page items pointing to missing or " +
			"unpublished targets), schema errors, theme warnings and outdated translations. Reuses the publish checklist " +
			"rules and changes nothing. scope picks draft (default, use after a transfer import), live (published copies " +
			"only) or both (draft plus live when they differ). Respects your token's site, collection and language limits. " +
			"Returns site-wide summary counts and a paged list of findings (default limit 50, max 200); pass offset while " +
			"hasMore is true, and filter with type, locale or kind.",
		input: object([]string{"site"}, siteArg,
			`"scope": {"type": "string", "enum": ["draft", "live", "both"], "description": "Which copy to audit: draft (default), live, or both"}`,
			`"type": {"type": "string", "description": "Only audit this content type (e.g. pages.page); skips menu checks"}`,
			`"locale": {"type": "string", "description": "Only audit this language of the site (e.g. uk); all allowed languages when left out"}`,
			`"kind": {"type": "string", "enum": ["seo", "missing_alt", "deleted_file", "broken_link", "outdated_translation", "schema", "theme", "warning"], "description": "Only return findings of this kind; summary still counts all kinds"}`,
			`"offset": {"type": "integer", "minimum": 0, "description": "Skip this many matching findings (default 0)"}`,
			`"limit": {"type": "integer", "minimum": 1, "maximum": 200, "description": "Findings per page (default 50, max 200)"}`),
		run: passthrough("site-audit"),
	},
	{
		name: "get_entry",
		desc: "Read one entry: its draft (slug, fields, blocks), its live copy (live: null when not published), status, " +
			"issues, version and the languages of its document. Pass version to update_draft. The draft is not what " +
			"readers see: live is.",
		input: object([]string{"site", "type", "id"}, siteArg, typeArg, idArg),
		hint:  entryHint, run: passthrough("entries-get"),
	},
	{
		name: "create_draft",
		desc: "Create an entry as a draft in the site's default language (or locale). A draft is never live: readers " +
			"see it only once it is published. Fields and blocks follow get_schema; problems do not stop the save and are " +
			"listed in issues. For another language of an existing entry use translate, not create_draft. Put images " +
			"in the library first (upload_media_from_url, or upload_media_command for a local file).",
		input: object([]string{"site", "type", "slug"}, siteArg, typeArg, slugArg, fieldsArg, blocksArg,
			`"locale": {"type": "string", "description": "The site's default language when left out; other languages come from translate"}`),
		hint: entryHint, run: passthrough("entries-create"),
	},
	{
		name: "update_draft",
		desc: "Replace an entry's draft: slug, fields and blocks at once, so send all of them, not only what changes. " +
			"Pass the version from your last get_entry or save; when someone saved in between the call fails with " +
			"conflict: read the entry again with get_entry and redo your change. A published entry stays live as it " +
			"was until its draft is published. A block may hold themes: texts for one theme. Leave the key out to keep " +
			"them, send {} to remove them.",
		input: object([]string{"site", "type", "id", "slug", "version"}, siteArg, typeArg, idArg, slugArg, fieldsArg,
			blocksArg, versionArg),
		hint: entryHint, run: passthrough("entries-update"),
	},
	{
		name: "translate",
		desc: "Add another language of an entry's document as a new draft: mode copy (the default) starts from the " +
			"entry's live copy (its draft when never published), empty starts blank. Then write the translated texts " +
			"with update_draft on the new entry. locale must be a language of the site (list_sites).",
		input: object([]string{"site", "type", "id", "locale"}, siteArg, typeArg,
			`"id": {"type": "string", "description": "The entry to translate from"}`,
			`"locale": {"type": "string", "description": "The new language, like uk"}`,
			`"mode": {"type": "string", "enum": ["copy", "empty"], "description": "copy (default) or empty"}`),
		hint: entryHint, run: translate,
	},
	{
		name: "preview_link",
		desc: "Get a share link showing an entry's current draft on the site with its real theme, for a person to " +
			"review before it is published. Anyone holding the link sees the draft until it expires.",
		input: object([]string{"site", "type", "id"}, siteArg, typeArg, idArg,
			`"ttl": {"type": "string", "enum": ["24h", "72h", "168h"], "description": "How long the link works; 24h when left out"}`,
			`"showContact": {"type": "boolean", "description": "Show your name and email on the page; true when left out"}`),
		hint: entryHint, run: previewLink,
	},
	{
		name: "list_media",
		desc: "Find files in a site's media library by words in their name or alt text, kind or folder, newest first. " +
			"Reuse a file before uploading it again. A page holds 50; pass next as cursor for more.",
		input: object([]string{"site"}, siteArg,
			`"q": {"type": "string", "description": "Words in the file name or an alt text"}`,
			`"kind": {"type": "string", "enum": ["image", "gif", "svg", "pdf", "video"]}`,
			`"folder": {"type": "string", "description": "A folder id, or none for files in no folder"}`,
			`"cursor": {"type": "string", "description": "next of the previous page"}`),
		hint: mediaHint, run: passthrough("media-list"),
	},
	{
		name: "upload_media_from_url",
		desc: "Copy a file from a public https address into a site's media library and return it (its pid). The way " +
			"for images on the web; for a local file use upload_media_command. When the library has the same bytes " +
			"already the call fails with duplicate and names that file: use it.",
		input: object([]string{"site", "url"}, siteArg,
			`"url": {"type": "string", "description": "An https address on the public internet"}`),
		hint: mediaHint, run: passthrough("media-from-url"),
	},
	{
		name: "upload_media_command",
		desc: "For a local file: returns a curl command that uploads it into a site's media library. Run it in your " +
			"shell; it reads the token from the OPENHOLM_TOKEN environment variable, so no secret is in the command. It " +
			"prints the new file as JSON (its pid).",
		input: object([]string{"site", "path"}, siteArg,
			`"path": {"type": "string", "description": "The file's path on your machine"}`),
		run: uploadCommand,
	},
	{
		name: "update_media",
		desc: "Set a file's default alt text per language and its focal point (x and y from 0 to 1, where crops keep " +
			"it in view). Pass updatedAt as read from list_media or the upload; a newer change fails with conflict. A " +
			"new default alt fills the uses that have none. Nothing else of a file can be changed with a token.",
		input: object([]string{"site", "pid", "updatedAt"}, siteArg,
			`"pid": {"type": "string", "description": "The file's pid"}`,
			`"updatedAt": {"type": "string", "description": "The file's updatedAt as read"}`,
			`"alt": {"type": "object", "additionalProperties": {"type": "string"}, "description": "Alt text by language, like {\"en\": \"A red bike\"}"}`,
			`"focal": {"type": "object", "properties": {"x": {"type": "number"}, "y": {"type": "number"}}, "required": ["x", "y"]}`),
		hint: mediaHint, run: updateMedia,
	},
	{
		name: "publish",
		desc: "Make an entry's draft live as a new version: readers see it at once. Only when the person asked for it. " +
			"Pass the version from get_entry; conflict means someone changed it since. Refused while the draft has " +
			"issues (schema problems, missing alt text).",
		input: object([]string{"site", "type", "id", "version"}, siteArg, typeArg, idArg, versionArg,
			`"note": {"type": "string", "description": "What changed, at most 200 characters"}`),
		publish: true, hint: entryHint, run: passthrough("entries-publish"),
	},
	{
		name:    "unpublish",
		desc:    "Take a published entry off the site; its draft and versions stay. Only when the person asked for it. Pass the version from get_entry.",
		input:   object([]string{"site", "type", "id", "version"}, siteArg, typeArg, idArg, versionArg),
		publish: true, hint: entryHint, run: passthrough("entries-unpublish"),
	},
	{
		name: "schedule",
		desc: "Publish and/or unpublish an entry later, at a time in the site's time zone; only when the person asked " +
			"for it. cancel removes one. Times are RFC 3339 or YYYY-MM-DD HH:mm read in the site's time zone, 1 minute " +
			"to 1 year ahead; an unpublish comes after the publish. Setting a time again moves it, null clears it, a " +
			"time left out stays. The draft is published as it is at that time, so it must have no issues. get_entry " +
			"shows what is scheduled (schedule).",
		input: object([]string{"site", "type", "id"}, siteArg, typeArg, idArg,
			`"publishAt": {"type": ["string", "null"], "description": "When the draft goes live: YYYY-MM-DD HH:mm in the site's time zone, or RFC 3339"}`,
			`"unpublishAt": {"type": ["string", "null"], "description": "When the entry leaves the site: YYYY-MM-DD HH:mm in the site's time zone, or RFC 3339"}`,
			`"languages": {"type": "string", "enum": ["this", "all"], "description": "this (default): this entry alone; all: every language of its document that has something to do"}`,
			`"cancel": {"type": "string", "enum": ["publish", "unpublish"], "description": "Remove the scheduled publish or unpublish instead of setting a time; not with times"}`),
		publish: true, hint: entryHint, run: schedule,
	},

	// The tools below change how a site is set up, not its content: only for a token with the settings grant.
	{
		name: "get_settings",
		desc: "List the settings groups of a site that this token may edit (general, contact and social, and the " +
			"modules'), each with its JSON Schema and its saved value over the schema's defaults. Read a group before " +
			"update_settings. Owner-only groups (analytics) are never listed. The active theme's settings are not here: " +
			"get_theme has them.",
		input: object([]string{"site"}, siteArg), settings: true, run: passthrough("settings-list"),
	},
	{
		name: "update_settings",
		desc: "Save one settings group of a site. It saves the whole group and goes live at once: there are no drafts " +
			"and no undo history. So read the group with get_settings (or get_theme for the theme's settings), change " +
			"what you need and send the full value back; a field left out returns to its default. value must match the " +
			"group's schema; a refused value names the fields. Owner-only groups (analytics) are refused for every token " +
			"with token_forbidden, and so is contact.email: it can only be changed in the admin (a new form takes it as its " +
			"recipient); leave it out or send it unchanged. Only when the person asked for the change.",
		input: object([]string{"site", "group", "value"}, siteArg,
			`"group": {"type": "string", "description": "Group id from get_settings, or the theme's settings group id from get_theme"}`,
			`"value": {"type": "object", "description": "The whole new value of the group, as its schema describes it"}`),
		settings: true, run: updateSettings,
	},
	{
		name: "get_menu",
		desc: "Read one menu of a site: its items (each parent before its children) with their labels and resolved " +
			"addresses, and its version. The slots (header, footer-...) come from the site's theme: a slot the theme " +
			"does not declare is reported with declared false, and menus of other slots are listed under orphaned. " +
			"Read it before set_menu.",
		input:    object([]string{"site", "slot"}, siteArg, menuSlotArg, menuLocaleArg),
		settings: true, run: passthrough("menus-get"),
	},
	{
		name: "set_menu",
		desc: "Replace every item of a menu; it goes live at once, with no drafts. Send the whole menu: an item left " +
			"out is deleted, so read it with get_menu first and send all items back with your change. An item that " +
			"keeps its id stays the same item; a new item has a negative id (-1, -2, ...) that other items may name as " +
			"parent. A menu is at most 3 levels deep. Pass the version from get_menu: when the menu changed since, " +
			"the call fails with menu_changed and you read it again.",
		input: object([]string{"site", "slot", "items"}, siteArg, menuSlotArg, menuLocaleArg,
			`"items": {"type": "array", "description": "All items of the menu, in order", "items": {"type": "object", `+
				`"required": ["kind"], "properties": {`+
				`"id": {"type": "integer", "description": "The id of an existing item, or a negative number for a new one"}, `+
				`"parent": {"type": "integer", "description": "An id of this list; 0 or left out for the top level"}, `+
				`"weight": {"type": "integer", "description": "Siblings sort by ascending weight, then label"}, `+
				`"kind": {"type": "string", "enum": ["page", "link"]}, `+
				`"type": {"type": "string", "description": "page: the content type, like pages.page"}, `+
				`"doc": {"type": "string", "description": "page: the document id (docId of an entry)"}, `+
				`"url": {"type": "string", "description": "link: a path like /about, or an https:// address"}, `+
				`"labels": {"type": "object", "additionalProperties": {"type": "string"}, "description": "Label per language, like {\"en\": \"About\"}; a page without one shows its title"}, `+
				`"hidden": {"type": "boolean"}}}}`,
			`"version": {"type": "string", "description": "The menu's version from your last get_menu; left out skips the check"}`),
		settings: true, run: passthrough("menus-put"),
	},
	{
		name: "get_strings",
		desc: "Read the public texts of a site: every interface text of its theme, of its modules that are on and of the " +
			"core (button labels, headings, form messages), by key, with what each of the site's languages shows without " +
			"an override, where that comes from, whether the language has its own text (missing) and the site's own " +
			"override. Keys only an override still has are listed as unused. Pass locale to get one language only. " +
			"Read it before set_strings.",
		input: object([]string{"site"}, siteArg,
			`"locale": {"type": "string", "description": "Only this language of the site, like uk; left out: every language"}`),
		settings: true, run: passthrough("strings-list"),
	},
	{
		name: "set_strings",
		desc: "Set or remove the site's overrides of public texts; they go live at once, with no drafts and no undo " +
			"history. Only the entries you send change. An empty text (\"\") removes the override, so the theme's or " +
			"module's text shows again. Keep placeholders such as {{.Count}} and {contact} as they are. A key marked plural " +
			"takes an object with a text for every CLDR plural form of its language (en: one, other; uk: one, few, many, other), like {\"one\": \"{{.Count}} file\", \"other\": " +
			"\"{{.Count}} files\"}. Answers the new table, as get_strings.",
		input: object([]string{"site", "strings"}, siteArg,
			`"strings": {"type": "array", "description": "The overrides to set or remove", "items": {"type": "object", `+
				`"required": ["locale", "key", "text"], "properties": {`+
				`"locale": {"type": "string", "description": "A language code of the site, like en"}, `+
				`"key": {"type": "string", "description": "A key from get_strings"}, `+
				`"text": {"description": "A string, or an object of plural forms for a plural key; \"\" removes the override"}}}}`),
		settings: true, run: passthrough("strings-put"),
	},
	{
		name: "get_theme",
		desc: "Read a site's theme: the active one, the compiled themes (with the modules each needs that are off on " +
			"the site) and the site's languages. settings is the active theme's settings group: its id, JSON Schema and " +
			"saved values. Theme settings are saved with update_settings, using that group id. test is the theme test, draft " +
			"or running (null without one): the other themes with their shares of the visitors in percent; testSettings " +
			"are their settings groups. A test is set up, started and stopped in the admin only.",
		input: object([]string{"site"}, siteArg), settings: true, run: passthrough("theme-get"),
	},
	{
		name: "theme_impact",
		desc: "Say what switching a site to another theme would break: the pages holding blocks the new theme lacks " +
			"(blockPages: page, language, block names; liveOnly when only the published version holds them), the pages " +
			"holding values the current theme hides that fail their checks and the new theme shows (hiddenErrorPages: " +
			"fix those first), and which menu slots would go. The counts are documents; pages the token's user may not " +
			"view are counted in the Restricted numbers, not listed. Nothing changes. Call it before set_theme and tell the person what it found.",
		input: object([]string{"site", "theme"}, siteArg,
			`"theme": {"type": "string", "description": "The theme id to switch to, from get_theme"}`),
		settings: true, run: themeImpact,
	},
	{
		name: "set_theme",
		desc: "Switch a site to another theme; it goes live at once and visitors see the new design immediately. " +
			"Content keeps the old theme's blocks, but they stop showing on live pages until the old theme is switched back, " +
			"and menu slots the new theme lacks stop showing. Call theme_impact " +
			"first. The theme's own settings are a settings group, saved with update_settings. Refused while the theme " +
			"needs modules that are off: list them in enableModules (only the modules it needs). Refused while a theme test " +
			"runs (test_running): the person stops it in the admin first.",
		input: object([]string{"site", "theme"}, siteArg,
			`"theme": {"type": "string", "description": "The theme id, from get_theme"}`,
			`"enableModules": {"type": "array", "items": {"type": "string"}, "description": "Modules the theme needs that are off, to switch on first; this needs the right to manage modules"}`),
		settings: true, run: passthrough("theme-put"),
	},
	{
		name: "list_modules",
		desc: "List the modules of a site: version, description, whether each is on, and lockedBy when something " +
			"(a theme, another module) keeps it on.",
		input: object([]string{"site"}, siteArg), settings: true, run: passthrough("modules-list"),
	},
	{
		name: "set_module",
		desc: "Turn a module on or off for a site. Turning a module off at once hides its pages, blocks and public " +
			"routes (forms stop taking messages; seo off drops redirects, sitemap and robots); its content is kept and comes " +
			"back when the module is on again. Modules the theme needs cannot " +
			"be turned off. Only when the person asked for it.",
		input: object([]string{"site", "name", "enabled"}, siteArg,
			`"name": {"type": "string", "description": "The module name, from list_modules"}`,
			`"enabled": {"type": "boolean", "description": "true: on, false: off"}`),
		settings: true, run: passthrough("modules-put"),
	},
	{
		name:  "list_hosts",
		desc:  "List the addresses (hosts) a site answers on, the primary one first. Owners only.",
		input: object([]string{"site"}, siteArg), settings: true, run: passthrough("hosts-list"),
	},
	{
		name: "add_host",
		desc: "Add an address to a site, like www.example.com; it answers at once. The DNS record of the host must " +
			"point at the server first, or visitors and the certificate fail. Use a host name only: :443 and :80 are " +
			"dropped. Refused when another site uses the host. It is not the primary one until set_primary_host. Owners only.",
		input: object([]string{"site", "host"}, siteArg,
			`"host": {"type": "string", "description": "A host name, like www.example.com"}`),
		settings: true, run: passthrough("hosts-add"),
	},
	{
		name: "set_primary_host",
		desc: "Make a host of the site primary. It changes the canonical URLs, absolute links and the sitemap to that " +
			"host, and every other host of the site answers with a redirect to it. The host must be one of list_hosts. " +
			"Owners only. Only when the person asked for it.",
		input: object([]string{"site", "host"}, siteArg,
			`"host": {"type": "string", "description": "A host of the site, from list_hosts"}`),
		settings: true, run: passthrough("hosts-primary"),
	},
	{
		name: "list_languages",
		desc: "List the languages of a site in order, default first, with whether each is hidden and how many entries " +
			"it has (documents). list_sites shows only the codes.",
		input: object([]string{"site"}, siteArg), settings: true, run: passthrough("locales-list"),
	},
	{
		name: "add_language",
		desc: "Add a language at the end of a site's languages. It adds no content: no page exists in it yet. Create " +
			"the pages in it with translate, then write the texts with update_draft. Refused for a code the site " +
			"has or that a module's page already uses.",
		input: object([]string{"site", "code"}, siteArg,
			`"code": {"type": "string", "description": "A short language code, like uk"}`),
		settings: true, run: passthrough("locales-add"),
	},
	{
		name: "update_language",
		desc: "Hide a language of a site, or show it again. A hidden language answers 404 for visitors while its content " +
			"is kept. The default language cannot be hidden.",
		input: object([]string{"site", "code", "hidden"}, siteArg,
			`"code": {"type": "string", "description": "A language of the site, from list_languages"}`,
			`"hidden": {"type": "boolean", "description": "true: hide, false: show"}`),
		settings: true, run: passthrough("locales-put"),
	},
}

// Arguments of the menu tools.
const (
	menuSlotArg   = `"slot": {"type": "string", "description": "The menu slot the theme declares, like header or footer; get_theme or get_menu name them"}`
	menuLocaleArg = `"locale": {"type": "string", "description": "Language of the resolved addresses and titles; the site's default when left out"}`
)

// passthrough runs the operation id with the tool's arguments and answers its JSON.
func passthrough(id string) func(context.Context, *env, map[string]json.RawMessage) *mcp.CallToolResult {
	return func(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
		body, res := e.op(ctx, id, args)
		if res != nil {
			return res
		}
		return answer(string(body))
	}
}

// op runs the operation id: its answer on success, else nil and the tool error.
func (e *env) op(ctx context.Context, id string, args map[string]json.RawMessage) ([]byte, *mcp.CallToolResult) {
	return e.opBody(ctx, id, args, nil)
}

// opBody is op with the JSON body of the request given as is (see dispatcher.callBody).
func (e *env) opBody(ctx context.Context, id string, args map[string]json.RawMessage, jsonBody json.RawMessage) ([]byte, *mcp.CallToolResult) {
	status, body, err := e.d.callBody(ctx, e.c, id, args, jsonBody)
	if err != nil {
		return nil, failed("invalid_arguments: %v", err)
	}
	if status < 200 || status > 299 {
		return nil, failed("%s", problemText(status, body, e.hint))
	}
	return body, nil
}

// decode runs the operation id and decodes its answer into out.
func (e *env) decode(ctx context.Context, id string, args map[string]json.RawMessage, out any) *mcp.CallToolResult {
	body, res := e.op(ctx, id, args)
	if res != nil {
		return res
	}
	if err := json.Unmarshal(body, out); err != nil {
		return failed("internal: %v", err)
	}
	return nil
}

// problemText is a failed operation's answer for an agent: "<code>: <message>", its field errors, the existing file of
// a duplicate and hint for a conflict.
func problemText(status int, body []byte, hint string) string {
	var p struct {
		Code, Detail string
		Errors       []struct{ Location, Message string }
		Existing     *struct{ PID, Name string }
	}
	json.Unmarshal(body, &p)
	if p.Code == "" {
		p.Code = strings.ToLower(strings.ReplaceAll(http.StatusText(status), " ", "_"))
	}
	if p.Detail == "" {
		p.Detail = http.StatusText(status)
	}
	var b strings.Builder
	b.WriteString(p.Code + ": " + p.Detail)
	for _, f := range p.Errors {
		b.WriteString("\n" + f.Location + ": " + f.Message)
	}
	if p.Existing != nil {
		fmt.Fprintf(&b, "\nexisting file: pid %s, %s", p.Existing.PID, p.Existing.Name)
	}
	if p.Code == "conflict" && hint != "" {
		b.WriteString("\n" + hint)
	}
	return b.String()
}

func answer(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func answerJSON(v any) *mcp.CallToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		return failed("internal: %v", err)
	}
	return answer(string(b))
}

func failed(format string, a ...any) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, a...)}}}
}

// str is the string argument name; "" when missing or not a string.
func str(args map[string]json.RawMessage, name string) string {
	var s string
	json.Unmarshal(args[name], &s)
	return s
}

// raw is v as an argument.
func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// pick copies the arguments named.
func pick(args map[string]json.RawMessage, names ...string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, n := range names {
		if v, ok := args[n]; ok {
			out[n] = v
		}
	}
	return out
}

// siteOut is a site as list_sites shows it.
type siteOut struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Host          string   `json:"host"`
	DefaultLocale string   `json:"defaultLocale"`
	Locales       []string `json:"locales"`
	URLMode       string   `json:"url_mode"`
}

func listSites(ctx context.Context, e *env, _ map[string]json.RawMessage) *mcp.CallToolResult {
	var sites []adminapi.SiteOut
	if res := e.decode(ctx, "sites-list", nil, &sites); res != nil {
		return res
	}
	out := make([]siteOut, len(sites))
	for i, s := range sites {
		out[i] = siteOut{ID: s.ID, Name: s.Name, Host: s.Host, DefaultLocale: s.DefaultLocale, Locales: []string{}, URLMode: s.URLMode}
		for _, l := range s.Locales {
			out[i].Locales = append(out[i].Locales, l.Code)
		}
	}
	return answerJSON(out)
}

// perms are the person's rights on a content type as the token has them: it never deletes and publishes only when it
// may.
func (e *env) perms(p adminapi.ManifestPerms) adminapi.ManifestPerms {
	p.Publish = p.Publish && e.c.token.MayPublish
	p.Delete = false
	return p
}

// manifest reads the manifest of the site in args.
func manifest(ctx context.Context, e *env, args map[string]json.RawMessage) (adminapi.Manifest, *mcp.CallToolResult) {
	var m adminapi.Manifest
	res := e.decode(ctx, "manifest-get", pick(args, "site"), &m)
	return m, res
}

func listContentTypes(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	m, res := manifest(ctx, e, args)
	if res != nil {
		return res
	}
	type typeOut struct {
		Type       string                 `json:"type"`
		Label      string                 `json:"label"`
		TitleField string                 `json:"titleField"`
		Perms      adminapi.ManifestPerms `json:"perms"`
	}
	out := []typeOut{}
	for _, typ := range slices.Sorted(maps.Keys(m.Collections)) {
		c := m.Collections[typ]
		out = append(out, typeOut{Type: typ, Label: c.Label, TitleField: c.TitleField, Perms: e.perms(c.Perms)})
	}
	return answerJSON(out)
}

func getSchema(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	m, res := manifest(ctx, e, args)
	if res != nil {
		return res
	}
	typ := str(args, "type")
	c, ok := m.Collections[typ]
	if !ok {
		return failed("not_found: no content type %q on this site; see list_content_types", typ)
	}
	return answerJSON(struct {
		Type       string                            `json:"type"`
		Label      string                            `json:"label"`
		TitleField string                            `json:"titleField"`
		FixedSlugs []string                          `json:"fixedSlugs"`
		Fields     json.RawMessage                   `json:"fields"`
		Blocks     map[string]adminapi.ManifestBlock `json:"blocks"`
		Perms      adminapi.ManifestPerms            `json:"perms"`
	}{typ, c.Label, c.TitleField, c.FixedSlugs, module.StripUnused(c.Fields), stripBlocks(c.Blocks), e.perms(c.Perms)})
}

// stripBlocks is bs with the data properties the site's theme does not use left out of each schema.
func stripBlocks(bs map[string]adminapi.ManifestBlock) map[string]adminapi.ManifestBlock {
	out := make(map[string]adminapi.ManifestBlock, len(bs))
	for name, b := range bs {
		b.Schema = module.StripUnused(b.Schema)
		out[name] = b
	}
	return out
}

func listBlocks(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	m, res := manifest(ctx, e, args)
	if res != nil {
		return res
	}
	type blockOut struct {
		Label  string          `json:"label"`
		Schema json.RawMessage `json:"schema"`
		Types  []string        `json:"types"`
	}
	out := map[string]*blockOut{}
	for _, typ := range slices.Sorted(maps.Keys(m.Collections)) {
		for name, b := range m.Collections[typ].Blocks {
			if out[name] == nil {
				out[name] = &blockOut{Label: b.Label, Schema: module.StripUnused(b.Schema)}
			}
			out[name].Types = append(out[name].Types, typ)
		}
	}
	return answerJSON(out)
}

func listPatterns(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	m, res := manifest(ctx, e, args)
	if res != nil {
		return res
	}
	type patternOut struct {
		adminapi.ManifestPattern
		Types []string `json:"types"`
	}
	out := []*patternOut{}
	byID := map[string]*patternOut{}
	for _, typ := range slices.Sorted(maps.Keys(m.Collections)) {
		for _, p := range m.Collections[typ].Patterns {
			if byID[p.ID] == nil {
				byID[p.ID] = &patternOut{ManifestPattern: p}
				out = append(out, byID[p.ID])
			}
			byID[p.ID].Types = append(byID[p.ID].Types, typ)
		}
	}
	slices.SortFunc(out, func(a, b *patternOut) int { return strings.Compare(a.ID, b.ID) })
	return answerJSON(out)
}

// hit is an entry search found.
type hit struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	DocID  string `json:"docId"`
	Locale string `json:"locale"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

func search(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	if strings.TrimSpace(str(args, "q")) == "" {
		return failed("invalid_arguments: q is required")
	}
	types := []string{str(args, "type")}
	if types[0] == "" {
		m, res := manifest(ctx, e, args)
		if res != nil {
			return res
		}
		types = slices.Sorted(maps.Keys(m.Collections))
	}
	locales := []string{str(args, "locale")}
	if locales[0] == "" {
		var sites []adminapi.SiteOut
		if res := e.decode(ctx, "sites-list", nil, &sites); res != nil {
			return res
		}
		siteID, _, _ := scalar(args["site"])
		i := slices.IndexFunc(sites, func(s adminapi.SiteOut) bool { return strconv.FormatInt(s.ID, 10) == siteID })
		if i < 0 {
			return failed("not_found: no site %s for this token; see list_sites", siteID)
		}
		locales = locales[:0]
		for _, l := range sites[i].Locales {
			locales = append(locales, l.Code)
		}
	}
	hits := []hit{}
	for _, typ := range types {
		for _, loc := range locales {
			var rows []adminapi.EntryOut
			q := map[string]json.RawMessage{"site": args["site"], "type": raw(typ), "locale": raw(loc), "q": args["q"]}
			if res := e.decode(ctx, "entries-list", q, &rows); res != nil {
				return res
			}
			for _, r := range rows {
				if r.ID != "" && r.Status != "missing" {
					hits = append(hits, hit{Type: typ, ID: r.ID, DocID: r.DocID, Locale: r.Locale, Slug: r.Slug, Title: r.Title, Status: r.Status})
				}
			}
		}
	}
	return answerJSON(hits)
}

func translate(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	a := pick(args, "site", "type", "id", "locale")
	a["mode"] = raw("copy")
	if m := str(args, "mode"); m != "" {
		a["mode"] = raw(m)
	}
	return passthrough("entries-translate")(ctx, e, a)
}

func previewLink(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	a := pick(args, "site", "type", "id")
	a["kind"], a["ttl"] = raw("share"), raw("24h")
	if ttl := str(args, "ttl"); ttl != "" {
		a["ttl"] = raw(ttl)
	}
	if v := args["showContact"]; len(v) > 0 {
		a["showContact"] = v
	}
	return passthrough("entries-preview")(ctx, e, a)
}

func updateMedia(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	a := pick(args, "site", "pid", "updatedAt", "focal")
	if len(args["alt"]) > 0 {
		var alt map[string]string
		if err := json.Unmarshal(args["alt"], &alt); err != nil {
			return failed("invalid_arguments: alt must map languages to texts")
		}
		text := map[string]map[string]string{}
		for loc, s := range alt {
			text[loc] = map[string]string{"alt": s}
		}
		a["text"] = raw(text)
	}
	return passthrough("media-update")(ctx, e, a)
}

func uploadCommand(_ context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	site, _, _ := scalar(args["site"])
	if id, err := strconv.ParseInt(site, 10, 64); err != nil || id <= 0 {
		return failed("invalid_arguments: site must be a site id from list_sites")
	}
	path := str(args, "path")
	if path == "" {
		return failed("invalid_arguments: path is required")
	}
	// curl reads a double-quoted file name as is (commas, semicolons); the shell gets it single-quoted.
	form := `file=@"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(path) + `"`
	cmd := `curl -sS -X POST -H "Authorization: Bearer $OPENHOLM_TOKEN" -F ` + shellQuote(form) + " " +
		e.origin + basePath + "/sites/" + site + "/media"
	return answer(cmd + "\n\nRun it in a shell where OPENHOLM_TOKEN holds your API token. It prints the new file as JSON; " +
		"a duplicate answer names the file the library has already.")
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// updateSettings saves a settings group: the tool's value is the whole body of the operation, which takes the group
// as its path.
func updateSettings(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	value := bytes.TrimSpace(args["value"])
	if len(value) == 0 || value[0] != '{' {
		return failed("invalid_arguments: value must be an object, the whole new value of the group")
	}
	body, res := e.opBody(ctx, "settings-put", pick(args, "site", "group"), value)
	if res != nil {
		return res
	}
	return answer(string(body))
}

// themeImpact asks what a switch to the theme would break; the operation calls the theme "to".
func themeImpact(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	a := pick(args, "site")
	a["to"] = args["theme"]
	return passthrough("theme-impact")(ctx, e, a)
}

// localTime is how a person writes a time for the schedule tool: the site's wall clock, to the minute.
const localTime = "2006-01-02 15:04"

// scheduleTime is the time argument name of the schedule tool as the operation takes it: null stays null, RFC 3339
// passes, and "YYYY-MM-DD HH:mm" is read in the site's zone and sent in UTC. ok is false when the argument is
// missing. zone is read at most once (it is a call of the API) and only for a local time.
func scheduleTime(args map[string]json.RawMessage, name string, zone func() (*time.Location, *mcp.CallToolResult)) (v json.RawMessage, ok bool, res *mcp.CallToolResult) {
	r, present := args[name]
	if !present {
		return nil, false, nil
	}
	if string(bytes.TrimSpace(r)) == "null" {
		return json.RawMessage("null"), true, nil
	}
	var s string
	if json.Unmarshal(r, &s) != nil {
		return nil, false, failed("invalid_arguments: %s must be a string like 2026-12-20 09:00, or null", name)
	}
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return raw(t.UTC().Format(time.RFC3339)), true, nil
	}
	if _, err := time.Parse(localTime, s); err != nil {
		return nil, false, failed("invalid_arguments: %s %q is not YYYY-MM-DD HH:mm (the site's time zone) or RFC 3339", name, s)
	}
	loc, res := zone()
	if res != nil {
		return nil, false, res
	}
	t, err := time.ParseInLocation(localTime, s, loc)
	if err != nil {
		return nil, false, failed("invalid_arguments: %s %q: %v", name, s, err)
	}
	return raw(t.UTC().Format(time.RFC3339)), true, nil
}

// schedule sets or clears the times an entry goes live and off the site, or with cancel removes one of them. A local
// time is read in the site's time zone, which the manifest of the site tells.
func schedule(ctx context.Context, e *env, args map[string]json.RawMessage) *mcp.CallToolResult {
	ids := pick(args, "site", "type", "id")
	_, hasPub := args["publishAt"]
	_, hasUnpub := args["unpublishAt"]
	languages := str(args, "languages")
	if languages != "" && languages != "this" && languages != "all" {
		return failed("invalid_arguments: languages must be this or all")
	}
	if cancel := str(args, "cancel"); cancel != "" || len(args["cancel"]) > 0 && string(args["cancel"]) != "null" {
		switch {
		case hasPub || hasUnpub:
			return failed("invalid_arguments: cancel removes a scheduled time: send it without publishAt or unpublishAt")
		case cancel != "publish" && cancel != "unpublish":
			return failed("invalid_arguments: cancel must be publish or unpublish")
		case languages == "all":
			return failed("invalid_arguments: cancel acts on this entry alone: leave languages out")
		}
		ids["action"] = raw(cancel)
		return passthrough("entries-unschedule")(ctx, e, ids)
	}
	if !hasPub && !hasUnpub {
		return failed("invalid_arguments: give publishAt, unpublishAt or cancel")
	}

	var loc *time.Location
	zone := func() (*time.Location, *mcp.CallToolResult) {
		if loc != nil {
			return loc, nil
		}
		var m struct {
			Site struct {
				TimeZone string `json:"timeZone"`
			} `json:"site"`
		}
		if res := e.decode(ctx, "manifest-get", pick(args, "site"), &m); res != nil {
			return nil, res
		}
		l, err := time.LoadLocation(m.Site.TimeZone)
		if err != nil {
			return nil, failed("internal: the site's time zone %q: %v", m.Site.TimeZone, err)
		}
		loc = l
		return loc, nil
	}
	body := map[string]json.RawMessage{"languages": raw("this")}
	if languages != "" {
		body["languages"] = raw(languages)
	}
	for _, name := range []string{"publishAt", "unpublishAt"} {
		v, ok, res := scheduleTime(args, name, zone)
		if res != nil {
			return res
		}
		if ok {
			body[name] = v
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return failed("internal: %v", err)
	}
	out, res := e.opBody(ctx, "entries-schedule", ids, b)
	if res != nil {
		return res
	}
	return answer(string(out))
}
