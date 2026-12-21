# Start a site

A site built on Openholm is a Go module of its own: a repository that names the modules and themes it uses, holds its
own theme and modules, and builds into one binary. Building it needs Go and Docker only, and nothing private: the
engine, the shared modules and the starter theme come from their tagged releases.

`examples/site/` in this repository is such a site. Copy it to start.

## What the repository holds

```
go.mod              module example.com/site; requires openholm.com/core, openholm.com/modules, openholm.com/themes
go.sum
cmd/server/main.go  the build: which modules and themes, in registration order
themes/<id>/        the site's own theme, if it has one (a Go package; theme-guide.md)
modules/<name>/     the site's own modules, if any (modules.md)
Dockerfile          a plain Go build: the admin comes built into the openholm.com/core module
compose.yaml        the services that run it (database, storage, Caddy), or your platform's equivalent
Caddyfile           the reverse proxy, with https for your domains
README.md           how this site is built, run and updated
```

`cmd/server/main.go` is the whole build:

```go
func modules() []module.Module {
	b := blocks.New()
	c := content.New(b)
	return []module.Module{b, c, pages.New(c), seo.New(c), forms.New(c), starter.New()}
}

func main() {
	app.Run(modules()...)
}
```

A module comes after the ones it is given (`pages.New(c)` after `content`). Every theme in the build is checked
against the core version and the modules when the binary starts, so a theme that needs a module you left out stops the
start with a message naming it.

## Build and run

```sh
go mod tidy                           # writes go.sum
docker compose up -d --build --wait   # PostgreSQL, S3 storage, the site, Caddy
printf '%s\n' 'a password of 12+ chars' | docker compose run --rm -T site user create --email you@example.com --owner
docker compose run --rm -T site site create --name example --host example.localhost --locale en --theme starter
```

Then sign in at `http://admin.localhost:8095` and publish a page with the slug `home`: it is the site's home page at
`http://example.localhost:8095`. Until then the new site has no pages and shows its theme's "Page not found". Without Docker,
`go run ./cmd/server serve` runs the same binary on SQLite in `./data`.

The rest is in [self-hosting.md](self-hosting.md): the settings (`OPENHOLM_*`), PostgreSQL, storage, several copies and
releases. A theme of your own starts as a copy of the starter theme: `openholm theme copy starter themes/mytheme --id
mytheme` prints the lines to add to `main.go` ([theme-guide.md](theme-guide.md)).

## Update

```sh
go get openholm.com/core@latest openholm.com/modules@latest openholm.com/themes@latest
go mod tidy
```

Then build and deploy as usual: a new release migrates the database when it starts, or in a step of its own
(self-hosting.md, "Deploying a release"). The core's version is its release tag; a theme's `requires.core` is checked
against it, so read the release notes before a new minor version on `0.x`, where the minor is the breaking digit.
