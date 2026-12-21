package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
)

var (
	_ Driver = (*Local)(nil)
	_ Driver = (*S3)(nil)
	_ Driver = (*Memory)(nil)
	_ Lister = (*S3)(nil)
	_ Lister = (*Memory)(nil)
)

func TestMemory(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	const key = "1/2026/11/abcdef012345-a.png"
	o := PutOptions{MIME: "image/png", CacheControl: CachePublic}
	read := func(k string) string {
		t.Helper()
		rc, err := m.Open(ctx, k)
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// A failing, a short and an overlong body store nothing.
	for name, r := range map[string]io.Reader{"failing": &failingReader{n: 3}, "short": strings.NewReader("short"), "long": strings.NewReader("longer than ten")} {
		if err := m.Put(ctx, key, r, 10, o); err == nil {
			t.Errorf("Put of a %s body succeeded", name)
		}
	}
	if _, err := m.Stat(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Errorf("Stat of a missing key = %v", err)
	}
	if _, err := m.Open(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Errorf("Open of a missing key = %v", err)
	}
	if err := m.Delete(ctx, key); err != nil {
		t.Errorf("Delete of a missing key = %v", err)
	}

	if err := m.Put(ctx, key, strings.NewReader("0123456789"), 10, o); err != nil {
		t.Fatal(err)
	}
	if err := m.Put(ctx, key, &failingReader{n: 3}, 10, PutOptions{}); err == nil {
		t.Error("failing overwrite succeeded")
	}
	if got := read(key); got != "0123456789" || m.Options(key) != o {
		t.Errorf("after a failed overwrite: %q %+v", got, m.Options(key))
	}
	// An open reader keeps what it opened while the key is replaced.
	rc, err := m.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Put(ctx, key, strings.NewReader("new"), 3, PutOptions{MIME: "text/plain", CacheControl: CacheNone}); err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Seek(8, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(rc); string(b) != "89" {
		t.Errorf("old reader = %q", b)
	}
	rc.Close()
	if n, err := m.Stat(ctx, key); err != nil || n != 3 || read(key) != "new" || m.Options(key).CacheControl != CacheNone {
		t.Errorf("after a replace: %d %v %+v", n, err, m.Options(key))
	}

	for _, bad := range []string{"", "/x", "../x", "a//b", `a\b`} {
		_, oerr := m.Open(ctx, bad)
		_, serr := m.Stat(ctx, bad)
		for _, err := range []error{m.Put(ctx, bad, strings.NewReader("x"), 1, o), oerr, serr, m.Delete(ctx, bad)} {
			if !errors.Is(err, ErrBadKey) {
				t.Errorf("%q: %v, want ErrBadKey", bad, err)
			}
		}
	}

	if err := m.Put(ctx, "0/first", strings.NewReader("f"), 1, o); err != nil {
		t.Fatal(err)
	}
	var keys []string
	if err := m.List(ctx, func(ob Object) error {
		if ob.Size == 0 || ob.Modified.IsZero() {
			t.Errorf("%+v", ob)
		}
		keys = append(keys, ob.Key)
		return m.Delete(ctx, ob.Key) // fn may use the driver
	}); err != nil || !slices.Equal(keys, []string{"0/first", key}) {
		t.Errorf("List = %v, %v", keys, err)
	}
	if m.Options(key) != (PutOptions{}) {
		t.Error("options of a deleted key")
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := m.Put(cctx, key, strings.NewReader("x"), 1, o); !errors.Is(err, context.Canceled) {
		t.Errorf("Put with a cancelled context = %v", err)
	}
	if err := m.List(cctx, func(Object) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("List with a cancelled context = %v", err)
	}
}

func TestMemoryFail(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	if err := m.Put(ctx, "k", strings.NewReader("old"), 3, PutOptions{}); err != nil {
		t.Fatal(err)
	}
	down := errors.New("down")
	var ops []string
	m.Fail = func(op, key string) error { ops = append(ops, op+" "+key); return down }
	_, oerr := m.Open(ctx, "k")
	_, serr := m.Stat(ctx, "k")
	for i, err := range []error{oerr, serr, m.Put(ctx, "k", strings.NewReader("new"), 3, PutOptions{}), m.Delete(ctx, "k"), m.List(ctx, func(Object) error { return nil })} {
		if !errors.Is(err, down) {
			t.Errorf("%d: %v", i, err)
		}
	}
	if want := []string{"open k", "stat k", "put k", "delete k", "list "}; !slices.Equal(ops, want) {
		t.Errorf("ops = %q, want %q", ops, want)
	}
	m.Fail = nil
	rc, err := m.Open(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(rc); string(b) != "old" {
		t.Errorf("after failed calls = %q", b)
	}
}

func TestMemoryConcurrent(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 50 {
				key := fmt.Sprintf("k/%d", (i+j)%5)
				body := bytes.Repeat([]byte{byte('a' + i)}, 64)
				m.Put(ctx, key, bytes.NewReader(body), 64, PutOptions{MIME: "text/plain"})
				if rc, err := m.Open(ctx, key); err == nil {
					if b, _ := io.ReadAll(rc); len(b) != 64 || bytes.Count(b, b[:1]) != 64 {
						t.Errorf("mixed object %q", b)
					}
				}
				m.List(ctx, func(Object) error { return nil })
				m.Options(key)
				m.Stat(ctx, key)
				m.Delete(ctx, key)
			}
		})
	}
	wg.Wait()
}
