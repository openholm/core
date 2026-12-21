package media

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"time"
)

// SinceMarker is the name of the last entry of a media tar: a file holding the newest updated_at the tar
// carries (RFC3339, UTC), which the puller keeps as the since of its next run.
const SinceMarker = ".since"

// tarRef is what a tar entry needs of a row.
type tarRef struct {
	pid, key  string
	sha256    string
	size      int64
	updatedAt time.Time
}

// WriteTar writes to w, as a tar, the originals (posters included, trashed files too: their bytes are kept)
// of every file whose updated_at is after since; the zero time means all. Entries are named by storage key
// (<site>/<yyyy>/<mm>/<pid>-<name>) with updated_at as the modification time, oldest first, and the last
// entry is SinceMarker. The marker is the newest updated_at, held back to 5 minutes before the pull began
// (overlap): a row stamped in the same second as the newest one, or committed late, is still fetched by the
// next pull, which only rewrites the same bytes. An original that cannot be read (missing, a storage that fails) or
// has other bytes than its row says, which must not replace the good copy a puller has, is left out and does not stop the others: the tar ends whole but without the marker, so a puller
// keeps its old since, and the error is a *SkippedError. Any other failure ends the tar at once, without the marker too.
// Files are chosen by the row's time, not the driver's: S3 has no useful mtime.
func (s *Store) WriteTar(ctx context.Context, w io.Writer, since time.Time) error {
	start := s.now().UTC().Truncate(time.Second) // before the query: nothing it misses is older than this
	from := ""
	if !since.IsZero() {
		from = since.UTC().Format(timeFormat)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT pid, storage_key, sha256, size, updated_at FROM core_media
		WHERE updated_at > ? ORDER BY updated_at, id`, from)
	if err != nil {
		return fmt.Errorf("media tar: %w", err)
	}
	var refs []tarRef
	newest := from
	for rows.Next() {
		var r tarRef
		var at string
		if err := rows.Scan(&r.pid, &r.key, &r.sha256, &r.size, &at); err != nil {
			rows.Close()
			return fmt.Errorf("media tar: %w", err)
		}
		if r.updatedAt, err = time.Parse(timeFormat, at); err != nil {
			rows.Close()
			return fmt.Errorf("media tar: time of %s: %w", r.pid, err)
		}
		refs, newest = append(refs, r), at
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("media tar: %w", err)
	}
	rows.Close() // the rows are not held open while the bytes stream
	marker := pullMarker(from, newest, start)

	tw := tar.NewWriter(w)
	var skipped []VerifyProblem
	for _, r := range refs {
		unreadable, err := s.tarFile(ctx, tw, r)
		if err != nil {
			return fmt.Errorf("media tar: %s (%s): %w", r.pid, r.key, err)
		}
		if unreadable != nil {
			skipped = append(skipped, badOriginal{original{pid: r.pid, key: r.key}, unreadable}.problem())
		}
	}
	if len(skipped) > 0 {
		if err := tw.Close(); err != nil {
			return fmt.Errorf("media tar: %w", err)
		}
		return &SkippedError{Files: skipped, Of: len(refs)}
	}
	marker += "\n"
	if err := tw.WriteHeader(&tar.Header{Name: SinceMarker, Mode: 0o644, Size: int64(len(marker)), ModTime: time.Unix(0, 0)}); err != nil {
		return fmt.Errorf("media tar: %w", err)
	}
	if _, err := io.WriteString(tw, marker); err != nil {
		return fmt.Errorf("media tar: %w", err)
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("media tar: %w", err)
	}
	return nil
}

// pullOverlap is how far behind the start of a pull its marker stays while uploads are recent.
const pullOverlap = 5 * time.Minute

// pullMarker returns max(from, min(newest, start - pullOverlap)) as text; "" counts as the epoch. A quiet
// library (newest older than the overlap) gives newest, so the next pull is empty.
func pullMarker(from, newest string, start time.Time) string {
	parse := func(s string) time.Time {
		if s == "" {
			return time.Unix(0, 0).UTC()
		}
		t, err := time.Parse(timeFormat, s)
		if err != nil {
			return time.Unix(0, 0).UTC()
		}
		return t
	}
	m, f := parse(newest), parse(from)
	if lim := start.Add(-pullOverlap); m.After(lim) {
		m = lim
	}
	if m.Before(f) {
		m = f
	}
	return m.Format(timeFormat)
}

// SkippedError is a media tar that is whole but for Files, whose originals could not be read or are wrong, of the Of it was to hold.
type SkippedError struct {
	Files []VerifyProblem
	Of    int
}

func (e *SkippedError) Error() string {
	return fmt.Sprintf("media tar: %d of %d files could not be read, or have other bytes than their rows say, and are not in it", len(e.Files), e.Of)
}

// tarFile adds one original. Its bytes are all read before its header is written, so an unreadable one leaves no half
// entry behind; err is not the file's fault and ends the tar.
func (s *Store) tarFile(ctx context.Context, tw *tar.Writer, r tarRef) (unreadable, err error) {
	tmp, err := os.CreateTemp(s.tmpDir, "openholm-tar-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	var local error // of the temp file
	sum := sha256.New()
	unreadable = withFileTimeout(ctx, s.fileTimeout, func(ctx context.Context) error {
		f, err := s.drv.Open(ctx, r.key)
		if err != nil {
			return err
		}
		defer f.Close()
		n, err := f.Seek(0, io.SeekEnd)
		if err == nil && n == r.size {
			if _, err = f.Seek(0, io.SeekStart); err == nil {
				n, err = io.Copy(io.MultiWriter(localWriter{tmp, &local}, sum), io.LimitReader(f, r.size+1))
			}
		}
		if err == nil && n != r.size {
			err = wrongSize(n, original{size: r.size})
		}
		if err == nil && hex.EncodeToString(sum.Sum(nil)) != r.sha256 {
			err = errWrongHash
		}
		return err
	})
	switch {
	case local != nil:
		return nil, local
	case unreadable != nil && ctx.Err() != nil:
		return nil, ctx.Err()
	case unreadable != nil:
		return unreadable, nil
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := tw.WriteHeader(&tar.Header{Name: r.key, Mode: 0o644, Size: r.size, ModTime: r.updatedAt}); err != nil {
		return nil, err
	}
	_, err = io.Copy(tw, tmp)
	return nil, err
}

// localWriter keeps the error of a write in err, to tell it from one of the reads.
type localWriter struct {
	w   io.Writer
	err *error
}

func (l localWriter) Write(p []byte) (int, error) {
	n, err := l.w.Write(p)
	if err != nil {
		*l.err = err
	}
	return n, err
}
