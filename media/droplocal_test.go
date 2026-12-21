package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// dropStore is a store on a bucket whose files are also in the local directory dir, as after media migrate --to s3.
func dropStore(t *testing.T, bodies ...string) (s *Store, b *bun.DB, bucket *tap, dir string, its []Item) {
	t.Helper()
	s, b, dir = newStore(t)
	for _, body := range bodies {
		its = append(its, addFile(t, s, 1, body))
	}
	bucket = newTap(testBucket(t))
	if out, err := runMigrate(b, s.drv, bucket, true, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s.drv = bucket
	s.SetRemote(testBase)
	return s, b, bucket, dir, its
}

func runDrop(b *bun.DB, dir string, remote storage.Driver, yes bool) (string, error) {
	var out bytes.Buffer
	err := DropLocal(context.Background(), b, storage.NewLocalFiles(dir), remote, yes, &out)
	return out.String(), err
}

// wantFiles fails unless exactly the files keys (and links) are under dir.
func wantFiles(t *testing.T, dir string, keys ...string) {
	t.Helper()
	got := []string{}
	if err := storage.NewLocalFiles(dir).List(context.Background(), func(o storage.Object) error { got = append(got, o.Key); return nil }); err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	slices.Sort(keys)
	if !slices.Equal(got, keys) {
		t.Errorf("files %q, want %q", got, keys)
	}
}

func writeLocal(t *testing.T, dir, key, body string) {
	t.Helper()
	putBody(t, storage.NewLocal(dir), key, body)
}

func TestDropLocal(t *testing.T) {
	ctx := context.Background()
	s, b, bucket, dir, its := dropStore(t, "good", "also good", "missing", "other size", "other hash", "bad here", "trash me")
	good, also, missing, size, hash, here, tr := its[0], its[1], its[2], its[3], its[4], its[5], its[6]
	lose(t, bucket, missing.StorageKey)
	overwrite(t, bucket, size.StorageKey, "other")
	overwrite(t, bucket, hash.StorageKey, "OTHER HASH")
	writeLocal(t, dir, here.StorageKey, "BAD HERE")
	writeLocal(t, dir, "1/2026/11/nobody.png", "nobody's")
	// Moved to a trash key in the bucket: the old local file is named by no row.
	if _, _, err := s.Trash(ctx, 1, tr.PID); err != nil {
		t.Fatal(err)
	}
	wantDrain(t, s, 0)
	kept := []string{missing.StorageKey, size.StorageKey, hash.StorageKey, here.StorageKey, tr.StorageKey, "1/2026/11/nobody.png"}
	bucket.puts, bucket.deletes = nil, nil
	rows := rowOf(t, b, good)

	// Without yes nothing goes.
	out, err := runDrop(b, dir, bucket, false)
	if err == nil || !strings.Contains(err.Error(), "4 files") {
		t.Errorf("dry: %v", err)
	}
	wantOutput(t, out, `^would delete  `+good.StorageKey+`$`, `^would delete  `+also.StorageKey+`$`, `^kept  `+missing.StorageKey+`: missing in the bucket$`)
	wantFiles(t, dir, append([]string{good.StorageKey, also.StorageKey}, kept...)...)

	out, err = runDrop(b, dir, bucket, true)
	if err == nil || !strings.Contains(err.Error(), "4 files") {
		t.Errorf("err = %v\n%s", err, out)
	}
	wantFiles(t, dir, kept...)
	wantOutput(t, out, `^deleted  `+good.StorageKey+`$`, `^deleted  `+also.StorageKey+`$`,
		`^kept  `+missing.StorageKey+`: missing in the bucket$`,
		`^kept  `+size.StorageKey+`: in the bucket: .*another size`,
		`^kept  `+hash.StorageKey+`: in the bucket: .*another SHA-256`,
		`^kept  `+here.StorageKey+`: on the disk: .*another SHA-256`,
		`^kept  `+tr.StorageKey+`: no file names it$`, `^kept  1/2026/11/nobody.png: no file names it$`,
		`^media drop-local: 2 files deleted \(13 bytes\), 2 kept that no file names, 4 kept that the bucket does not hold or that are wrong$`)
	if len(bucket.puts)+len(bucket.deletes) > 0 {
		t.Errorf("the bucket: put %q, deleted %q", bucket.puts, bucket.deletes)
	}
	wantRow(t, b, good, rows)
	if err := checkObject(ctx, bucket, good.StorageKey, original{size: good.Size, sha256: good.SHA256}); err != nil {
		t.Error(err)
	}
}

func TestDropLocalClean(t *testing.T) {
	_, b, bucket, dir, its := dropStore(t, "one", "two")
	writeLocal(t, dir, "note.txt", "mine")
	if out, err := runDrop(b, dir, bucket, false); err != nil {
		t.Errorf("dry: %v\n%s", err, out)
	}
	if out, err := runDrop(b, dir, bucket, true); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	wantFiles(t, dir, "note.txt") // a file nobody names is no failure
	// Nothing local is left to look at, and no directory at all.
	for _, d := range []string{dir, filepath.Join(dir, "none")} {
		if out, err := runDrop(b, d, bucket, true); err != nil {
			t.Errorf("%v\n%s", err, out)
		}
	}
	for _, it := range its {
		wantObject(t, bucket.Driver, it.StorageKey, true)
	}
	// A driver that cannot list without following links is not taken.
	if err := DropLocal(context.Background(), b, storage.NewLocal(dir), bucket, true, &bytes.Buffer{}); err == nil {
		t.Error("a plain local driver was taken")
	}
}

// The check is made again right before the delete, and no link is followed.
func TestDropLocalChecksAgain(t *testing.T) {
	_, b, bucket, dir, its := dropStore(t, "moved", "changed", "linked", "in a linked dir")
	moved, changed, linked := its[0], its[1], its[2]
	outside := t.TempDir()
	p := func(key string) string { return filepath.Join(dir, filepath.FromSlash(key)) }
	// A link in the place of a file, with the right bytes behind it.
	if err := os.WriteFile(filepath.Join(outside, "linked"), []byte("linked"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Remove(p(linked.StorageKey)), os.Symlink(filepath.Join(outside, "linked"), p(linked.StorageKey))); err != nil {
		t.Fatal(err)
	}
	// And in the place of a directory.
	if _, err := b.Exec(`UPDATE core_media SET storage_key = '9/x' WHERE id = ?`, its[3].ID); err != nil {
		t.Fatal(err)
	}
	putBody(t, bucket, "9/x", "in a linked dir")
	if err := errors.Join(os.WriteFile(filepath.Join(outside, "x"), []byte("in a linked dir"), 0o644), os.Symlink(outside, p("9"))); err != nil {
		t.Fatal(err)
	}
	bucket.fail = func(op, key string) error {
		switch {
		case op == "open" && key == moved.StorageKey:
			if _, err := b.Exec(`UPDATE core_media SET storage_key = 'trash/1' WHERE id = ?`, moved.ID); err != nil {
				t.Error(err)
			}
		case op == "open" && key == changed.StorageKey:
			writeLocal(t, dir, changed.StorageKey, "CHANGED")
		}
		return nil
	}
	out, err := runDrop(b, dir, bucket, true)
	if err == nil || !strings.Contains(err.Error(), "2 files") { // the link and the changed bytes
		t.Errorf("err = %v\n%s", err, out)
	}
	wantOutput(t, out, `^kept  `+moved.StorageKey+`: .*changed meanwhile`, `^kept  `+changed.StorageKey+`: on the disk`, `^kept  `+linked.StorageKey+`: on the disk: .*not a plain file`,
		`^kept  9: no file names it$`)
	wantFiles(t, dir, moved.StorageKey, changed.StorageKey, linked.StorageKey, "9", its[3].StorageKey)
	for name, body := range map[string]string{"linked": "linked", "x": "in a linked dir"} {
		if got, err := os.ReadFile(filepath.Join(outside, name)); err != nil || string(got) != body {
			t.Errorf("outside %s: %q %v", name, got, err)
		}
	}
}

func TestDropLocalStorageDown(t *testing.T) {
	_, b, bucket, dir, its := dropStore(t, "1", "2", "3", "4", "5")
	var keys []string
	for _, it := range its {
		keys = append(keys, it.StorageKey)
	}
	opens := 0
	bucket.fail = func(op, key string) error { opens++; return errDown }
	out, err := runDrop(b, dir, bucket, true)
	if !errors.Is(err, errDown) || opens != storageFailures {
		t.Errorf("%v after %d calls\n%s", err, opens, out)
	}
	wantFiles(t, dir, keys...)

	bucket.fail = nil
	ctx, cancel := context.WithCancel(context.Background())
	bucket.fail = func(op, key string) error { cancel(); return nil }
	if err := DropLocal(ctx, b, storage.NewLocalFiles(dir), bucket, true, &bytes.Buffer{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	wantFiles(t, dir, keys...)
	bucket.fail = nil

	// The database closed: nothing is deleted.
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := runDrop(b, dir, bucket, true); err == nil {
		t.Error("ran without a database")
	}
	wantFiles(t, dir, keys...)
}

func TestShownKey(t *testing.T) {
	for key, want := range map[string]string{"1/фото b.png": "1/фото b.png", "a\x1b[2Jb": `"a\x1b[2Jb"`, "a\nb": `"a\nb"`} {
		if got := shownKey(key); got != want {
			t.Errorf("shownKey(%q) = %s, want %s", key, got, want)
		}
	}
}
