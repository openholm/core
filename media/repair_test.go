package media

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// entry is a file of a test tar.
type entry struct{ name, body string }

func tarOf(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var out bytes.Buffer
	tw := tar.NewWriter(&out)
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// restoreStore is a store on the driver of storage local or on a bucket, the driver noting what it is asked.
func restoreStore(t *testing.T, remote bool) (*Store, *bun.DB, *tap) {
	t.Helper()
	s, b, local, bucket := migrateStore(t)
	if !remote {
		return s, b, local
	}
	s.drv = bucket
	s.SetRemote(testBase)
	return s, b, bucket
}

// restoreTar runs RestoreFromTar and fails unless it restored want files without an error.
func restoreTar(t *testing.T, s *Store, body []byte, want int) []VerifyProblem {
	t.Helper()
	n, missing, err := s.RestoreFromTar(context.Background(), bytes.NewReader(body))
	if err != nil || n != want {
		t.Fatalf("restored %d (%q), %v, want %d", n, missing, err, want)
	}
	return missing
}

func lose(t *testing.T, d *tap, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if err := d.Driver.Delete(context.Background(), k); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRestoreFromTar(t *testing.T) {
	for name, remote := range map[string]bool{"local": false, "bucket": true} {
		t.Run(name, func(t *testing.T) {
			s, b, d := restoreStore(t, remote)
			good, gone, bad := addFile(t, s, 1, "good"), addFile(t, s, 1, "gone"), addFile(t, s, 2, "bad bytes")
			twin := addFile(t, s, 2, "gone")
			lost := addFile(t, s, 1, "nowhere")
			trashed := addFile(t, s, 1, "trashed")
			normal := trashed.StorageKey
			if _, _, err := s.Trash(context.Background(), 1, trashed.PID); err != nil {
				t.Fatal(err)
			}
			wantDrain(t, s, 0)
			trashKey := keyOf(t, s, trashed)
			lose(t, d, gone.StorageKey, twin.StorageKey, lost.StorageKey, trashKey)
			overwrite(t, d, bad.StorageKey, "BAD BYTES")
			rows := map[string]map[string]any{}
			for _, it := range []Item{good, gone, bad, twin, lost, trashed} {
				rows[it.PID] = rowOf(t, b, it)
			}
			d.puts, d.deletes = nil, nil

			// Names mean nothing: a file is found by its bytes. The pre-trash key repairs the trashed file, one entry two rows.
			missing := restoreTar(t, s, tarOf(t,
				entry{"../../" + good.StorageKey, "good"}, entry{"/etc/passwd", "gone"}, entry{normal, "trashed"}, entry{lost.StorageKey, "unknown"},
				entry{bad.StorageKey, "BAD BYTES"}, entry{"x", "bad bytes"}, entry{"again", "gone"}, entry{"big", strings.Repeat("x", 4096)},
				entry{SinceMarker, "2026-11-18T10:00:00Z\n"}), 4)
			if want := (VerifyProblem{lost.PID, lost.StorageKey, "missing"}); len(missing) != 1 || missing[0] != want {
				t.Errorf("still missing %q, want %q", missing, want)
			}
			for it, body := range map[*Item]string{&good: "good", &gone: "gone", &twin: "gone", &bad: "bad bytes", &trashed: "trashed"} {
				key := keyOf(t, s, *it)
				wantBody(t, d, key, body)
				want := storage.PutOptions{MIME: "image/png", CacheControl: storage.CachePublic}
				if isTrashKey(key) {
					want.CacheControl = storage.CacheNone
				}
				if d.opts[key] != want && it != &good {
					t.Errorf("%s stored with %+v, want %+v", key, d.opts[key], want)
				}
				wantRow(t, b, *it, rows[it.PID])
			}
			wantObject(t, d.Driver, lost.StorageKey, false)
			if len(d.puts) != 4 || len(d.deletes) != 0 {
				t.Errorf("put %q, deleted %q", d.puts, d.deletes)
			}
			for _, k := range d.puts {
				if k == good.StorageKey {
					t.Error("a good object was written")
				}
			}

			// Nothing left to repair but the lost one: nothing is written.
			d.puts = nil
			restoreTar(t, s, tarOf(t, entry{"a", "good"}, entry{"b", "gone"}), 0)
			if len(d.puts) != 0 {
				t.Errorf("second run put %q", d.puts)
			}
		})
	}
}

// Privacy: the bytes of a file trashed without its original never come under its public key in a bucket.
func TestRestoreFromTarTrashedNormalKey(t *testing.T) {
	ctx := context.Background()
	for _, what := range []string{"missing", "wrong"} {
		t.Run(what, func(t *testing.T) {
			s, b, d := restoreStore(t, true)
			it := addFile(t, s, 1, "secret")
			lose(t, d, it.StorageKey)
			if _, changed, err := s.Trash(ctx, 1, it.PID); err != nil || !changed {
				t.Fatalf("Trash = %t %v", changed, err)
			}
			if what == "wrong" {
				overwrite(t, d, it.StorageKey, "SECRET")
			}
			row := rowOf(t, b, it)
			d.puts = nil
			if missing := restoreTar(t, s, tarOf(t, entry{it.StorageKey, "secret"}), 1); len(missing) != 0 {
				t.Errorf("still missing %q", missing)
			}
			key := keyOf(t, s, it)
			if !trashKeyRe.MatchString(key) {
				t.Fatalf("key = %q", key)
			}
			wantBody(t, d, key, "secret")
			if len(d.puts) != 1 || d.puts[0] != key || d.opts[key].CacheControl != storage.CacheNone {
				t.Errorf("put %q with %+v", d.puts, d.opts[key])
			}
			row["storage_key"] = key
			wantRow(t, b, it, row)
			wantQueued(t, b, it.StorageKey) // a wrong object there would stay public
			wantDrain(t, s, 0)
			wantObject(t, d.Driver, it.StorageKey, false)
			// And the admin can take it out of the trash.
			if back, changed, err := s.Restore(ctx, 1, it.PID); err != nil || !changed || bodyOf(t, d.Driver, back.StorageKey) != "secret" {
				t.Errorf("Restore = %+v %t %v", back, changed, err)
			}
		})
	}
	// On the local disk nothing is public: the file keeps its key.
	s, b, d := restoreStore(t, false)
	it := addTrashed(t, s, 1, "secret")
	row := rowOf(t, b, it)
	lose(t, d, it.StorageKey)
	restoreTar(t, s, tarOf(t, entry{"a", "secret"}), 1)
	wantBody(t, d, it.StorageKey, "secret")
	wantRow(t, b, it, row)
}

// The server runs meanwhile.
func TestRestoreFromTarWhileFilesChange(t *testing.T) {
	ctx := context.Background()
	// during runs f once, when the first object of the run is being put.
	during := func(d *tap, f func(key string)) {
		done := false
		d.fail = func(op, key string) error {
			if op == "put" && !done {
				done = true
				f(key)
			}
			return nil
		}
	}
	t.Run("trashed", func(t *testing.T) {
		s, b, d := restoreStore(t, true)
		it := addFile(t, s, 1, "secret")
		lose(t, d, it.StorageKey)
		during(d, func(string) {
			if _, changed, err := s.Trash(ctx, 1, it.PID); err != nil || !changed {
				t.Errorf("Trash = %t %v", changed, err)
			}
		})
		if missing := restoreTar(t, s, tarOf(t, entry{"a", "secret"}), 1); len(missing) != 0 {
			t.Errorf("still missing %q", missing)
		}
		key := keyOf(t, s, it)
		if !trashKeyRe.MatchString(key) {
			t.Fatalf("key = %q", key)
		}
		wantBody(t, d, key, "secret")
		wantQueued(t, b, it.StorageKey)
		wantDrain(t, s, 0)
		wantObject(t, d.Driver, it.StorageKey, false)
	})
	// And the bucket then refuses the trash key: the file is told, whether or not its bytes read back, and the next run hides
	// them.
	for name, readBack := range map[string]bool{"trashed, not hidden": true, "trashed, not read back, not hidden": false} {
		t.Run(name, func(t *testing.T) {
			s, b, d := restoreStore(t, true)
			it := addFile(t, s, 1, "secret")
			lose(t, d, it.StorageKey)
			put, opened := false, false
			d.fail = func(op, key string) error {
				switch {
				case op == "put" && isTrashKey(key):
					return errDown
				case op == "put":
					if _, changed, err := s.Trash(ctx, 1, it.PID); err != nil || !changed {
						t.Errorf("Trash = %t %v", changed, err)
					}
					put = true
				case op == "open" && put && !opened && !readBack:
					opened = true
					return errDown
				}
				return nil
			}
			missing := restoreTar(t, s, tarOf(t, entry{"a", "secret"}), 0)
			if len(missing) != 1 || missing[0].Key != it.StorageKey || !strings.Contains(missing[0].Problem, "under its public key") {
				t.Errorf("still missing %q", missing)
			}
			if got := keyOf(t, s, it); got != it.StorageKey {
				t.Errorf("key = %q", got)
			}
			wantObject(t, d.Driver, it.StorageKey, true)

			d.fail = nil
			if missing := restoreTar(t, s, tarOf(t), 0); len(missing) != 0 {
				t.Errorf("rerun: still missing %q", missing)
			}
			wantHidden(t, s, b, d, it, "secret")
		})
	}
	// Told also when the run ends early.
	for name, readBack := range map[string]bool{"trashed, not hidden, stopped": true, "trashed, not read back, not hidden, stopped": false} {
		t.Run(name, func(t *testing.T) {
			s, _, d := restoreStore(t, true)
			it := addFile(t, s, 1, "secret")
			lose(t, d, it.StorageKey)
			rctx, cancel := context.WithCancel(ctx)
			put := false
			d.fail = func(op, key string) error {
				switch {
				case op == "put" && isTrashKey(key):
					cancel()
					return errDown
				case op == "put":
					if _, _, err := s.Trash(ctx, 1, it.PID); err != nil {
						t.Error(err)
					}
					put = true
				case op == "open" && put && !readBack:
					return errDown
				}
				return nil
			}
			_, missing, err := s.RestoreFromTar(rctx, bytes.NewReader(tarOf(t, entry{"a", "secret"})))
			if !errors.Is(err, context.Canceled) || len(missing) != 1 || !strings.Contains(missing[0].Problem, "under its public key") {
				t.Errorf("%q, %v", missing, err)
			}
		})
	}
	// Not told once the file is out of the trash: its bytes are where they belong.
	t.Run("trashed, not hidden, restored", func(t *testing.T) {
		s, b, d := restoreStore(t, true)
		it := addFile(t, s, 1, "secret")
		lose(t, d, it.StorageKey)
		d.fail = func(op, key string) error {
			if op == "put" && isTrashKey(key) {
				if _, err := b.Exec(`UPDATE core_media SET trashed_at = NULL WHERE id = ?`, it.ID); err != nil {
					t.Error(err)
				}
				return errDown
			}
			if op == "put" {
				if _, _, err := s.Trash(ctx, 1, it.PID); err != nil {
					t.Error(err)
				}
			}
			return nil
		}
		if missing := restoreTar(t, s, tarOf(t, entry{"a", "secret"}), 0); len(missing) != 0 {
			t.Errorf("still missing %q", missing)
		}
		wantBody(t, d, it.StorageKey, "secret")
	})
	// The object was wrong, so the trash moved it, and the public key was emptied before the bytes came there.
	t.Run("moved to the trash", func(t *testing.T) {
		s, b, d := restoreStore(t, true)
		it := addFile(t, s, 1, "secret")
		overwrite(t, d, it.StorageKey, "SECRET")
		during(d, func(string) {
			if _, changed, err := s.Trash(ctx, 1, it.PID); err != nil || !changed {
				t.Errorf("Trash = %t %v", changed, err)
			}
			wantDrain(t, s, 0)
		})
		if missing := restoreTar(t, s, tarOf(t, entry{"a", "secret"}), 1); len(missing) != 0 {
			t.Errorf("still missing %q", missing)
		}
		wantBody(t, d, keyOf(t, s, it), "secret")
		wantQueued(t, b, it.StorageKey)
		wantDrain(t, s, 0)
		wantObject(t, d.Driver, it.StorageKey, false)
	})
	t.Run("deleted", func(t *testing.T) {
		for name, remote := range map[string]bool{"local": false, "bucket": true} {
			t.Run(name, func(t *testing.T) {
				s, b, d := restoreStore(t, remote)
				it := addFile(t, s, 1, "gone")
				lose(t, d, it.StorageKey)
				during(d, func(string) {
					if _, err := b.Exec(`DELETE FROM core_media WHERE id = ?`, it.ID); err != nil {
						t.Error(err)
					}
				})
				if missing := restoreTar(t, s, tarOf(t, entry{"a", "gone"}), 0); len(missing) != 0 {
					t.Errorf("still missing %q", missing)
				}
				wantDrain(t, s, 0)
				wantObject(t, d.Driver, it.StorageKey, false)
			})
		}
	})
	// Out of the trash while the bytes go to the trash key: they are put again where the file is now.
	t.Run("restored", func(t *testing.T) {
		s, b, d := restoreStore(t, true)
		it := addFile(t, s, 1, "secret")
		lose(t, d, it.StorageKey)
		if _, _, err := s.Trash(ctx, 1, it.PID); err != nil {
			t.Fatal(err)
		}
		during(d, func(string) {
			if _, err := b.Exec(`UPDATE core_media SET trashed_at = NULL WHERE id = ?`, it.ID); err != nil {
				t.Error(err)
			}
		})
		if missing := restoreTar(t, s, tarOf(t, entry{"a", "secret"}), 1); len(missing) != 0 {
			t.Errorf("still missing %q", missing)
		}
		if got := keyOf(t, s, it); got != it.StorageKey {
			t.Errorf("key = %q", got)
		}
		wantBody(t, d, it.StorageKey, "secret")
		// The trash key made for it is nobody's.
		if len(d.puts) < 2 {
			t.Fatalf("puts %q", d.puts)
		}
		wantQueued(t, b, d.puts[len(d.puts)-2])
	})
	// The file took other bytes between the first look and its entry: what the tar has is not its any more.
	t.Run("replaced", func(t *testing.T) {
		s, b, d := restoreStore(t, true)
		it, other := addFile(t, s, 1, "before"), addFile(t, s, 1, "other")
		lose(t, d, it.StorageKey, other.StorageKey)
		during(d, func(string) {
			if _, err := b.Exec(`UPDATE core_media SET sha256 = 'x', storage_key = '1/new' WHERE id = ?`, it.ID); err != nil {
				t.Error(err)
			}
		})
		missing := restoreTar(t, s, tarOf(t, entry{"a", "other"}, entry{"b", "before"}), 1)
		if want := (VerifyProblem{it.PID, "1/new", "missing"}); len(missing) != 1 || missing[0] != want {
			t.Errorf("still missing %q, want %q", missing, want)
		}
		wantObject(t, d.Driver, it.StorageKey, false)
		wantObject(t, d.Driver, "1/new", false)
	})
}

// wantHidden fails unless the trashed file it is under a trash key with body, and its public object gone after a drain.
func wantHidden(t *testing.T, s *Store, b *bun.DB, d *tap, it Item, body string) {
	t.Helper()
	key := keyOf(t, s, it)
	if !trashKeyRe.MatchString(key) {
		t.Fatalf("key = %q", key)
	}
	wantBody(t, d, key, body)
	if d.opts[key] != (storage.PutOptions{MIME: "image/png", CacheControl: storage.CacheNone}) {
		t.Errorf("stored with %+v", d.opts[key])
	}
	wantDrain(t, s, 0)
	wantObject(t, d.Driver, it.StorageKey, false)
	wantBody(t, d, key, body)
	wantQueued(t, b)
}

// trashedInPlace is a file in the trash whose object is under its public key.
func trashedInPlace(t *testing.T, s *Store, b *bun.DB, body string) Item {
	t.Helper()
	it := addFile(t, s, 1, body)
	if _, err := b.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T09:00:00Z' WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	return it
}

// A trashed file whose good bytes are public needs the hide too, whatever the tar has.
func TestRestoreFromTarHidesGood(t *testing.T) {
	s, b, d := restoreStore(t, true)
	it := trashedInPlace(t, s, b, "secret")
	if missing := restoreTar(t, s, tarOf(t, entry{"a", "other"}), 0); len(missing) != 0 {
		t.Errorf("still missing %q", missing)
	}
	wantHidden(t, s, b, d, it, "secret")

	// Told when it cannot be done.
	it = trashedInPlace(t, s, b, "second secret")
	d.fail = func(op, key string) error {
		if op == "put" {
			return errDown
		}
		return nil
	}
	missing := restoreTar(t, s, tarOf(t), 0)
	if len(missing) != 1 || missing[0].PID != it.PID || !strings.Contains(missing[0].Problem, "public key") || !strings.Contains(missing[0].Problem, "connection refused") {
		t.Errorf("still missing %q", missing)
	}
}

func TestHideTrashed(t *testing.T) {
	ctx := context.Background()
	s, b, d := restoreStore(t, true)
	live, lost, wrong, good, moved := addFile(t, s, 1, "live"), trashedInPlace(t, s, b, "lost"), trashedInPlace(t, s, b, "wrong size"), trashedInPlace(t, s, b, "good"), addFile(t, s, 2, "moved")
	if _, _, err := s.Trash(ctx, 2, moved.PID); err != nil {
		t.Fatal(err)
	}
	wantDrain(t, s, 0)
	lose(t, d, lost.StorageKey)
	overwrite(t, d, wrong.StorageKey, "wrong")
	rows := map[string]map[string]any{}
	for _, it := range []Item{live, lost, wrong, moved, good} {
		rows[it.PID] = rowOf(t, b, it)
	}
	logs := captureLogs(t)

	// The bucket refuses: nothing changes, the failure is logged.
	d.fail = func(op, key string) error {
		if op == "put" {
			return errDown
		}
		return nil
	}
	left, err := s.HideTrashed(ctx)
	if err != nil || len(left) != 2 || left[0].PID != wrong.PID || left[1].PID != good.PID || !strings.Contains(logs.String(), good.PID) {
		t.Errorf("%q, %v, logs %s", left, err, logs)
	}
	wantRow(t, b, good, rows[good.PID])
	wantObject(t, d.Driver, good.StorageKey, true)

	// The next day it does not. A lost one and one with other bytes stay; a changed row wins.
	d.fail = nil
	wantDrain(t, s, 0)
	left, err = s.HideTrashed(ctx)
	if err != nil || len(left) != 1 || left[0].PID != wrong.PID || !strings.Contains(left[0].Problem, "another size") {
		t.Errorf("%q, %v", left, err)
	}
	wantHidden(t, s, b, d, good, "good")
	for _, it := range []Item{live, lost, wrong, moved} {
		wantRow(t, b, it, rows[it.PID])
	}
	undone := trashedInPlace(t, s, b, "undone")
	d.fail = func(op, key string) error {
		if op == "put" {
			if _, err := b.Exec(`UPDATE core_media SET trashed_at = NULL WHERE id = ?`, undone.ID); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	if left, err := s.HideTrashed(ctx); err != nil || len(left) != 1 || keyOf(t, s, undone) != undone.StorageKey {
		t.Errorf("%q, %v, key %q", left, err, keyOf(t, s, undone))
	}
	wantBody(t, d, undone.StorageKey, "undone")
	if q := queued(t, b); len(q) != 1 || !isTrashKey(q[0]) {
		t.Errorf("queue %q, want the copy nobody names", q)
	}

	// A bucket that is down costs three files.
	for i := range 5 {
		trashedInPlace(t, s, b, fmt.Sprintf("file %d", i))
	}
	calls := 0
	d.fail = func(op, key string) error { calls++; return errDown }
	if left, err := s.HideTrashed(ctx); !errors.Is(err, errDown) || len(left) != 3 || calls != 3 {
		t.Errorf("%q, %v after %d calls", left, err, calls)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.HideTrashed(cctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}

	// On the local disk nothing is public.
	s, b, d = restoreStore(t, false)
	it := trashedInPlace(t, s, b, "local")
	if left, err := s.HideTrashed(ctx); err != nil || len(left) != 0 || keyOf(t, s, it) != it.StorageKey {
		t.Errorf("local: %q, %v", left, err)
	}
}

// endless is a tar whose first entry has no end; it runs f after a while.
type endless struct {
	head *bytes.Reader
	n    int
	f    func()
}

func (e *endless) Read(p []byte) (int, error) {
	if e.head.Len() > 0 {
		return e.head.Read(p)
	}
	if e.n++; e.n == 10 {
		e.f()
	}
	clear(p)
	return len(p), nil
}

// An entry that no file needs is not read into memory or expanded, and Ctrl-C ends a tar that does not.
func TestRestoreFromTarEndless(t *testing.T) {
	s, _, _ := restoreStore(t, true)
	var head bytes.Buffer
	if err := tar.NewWriter(&head).WriteHeader(&tar.Header{Name: "big", Mode: 0o644, Size: 1 << 50}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if _, _, err := s.RestoreFromTar(ctx, &endless{bytes.NewReader(head.Bytes()), 0, cancel}); !errors.Is(err, context.Canceled) {
		t.Errorf("in an entry: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	if _, _, err := s.RestoreFromTar(ctx, &endless{bytes.NewReader(tarOf(t)), 0, cancel}); !errors.Is(err, context.Canceled) {
		t.Errorf("after the end: %v", err)
	}
}

func TestRestoreFromTarBadTar(t *testing.T) {
	first, second := strings.Repeat("a", 700), strings.Repeat("b", 700)
	zeros := string(make([]byte, 1024)) // a body that looks like the end of a tar
	whole := tarOf(t, entry{"1", first}, entry{"2", second})
	withZeros := tarOf(t, entry{"1", first}, entry{"0", zeros})
	for _, c := range []struct {
		name string
		tar  []byte
		want int
	}{
		{"in a body", whole[:512+1024+512+300], 1},
		{"in a header", whole[:512+1024+200], 1},
		{"between entries", whole[:512+1024], 1},
		{"in the padding", whole[:512+900], 1},
		{"after a body of zeros", withZeros[:512+1024+512+1024], 1},
		{"garbage after an entry", append(bytes.Clone(whole[:512+1024]), bytes.Repeat([]byte("garbage!"), 200)...), 1},
		{"garbage", bytes.Repeat([]byte("garbage!"), 200), 0},
		{"short garbage", []byte("ssh: connect: refused"), 0},
		{"empty", nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _, d := restoreStore(t, true)
			a, b := addFile(t, s, 1, first), addFile(t, s, 1, second)
			lose(t, d, a.StorageKey, b.StorageKey)
			n, missing, err := s.RestoreFromTar(context.Background(), bytes.NewReader(c.tar))
			if err == nil || n != c.want || len(missing) != 2-c.want {
				t.Errorf("restored %d, still missing %q, %v", n, missing, err)
			}
			wantObject(t, d.Driver, a.StorageKey, c.want > 0)
			wantObject(t, d.Driver, b.StorageKey, false)
		})
	}
}

// What is left of the stream after the tar is read, so that the sender does not fail.
func TestRestoreFromTarReadsAll(t *testing.T) {
	s, _, _ := restoreStore(t, true)
	r := bytes.NewReader(append(tarOf(t, entry{"a", "a"}), make([]byte, 1<<20)...))
	if _, _, err := s.RestoreFromTar(context.Background(), r); err != nil || r.Len() != 0 {
		t.Errorf("%v, %d bytes not read", err, r.Len())
	}
}

func TestRestoreFromTarStorageDown(t *testing.T) {
	s, _, d := restoreStore(t, true)
	var entries []entry
	for i := range 5 {
		body := fmt.Sprintf("file %d", i)
		lose(t, d, addFile(t, s, 1, body).StorageKey)
		entries = append(entries, entry{body, body})
	}
	body := tarOf(t, entries...)
	puts := 0
	d.fail = func(op, key string) error {
		if op == "put" {
			puts++
			return errDown
		}
		return nil
	}
	n, missing, err := s.RestoreFromTar(context.Background(), bytes.NewReader(body))
	if !errors.Is(err, errDown) || n != 0 || len(missing) != 5 || puts != storageFailures {
		t.Errorf("restored %d, %q, %v after %d puts", n, missing, err, puts)
	}

	// One refused file does not stop the others.
	first := ""
	d.fail = func(op, key string) error {
		if op == "put" && (first == "" || first == key) {
			first = key
			return errDown
		}
		return nil
	}
	missing = restoreTar(t, s, body, 4)
	if len(missing) != 1 || missing[0].Key != first || !strings.Contains(missing[0].Problem, "connection refused") {
		t.Errorf("still missing %q", missing)
	}

	// A put that never ends.
	d.fail = nil
	d.stall = func(op, _ string) bool { return op == "put" }
	s.fileTimeout = 30 * time.Millisecond
	missing = restoreTar(t, s, body, 0)
	if len(missing) != 1 || !strings.Contains(missing[0].Problem, "no end within 30ms") {
		t.Errorf("still missing %q", missing)
	}

	// Bytes that do not read back as they were put are no repair.
	d.stall, d.corrupt = nil, func(string) bool { return true }
	s.fileTimeout = fileTimeout
	if n, missing, err := s.RestoreFromTar(context.Background(), bytes.NewReader(body)); err != nil || n != 0 || len(missing) != 5 {
		t.Errorf("restored %d, %q, %v", n, missing, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.RestoreFromTar(ctx, bytes.NewReader(body)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// The other side of a restore beside a running server: the trash found no original, and the restore put it back
// before the row was trashed.
func TestTrashLostOriginalComesBack(t *testing.T) {
	ctx := context.Background()
	s, b, mem := newRemoteStore(t)
	it := addFile(t, s, 1, "secret")
	if err := mem.Delete(ctx, it.StorageKey); err != nil {
		t.Fatal(err)
	}
	opens := 0
	mem.Fail = func(op, key string) error {
		if op != "open" || key != it.StorageKey {
			return nil
		}
		// After the first look, which finds nothing.
		if opens++; opens == 2 {
			mem.Fail = nil
			putBody(t, mem, it.StorageKey, "secret")
		}
		return nil
	}
	got, changed, err := s.Trash(ctx, 1, it.PID)
	if err != nil || !changed || !trashKeyRe.MatchString(got.StorageKey) {
		t.Fatalf("Trash = %+v %t %v", got, changed, err)
	}
	if key := keyOf(t, s, it); key != got.StorageKey || bodyOf(t, mem, key) != "secret" || mem.Options(key).CacheControl != storage.CacheNone {
		t.Errorf("key %q, %+v", key, mem.Options(key))
	}
	wantQueued(t, b, it.StorageKey)
	wantDrain(t, s, 0)
	wantObjects(t, mem, got.StorageKey)
}

func putBody(t *testing.T, d storage.Driver, key, body string) {
	t.Helper()
	if err := d.Put(context.Background(), key, strings.NewReader(body), int64(len(body)), storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
}
