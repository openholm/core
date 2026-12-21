package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"openholm.com/core/config"
)

// S3 keeps objects in an S3-compatible bucket, under a prefix. The core streams them to visitors; with a public URL
// configured (s3.public_url), browsers load originals and uploaded variants from the bucket's public host instead.
type S3 struct {
	c      *minio.Client
	bucket string
	prefix string
}

// s3Timeouts bound one try of a request: connecting, and waiting for the answer's headers once the request is sent.
type s3Timeouts struct{ dial, header time.Duration }

// s3Defaults and s3Tries keep a call to a server that is down under two minutes (minio's own: 10 tries of up to a
// minute and a half each): trash and upload requests wait for it.
var s3Defaults = s3Timeouts{dial: 5 * time.Second, header: 30 * time.Second}

const s3Tries = 3

// s3Transport is minio's default transport with the timeouts t.
func s3Transport(secure bool, t s3Timeouts) (*http.Transport, error) {
	tr, err := minio.DefaultTransport(secure)
	if err != nil {
		return nil, err
	}
	tr.DialContext = (&net.Dialer{Timeout: t.dial, KeepAlive: 30 * time.Second}).DialContext
	tr.ResponseHeaderTimeout = t.header
	return tr, nil
}

// NewS3 returns an S3 driver for cfg; it does not reach the server.
func NewS3(cfg config.S3Config) (*S3, error) { return newS3(cfg, s3Defaults) }

func newS3(cfg config.S3Config, t s3Timeouts) (*S3, error) {
	host, secure, err := splitEndpoint(cfg.Endpoint)
	if err != nil {
		return nil, err
	}
	lookup := minio.BucketLookupDNS
	if cfg.PathStyle {
		lookup = minio.BucketLookupPath
	}
	tr, err := s3Transport(secure, t)
	if err != nil {
		return nil, fmt.Errorf("storage: s3: %w", err)
	}
	c, err := minio.New(host, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       secure,
		Region:       cfg.Region,
		BucketLookup: lookup,
		Transport:    tr,
		MaxRetries:   s3Tries, // tries in all, the first included
		// Uploads carry no x-amz-checksum headers or trailers: R2 does not list them for PutObject.
		TrailingHeaders: false,
	})
	if err != nil {
		return nil, fmt.Errorf("storage: s3: %w", err)
	}
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &S3{c: c, bucket: cfg.Bucket, prefix: prefix}, nil
}

// splitEndpoint turns "https://host", "http://host:port" or a bare "host[:port]" (https) into minio's form.
func splitEndpoint(endpoint string) (host string, secure bool, err error) {
	if !strings.Contains(endpoint, "://") {
		return endpoint, true, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false, fmt.Errorf("storage: s3 endpoint %q is not http(s)://host[:port]", endpoint)
	}
	return u.Host, u.Scheme == "https", nil
}

func (s *S3) object(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	return s.prefix + key, nil
}

func notFound(err error) bool {
	code := minio.ToErrorResponse(err).Code
	return code == "NoSuchKey" || code == "NotFound"
}

// Put uploads in one request (or a multipart upload that completes only at the end), so a failed
// Put leaves no partial object.
func (s *S3) Put(ctx context.Context, key string, r io.Reader, size int64, o PutOptions) error {
	obj, err := s.object(key)
	if err != nil {
		return err
	}
	opts := minio.PutObjectOptions{ContentType: o.MIME, CacheControl: o.CacheControl}
	if _, err := s.c.PutObject(ctx, s.bucket, obj, &sizedReader{r: r, left: size}, size, opts); err != nil {
		return fmt.Errorf("storage: s3 put %s: %w", key, err)
	}
	return nil
}

func (s *S3) Stat(ctx context.Context, key string) (int64, error) {
	obj, err := s.object(key)
	if err != nil {
		return 0, err
	}
	info, err := s.c.StatObject(ctx, s.bucket, obj, minio.StatObjectOptions{})
	if notFound(err) {
		return 0, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if err != nil {
		return 0, fmt.Errorf("storage: s3 stat %s: %w", key, err)
	}
	return info.Size, nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	obj, err := s.object(key)
	if err != nil {
		return err
	}
	if err := s.c.RemoveObject(ctx, s.bucket, obj, minio.RemoveObjectOptions{}); err != nil && !notFound(err) {
		return fmt.Errorf("storage: s3 delete %s: %w", key, err)
	}
	return nil
}

// List lists the objects under the prefix. A name this driver cannot address (a folder marker ending in "/") is
// left out, so that Open and Delete take every listed key.
func (s *S3) List(ctx context.Context, fn func(Object) error) error {
	if s.prefix == "" {
		return ErrNoPrefix
	}
	for o := range s.c.ListObjectsIter(ctx, s.bucket, minio.ListObjectsOptions{Prefix: s.prefix, Recursive: true}) {
		if o.Err != nil {
			return fmt.Errorf("storage: s3 list: %w", o.Err)
		}
		key, ok := strings.CutPrefix(o.Key, s.prefix)
		if !ok || checkKey(key) != nil {
			continue
		}
		if err := fn(Object{Key: key, Size: o.Size, Modified: o.LastModified}); err != nil {
			return err
		}
	}
	// The client ends the listing without an error when the context does.
	return ctx.Err()
}

// Open stats the object; reads then fetch from the current offset to the end with one ranged GET,
// and a Seek drops that body so the next read starts a new one.
func (s *S3) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	size, err := s.Stat(ctx, key)
	if err != nil {
		return nil, err
	}
	obj, _ := s.object(key)
	return &s3Reader{ctx: ctx, core: minio.Core{Client: s.c}, bucket: s.bucket, obj: obj, size: size}, nil
}

type s3Reader struct {
	ctx         context.Context
	core        minio.Core
	bucket, obj string
	size, off   int64
	body        io.ReadCloser
}

func (r *s3Reader) Read(p []byte) (int, error) {
	if r.off >= r.size {
		return 0, io.EOF
	}
	if r.body == nil {
		var opts minio.GetObjectOptions
		if r.off > 0 {
			if err := opts.SetRange(r.off, 0); err != nil {
				return 0, err
			}
		}
		body, _, _, err := r.core.GetObject(r.ctx, r.bucket, r.obj, opts)
		if notFound(err) {
			return 0, fmt.Errorf("%w: %s", ErrNotFound, r.obj)
		}
		if err != nil {
			return 0, fmt.Errorf("storage: s3 get %s: %w", r.obj, err)
		}
		r.body = body
	}
	n, err := r.body.Read(p)
	r.off += int64(n)
	if errors.Is(err, io.EOF) && r.off < r.size {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (r *s3Reader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = r.off + offset
	case io.SeekEnd:
		abs = r.size + offset
	default:
		return 0, errors.New("storage: bad whence")
	}
	if abs < 0 {
		return 0, errors.New("storage: negative position")
	}
	if abs != r.off {
		r.drop()
		r.off = abs
	}
	return abs, nil
}

func (r *s3Reader) drop() {
	if r.body != nil {
		r.body.Close()
		r.body = nil
	}
}

func (r *s3Reader) Close() error {
	r.drop()
	return nil
}
