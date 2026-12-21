package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// sweepNow is when the sweeps of the tests run: what they stored a moment ago is two days old then.
func sweepNow() time.Time { return time.Now().Add(48 * time.Hour) }

// young is a listing in which the objects keys are fresh.
type young struct {
	storage.Lister
	keys []string
	mod  time.Time
}

func (y young) List(ctx context.Context, fn func(storage.Object) error) error {
	return y.Lister.List(ctx, func(o storage.Object) error {
		for _, k := range y.keys {
			if k == o.Key {
				o.Modified = y.mod
			}
		}
		return fn(o)
	})
}

func listerOf(t *testing.T, d *tap) storage.Lister {
	t.Helper()
	l, ok := d.Driver.(storage.Lister)
	if !ok {
		t.Fatalf("%T does not list", d.Driver)
	}
	return l
}

func runSweep(b *bun.DB, l storage.Lister, drv, local storage.Driver, yes bool) (string, error) {
	var out bytes.Buffer
	err := Sweep(context.Background(), b, l, drv, local, SweepOptions{Yes: yes, Now: sweepNow(), Out: &out})
	return out.String(), err
}

func TestSweep(t *testing.T) {
	s, b, bucket := restoreStore(t, true)
	live, trashed := addFile(t, s, 1, "live"), addFile(t, s, 1, "trashed")
	if _, _, err := s.Trash(context.Background(), 1, trashed.PID); err != nil {
		t.Fatal(err)
	}
	wantDrain(t, s, 0)
	named := []string{live.StorageKey, keyOf(t, s, trashed), addVariant(t, b, bucket, live, "p/400.00000000.webp"), "1/queued", "1/young", "trash/young"}
	queueKeys(t, s, b, "1/queued")
	old := []string{"1/orphan", "1/v/x/фото b.webp", "trash/old", ".probe/old"}
	putObjects(t, bucket, append(old, "1/queued", "1/young", "trash/young")...)
	bucket.puts, bucket.deletes = nil, nil
	now := sweepNow()
	// The age is the bucket's time against the run's clock; a day and not less.
	l := young{listerOf(t, bucket), []string{"1/young", "trash/young"}, now.Add(-24 * time.Hour)}
	var out bytes.Buffer
	run := func(yes bool) (string, error) {
		out.Reset()
		err := Sweep(context.Background(), b, l, bucket, nil, SweepOptions{Yes: yes, Now: now, Out: &out})
		return out.String(), err
	}

	text, err := run(false)
	if err != nil {
		t.Fatal(err)
	}
	wantOutput(t, text, `^media sweep: 4 objects, 4 bytes that nothing names, older than 24 hours$`, `nothing was deleted`)
	for _, k := range old {
		wantOutput(t, text, `^  `+regexp.QuoteMeta(k)+`$`)
		wantObject(t, bucket.Driver, k, true)
	}
	for _, k := range named {
		if strings.Contains(text, k+"\n") {
			t.Errorf("%s is listed", k)
		}
	}
	nothingDeleted(t, bucket)

	if text, err = run(true); err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	wantOutput(t, text, `^media sweep: 4 of 4 objects deleted, 4 bytes$`)
	for _, k := range old {
		wantOutput(t, text, `^deleted  `+regexp.QuoteMeta(k)+`$`)
		wantObject(t, bucket.Driver, k, false)
	}
	for _, k := range named {
		wantObject(t, bucket.Driver, k, true)
	}
	if len(bucket.deletes) != 4 || len(bucket.puts) != 0 {
		t.Errorf("deleted %q, put %q", bucket.deletes, bucket.puts)
	}
	wantQueued(t, b, "1/queued")
	if text, err = run(true); err != nil || !strings.Contains(text, "0 objects") {
		t.Errorf("again: %v\n%s", err, text)
	}

	// An object without a time, and no clock: nothing is old.
	putObjects(t, bucket, "1/orphan")
	l.keys, l.mod = append(l.keys, "1/orphan"), time.Time{}
	if text, err = run(true); err != nil || !strings.Contains(text, "0 objects") {
		t.Errorf("no time: %v\n%s", err, text)
	}
	l.keys, now = nil, time.Time{}
	if text, err = run(true); err != nil || !strings.Contains(text, "0 objects") {
		t.Errorf("no clock: %v\n%s", err, text)
	}
	wantObject(t, bucket.Driver, "1/orphan", true)
}

