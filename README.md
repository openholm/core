# Openholm

Openholm is a content management system written in Go: one binary serves your sites and their admin, on SQLite or
PostgreSQL, with media on disk or in S3 storage. A site is a Go module that picks its modules (pages, blog, forms,
SEO, …) and its theme, so what it runs is what it compiles. Free and open source under the MIT licence.

This repository is the core: the server, the admin (React, built into the binary), the module and theme APIs, the
MCP server for AI agents and the `openholm` command. The shared modules are in
[openholm.com/modules](https://github.com/openholm/modules), the starter theme in
[openholm.com/themes](https://github.com/openholm/themes).

## Quick start

`examples/site/` is a complete site: copy it, then

```sh
go mod tidy
docker compose up -d --build --wait
printf '%s\n' 'a password of 12+ chars' | docker compose run --rm -T site user create --email you@example.com --owner
docker compose run --rm -T site site create --name example --host example.localhost --locale en --theme starter
```

Sign in at http://admin.localhost:8095 and publish a page with the slug `home`: it is the site's home page at
http://example.localhost:8095. Until then the new site has no pages and shows its theme's "Page not found".

## Docs

- [Start a site](docs/start-a-site.md): what a site's repository holds, how to build and update it
- [Self-hosting](docs/self-hosting.md): settings, PostgreSQL, storage, several copies, releases
- [Theme guide](docs/theme-guide.md) and [theme reference](docs/theme-reference.md)
- [Modules](docs/modules.md) and [ai.md](docs/ai-md.md), the description an AI reads of each part

More at [openholm.com](https://openholm.com).

## Licence

MIT, see [LICENSE](LICENSE). Contributions: [CONTRIBUTING.md](CONTRIBUTING.md). Security reports:
[SECURITY.md](SECURITY.md).

## Name and logo

The MIT licence covers the code, not the name. Openholm and its logo name this project. Use them for your own product
or service only in a way that does not suggest it is the official Openholm or endorsed by it.
