package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"openholm.com/core/changes"
	"openholm.com/core/migrate"
	"openholm.com/core/site"
)

const shutdownTimeout = 10 * time.Second

// command is a CLI command named by one or more words ("site create").
type command struct {
	words   []string
	usage   string
	migrate bool     // run Migrate before the command
	lock    lockMode // data dir lock held for the whole run, taken before Migrate
	run     func(ctx context.Context, args []string) error
}

// allCommands lists the core commands, then the module commands.
func (a *App) allCommands() []command {
	core := []command{
		{[]string{"serve"}, "run the HTTP server", true, lockServe, a.serveCmd}, // an exclusive lock downgrades to shared once migrated
		// No lock: the child serve takes its own. Run starts it before opening the app; the entry is for the usage.
		{[]string{devCommand}, "build and run the server from source, rebuild on Go changes, live reload (in make dev)", false, lockNone, func(ctx context.Context, args []string) error {
			return runDev(ctx, a.cfg, args)
		}},
		// Migrates by itself, after reading its flags; the run takes the lock exclusive on SQLite only when something is
		// pending, so --status runs beside a server.
		{[]string{"migrate"}, "[--force] [--status]  apply the pending migrations and exit (--force: a contract migration too while copies of an older release run, which it breaks; --status: print <owner> <current> <latest> lines and exit 10 when any is pending, migrating nothing)", false, lockShared, a.migrateCmd},
		{[]string{"site", "create"}, "--name N --host H --locale L --theme T [--prefix-all]  create a site (--prefix-all: every language, the default too, has a prefix in addresses)", true, lockShared, a.siteCreate},
		{[]string{"site", "list"}, "list the sites, one per line: id, a tab, name (reads only; deploy/remote.sh site-delete checks a site with it)", true, lockShared, a.siteList},
		{[]string{"site", "theme"}, "--site S --theme ID  switch a site to a theme of the build (works while serve refuses to start)", true, lockExclusive, a.siteTheme},
		{[]string{"site", "delete"}, "--site S [--yes]  delete a site with all its rows and media files (stop the server first; takes a backup on SQLite; never the last site)", true, lockExclusive, a.siteDelete},
		{[]string{"theme", "copy"}, "<theme> <dir> [--id NEW]  copy a theme of the build into <dir> (inside a Go module) to change it freely", false, lockNone, a.themeCopy},
		{[]string{"theme", "check"}, "[<theme>|--all]  check the themes of the build (all by default): file:line lines, exit 1 on any error", false, lockNone, a.themeCheck},
		{[]string{"catalog"}, "[--md PATH] [--json PATH] [--strict]  print the catalog of this build for AI build planning (Markdown on stdout unless a path is given; --strict: fail on a missing or malformed ai.md)", false, lockNone, a.catalogCmd},
		{[]string{"site", "host", "add"}, "--site S --host H  add a host to a site (S: id or name)", true, lockShared, a.siteHostCmd("add")},
		{[]string{"site", "host", "remove"}, "--site S --host H  remove a host (not the primary or the last one)", true, lockShared, a.siteHostCmd("remove")},
		{[]string{"site", "host", "primary"}, "--site S --host H  make a host the primary one; the others redirect to it", true, lockShared, a.siteHostCmd("primary")},
		{[]string{"site", "locale", "add"}, "--site S --locale L  add a language to a site", true, lockShared, a.siteLocaleCmd("add")},
		{[]string{"site", "locale", "hide"}, "--site S --locale L  hide a language: its pages answer 404", true, lockShared, a.siteLocaleCmd("hide")},
		{[]string{"site", "locale", "show"}, "--site S --locale L  show a hidden language again", true, lockShared, a.siteLocaleCmd("show")},
		{[]string{"media", "import"}, "--host H --file PATH|- [--name N]  add a file to a site's library and print its pid", true, lockShared, a.mediaImport},
		{[]string{"media", "reindex"}, "[--host H]  rebuild the index of where files are used (all sites, or one)", true, lockShared, a.mediaReindex},
		{[]string{"media", "tar"}, "[--since T]  write to stdout a tar of the files changed after T (RFC3339; default all), for backups", false, lockShared, a.mediaTar},
		{[]string{"media", "migrate"}, "--to s3|local [--dry-run]  copy every original to the other storage, read each copy back and compare it (stop the server first; deletes nothing; can be repeated)", true, lockExclusive, a.mediaMigrate},
		{[]string{"media", "verify"}, "[--quick]  check that the storage holds every original with its size and SHA-256 (--quick: the size only)", true, lockShared, a.mediaVerify},
		{[]string{"media", "restore"}, "--from TAR|-  put back the originals that are missing or wrong from a tar of media tar, or of any copies of the files (found by their bytes; a good one is never written)", true, lockShared, a.mediaRestore},
		{[]string{"media", "drop-local"}, "[--yes]  delete the local originals that the bucket holds too, with the same bytes (storage s3 only; without --yes it only lists)", true, lockShared, a.mediaDropLocal},
		{[]string{"media", "sweep"}, "[--yes]  delete the bucket's objects under the prefix that nothing names and that are older than a day (without --yes it only lists)", true, lockShared, a.mediaSweep},
		{[]string{"user", "create"}, "--email E [--name N] [--owner]  create a user; the password is one line on stdin", true, lockShared, a.userCreate},
		{[]string{"user", "reset-password"}, "--email E  print a one-hour password reset link", true, lockShared, a.userResetPassword},
		{[]string{"user", "list"}, "list users", true, lockShared, a.userList},
		{[]string{"user", "owner"}, "--email E --on|--off  set or clear the owner flag", true, lockShared, a.userOwner},
		{[]string{"mail", "test"}, "<address>  send a test mail with the SMTP settings of the installation", false, lockNone, a.mailTest},
		{[]string{"storage", "test"}, "put, read back and delete a probe object with the S3 settings (also with storage local), and fetch it at the public URL when it is set", false, lockNone, a.storageTest},
		{[]string{"module", "purge"}, "<name> [--yes]  drop the tables of a module that is no longer in the build (takes a backup first on SQLite)", true, lockExclusive, a.modulePurge},
		{[]string{"db", "copy"}, "--to URL [--schema S]  copy this SQLite installation, keeping ids, into an empty Postgres database (stop the server first; media must be on s3)", false, lockExclusive, a.dbCopy},
		{[]string{"backup"}, "back up the database and print the file path (SQLite only)", false, lockShared, a.backupCmd},
		// restore takes the exclusive lock itself, since --dry-run needs none.
		{[]string{"restore"}, "<file> | --last-premigrate [--if-release T] [--dry-run]  restore a backup (SQLite only)", false, lockNone, a.restoreCmd},
	}
	return append(core, a.commands...)
}

