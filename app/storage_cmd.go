package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"openholm.com/core/config"
	"openholm.com/core/media/storage"
)

const (
	storageTestTimeout = time.Minute // the whole test; the S3 client retries on its own
	probeDeleteTimeout = 30 * time.Second
	probeMIME          = "text/plain"
)

// storageTest puts a probe object into the bucket of the S3 settings, reads it back, asks for a missing object, lists
// the prefix when one is set, fetches the probe at the public URL when one is set, and deletes it whatever happened. It works with storage local too, so the settings can be tried
// before the switch. It prints the endpoint host, the bucket and the prefix, never the keys.
func (a *App) storageTest(ctx context.Context, args []string) (err error) {
	if len(args) > 0 {
		return fmt.Errorf("storage test: unexpected arguments %q", args)
	}
	c := a.cfg.S3
	drv, err := a.s3Driver("storage test")
	if err != nil {
		return err
	}
	key, err := probeKey()
	if err != nil {
		return fmt.Errorf("storage test: %w", err)
	}
	body := []byte("openholm storage test " + key + "\n")

	fmt.Fprintln(a.stdout, s3Place(c))

	// Ctrl-C ends the test, not the process, so the probe is deleted then too.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	tctx, cancel := context.WithTimeout(ctx, storageTestTimeout)
	defer cancel()

	// Also after a failed Put: it may have reported an error for an object that was stored.
	defer func() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeDeleteTimeout)
		defer cancel()
		if derr := drv.Delete(dctx, key); derr != nil {
			err = errors.Join(err, fmt.Errorf("storage test: the probe %s may still be in the bucket: %w", key, derr))
			return
		}
		fmt.Fprintln(a.stdout, "delete: ok")
	}()

	if err := drv.Put(tctx, key, bytes.NewReader(body), int64(len(body)), storage.PutOptions{MIME: probeMIME, CacheControl: storage.CacheNone}); err != nil {
		return fmt.Errorf("storage test: put: %w", err)
	}
	fmt.Fprintf(a.stdout, "put %s: ok\n", key)

	rc, err := drv.Open(tctx, key)
	if err != nil {
		return fmt.Errorf("storage test: read back: %w", err)
	}
	defer rc.Close()
	if err := sameBytes(rc, body); err != nil {
		return fmt.Errorf("storage test: read back: %w", err)
	}
	fmt.Fprintln(a.stdout, "read back: ok")

	if err := a.tryAccess(tctx, drv, c); err != nil {
		return fmt.Errorf("storage test: %w", err)
	}

	base := publicURL(c)
	if base == "" {
		fmt.Fprintln(a.stdout, "public URL: not set")
		return nil
	}
	if err := a.fetchProbe(tctx, base+"/"+key, body); err != nil {
		return fmt.Errorf("storage test: public URL: %w", err)
	}
	return nil
}

// probeKey is a random key of a probe.
func probeKey() (string, error) {
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return ".probe/" + hex.EncodeToString(id[:]), nil
}

// errListed stops a listing at its first object.
var errListed = errors.New("listed")

// tryAccess checks that the bucket tells a missing object from a refusal, which every check for an object relies on, and
// that the prefix can be listed, as media sweep does.
func (a *App) tryAccess(ctx context.Context, drv storage.Driver, c config.S3Config) error {
	key, err := probeKey()
	if err != nil {
		return err
	}
	switch _, err := drv.Stat(ctx, key); {
	case err == nil:
		return fmt.Errorf("missing key: the bucket says it holds %s, which was never stored", key)
	case !errors.Is(err, storage.ErrNotFound):
		return fmt.Errorf("missing key: the answer is not \"not found\"; a 403 (access denied) means the token cannot list or read the bucket: %w", err)
	}
	fmt.Fprintln(a.stdout, "missing key: ok")

	if strings.Trim(c.Prefix, "/") == "" {
		fmt.Fprintln(a.stdout, "list: not tried, no prefix")
		return nil
	}
	l, ok := drv.(storage.Lister)
	if !ok {
		return errors.New("list: the storage cannot list")
	}
	if err := l.List(ctx, func(storage.Object) error { return errListed }); err != nil && !errors.Is(err, errListed) {
		return fmt.Errorf("list: the token must be able to list the bucket: %w", err)
	}
	fmt.Fprintln(a.stdout, "list: ok")
	return nil
}

// s3Driver is the driver of the S3 settings, whatever the storage is, for the command cmd; a missing setting is named.
func (a *App) s3Driver(cmd string) (storage.Driver, error) {
	c := a.cfg.S3
	for _, s := range []struct{ name, value string }{{"s3.endpoint", c.Endpoint}, {"s3.bucket", c.Bucket}, {"s3.access_key", c.AccessKey}, {"s3.secret_key", c.SecretKey}} {
		if s.value == "" {
			return nil, fmt.Errorf("%s: set %s first", cmd, s.name)
		}
	}
	return a.newS3(c)
}

// s3Place says which bucket the settings name, without the keys.
func s3Place(c config.S3Config) string {
	prefix := strings.Trim(c.Prefix, "/") + "/"
	if prefix == "/" {
		prefix = "(none)"
	}
	return fmt.Sprintf("endpoint %s, bucket %s, prefix %s", endpointHost(c.Endpoint), c.Bucket, prefix)
}

// fetchProbe gets the probe at its public address and prints the status, the Content-Type and the Cache-Control.
// A redirect is a failure: pages would link to an address that is not the file's.
func (a *App) fetchProbe(ctx context.Context, addr string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	fmt.Fprintf(a.stdout, "public %s: %s, Content-Type %q, Cache-Control %q\n", addr, resp.Status, resp.Header.Get("Content-Type"), resp.Header.Get("Cache-Control"))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", addr, resp.Status)
	}
	if err := sameBytes(resp.Body, body); err != nil {
		return fmt.Errorf("%s: %w", addr, err)
	}
	return nil
}

// sameBytes fails unless r holds exactly want.
func sameBytes(r io.Reader, want []byte) error {
	got, err := io.ReadAll(io.LimitReader(r, int64(len(want))+1))
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return errors.New("the bytes are not the probe's")
	}
	return nil
}

// endpointHost is the host[:port] of an S3 endpoint, with or without a scheme.
func endpointHost(endpoint string) string {
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "(unreadable)"
	}
	return u.Host
}
