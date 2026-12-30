# Self-hosting Openholm on PostgreSQL

How to run Openholm on your own servers with a managed PostgreSQL (or Supabase), one or several copies behind a load
balancer, deployed by your own CI/CD. A working start is `examples/site/` in this repository ([Example](#example)).

Openholm also runs on SQLite (the default: `OPENHOLM_DATABASE_URL` empty), one process on one host with its data dir on local
disk. This page is about PostgreSQL; where SQLite differs, it says so.

## What you run

- **The image** of your site's repository: a Go module whose `main.go` names the modules and themes of the build
  ([start-a-site.md](start-a-site.md)). Your CI builds it; there is no image registry of ours. The Dockerfile of
  `examples/site/` is a plain Go build, because the admin comes built into the `openholm.com/core` module:

  ```sh
  docker buildx build -t my-site:<tag> .
  ```

  That image runs `openholm serve` on `:8080` with its data dir in `/data`, as user 10001, and has a Docker health check
  on `/_health`.
- **PostgreSQL 14 or newer** (tested on 17), directly or through a transaction-mode pooler (Supavisor, PgBouncer).
- **An S3-compatible bucket** for media (AWS S3, Cloudflare R2, DigitalOcean Spaces, SeaweedFS, MinIO, …). PostgreSQL
  requires it: the copies share no disk.
- **One or more copies** of `openholm serve`, each with a data dir of its own, behind any HTTP load balancer that health
  checks `/_health`.

## Configuration

Openholm reads its settings from the environment (`OPENHOLM_CONFIG` may name a YAML file with the same settings under the
names in config/config.go; the environment wins over it). The database settings are environment only: the URL may
carry a password. Boolean settings take `1`, `t`, `T`, `true`, `TRUE`, `True` for yes and `0`, `f`, `F`, `false`,
`FALSE`, `False` for no (Go's `strconv.ParseBool`); anything else is refused.

| Variable | Default | What it does |
|---|---|---|
| `OPENHOLM_DATABASE_URL` | empty | Empty: SQLite at `<data dir>/openholm.db`. `sqlite:` says the same explicitly. `postgres://user:password@host:port/db?sslmode=require` (or `postgresql://`): PostgreSQL. Anything else is refused. |
| `OPENHOLM_DATABASE_SCHEMA` | `openholm` | The PostgreSQL schema of every Openholm table (and of the migration version tables). Never `public` by default ([Supabase](#supabase)). Openholm creates it when missing; an existing schema is fine without CREATE rights on the database. |
| `OPENHOLM_DATABASE_MAX_CONNS` | `10` | Connection pool size of one copy on PostgreSQL. At least `4`: Openholm refuses to start below it (a lock held over other work keeps one connection while that work needs more). SQLite always uses one. |
| `OPENHOLM_MIGRATE_ON_START` | `true` | `openholm serve` applies pending migrations when it starts. `0` (or `false`): it does not, and refuses to start while any are pending ("migrations are pending; run openholm migrate first"); your deploy runs `openholm migrate` as a step of its own ([Deploying a release](#deploying-a-release)). |
| `OPENHOLM_STORAGE` | `local` | Where media originals live: `local` (`<data dir>/media`) or `s3`. **Must be `s3` on PostgreSQL**: Openholm refuses to start otherwise ("postgres needs OPENHOLM_STORAGE=s3"). |
| `OPENHOLM_S3_ENDPOINT` | | `https://host` or `http://host:port`; no scheme means https. Required with `s3`. |
| `OPENHOLM_S3_BUCKET` | | Required with `s3`. |
| `OPENHOLM_S3_REGION` | | The bucket's region (`auto` on R2, `us-east-1` where it does not matter). |
| `OPENHOLM_S3_ACCESS_KEY`, `OPENHOLM_S3_SECRET_KEY` | | The bucket's credentials. |
| `OPENHOLM_S3_PREFIX` | | Put before every object key (several installations in one bucket). `openholm media migrate` requires it non-empty ("media migrate: set s3.prefix first"). |
| `OPENHOLM_S3_PATH_STYLE` | `false` | `1`: the bucket in the path, not in the host name (SeaweedFS, MinIO). |
| `OPENHOLM_S3_PUBLIC_URL` | | The http(s) origin that serves the root of the bucket to anyone (`https://media.example.com`). Published pages then link the media there; empty: Openholm serves all media itself. |
| `OPENHOLM_ADDR` | `:8080` | Listen address. |
| `OPENHOLM_DATA_DIR` | `./data` (`/data` in the image) | The copy's own directory ([Several copies](#several-copies)). On SQLite it holds the database too. |
| `OPENHOLM_RELEASE` | `dev` | The release of this build, e.g. the image tag. Copies register with it; set it per release. |
| `OPENHOLM_ADMIN_HOST` | | The host the admin answers on (`admin.example.com`); empty turns the admin off. |
| `OPENHOLM_SMTP_HOST`, `OPENHOLM_SMTP_PORT` (`587`; `465` is implicit TLS), `OPENHOLM_SMTP_USER`, `OPENHOLM_SMTP_PASSWORD`, `OPENHOLM_SMTP_FROM` | | Outgoing mail (password resets, invitations, form notices). Mail is on when host and from are set. `openholm mail test <address>` checks it. |
| `OPENHOLM_TELEGRAM_BOT_TOKEN` | | The Telegram bot for form notices; optional. |
| `OPENHOLM_DEV`, `OPENHOLM_DEV_SITE_PORT`, `OPENHOLM_DEV_ADMIN_PORT` | | Local development only: themes read from their source dirs; the ports the browser reaches `*.localhost` hosts on, when not the standard ones. |

`openholm storage test` puts, reads back and deletes a probe object with the S3 settings (and fetches it at the public URL
when one is set).

## The database

### A role and a schema of its own

Give Openholm a database role of its own and a schema that role owns, with the role's `search_path` set to it:

```sql
CREATE ROLE openholm LOGIN PASSWORD '…';
GRANT openholm TO postgres;  -- the role you run this as, unless it is a superuser (on Supabase it is not)
CREATE SCHEMA openholm AUTHORIZATION openholm;
ALTER ROLE openholm SET search_path = openholm;
```

The `GRANT` is there because `CREATE SCHEMA … AUTHORIZATION openholm` needs the running role to be a member of `openholm`, and
since PostgreSQL 16 creating a role no longer makes its creator one; a superuser may leave it out.

Openholm puts every table in `OPENHOLM_DATABASE_SCHEMA` (default `openholm`). How each connection lands in it:

- **Direct or session-mode connection:** Openholm sends `search_path` as a startup parameter of every connection; the
  role setting is not needed there (it does no harm).
- **Transaction-mode pooler** (Supavisor's transaction mode, PgBouncer with `pool_mode = transaction`): a connection
  to the server serves one transaction of any client, so a session's settings do not carry over, and the pooler may
  drop or refuse Openholm's startup parameter. Then the role's `search_path` is what puts Openholm in its schema: the
  `ALTER ROLE` above is required.

Either way Openholm checks `current_schema()` when it starts and refuses with a clear message when it is not the configured
schema ("current schema is …, want openholm (behind a transaction pooler give Openholm its own role with ALTER ROLE … SET
search_path = openholm)"), so a wrong setup never writes to another schema.

Openholm works through a transaction-mode pooler as it is: no named prepared statements, no session `SET`, no session
advisory locks, no `LISTEN`. (The core's `make test-pgbouncer` runs the database, copies, jobs and change log tests
through PgBouncer in transaction mode with prepared statements off and the startup `search_path` dropped.)

### PgBouncer

- **1.26 and newer:** PgBouncer tracks `search_path` itself (tested with 1.26.1 on PostgreSQL 17), so Openholm's startup
  parameter works even without the role setting. Set it on the role anyway: it costs nothing and keeps working if the
  pooler changes.
- **Before 1.26:** PgBouncer refuses the connection ("unsupported startup parameter: search_path") unless you add
  `ignore_startup_parameters = search_path` (keep what is already listed there, e.g.
  `ignore_startup_parameters = extra_float_digits,search_path`); the role's `search_path` then applies.
  `track_extra_parameters = search_path` (1.20–1.25) accepts the parameter, but 1.25.2 on PostgreSQL 17 did not
  apply it (the role's setting stayed in force; PostgreSQL 18 not tried), so keep the role setting there too.
- `pool_mode = transaction` or `session` both work. `max_prepared_statements` may stay at its default; Openholm uses none.

### Pool sizes

In transaction mode a transaction that waits for a lock keeps its server connection. Let the pooler's pool for Openholm's
role hold every copy's connections, at least copies × `OPENHOLM_DATABASE_MAX_CONNS` (e.g. 2 × 10 = 20; Supavisor's pool size
is a project setting), or lower `OPENHOLM_DATABASE_MAX_CONNS` (not below 4). Directly connected, the server's
`max_connections` must allow the same plus your other clients.

Behind PgBouncer or Supavisor never size the server pool below copies × (3 + headroom), e.g. 2 × 5 = 10: a lock held
over other work (a module or theme switch, a migration) keeps a transaction open, and with it a server connection,
while that work needs up to three more. Openholm closes a connection idle for 5 minutes itself, before a pooler or a load
balancer would.

### Advisory locks

Openholm takes transaction-scoped advisory locks (the migration lock, sign-in throttles). Their key space is per database,
not per schema: two Openholm installations in different schemas of one database share it. That is harmless (identical keys
only wait for each other briefly; the migration lock's key includes the schema name), but separate databases keep them
apart entirely.

## Supabase

- Create the role and schema above in the SQL editor, as the `postgres` user, with the `GRANT openholm TO postgres` line
  (`postgres` is not a superuser there). Never put Openholm's tables in `public`:
  Supabase exposes `public` through its REST API (PostgREST), and `OPENHOLM_DATABASE_SCHEMA` defaults to `openholm` for that
  reason. Do not add `openholm` to the API's exposed schemas either. Do not change the shared `postgres` role's settings.
- Connect through **Supavisor's transaction mode** (port 6543), with Openholm's own role. Supavisor names the user
  `<role>.<project ref>`; copy the host from the dashboard's Connect panel:

  ```
  OPENHOLM_DATABASE_URL=postgres://openholm.<project ref>:<password>@<pooler host>:6543/postgres?sslmode=require
  OPENHOLM_DATABASE_SCHEMA=openholm
  ```

  Supavisor may drop or refuse Openholm's `search_path` startup parameter (not verified here); with the role's
  `search_path` set Openholm lands in its schema either way. If Supavisor refuses the connection, use session mode
  (port 5432 on the pooler host) or the direct connection (`db.<project ref>.supabase.co:5432`, IPv6 unless you have
  the IPv4 add-on); both work. Check the project's pool size against [Pool sizes](#pool-sizes).
- Media go to an S3-compatible bucket, as anywhere else.
- Backups are Supabase's (daily backups, point-in-time recovery on paid plans).

## First start

1. Run `openholm migrate` once (or start one copy with `OPENHOLM_MIGRATE_ON_START` on). It creates the schema's tables.
2. Create the first owner: the password is one line on stdin (12 characters or more):

   ```sh
   printf '%s\n' "$OWNER_PASSWORD" | openholm user create --email you@example.com --owner
   ```

   Later users are invited from the admin. `openholm user reset-password --email E` prints a one-hour reset link.
3. Create a site in the admin, or `openholm site create --name N --host H --locale L --theme T`.
4. Start the copies.

`openholm <command>` on this page is your site's binary: in a container, a one-off container of the same image with
the same settings as `serve`, e.g. `docker compose run --rm site user create …` with the service `site` of
`examples/site`. CLI commands register no copy and need no data dir of a copy.

## Several copies

- **Data dir:** each copy has its own; never share one between copies. It holds the copy's theme files and caches, the
  zips of transfer exports it made and the bundles of imports uploaded to it. A persistent volume per copy is best; an
  empty one at each start works, minus those files.
- **Clocks:** the hosts of the copies need synced clocks (NTP). Copies tell each other they are alive (every 5 s; a copy
  unseen for 30 s is dead and its job runs are taken over) and which cached pages to drop (a change log read every
  second over a 10 s window) by wall time: a copy whose clock is off by several seconds misses changes or looks dead.
- **Health:** `GET /_health` answers `200 ok` on any host (the admin host too) while the copy serves HTTP. It does not
  query the database. Point the load balancer's health checks at it; once a copy stops on SIGTERM it closes its
  listener and the checks fail.
- **Load balancer:** any HTTP load balancer with health checks (Caddy, nginx, Traefik, a cloud LB). No sticky sessions:
  sessions, caches' invalidation, jobs and locks are in the database. Pass the `Host` header through.
- **Stopping:** on SIGTERM a copy stops taking requests and jobs, finishes the requests in flight (up to 10 s), waits for
  its job runs (up to 30 s; runs not done by then run again later, on another copy), gives back its job leases and
  removes itself from the register of copies. That can take about 45 s: give it a **stop grace of at least 60 s**
  (`stop_grace_period: 60s` in compose, `terminationGracePeriodSeconds: 60` in Kubernetes). A copy killed earlier
  loses nothing but a transfer import it holds (that fails with "upload again"): its other runs are taken over once
  it counts as dead.
- **Commands that need the database to themselves** (`site delete`, `site theme`, `media migrate`, `module purge`)
  refuse while any copy is live ("N Openholm copies are running on this database (…); stop them first"): scale the copies
  to zero, run the command, start them again. Every other command runs beside them, and the copies drop what they cached
  within a second or two.
- **Limitations with several copies:**
  - A transfer **export** zip stays on the copy that made it. Downloading it through the balancer may reach another
    copy, which answers 409 `export_elsewhere` ("this export was made on another Openholm copy; download it there, or run
    openholm export on the CLI"): retry, or use `openholm export --site S --out FILE.zip`.
  - A transfer **import** is run by the copy that received the upload. If that copy stops (a restart, a deploy) while
    the import is queued or running, the import fails with "upload again".
  - A media variant may be built twice, by two copies at once; the result is the same.

## What the throttles store

On SQLite and Postgres alike, sign-in, access-token and reset-mail failures are kept in `core_throttle` for 15 minutes
(the throttle's window) and removed by a job every 15 minutes; emails and IP addresses are stored only as HMACs under the
installation key `throttle.key` (in `core_secrets`). The forms flood guard keeps HMACs of sender addresses in
`forms_flood` for one hour (its window), removed every 15 minutes. A backup therefore holds at most the last 30 minutes
of sign-in failures and the last 75 minutes of form senders, all hashed. This is pseudonymisation: the key lives in the
same database.

## Theme test

A running theme test (Settings → Theme, on SQLite and PostgreSQL alike) shows each visitor one of the site's themes and
remembers the choice in a cookie:

| | |
|---|---|
| Name | `openholm_theme` |
| Value | `<test name>.<theme id>`. No id of the visitor, no personal data. |
| Lifetime | 90 days, host only, `Path=/`, `HttpOnly`, `SameSite=Lax`, `Secure` except on a dev host (`localhost`). |

The server sets it on the first page a browser opens, **before any consent choice**: say so in the site's privacy text.
A visitor who blocks cookies may get another theme on every page.

**Bots** get the current theme, no cookie and no test script: a request with an empty `User-Agent` or one that contains,
in any case, `bot`, `crawl`, `spider`, `slurp`, `preview`, `facebookexternalhit`, `lighthouse` or `headless`.

With a valid cookie, feeds, the sitemap and `HEAD` requests get the cookie's theme. Without one they get the current
theme, as do a sent form and a `GET` whose `Accept` has no `text/html`; none of them sets a cookie.

While a test runs, every response outside `/_` carries `Vary: Cookie` (pages, feeds, the sitemap, `robots.txt`), as do
theme files under `/_assets/` asked by their plain (not fingerprinted) names. A cache of your own in front of Openholm
must honour it, or leave these responses uncached.

### Counting the result

Openholm counts nothing. A page a visitor in the test gets, where the analytics snippet goes, carries
`<script>window.openholmThemeTest={"name":"…","theme":"…"}</script>` directly before it. Paste the recipe below into
Settings → Analytics, after the `init` call of your analytics. It is written for an analytics SDK with a `track` call,
here `HA`; it counts a view, a click on a release download and a sent form:

```html
<script>
(function () {
  var t = window.openholmThemeTest;
  if (!t) return;
  var p = { test: t.name, theme: t.theme };
  HA.track("theme_test_view", p);
  addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest('a[href*="/releases/download/"]');
    if (a) HA.track("theme_test_download", p);
  }, true);
  if (new URLSearchParams(location.search).has("sent")) HA.track("theme_test_form", p);
})();
</script>
```

Per theme, the result is the unique visitors with the goal divided by the unique visitors with `theme_test_view`, both
grouped by `test` and `theme`. Only visitors who accepted analytics count: in an anonymous mode the SDK sends page views
without properties.

## Deploying a release

A pipeline that migrates as a step of its own:

1. Build the image (tag it, set `OPENHOLM_RELEASE` to the tag).
2. Optional check: `openholm migrate --status` prints one `<owner> <current> <latest>` line per migration owner (the core and
   each module) and exits **10** when any is pending, **0** when none; it never writes and runs beside the copies.
3. `openholm migrate` with the new image (copies of the previous release keep serving). Migrations run under a database lock
   per schema, so two runs (or two copies starting at once with migrate-on-start) never migrate together: the second
   waits, then finds nothing pending. Each migration file runs in a transaction of its own on PostgreSQL; a failed file
   leaves the schema as it was.
4. Roll the copies to the new image, one at a time, each started with `OPENHOLM_MIGRATE_ON_START=0` (or leave it on: with
   nothing pending it does nothing). With docker compose, recreate one copy only:
   `docker compose up -d --no-deps --force-recreate site-1` (without `--no-deps` compose recreates its dependencies too,
   Postgres included).

### Rollout rules: expand, then contract

During a rollout the previous release keeps serving on the new schema. So Openholm's migrations follow one rule: a
release's migrations only **expand** (new tables, nullable or defaulted columns) and keep the previous release working.
Dropping or renaming what the previous release reads comes in a later release, in a **contract** migration (a file
whose first line is `-- openholm:contract`). For you that means:

- **An older build on a newer schema** starts and serves when the newer migrations only expanded. That covers the
  rollout and a quick rollback to the previous image. When a newer migration is a contract one, the older build refuses
  to start ("database schema for … is at version N, this build knows up to M; … (a newer release made a breaking
  change)").
- **Every release with a contract migration needs a step of its own.** `openholm migrate` (and migrate-on-start) refuses
  to apply a contract migration while any live copy's build is older than it, naming those copies ("migrate: core 23
  breaks release … still running on copies …; roll those out first, or pass --force"). The copies of the release right
  before it are such copies, so a plain rolling deploy of that release is refused every time. Either:
  - **stop the old copies first** (a short downtime), then `openholm migrate` and start the new ones; or
  - **`openholm migrate --force` once only copies of the immediately previous release are live**, then roll them to the new
    image. By the expand/contract rule that release no longer reads what the contract drops, so its copies keep
    serving meanwhile. Roll them promptly: a copy of the previous release that restarts after the contract refuses to
    start. Never `--force` while copies of an older release (two or more back) run: they read what the contract drops
    and break.
- **Skipping releases:** when neither the new release nor any skipped one has a contract migration, roll as usual.
  Otherwise the running copies are two or more releases back and the contract breaks them: upgrade through each release
  that has a contract migration (each one as above, `--force` only beside copies of the release right before it), or
  stop the old copies first. Either way the CI step fails with the refusal above instead of breaking the site; the
  release named in it tells you whether `--force` is safe.
- Going back to a release before a contract migration needs your database backup ([Not provided](#not-provided)).

## Moving a site built on SQLite

A site built on a SQLite installation (e.g. a developer's machine) moves into an empty PostgreSQL schema with
`openholm db copy`, keeping every id: sites, entries, revisions, settings, menus, forms, users, roles, tokens, media rows,
job history, installation keys, every module's tables.

1. **Media to S3 first**, on the SQLite installation: set `OPENHOLM_STORAGE=s3`, the bucket settings and a non-empty
   `OPENHOLM_S3_PREFIX` (media migrate refuses without one: "media migrate: set s3.prefix first"), stop the server, run
   `openholm media migrate --to s3` (it copies every original and checks it; it deletes nothing). Media rows copy as they
   are, so the PostgreSQL installation must use the same bucket and the same `OPENHOLM_S3_PREFIX` (moving the objects to
   another bucket is a separate step, rclone or similar). Use the same prefix for `media migrate` and for every copy
   (the prefix is applied when a copy reads: a different one gives 404 media after the copy).
2. **Stop the SQLite server** (the command takes the data dir to itself) and make sure the SQLite database is migrated
   by the same build (it refuses otherwise).
3. **Copy, before the first start of any copy on the target**, into a fresh schema:

   ```sh
   openholm db copy --to 'postgres://openholm:…@host:5432/db?sslmode=require' --schema openholm
   ```

   Run it with the SQLite settings (`OPENHOLM_DATABASE_URL` empty). `--schema` defaults to `openholm`. The target must be empty:
   the command migrates it to the build's versions, copies table by table, moves the identity sequences past the
   copied ids, compares the row counts and prints them. It never deletes: a target with rows (e.g. a server already
   started there, which creates its roles) is refused, as is a schema holding tables that are not Openholm's. Use a direct
   or session connection for it; behind a transaction pooler, `--schema` must match the role's `search_path`.
4. Start the copies on PostgreSQL with the same bucket settings, `OPENHOLM_S3_PREFIX` included.

Not covered: PostgreSQL to SQLite, merging into a database with data, copying some sites only.

## Not provided

- **Backups:** your database provider's (snapshots, point-in-time recovery) and your bucket's (versioning,
  replication). On PostgreSQL `openholm backup` and `openholm restore` refuse ("backups: use your database provider's
  backups"), the daily backup job does not run, and migrations, `site delete` and `module purge` take no backup first.
  `openholm media tar` still writes a tar of the media originals.
- **TLS:** terminate it at the load balancer.
- **An image registry, CI templates, autoscaling:** yours.

## Example

`examples/site/` in this repository is a site you can build and run on one machine: `cmd/server/main.go` with the
blocks, content, pages, seo and forms modules and the starter theme, a Dockerfile, and a `compose.yaml` with
PostgreSQL 17 (the role and schema above), SeaweedFS as the bucket and Caddy in front, on port 8095. The compose file's
header lists the commands: start, create the owner and a site, sign in, stop. It runs one copy that migrates when it
starts; for several copies, add services the same way, set `OPENHOLM_MIGRATE_ON_START=0` on them and run
`openholm migrate` as a step before they start, as above. The `go.mod` requires the tagged releases of the core, the
modules and the themes; `go mod tidy` writes the `go.sum` the Dockerfile expects.