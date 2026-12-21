package app

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"openholm.com/core/backup"
	"openholm.com/core/db"
)

// strandedToken is a live access token limited to sites, none of which is left.
type strandedToken struct {
	ID          int64
	Name, Email string
}

// siteDelete runs "site delete --site S [--yes]": it deletes a site with every row that carries its id, in every
// table (module tables included, also of modules no longer in the build), and the files of its media library. A
// backup comes first on SQLite (none on PostgreSQL), --yes or not; without --yes the site's name is typed to
// confirm. The last site is refused. Tokens left reaching no site are reported, not revoked.
func (a *App) siteDelete(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("site delete", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	ref := flags.String("site", "", "site id or name")
	yes := flags.Bool("yes", false, "skip the typed confirmation (on SQLite the backup is still taken)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("site delete: unexpected arguments %q", flags.Args())
	}
	if *ref == "" {
		return errors.New("site delete: --site is required")
	}
	s, err := a.findSite(ctx, *ref)
	if err != nil {
		return err
	}
	if s.ID <= 0 { // site_id 0 is the installation: never a site to delete
		return fmt.Errorf("site delete: bad site id %d", s.ID)
	}
	var sites int
	if err := a.db.QueryRowContext(ctx, "SELECT count(*) FROM core_sites").Scan(&sites); err != nil {
		return err
	}
	if sites <= 1 {
		return fmt.Errorf("site delete: site %d is the last site; an installation keeps one", s.ID)
	}

	tables, err := a.siteTables(ctx)
	if err != nil {
		return err
	}
	// What goes, per table; the rows that cascade from these (revisions, deliveries, file texts) are not counted.
	type tableRows struct {
		name string
		n    int
	}
	var counts []tableRows
	total, width := 0, 0
	for _, t := range tables {
		var n int
		if err := a.db.QueryRowContext(ctx, "SELECT count(*) FROM "+quoteIdent(t)+" WHERE site_id = ?", s.ID).Scan(&n); err != nil {
			return fmt.Errorf("count %s: %w", t, err)
		}
		if n > 0 {
			counts = append(counts, tableRows{t, n})
			total += n
			width = max(width, len(t))
		}
	}
	files, err := a.media.SiteFiles(ctx, s.ID)
	if err != nil {
		return err
	}
	hosts, err := a.sites.Hosts(ctx, s.ID)
	if err != nil {
		return err
	}
	stranded, err := a.strandedTokens(ctx, s.ID)
	if err != nil {
		return err
	}

	fmt.Fprintf(a.stdout, "site %d %q (hosts: %s) will be deleted with these rows:\n", s.ID, s.Name, strings.Join(hosts, ", "))
	for _, c := range counts {
		fmt.Fprintf(a.stdout, "  %-*s %6d\n", width, c.name, c.n)
	}
	fmt.Fprintln(a.stdout, "  and the rows that cascade from them (revisions, deliveries, file texts and tags, token grants)")
	fmt.Fprintf(a.stdout, "media files: %d (originals and variants, the trash included)\n", len(files))
	a.printStranded("access tokens that will reach no site (not revoked)", stranded)

	if a.postgres() {
		fmt.Fprintln(a.stdout, noBackupNote)
	} else {
		// Manual, not premigrate: an operator's own step, and a premigrate file is rotated out by upgrades.
		file, err := backup.Create(ctx, a.db.DB, a.backupsDir(), backup.Manual, a.now())
		if err != nil {
			return fmt.Errorf("backup failed, nothing deleted: %w", err)
		}
		if err := a.prune(file); err != nil {
			slog.Warn("prune backups", "err", err)
		}
		fmt.Fprintf(a.stdout, "backup: %s (the database only; media files are not in it)\n", file)
	}
	if !*yes {
		fmt.Fprint(a.stdout, "Type the site name to confirm: ")
		line, err := bufio.NewReader(io.LimitReader(a.stdin, 4096)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("read confirmation: %w", err)
		}
		if strings.TrimRight(line, "\r\n") != s.Name {
			fmt.Fprintln(a.stdout)
			return errors.New("site delete: confirmation does not match, nothing deleted")
		}
	}

	if err := a.deleteSiteRows(ctx, s.ID, tables); err != nil {
		return err
	}
	a.sites.Invalidate()
	a.cache.DropAll()
	// After the commit: a failed file delete leaves an orphan, never a row without its file.
	failed := a.media.DropFiles(ctx, files)
	// The bucket's objects (storage s3) were queued with the rows; what does not go now the server's job deletes.
	queued, drainErr := a.media.DrainDeletes(ctx)
	fmt.Fprintf(a.stdout, "deleted site %d %q: %d rows in %d tables, %d media files", s.ID, s.Name, total, len(counts), len(files)-failed)
	if failed > 0 {
		fmt.Fprintf(a.stdout, " (%d not deleted, see the log)", failed)
	}
	if queued > 0 {
		fmt.Fprintf(a.stdout, "; %d bucket objects still queued for deletion in all (the server tries again)", queued)
	}
	fmt.Fprintln(a.stdout)
	if drainErr != nil {
		fmt.Fprintf(a.stderr, "warning: %v\n", drainErr)
	}
	if stranded, err = a.strandedTokens(ctx, s.ID); err != nil {
		return err
	}
	a.printStranded("access tokens reaching no site (not revoked; revoke them in the admin)", stranded)
	return nil
}

// deleteSiteRows deletes, in one transaction, the rows of site id from every table of tables, then the site, which
// cascades to the rows that hang on it. The site's bucket objects are queued for deletion with them.
func (a *App) deleteSiteRows(ctx context.Context, id int64, tables []string) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Some of these tables reference others of them, or core_sites without a cascade: check at commit, not per delete.
	if err := db.DeferForeignKeys(ctx, tx); err != nil {
		return err
	}
	if err := a.media.QueueSiteFiles(ctx, tx, id); err != nil {
		return err
	}
	for _, t := range tables {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+quoteIdent(t)+" WHERE site_id = ?", id); err != nil {
			return fmt.Errorf("delete from %s: %w", t, err)
		}
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM core_sites WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete site: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, fmt.Errorf("delete site %d: %d rows", id, n))
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("site delete: commit, nothing deleted: %w", err)
	}
	return nil
}

