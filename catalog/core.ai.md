---
fits: [multi-site, multilingual, media-library, user-roles, site-settings, navigation-menus, admin-panel, ai-editing, backups]
industries: [any]
setup: S
---
## For the client
The base every site stands on: an admin panel where the team edits the site, a media library, menus, languages,
user accounts with roles and daily backups. Pages, forms, a blog and other content come from modules on top of it.

## Gives
- Several sites in one installation, each with its own hosts (domains); one host is primary and the others
  redirect to it. The admin panel lives on its own host, shared by all sites.
- Languages per site: one default language, the others each under their own prefix (`/uk/about`). Two URL modes,
  chosen when the site is created and switchable later in Settings -> Languages: unprefixed (the default language
  has no prefix: `/about`, `/uk/about`) and prefixed (every language has one, the default too: `/en/about`,
  `/uk/about`; an address without a prefix is forwarded to the prefixed one). Switching writes no redirects of its
  own: the old addresses are forwarded, but redirects set in SEO and links typed by hand in pages and menus are
  not changed, so on a prefixed site authors type `/en/...` in hand-made links. A language can be hidden while it
  is being translated.
- Menus: the theme names its menu places (header, footer); editors fill each with links to pages or to any
  address, up to three levels deep, per language.
- Media library: upload, folders, replace a file in place, alt text, focal point, a list of where each file is
  used, a trash that is emptied after a grace period. Images are served in sizes and formats (WebP, PNG, JPEG)
  named by image presets of the theme and modules. Files are kept on the server's disk or in S3-compatible storage.
- The editing layer for every content type a module declares: drafts that visitors do not see, publish and
  unpublish, scheduled publish and unpublish at a time in the site's time zone (the draft is checked again when
  the time comes; on failure nothing goes out and the person who scheduled it gets an e-mail, when SMTP is set up;
  a Scheduled screen lists what is waiting), bulk actions on the checked rows of a list (publish, unpublish,
  schedule, trash; up to 200 at a time), revision history, shareable preview links (the guest sees a draft bar
  with the expiry and, if the author allows, their contact), translations of an entry, a trash with restore.
- People: user accounts, invitations, password reset by e-mail (when SMTP is set up), an owner flag, roles per
  site (admin, site owner, editor, author and custom roles) with a permission matrix, members who can be limited
  per site to chosen languages, access tokens for the API.
- Site settings: name, tagline per language, time zone, logo and site icon (favicons and the web app manifest are
  made from it), contact e-mail and social links, an analytics snippet that only owners can change.
- Modules switched on and off per site from the admin; a theme chosen per site with its own settings.
- Theme texts: the site owner changes any interface text of the theme, its modules and the core (button labels,
  form messages) per language in the admin, and fills a language the theme does not ship; kept across theme upgrades.
- Background jobs with a screen in the admin: image sizes, media and content trash purging, scheduled publishes, daily database backup.
- Backups: a daily database backup, a backup before every migration and before deleting a site, `backup` and
  `restore` commands, a tar of media files for off-site copies.
- MCP server on the admin host: an AI assistant with an access token can list sites, audit a site (`audit_site` for
  SEO warnings, missing alt text, broken internal links and outdated translations), read and write drafts,
  publish, schedule a publish or unpublish, translate, upload media, and change settings, menus, theme, theme texts, modules, hosts and languages.
- Mail (SMTP) and Telegram sending, configured once per installation, for modules that notify people.
- Public pages served from a render cache; custom 404 and 500 pages from the theme.

## Limits
- No pages or content of its own: content types, page blocks, forms, SEO tags, sitemap, blog and portfolio all
  come from modules. Without modules a site shows only an empty home page.
- No e-commerce: no cart, payments, orders or stock.
- No public user accounts: accounts are for the site's team only; visitors cannot sign up or log in.
- No full-text search for visitors on the public site.
- Scheduled publishing is one publish and one unpublish per entry, 1 minute to 1 year ahead; no recurring schedules.
- No per-language domains: languages differ by address prefix only, all on the site's hosts.
- No visual page builder: editors fill forms and ordered blocks; layout comes from the theme.
- One server and one SQLite database per installation; no clustering.
- Media library files: JPEG, PNG, GIF, WebP, SVG, MP4 video and PDF only, up to 32 MB per file. No audio, no
  Office documents or ZIP archives, no MOV or WebM video.

## Extension points
- `app.Options` Authorizer (M): replace the role-based permission check with the client's own rules.
- `module.Registrar` in a module in the client's repo (L): add routes, content types, settings, jobs, admin screens and MCP tools for a need no library module covers.
- `Registrar.Subscribe` on core events such as `content.published` (M): a small module in the client's repo reacts to changes (notify someone, sync to another system).
- `openholm theme copy` (M): copy a theme into the client's repo and change its templates and styles freely.
