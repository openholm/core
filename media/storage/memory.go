package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

// Memory is a Driver and Lister for tests: a bucket held in memory, safe for concurrent use. It has no prefix of
// its own, so List returns everything.
type Memory struct {
	// Fail, when set, runs first in every call with the operation ("put", "open", "stat", "delete", "list") and its
	// key ("" for list); its error is the call's. It may call the Memory. Set it while no call is running.
	Fail func(op, key string) error

	mu      sync.Mutex
	objects map[string]memObject
}

// memObject is a stored object; data is never changed in place.
type memObject struct {
	data     []byte
	opts     PutOptions
	modified time.Time
}

// NewMemory returns an empty Memory.
func NewMemory() *Memory { return &Memory{objects: map[string]memObject{}} }

// begin is what every call does first.
func (m *Memory) begin(ctx context.Context, op, key string) error {
	if op != "list" {
		if err := checkKey(key); err != nil {
			return err
		}
	}
	if m.Fail != nil {
		if err := m.Fail(op, key); err != nil {
			return fmt.Errorf("storage: memory %s %s: %w", op, key, err)
		}
	}
	return ctx.Err()
}

func (m *Memory) get(key string) (memObject, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.objects[key]
	if !ok {
		return memObject{}, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	return o, nil
}

// Put reads the whole body before it stores anything.
func (m *Memory) Put(ctx context.Context, key string, r io.Reader, size int64, o PutOptions) error {
	if err := m.begin(ctx, "put", key); err != nil {
		return err
	}
	data, err := io.ReadAll(&sizedReader{r: r, left: size})
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("storage: memory put %s: %w", key, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = memObject{data: data, opts: o, modified: time.Now()}
	return nil
}

type memReader struct{ *bytes.Reader }

func (memReader) Close() error { return nil }

func (m *Memory) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	if err := m.begin(ctx, "open", key); err != nil {
		return nil, err
	}
	o, err := m.get(key)
	if err != nil {
		return nil, err
	}
	return memReader{bytes.NewReader(o.data)}, nil
}

func (m *Memory) Delete(ctx context.Context, key string) error {
	if err := m.begin(ctx, "delete", key); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

func (m *Memory) Stat(ctx context.Context, key string) (int64, error) {
	if err := m.begin(ctx, "stat", key); err != nil {
		return 0, err
	}
	o, err := m.get(key)
	return int64(len(o.data)), err
}

// List calls fn for what was stored when it began, in key order.
func (m *Memory) List(ctx context.Context, fn func(Object) error) error {
	if err := m.begin(ctx, "list", ""); err != nil {
		return err
	}
	m.mu.Lock()
	all := make([]Object, 0, len(m.objects))
	for k, o := range m.objects {
		all = append(all, Object{Key: k, Size: int64(len(o.data)), Modified: o.modified})
	}
	m.mu.Unlock()
	slices.SortFunc(all, func(a, b Object) int { return strings.Compare(a.Key, b.Key) })
	for _, o := range all {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fn(o); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// Options are what the object was stored with; zero for a missing key.
func (m *Memory) Options(key string) PutOptions {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.objects[key].opts
}