// What a row names by the time of the delete stays: the references are read again before each delete.
func TestSweepChecksAgain(t *testing.T) {
	s, b, bucket := restoreStore(t, true)
	live := addFile(t, s, 1, "live")
	var keys []string
	for i := range sweepBatch + 20 {
		keys = append(keys, fmt.Sprintf("1/%04d", i))
	}
	putObjects(t, bucket, keys...)
	late := keys[50:] // of the same batch as the first delete
	done := false
	d := deleteHook{bucket, func(key string) error {
		if !done {
			done = true
			if _, err := b.Exec(`UPDATE core_media SET storage_key = ? WHERE id = ?`, late[0], live.ID); err != nil {
				t.Error(err)
			}
			if _, err := b.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, 'v', ?)`, live.ID, late[1]); err != nil {
				t.Error(err)
			}
			queueKeys(t, s, b, late[2])
		}
		return nil
	}}
	out, err := runSweep(b, listerOf(t, bucket), d, nil, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantOutput(t, out, `117 of 120 objects deleted, 117 bytes, 3 kept \(named meanwhile\)$`)
	for i, k := range late {
		wantObject(t, bucket.Driver, k, i < 3)
	}
	if n := strings.Count(out, "\n  1/"); n != len(keys) {
		t.Errorf("%d keys listed", n)
	}

	// Long lists are printed whole.
	for i := range 250 {
		putObjects(t, bucket, fmt.Sprintf("2/%04d", i))
	}
	out, err = runSweep(b, listerOf(t, bucket), bucket, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out, "\n  2/"); n != 250 {
		t.Errorf("%d keys listed", n)
	}
}

// A deleting command in the wrong place: another data dir, another bucket, a move to local that is not done.
func TestSweepRefuses(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	l := listerOf(t, bucket)
	putObjects(t, bucket, "1/orphan", "1/other")
	refused := func(name, want string, d storage.Driver) {
		t.Helper()
		for _, yes := range []bool{false, true} {
			out, err := runSweep(b, l, bucket, d, yes)
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(out, "1/orphan") {
				t.Errorf("%s, yes %t: %v\n%s", name, yes, err, out)
			}
		}
		wantObject(t, bucket.Driver, "1/orphan", true)
		nothingDeleted(t, bucket)
	}
	refused("no rows, s3", "no media rows: wrong data dir?", nil)
	refused("no rows, local", "no media rows: wrong data dir?", local)

	it := addFile(t, s, 1, "one")
	refused("another bucket", "none of the files of this database", nil)
	addVariant(t, b, bucket, it, "p/400.00000000.webp")
	refused("variants, local", "media migrate --to local", local)

	// A young object counts as one of the files: the listing is of any age.
	putBody(t, bucket, it.StorageKey, "one")
	y := young{l, []string{it.StorageKey}, sweepNow()}
	if out, err := runSweep(b, y, bucket, nil, false); err != nil || !strings.Contains(out, "2 objects") {
		t.Errorf("%v\n%s", err, out)
	}
}

// deleteHook is a driver that runs hook before each Delete; its error is the call's.
type deleteHook struct {
	storage.Driver
	hook func(key string) error
}

func (d deleteHook) Delete(ctx context.Context, key string) error {
	if err := d.hook(key); err != nil {
		return err
	}
	return d.Driver.Delete(ctx, key)
}

func TestSweepFailures(t *testing.T) {
	s, b, bucket := restoreStore(t, true)
	addFile(t, s, 1, "live")
	putObjects(t, bucket, "1/a", "1/b", "1/c", "1/d", "1/e")
	l := listerOf(t, bucket)
	calls := 0
	out, err := runSweep(b, l, deleteHook{bucket, func(string) error { calls++; return errDown }}, nil, true)
	if !errors.Is(err, errDown) || calls != storageFailures {
		t.Errorf("%v after %d deletes", err, calls)
	}
	wantOutput(t, out, `^media sweep: 0 of 5 objects deleted, 0 bytes, 3 failed, 2 not reached$`)

	// One refused object does not stop the others.
	out, err = runSweep(b, l, deleteHook{bucket, func(key string) error {
		if key == "1/b" {
			return errDown
		}
		return nil
	}}, nil, true)
	if err == nil || !strings.Contains(err.Error(), "1 of 5") {
		t.Errorf("err = %v", err)
	}
	wantOutput(t, out, `^not deleted  1/b: .*connection refused$`, `^deleted  1/a$`, `^media sweep: 4 of 5 objects deleted, 4 bytes, 1 failed$`)

	// Ctrl-C.
	putObjects(t, bucket, "1/a", "1/c")
	ctx, cancel := context.WithCancel(context.Background())
	var buf bytes.Buffer
	err = Sweep(ctx, b, l, deleteHook{bucket, func(string) error { cancel(); return nil }}, nil, SweepOptions{Yes: true, Now: sweepNow(), Out: &buf})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v\n%s", err, buf.String())
	}
	wantObject(t, bucket.Driver, "1/c", true)

	// A listing that ends early deletes nothing.
	bucket.deletes = nil
	if _, err := runSweep(b, brokenList{l}, bucket, nil, true); !errors.Is(err, errDown) {
		t.Errorf("broken listing: %v", err)
	}
	// Neither does a database that does not answer.
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := runSweep(b, l, bucket, nil, true); err == nil {
		t.Error("ran without a database")
	}
	nothingDeleted(t, bucket)
}

// brokenList fails after the first object.
type brokenList struct{ storage.Lister }

func (l brokenList) List(ctx context.Context, fn func(storage.Object) error) error {
	n := 0
	return l.Lister.List(ctx, func(o storage.Object) error {
		if n++; n > 1 {
			return errDown
		}
		return fn(o)
	})
}

func TestSweepNoPrefix(t *testing.T) {
	s, b, bucket := restoreStore(t, true)
	addFile(t, s, 1, "live")
	if _, err := runSweep(b, noPrefix{}, bucket, nil, true); !errors.Is(err, storage.ErrNoPrefix) {
		t.Errorf("err = %v", err)
	}
	nothingDeleted(t, bucket)
}

type noPrefix struct{}

func (noPrefix) List(context.Context, func(storage.Object) error) error { return storage.ErrNoPrefix }

// With storage local no row refers to the bucket: everything old under the prefix goes, the queue included, once the
// local disk is seen to hold every original.
func TestSweepLocal(t *testing.T) {
	ctx := context.Background()
	s, b, local, bucket := migrateStore(t)
	it, other := addFile(t, s, 1, "one"), addFile(t, s, 1, "second")
	tr := addTrashed(t, s, 1, "trashed")
	if out, err := runMigrate(b, local, bucket, true, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := runMigrate(b, bucket, local, false, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	putObjects(t, bucket, "1/v/x/left.webp", tr.StorageKey) // the queue names the old key of the trashed file
	wantQueued(t, b, tr.StorageKey)
	keys := []string{it.StorageKey, other.StorageKey, keyOf(t, s, tr), tr.StorageKey, "1/v/x/left.webp"}
	local.puts, bucket.puts = nil, nil
	l := listerOf(t, bucket)

	for name, breakIt := range map[string]func(){
		"missing":         func() { lose(t, local, other.StorageKey) },
		"wrong":           func() { overwrite(t, local, other.StorageKey, "SECOND") },
		"another size":    func() { overwrite(t, local, other.StorageKey, "sec") },
		"missing, hidden": func() { lose(t, local, keyOf(t, s, tr)) },
	} {
		breakIt()
		out, err := runSweep(b, l, bucket, local, true)
		if err == nil || !strings.Contains(err.Error(), "1 of 3 originals") || !strings.Contains(err.Error(), "nothing was deleted") {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
		for _, k := range keys {
			wantObject(t, bucket.Driver, k, true)
		}
		// Listing needs no local disk.
		if out, err := runSweep(b, l, bucket, local, false); err != nil || !strings.Contains(out, "5 objects") {
			t.Errorf("%s: list: %v\n%s", name, err, out)
		}
		overwrite(t, local, other.StorageKey, "second")
		overwrite(t, local, keyOf(t, s, tr), "trashed")
	}
	nothingDeleted(t, bucket, local)

	out, err := runSweep(b, l, bucket, local, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantOutput(t, out, `^media sweep: 5 of 5 objects deleted`)
	for _, k := range keys {
		wantObject(t, bucket.Driver, k, false)
	}
	for k, body := range map[string]string{it.StorageKey: "one", other.StorageKey: "second", keyOf(t, s, tr): "trashed"} {
		wantBody(t, local, k, body)
	}
	nothingDeleted(t, local)
	if problems, n, err := s.Verify(ctx, false); err != nil || len(problems) != 0 || n != 3 {
		t.Errorf("verify: %q %d %v", problems, n, err)
	}
}

// Objects of another prefix of the bucket, also one that starts with the same letters, are never seen.
func TestSweepOtherPrefixS3(t *testing.T) {
	if os.Getenv("OPENHOLM_TEST_S3_ENDPOINT") == "" {
		t.Skip("OPENHOLM_TEST_S3_ENDPOINT not set (make test-s3)")
	}
	s, b, _ := newStore(t)
	p := randomPrefix(t)
	mine, theirs, root := s3Bucket(t, p), s3Bucket(t, p+"2"), s3Bucket(t, "")
	s.drv = mine
	live := addFile(t, s, 1, "live")
	putObjects(t, mine, "1/orphan")
	putObjects(t, theirs, "1/orphan")
	putObjects(t, root, "root-"+p)
	out, err := runSweep(b, mine, mine, nil, true)
	if err != nil || !strings.Contains(out, "1 of 1 objects deleted") {
		t.Fatalf("%v\n%s", err, out)
	}
	wantObject(t, mine, "1/orphan", false)
	wantObject(t, mine, live.StorageKey, true)
	wantObject(t, theirs, "1/orphan", true)
	wantObject(t, root, "root-"+p, true)
	if _, err := runSweep(b, root, root, nil, true); !errors.Is(err, storage.ErrNoPrefix) {
		t.Errorf("no prefix: %v", err)
	}
	wantObject(t, root, "root-"+p, true)
}
