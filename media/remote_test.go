package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// newRemoteStore is newStore on storage s3, over a bucket in memory.
func newRemoteStore(t *testing.T) (*Store, *bun.DB, *storage.Memory) {
	t.Helper()
	s, b, _ := newStore(t)
	mem := storage.NewMemory()
	s.drv = mem
	s.SetRemote("https://media.example.com/openholm")
	return s, b, mem
}

func putObjects(t *testing.T, d storage.Driver, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if err := d.Put(context.Background(), k, strings.NewReader("x"), 1, storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}

func queueKeys(t *testing.T, s *Store, b *bun.DB, keys ...string) {
	t.Helper()
	if err := s.queueDeletes(context.Background(), b, keys...); err != nil {
		t.Fatal(err)
	}
}

// queued lists the delete queue.
func queued(t *testing.T, b *bun.DB) []string {
	t.Helper()
	rows, err := b.Query(`SELECT object_key FROM core_storage_deletes ORDER BY object_key`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantQueued(t *testing.T, b *bun.DB, want ...string) {
	t.Helper()
	if got := queued(t, b); !slices.Equal(got, want) {
		t.Errorf("queue = %q, want %q", got, want)
	}
}

func wantObject(t *testing.T, d storage.Driver, key string, want bool) {
	t.Helper()
	_, err := d.Stat(context.Background(), key)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	if (err == nil) != want {
		t.Errorf("object %s there = %t, want %t", key, err == nil, want)
	}
}

// wantDrain drains and wants wantLeft keys left, with an error exactly when there are some.
func wantDrain(t *testing.T, s *Store, wantLeft int) error {
	t.Helper()
	left, err := s.DrainDeletes(context.Background())
	if (err != nil) != (wantLeft > 0) || left != wantLeft {
		t.Errorf("DrainDeletes = %d, %v, want %d left", left, err, wantLeft)
	}
	return err
}

// hangingDriver answers a Delete only when its context ends.
type hangingDriver struct {
	storage.Driver
	calls int
}

func (d *hangingDriver) Delete(ctx context.Context, key string) error {
	d.calls++
	<-ctx.Done()
	return fmt.Errorf("delete %s: no answer: %w", key, ctx.Err())
}

// captureLogs returns what slog writes until the test ends.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestDrainDeletes(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	putObjects(t, mem, "1/a", "1/b", "1/c", "1/kept")
	queueKeys(t, s, b, "1/a", "1/b", "1/c", "1/missing")
	queueKeys(t, s, b, "1/a", "") // a duplicate, and no key
	var at string
	if err := b.QueryRow(`SELECT queued_at FROM core_storage_deletes WHERE object_key = '1/a'`).Scan(&at); err != nil || at != "2026-11-18T10:00:00Z" {
		t.Errorf("queued_at = %q, %v, want the store's clock", at, err)
	}

	logs := captureLogs(t)
	mem.Fail = func(op, key string) error {
		switch {
		case op == "delete" && key == "1/missing":
			return storage.ErrNotFound // a driver that tells a missing object
		case op == "delete" && key != "1/c":
			return errors.New("unreachable")
		}
		return nil
	}
	if err := wantDrain(t, s, 2); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Errorf("err = %v, want the driver's reason", err)
	}
	wantQueued(t, b, "1/a", "1/b")
	wantObject(t, mem, "1/a", true)
	wantObject(t, mem, "1/c", false)
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 || !strings.Contains(logs.String(), "unreachable") {
		t.Errorf("want one error with the driver's reason, got %d:\n%s", n, logs)
	}

	logs.Reset()
	mem.Fail = nil
	wantDrain(t, s, 0)
	wantQueued(t, b)
	for _, k := range []string{"1/a", "1/b"} {
		wantObject(t, mem, k, false)
	}
	wantObject(t, mem, "1/kept", true)
	if logs.Len() > 0 {
		t.Errorf("logs of a clean drain: %s", logs)
	}
}

// One bad key is skipped whatever its place: the rest go, over several batches, and failures that are not in a row do
// not end the drain.
func TestDrainDeletesSkipsBadKeys(t *testing.T) {
	captureLogs(t)
	s, b, mem := newRemoteStore(t)
	var keys []string
	for i := range 2*drainBatch + 1 {
		keys = append(keys, fmt.Sprintf("1/%04d", i))
	}
	putObjects(t, mem, keys...)
	queueKeys(t, s, b, keys...)
	bad := []string{keys[0], keys[1], keys[3], keys[4], keys[drainBatch-1], keys[2*drainBatch]}
	mem.Fail = func(op, key string) error {
		if op == "delete" && slices.Contains(bad, key) {
			return errors.New("refused")
		}
		return nil
	}
	wantDrain(t, s, len(bad))
	wantQueued(t, b, bad...)
}

// A bucket that fails every call is left alone after drainFailures of them; every key counts as left.
func TestDrainDeletesUnreachable(t *testing.T) {
	logs := captureLogs(t)
	s, b, mem := newRemoteStore(t)
	it, err := create(t, s, 1, 0, "live")
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"0/a", "0/b"}
	for i := range 2 * drainBatch {
		keys = append(keys, fmt.Sprintf("2/%04d", i))
	}
	putObjects(t, mem, keys...)
	queueKeys(t, s, b, keys...)
	queueKeys(t, s, b, it.StorageKey) // between the failures, in use: says nothing about the bucket
	calls := 0
	mem.Fail = func(op, key string) error {
		if op != "delete" {
			return nil
		}
		calls++
		return fmt.Errorf("unreachable %d", calls)
	}
	if err := wantDrain(t, s, len(keys)); err == nil || !strings.Contains(err.Error(), "unreachable 1") {
		t.Errorf("err = %v, want the first reason", err)
	}
	if calls != drainFailures || drainFailures != 3 {
		t.Errorf("%d delete calls, want 3", calls)
	}
	wantQueued(t, b, keys...)
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 || !strings.Contains(logs.String(), "unreachable 1") {
		t.Errorf("want one error with the first reason, got %d:\n%s", n, logs)
	}
}

