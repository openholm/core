package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
)

// badPut is a driver whose Put stores what bad makes of the body (nil: nothing) and says that all went well. Open of a
// key just put fails with reread, if set.
type badPut struct {
	storage.Driver
	bad    func([]byte) []byte
	reread error
	put    []string // keys
}

func (d *badPut) Put(ctx context.Context, key string, r io.Reader, size int64, o storage.PutOptions) error {
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	d.put = append(d.put, key)
	if body = d.bad(body); body == nil {
		return nil
	}
	return d.Driver.Put(ctx, key, bytes.NewReader(body), int64(len(body)), o)
}

func (d *badPut) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	for _, k := range d.put {
		if k == key && d.reread != nil {
			return nil, d.reread
		}
	}
	return d.Driver.Open(ctx, key)
}

// The old object goes only once the new one was read back.
func TestCopyReadBack(t *testing.T) {
	ctx := context.Background()
	same := func(b []byte) []byte { return b }
	for name, c := range map[string]struct {
		bad    func([]byte) []byte
		reread error
	}{
		"other bytes": {bad: func(b []byte) []byte { b = bytes.Clone(b); b[0] ^= 1; return b }},
		"cut":         {bad: func(b []byte) []byte { return b[:len(b)-1] }},
		"not stored":  {bad: func([]byte) []byte { return nil }},
		"not read":    {bad: same, reread: errDown},
	} {
		t.Run(name, func(t *testing.T) {
			// wantKept runs f, a move of the file it, on a driver that stores badly, and fails unless it is refused and
			// changes nothing but the queue, which has the new key.
			wantKept := func(s *Store, b *bun.DB, it Item, f func() error) {
				t.Helper()
				logs := captureLogs(t)
				good := s.drv
				key, row, body := keyOf(t, s, it), rowOf(t, b, it), bodyOf(t, good, keyOf(t, s, it))
				d := &badPut{Driver: good, bad: c.bad, reread: c.reread}
				s.drv = d
				err := f()
				s.drv = good
				if err == nil || errors.Is(err, storage.ErrNotFound) || errors.Is(err, ErrStorage) != (c.reread != nil) {
					t.Errorf("err = %v\n%s", err, logs)
				}
				wantRow(t, b, it, row)
				if got := bodyOf(t, good, key); got != body {
					t.Errorf("old object = %q", got)
				}
				if len(d.put) != 1 {
					t.Fatalf("put %q", d.put)
				}
				if s.remote {
					wantQueued(t, b, d.put[0])
					wantDrain(t, s, 0)
				}
				wantObject(t, good, d.put[0], false)
				if got := bodyOf(t, good, key); got != body {
					t.Errorf("old object after the drain = %q", got)
				}
			}
			t.Run("trash", func(t *testing.T) {
				s, b, _ := newRemoteStore(t)
				it := addFile(t, s, 1, "bytes")
				wantKept(s, b, it, func() error { _, _, err := s.Trash(ctx, 1, it.PID); return err })
			})
			for where, remote := range map[string]bool{"undo": true, "undo, local": false} {
				t.Run(where, func(t *testing.T) {
					s, b, d := restoreStore(t, true)
					it := addFile(t, s, 1, "bytes")
					it, _, err := s.Trash(ctx, 1, it.PID)
					if err != nil {
						t.Fatal(err)
					}
					wantDrain(t, s, 0)
					s.drv, s.remote = d.Driver, remote
					wantKept(s, b, it, func() error { _, _, err := s.Restore(ctx, 1, it.PID); return err })
				})
			}
			t.Run("daily hide", func(t *testing.T) {
				s, b, d := restoreStore(t, true)
				s.drv = d.Driver
				it := trashedInPlace(t, s, b, "bytes")
				wantKept(s, b, it, func() error {
					left, err := s.HideTrashed(ctx)
					if err != nil || len(left) != 1 || left[0].PID != it.PID {
						t.Errorf("%q, %v", left, err)
					}
					// The failure is logged, not returned.
					if c.reread != nil {
						return storageErr(errDown)
					}
					return errBadCopy
				})
			})
		})
	}
}

// What is wrong but whole can still be moved out of the public key: the row's hash is not the test.
func TestCopyReadBackWrongBytes(t *testing.T) {
	s, b, d := restoreStore(t, true)
	it := trashedInPlace(t, s, b, "bytes")
	overwrite(t, d, it.StorageKey, "BYTES")
	if left, err := s.HideTrashed(context.Background()); err != nil || len(left) != 0 {
		t.Errorf("%q, %v", left, err)
	}
	wantHidden(t, s, b, d, it, "BYTES")
}
