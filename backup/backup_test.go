package backup

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
)

// openDB opens a WAL database at path via the core opener.
func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	dbtest.SQLiteOnly(t) // backups copy the SQLite file
	d, err := db.Open(context.Background(), db.Options{Path: path})
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { d.Close() })
	return d.DB
}

// seed creates table x and inserts one row with value v.
func seed(t *testing.T, d *sql.DB, v string) {
	t.Helper()
	if _, err := d.Exec(`CREATE TABLE x (v TEXT)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO x (v) VALUES (?)`, v); err != nil {
		t.Fatalf("insert: %v", err)
	}
}

func readRow(t *testing.T, path string) string {
	t.Helper()
	d, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer d.Close()
	var v string
	if err := d.QueryRow(`SELECT v FROM x`).Scan(&v); err != nil {
		t.Fatalf("select: %v", err)
	}
	return v
}

func touch(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestCreateNamesAndCopies(t *testing.T) {
	tmp := t.TempDir()
	d := openDB(t, filepath.Join(tmp, "openholm.db"))
	seed(t, d, "one")

	now := time.Date(2026, 11, 14, 10, 20, 30, 0, time.UTC)
	dir := filepath.Join(tmp, "backups", "nested")
	got, err := Create(context.Background(), d, dir, Manual, now)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.HasSuffix(got, "openholm-2026-11-14T10-20-30Z-manual.db") {
		t.Fatalf("unexpected name %q", got)
	}
	if v := readRow(t, got); v != "one" {
		t.Fatalf("backup row = %q, want one", v)
	}
}

func TestCreateRefusesExisting(t *testing.T) {
	tmp := t.TempDir()
	d := openDB(t, filepath.Join(tmp, "openholm.db"))
	seed(t, d, "one")

	now := time.Date(2026, 11, 14, 10, 20, 30, 0, time.UTC)
	dir := filepath.Join(tmp, "backups")
	first, err := Create(context.Background(), d, dir, Daily, now)
	if err != nil {
		t.Fatalf("first Create: %v", err)
	}
	before, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(context.Background(), d, dir, Daily, now); err == nil {
		t.Fatal("second Create with same name succeeded, want error")
	}
	after, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("existing backup was modified")
	}
}

func fileName(r Reason, i int) string {
	ts := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Hour)
	return fmt.Sprintf("openholm-%s-%s.db", ts.Format("2006-01-02T15-04-05Z"), r)
}

func TestPruneKeepsNewestPerReason(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 16; i++ {
		touch(t, dir, fileName(Daily, i))
	}
	for i := 0; i < 12; i++ {
		touch(t, dir, fileName(Premigrate, i))
	}
	other := touch(t, dir, "notes.txt")

	if err := Prune(dir, Keep); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	for i := 0; i < 16; i++ {
		want := i >= 2
		if got := exists(filepath.Join(dir, fileName(Daily, i))); got != want {
			t.Errorf("daily %d exists=%v want %v", i, got, want)
		}
	}
	for i := 0; i < 12; i++ {
		want := i >= 2
		if got := exists(filepath.Join(dir, fileName(Premigrate, i))); got != want {
			t.Errorf("premigrate %d exists=%v want %v", i, got, want)
		}
	}
	if !exists(other) {
		t.Error("unrelated file was removed")
	}
}

func TestPruneProtects(t *testing.T) {
	dir := t.TempDir()
	var oldest string
	for i := 0; i < 11; i++ {
		p := touch(t, dir, fileName(Premigrate, i))
		if i == 0 {
			oldest = p
		}
	}
	if err := Prune(dir, Keep, oldest); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if !exists(oldest) {
		t.Fatal("protected file was deleted")
	}
	n := 0
	for i := 0; i < 11; i++ {
		if exists(filepath.Join(dir, fileName(Premigrate, i))) {
			n++
		}
	}
	if n != 11 {
		t.Fatalf("premigrate files left = %d, want 11 (10 newest + protected)", n)
	}
}

