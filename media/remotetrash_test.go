package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db/dbtest"
	"openholm.com/core/media/storage"
)

var trashKeyRe = regexp.MustCompile(`^trash/[0-9a-f]{32}$`)

// errDown is a bucket that does not answer.
var errDown = errors.New("connection refused")

// failing is a Memory.Fail that fails the operations ops.
func failing(ops ...string) func(op, key string) error {
	return func(op, _ string) error {
		if slices.Contains(ops, op) {
			return errDown
		}
		return nil
	}
}

// addVariant records an uploaded variant of the file, its object in the bucket, and returns the key.
func addVariant(t *testing.T, b *bun.DB, d storage.Driver, it Item, name string) string {
	t.Helper()
	key := fmt.Sprintf("1/v/%s/%s-x", it.PID, name)
	if _, err := b.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, ?, ?)`, it.ID, name, key); err != nil {
		t.Fatal(err)
	}
	putObjects(t, d, key)
	return key
}

func countVariants(t *testing.T, b *bun.DB, it Item) (n int) {
	t.Helper()
	if err := b.QueryRow(`SELECT count(*) FROM core_media_variants WHERE media_id = ?`, it.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// rowOf is the file's whole row.
func rowOf(t *testing.T, b *bun.DB, it Item) map[string]any {
	t.Helper()
	row := map[string]any{}
	if err := b.NewSelect().Table("core_media").Where("id = ?", it.ID).Scan(context.Background(), &row); err != nil {
		t.Fatal(err)
	}
	return row
}

func wantRow(t *testing.T, b *bun.DB, it Item, want map[string]any) {
	t.Helper()
	if got := rowOf(t, b, it); !reflect.DeepEqual(got, want) {
		t.Errorf("row = %v\nwant %v", got, want)
	}
}

func objectKeys(t *testing.T, mem *storage.Memory) []string {
	t.Helper()
	out := []string{}
	if err := mem.List(context.Background(), func(o storage.Object) error { out = append(out, o.Key); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantObjects(t *testing.T, mem *storage.Memory, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := objectKeys(t, mem); !slices.Equal(got, want) {
		t.Errorf("objects = %q, want %q", got, want)
	}
}

func bodyOf(t *testing.T, d storage.Driver, key string) string {
	t.Helper()
	f, err := d.Open(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	body, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func addUse(t *testing.T, b *bun.DB, it Item) {
	t.Helper()
	if _, err := b.Exec(`INSERT INTO core_media_uses (site_id, media_id, owner, entry_id, path) VALUES (?, ?, 'entry', 'e1', '/cover')`, it.SiteID, it.ID); err != nil {
		t.Fatal(err)
	}
}

// A trashed file leaves its address. The object moves to a key nobody can guess, its variants go.
func TestTrashMovesObject(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	ctx := context.Background()
	it, err := create(t, s, 1, 0, "the bytes")
	if err != nil {
		t.Fatal(err)
	}
	other, err := create(t, s, 1, 1, "other")
	if err != nil {
		t.Fatal(err)
	}
	addVariant(t, b, mem, it, "p/400.00000000.webp")
	addVariant(t, b, mem, it, "p/800.00000000.webp")
	kept := addVariant(t, b, mem, other, "p/400.00000000.webp")

	got, changed, err := s.Trash(ctx, 1, it.PID)
	if err != nil || !changed || !got.Trashed() {
		t.Fatalf("Trash = %+v %t %v", got, changed, err)
	}
	if !trashKeyRe.MatchString(got.StorageKey) {
		t.Errorf("key = %q", got.StorageKey)
	}
	if row, err := s.Get(ctx, 1, it.PID); err != nil || row.StorageKey != got.StorageKey || !row.TrashedAt.Equal(got.TrashedAt) || !row.UpdatedAt.Equal(it.UpdatedAt) {
		t.Errorf("row = %+v %v, want %+v", row, err, got)
	}
	wantDrain(t, s, 0)
	wantObjects(t, mem, got.StorageKey, other.StorageKey, kept)
	if body := bodyOf(t, mem, got.StorageKey); body != "the bytes" {
		t.Errorf("trashed bytes = %q", body)
	}
	if o, want := mem.Options(got.StorageKey), (storage.PutOptions{MIME: "image/png", CacheControl: storage.CacheNone}); o != want {
		t.Errorf("options = %+v, want %+v", o, want)
	}
	if n := countVariants(t, b, it); n != 0 {
		t.Errorf("%d variant rows left", n)
	}
	if n := countVariants(t, b, other); n != 1 {
		t.Errorf("%d variant rows of the other file, want 1", n)
	}
	wantQueued(t, b)

	// Again: already in the trash, nothing moves.
	if again, changed, err := s.Trash(ctx, 1, it.PID); err != nil || changed || again.StorageKey != got.StorageKey {
		t.Errorf("second Trash = %+v %t %v", again, changed, err)
	}
}

// A bucket that refuses the deletes does not hold the trash back: they stay queued for the job.
func TestTrashDeletesWait(t *testing.T) {
	captureLogs(t)
	s, b, mem := newRemoteStore(t)
	it, err := create(t, s, 1, 0, "bytes")
	if err != nil {
		t.Fatal(err)
	}
	v := addVariant(t, b, mem, it, "p/400.00000000.webp")
	mem.Fail = failing("delete")
	got, changed, err := s.Trash(context.Background(), 1, it.PID)
	if err != nil || !changed {
		t.Fatalf("Trash = %t %v", changed, err)
	}
	wantDrain(t, s, 2)
	wantQueued(t, b, it.StorageKey, v)
	mem.Fail = nil
	wantDrain(t, s, 0)
	wantObjects(t, mem, got.StorageKey)
}

// A used file is refused as before, also one that came into use while its object was copied: the row and the object
// stay and no copy is left.
func TestTrashUsedFileKeepsObject(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name    string
		during  bool
		refused bool // the bucket refuses deletes: the copy stays queued
	}{{name: "before"}, {name: "during the copy", during: true}, {name: "during the copy, deletes refused", during: true, refused: true}} {
		t.Run(c.name, func(t *testing.T) {
			captureLogs(t)
			s, b, mem := newRemoteStore(t)
			it, err := create(t, s, 1, 0, "bytes")
			if err != nil {
				t.Fatal(err)
			}
			v := addVariant(t, b, mem, it, "p/400.00000000.webp")
			if !c.during {
				addUse(t, b, it)
			}
			row := rowOf(t, b, it)
			puts := 0
			mem.Fail = func(op, key string) error {
				if op == "put" {
					if puts++; c.during {
						addUse(t, b, it)
					}
				}
				if op == "delete" && c.refused {
					return errDown
				}
				return nil
			}
			_, changed, err := s.Trash(ctx, 1, it.PID)
			var inUse *InUseError
			if !errors.As(err, &inUse) || len(inUse.Uses) != 1 || changed || errors.Is(err, ErrStorage) {
				t.Fatalf("Trash = %t %v, want an InUseError with one use", changed, err)
			}
			if (puts > 0) != c.during {
				t.Errorf("%d copies", puts)
			}
			wantRow(t, b, it, row)
			if c.refused {
				wantDrain(t, s, 1)
				if q := queued(t, b); len(q) != 1 || !trashKeyRe.MatchString(q[0]) {
					t.Errorf("queue = %q, want the copy", q)
				}
				mem.Fail = nil
				wantDrain(t, s, 0)
			}
			wantDrain(t, s, 0)
			wantQueued(t, b)
			wantObjects(t, mem, it.StorageKey, v)
			if n := countVariants(t, b, it); n != 1 {
				t.Errorf("%d variant rows, want 1", n)
			}
		})
	}
}

// Another change that comes in during the copy wins, and no copy is left.
func TestTrashLostRace(t *testing.T) {
	ctx := context.Background()
	// during runs f once, in the first put.
	during := func(mem *storage.Memory, f func()) {
		done := false
		mem.Fail = func(op, _ string) error {
			if op == "put" && !done {
				done = true
				f()
			}
			return nil
		}
	}
	t.Run("trash", func(t *testing.T) {
		s, b, mem := newRemoteStore(t)
		it, err := create(t, s, 1, 0, "bytes")
		if err != nil {
			t.Fatal(err)
		}
		var won Item
		during(mem, func() {
			if won, _, err = s.Trash(ctx, 1, it.PID); err != nil {
				t.Error(err)
			}
		})
		got, changed, err := s.Trash(ctx, 1, it.PID)
		if err != nil || changed || got.StorageKey != won.StorageKey {
			t.Errorf("Trash = %+v %t %v, want the other's %s", got, changed, err, won.StorageKey)
		}
		wantDrain(t, s, 0)
		wantQueued(t, b)
		wantObjects(t, mem, won.StorageKey)
	})
	t.Run("replace", func(t *testing.T) {
		s, b, mem := newRemoteStore(t)
		it, err := upload(s, "a.png", pngOf(t, 4, 3, color.White))
		if err != nil {
			t.Fatal(err)
		}
		var nu Item
		during(mem, func() {
			if nu, err = s.Replace(ctx, 1, it.PID, UploadInput{Name: "b.png", Body: bytes.NewReader(pngOf(t, 4, 3, color.Black))}); err != nil {
				t.Error(err)
			}
		})
		if _, changed, err := s.Trash(ctx, 1, it.PID); !errors.Is(err, ErrChanged) || changed {
			t.Errorf("Trash = %t %v, want ErrChanged", changed, err)
		}
		if got, err := s.Get(ctx, 1, it.PID); err != nil || got.Trashed() || got.StorageKey != nu.StorageKey {
			t.Errorf("row = %+v %v", got, err)
		}
		wantDrain(t, s, 0)
		wantQueued(t, b)
		wantObjects(t, mem, nu.StorageKey)
	})
	t.Run("restore", func(t *testing.T) {
		s, b, mem := newRemoteStore(t)
		it, err := create(t, s, 1, 0, "bytes")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Trash(ctx, 1, it.PID); err != nil {
			t.Fatal(err)
		}
		var won Item
		during(mem, func() {
			if won, _, err = s.Restore(ctx, 1, it.PID); err != nil {
				t.Error(err)
			}
		})
		got, changed, err := s.Restore(ctx, 1, it.PID)
		if err != nil || changed || got.StorageKey != won.StorageKey {
			t.Errorf("Restore = %+v %t %v, want the other's %s", got, changed, err, won.StorageKey)
		}
		wantDrain(t, s, 0)
		wantQueued(t, b)
		wantObjects(t, mem, won.StorageKey)
	})
	t.Run("restore then trash again", func(t *testing.T) {
		s, b, mem := newRemoteStore(t)
		it, err := create(t, s, 1, 0, "bytes")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Trash(ctx, 1, it.PID); err != nil {
			t.Fatal(err)
		}
		var won Item
		during(mem, func() {
			if _, _, err := s.Restore(ctx, 1, it.PID); err != nil {
				t.Error(err)
			}
			if won, _, err = s.Trash(ctx, 1, it.PID); err != nil {
				t.Error(err)
			}
		})
		if _, changed, err := s.Restore(ctx, 1, it.PID); !errors.Is(err, ErrChanged) || changed {
			t.Errorf("Restore = %t %v, want ErrChanged", changed, err)
		}
		wantDrain(t, s, 0)
		wantQueued(t, b)
		wantObjects(t, mem, won.StorageKey)
	})
}

func TestTrashStorageDown(t *testing.T) {
	for _, op := range []string{"open", "put"} {
		s, b, mem := newRemoteStore(t)
		it, err := create(t, s, 1, 0, "bytes")
		if err != nil {
			t.Fatal(err)
		}
		v := addVariant(t, b, mem, it, "p/400.00000000.webp")
		row := rowOf(t, b, it)
		mem.Fail = failing(op)
		if _, changed, err := s.Trash(context.Background(), 1, it.PID); !errors.Is(err, ErrStorage) || !errors.Is(err, errDown) || changed {
			t.Errorf("%s: Trash = %t %v, want ErrStorage with the reason", op, changed, err)
		}
		mem.Fail = nil
		wantRow(t, b, it, row)
		wantQueued(t, b)
		wantObjects(t, mem, it.StorageKey, v)
		if n := countVariants(t, b, it); n != 1 {
			t.Errorf("%s: %d variant rows, want 1", op, n)
		}
	}
}

// A storage that answers is not down: a database failure and an object of another size are other errors.
func TestErrStorageIsTheStorageOnly(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	ctx := context.Background()
	it, err := create(t, s, 1, 0, "bytes")
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int64{4, 6} { // the object is longer, then shorter
		if _, err := b.Exec(`UPDATE core_media SET size = ? WHERE id = ?`, size, it.ID); err != nil {
			t.Fatal(err)
		}
		if _, changed, err := s.Trash(ctx, 1, it.PID); !errors.Is(err, errWrongSize) || errors.Is(err, ErrStorage) || changed {
			t.Errorf("size %d: Trash = %t %v, want errWrongSize", size, changed, err)
		}
	}
	if _, err := b.Exec(`UPDATE core_media SET size = 5 WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	wantQueued(t, b)
	wantObjects(t, mem, it.StorageKey)

	dbtest.Trigger(t, b, "broken", "BEFORE UPDATE ON core_media", "SELECT RAISE(ABORT, 'broken')", "RAISE EXCEPTION 'broken'")
	if _, _, err := s.Trash(ctx, 1, it.PID); err == nil || errors.Is(err, ErrStorage) {
		t.Errorf("database failure: %v", err)
	}
	wantDrain(t, s, 0)
	wantObjects(t, mem, it.StorageKey)
}

