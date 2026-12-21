package storage

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"openholm.com/core/config"
)

// s3Config is the test S3 server from OPENHOLM_TEST_S3_ENDPOINT (make test-s3 starts SeaweedFS), with the test bucket made.
func s3Config(t *testing.T) config.S3Config {
	t.Helper()
	endpoint := os.Getenv("OPENHOLM_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("OPENHOLM_TEST_S3_ENDPOINT not set (make test-s3)")
	}
	cfg := config.S3Config{
		Endpoint: endpoint, Bucket: "openholm-test", Region: "us-east-1",
		AccessKey: envOr("OPENHOLM_TEST_S3_ACCESS_KEY", "openholmtest"), SecretKey: envOr("OPENHOLM_TEST_S3_SECRET_KEY", "openholmtest-secret"),
		Prefix: "media/", PathStyle: true,
	}
	c := rawClient(t, cfg)
	ctx := context.Background()
	if ok, err := c.BucketExists(ctx, cfg.Bucket); err != nil {
		t.Fatal(err)
	} else if !ok {
		if err := c.MakeBucket(ctx, cfg.Bucket, minio.MakeBucketOptions{Region: cfg.Region}); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

// rawClient reaches the bucket without the driver, so without its prefix.
func rawClient(t *testing.T, cfg config.S3Config) *minio.Client {
	t.Helper()
	host, secure, err := splitEndpoint(cfg.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	c, err := minio.New(host, &minio.Options{Creds: credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""), Secure: secure, Region: cfg.Region})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func TestS3RoundTrip(t *testing.T) {
	cfg := s3Config(t)
	ctx := context.Background()
	d, err := NewS3(cfg)
	if err != nil {
		t.Fatal(err)
	}
	const key = "1/2026/11/abcdef012345-a.png"
	body := make([]byte, 100)
	for i := range body {
		body[i] = byte(i)
	}
	if err := d.Put(ctx, key, bytes.NewReader(body), int64(len(body)), PutOptions{MIME: "image/png", CacheControl: CachePublic}); err != nil {
		t.Fatal(err)
	}
	if n, err := d.Stat(ctx, key); err != nil || n != 100 {
		t.Fatalf("Stat = %d, %v", n, err)
	}

	rc, err := d.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if end, err := rc.Seek(0, io.SeekEnd); err != nil || end != 100 {
		t.Fatalf("Seek(0, End) = %d, %v", end, err)
	}
	if _, err := rc.Seek(50, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	part := make([]byte, 10)
	if _, err := io.ReadFull(rc, part); err != nil || !bytes.Equal(part, body[50:60]) {
		t.Fatalf("read at 50 = %v, %v", part, err)
	}
	// Reading on continues where it stopped.
	if _, err := io.ReadFull(rc, part); err != nil || !bytes.Equal(part, body[60:70]) {
		t.Fatalf("read at 60 = %v, %v", part, err)
	}
	if _, err := rc.Seek(-5, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	tail, err := io.ReadAll(rc)
	if err != nil || !bytes.Equal(tail, body[95:]) {
		t.Fatalf("tail = %v, %v", tail, err)
	}
	if _, err := rc.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	all, err := io.ReadAll(rc)
	if err != nil || !bytes.Equal(all, body) {
		t.Fatalf("whole = %d bytes, %v", len(all), err)
	}
	if err := rc.Close(); err != nil {
		t.Fatal(err)
	}

	// A Put whose reader fails stores nothing.
	const bad = "1/2026/11/bad000000000-b.png"
	if err := d.Put(ctx, bad, &failingReader{n: 10}, 1000, PutOptions{MIME: "image/png", CacheControl: CachePublic}); err == nil {
		t.Error("Put with a failing reader succeeded")
	}
	if _, err := d.Stat(ctx, bad); !errors.Is(err, ErrNotFound) {
		t.Errorf("Stat after a failed Put = %v, want ErrNotFound", err)
	}

	if err := d.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Stat(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Errorf("Stat after Delete = %v, want ErrNotFound", err)
	}
	if _, err := d.Open(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Errorf("Open after Delete = %v, want ErrNotFound", err)
	}
	if err := d.Delete(ctx, key); err != nil {
		t.Errorf("Delete of a missing key = %v, want nil", err)
	}
	if err := d.Put(ctx, "../x", bytes.NewReader(body), 100, PutOptions{MIME: "image/png", CacheControl: CachePublic}); !errors.Is(err, ErrBadKey) {
		t.Errorf("Put(../x) = %v, want ErrBadKey", err)
	}
}

func TestS3PutCacheControl(t *testing.T) {
	cfg := s3Config(t)
	ctx := context.Background()
	d, err := NewS3(cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw := rawClient(t, cfg)
	// One request, then a multipart upload (more than one 16 MiB part).
	big := bytes.Repeat([]byte("0123456789abcdef"), (20<<20)/16)
	for name, body := range map[string][]byte{"cc/small.webp": []byte("small"), "cc/big.webp": big} {
		for _, o := range []PutOptions{{MIME: "image/webp", CacheControl: CachePublic}, {MIME: "text/plain", CacheControl: CacheNone}} {
			if err := d.Put(ctx, name, bytes.NewReader(body), int64(len(body)), o); err != nil {
				t.Fatal(err)
			}
			info, err := raw.StatObject(ctx, cfg.Bucket, "media/"+name, minio.StatObjectOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Metadata.Get("Cache-Control"); got != o.CacheControl || info.ContentType != o.MIME {
				t.Errorf("%s: Cache-Control %q, Content-Type %q, want %+v", name, got, info.ContentType, o)
			}
			rc, err := d.Open(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(rc)
			rc.Close()
			if err != nil || !bytes.Equal(got, body) {
				t.Errorf("%s: read %d of %d bytes, %v", name, len(got), len(body), err)
			}
		}
		if err := d.Delete(ctx, name); err != nil {
			t.Error(err)
		}
	}
}

func TestS3ListPrefixOnly(t *testing.T) {
	cfg := s3Config(t)
	cfg.Prefix = "list-test/openholm/"
	ctx := context.Background()
	d, err := NewS3(cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw := rawClient(t, cfg)
	for _, key := range []string{"beside.txt", "list-test/beside.txt", "list-test/openholm2/beside.txt", "openholm/beside.txt"} {
		if _, err := raw.PutObject(ctx, cfg.Bucket, key, strings.NewReader("x"), 1, minio.PutObjectOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// More than one page of 1000, and a name that is escaped in the listing.
	want := map[string]int64{"1/2026/11/фото & a+b.png": 3}
	for i := range 1005 {
		want[fmt.Sprintf("1/v/%04d.webp", i)] = 3
	}
	start := time.Now().Add(-time.Hour)
	for key := range want {
		if err := d.Put(ctx, key, strings.NewReader("abc"), 3, PutOptions{MIME: "image/webp", CacheControl: CachePublic}); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]int64{}
	if err := d.List(ctx, func(o Object) error {
		got[o.Key] = o.Size
		if o.Modified.Before(start) {
			t.Errorf("%s: modified %s", o.Key, o.Modified)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, want) {
		t.Errorf("listed %d objects, want %d", len(got), len(want))
		for k := range got {
			if _, ok := want[k]; !ok {
				t.Errorf("listed %q", k)
			}
		}
	}

	// An error of fn stops the listing and is returned; so does a cancelled context, which the client ends silently.
	stop, n := errors.New("stop"), 0
	if err := d.List(ctx, func(Object) error { n++; return stop }); !errors.Is(err, stop) || n != 1 {
		t.Errorf("List with a failing fn = %v after %d calls", err, n)
	}
	cctx, cancel := context.WithCancel(ctx)
	if err := d.List(cctx, func(Object) error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("List with a cancelled context = %v", err)
	}

	for _, p := range []string{"", "/"} {
		c := cfg
		c.Prefix = p
		bare, err := NewS3(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := bare.List(ctx, func(Object) error { t.Error("listed without a prefix"); return nil }); !errors.Is(err, ErrNoPrefix) {
			t.Errorf("List with prefix %q = %v, want ErrNoPrefix", p, err)
		}
	}
}

// TestS3PutPlainRequest: R2 does not list x-amz-checksum headers for PutObject, so an upload carries none.
func TestS3PutPlainRequest(t *testing.T) {
	var head http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		head = r.Header.Clone()
		for k, v := range r.Trailer {
			head[k] = v
		}
		w.Header().Set("ETag", `"x"`)
	}))
	defer srv.Close()
	d, err := NewS3(config.S3Config{Endpoint: srv.URL, Bucket: "openholm-test", Region: "auto", AccessKey: "a", SecretKey: "s", Prefix: "media/", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Put(context.Background(), "a.png", strings.NewReader("abc"), 3, PutOptions{MIME: "image/png", CacheControl: CachePublic}); err != nil {
		t.Fatal(err)
	}
	if head.Get("Cache-Control") != CachePublic || head.Get("Content-Type") != "image/png" {
		t.Errorf("headers: %v", head)
	}
	for k := range head {
		if k := strings.ToLower(k); strings.HasPrefix(k, "x-amz-checksum") || strings.HasPrefix(k, "x-amz-sdk-checksum") || k == "x-amz-trailer" {
			t.Errorf("upload sends %s", k)
		}
	}
}

// TestS3Unresponsive: a server that takes connections and never answers, or cannot be dialled, fails a call after a few
// short tries instead of minio's minutes.
func TestS3Unresponsive(t *testing.T) {
	var reqs atomic.Int32
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reqs.Add(1)
		<-stop
	}))
	defer srv.Close()
	defer close(stop)
	cfg := config.S3Config{Endpoint: srv.URL, Bucket: "openholm-test", Region: "auto", AccessKey: "a", SecretKey: "s", Prefix: "media/", PathStyle: true}
	for _, c := range []struct {
		name     string
		timeouts s3Timeouts
		want     string
		reqs     int32
	}{
		{"no answer", s3Timeouts{dial: 5 * time.Second, header: 50 * time.Millisecond}, "timeout awaiting response headers", s3Tries},
		{"no connection", s3Timeouts{dial: 1, header: 5 * time.Second}, "i/o timeout", 0}, // a dial deadline already passed
	} {
		reqs.Store(0)
		d, err := newS3(cfg, c.timeouts)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		err = d.Delete(context.Background(), "a.png")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Delete = %v, want %q", c.name, err, c.want)
		}
		if n, took := reqs.Load(), time.Since(start); n != c.reqs || took > 5*time.Second {
			t.Errorf("%s: %d requests in %s, want %d within 5s", c.name, n, took, c.reqs)
		}
	}
}

// TestS3Transport: what production uses, and minio's defaults otherwise.
func TestS3Transport(t *testing.T) {
	if want := (s3Timeouts{dial: 5 * time.Second, header: 30 * time.Second}); s3Defaults != want || s3Tries != 3 {
		t.Errorf("timeouts %+v, %d tries, want %+v, 3", s3Defaults, s3Tries, want)
	}
	tr, err := s3Transport(true, s3Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if tr.ResponseHeaderTimeout != 30*time.Second || tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion != tls.VersionTLS12 ||
		tr.TLSHandshakeTimeout != 10*time.Second || tr.Proxy == nil || !tr.DisableCompression {
		t.Errorf("transport: %+v", tr)
	}
}

func TestS3SplitEndpoint(t *testing.T) {
	for in, want := range map[string]struct {
		host   string
		secure bool
	}{
		"https://s3.eu-central-1.amazonaws.com": {"s3.eu-central-1.amazonaws.com", true},
		"http://minio:9000":                     {"minio:9000", false},
		"minio:9000":                            {"minio:9000", true},
	} {
		host, secure, err := splitEndpoint(in)
		if err != nil || host != want.host || secure != want.secure {
			t.Errorf("splitEndpoint(%q) = %q %v %v", in, host, secure, err)
		}
	}
	if _, _, err := splitEndpoint("ftp://x"); err == nil {
		t.Error("ftp endpoint accepted")
	}
}
