// Package backup creates, prunes and restores SQLite database backups.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Reason says why a backup was taken; it is part of the file name.
type Reason string

const (
	Premigrate Reason = "premigrate"
	Daily      Reason = "daily"
	Manual     Reason = "manual"
	Prerestore Reason = "prerestore"
)

// Keep is the default retention: how many newest files to keep per reason.
var Keep = map[Reason]int{Daily: 14, Premigrate: 10, Manual: 10, Prerestore: 10}

const (
	stampLayout  = "2006-01-02T15-04-05Z"
	sqliteHeader = "SQLite format 3\x00"
)

// Create runs VACUUM INTO dir/openholm-<now UTC>-<r>.db (mkdir -p dir); error if the file exists.
func Create(ctx context.Context, db *sql.DB, dir string, r Reason, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("openholm-%s-%s.db", now.UTC().Format(stampLayout), r))
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("backup %s already exists", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("stat backup: %w", err)
	}
	// Bound parameter, so the path needs no quoting.
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		os.Remove(path) // drop a partial file; path did not exist before
		return "", fmt.Errorf("vacuum into %s: %w", path, err)
	}
	return path, nil
}

// Prune keeps the newest keep[r] files of each reason (by name), never deleting any path in protect.
// Files that do not match openholm-<stamp>-<reason>.db, or whose reason is not in keep, are left alone.
func Prune(dir string, keep map[Reason]int, protect ...string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read backup dir: %w", err)
	}
	protected := make(map[string]bool, len(protect))
	for _, p := range protect {
		if abs, err := filepath.Abs(p); err == nil {
			protected[abs] = true
		}
	}

	byReason := map[Reason][]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		r, ok := parseReason(e.Name())
		if !ok {
			continue
		}
		if _, ok := keep[r]; !ok {
			continue
		}
		byReason[r] = append(byReason[r], e.Name())
	}

	for r, names := range byReason {
		// Stamps are fixed-width UTC, so name order is time order.
		sort.Strings(names)
		n := keep[r]
		if n < 0 {
			n = 0
		}
		if len(names) <= n {
			continue
		}
		for _, name := range names[:len(names)-n] {
			path := filepath.Join(dir, name)
			if abs, err := filepath.Abs(path); err == nil && protected[abs] {
				continue
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove %s: %w", path, err)
			}
		}
	}
	return nil
}

// parseReason extracts the reason from openholm-<stamp>-<reason>.db.
func parseReason(name string) (Reason, bool) {
	_, r, ok := parseName(name)
	return r, ok
}

// Stamp returns the time in a backup file name openholm-<stamp>-<reason>.db (any directory).
func Stamp(file string) (time.Time, bool) {
	t, _, ok := parseName(filepath.Base(file))
	return t, ok
}

func parseName(name string) (time.Time, Reason, bool) {
	rest, ok := strings.CutPrefix(name, "openholm-")
	if !ok {
		return time.Time{}, "", false
	}
	rest, ok = strings.CutSuffix(rest, ".db")
	if !ok || len(rest) <= len(stampLayout)+1 || rest[len(stampLayout)] != '-' {
		return time.Time{}, "", false
	}
	stamp, reason := rest[:len(stampLayout)], rest[len(stampLayout)+1:]
	t, err := time.Parse(stampLayout, stamp)
	if err != nil {
		return time.Time{}, "", false
	}
	return t, Reason(reason), reason != ""
}

// Restore is RestoreWith without a change.
func Restore(dbPath, file string) error { return RestoreWith(dbPath, file, nil) }

// RestoreWith checks file is a sound SQLite DB (header + PRAGMA integrity_check = ok), copies it to
// dbPath+".restore" and fsyncs, removes dbPath+"-wal", "-shm" and "-journal", then renames the copy over dbPath.
// The side files go first: a stale WAL or journal left next to the restored DB would be replayed over it.
// prepare, when set, changes the copy before the rename, so dbPath never holds the backup without the change; it opens
// and closes the database at path. The changed copy is checked as file was. A failure of either leaves dbPath as it was.
// The caller must have closed every handle on dbPath.
func RestoreWith(dbPath, file string, prepare func(path string) error) error {
	if err := verify(file); err != nil {
		return fmt.Errorf("verify %s: %w", file, err)
	}

	dir := filepath.Dir(dbPath)
	tmp := dbPath + ".restore"
	if err := copySync(file, tmp); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("copy backup: %w", err)
	}
	if err := prepareCopy(tmp, prepare); err != nil {
		_ = removeSide(tmp)
		os.Remove(tmp)
		return err
	}
	if err := removeSide(dbPath); err != nil {
		os.Remove(tmp)
		return err
	}
	syncDir(dir)
	if err := os.Rename(tmp, dbPath); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("replace database: %w", err)
	}
	syncDir(dir)
	return nil
}

// prepareCopy runs prepare on the copy at path, checks the result and syncs it. A change that is only in the copy's WAL,
// or half done in its journal, is an error: the rename would lose the one and keep the half of the other.
func prepareCopy(path string, prepare func(path string) error) error {
	if prepare == nil {
		return nil
	}
	// Side files of a restore that was cut short would be replayed over the copy.
	if err := removeSide(path); err != nil {
		return err
	}
	if err := prepare(path); err != nil {
		return fmt.Errorf("change the copy: %w", err)
	}
	for _, s := range []string{"-wal", "-journal"} {
		if fi, err := os.Stat(path + s); err == nil && fi.Size() > 0 {
			return errors.New("change the copy: it is still open")
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("change the copy: %w", err)
		}
	}
	if err := verify(path); err != nil {
		return fmt.Errorf("verify the changed copy: %w", err)
	}
	if err := removeSide(path); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("change the copy: %w", err)
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("change the copy: %w", err)
	}
	return nil
}

// removeSide deletes dbPath-wal, dbPath-shm and dbPath-journal; a missing file is fine.
func removeSide(dbPath string) error {
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(dbPath + s); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", dbPath+s, err)
		}
	}
	return nil
}

// verify checks the SQLite header and runs integrity_check on a read-only handle.
func verify(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	hdr := make([]byte, len(sqliteHeader))
	_, err = io.ReadFull(f, hdr)
	f.Close()
	if err != nil || string(hdr) != sqliteHeader {
		return errors.New("not a SQLite database")
	}

	d, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
	if err != nil {
		return err
	}
	defer d.Close()
	var res string
	if err := d.QueryRow(`PRAGMA integrity_check`).Scan(&res); err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("integrity check: %s", res)
	}
	return nil
}

func copySync(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// syncDir fsyncs a directory so the rename is durable; best effort.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// NextDaily returns the first 03:30:00 UTC strictly after now.
func NextDaily(now time.Time) time.Time {
	u := now.UTC()
	t := time.Date(u.Year(), u.Month(), u.Day(), 3, 30, 0, 0, time.UTC)
	if !t.After(u) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}