// A file whose original is lost can still be deleted: the row is trashed where it is, its variants go, and the purge
// removes it. It is not restored while the original is missing.
func TestTrashLostOriginal(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	ctx := context.Background()
	it, err := create(t, s, 1, 0, "bytes")
	if err != nil {
		t.Fatal(err)
	}
	v := addVariant(t, b, mem, it, "p/400.00000000.webp")
	if err := mem.Delete(ctx, it.StorageKey); err != nil {
		t.Fatal(err)
	}
	mem.Fail = func(op, key string) error {
		if op == "put" {
			t.Errorf("put %s", key)
		}
		return nil
	}

	// Used: refused as any file, also when the use comes during the copy.
	addUse(t, b, it)
	if _, changed, err := s.Trash(ctx, 1, it.PID); !errors.Is(err, ErrInUse) || changed {
		t.Errorf("used: Trash = %t %v", changed, err)
	}
	if _, err := b.Exec(`DELETE FROM core_media_uses`); err != nil {
		t.Fatal(err)
	}
	mem.Fail = func(op, key string) error {
		if op == "open" {
			addUse(t, b, it)
		}
		return nil
	}
	if _, changed, err := s.Trash(ctx, 1, it.PID); !errors.Is(err, ErrInUse) || changed {
		t.Errorf("used meanwhile: Trash = %t %v", changed, err)
	}
	mem.Fail = nil
	if _, err := b.Exec(`DELETE FROM core_media_uses`); err != nil {
		t.Fatal(err)
	}
	wantQueued(t, b)

	got, changed, err := s.Trash(ctx, 1, it.PID)
	if err != nil || !changed || !got.Trashed() || got.StorageKey != it.StorageKey {
		t.Fatalf("Trash = %+v %t %v, want trashed at its key", got, changed, err)
	}
	if row, err := s.Get(ctx, 1, it.PID); err != nil || !row.Trashed() || row.StorageKey != it.StorageKey {
		t.Errorf("row = %+v %v", row, err)
	}
	wantQueued(t, b, v)
	if n := countVariants(t, b, it); n != 0 {
		t.Errorf("%d variant rows left", n)
	}
	wantDrain(t, s, 0)
	wantObjects(t, mem)

	row := rowOf(t, b, it)
	if _, changed, err := s.Restore(ctx, 1, it.PID); !errors.Is(err, storage.ErrNotFound) || errors.Is(err, ErrStorage) || changed {
		t.Errorf("Restore = %t %v, want storage.ErrNotFound", changed, err)
	}
	mem.Fail = failing("stat")
	if _, changed, err := s.Restore(ctx, 1, it.PID); !errors.Is(err, ErrStorage) || changed {
		t.Errorf("Restore with the storage down = %t %v", changed, err)
	}
	mem.Fail = nil
	wantRow(t, b, it, row)

	// One lost while in the trash, too.
	gone, err := create(t, s, 1, 1, "gone")
	if err != nil {
		t.Fatal(err)
	}
	if gone, _, err = s.Trash(ctx, 1, gone.PID); err != nil {
		t.Fatal(err)
	}
	if err := mem.Delete(ctx, gone.StorageKey); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := s.Restore(ctx, 1, gone.PID); !errors.Is(err, storage.ErrNotFound) || errors.Is(err, ErrStorage) || changed {
		t.Errorf("Restore = %t %v, want storage.ErrNotFound", changed, err)
	}

	if n, err := s.PurgeTrash(ctx, s.now().Add(time.Hour)); err != nil || n != 2 {
		t.Fatalf("purged %d %v, want 2", n, err)
	}
	wantDrain(t, s, 0)
	wantQueued(t, b)
	wantObjects(t, mem)
	if n := countRows(t, s); n != 0 {
		t.Errorf("%d rows left", n)
	}
}

