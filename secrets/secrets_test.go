package secrets_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
	"openholm.com/core/secrets"
)

// newDB opens a migrated core database (a schema of its own under make test-pg).
func newDB(t *testing.T) *bun.DB {
	t.Helper()
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	return b
}

func fileKey(t *testing.T, n byte) (path string, key []byte) {
	t.Helper()
	key = bytes.Repeat([]byte{n}, secrets.KeySize)
	path = filepath.Join(t.TempDir(), "x.key")
	if err := os.WriteFile(path, key, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, key
}

func TestSecretImportedFromFile(t *testing.T) {
	ctx, d := context.Background(), newDB(t)
	path, want := fileKey(t, 7)
	got, err := secrets.Get(ctx, d, "x.key", path, secrets.NewKey)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("Get = %x, %v; want the file's key", got, err)
	}
	// The file is not needed any more, and a later file does not replace the stored key.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	again, err := secrets.Get(ctx, d, "x.key", path, secrets.NewKey)
	if err != nil || !bytes.Equal(again, want) {
		t.Fatalf("second Get = %x, %v; want the same key", again, err)
	}
}

func TestSecretStoredKeyBeatsFile(t *testing.T) {
	ctx, d := context.Background(), newDB(t)
	first, err := secrets.Get(ctx, d, "x.key", "", secrets.NewKey)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := fileKey(t, 9)
	got, err := secrets.Get(ctx, d, "x.key", path, secrets.NewKey)
	if err != nil || !bytes.Equal(got, first) {
		t.Fatalf("Get = %x, %v; want the stored key %x", got, err, first)
	}
}

func TestSecretGeneratedOnce(t *testing.T) {
	ctx, d := context.Background(), newDB(t)
	const n = 8
	var wg sync.WaitGroup
	keys := make([][]byte, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			keys[i], errs[i] = secrets.Get(ctx, d, "x.key", "", secrets.NewKey)
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("Get %d: %v", i, errs[i])
		}
		if len(keys[i]) != secrets.KeySize || !bytes.Equal(keys[i], keys[0]) {
			t.Fatalf("Get %d = %x, want %x for every caller", i, keys[i], keys[0])
		}
	}
	var rows int
	if err := d.NewRaw("SELECT count(*) FROM core_secrets WHERE name = 'x.key'").Scan(ctx, &rows); err != nil || rows != 1 {
		t.Fatalf("rows = %d, %v; want 1", rows, err)
	}
}

func TestSecretInvalidFileIsReplaced(t *testing.T) {
	ctx, d := context.Background(), newDB(t)
	path := filepath.Join(t.TempDir(), "x.key")
	if err := os.WriteFile(path, []byte("too short"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := secrets.Get(ctx, d, "x.key", path, secrets.NewKey)
	if err != nil || len(got) != secrets.KeySize || bytes.Contains(got, []byte("too short")) {
		t.Fatalf("Get = %x, %v; want a new key, not the bad file", got, err)
	}
	if b, _ := os.ReadFile(path); string(b) != "too short" {
		t.Fatalf("the file was changed: %q", b)
	}
}

func TestSecretGenFailure(t *testing.T) {
	ctx, d := context.Background(), newDB(t)
	boom := errors.New("boom")
	if _, err := secrets.Get(ctx, d, "x.key", "", func() ([]byte, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if _, err := secrets.Get(ctx, d, "x.key", "", func() ([]byte, error) { return []byte("short"), nil }); err == nil {
		t.Fatal("a generated key of the wrong size was accepted")
	}
	var rows int
	if err := d.NewRaw("SELECT count(*) FROM core_secrets").Scan(ctx, &rows); err != nil || rows != 0 {
		t.Fatalf("rows = %d, %v; want none stored", rows, err)
	}
}

// A stored value that is not a key (empty, short or long) is an error, like a failed read: it would become an HMAC key
// anyone could guess. Nothing replaces it.
func TestSecretStoredWrongLengthFails(t *testing.T) {
	ctx, d := context.Background(), newDB(t)
	for i, v := range [][]byte{{}, []byte("short"), bytes.Repeat([]byte{7}, secrets.KeySize+1)} {
		name := "x" + string(rune('a'+i)) + ".key"
		if _, err := d.ExecContext(ctx, "INSERT INTO core_secrets (name, value, created_at) VALUES (?, ?, ?)",
			name, v, "2026-12-11T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
		if got, err := secrets.Get(ctx, d, name, "", secrets.NewKey); err == nil {
			t.Errorf("%d stored bytes: Get = %x, want an error", len(v), got)
		}
		var stored []byte
		if err := d.QueryRowContext(ctx, "SELECT value FROM core_secrets WHERE name = ?", name).Scan(&stored); err != nil ||
			!bytes.Equal(stored, v) {
			t.Errorf("%d stored bytes: row now %x, %v; want it unchanged", len(v), stored, err)
		}
	}
}
