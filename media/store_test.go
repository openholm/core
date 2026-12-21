package media

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/media/storage"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
)

// newStore returns a Store over a migrated temp DB with sites 1 and 2, and its local storage dir.
func newStore(t *testing.T) (*Store, *bun.DB, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(dir, "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1, 2} {
		if _, err := b.ExecContext(ctx, `INSERT INTO core_sites (id, name, default_locale, theme, created_at) VALUES (?, 's', 'en', 't', 'x')`, id); err != nil {
			t.Fatal(err)
		}
	}
	media := filepath.Join(dir, "media")
	now := func() time.Time { return time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC) }
	return NewStore(b, storage.NewLocal(media), now), b, media
}

func create(t *testing.T, s *Store, siteID int64, copyN int, body string) (Item, error) {
	t.Helper()
	it := Item{SiteID: siteID, Kind: KindImage, MIME: "image/png", Name: "Фото 1.png", Size: int64(len(body)), SHA256: "abc", CopyN: copyN}
	err := s.Create(context.Background(), &it, bytes.NewReader([]byte(body)))
	return it, err
}

func TestCreateAndGet(t *testing.T) {
	s, _, dir := newStore(t)
	ctx := context.Background()
	it, err := create(t, s, 1, 0, "bytes")
	if err != nil {
		t.Fatal(err)
	}
	if !ValidPID(it.PID) || it.StorageKey != "1/2026/11/"+it.PID+"-Фото-1.png" {
		t.Fatalf("pid %q key %q", it.PID, it.StorageKey)
	}
	if b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(it.StorageKey))); err != nil || string(b) != "bytes" {
		t.Fatalf("stored %q, %v", b, err)
	}
	got, err := s.Get(ctx, 1, it.PID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != it.ID || got.Name != "Фото 1.png" || got.FocalX != 0.5 || got.Trashed() || !got.CreatedAt.Equal(it.CreatedAt) || got.Width != 0 {
		t.Errorf("Get = %+v", got)
	}
	for _, c := range []struct {
		site int64
		pid  string
	}{{2, it.PID}, {1, "000000000000"}, {1, "../../etc/pw"}} {
		if _, err := s.Get(ctx, c.site, c.pid); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%d, %q) = %v, want ErrNotFound", c.site, c.pid, err)
		}
	}
}

// Equal bytes are one live file per site unless kept on purpose as a copy.
func TestCreateDuplicate(t *testing.T) {
	s, b, dir := newStore(t)
	first, err := create(t, s, 1, 0, "bytes")
	if err != nil {
		t.Fatal(err)
	}
	dup, err := create(t, s, 1, 0, "bytes")
	if !errors.Is(err, ErrDuplicate) {
		t.Fatalf("second create = %v, want ErrDuplicate", err)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(dup.StorageKey))); !os.IsNotExist(err) {
		t.Errorf("the refused copy's bytes were kept: %v", err)
	}
	if _, err := create(t, s, 1, 1, "bytes"); err != nil {
		t.Errorf("copy 1 = %v", err)
	}
	if _, err := create(t, s, 2, 0, "bytes"); err != nil {
		t.Errorf("other site = %v", err)
	}
	// A trashed file no longer blocks its bytes.
	if _, err := b.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := create(t, s, 1, 0, "bytes"); err != nil {
		t.Errorf("after trash = %v", err)
	}
}

// A long name in a 3-byte script still makes a storage key the local file system takes (NAME_MAX 255 bytes).
func TestCreateLongCJKName(t *testing.T) {
	s, _, dir := newStore(t)
	name := strings.Repeat("写", 130) + ".png"
	it := Item{SiteID: 1, Kind: KindImage, MIME: "image/png", Name: name, Size: 5, SHA256: "cjk"}
	if err := s.Create(context.Background(), &it, bytes.NewReader([]byte("bytes"))); err != nil {
		t.Fatal(err)
	}
	last := it.StorageKey[strings.LastIndexByte(it.StorageKey, '/')+1:]
	if len(last) > maxKeyName+len(it.PID)+1 || !strings.HasPrefix(last, it.PID+"-写") || !strings.HasSuffix(last, ".png") || !utf8.ValidString(last) {
		t.Errorf("key name %q (%d bytes)", last, len(last))
	}
	if b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(it.StorageKey))); err != nil || string(b) != "bytes" {
		t.Errorf("stored %q, %v", b, err)
	}
	if got, err := s.Get(context.Background(), 1, it.PID); err != nil || got.Name != name || got.FileName() != SafeName(name) {
		t.Errorf("Get = %q %q, %v", got.Name, got.FileName(), err)
	}
}

func TestMediaTokenAttribution(t *testing.T) {
	s, b, _ := newStore(t)
	tokCtx := module.WithActor(context.Background(), module.Actor{UserID: 1, TokenID: 7})
	it := Item{SiteID: 1, Kind: KindImage, MIME: "image/png", Name: "a.png", Size: 5, SHA256: "abc"}
	if err := s.Create(tokCtx, &it, strings.NewReader("bytes")); err != nil {
		t.Fatal(err)
	}
	tokens := func() (created, updated sql.NullInt64) {
		t.Helper()
		if err := b.QueryRowContext(context.Background(),
			`SELECT created_by_token, updated_by_token FROM core_media WHERE pid = ?`, it.PID).Scan(&created, &updated); err != nil {
			t.Fatal(err)
		}
		return created, updated
	}
	if c, u := tokens(); !c.Valid || c.Int64 != 7 || !u.Valid || u.Int64 != 7 {
		t.Fatalf("after upload: tokens = %v %v, want 7 7", c, u)
	}
	// A change by a user without a token clears the update token and keeps the creator's.
	hidden := true
	if _, _, _, err := s.Update(context.Background(), 1, it.PID, Patch{Hidden: &hidden}); err != nil {
		t.Fatal(err)
	}
	if c, u := tokens(); !c.Valid || c.Int64 != 7 || u.Valid {
		t.Errorf("after update without token: tokens = %v %v, want 7 NULL", c, u)
	}
	hidden = false
	if _, _, _, err := s.Update(tokCtx, 1, it.PID, Patch{Hidden: &hidden}); err != nil {
		t.Fatal(err)
	}
	if _, u := tokens(); !u.Valid || u.Int64 != 7 {
		t.Errorf("after update by token: updated_by_token = %v, want 7", u)
	}
}
