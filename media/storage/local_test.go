package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// failingReader yields n bytes, then fails.
type failingReader struct{ n int }

func (f *failingReader) Read(p []byte) (int, error) {
	if f.n == 0 {
		return 0, errors.New("connection reset")
	}
	k := min(len(p), f.n)
	for i := range k {
		p[i] = 'x'
	}
	f.n -= k
	return k, nil
}

// files lists every regular file under dir, relative.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	return out
}

func TestLocalPutAtomic(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d := NewLocal(dir)
	const key = "1/2026/11/abcdef012345-a.png"

	// A Put whose reader fails leaves nothing behind.
	if err := d.Put(ctx, key, &failingReader{n: 5000}, 10000, PutOptions{MIME: "image/png", CacheControl: CachePublic}); err == nil {
		t.Fatal("Put with a failing reader succeeded")
	}
	if _, err := d.Stat(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Stat after a failed Put = %v, want ErrNotFound", err)
	}
	if f := files(t, dir); len(f) != 0 {
		t.Fatalf("files left after a failed Put: %v", f)
	}
	// A short body is a failed Put too.
	if err := d.Put(ctx, key, strings.NewReader("short"), 10, PutOptions{MIME: "image/png", CacheControl: CachePublic}); err == nil {
		t.Fatal("Put of 5 bytes declared as 10 succeeded")
	}
	if f := files(t, dir); len(f) != 0 {
		t.Fatalf("files left after a short Put: %v", f)
	}

	body := []byte("0123456789abcdefghij")
	if err := d.Put(ctx, key, bytes.NewReader(body), int64(len(body)), PutOptions{MIME: "image/png", CacheControl: CachePublic}); err != nil {
		t.Fatal(err)
	}
	// A failed overwrite keeps the stored file whole.
	if err := d.Put(ctx, key, &failingReader{n: 3}, 20, PutOptions{MIME: "image/png", CacheControl: CachePublic}); err == nil {
		t.Fatal("failing overwrite succeeded")
	}
	if f := files(t, dir); len(f) != 1 {
		t.Fatalf("files after a failed overwrite: %v, want the one stored file", f)
	}
	if n, err := d.Stat(ctx, key); err != nil || n != int64(len(body)) {
		t.Fatalf("Stat = %d, %v", n, err)
	}
	rc, err := d.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Seek(10, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != "abcdefghij" {
		t.Errorf("read after Seek(10) = %q", got)
	}

	if err := d.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(ctx, key); err != nil {
		t.Errorf("Delete of a missing key = %v, want nil", err)
	}
	if _, err := d.Open(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Errorf("Open after Delete = %v, want ErrNotFound", err)
	}
}

func TestLocalRefusesBadKeys(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dir := filepath.Join(root, "media")
	d := NewLocal(dir)
	for _, key := range []string{"", "/etc/passwd", "../x", "1/../../x", "a//b", "a/./b", `a\..\..\x`, "a/"} {
		if err := d.Put(ctx, key, strings.NewReader("x"), 1, PutOptions{MIME: "text/plain", CacheControl: CachePublic}); !errors.Is(err, ErrBadKey) {
			t.Errorf("Put(%q) = %v, want ErrBadKey", key, err)
		}
		if _, err := d.Open(ctx, key); !errors.Is(err, ErrBadKey) {
			t.Errorf("Open(%q) = %v, want ErrBadKey", key, err)
		}
		if _, err := d.Stat(ctx, key); !errors.Is(err, ErrBadKey) {
			t.Errorf("Stat(%q) = %v, want ErrBadKey", key, err)
		}
		if err := d.Delete(ctx, key); !errors.Is(err, ErrBadKey) {
			t.Errorf("Delete(%q) = %v, want ErrBadKey", key, err)
		}
	}
	if f := files(t, root); len(f) != 0 {
		t.Errorf("files written for bad keys: %v", f)
	}
}
