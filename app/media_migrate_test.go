package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"openholm.com/core/config"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/media/storage"
)

// importPNG adds a file to the site of host with media import and returns its pid, its storage key and its bytes.
func importPNG(t *testing.T, a *App, out *bytes.Buffer, host string, width int) (pid, key string, body []byte) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, b.String(), "media", "import", "--host", host, "--file", "-", "--name", "a.png"); err != nil {
		t.Fatal(err)
	}
	pid = strings.TrimSpace(out.String())
	out.Reset()
	if err := a.db.QueryRow(`SELECT storage_key FROM core_media WHERE pid = ?`, pid).Scan(&key); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(a.cfg.DataDir, "media", filepath.FromSlash(key)))
	if err != nil {
		t.Fatal(err)
	}
	return pid, key, body
}

func TestMediaMigrateCommand(t *testing.T) {
	m := storage.NewMemory()
	a, out := storageApp(t, m)
	createSite(t, a, "site.test", "t")
	_, key, body := importPNG(t, a, out, "site.test", 3)
	local := filepath.Join(a.cfg.DataDir, "media", filepath.FromSlash(key))

	if err := runCmd(a, "", "media", "migrate", "--to", "s3", "--dry-run"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out.String(), "nothing was written") {
		t.Errorf("output %q", out.String())
	}
	noObjects(t, m)
	out.Reset()
	if err := runCmd(a, "", "media", "migrate", "--to", "s3"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"s3: endpoint acc.r2.example.com, bucket files, prefix openholm/\n", "media migrate --to s3: 1 files, "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q, want %q", out.String(), want)
		}
	}
	noKeys(t, out.String())
	if o := m.Options(key); o.MIME != "image/png" || o.CacheControl != storage.CachePublic {
		t.Errorf("stored with %+v", o)
	}

	// And back, onto a disk that lost it.
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "media", "verify"); err == nil {
		t.Error("media verify passed with the file gone")
	}
	if err := runCmd(a, "", "media", "migrate", "--to", "local"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, err := os.ReadFile(local); err != nil || !bytes.Equal(got, body) {
		t.Errorf("%d bytes back, %v", len(got), err)
	}
	if err := runCmd(a, "", "media", "verify"); err != nil {
		t.Error(err)
	}
}

func TestMediaMigrateArguments(t *testing.T) {
	m := storage.NewMemory()
	a, _ := storageApp(t, m)
	for _, args := range [][]string{{}, {"--to", "r2"}, {"--to", "s3", "extra"}} {
		if err := runCmd(a, "", append([]string{"media", "migrate"}, args...)...); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
	// Without all of them the bucket is not reached: a bucket may hold more than the core's prefix.
	for _, to := range []string{"s3", "local"} {
		for name, drop := range map[string]func(*config.S3Config){
			"endpoint":   func(c *config.S3Config) { c.Endpoint = "" },
			"bucket":     func(c *config.S3Config) { c.Bucket = "" },
			"access_key": func(c *config.S3Config) { c.AccessKey = "" },
			"secret_key": func(c *config.S3Config) { c.SecretKey = "" },
			"prefix":     func(c *config.S3Config) { c.Prefix = "/" },
		} {
			a, out := storageApp(t, m)
			createSite(t, a, "site.test", "t")
			importPNG(t, a, out, "site.test", 3)
			drop(&a.cfg.S3)
			m.Fail = func(op, key string) error { t.Errorf("%s %s without s3.%s", op, key, name); return nil }
			err := runCmd(a, "", "media", "migrate", "--to", to)
			if err == nil || !strings.Contains(err.Error(), "s3."+name) || out.String() != "" {
				t.Errorf("--to %s without s3.%s: %v, output %q", to, name, err, out.String())
			}
			m.Fail = nil
		}
	}
}

// The server keeps a shared lock: migrate refuses beside it, verify runs.
func TestMediaCommandLocks(t *testing.T) {
	dbtest.SQLiteOnly(t) // the data dir lock; on Postgres live copies refuse instead (TestExclusiveCommandRefusesWithLiveCopy)
	m := storage.NewMemory()
	a, out := storageApp(t, m)
	server, err := a.lockData(false)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := runCmd(a, "", "media", "migrate", "--to", "s3"); !errors.Is(err, errLocked) {
		t.Errorf("migrate beside a server: %v", err)
	}
	if err := runCmd(a, "", "media", "verify"); err != nil || out.String() != "media verify: 0 files checked, 0 problems\n" {
		t.Errorf("verify beside a server: %v, output %q", err, out.String())
	}
}

func TestMediaVerifyCommand(t *testing.T) {
	a, out, _ := newApp(t)
	createSite(t, a, "site.test", "t")
	pid, key, body := importPNG(t, a, out, "site.test", 3)
	importPNG(t, a, out, "site.test", 4)
	// The command writes no data, so it does not flush the caches of a running server.
	before := flushRows(t, a)

	bad := slices.Clone(body)
	bad[len(bad)-1] ^= 1
	if err := os.WriteFile(filepath.Join(a.cfg.DataDir, "media", filepath.FromSlash(key)), bad, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "media", "verify", "--quick"); err != nil || out.String() != "media verify: 2 files checked, 0 problems\n" {
		t.Errorf("quick: %v, output %q", err, out.String())
	}
	out.Reset()
	err := runCmd(a, "", "media", "verify")
	want := pid + "  " + key + ": stored file has another SHA-256 than the row\nmedia verify: 2 files checked, 1 problems\n"
	if err == nil || !strings.Contains(err.Error(), "1 of 2 files") || out.String() != want {
		t.Errorf("%v, output %q, want %q", err, out.String(), want)
	}
	if after := flushRows(t, a); after != before {
		t.Error("verify appended a flush row")
	}
	if err := runCmd(a, "", "media", "verify", "extra"); err == nil {
		t.Error("an argument accepted")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.mediaVerify(ctx, nil); !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "media verify") {
		t.Errorf("cancelled: %v", err)
	}
}
