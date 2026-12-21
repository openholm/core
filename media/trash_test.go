package media

import (
	"context"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"openholm.com/core/theme"
)

// The purge removes trash older than 30 days: the row (and what hangs on it), the original and the variants.
func TestPurgeTrash(t *testing.T) {
	s, b, dir := newStore(t)
	ctx := context.Background()
	cache := t.TempDir()
	s.SetCacheDir(cache)
	t0 := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	clock := t0
	s.now = func() time.Time { return clock }
	old, err := upload(s, "old.png", pngOf(t, 4, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	recent, err := upload(s, "recent.png", pngOf(t, 4, 3, color.Black))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ExecContext(ctx, `INSERT INTO core_media_text (media_id, locale, alt) VALUES (?, 'en', 'x')`, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cache, old.PID, "abcd1234"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Trash(ctx, 1, old.PID); err != nil {
		t.Fatal(err)
	}
	clock = t0.Add(2 * 24 * time.Hour)
	if _, _, err := s.Trash(ctx, 1, recent.PID); err != nil {
		t.Fatal(err)
	}

	clock = t0.Add(31 * 24 * time.Hour)
	n, err := s.PurgeTrash(ctx, clock.Add(-TrashDays*24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("purged %d %v, want 1", n, err)
	}
	if _, err := s.Get(ctx, 1, old.PID); !errors.Is(err, ErrNotFound) {
		t.Errorf("old row: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(old.StorageKey))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old original: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cache, old.PID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old variants: %v", err)
	}
	var texts int
	b.QueryRowContext(ctx, `SELECT COUNT(*) FROM core_media_text`).Scan(&texts)
	if texts != 0 {
		t.Errorf("%d texts left", texts)
	}
	if it, err := s.Get(ctx, 1, recent.PID); err != nil || !it.Trashed() {
		t.Errorf("recent trash: %+v %v", it, err)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(recent.StorageKey))); err != nil {
		t.Errorf("recent original: %v", err)
	}
}

// The cache pass removes what no current file, preset or hash names; what is current stays.
func TestPurgeCacheKeepsCurrent(t *testing.T) {
	s, _, _ := newStore(t)
	ctx := context.Background()
	cache := t.TempDir()
	s.SetCacheDir(cache)
	it, err := upload(s, "a.png", pngOf(t, 1000, 700, color.White))
	if err != nil {
		t.Fatal(err)
	}
	card := preset(t, "fit 400x webp q75")
	presets := func(context.Context, int64) (map[string]theme.Preset, error) {
		return map[string]theme.Preset{"card": card}, nil
	}
	key, err := s.Variant(ctx, it, card, 400)
	if err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(cache, filepath.FromSlash(key))
	stale := []string{
		filepath.Join(filepath.Dir(current), "400.00000000.webp"),     // an older hash of the same size
		filepath.Join(filepath.Dir(current), "123.00000000.webp"),     // a size the preset no longer has
		filepath.Join(cache, it.PID, "deadbeef", "400.11111111.webp"), // a preset changed or gone
		filepath.Join(cache, "0123456789ab", "x", "1.2.webp"),         // a file that is gone
	}
	for _, p := range stale {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PurgeCache(ctx, presets); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(current); err != nil {
		t.Errorf("current variant removed: %v", err)
	}
	for _, p := range stale {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s kept: %v", p, err)
		}
	}
	for _, d := range []string{filepath.Join(cache, it.PID, "deadbeef"), filepath.Join(cache, "0123456789ab")} {
		if _, err := os.Stat(d); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s kept: %v", d, err)
		}
	}
}

// Purge deletes one file of the trash at once, whatever its age: the row, the original and the variants. The library's
// files are refused, and another site's file is not found.
func TestPurgeOne(t *testing.T) {
	s, _, dir := newStore(t)
	ctx := context.Background()
	cache := t.TempDir()
	s.SetCacheDir(cache)
	it, err := upload(s, "a.png", pngOf(t, 4, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	other, err := upload(s, "b.png", pngOf(t, 4, 3, color.Black))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Purge(ctx, 1, it.PID); !errors.Is(err, ErrNotTrashed) {
		t.Fatalf("live file: %v, want ErrNotTrashed", err)
	}
	for _, f := range []Item{it, other} {
		if _, _, err := s.Trash(ctx, 1, f.PID); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(cache, it.PID, "abcd1234"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Purge(ctx, 2, it.PID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another site: %v, want ErrNotFound", err)
	}
	if err := s.Purge(ctx, 1, it.PID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, 1, it.PID); !errors.Is(err, ErrNotFound) {
		t.Errorf("row: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(it.StorageKey))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("original: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cache, it.PID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("variants: %v", err)
	}
	if err := s.Purge(ctx, 1, it.PID); !errors.Is(err, ErrNotFound) {
		t.Errorf("again: %v, want ErrNotFound", err)
	}
	if got, err := s.Get(ctx, 1, other.PID); err != nil || !got.Trashed() {
		t.Errorf("the other file: %+v %v", got, err)
	}
}

// The trash lists what was trashed last first, hidden files too, in pages; the live files are not in it.
func TestListTrashed(t *testing.T) {
	s, _, _ := newStore(t)
	ctx := context.Background()
	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	var pids []string
	for i := range 4 {
		it, err := upload(s, "f.png", pngOf(t, 4+i, 3, color.White))
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, it.PID)
	}
	// 0 and 1 in the same second, 2 an hour later; 3 stays.
	for i, at := range []time.Duration{0, 0, time.Hour} {
		clock = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).Add(at)
		if _, _, err := s.Trash(ctx, 1, pids[i]); err != nil {
			t.Fatal(err)
		}
	}
	hidden := true
	if _, _, _, err := s.Update(ctx, 1, pids[0], Patch{Hidden: &hidden}); !errors.Is(err, ErrTrashed) {
		t.Fatalf("a trashed file was changed: %v", err)
	}
	want := []string{pids[2], pids[1], pids[0]}
	var got []string
	after := ""
	for {
		page, more, err := s.List(ctx, ListQuery{SiteID: 1, Trashed: true, After: after, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range page {
			got = append(got, it.PID)
		}
		if !more {
			break
		}
		after = page[len(page)-1].Cursor()
	}
	if !slices.Equal(got, want) {
		t.Errorf("trash = %v, want %v", got, want)
	}
	live, _, err := s.List(ctx, ListQuery{SiteID: 1})
	if err != nil || len(live) != 1 || live[0].PID != pids[3] {
		t.Errorf("live = %+v, %v", live, err)
	}
	// A cursor of the library's list is not one of the trash.
	if _, _, err := s.List(ctx, ListQuery{SiteID: 1, Trashed: true, After: live[0].Cursor()}); !errors.Is(err, ErrCursor) {
		t.Errorf("foreign cursor: %v", err)
	}
	if st, err := s.Stats(ctx, 1); err != nil || st.Files != 1 || st.Trashed != 3 {
		t.Errorf("stats = %+v, %v", st, err)
	}
}
