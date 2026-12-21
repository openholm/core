// Package storage keeps media originals behind one interface: a local directory or an S3-compatible bucket.
// Keys are opaque slash-separated paths chosen by the media store ("<site>/<yyyy>/<mm>/<pid>-<name>").
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"
)

var (
	// ErrNotFound is a key with no stored object.
	ErrNotFound = errors.New("storage: not found")
	// ErrBadKey is a key that is empty, absolute, or has empty, "." or ".." parts or a backslash.
	ErrBadKey = errors.New("storage: bad key")
	// ErrNoPrefix is a List of a bucket with no prefix configured: the rest of the bucket is not the core's to read.
	ErrNoPrefix = errors.New("storage: no prefix configured")
)

// Cache-Control values of stored objects, as a public media host sends them.
const (
	CachePublic = "public, max-age=31536000, s-maxage=86400, immutable" // originals and variants: browsers a year, the CDN a day
	CacheNone   = "no-store"                                            // trash and probes
)

// PutOptions are what is stored with an object; a local directory keeps neither.
type PutOptions struct{ MIME, CacheControl string }

// Driver stores and reads objects by key.
type Driver interface {
	// Put stores exactly size bytes of r under key, replacing what was there. A failed Put leaves the
	// previous object (or none) in place, never a partial one.
	Put(ctx context.Context, key string, r io.Reader, size int64, o PutOptions) error
	// Open reads the object; Seek lets http.ServeContent answer Range requests.
	Open(ctx context.Context, key string) (io.ReadSeekCloser, error)
	// Delete removes the object; a missing one is no error.
	Delete(ctx context.Context, key string) error
	// Stat returns the object's size.
	Stat(ctx context.Context, key string) (int64, error)
}

// Object is a listed object; Key is a Driver key, without the prefix.
type Object struct {
	Key      string
	Size     int64
	Modified time.Time
}

// Lister lists the stored objects.
type Lister interface {
	// List calls fn for every object under the configured prefix, and for nothing outside it, until fn fails; that
	// error is returned. A nil error means the listing was complete. ErrNoPrefix when no prefix is configured.
	List(ctx context.Context, fn func(Object) error) error
}

// checkKey refuses keys that could leave the storage root.
func checkKey(key string) error {
	if !fs.ValidPath(key) || key == "." || strings.Contains(key, `\`) {
		return fmt.Errorf("%w: %q", ErrBadKey, key)
	}
	return nil
}

// sizedReader fails when r does not hold exactly size bytes.
type sizedReader struct {
	r    io.Reader
	left int64
}

func (s *sizedReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.left -= int64(n)
	if s.left < 0 {
		return n, errors.New("storage: body longer than its size")
	}
	if err == io.EOF && s.left > 0 {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}