// findCommand returns the command whose name is the longest word prefix of args.
func (a *App) findCommand(args []string) (command, bool) {
	var best command
	found := false
	for _, c := range a.allCommands() {
		if len(c.words) > len(args) || (found && len(c.words) <= len(best.words)) {
			continue
		}
		if equalWords(c.words, args[:len(c.words)]) {
			best, found = c, true
		}
	}
	return best, found
}

func equalWords(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}

// RunCommand runs the command named by args: it takes the command's data dir lock (on Postgres, where there is
// none, a command that needs the database to itself refuses while copies of Openholm are live), then migrates the
// database unless the command opts out (backup, restore, and migrate, which reads its flags first); serve with
// OPENHOLM_MIGRATE_ON_START off only checks that nothing is pending. The rest of args goes to the command.
func (a *App) RunCommand(ctx context.Context, args []string) error {
	c, ok := a.findCommand(args)
	if !ok {
		a.usage()
		x := ""
		if len(args) > 0 {
			x = args[0]
		}
		return fmt.Errorf("unknown command %q", x)
	}
	// Bad arguments end the run before any lock and before the migration: a start with a broken command must not
	// change the database it then exits from.
	if check := argChecks[strings.Join(c.words, " ")]; check != nil {
		if err := check(args[len(c.words):]); err != nil {
			return err
		}
	}
	a.wroteNothing = false // per command; a command that only reads sets it
	// Before the lock and any file: nothing of a SQLite backup applies to Postgres.
	if a.postgres() && sqliteOnlyCommands[strings.Join(c.words, " ")] {
		return errNoBackups
	}
	switch name := strings.Join(c.words, " "); {
	case a.postgres():
		if c.lock == lockExclusive && !besideCopies[name] {
			if err := a.refuseLiveCopies(ctx, a.db, name); err != nil {
				return err
			}
		}
	case c.lock != lockNone:
		if err := a.holdLock(c.lock); err != nil {
			return err
		}
		defer a.dropLock()
	}
	// The servers run in other processes: a flush row in the change log tells them to drop what they cached. A
	// command that failed may still have written before it did, so the row is appended on failure too. Not for
	// restore, nor after a backup was put back following a failed migration: either nothing was written or the file
	// was replaced and the DB closed, and a server on a replaced file must restart anyway (restore refuses while one
	// runs).
	if name := strings.Join(c.words, " "); !readOnlyCommands[name] && name != "restore" {
		defer func() {
			if a.replaced || a.wroteNothing {
				return
			}
			if err := a.changes.Append(context.WithoutCancel(ctx), changes.KindFlush, nil); err != nil {
				fmt.Fprintf(a.stderr, "warning: the running server was not told about the change (restart it to see it): %v\n", err)
			}
		}()
	}
	if c.migrate {
		o := migrateOpts{apply: true}
		if strings.Join(c.words, " ") == "serve" {
			o.apply = a.cfg.Database.MigrateOnStart
		}
		if err := a.migrateAll(ctx, o); err != nil {
			return err
		}
	}
	return c.run(ctx, args[len(c.words):])
}

