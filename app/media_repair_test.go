package app

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openholm.com/core/config"
	"openholm.com/core/media"
	"openholm.com/core/media/storage"
)

// remoteApp is storageApp running with storage s3: its media store is on m.
func remoteApp(t *testing.T, m *storage.Memory) (*App, *bytes.Buffer) {
	t.Helper()
	a, out := storageApp(t, m)
	a.cfg.Storage = "s3"
	a.media = media.NewStore(a.db, m, a.now)
	a.media.SetRemote("")
	return a, out
}

func mediaPath(a *App, key string) string {
	return filepath.Join(a.cfg.DataDir, "media", filepath.FromSlash(key))
}

func TestMediaTarCommandSkips(t *testing.T) {
	a, out, errOut := newApp(t)
	createSite(t, a, "site.test", "t")
	pid, key, _ := importPNG(t, a, out, "site.test", 3)
	_, key2, body2 := importPNG(t, a, out, "site.test", 4)
	if err := os.Remove(mediaPath(a, key)); err != nil {
		t.Fatal(err)
	}
	err := runCmd(a, "", "media", "tar")
	if err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(errOut.String(), pid+"  "+key+": ") || strings.Contains(errOut.String(), key2) {
		t.Errorf("stderr %q", errOut.String())
	}
	tr := tar.NewReader(out)
	h, err := tr.Next()
	if err != nil || h.Name != key2 {
		t.Fatalf("entry %+v %v", h, err)
	}
	if got, err := io.ReadAll(tr); err != nil || !bytes.Equal(got, body2) {
		t.Errorf("%d bytes, %v", len(got), err)
	}
	if h, err := tr.Next(); err != io.EOF {
		t.Errorf("after it %+v %v, want the end without a marker", h, err)
	}
}