func TestRestoreGivesNormalKey(t *testing.T) {
	ctx := context.Background()
	t.Run("s3", func(t *testing.T) {
		s, b, mem := newRemoteStore(t)
		it, err := create(t, s, 1, 0, "the bytes")
		if err != nil {
			t.Fatal(err)
		}
		trashed, _, err := s.Trash(ctx, 1, it.PID)
		if err != nil {
			t.Fatal(err)
		}
		got, changed, err := s.Restore(ctx, 1, it.PID)
		if err != nil || !changed || got.Trashed() {
			t.Fatalf("Restore = %+v %t %v", got, changed, err)
		}
		if !regexp.MustCompile(`^1/2026/11/` + it.PID + `-[0-9a-f]{8}-Фото-1\.png$`).MatchString(got.StorageKey) {
			t.Errorf("key = %q", got.StorageKey)
		}
		if o, want := mem.Options(got.StorageKey), (storage.PutOptions{MIME: "image/png", CacheControl: storage.CachePublic}); o != want {
			t.Errorf("options = %+v, want %+v", o, want)
		}
		if body := bodyOf(t, mem, got.StorageKey); body != "the bytes" {
			t.Errorf("bytes = %q", body)
		}
		wantDrain(t, s, 0)
		wantObject(t, mem, trashed.StorageKey, false)
		wantObjects(t, mem, got.StorageKey)
		wantQueued(t, b)
	})
	// A file trashed before the move to s3 keeps its key until the migration: restored as it is.
	t.Run("s3, normal key", func(t *testing.T) {
		s, b, mem := newRemoteStore(t)
		it, err := create(t, s, 1, 0, "bytes")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, it.ID); err != nil {
			t.Fatal(err)
		}
		if got, changed, err := s.Restore(ctx, 1, it.PID); err != nil || !changed || got.StorageKey != it.StorageKey {
			t.Errorf("Restore = %+v %t %v", got, changed, err)
		}
		wantObjects(t, mem, it.StorageKey)
		wantQueued(t, b)
	})
	t.Run("local, trash key", func(t *testing.T) {
		s, b, dir := newStore(t)
		it, err := create(t, s, 1, 0, "the bytes")
		if err != nil {
			t.Fatal(err)
		}
		const key = "trash/0123456789abcdef0123456789abcdef"
		if err := s.copyObject(ctx, it.StorageKey, key, it.Size, storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
		if err := s.drv.Delete(ctx, it.StorageKey); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z', storage_key = ? WHERE id = ?`, key, it.ID); err != nil {
			t.Fatal(err)
		}
		got, changed, err := s.Restore(ctx, 1, it.PID)
		if err != nil || !changed || got.Trashed() {
			t.Fatalf("Restore = %+v %t %v", got, changed, err)
		}
		if !regexp.MustCompile(`^1/2026/11/` + it.PID + `-[0-9a-f]{8}-`).MatchString(got.StorageKey) {
			t.Errorf("key = %q", got.StorageKey)
		}
		if body := bodyOf(t, s.drv, got.StorageKey); body != "the bytes" {
			t.Errorf("bytes = %q", body)
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(key))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("trash file: %v", err)
		}
		wantQueued(t, b)
	})
	t.Run("local, normal key", func(t *testing.T) {
		s, _, dir := newStore(t)
		it, err := create(t, s, 1, 0, "bytes")
		if err != nil {
			t.Fatal(err)
		}
		if got, _, err := s.Trash(ctx, 1, it.PID); err != nil || got.StorageKey != it.StorageKey {
			t.Fatalf("local Trash = %+v %v", got, err)
		}
		if got, changed, err := s.Restore(ctx, 1, it.PID); err != nil || !changed || got.StorageKey != it.StorageKey {
			t.Errorf("Restore = %+v %t %v", got, changed, err)
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(it.StorageKey))); err != nil {
			t.Error(err)
		}
	})
}

