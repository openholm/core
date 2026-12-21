package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLocalFiles(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "media")
	f := NewLocalFiles(dir)
	list := func() (keys []string) {
		t.Helper()
		if err := f.List(ctx, func(o Object) error { keys = append(keys, o.Key); return nil }); err != nil {
			t.Fatal(err)
		}
		return keys
	}
	if got := list(); len(got) != 0 {
		t.Errorf("no directory: listed %q", got)
	}
	if _, err := f.Open(ctx, "1/a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no directory: Open = %v", err)
	}

	local := NewLocal(dir)
	for _, k := range []string{"1/a", "1/фото b", "2/c"} {
		if err := local.Put(ctx, k, strings.NewReader(k), int64(len(k)), PutOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// Links: to a file and a directory outside, and to a directory inside.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "a"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"1/link": filepath.Join(outside, "a"), "out": outside, "in": "1"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := list(), []string{"1/a", "1/link", "1/фото b", "2/c", "in", "out"}; !slices.Equal(got, want) {
		t.Errorf("listed %q, want %q", got, want)
	}
	var size int64
	f.List(ctx, func(o Object) error {
		if o.Key == "1/a" {
			size = o.Size
			if o.Modified.IsZero() {
				t.Error("no time")
			}
		}
		return nil
	})
	if size != 3 {
		t.Errorf("size = %d", size)
	}
	stop := errors.New("stop")
	if err := f.List(ctx, func(Object) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("List = %v", err)
	}

	for _, k := range []string{"1/link", "out/a", "in/a", "out", "1", "", "../media/1/a", "/etc/passwd", `1\a`} {
		if r, err := f.Open(ctx, k); err == nil {
			r.Close()
			t.Errorf("Open %q went through", k)
		}
		if _, err := f.Stat(ctx, k); err == nil {
			t.Errorf("Stat %q went through", k)
		}
		if err := f.Delete(ctx, k); err == nil {
			t.Errorf("Delete %q went through", k)
		}
	}
	if err := f.Put(ctx, "1/new", strings.NewReader("x"), 1, PutOptions{}); err == nil {
		t.Error("Put went through")
	}
	if b, err := os.ReadFile(filepath.Join(outside, "a")); err != nil || string(b) != "outside" {
		t.Errorf("outside: %q %v", b, err)
	}

	r, err := f.Open(ctx, "1/фото b")
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(b) != "1/фото b" {
		t.Errorf("read %q %v", b, err)
	}
	if n, err := f.Stat(ctx, "1/a"); err != nil || n != 3 {
		t.Errorf("Stat = %d %v", n, err)
	}
	if err := f.Delete(ctx, "1/a"); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete(ctx, "1/a"); err != nil {
		t.Errorf("a second Delete = %v", err)
	}
	if got, want := list(), []string{"1/link", "1/фото b", "2/c", "in", "out"}; !slices.Equal(got, want) {
		t.Errorf("left %q, want %q", got, want)
	}
}