// siteTables lists the tables with a site_id column, by name: core, module and leftover tables of modules that
// left the build alike.
func (a *App) siteTables(ctx context.Context) ([]string, error) {
	names, err := db.Tables(ctx, a.db, "")
	if err != nil {
		return nil, fmt.Errorf("site tables: %w", err)
	}
	var out []string
	for _, t := range names {
		cols, err := db.Columns(ctx, a.db, t)
		if err != nil {
			return nil, fmt.Errorf("site tables: %w", err)
		}
		if slices.ContainsFunc(cols, func(c string) bool { return strings.EqualFold(c, "site_id") }) {
			out = append(out, t)
		}
	}
	return out, nil
}

// strandedTokens lists the live access tokens limited to sites that reach no site but id: once id is gone they
// reach none.
func (a *App) strandedTokens(ctx context.Context, id int64) ([]strandedToken, error) {
	now := a.now().UTC().Format(time.RFC3339)
	rows, err := a.db.QueryContext(ctx, `SELECT t.id, t.name, u.email FROM core_access_tokens t JOIN core_users u ON u.id = t.user_id
		WHERE t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at > ?) AND t.all_sites = FALSE
		AND NOT EXISTS (SELECT 1 FROM core_access_token_sites g WHERE g.token_id = t.id AND g.site_id != ?)
		ORDER BY t.id`, now, id)
	if err != nil {
		return nil, fmt.Errorf("access tokens: %w", err)
	}
	defer rows.Close()
	var out []strandedToken
	for rows.Next() {
		var t strandedToken
		if err := rows.Scan(&t.ID, &t.Name, &t.Email); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (a *App) printStranded(title string, ts []strandedToken) {
	if len(ts) == 0 {
		fmt.Fprintf(a.stdout, "%s: none\n", title)
		return
	}
	fmt.Fprintf(a.stdout, "%s:\n", title)
	for _, t := range ts {
		fmt.Fprintf(a.stdout, "  #%d %q of %s\n", t.ID, t.Name, t.Email)
	}
}