func TestRestoreStorageDown(t *testing.T) {
	for _, op := range []string{"open", "put"} {
		s, b, mem := newRemoteStore(t)
		it, err := create(t, s, 1, 0, "bytes")
		if err != nil {
			t.Fatal(err)
		}
		trashed, _, err := s.Trash(context.Background(), 1, it.PID)
		if err != nil {
			t.Fatal(err)
		}
		wantDrain(t, s, 0)
		row := rowOf(t, b, it)
		mem.Fail = failing(op)
		if _, changed, err := s.Restore(context.Background(), 1, it.PID); !errors.Is(err, ErrStorage) || !errors.Is(err, errDown) || changed {
			t.Errorf("%s: Restore = %t %v, want ErrStorage with the reason", op, changed, err)
		}
		mem.Fail = nil
		wantRow(t, b, it, row)
		wantQueued(t, b)
		wantObjects(t, mem, trashed.StorageKey)
	}
}

func TestUploadStorageDown(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	mem.Fail = failing("put")
	if _, err := upload(s, "a.png", pngOf(t, 4, 3, color.White)); !errors.Is(err, ErrStorage) || !errors.Is(err, errDown) {
		t.Errorf("Upload = %v, want ErrStorage with the reason", err)
	}
	if n := countRows(t, s); n != 0 {
		t.Errorf("%d rows", n)
	}
	wantQueued(t, b)
	wantObjects(t, mem)
	if _, err := upload(s, "a.txt", []byte("text")); !errors.Is(err, ErrUnsupported) || errors.Is(err, ErrStorage) {
		t.Errorf("refused upload = %v", err)
	}
}

