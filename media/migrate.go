package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// MigrateOptions are the options of Migrate.
type MigrateOptions struct {
	ToS3   bool // the destination is the bucket, else the local directory
	DryRun bool // say what would be copied, write nothing
	Out    io.Writer

	fileTimeout time.Duration // of one file; 0 is fileTimeout (tests shorten it)
}

var (
	// errNoSource is a file whose original the source does not have.
	errNoSource = errors.New("media: missing at the source")
	// errRow is a row that could not be changed: the database's failure, not a storage's.
	errRow = errors.New("media: the row was not changed")
)

// Migrate copies every file's original from src to dst, those in the trash too, and reads each copy back: it has to
// have the row's size and SHA-256. An original that dst already holds is skipped, so a run can be repeated; a wrong one
// there is replaced. Only a source with the right bytes is copied. Nothing is deleted on either side. A file that a
// storage failed to give or take is tried once more. It prints the counts per site, then what went wrong; a file that
// failed does not stop the others, but the result is an error; a storage that fails for several files in a row ends the run. A file in the trash whose original is missing is told and
// is no failure: it has nothing to copy.
//
// To the bucket, a file trashed with storage local gets a trash key, which nobody can guess: its file is copied to it
// at the source (the old one stays), then to the bucket, and only then its row changes. With the row's change the old key
// is queued for deletion from the bucket, where an earlier time on s3 may have left it public; storage s3 drains the
// queue, sparing the keys that rows name. To local, a run without
// failures empties the list of uploaded variants, which storage local does not use.
//
// The server must not run: rows are read once.
func Migrate(ctx context.Context, db *bun.DB, src, dst storage.Driver, o MigrateOptions) error {
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.fileTimeout == 0 {
		o.fileTimeout = fileTimeout
	}
	m := &migration{db: db, src: src, dst: dst, o: o, name: "media migrate --to local"}
	if o.ToS3 {
		m.name = "media migrate --to s3"
	}
	if o.DryRun {
		m.name += " --dry-run"
	}
	files, err := originals(ctx, db)
	if err != nil {
		return fmt.Errorf("%s: %w", m.name, err)
	}
	if m.sites, err = siteNames(ctx, db); err != nil {
		return fmt.Errorf("%s: %w", m.name, err)
	}
	stop := m.run(ctx, files)
	m.print()
	switch {
	case stop != nil:
		return fmt.Errorf("%s: %w", m.name, stop)
	case len(m.problems) > 0:
		return fmt.Errorf("%s: %d of %d files failed", m.name, len(m.problems), len(files))
	case o.ToS3 || o.DryRun:
		return nil
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM core_media_variants`); err != nil {
		return fmt.Errorf("%s: every file was copied, but the uploaded variants could not be forgotten; run it again: %w", m.name, err)
	}
	return nil
}

// siteNames are the sites' names by id.
func siteNames(ctx context.Context, db *bun.DB) (map[int64]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, name FROM core_sites`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// migration is a run of Migrate.
type migration struct {
	db       *bun.DB
	src, dst storage.Driver
	o        MigrateOptions
	name     string // of the command
	sites    map[int64]string

	counts            []siteCount // in site order
	notes, problems   []string    // lines about files
	missing           []string    // trashed files without an original
	notReached, inRow int
}

// siteCount is a line of the table. bytes are the rows' sizes; files that failed, are missing or were not reached
// are neither skipped nor copied.
type siteCount struct {
	siteID, bytes          int64
	files, skipped, copied int
}

// run copies the files; err is why it stopped before the last one.
func (m *migration) run(ctx context.Context, files []original) error {
	var stop error
	for _, f := range files {
		if n := len(m.counts); n == 0 || m.counts[n-1].siteID != f.siteID {
			m.counts = append(m.counts, siteCount{siteID: f.siteID})
		}
		c := &m.counts[len(m.counts)-1]
		c.files++
		c.bytes += f.size
		if stop == nil && ctx.Err() != nil {
			stop = interrupted(ctx)
		}
		if stop != nil {
			m.notReached++
			continue
		}
		copied, err := m.file(ctx, f)
		switch {
		case err == nil && copied:
			c.copied++
		case err == nil:
			c.skipped++
		case ctx.Err() != nil: // not the file's fault
			stop = interrupted(ctx)
			m.notReached++
			continue
		case errors.Is(err, errNoSource) && f.trashed:
			m.missing = append(m.missing, f.pid+"  "+f.key)
		default:
			m.problems = append(m.problems, f.pid+"  "+f.key+": "+problemOf(err))
			if storageFailed(err) {
				if m.inRow++; m.inRow == storageFailures {
					stop = fmt.Errorf("stopped, %d files in a row failed: %w", m.inRow, err)
				}
				continue
			}
		}
		m.inRow = 0
	}
	return stop
}

func interrupted(ctx context.Context) error {
	return fmt.Errorf("interrupted; what was copied stays, run it again to copy the rest: %w", ctx.Err())
}

// storageFailed reports whether err, of a file, is a storage's failure: not what the storage says about the object, nor
// a row that did not change.
func storageFailed(err error) bool {
	return err != nil && !wrongObject(err) && !errors.Is(err, errNoSource) && !errors.Is(err, errRow)
}

// file copies one file, once more after a storage's failure; copied is false when dst already had it.
func (m *migration) file(ctx context.Context, f original) (copied bool, err error) {
	hide := m.o.ToS3 && f.trashed && !isTrashKey(f.key)
	var key string // the trash key, one for both tries
	if hide {
		random, err := randomKey()
		if err != nil {
			return false, err
		}
		key = trashPrefix + random
	}
	try := func() error {
		return withFileTimeout(ctx, m.o.fileTimeout, func(ctx context.Context) error {
			if hide {
				return m.hide(ctx, f, key)
			}
			put, err := m.copy(ctx, f, f.key)
			copied = copied || put
			return err
		})
	}
	notes := len(m.notes)
	if err = try(); storageFailed(err) && ctx.Err() == nil {
		m.notes = m.notes[:notes]
		err = try()
	}
	if !hide {
		return copied, err
	}
	// The time limit was the storages': the row is changed without it.
	switch {
	case err != nil:
		return false, err
	case m.o.DryRun:
		return true, nil
	}
	if err := rekeyTrashed(ctx, m.db, f.id, f.key, key, time.Now()); err != nil {
		return false, fmt.Errorf("%w: %w", errRow, err)
	}
	return true, nil
}

// copy copies the original from key to the same key, unless dst already has it there. copied is true once it was sent,
// also with an error.
func (m *migration) copy(ctx context.Context, f original, key string) (copied bool, err error) {
	found := checkObject(ctx, m.dst, key, f)
	if found == nil {
		return false, nil
	}
	if !wrongObject(found) {
		return false, fmt.Errorf("at the destination: %w", found)
	}
	r, err := m.openSource(ctx, f, key)
	if err != nil {
		m.wrongThere(f, found, "stays")
		return false, err
	}
	defer r.Close()
	if m.o.DryRun {
		m.wrongThere(f, found, "would be replaced")
		return true, nil
	}
	if err := m.dst.Put(ctx, key, r, f.size, putOptions(f, key)); err != nil {
		return true, err
	}
	if err := checkObject(ctx, m.dst, key, f); err != nil {
		return true, fmt.Errorf("the copy at the destination: %w", err)
	}
	m.wrongThere(f, found, "replaced")
	return true, nil
}

// openSource opens the original at src, its bytes checked. A missing one is errNoSource.
func (m *migration) openSource(ctx context.Context, f original, key string) (io.ReadSeekCloser, error) {
	r, err := openOriginal(ctx, m.src, key, f)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, errNoSource
	}
	if err != nil {
		return nil, fmt.Errorf("at the source: %w", err)
	}
	return r, nil
}

// wrongThere notes that the destination had another object under the file's key (found is why it is wrong), and what
// became of it.
func (m *migration) wrongThere(f original, found error, what string) {
	if !errors.Is(found, storage.ErrNotFound) {
		m.notes = append(m.notes, f.pid+"  "+f.key+": a wrong object at the destination "+what+" ("+problemOf(found)+")")
	}
}

// What becomes of an object that a file in the trash still names: on s3 the daily purge hides the file's own bytes
// (HideTrashed); others stay until the purge of the trash queues their delete, or a sweep finds them once the row is gone.
const (
	untilHidden = "until the daily media purge on s3 hides it"
	untilPurge  = "until the trash is purged, or media sweep runs after that"
)

// hide copies a file trashed with storage local under the trash key key, at the source and to the bucket, for
// rekeyTrashed. A failure leaves the file at the source under its old key.
func (m *migration) hide(ctx context.Context, f original, key string) error {
	r, err := m.openSource(ctx, f, f.key)
	if errors.Is(err, errNoSource) {
		// Nothing to copy, and the row keeps its key, so what the bucket has under it stays; it is told.
		switch found := checkObject(ctx, m.dst, f.key, f); {
		case found == nil:
			m.notes = append(m.notes, f.pid+"  "+f.key+": the destination holds the file under its public key "+untilHidden)
		case wrongObject(found):
			m.wrongThere(f, found, "stays under its public key "+untilPurge)
		default:
			return fmt.Errorf("at the destination: %w", found)
		}
	}
	if err != nil {
		return err
	}
	defer r.Close()
	if m.o.DryRun {
		return nil
	}
	if err := m.src.Put(ctx, key, r, f.size, putOptions(f, key)); err != nil {
		return fmt.Errorf("at the source: %w", err)
	}
	if err := checkObject(ctx, m.src, key, f); err != nil {
		return fmt.Errorf("the copy at the source: %w", err)
	}
	_, err = m.copy(ctx, f, key)
	if errors.Is(err, errNoSource) { // the copy just made, not the file's original
		err = fmt.Errorf("the copy at the source: %w: %s", storage.ErrNotFound, key)
	}
	return err
}

// rekeyTrashed gives a trashed file's row the key its bytes were copied to, and queues the old one, which a bucket may
// hold. A row that is out of the trash or has another key is ErrChanged.
func rekeyTrashed(ctx context.Context, db *bun.DB, id int64, from, to string, now time.Time) error {
	return db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE core_media SET storage_key = ? WHERE id = ? AND storage_key = ? AND trashed_at IS NOT NULL`,
			to, id, from)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			err = ErrChanged
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO core_storage_deletes (object_key, queued_at) VALUES (?, ?) ON CONFLICT DO NOTHING`,
			from, now.UTC().Format(timeFormat))
		return err
	})
}

