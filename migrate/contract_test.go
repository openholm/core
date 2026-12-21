package migrate

import (
	"context"
	"io/fs"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/internal/coremig"
)

// both files each migration under sqlite/ and postgres/ with the same text: the test SQL is portable.
func both(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys["sqlite/"+name] = &fstest.MapFile{Data: []byte(body)}
		fsys["postgres/"+name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

// cSet has an expand file 1 and a contract file 2.
func cSet() Set {
	return Set{Owner: "c", FS: both(map[string]string{
		"00001_t.sql":    "-- +goose Up\nCREATE TABLE c_t (x INTEGER);\n",
		"00002_drop.sql": ContractMark + "\n-- +goose Up\nCREATE TABLE c_v2 (x INTEGER);\n",
	})}
}

type mark struct {
	Version  int64 `bun:"version"`
	Contract bool  `bun:"contract"`
}

func marks(t *testing.T, d *bun.DB, owner string) []mark {
	t.Helper()
	var out []mark
	if err := d.NewRaw(`SELECT version, contract FROM `+MarksTable+` WHERE owner = ? ORDER BY version`, owner).
		Scan(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestIsContract(t *testing.T) {
	for _, c := range []struct {
		body string
		want bool
	}{
		{"-- openholm:contract\n-- +goose Up\nDROP TABLE x;\n", true},
		{"-- openholm:contract\r\n-- +goose Up\r\n", true},
		{"  -- openholm:contract  \n-- +goose Up\n", true},
		{"-- openholm:contract", true},
		{"-- +goose Up\n-- openholm:contract\nDROP TABLE x;\n", false}, // only the first line counts
		{"-- openholm:contracts\n-- +goose Up\n", false},
		{"", false},
	} {
		if got := IsContract([]byte(c.body)); got != c.want {
			t.Errorf("IsContract(%q) = %v, want %v", c.body, got, c.want)
		}
	}
}

// Up records a mark for every file of a set, contract when its first line says so; the core's own files are all
// expand files.
func TestUpRecordsMarks(t *testing.T) {
	ctx := context.Background()
	d := openDB(t)
	core := Set{Owner: "core", FS: coremig.FS}
	if err := Up(ctx, d, []Set{core, cSet()}); err != nil {
		t.Fatal(err)
	}
	if got, want := marks(t, d, "c"), []mark{{1, false}, {2, true}}; !reflect.DeepEqual(got, want) {
		t.Errorf("marks of c = %+v, want %+v", got, want)
	}
	st, err := Status(ctx, d, []Set{core})
	if err != nil {
		t.Fatal(err)
	}
	cm := marks(t, d, "core")
	if len(cm) == 0 || cm[len(cm)-1].Version != st[0].Latest {
		t.Fatalf("marks of core = %+v, want up to %d", cm, st[0].Latest)
	}
	// Only 00021 (Translator role removed) breaks the release before it.
	for _, m := range cm {
		if m.Contract != (m.Version == 21) {
			t.Errorf("core %d contract = %v", m.Version, m.Contract)
		}
	}
	// Again: nothing pending, nothing changes.
	if err := Up(ctx, d, []Set{core, cSet()}); err != nil {
		t.Fatal(err)
	}
	if got := marks(t, d, "c"); len(got) != 2 {
		t.Errorf("marks of c after a second Up = %+v", got)
	}
}

// On the run that creates the marks table (the core's first) a failing file still leaves the marks: a contract file
// among them is known to every later start.
func TestUpFailingFirstRunWritesMarks(t *testing.T) {
	ctx := context.Background()
	d := openDB(t)
	fsys := fstest.MapFS{}
	if err := fs.WalkDir(coremig.FS, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(coremig.FS, p)
		fsys[p] = &fstest.MapFile{Data: b}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	bad := ContractMark + "\n-- +goose Up\nCREATE TABLE core_x (x INTEGER);\nINSERT INTO no_such_table VALUES (1);\n"
	fsys["sqlite/09999_bad.sql"] = &fstest.MapFile{Data: []byte(bad)}
	fsys["postgres/09999_bad.sql"] = &fstest.MapFile{Data: []byte(bad)}
	if err := Up(ctx, d, []Set{{Owner: "core", FS: fsys}}); err == nil {
		t.Fatal("Up with a failing file succeeded")
	}
	cm := marks(t, d, "core")
	if len(cm) == 0 || cm[len(cm)-1] != (mark{9999, true}) {
		t.Errorf("marks of core = %+v, want the failing contract file 9999 among them", cm)
	}
}

// A mark is written before its file is applied, so a run cut right after a contract file still leaves the mark; a
// mark above the applied version is not counted.
func TestContractsCountAppliedOnly(t *testing.T) {
	ctx := context.Background()
	d := openDB(t)
	core := Set{Owner: "core", FS: coremig.FS}
	if err := Up(ctx, d, []Set{core}); err != nil {
		t.Fatal(err)
	}
	broken := cSet()
	broken.FS.(fstest.MapFS)["sqlite/00002_drop.sql"].Data = []byte(ContractMark + "\n-- +goose Up\nINSERT INTO no_such_table VALUES (1);\n")
	broken.FS.(fstest.MapFS)["postgres/00002_drop.sql"].Data = []byte(ContractMark + "\n-- +goose Up\nINSERT INTO no_such_table VALUES (1);\n")
	if err := Up(ctx, d, []Set{core, broken}); err == nil {
		t.Fatal("want the broken file to fail")
	}
	if got, want := marks(t, d, "c"), []mark{{1, false}, {2, true}}; !reflect.DeepEqual(got, want) {
		t.Errorf("marks of c = %+v, want %+v (written before the files ran)", got, want)
	}
	if v, _ := Version(ctx, d, "c"); v != 1 {
		t.Fatalf("Version(c) = %d, want 1", v)
	}
	got, err := Contracts(ctx, d, "c", 0, 1)
	if err != nil || len(got) != 0 {
		t.Errorf("Contracts(c, 0, 1) = %v, %v; want none", got, err)
	}

	if err := Up(ctx, d, []Set{core, cSet()}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		above, upTo int64
		want        []int64
	}{{0, 2, []int64{2}}, {1, 2, []int64{2}}, {2, 2, nil}, {0, 1, nil}} {
		got, err := Contracts(ctx, d, "c", c.above, c.upTo)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Contracts(c, %d, %d) = %v, want %v", c.above, c.upTo, got, c.want)
		}
	}
	// An owner without marks has none.
	if got, err := Contracts(ctx, d, "nobody", 0, 9); err != nil || len(got) != 0 {
		t.Errorf("Contracts(nobody) = %v, %v", got, err)
	}
}

func TestPendingContracts(t *testing.T) {
	d := openDB(t)
	dia := db.DialectOf(d)
	for _, c := range []struct {
		current int64
		want    []int64
	}{{0, []int64{2}}, {1, []int64{2}}, {2, nil}} {
		got, err := PendingContracts(dia, cSet(), c.current)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("PendingContracts(c, %d) = %v, want %v", c.current, got, c.want)
		}
	}
}

// Status only reads: it makes no version table.
func TestStatusReadsOnly(t *testing.T) {
	ctx := context.Background()
	d := openDB(t)
	a := Set{Owner: "a", FS: sub(t, "a")}
	st, err := Status(ctx, d, []Set{a})
	if err != nil {
		t.Fatal(err)
	}
	if want := []OwnerStatus{{Owner: "a", Current: 0, Latest: 1}}; !reflect.DeepEqual(st, want) {
		t.Errorf("Status = %+v, want %+v", st, want)
	}
	if tableExists(t, d, "openholm_migrations_a") {
		t.Error("Status made the version table")
	}
}

// Locked runs one f at a time across processes on Postgres (two handles stand for two copies); on SQLite the data
// dir lock orders them and Locked only runs f.
func TestLockedOrders(t *testing.T) {
	if !dbtest.Postgres() {
		t.Skip("Postgres only (make test-pg): on SQLite the data dir lock orders migrations")
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "openholm.db")
	d1, d2 := openAt(t, path), openAt(t, path)
	var mu sync.Mutex
	inside, overlap := 0, false
	f := func() error {
		mu.Lock()
		inside++
		overlap = overlap || inside > 1
		mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		mu.Lock()
		inside--
		mu.Unlock()
		return nil
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, d := range []*bun.DB{d1, d2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = Locked(ctx, d, f)
		}()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
	if overlap {
		t.Error("two runs held the migrate lock at once")
	}
	// The lock is the schema's: another schema of the same server does not wait.
	other := openAt(t, filepath.Join(t.TempDir(), "openholm.db"))
	done := make(chan error, 1)
	if err := Locked(ctx, d1, func() error {
		go func() { done <- Locked(ctx, other, func() error { return nil }) }()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			return errTest("another schema waited for the lock")
		}
	}); err != nil {
		t.Fatal(err)
	}
}

// openAt opens the database at path; on test-mode Postgres handles on one path share its schema.
func openAt(t *testing.T, path string) *bun.DB {
	t.Helper()
	b, err := db.Open(context.Background(), db.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

type errTest string

func (e errTest) Error() string { return string(e) }