// The bytes of an upload the database refused leave the bucket through the queue: a failed delete is not forgotten.
func TestCreateRefusedIsQueued(t *testing.T) {
	captureLogs(t)
	s, b, mem := newRemoteStore(t)
	it, err := create(t, s, 1, 0, "bytes")
	if err != nil {
		t.Fatal(err)
	}
	mem.Fail = failing("delete")
	dup, err := create(t, s, 1, 0, "bytes")
	if !errors.Is(err, ErrDuplicate) || errors.Is(err, ErrStorage) {
		t.Fatal(err)
	}
	wantDrain(t, s, 1)
	wantQueued(t, b, dup.StorageKey)
	mem.Fail = nil
	wantDrain(t, s, 0)
	wantObjects(t, mem, it.StorageKey)
}

func TestReplaceQueuesOld(t *testing.T) {
	ctx := context.Background()
	for _, down := range []bool{false, true} {
		captureLogs(t)
		s, b, mem := newRemoteStore(t)
		s.SetCacheDir(t.TempDir())
		old, err := upload(s, "a.png", pngOf(t, 4, 3, color.White))
		if err != nil {
			t.Fatal(err)
		}
		v := addVariant(t, b, mem, old, "p/400.00000000.webp")
		if down {
			mem.Fail = failing("delete")
		}
		nu, err := s.Replace(ctx, 1, old.PID, UploadInput{Name: "b.png", Body: bytes.NewReader(pngOf(t, 8, 6, color.Black))})
		if err != nil {
			t.Fatal(err)
		}
		if n := countVariants(t, b, old); n != 0 {
			t.Errorf("%d variant rows left", n)
		}
		if o, want := mem.Options(nu.StorageKey), (storage.PutOptions{MIME: "image/png", CacheControl: storage.CachePublic}); o != want {
			t.Errorf("options = %+v, want %+v", o, want)
		}
		wantQueued(t, b, old.StorageKey, v)
		if down {
			wantDrain(t, s, 2)
			mem.Fail = nil
		}
		wantDrain(t, s, 0)
		wantQueued(t, b)
		wantObjects(t, mem, nu.StorageKey)
	}
}