// A bucket that never answers is given up on after the per-key timeout.
func TestDrainDeletesHanging(t *testing.T) {
	captureLogs(t)
	s, b, mem := newRemoteStore(t)
	if s.deleteTimeout != 20*time.Second {
		t.Errorf("delete timeout = %s, want 20s", s.deleteTimeout)
	}
	d := &hangingDriver{Driver: mem}
	s.drv, s.deleteTimeout = d, 10*time.Millisecond
	queueKeys(t, s, b, "1/a", "1/b", "1/c", "1/d")
	wantDrain(t, s, 4)
	if d.calls != drainFailures {
		t.Errorf("%d delete calls, want %d", d.calls, drainFailures)
	}
	wantQueued(t, b, "1/a", "1/b", "1/c", "1/d")
}

// The caller's deadline passing inside a Delete keeps the bucket's reason, in the error and in the log.
func TestDrainDeletesDeadline(t *testing.T) {
	logs := captureLogs(t)
	s, b, mem := newRemoteStore(t)
	s.drv = &hangingDriver{Driver: mem}
	queueKeys(t, s, b, "1/a", "1/b")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	left, err := s.DrainDeletes(ctx)
	if left != 2 || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "delete 1/a: no answer") {
		t.Errorf("DrainDeletes = %d, %v, want 2 left, the deadline and the driver's reason", left, err)
	}
	if !strings.Contains(logs.String(), "delete 1/a: no answer") {
		t.Errorf("the reason is not logged: %s", logs)
	}

	// A reason seen before the deadline is the one reported.
	s.drv = mem
	dctx, dcancel := context.WithCancel(context.Background())
	mem.Fail = func(op, key string) error {
		if op == "delete" && key == "1/a" {
			return errors.New("refused")
		}
		dcancel()
		return nil
	}
	if left, err := s.DrainDeletes(dctx); left != 2 || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "refused") {
		t.Errorf("DrainDeletes = %d, %v, want 2 left, the cancel and the first reason", left, err)
	}
}

// A cancelled context ends the drain and the rest stays queued.
func TestDrainDeletesCancelled(t *testing.T) {
	captureLogs(t)
	s, b, mem := newRemoteStore(t)
	putObjects(t, mem, "1/a", "1/b", "1/c")
	queueKeys(t, s, b, "1/a", "1/b", "1/c")
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	mem.Fail = func(op, key string) error {
		if op == "delete" {
			calls++
			cancel()
		}
		return nil
	}
	if left, err := s.DrainDeletes(ctx); left != 3 || !errors.Is(err, context.Canceled) {
		t.Errorf("DrainDeletes = %d, %v, want 3 left and context.Canceled", left, err)
	}
	if calls != 1 {
		t.Errorf("%d delete calls after the cancel, want 1", calls)
	}
	wantQueued(t, b, "1/a", "1/b", "1/c")
}

// A database restore may bring back a queue naming keys that rows use now: those objects stay.
func TestDrainSkipsUsedKeys(t *testing.T) {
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
	if _, err := b.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, trashed.ID); err != nil {
		t.Fatal(err)
	}
	const variant = "1/v/abc/p/400.00000000-x.webp"
	if _, err := b.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, 'p/400.00000000.webp', ?)`, it.ID, variant); err != nil {
		t.Fatal(err)
	}
	putObjects(t, mem, variant, "1/gone")
	used := []string{it.StorageKey, trashed.StorageKey, variant}
	queueKeys(t, s, b, append([]string{"1/gone"}, used...)...)
	mem.Fail = func(op, key string) error {
		if op == "delete" && slices.Contains(used, key) {
			t.Errorf("delete of the used key %s", key)
		}
		return nil
	}
	wantDrain(t, s, 0)
	wantQueued(t, b)
	for _, k := range used {
		wantObject(t, mem, k, true)
	}
	wantObject(t, mem, "1/gone", false)

	// The variant's row goes with its file: nothing names the object any more.
	mem.Fail = nil
	if _, err := b.ExecContext(ctx, `DELETE FROM core_media WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	queueKeys(t, s, b, variant)
	wantDrain(t, s, 0)
	wantObject(t, mem, variant, false)
}