// putOptions are what a copy is stored with.
func putOptions(f original, key string) storage.PutOptions {
	o := storage.PutOptions{MIME: f.mime, CacheControl: storage.CachePublic}
	if isTrashKey(key) {
		o.CacheControl = storage.CacheNone
	}
	return o
}

// print writes the table, then the files to tell about, then the totals.
func (m *migration) print() {
	out, copied := m.o.Out, "copied"
	if m.o.DryRun {
		copied = "to copy"
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "site\tname\tfiles\tbytes\tskipped\t%s\n", copied)
	var sum siteCount
	for _, c := range m.counts {
		fmt.Fprintf(tw, "%d\t%s\t%d\t%d\t%d\t%d\n", c.siteID, m.sites[c.siteID], c.files, c.bytes, c.skipped, c.copied)
		sum.files, sum.bytes, sum.skipped, sum.copied = sum.files+c.files, sum.bytes+c.bytes, sum.skipped+c.skipped, sum.copied+c.copied
	}
	fmt.Fprintf(tw, "total\t\t%d\t%d\t%d\t%d\n", sum.files, sum.bytes, sum.skipped, sum.copied)
	tw.Flush()
	for _, l := range []struct {
		title string
		lines []string
	}{{"notes:", m.notes}, {"missing at the source, in the trash (not a failure):", m.missing}, {"problems:", m.problems}} {
		if len(l.lines) == 0 {
			continue
		}
		fmt.Fprintln(out, l.title)
		for _, line := range l.lines {
			fmt.Fprintln(out, "  "+line)
		}
	}
	fmt.Fprintf(out, "%s: %d files, %d bytes: %d %s, %d skipped, %d missing in the trash, %d failed", m.name, sum.files, sum.bytes, sum.copied, copied,
		sum.skipped, len(m.missing), len(m.problems))
	if m.notReached > 0 {
		fmt.Fprintf(out, ", %d not reached", m.notReached)
	}
	if m.o.DryRun {
		fmt.Fprint(out, "; nothing was written")
	}
	fmt.Fprintln(out)
}