func TestRestoreReplacesDB(t *testing.T) {
	tmp := t.TempDir()
	livePath := filepath.Join(tmp, "openholm.db")
	live := openDB(t, livePath)
	// Keep rows in the WAL so a real, internally valid -wal exists.
	if _, err := live.Exec(`PRAGMA wal_autocheckpoint=0`); err != nil {
		t.Fatal(err)
	}
	seed(t, live, "a")
	walBytes, err := os.ReadFile(livePath + "-wal")
	if err != nil || len(walBytes) == 0 {
		t.Fatalf("expected non-empty -wal fixture, err=%v len=%d", err, len(walBytes))
	}

	src := openDB(t, filepath.Join(tmp, "src.db"))
	seed(t, src, "b")
	backupFile, err := Create(context.Background(), src, filepath.Join(tmp, "backups"), Manual,
		time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Caller contract: close every handle before Restore; put the real WAL back as a stale side file.
	live.Close()
	if err := os.WriteFile(livePath+"-wal", walBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(livePath+"-shm", []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Restore(livePath, backupFile); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for _, s := range []string{"-wal", "-shm", ".restore"} {
		if exists(livePath + s) {
			t.Errorf("%s still exists", livePath+s)
		}
	}

	// Open read-write (as the app does) so any leftover WAL would be replayed.
	d := openDB(t, livePath)
	var v, check string
	if err := d.QueryRow(`SELECT v FROM x`).Scan(&v); err != nil || v != "b" {
		t.Fatalf("row after restore = %q err=%v, want b", v, err)
	}
	if err := d.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check = %q err=%v", check, err)
	}

	// Verification must not leave side files next to the backup.
	ents, err := os.ReadDir(filepath.Dir(backupFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 {
		t.Errorf("backup dir has %d entries, want 1", len(ents))
	}
}

func TestRestoreFailsWhenWALNotRemovable(t *testing.T) {
	tmp := t.TempDir()
	livePath := filepath.Join(tmp, "openholm.db")
	live := openDB(t, livePath)
	seed(t, live, "a")
	live.Close()

	src := openDB(t, filepath.Join(tmp, "src.db"))
	seed(t, src, "b")
	backupFile, err := Create(context.Background(), src, filepath.Join(tmp, "backups"), Manual,
		time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// A non-empty directory named -wal cannot be removed with os.Remove.
	walDir := livePath + "-wal"
	if err := os.MkdirAll(filepath.Join(walDir, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatal(err)
	}

	if err := Restore(livePath, backupFile); err == nil {
		t.Fatal("Restore succeeded, want error")
	}
	after, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("live db bytes changed")
	}
	if exists(livePath + ".restore") {
		t.Fatal(".restore left behind")
	}
}

func TestRestoreRejectsNonSQLite(t *testing.T) {
	tmp := t.TempDir()
	livePath := filepath.Join(tmp, "openholm.db")
	live := openDB(t, livePath)
	seed(t, live, "a")
	live.Close()

	before, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(tmp, "bad.db")
	if err := os.WriteFile(bad, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Restore(livePath, bad); err == nil {
		t.Fatal("Restore of non-SQLite file succeeded, want error")
	}
	after, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("live db bytes changed")
	}
	if exists(livePath + ".restore") {
		t.Fatal(".restore left behind")
	}
}

func TestNextDaily(t *testing.T) {
	cases := []struct{ in, want string }{
		{"2026-11-14T03:29:59Z", "2026-11-14T03:30:00Z"},
		{"2026-11-14T03:30:00Z", "2026-11-15T03:30:00Z"},
		{"2026-11-14T23:00:00Z", "2026-11-15T03:30:00Z"},
		{"2026-11-30T23:00:00Z", "2026-12-01T03:30:00Z"},
	}
	for _, c := range cases {
		in, _ := time.Parse(time.RFC3339, c.in)
		want, _ := time.Parse(time.RFC3339, c.want)
		if got := NextDaily(in); !got.Equal(want) {
			t.Errorf("NextDaily(%s) = %s, want %s", c.in, got.Format(time.RFC3339), c.want)
		}
	}
}

func TestStamp(t *testing.T) {
	want := time.Date(2026, 11, 14, 10, 0, 5, 0, time.UTC)
	for _, f := range []string{"openholm-2026-11-14T10-00-05Z-manual.db", "/data/backups/openholm-2026-11-14T10-00-05Z-premigrate.db"} {
		if got, ok := Stamp(f); !ok || !got.Equal(want) {
			t.Errorf("Stamp(%q) = %v, %v; want %v", f, got, ok, want)
		}
	}
	for _, f := range []string{"copy.db", "openholm-2026-11-14T10-00-05Z.db", "openholm-nope-manual.db"} {
		if _, ok := Stamp(f); ok {
			t.Errorf("Stamp(%q) ok, want not a backup name", f)
		}
	}
}

// The copy is changed before it takes the database's place: a change that fails leaves the database as it was.
func TestRestoreWith(t *testing.T) {
	tmp := t.TempDir()
	livePath := filepath.Join(tmp, "openholm.db")
	live := openDB(t, livePath)
	seed(t, live, "a")
	live.Close()
	src := openDB(t, filepath.Join(tmp, "src.db"))
	seed(t, src, "b")
	file, err := Create(context.Background(), src, filepath.Join(tmp, "backups"), Manual, time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatal(err)
	}
	clean := func() {
		t.Helper()
		for _, s := range []string{".restore", ".restore-wal", ".restore-shm"} {
			if exists(livePath + s) {
				t.Errorf("%s left behind", s)
			}
		}
	}
	change := func(path string) error {
		d, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
		if err != nil {
			return err
		}
		defer d.Close()
		_, err = d.Exec(`UPDATE x SET v = 'c'`)
		return err
	}
	boom := errors.New("boom")
	for name, prepare := range map[string]func(string) error{
		"fails": func(path string) error { return errors.Join(change(path), boom) },
		// A change that stays in the copy's WAL would be lost with the rename.
		"left open": func(path string) error {
			d := openDB(t, path)
			if _, err := d.Exec(`PRAGMA wal_autocheckpoint=0`); err != nil {
				return err
			}
			_, err := d.Exec(`UPDATE x SET v = 'c'`)
			return err
		},
	} {
		if err := RestoreWith(livePath, file, prepare); err == nil {
			t.Errorf("%s: no error", name)
		}
		if after, err := os.ReadFile(livePath); err != nil || !bytes.Equal(before, after) {
			t.Errorf("%s: the database changed (%v)", name, err)
		}
		clean()
	}
	if err := RestoreWith(livePath, file, change); err != nil {
		t.Fatal(err)
	}
	clean()
	d := openDB(t, livePath)
	var v string
	if err := d.QueryRow(`SELECT v FROM x`).Scan(&v); err != nil || v != "c" {
		t.Errorf("v = %q %v", v, err)
	}
}

// hotJournal is the rollback journal of another database, with a change that was not committed.
func hotJournal(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "other.db")
	d, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(DELETE)&_pragma=cache_size(20)")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.SetMaxOpenConns(1)
	if _, err := d.Exec(`CREATE TABLE other (v TEXT)`); err != nil {
		t.Fatal(err)
	}
	seed(t, d, strings.Repeat("z", 100))
	if _, err := d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 2000) INSERT INTO x SELECT hex(randomblob(100)) FROM n`); err != nil {
		t.Fatal(err)
	}
	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE x SET v = v || 'y'`); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path + "-journal")
	if err != nil || len(b) < 4096 || b[0] == 0 {
		t.Fatalf("no hot journal: %d bytes, %v", len(b), err)
	}
	return b
}

// What a restore that was cut short left beside the copy is not played into the next one, nor what lies beside the database.
func TestRestoreWithLeftoverJournal(t *testing.T) {
	journal := hotJournal(t)
	for _, beside := range []string{".restore-journal", "-journal"} {
		t.Run(beside, func(t *testing.T) {
			tmp := t.TempDir()
			livePath := filepath.Join(tmp, "openholm.db")
			src := openDB(t, filepath.Join(tmp, "src.db"))
			seed(t, src, "b")
			// Pages for the ones of the journal to go over.
			if _, err := src.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 4000) INSERT INTO x SELECT printf('%0100d', i) FROM n`); err != nil {
				t.Fatal(err)
			}
			file, err := Create(context.Background(), src, filepath.Join(tmp, "backups"), Manual, time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC))
			if err != nil {
				t.Fatal(err)
			}
			for path, body := range map[string][]byte{livePath: []byte("old"), livePath + beside: journal} {
				if err := os.WriteFile(path, body, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			err = RestoreWith(livePath, file, func(path string) error {
				d, err := sql.Open("sqlite", "file:"+path)
				if err != nil {
					return err
				}
				_, err = d.Exec(`UPDATE x SET v = v || 'c' WHERE v = 'b'`)
				return errors.Join(err, d.Close())
			})
			if err != nil {
				t.Fatal(err)
			}
			d := openDB(t, livePath)
			var v string
			if err := d.QueryRow(`SELECT v FROM x`).Scan(&v); err != nil || v != "bc" {
				t.Errorf("v = %q %v", v, err)
			}
			var n, sum int
			if err := d.QueryRow(`SELECT count(*), sum(CAST(v AS INTEGER)) FROM x`).Scan(&n, &sum); err != nil || n != 4001 || sum != 4000*4001/2 {
				t.Errorf("%d rows, sum %d, %v", n, sum, err)
			}
			if err := d.QueryRow(`PRAGMA integrity_check`).Scan(&v); err != nil || v != "ok" {
				t.Errorf("integrity_check = %q %v", v, err)
			}
			for _, s := range []string{"-journal", ".restore", ".restore-journal", ".restore-wal", ".restore-shm"} {
				if exists(livePath + s) {
					t.Errorf("%s left behind", s)
				}
			}
		})
	}
}

// A copy that the change damaged does not take the database's place, nor does one whose change was not finished.
func TestRestoreWithDamagedCopy(t *testing.T) {
	tmp := t.TempDir()
	livePath := filepath.Join(tmp, "openholm.db")
	src := openDB(t, filepath.Join(tmp, "src.db"))
	seed(t, src, "b")
	file, err := Create(context.Background(), src, filepath.Join(tmp, "backups"), Manual, time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(livePath, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	journal := hotJournal(t)
	for name, prepare := range map[string]func(string) error{
		"damaged": func(path string) error {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for i := 4096; i < len(b); i++ {
				b[i] = 0xff
			}
			return os.WriteFile(path, b, 0o644)
		},
		"journal left": func(path string) error { return os.WriteFile(path+"-journal", journal, 0o644) },
	} {
		if err := RestoreWith(livePath, file, prepare); err == nil {
			t.Errorf("%s: no error", name)
		}
		if b, err := os.ReadFile(livePath); err != nil || string(b) != "old" {
			t.Errorf("%s: the database is %d bytes, %v", name, len(b), err)
		}
		for _, s := range []string{".restore", ".restore-journal", ".restore-wal", ".restore-shm"} {
			if exists(livePath + s) {
				t.Errorf("%s: %s left behind", name, s)
			}
		}
	}
}