// exitCode ends the process with its code and no message (openholm migrate --status: 10 when migrations are pending).
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// pendingExit is the exit code of openholm migrate --status when migrations are pending.
const pendingExit exitCode = 10

// migrateCmd is openholm migrate: it applies the pending migrations and exits, for a deploy that migrates as a step of its
// own before it starts the servers (OPENHOLM_MIGRATE_ON_START=0). On Postgres it runs beside live copies (a release's
// migrations keep the previous release working); a contract migration waits until no copy of an older
// release runs, unless --force.
func (a *App) migrateCmd(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("migrate", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	force := flags.Bool("force", false, "apply a contract migration while copies of an older release run (it breaks them)")
	status := flags.Bool("status", false, "print <owner> <current> <latest> lines, exit 10 when any is pending; migrate nothing")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("migrate: unexpected arguments %q", flags.Args())
	}
	if *status {
		a.wroteNothing = true
		return a.migrateStatus(ctx)
	}
	pending := false
	err := a.migrateAll(ctx, migrateOpts{apply: true, force: *force, pending: &pending})
	// Nothing was pending: no migration ran, the servers have nothing to drop. (Permissions a run syncs are read
	// from the database on each request, not cached.)
	if err == nil && !pending {
		a.wroteNothing = true
	}
	return err
}

// migrateStatus prints the applied and the newest version of each owner of the build, and returns pendingExit when
// any owner is behind. It only reads.
func (a *App) migrateStatus(ctx context.Context) error {
	status, err := migrate.Status(ctx, a.db, a.migrationSets())
	if err != nil {
		return err
	}
	pending := false
	for _, s := range status {
		fmt.Fprintf(a.stdout, "%s %d %d\n", s.Owner, s.Current, s.Latest)
		pending = pending || s.Current < s.Latest
	}
	if pending {
		return pendingExit
	}
	return nil
}

// argChecks are the commands whose arguments are checked before the lock and the migration (RunCommand), for those
// that migrate first and would otherwise change the database before refusing a bad argument.
var argChecks = map[string]func(args []string) error{"serve": serveArgs}

// serveArgs: serve takes no arguments.
func serveArgs(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("serve: unexpected arguments %q", args)
	}
	return nil
}

