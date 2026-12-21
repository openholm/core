package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

const (
	// sweepAge is how old an object is at least when a sweep takes it: an upload stores its bytes before its row.
	sweepAge = 24 * time.Hour
	// sweepBatch is how many keys of a listing are looked up at once.
	sweepBatch = 100
)

// SweepOptions are the options of Sweep.
type SweepOptions struct {
	Yes bool      // delete, else only list
	Now time.Time // the clock the age of the objects is told by
	Out io.Writer
}

// Sweep lists, and with Yes deletes, the objects of the bucket (l lists the configured prefix only, drv deletes) that
// are older than a day and that nothing names. With storage s3 (local is nil) original keys of files, those in the trash
// too, recorded variants and the queue of deletes name objects. With storage local (local is its driver) no row refers
// to the bucket and nothing drains the queue: everything old goes, but not before every file's original was read from
// the local disk with its size and SHA-256.
//
// It refuses, also to list, a database without files (a wrong data dir), with s3 a bucket that holds none of the
// database's originals (another bucket, or the database of another installation), and with local a database that still
// records uploaded variants (media migrate --to local, which forgets them, is not done).
//
// The server may run. An object is younger than a day while an upload, a trash or a restore has yet to make its row name
// it; keys carry random characters and are never used twice, so a row does not come to name an old object. The commands
// that can make one do so (media migrate, restore) run alone. Still the references are read again right before each
// delete. An incomplete listing deletes nothing. Several failed deletes in a row and a cancelled ctx end the run; any
// failed delete makes the result an error.
func Sweep(ctx context.Context, db *bun.DB, l storage.Lister, drv storage.Driver, local storage.Driver, o SweepOptions) error {
	const name = "media sweep"
	if o.Out == nil {
		o.Out = io.Discard
	}
	w := &sweep{db: db, drv: drv, local: local != nil, out: o.Out}
	if err := w.find(ctx, l, o.Now); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	var bytes int64
	for _, obj := range w.found {
		bytes += obj.Size
	}
	fmt.Fprintf(o.Out, "%s: %d objects, %d bytes that nothing names, older than 24 hours\n", name, len(w.found), bytes)
	for _, obj := range w.found {
		fmt.Fprintf(o.Out, "  %s\n", shownKey(obj.Key))
	}
	if len(w.found) == 0 {
		return nil
	}
	if !o.Yes {
		fmt.Fprintln(o.Out, "nothing was deleted; --yes deletes them")
		return nil
	}
	if local != nil {
		if err := checkLocal(ctx, db, local, o.Out); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	stop := w.delete(ctx)
	fmt.Fprintf(o.Out, "%s: %d of %d objects deleted, %d bytes", name, w.deleted, len(w.found), w.bytes)
	if w.kept > 0 {
		fmt.Fprintf(o.Out, ", %d kept (named meanwhile)", w.kept)
	}
	if w.failed > 0 {
		fmt.Fprintf(o.Out, ", %d failed", w.failed)
	}
	if n := len(w.found) - w.deleted - w.kept - w.failed; n > 0 {
		fmt.Fprintf(o.Out, ", %d not reached", n)
	}
	fmt.Fprintln(o.Out)
	switch {
	case stop != nil:
		return fmt.Errorf("%s: %w", name, stop)
	case w.failed > 0:
		return fmt.Errorf("%s: %d of %d objects were not deleted", name, w.failed, len(w.found))
	}
	return nil
}

// checkLocal fails unless the local disk holds every file's original.
func checkLocal(ctx context.Context, db *bun.DB, local storage.Driver, out io.Writer) error {
	problems, checked, err := NewStore(db, local, nil).Verify(ctx, false)
	if err != nil {
		return fmt.Errorf("nothing was deleted: the originals on the local disk could not be checked: %w", err)
	}
	if len(problems) == 0 {
		return nil
	}
	for _, p := range problems {
		fmt.Fprintf(out, "  %s  %s: %s\n", p.PID, shownKey(p.Key), p.Problem)
	}
	return fmt.Errorf("%d of %d originals are not on the local disk as their rows say; nothing was deleted (media migrate --to local brings them back)",
		len(problems), checked)
}

// sweep is a run of Sweep.
type sweep struct {
	db    *bun.DB
	drv   storage.Driver
	local bool
	out   io.Writer

	found                 []storage.Object // old, and named by nothing
	deleted, kept, failed int
	bytes                 int64 // deleted
}

// find lists the bucket, then drops what is named: a row that came meanwhile counts.
func (w *sweep) find(ctx context.Context, l storage.Lister, now time.Time) error {
	files, err := originals(ctx, w.db)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("no media rows: wrong data dir?")
	}
	if w.local {
		var n int
		if err := w.db.QueryRowContext(ctx, `SELECT count(*) FROM core_media_variants`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("the storage is local, but %d uploaded variants are recorded: run media migrate --to local first", n)
		}
	}
	keys := make(map[string]bool, len(files))
	for _, f := range files {
		keys[f.key] = true
	}
	var old []storage.Object
	ours := false
	err = l.List(ctx, func(o storage.Object) error {
		ours = ours || keys[o.Key]
		if !o.Modified.IsZero() && now.Sub(o.Modified) > sweepAge {
			old = append(old, o)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !w.local && !ours {
		return errors.New("the bucket holds none of the files of this database: wrong bucket, prefix or data dir?")
	}
	for batch := range slices.Chunk(old, sweepBatch) {
		named, err := w.named(ctx, batch)
		if err != nil {
			return err
		}
		for _, o := range batch {
			if !named[o.Key] {
				w.found = append(w.found, o)
			}
		}
	}
	return nil
}

// named says which of the objects something names.
func (w *sweep) named(ctx context.Context, batch []storage.Object) (map[string]bool, error) {
	keys := make([]string, len(batch))
	for i, o := range batch {
		keys[i] = o.Key
	}
	q, args := `SELECT object_key FROM core_media_variants WHERE object_key IN (?)`, []any{bun.In(keys)}
	if !w.local {
		q += ` UNION SELECT storage_key FROM core_media WHERE storage_key IN (?)
			UNION SELECT object_key FROM core_storage_deletes WHERE object_key IN (?)`
		args = append(args, bun.In(keys), bun.In(keys))
	}
	rows, err := w.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// delete deletes what was found; err is why it stopped before the last one.
func (w *sweep) delete(ctx context.Context) error {
	inRow := 0
	for _, o := range w.found {
		if err := ctx.Err(); err != nil {
			return err
		}
		named, err := w.named(ctx, []storage.Object{o})
		if err != nil {
			return err
		}
		if named[o.Key] {
			w.kept++
			continue
		}
		err = withFileTimeout(ctx, deleteTimeout, func(ctx context.Context) error { return w.drv.Delete(ctx, o.Key) })
		switch {
		case err == nil || errors.Is(err, storage.ErrNotFound):
			w.deleted++
			w.bytes += o.Size
			inRow = 0
			fmt.Fprintf(w.out, "deleted  %s\n", shownKey(o.Key))
		case ctx.Err() != nil:
			w.failed++
			return ctx.Err()
		default:
			w.failed++
			fmt.Fprintf(w.out, "not deleted  %s: %s\n", shownKey(o.Key), problemOf(err))
			if inRow++; inRow == storageFailures {
				return fmt.Errorf("stopped, %d deletes in a row failed: %w", inRow, err)
			}
		}
	}
	return nil
}