func TestReplaceStorageDown(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	it, err := upload(s, "a.png", pngOf(t, 4, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	v := addVariant(t, b, mem, it, "p/400.00000000.webp")
	row := rowOf(t, b, it)
	mem.Fail = failing("put")
	_, err = s.Replace(context.Background(), 1, it.PID, UploadInput{Name: "b.png", Body: bytes.NewReader(pngOf(t, 8, 6, color.Black))})
	if !errors.Is(err, ErrStorage) || !errors.Is(err, errDown) {
		t.Errorf("Replace = %v, want ErrStorage with the reason", err)
	}
	mem.Fail = nil
	wantRow(t, b, it, row)
	wantQueued(t, b)
	wantObjects(t, mem, it.StorageKey, v)
}

// A replace that lost a race leaves nothing of its own bytes.
func TestReplaceLostRaceIsQueued(t *testing.T) {
	captureLogs(t)
	s, b, mem := newRemoteStore(t)
	it, err := upload(s, "a.png", pngOf(t, 4, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	v := addVariant(t, b, mem, it, "p/400.00000000.webp")
	mem.Fail = func(op, key string) error {
		if op == "put" {
			if _, err := b.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, it.ID); err != nil {
				t.Error(err)
			}
		}
		if op == "delete" {
			return errDown
		}
		return nil
	}
	_, err = s.Replace(context.Background(), 1, it.PID, UploadInput{Name: "b.png", Body: bytes.NewReader(pngOf(t, 8, 6, color.Black))})
	if !errors.Is(err, ErrChanged) {
		t.Errorf("Replace = %v, want ErrChanged", err)
	}
	wantDrain(t, s, 1)
	if q := queued(t, b); len(q) != 1 || q[0] == it.StorageKey || !strings.HasSuffix(q[0], "-b.png") {
		t.Errorf("queue = %q, want the new key", q)
	}
	mem.Fail = nil
	wantDrain(t, s, 0)
	wantObjects(t, mem, it.StorageKey, v)
}

func TestPurgeTrashQueues(t *testing.T) {
	ctx := context.Background()
	for _, down := range []bool{false, true} {
		captureLogs(t)
		s, b, mem := newRemoteStore(t)
		old, err := create(t, s, 1, 0, "old")
		if err != nil {
			t.Fatal(err)
		}
		live, err := create(t, s, 1, 1, "live")
		if err != nil {
			t.Fatal(err)
		}
		kept := addVariant(t, b, mem, live, "p/400.00000000.webp")
		if old, _, err = s.Trash(ctx, 1, old.PID); err != nil {
			t.Fatal(err)
		}
		wantDrain(t, s, 0)
		// Not possible today (a trashed file has no variants); its objects must go all the same.
		v := addVariant(t, b, mem, old, "p/400.00000000.webp")
		if down {
			mem.Fail = failing("delete")
		}
		if n, err := s.PurgeTrash(ctx, s.now().Add(time.Hour)); err != nil || n != 1 {
			t.Fatalf("purged %d %v, want 1", n, err)
		}
		if _, err := s.Get(ctx, 1, old.PID); !errors.Is(err, ErrNotFound) {
			t.Errorf("row: %v", err)
		}
		want := []string{old.StorageKey, v}
		slices.Sort(want)
		wantQueued(t, b, want...)
		if down {
			wantDrain(t, s, 2)
			mem.Fail = nil
		}
		wantDrain(t, s, 0)
		wantQueued(t, b)
		wantObjects(t, mem, live.StorageKey, kept)
	}
}

// The keys of a site's files wait in the queue from the transaction that drops their rows on; another site's stay.
// A hide between the purge's look and its delete gives the row another key: the file stays for the next purge, and
// the copy under its new key is not orphaned.
func TestPurgeTrashKeyMoved(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	it := addFile(t, s, 1, "bytes")
	it, _, err := s.Trash(context.Background(), 1, it.PID)
	if err != nil {
		t.Fatal(err)
	}
	wantDrain(t, s, 0)
	dbtest.Trigger(t, b, "moved", "AFTER INSERT ON core_storage_deletes",
		"UPDATE core_media SET storage_key = 'trash/elsewhere'", "UPDATE core_media SET storage_key = 'trash/elsewhere'")
	if n, err := s.PurgeTrash(context.Background(), s.now().Add(time.Hour)); err != nil || n != 0 {
		t.Errorf("purged %d, %v", n, err)
	}
	if n := countRows(t, s); n != 1 {
		t.Errorf("%d rows", n)
	}
	wantQueued(t, b)
	wantObjects(t, mem, it.StorageKey)
}

func TestQueueSiteFiles(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	ctx := context.Background()
	it, err := create(t, s, 1, 0, "live")
	if err != nil {
		t.Fatal(err)
	}
	trashed, err := create(t, s, 1, 1, "trashed")
	if err != nil {
		t.Fatal(err)
	}
	if trashed, _, err = s.Trash(ctx, 1, trashed.PID); err != nil {
		t.Fatal(err)
	}
	wantDrain(t, s, 0)
	other, err := create(t, s, 2, 0, "other")
	if err != nil {
		t.Fatal(err)
	}
	v, otherV := addVariant(t, b, mem, it, "p/400.00000000.webp"), addVariant(t, b, mem, other, "p/400.00000000.webp")
	undo := errors.New("undo")
	if err := b.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		return errors.Join(s.QueueSiteFiles(ctx, tx, 1), undo)
	}); !errors.Is(err, undo) {
		t.Fatal(err)
	}
	wantQueued(t, b)
	if err := s.QueueSiteFiles(ctx, b, 1); err != nil {
		t.Fatal(err)
	}
	want := []string{it.StorageKey, trashed.StorageKey, v}
	slices.Sort(want)
	wantQueued(t, b, want...)

	// DropFiles leaves the bucket to the queue.
	files, err := s.SiteFiles(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if failed := s.DropFiles(ctx, files); failed != 0 {
		t.Errorf("DropFiles failed = %d", failed)
	}
	wantObject(t, mem, it.StorageKey, true)
	if _, err := b.Exec(`DELETE FROM core_media WHERE site_id = 1`); err != nil {
		t.Fatal(err)
	}
	wantDrain(t, s, 0)
	wantObjects(t, mem, other.StorageKey, otherV)
}

func TestQueueSiteFilesLocal(t *testing.T) {
	s, b, _ := newStore(t)
	if _, err := create(t, s, 1, 0, "live"); err != nil {
		t.Fatal(err)
	}
	if err := s.QueueSiteFiles(context.Background(), b, 1); err != nil {
		t.Fatal(err)
	}
	wantQueued(t, b)
}

// The bucket's deletes do not hold a request up: each change only queues them and says so once, after its commit (the
// callback reads the database, which the transaction would hold).
func TestQueuedDeletesDoNotWait(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	ctx := context.Background()
	d := &hangingDriver{Driver: mem}
	s.drv = d
	var calls [][]string
	s.SetOnQueued(func() { calls = append(calls, queued(t, b)) })
	said := func(what string, want ...string) {
		t.Helper()
		if len(calls) != 1 || !slices.Equal(calls[0], want) || d.calls != 0 {
			t.Errorf("%s: callbacks with queues %q, %d deletes; want one with %q and none", what, calls, d.calls, want)
		}
		calls = nil
		if _, err := b.Exec(`DELETE FROM core_storage_deletes`); err != nil {
			t.Fatal(err)
		}
	}
	it, err := upload(s, "a.png", pngOf(t, 4, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Errorf("upload: callbacks %q", calls)
	}
	v := addVariant(t, b, mem, it, "p/400.00000000.webp")
	nu, err := s.Replace(ctx, 1, it.PID, UploadInput{Name: "b.png", Body: bytes.NewReader(pngOf(t, 8, 6, color.Black))})
	if err != nil {
		t.Fatal(err)
	}
	said("Replace", it.StorageKey, v)
	trashed, _, err := s.Trash(ctx, 1, it.PID)
	if err != nil {
		t.Fatal(err)
	}
	said("Trash", nu.StorageKey)
	if _, _, err := s.Restore(ctx, 1, it.PID); err != nil {
		t.Fatal(err)
	}
	said("Restore", trashed.StorageKey)
	if trashed, _, err = s.Trash(ctx, 1, it.PID); err != nil {
		t.Fatal(err)
	}
	calls = nil
	if _, err := b.Exec(`DELETE FROM core_storage_deletes`); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PurgeTrash(ctx, s.now().Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("purged %d %v", n, err)
	}
	said("PurgeTrash", trashed.StorageKey)
	if n, err := s.PurgeTrash(ctx, s.now().Add(time.Hour)); err != nil || n != 0 || len(calls) != 0 {
		t.Errorf("empty purge: %d %v, callbacks %q", n, err, calls)
	}

	// A change that did not happen queues its copy.
	if _, err := create(t, s, 1, 0, "bytes"); err != nil {
		t.Fatal(err)
	}
	dup, err := create(t, s, 1, 0, "bytes")
	if !errors.Is(err, ErrDuplicate) {
		t.Fatal(err)
	}
	said("refused Create", dup.StorageKey)
}

// With storage local nothing is queued, so nothing is said.
func TestOnQueuedLocal(t *testing.T) {
	s, _, _ := newStore(t)
	s.SetOnQueued(func() { t.Error("called") })
	it, err := upload(s, "a.png", pngOf(t, 4, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Replace(context.Background(), 1, it.PID, UploadInput{Name: "b.png", Body: bytes.NewReader(pngOf(t, 8, 6, color.Black))}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Trash(context.Background(), 1, it.PID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PurgeTrash(context.Background(), s.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}

// A request that ends right after the copy leaves the copy queued and the row as it was.
func TestTrashCancelledAfterCopy(t *testing.T) {
	captureLogs(t)
	s, b, mem := newRemoteStore(t)
	it, err := create(t, s, 1, 0, "bytes")
	if err != nil {
		t.Fatal(err)
	}
	row := rowOf(t, b, it)
	ctx, cancel := context.WithCancel(context.Background())
	s.drv = &cancelAfterPut{Driver: mem, cancel: cancel}
	if _, changed, err := s.Trash(ctx, 1, it.PID); err == nil || changed {
		t.Errorf("Trash = %t %v", changed, err)
	}
	wantRow(t, b, it, row)
	wantDrain(t, s, 0)
	wantQueued(t, b)
	wantObjects(t, mem, it.StorageKey)
}

type cancelAfterPut struct {
	storage.Driver
	cancel func()
}

func (d *cancelAfterPut) Put(ctx context.Context, key string, r io.Reader, size int64, o storage.PutOptions) error {
	err := d.Driver.Put(ctx, key, r, size, o)
	d.cancel()
	return err
}

func TestIsTrashKey(t *testing.T) {
	for key, want := range map[string]bool{"trash/0123": true, "1/2026/11/a": false, "trash": false, "trashed/a": false, "1/trash/a": false, "": false} {
		if got := isTrashKey(key); got != want {
			t.Errorf("isTrashKey(%q) = %t", key, got)
		}
	}
}

// Purge on a bucket queues the original and the variants with the row's delete and says so.
func TestPurgeOneQueues(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	ctx := context.Background()
	it, err := create(t, s, 1, 0, "old")
	if err != nil {
		t.Fatal(err)
	}
	live, err := create(t, s, 1, 1, "live")
	if err != nil {
		t.Fatal(err)
	}
	if it, _, err = s.Trash(ctx, 1, it.PID); err != nil {
		t.Fatal(err)
	}
	wantDrain(t, s, 0)
	calls := 0
	s.SetOnQueued(func() { calls++ })
	if err := s.Purge(ctx, 1, it.PID); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("%d calls of the queued function, want 1", calls)
	}
	wantQueued(t, b, it.StorageKey)
	wantDrain(t, s, 0)
	wantObjects(t, mem, live.StorageKey)
}

// A hide between the look and the delete gives the row another key: the file is not deleted, nothing is orphaned.
func TestPurgeOneKeyMoved(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	ctx := context.Background()
	it := addFile(t, s, 1, "bytes")
	it, _, err := s.Trash(ctx, 1, it.PID)
	if err != nil {
		t.Fatal(err)
	}
	wantDrain(t, s, 0)
	dbtest.Trigger(t, b, "moved", "AFTER INSERT ON core_storage_deletes",
		"UPDATE core_media SET storage_key = 'trash/elsewhere'", "UPDATE core_media SET storage_key = 'trash/elsewhere'")
	if err := s.Purge(ctx, 1, it.PID); !errors.Is(err, ErrChanged) {
		t.Errorf("purge = %v, want ErrChanged", err)
	}
	if n := countRows(t, s); n != 1 {
		t.Errorf("%d rows", n)
	}
	wantQueued(t, b)
	wantObjects(t, mem, it.StorageKey)
}