// besideCopies are the exclusive commands that run on Postgres while copies of Openholm are live: db copy (its source is
// SQLite; it checks its target).
var besideCopies = map[string]bool{"db copy": true}

// readOnlyCommands are the core commands that write no site data; every other command, a module's
// included, appends a flush row to the change log once it ran, whether it succeeded or not.
var readOnlyCommands = map[string]bool{"serve": true, "dev": true, "user list": true, "site list": true, "mail test": true, "storage test": true, "backup": true, "media tar": true, "media verify": true, "media drop-local": true,
	"media sweep": true, "theme copy": true, "theme check": true, "catalog": true, "db copy": true}

func (a *App) usage() {
	fmt.Fprintln(a.stderr, "usage: openholm <command> [args]")
	fmt.Fprintln(a.stderr)
	fmt.Fprintln(a.stderr, "commands:")
	tw := tabwriter.NewWriter(a.stderr, 0, 0, 2, ' ', 0)
	for _, c := range a.allCommands() {
		fmt.Fprintf(tw, "  %s\t%s\n", strings.Join(c.words, " "), c.usage)
	}
	tw.Flush()
}

func (a *App) siteCreate(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("site create", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	var in site.CreateInput
	flags.StringVar(&in.Name, "name", "", "site name")
	flags.StringVar(&in.Host, "host", "", "site host")
	flags.StringVar(&in.DefaultLocale, "locale", "", "default locale")
	flags.StringVar(&in.Theme, "theme", "", "theme id")
	prefixAll := flags.Bool("prefix-all", false, "every language, the default too, has a prefix in addresses (/en/about)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *prefixAll {
		in.URLMode = site.URLPrefixed
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("site create: unexpected arguments %q", flags.Args())
	}
	s, err := a.CreateSite(ctx, in)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "site %d created\n", s.ID)
	return nil
}

// siteList runs "site list": id, a tab and name of every site, one per line. It writes nothing.
func (a *App) siteList(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("site list: unexpected arguments %q", args)
	}
	all, err := a.sites.List(ctx)
	if err != nil {
		return err
	}
	for _, s := range all {
		fmt.Fprintf(a.stdout, "%d\t%s\n", s.ID, s.Name)
	}
	return nil
}

// siteFlags parses "--site S" plus one more string flag; both are required.
func (a *App) siteFlags(ctx context.Context, name, other string, args []string) (site.Site, string, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	ref := flags.String("site", "", "site id or name")
	val := flags.String(other, "", other)
	if err := flags.Parse(args); err != nil {
		return site.Site{}, "", err
	}
	if flags.NArg() > 0 {
		return site.Site{}, "", fmt.Errorf("%s: unexpected arguments %q", name, flags.Args())
	}
	if *ref == "" || *val == "" {
		return site.Site{}, "", fmt.Errorf("%s: --site and --%s are required", name, other)
	}
	s, err := a.findSite(ctx, *ref)
	return s, *val, err
}

// findSite resolves a site by id, else by its name when exactly one site has it.
func (a *App) findSite(ctx context.Context, ref string) (site.Site, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
		return a.sites.ByID(ctx, id)
	}
	all, err := a.sites.List(ctx)
	if err != nil {
		return site.Site{}, err
	}
	var found []site.Site
	for _, s := range all {
		if s.Name == ref {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return site.Site{}, fmt.Errorf("%q: %w", ref, site.ErrNotFound)
	case 1:
		return found[0], nil
	}
	return site.Site{}, fmt.Errorf("several sites are named %q; use the id", ref)
}

// siteHostCmd runs "site host add|remove|primary".
func (a *App) siteHostCmd(op string) func(context.Context, []string) error {
	return func(ctx context.Context, args []string) error {
		s, host, err := a.siteFlags(ctx, "site host "+op, "host", args)
		if err != nil {
			return err
		}
		switch op {
		case "add":
			host, err = a.AddHost(ctx, s.ID, host)
		case "remove":
			host = site.NormalizeHost(host)
			err = a.RemoveHost(ctx, s.ID, host)
		case "primary":
			host = site.NormalizeHost(host)
			err = a.SetPrimaryHost(ctx, s.ID, host)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "site %d: host %s %s\n", s.ID, host, map[string]string{
			"add": "added", "remove": "removed", "primary": "is primary"}[op])
		return nil
	}
}