func TestMediaRestoreCommand(t *testing.T) {
	a, out, _ := newApp(t)
	createSite(t, a, "site.test", "t")
	_, key, body := importPNG(t, a, out, "site.test", 3)
	pid2, key2, body2 := importPNG(t, a, out, "site.test", 4)
	if err := runCmd(a, "", "media", "tar"); err != nil {
		t.Fatal(err)
	}
	whole := out.String()
	out.Reset()
	for _, k := range []string{key, key2} {
		if err := os.Remove(mediaPath(a, k)); err != nil {
			t.Fatal(err)
		}
	}
	// Beside a running server.
	server, err := a.lockData(false)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	// Only the first entry of the tar: the other file is listed and the exit is non-zero.
	err = runCmd(a, whole[:512+(len(body)+511)/512*512]+strings.Repeat("\x00", 1024), "media", "restore", "--from", "-")
	want := pid2 + "  " + key2 + ": missing\nmedia restore: 1 files put back, 1 still missing or wrong\n"
	if err == nil || !strings.Contains(err.Error(), "1 files") || out.String() != want {
		t.Errorf("%v, output %q, want %q", err, out.String(), want)
	}
	if got, err := os.ReadFile(mediaPath(a, key)); err != nil || !bytes.Equal(got, body) {
		t.Errorf("%d bytes, %v", len(got), err)
	}
	// From a file, cut off in the second entry, then whole.
	file := filepath.Join(t.TempDir(), "media.tar")
	write := func(s string) {
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(whole[:512+(len(body)+511)/512*512+520])
	if err := runCmd(a, "", "media", "restore", "--from", file); err == nil {
		t.Error("a cut-off tar passed")
	}
	write(whole)
	out.Reset()
	if err := runCmd(a, "", "media", "restore", "--from", file); err != nil || out.String() != "media restore: 1 files put back, 0 still missing or wrong\n" {
		t.Errorf("%v, output %q", err, out.String())
	}
	if got, err := os.ReadFile(mediaPath(a, key2)); err != nil || !bytes.Equal(got, body2) {
		t.Errorf("%d bytes, %v", len(got), err)
	}
	if err := runCmd(a, "", "media", "verify"); err != nil {
		t.Error(err)
	}
	for _, args := range [][]string{{}, {"--from", ""}, {"--from", "-", "extra"}, {"--from", filepath.Join(t.TempDir(), "none")}} {
		if err := runCmd(a, "", append([]string{"media", "restore"}, args...)...); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.stdin = strings.NewReader(whole)
	if err := a.mediaRestore(ctx, []string{"--from", "-"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestMediaDropLocalCommand(t *testing.T) {
	m := storage.NewMemory()
	a, out := storageApp(t, m)
	createSite(t, a, "site.test", "t")
	_, key, _ := importPNG(t, a, out, "site.test", 3)
	if err := runCmd(a, "", "media", "migrate", "--to", "s3"); err != nil {
		t.Fatal(err)
	}
	// Storage local serves these files.
	if err := runCmd(a, "", "media", "drop-local", "--yes"); err == nil || !strings.Contains(err.Error(), "storage is local") {
		t.Errorf("storage local: %v", err)
	}
	if _, err := os.Stat(mediaPath(a, key)); err != nil {
		t.Fatal(err)
	}

	a.cfg.Storage = "s3"
	a.media = media.NewStore(a.db, m, a.now)
	a.media.SetRemote("")
	if err := runCmd(a, "", "media", "drop-local", "extra"); err == nil {
		t.Error("an argument accepted")
	}
	server, err := a.lockData(false)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	out.Reset()
	if err := runCmd(a, "", "media", "drop-local"); err != nil || !strings.Contains(out.String(), "would delete  "+key+"\n") || !strings.Contains(out.String(), "--yes") {
		t.Errorf("%v, output %q", err, out.String())
	}
	if _, err := os.Stat(mediaPath(a, key)); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runCmd(a, "", "media", "drop-local", "--yes"); err != nil || !strings.Contains(out.String(), "deleted  "+key+"\n") {
		t.Errorf("%v, output %q", err, out.String())
	}
	if _, err := os.Stat(mediaPath(a, key)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("still there: %v", err)
	}
	noKeys(t, out.String())
	if err := runCmd(a, "", "media", "verify"); err != nil {
		t.Error(err)
	}
}

func TestMediaSweepCommand(t *testing.T) {
	m := storage.NewMemory()
	a, out := remoteApp(t, m)
	live := addMedia(t, a, createSite(t, a, "site.test", "t").ID, "a.png", media.KindImage, "image/png", []byte("live"))
	if err := m.Put(context.Background(), "1/orphan", strings.NewReader("x"), 1, storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	server, err := a.lockData(false)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	// Young by the clock of the app, then not.
	a.now = func() time.Time { return time.Now().Add(23 * time.Hour) }
	if err := runCmd(a, "", "media", "sweep", "--yes"); err != nil || !strings.Contains(out.String(), "0 objects") {
		t.Errorf("%v, output %q", err, out.String())
	}
	a.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	out.Reset()
	if err := runCmd(a, "", "media", "sweep"); err != nil || !strings.Contains(out.String(), "endpoint acc.r2.example.com, bucket files, prefix openholm/\n") ||
		!strings.Contains(out.String(), "\n  1/orphan\n") {
		t.Errorf("%v, output %q", err, out.String())
	}
	if _, err := m.Stat(context.Background(), "1/orphan"); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "media", "sweep", "--yes"); err != nil {
		t.Error(err)
	}
	noKeys(t, out.String())
	for key, want := range map[string]bool{"1/orphan": false, live.StorageKey: true} {
		if _, err := m.Stat(context.Background(), key); (err == nil) != want {
			t.Errorf("%s: %v", key, err)
		}
	}
	if err := runCmd(a, "", "media", "sweep", "extra"); err == nil {
		t.Error("an argument accepted")
	}
}

// With storage local it needs the settings too, and the local originals.
func TestMediaSweepCommandLocal(t *testing.T) {
	m := storage.NewMemory()
	a, out := storageApp(t, m)
	createSite(t, a, "site.test", "t")
	_, key, body := importPNG(t, a, out, "site.test", 3)
	if err := m.Put(context.Background(), key, bytes.NewReader(body), int64(len(body)), storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if err := os.Remove(mediaPath(a, key)); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "media", "sweep", "--yes"); err == nil || !strings.Contains(err.Error(), "local disk") {
		t.Errorf("err = %v", err)
	}
	if _, err := m.Stat(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mediaPath(a, key), body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "media", "sweep", "--yes"); err != nil {
		t.Error(err)
	}
	noObjects(t, m)
}

func TestMediaSweepSettings(t *testing.T) {
	m := storage.NewMemory()
	for name, drop := range map[string]func(*config.S3Config){
		"endpoint":   func(c *config.S3Config) { c.Endpoint = "" },
		"bucket":     func(c *config.S3Config) { c.Bucket = "" },
		"access_key": func(c *config.S3Config) { c.AccessKey = "" },
		"secret_key": func(c *config.S3Config) { c.SecretKey = "" },
		"prefix":     func(c *config.S3Config) { c.Prefix = "/" },
	} {
		a, _ := remoteApp(t, m)
		drop(&a.cfg.S3)
		m.Fail = func(op, key string) error { t.Errorf("%s %s without s3.%s", op, key, name); return nil }
		err := runCmd(a, "", "media", "sweep", "--yes")
		if err == nil || !strings.Contains(err.Error(), "s3."+name) {
			t.Errorf("without s3.%s: %v", name, err)
		}
		if name == "prefix" && !errors.Is(err, storage.ErrNoPrefix) {
			t.Errorf("without a prefix: %v", err)
		}
		if name != "prefix" {
			if err := runCmd(a, "", "media", "drop-local"); err == nil || !strings.Contains(err.Error(), "s3."+name) {
				t.Errorf("drop-local without s3.%s: %v", name, err)
			}
		}
		m.Fail = nil
	}
}

// The commands that only read the database and delete bytes nobody uses leave the caches of a running server alone.
func TestMediaCleanupCommandsTouchNoCaches(t *testing.T) {
	a, _ := remoteApp(t, storage.NewMemory())
	addMedia(t, a, createSite(t, a, "site.test", "t").ID, "a.png", media.KindImage, "image/png", []byte("live"))
	before := flushRows(t, a)
	for _, cmd := range []string{"sweep", "drop-local"} {
		if err := runCmd(a, "", "media", cmd, "--yes"); err != nil {
			t.Errorf("%s: %v", cmd, err)
		}
	}
	if after := flushRows(t, a); after != before {
		t.Error("a flush row was appended")
	}
	if err := runCmd(a, "", "media", "restore", "--from", "-"); err == nil {
		t.Error("an empty tar passed")
	}
	if after := flushRows(t, a); after == before {
		t.Error("media restore appended no flush row")
	}
}

// The daily purge hides what stayed public of a trashed file; the old object goes with the next drain.
func TestPurgeHidesTrashed(t *testing.T) {
	ctx := context.Background()
	a, bucket := s3AppCfg(t, "s3", "")
	s, err := a.sites.ByHost(ctx, "one.localhost")
	if err != nil {
		t.Fatal(err)
	}
	it := addMedia(t, a, s.ID, "a.png", media.KindImage, "image/png", []byte("secret"))
	if _, err := a.db.Exec(`UPDATE core_media SET trashed_at = ? WHERE id = ?`, a.now().UTC().Format(timeLayout), it.ID); err != nil {
		t.Fatal(err)
	}
	has := func(key string) bool {
		bucket.mu.Lock()
		defer bucket.mu.Unlock()
		for path := range bucket.objects {
			if strings.HasSuffix(path, "/openholm/"+key) {
				return true
			}
		}
		return false
	}
	// A bucket that refuses fails no purge; the next day's tries again.
	bucket.refuse = func(method, _ string) bool { return method == http.MethodPut }
	if err := a.purgeMedia(ctx); err != nil {
		t.Errorf("refused: %v", err)
	}
	bucket.refuse = nil
	if err := a.purgeMedia(ctx); err != nil {
		t.Fatal(err)
	}
	now, err := a.media.Get(ctx, s.ID, it.PID)
	if err != nil || !strings.HasPrefix(now.StorageKey, "trash/") || !has(now.StorageKey) {
		t.Fatalf("%+v %v", now, err)
	}
	if _, err := a.media.DrainDeletes(ctx); err != nil || has(it.StorageKey) || !has(now.StorageKey) {
		t.Errorf("after the drain: %v, public object there: %t", err, has(it.StorageKey))
	}
}

// A bucket that hangs while a trashed file is hidden does not keep the purge from the rest of its work.
func TestPurgeHideHangs(t *testing.T) {
	ctx := context.Background()
	a, bucket := s3AppCfg(t, "s3", "")
	s, err := a.sites.ByHost(ctx, "one.localhost")
	if err != nil {
		t.Fatal(err)
	}
	it := addMedia(t, a, s.ID, "a.png", media.KindImage, "image/png", []byte("secret"))
	if _, err := a.db.Exec(`UPDATE core_media SET trashed_at = ? WHERE id = ?`, a.now().UTC().Format(timeLayout), it.ID); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(a.cfg.DataDir, "cache", "media", "000000000000")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	defer close(done)
	bucket.refuse = func(method, _ string) bool {
		if method == http.MethodPut {
			<-done
		}
		return false
	}
	a.hideTimeout = 100 * time.Millisecond
	start := time.Now()
	if err := a.purgeMedia(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %s", d)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the cache was not purged: %v", err)
	}
}