// Keys are checked one by one, right before each delete: one taken into use, or taken off the queue, after the drain
// read its batch is not deleted.
func TestDrainRechecksEachKey(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	it, err := create(t, s, 1, 0, "live")
	if err != nil {
		t.Fatal(err)
	}
	putObjects(t, mem, "0/first", "1/taken", "1/unqueued")
	queueKeys(t, s, b, "0/first", "1/taken", "1/unqueued")
	mem.Fail = func(op, key string) error {
		if op != "delete" {
			return nil
		}
		if key != "0/first" {
			t.Errorf("delete of %s", key)
		}
		for _, q := range []string{
			`UPDATE core_media SET storage_key = '1/taken' WHERE pid = '` + it.PID + `'`,
			`DELETE FROM core_storage_deletes WHERE object_key = '1/unqueued'`,
		} {
			if _, err := b.Exec(q); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	wantDrain(t, s, 0)
	wantQueued(t, b)
	wantObject(t, mem, "1/taken", true)
	wantObject(t, mem, "1/unqueued", true)
}

// A context cancelled before the drain began leaves everything, counted.
func TestDrainDeletesCancelledBefore(t *testing.T) {
	s, b, mem := newRemoteStore(t)
	mem.Fail = func(op, key string) error { t.Errorf("%s %s", op, key); return nil }
	queueKeys(t, s, b, "1/a", "1/b")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if left, err := s.DrainDeletes(ctx); left != 2 || !errors.Is(err, context.Canceled) {
		t.Errorf("DrainDeletes = %d, %v, want 2 left and context.Canceled", left, err)
	}
}

// A queued key rolls back with the change that made it unused.
func TestQueueDeletesInTx(t *testing.T) {
	s, b, _ := newRemoteStore(t)
	undo := errors.New("undo")
	err := b.RunInTx(context.Background(), nil, func(ctx context.Context, tx bun.Tx) error {
		if err := s.queueDeletes(ctx, tx, "1/a"); err != nil {
			return err
		}
		return undo
	})
	if !errors.Is(err, undo) {
		t.Fatal(err)
	}
	wantQueued(t, b)
}

// With storage local nothing is queued, drained or recorded; what s3 left queued waits.
func TestQueueLocalNoop(t *testing.T) {
	s, b, _ := newStore(t)
	mem := storage.NewMemory()
	s.drv = mem
	queueKeys(t, s, b, "1/a")
	wantQueued(t, b)

	it, err := create(t, s, 1, 0, "bytes")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO core_storage_deletes (object_key, queued_at) VALUES ('1/old', 'x')`,
		fmt.Sprintf(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (%d, 'n', 'k')`, it.ID),
	} {
		if _, err := b.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	putObjects(t, mem, "1/old")
	wantDrain(t, s, 0)
	wantQueued(t, b, "1/old")
	wantObject(t, mem, "1/old", true)
	if got, err := s.recorded(context.Background(), b, it.ID); err != nil || len(got) != 0 {
		t.Errorf("recorded = %v, %v, want none", got, err)
	}
}

func TestRecorded(t *testing.T) {
	s, b, _ := newRemoteStore(t)
	one, err := create(t, s, 1, 0, "one")
	if err != nil {
		t.Fatal(err)
	}
	two, err := create(t, s, 1, 1, "two")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		id        int64
		name, key string
	}{{one.ID, "p/400.webp", "k1"}, {one.ID, "p/800.webp", "k2"}, {two.ID, "p/400.webp", "k3"}} {
		if _, err := b.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, ?, ?)`, r.id, r.name, r.key); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.recorded(context.Background(), b, one.ID)
	if err != nil || len(got) != 2 || got["p/400.webp"] != "k1" || got["p/800.webp"] != "k2" {
		t.Errorf("recorded = %v, %v", got, err)
	}
}

func TestCopyObject(t *testing.T) {
	s, _, mem := newRemoteStore(t)
	ctx := context.Background()
	putObjects(t, mem, "1/a")
	o := storage.PutOptions{MIME: "image/png", CacheControl: storage.CacheNone}
	if err := s.copyObject(ctx, "1/a", "trash/b", 1, o); err != nil {
		t.Fatal(err)
	}
	f, err := mem.Open(ctx, "trash/b")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if body, err := io.ReadAll(f); err != nil || string(body) != "x" || mem.Options("trash/b") != o {
		t.Errorf("copy = %q %+v, %v", body, mem.Options("trash/b"), err)
	}
	wantObject(t, mem, "1/a", true)
	if err := s.copyObject(ctx, "1/none", "1/c", 1, o); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("copy of a missing object = %v", err)
	}
	if err := s.copyObject(ctx, "1/a", "1/c", 2, o); err == nil {
		t.Error("copy of an object shorter than its row's size succeeded")
	}
	wantObject(t, mem, "1/c", false)
}

func TestRandomKey(t *testing.T) {
	a, err := randomKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := randomKey()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(a) || a == b {
		t.Errorf("keys %q, %q, want different 32 hex characters", a, b)
	}
}
