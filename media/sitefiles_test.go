package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// SiteFiles lists every file of one site, trashed ones included; DropFiles removes their originals and variants and
// leaves the other site's alone.
func TestSiteFilesAndDropFiles(t *testing.T) {
	s, _, dir := newStore(t)
	ctx := context.Background()
	cache := t.TempDir()
	s.SetCacheDir(cache)
	live, err := create(t, s, 1, 0, "live")
	if err != nil {
		t.Fatal(err)
	}
	trashed, err := create(t, s, 1, 1, "trashed")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Trash(ctx, 1, trashed.PID); err != nil {
		t.Fatal(err)
	}
	other, err := create(t, s, 2, 0, "other")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []Item{live, trashed, other} {
		if err := os.MkdirAll(filepath.Join(cache, it.PID, "abcd1234"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	files, err := s.SiteFiles(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []SiteFile{{PID: live.PID, Key: live.StorageKey}, {PID: trashed.PID, Key: trashed.StorageKey}}
	slices.SortFunc(files, func(a, b SiteFile) int { return strings.Compare(a.PID, b.PID) })
	slices.SortFunc(want, func(a, b SiteFile) int { return strings.Compare(a.PID, b.PID) })
	if !slices.Equal(files, want) {
		t.Fatalf("SiteFiles = %v, want %v", files, want)
	}

	if failed := s.DropFiles(ctx, files); failed != 0 {
		t.Errorf("DropFiles failed = %d, want 0", failed)
	}
	for _, it := range []Item{live, trashed} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(it.StorageKey))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("original of %s: %v", it.PID, err)
		}
		if _, err := os.Stat(filepath.Join(cache, it.PID)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("variants of %s: %v", it.PID, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(other.StorageKey))); err != nil {
		t.Errorf("other site's original: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cache, other.PID)); err != nil {
		t.Errorf("other site's variants: %v", err)
	}
	// Already gone: deleting again is no failure.
	if failed := s.DropFiles(ctx, files); failed != 0 {
		t.Errorf("second DropFiles failed = %d, want 0", failed)
	}
}

// A key the driver refuses counts as a failure and stops nothing else.
func TestDropFilesCountsFailures(t *testing.T) {
	s, _, _ := newStore(t)
	ctx := context.Background()
	it, err := create(t, s, 1, 0, "x")
	if err != nil {
		t.Fatal(err)
	}
	failed := s.DropFiles(ctx, []SiteFile{{PID: "000000000000", Key: "../escape"}, {PID: it.PID, Key: it.StorageKey}})
	if failed != 1 {
		t.Errorf("failed = %d, want 1", failed)
	}
}
