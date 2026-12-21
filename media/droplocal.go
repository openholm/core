package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// DropLocal deletes, with yes, the originals in the directory local (a storage.LocalFiles) that are in the bucket remote
// too: files that rows name, with the rows' size and SHA-256 on both sides, all read. Without yes it only says which.
// Everything else stays and is listed: what no row names (a file trashed before the move to s3 has another key there),
// what is wrong here or there, and links. A file that a row names and that is not deleted for such a reason makes the
// result an error. A bucket that fails for several files in a row, a cancelled ctx and the database end the run.
//
// Only with storage s3. The server may run: it does not use the directory then. Right before a delete the file is read
// again and the rows naming it are; the bucket's copy, read just before, goes only with a change of its row, which is
// the admin's and keeps or drops the file for a reason of its own.
func DropLocal(ctx context.Context, db *bun.DB, local, remote storage.Driver, yes bool, out io.Writer) error {
	const name = "media drop-local"
	files, ok := local.(*storage.LocalFiles)
	if !ok {
		return fmt.Errorf("%s: %T follows links", name, local)
	}
	var there []storage.Object
	if err := files.List(ctx, func(o storage.Object) error { there = append(there, o); return nil }); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	d := &drop{db: db, local: files, remote: remote, yes: yes, out: out}
	var stop error
	for _, o := range there {
		if stop = d.object(ctx, o); stop != nil {
			break
		}
	}
	what := "deleted"
	if !yes {
		what = "would be deleted"
	}
	fmt.Fprintf(out, "%s: %d files %s (%d bytes), %d kept that no file names, %d kept that the bucket does not hold or that are wrong", name, d.files, what,
		d.bytes, d.unnamed, d.wrong)
	if d.changed > 0 {
		fmt.Fprintf(out, ", %d kept that changed meanwhile", d.changed)
	}
	if n := len(there) - d.files - d.unnamed - d.wrong - d.changed; n > 0 {
		fmt.Fprintf(out, ", %d not reached", n)
	}
	fmt.Fprintln(out)
	switch {
	case stop != nil:
		return fmt.Errorf("%s: %w", name, stop)
	case d.wrong > 0:
		return fmt.Errorf("%s: %d files should match the bucket and do not", name, d.wrong)
	}
	return nil
}

// drop is a run of DropLocal.
type drop struct {
	db     *bun.DB
	local  *storage.LocalFiles
	remote storage.Driver
	yes    bool
	out    io.Writer

	files                   int // deleted, or to delete
	bytes                   int64
	unnamed, wrong, changed int // kept
	inRow                   int // files in a row the bucket failed for
}

// object looks at one local file and deletes it when it may; err ends the run.
func (d *drop) object(ctx context.Context, o storage.Object) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rows, err := d.named(ctx, o.Key)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		d.unnamed++
		d.keep(o.Key, "no file names it")
		return nil
	}
	err = d.check(ctx, "in the bucket", d.remote, o.Key, rows)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		d.wrong++
		d.keep(o.Key, problemOf(err))
		if wrongObject(err) {
			d.inRow = 0
		} else if d.inRow++; d.inRow == storageFailures {
			return fmt.Errorf("the bucket failed for %d files in a row: %w", d.inRow, err)
		}
		return nil
	}
	d.inRow = 0
	if err := d.check(ctx, "on the disk", d.local, o.Key, rows); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		d.wrong++
		d.keep(o.Key, problemOf(err))
		return nil
	}
	if !d.yes {
		d.files++
		d.bytes += o.Size
		fmt.Fprintf(d.out, "would delete  %s\n", shownKey(o.Key))
		return nil
	}
	now, err := d.named(ctx, o.Key)
	if err != nil {
		return err
	}
	if !slices.Equal(now, rows) {
		d.changed++
		d.keep(o.Key, "its file changed meanwhile")
		return nil
	}
	if err := d.local.Delete(ctx, o.Key); err != nil {
		d.wrong++
		d.keep(o.Key, problemOf(err))
		return nil
	}
	d.files++
	d.bytes += o.Size
	fmt.Fprintf(d.out, "deleted  %s\n", shownKey(o.Key))
	return nil
}

func (d *drop) keep(key, why string) { fmt.Fprintf(d.out, "kept  %s: %s\n", shownKey(key), why) }

// check reads the object key of one side and fails unless it holds the bytes of all rows.
func (d *drop) check(ctx context.Context, where string, drv storage.Driver, key string, rows []original) error {
	for _, f := range rows {
		err := withFileTimeout(ctx, fileTimeout, func(ctx context.Context) error { return checkObject(ctx, drv, key, f) })
		if errors.Is(err, storage.ErrNotFound) {
			return missingError{where}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	return nil
}

// missingError is storage.ErrNotFound, told as "missing in the bucket".
type missingError struct{ where string }

func (e missingError) Error() string { return "missing " + e.where }
func (e missingError) Unwrap() error { return storage.ErrNotFound }

// named are the files, those in the trash too, whose original is key.
func (d *drop) named(ctx context.Context, key string) ([]original, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT `+originalColumns+` FROM core_media WHERE storage_key = ? ORDER BY id`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOriginals(rows)
}
