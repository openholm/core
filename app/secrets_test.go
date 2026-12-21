package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"openholm.com/core/config"
	"openholm.com/core/preview"
)

// storedSecret reads a row of core_secrets of a.
func storedSecret(t *testing.T, a *App, name string) []byte {
	t.Helper()
	var key []byte
	if err := a.db.QueryRowContext(context.Background(), "SELECT value FROM core_secrets WHERE name = ?", name).Scan(&key); err != nil {
		t.Fatalf("core_secrets %s: %v", name, err)
	}
	return key
}

// A share link made before the key moved into the database (sealed with the preview.key file) is shown again by the
// first start of the new release, and by a second copy on the same database.
func TestPreviewLinkShownAfterKeyMove(t *testing.T) {
	quietLogs(t)
	ctx := context.Background()
	dir := t.TempDir()
	fileKey := bytes.Repeat([]byte{5}, 32)
	if err := os.WriteFile(filepath.Join(dir, "preview.key"), fileKey, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: dir}
	first, err := New(ctx, cfg, testdataTheme())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { first.Close() })
	if err := first.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := createSite(t, first, "one.localhost", "t")
	// The old release's store: it sealed with the file's key.
	old := preview.NewStore(first.db, time.Now)
	old.SetKey(fileKey)
	raw, err := old.Create(ctx, s.ID, "notes.note", "n1", preview.KindShare, time.Hour, 0, true)
	if err != nil {
		t.Fatal(err)
	}

	list, err := first.previews.List(ctx, s.ID, "notes.note", "n1")
	if err != nil || len(list) != 1 || list[0].Raw != raw {
		t.Fatalf("first copy: list = %+v, %v; want the link %q", list, err, raw)
	}
	if got := storedSecret(t, first, "preview.key"); !bytes.Equal(got, fileKey) {
		t.Errorf("stored preview.key = %x, want the file's %x", got, fileKey)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "preview.key")); err != nil || !bytes.Equal(b, fileKey) {
		t.Errorf("the key file changed or went: %v", err)
	}

	// A second copy, on the same database, the key file gone: it uses the stored key, and a
	// link made by either copy shows on both.
	second, err := New(ctx, config.Config{Addr: "127.0.0.1:0", DataDir: dir}, testdataTheme())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { second.Close() })
	if err := os.Remove(filepath.Join(dir, "preview.key")); err != nil {
		t.Fatal(err)
	}
	raw2, err := second.previews.Create(ctx, s.ID, "notes.note", "n1", preview.KindShare, time.Hour, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string]*App{"first": first, "second": second} {
		list, err := a.previews.List(ctx, s.ID, "notes.note", "n1")
		if err != nil || len(list) != 2 || (list[0].Raw != raw && list[1].Raw != raw) || (list[0].Raw != raw2 && list[1].Raw != raw2) {
			t.Errorf("%s copy: list = %+v, %v; want both links", name, list, err)
		}
	}
}

// Registrar.Secret hands a module its own keys only.
func TestRegistrarSecret(t *testing.T) {
	quietLogs(t)
	ctx := context.Background()
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
	a, err := New(ctx, cfg, testdataTheme())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	r := &registrar{app: a, name: "forms"}
	k1, err := r.Secret("forms.key")
	if err != nil || len(k1) != 32 {
		t.Fatalf("Secret = %d bytes, %v", len(k1), err)
	}
	if k2, err := r.Secret("forms.key"); err != nil || !bytes.Equal(k1, k2) {
		t.Fatalf("second Secret differs: %v", err)
	}
	for _, name := range []string{"preview.key", "forms.", "forms.a/b", "forms", ""} {
		if _, err := r.Secret(name); err == nil {
			t.Errorf("Secret(%q) = nil error, want a refusal", name)
		}
	}
}