// siteLocaleCmd runs "site locale add|hide|show".
func (a *App) siteLocaleCmd(op string) func(context.Context, []string) error {
	return func(ctx context.Context, args []string) error {
		s, code, err := a.siteFlags(ctx, "site locale "+op, "locale", args)
		if err != nil {
			return err
		}
		switch op {
		case "add":
			err = a.AddLocale(ctx, s.ID, code)
		default:
			err = a.sites.SetLocaleHidden(ctx, s.ID, code, op == "hide")
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "site %d: language %s %s\n", s.ID, code, map[string]string{
			"add": "added", "hide": "hidden", "show": "shown"}[op])
		return nil
	}
}

// serveCmd runs with the lock RunCommand took before migrating: exclusive when it is alone, so no restore can
// replace the database meanwhile, else shared beside another server. Once migrated it keeps a shared lock:
// commands like "site create" and another server may run beside it, restore and migrate may not.
func (a *App) serveCmd(ctx context.Context, args []string) error {
	if err := serveArgs(args); err != nil { // RunCommand checked already; the command may run by other ways
		return err
	}
	if err := a.checkSupports(); err != nil {
		return err
	}
	a.logFieldFindings()
	if err := a.checkSiteThemes(ctx); err != nil {
		return err
	}
	if err := a.fixSiteModules(ctx); err != nil {
		return err
	}
	// A server beside this one (shared lock) may read an older build's theme copies: they are pruned only when alone.
	if a.lock == nil || a.lock.excl {
		a.pruneThemeSources()
	}
	// SQLite, alone: the exclusive lock proves that no other server runs, so the register's rows are those of copies
	// that crashed (one may still look live for DeadAfter). Removed, their running job rows are queued again at the
	// start, as before the register.
	if a.lock != nil && a.lock.excl && !a.postgres() {
		if err := a.instances.Clear(ctx); err != nil {
			return err
		}
	}
	if a.lock != nil {
		if err := a.lock.Downgrade(); err != nil {
			return fmt.Errorf("lock %s: %w", filepath.Join(a.cfg.DataDir, lockFile), err)
		}
	}
	if err := a.buildAssets(); err != nil {
		return err
	}
	return a.serve(ctx)
}

// serve listens on cfg.Addr until SIGINT/SIGTERM, then shuts down gracefully, in this order: it stops
// accepting requests and claiming jobs (both on the signal), finishes the requests in flight, waits for the job runs
// (jobs.StopWait), gives back its leases and removes its row from the register of copies.
func (a *App) serve(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	ln, err := net.Listen("tcp", a.cfg.Addr)
	if err != nil {
		return err
	}
	// The copy stays registered (and beating) until its runs ended: leave runs after the background stopped.
	leave, err := a.register(ctx)
	if err != nil {
		ln.Close()
		if ctx.Err() != nil {
			return nil // stopped while starting
		}
		return err
	}
	defer leave()
	// Background jobs and the polls of the change log: only the server runs them. Runs in progress end
	// before the DB is closed.
	defer a.runBackground(ctx)()

	// In dev the themes read from their source dir reload on a change (and their assets rebuild without a request).
	if a.dev != nil {
		wctx, stopWatch := context.WithCancel(ctx)
		watchDone := make(chan struct{})
		go func() {
			defer close(watchDone)
			a.devWatch(wctx)
		}()
		defer func() {
			stopWatch()
			<-watchDone
		}()
	}

	srv := &http.Server{Handler: a.handler, ReadHeaderTimeout: 10 * time.Second}
	srv.RegisterOnShutdown(a.live.Close) // Shutdown waits for the requests in flight, and a stream has no end
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	slog.Info("listening", "addr", ln.Addr().String())

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
