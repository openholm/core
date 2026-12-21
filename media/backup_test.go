package media

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// readTar returns the entries of a tar by name.
func readTar(t *testing.T, b []byte) (map[string]string, map[string]time.Time) {
	t.Helper()
	files, times := map[string]string{}, map[string]time.Time{}
	tr := tar.NewReader(bytes.NewReader(b))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, times
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name], times[h.Name] = string(body), h.ModTime
	}
}

func TestMediaTarSince(t *testing.T) {
	s, b, _ := newStore(t)
	ctx := context.Background()
	old := addFile(t, s, 1, "old bytes")
	mid := addFile(t, s, 1, "new bytes")
	trashed := addFile(t, s, 2, "trashed bytes")
	set := func(id int64, at string) {
		if _, err := b.ExecContext(ctx, `UPDATE core_media SET updated_at = ? WHERE id = ?`, at, id); err != nil {
			t.Fatal(err)
		}
	}
	set(old.ID, "2026-11-10T08:00:00Z")
	set(mid.ID, "2026-11-12T09:30:00Z")
	set(trashed.ID, "2026-11-14T10:00:00Z")
	if _, err := b.ExecContext(ctx, `UPDATE core_media SET trashed_at = ? WHERE id = ?`, "2026-11-14T10:00:00Z", trashed.ID); err != nil {
		t.Fatal(err)
	}

	since := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	var out bytes.Buffer
	if err := s.WriteTar(ctx, &out, since); err != nil {
		t.Fatal(err)
	}
	files, times := readTar(t, out.Bytes())
	if len(files) != 3 || files[mid.StorageKey] != "new bytes" || files[trashed.StorageKey] != "trashed bytes" {
		t.Fatalf("entries = %v, want the two files after since and the marker", files)
	}
	if _, ok := files[old.StorageKey]; ok {
		t.Errorf("the file from before since is in the tar")
	}
	if !times[mid.StorageKey].Equal(time.Date(2026, 11, 12, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("mtime = %v, want updated_at", times[mid.StorageKey])
	}
	// The marker is the last entry and names the newest updated_at, the next run's since.
	if got := files[SinceMarker]; got != "2026-11-14T10:00:00Z\n" {
		t.Errorf("marker = %q", got)
	}

	// Nothing newer: no files, and the marker keeps the since it was given.
	out.Reset()
	if err := s.WriteTar(ctx, &out, time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	files, _ = readTar(t, out.Bytes())
	if len(files) != 1 || files[SinceMarker] != "2026-11-14T10:00:00Z\n" {
		t.Errorf("second pull = %v, want only the marker", files)
	}

	// From the epoch every file comes.
	out.Reset()
	if err := s.WriteTar(ctx, &out, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if files, _ = readTar(t, out.Bytes()); len(files) != 4 {
		t.Errorf("full pull = %d entries, want 4", len(files))
	}
}

// One unreadable original does not stop a pull: the rest comes, in a whole tar without a marker.
func TestTarSkipsMissing(t *testing.T) {
	s, b, local, _ := migrateStore(t)
	ctx := context.Background()
	bodies := map[string]string{}
	var its []Item
	for i, body := range []string{"first", "missing", "refused", "cut off", "short", "changed", "last"} {
		it := addFile(t, s, 1, body)
		if _, err := b.ExecContext(ctx, `UPDATE core_media SET updated_at = ? WHERE id = ?`, fmt.Sprintf("2026-11-10T08:00:0%dZ", i), it.ID); err != nil {
			t.Fatal(err)
		}
		its, bodies[it.StorageKey] = append(its, it), body
	}
	missing, refused, cut, short, changed := its[1], its[2], its[3], its[4], its[5]
	lose(t, local, missing.StorageKey)
	overwrite(t, local, short.StorageKey, "shor")
	overwrite(t, local, changed.StorageKey, "CHANGED") // the puller's good copy must not be replaced by these bytes
	local.fail = func(op, key string) error {
		if key == refused.StorageKey {
			return errDown
		}
		return nil
	}
	local.cut = func(key string) bool { return key == cut.StorageKey } // it opens, and fails while it is read

	var out bytes.Buffer
	err := s.WriteTar(ctx, &out, time.Time{})
	var skipped *SkippedError
	if !errors.As(err, &skipped) || !strings.Contains(err.Error(), "5 of 7") {
		t.Fatalf("err = %v", err)
	}
	var keys []string
	for _, f := range skipped.Files {
		keys = append(keys, f.PID+" "+f.Key)
		if f.Problem == "" {
			t.Errorf("no reason for %s", f.Key)
		}
	}
	var want []string
	for _, it := range []Item{missing, refused, cut, short, changed} {
		want = append(want, it.PID+" "+it.StorageKey)
		delete(bodies, it.StorageKey)
	}
	if !slices.Equal(keys, want) {
		t.Errorf("skipped %q, want %q", keys, want)
	}
	// Whole, every readable file in it, and no marker: the puller keeps its old since.
	files, _ := readTar(t, out.Bytes())
	if !maps.Equal(files, bodies) {
		t.Errorf("entries %q, want %q", files, bodies)
	}
	if n := out.Len(); n%512 != 0 || !bytes.Equal(out.Bytes()[n-1024:], make([]byte, 1024)) {
		t.Errorf("%d bytes without the end of a tar", n)
	}

	// The puller going away, the database or a cancelled run end it at once.
	local.fail, local.cut = nil, nil
	if err := s.WriteTar(ctx, failingWriter{}, time.Time{}); err == nil || errors.As(err, &skipped) {
		t.Errorf("failing writer: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	local.fail = func(string, string) error { cancel(); return cctx.Err() }
	out.Reset()
	if err := s.WriteTar(cctx, &out, time.Time{}); !errors.Is(err, context.Canceled) || errors.As(err, &skipped) {
		t.Errorf("cancelled: %v", err)
	}
	local.fail = nil
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteTar(ctx, &out, time.Time{}); err == nil || errors.As(err, &skipped) {
		t.Errorf("database closed: %v", err)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestMediaTarOverlap(t *testing.T) {
	s, b, _ := newStore(t) // the clock reads 2026-11-18T10:00:00Z
	ctx := context.Background()
	recent := addFile(t, s, 1, "recent bytes")
	quiet := addFile(t, s, 1, "quiet bytes")
	set := func(id int64, at string) {
		if _, err := b.ExecContext(ctx, `UPDATE core_media SET updated_at = ? WHERE id = ?`, at, id); err != nil {
			t.Fatal(err)
		}
	}
	pull := func(since time.Time) (map[string]string, time.Time) {
		var out bytes.Buffer
		if err := s.WriteTar(ctx, &out, since); err != nil {
			t.Fatal(err)
		}
		files, _ := readTar(t, out.Bytes())
		next, err := time.Parse(timeFormat, strings.TrimSpace(files[SinceMarker]))
		if err != nil {
			t.Fatalf("marker %q: %v", files[SinceMarker], err)
		}
		delete(files, SinceMarker)
		return files, next
	}

	// A row inside the last 5 minutes: the marker stays 5 minutes behind the pull, so the next pull has it again.
	set(recent.ID, "2026-11-18T09:58:00Z")
	set(quiet.ID, "2026-11-18T09:00:00Z")
	files, next := pull(time.Time{})
	if len(files) != 2 || !next.Equal(time.Date(2026, 11, 18, 9, 55, 0, 0, time.UTC)) {
		t.Fatalf("first pull = %v, marker %v, want both files and 09:55:00", files, next)
	}
	files, next2 := pull(next)
	if len(files) != 1 || files[recent.StorageKey] != "recent bytes" || !next2.Equal(next) {
		t.Fatalf("second pull = %v, marker %v, want the recent file only and the same marker", files, next2)
	}

	// A row stamped in the same second as the newest one and committed after the pull is not lost.
	same := addFile(t, s, 2, "late bytes")
	set(same.ID, "2026-11-18T09:58:00Z")
	if files, _ = pull(next2); files[same.StorageKey] != "late bytes" {
		t.Errorf("a late row of an already seen second is missing: %v", files)
	}

	// Once the clock moves past the overlap the marker catches up and the pull is empty.
	s.now = func() time.Time { return time.Date(2026, 11, 18, 10, 10, 0, 0, time.UTC) }
	files, next = pull(next2)
	if len(files) != 2 || !next.Equal(time.Date(2026, 11, 18, 9, 58, 0, 0, time.UTC)) {
		t.Fatalf("pull after 10 minutes = %v, marker %v", files, next)
	}
	if files, _ = pull(next); len(files) != 0 {
		t.Errorf("quiet pull = %v, want only the marker", files)
	}
}

func TestCreateStampsAfterPut(t *testing.T) {
	s, _, _ := newStore(t)
	ticks := []time.Time{time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC), time.Date(2026, 11, 18, 10, 0, 7, 0, time.UTC)}
	s.now = func() time.Time {
		at := ticks[0]
		if len(ticks) > 1 {
			ticks = ticks[1:]
		}
		return at
	}
	it, err := create(t, s, 1, 0, "slow")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(context.Background(), 1, it.PID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.UpdatedAt.Equal(ticks[0]) || got.UpdatedAt.Second() != 7 || !got.CreatedAt.Equal(got.UpdatedAt) {
		t.Errorf("times = %v, %v, want the second read of the clock (after the Put)", got.CreatedAt, got.UpdatedAt)
	}
}
