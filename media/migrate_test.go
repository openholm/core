package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/uptrace/bun"

	"openholm.com/core/config"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/media/storage"
)

// tap is a driver that notes every Put and Delete and can fail a call or return other bytes.
type tap struct {
	storage.Driver
	puts    []string // keys
	deletes []string
	opts    map[string]storage.PutOptions
	fail    func(op, key string) error
	corrupt func(key string) bool     // Open gives other bytes of the same length
	stall   func(op, key string) bool // the call, or for "read" the opened body, waits for its context
	cut     func(key string) bool     // the opened body fails after its first byte
}

func newTap(d storage.Driver) *tap { return &tap{Driver: d, opts: map[string]storage.PutOptions{}} }

func (d *tap) stalls(op, key string) bool { return d.stall != nil && d.stall(op, key) }

func (d *tap) failed(ctx context.Context, op, key string) error {
	if d.stalls(op, key) {
		<-ctx.Done()
		return ctx.Err()
	}
	if d.fail == nil {
		return nil
	}
	return d.fail(op, key)
}

func (d *tap) Put(ctx context.Context, key string, r io.Reader, size int64, o storage.PutOptions) error {
	if err := d.failed(ctx, "put", key); err != nil {
		return err
	}
	d.puts, d.opts[key] = append(d.puts, key), o
	return d.Driver.Put(ctx, key, r, size, o)
}

func (d *tap) Delete(ctx context.Context, key string) error {
	d.deletes = append(d.deletes, key)
	return d.Driver.Delete(ctx, key)
}

func (d *tap) Stat(ctx context.Context, key string) (int64, error) {
	if err := d.failed(ctx, "stat", key); err != nil {
		return 0, err
	}
	return d.Driver.Stat(ctx, key)
}

type bytesReader struct{ *bytes.Reader }

func (bytesReader) Close() error { return nil }

// stalledReader is a body whose bytes do not come.
type stalledReader struct {
	io.ReadSeekCloser
	ctx context.Context
}

func (r stalledReader) Read([]byte) (int, error) {
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

// cutReader is a body that fails after one byte.
type cutReader struct {
	io.ReadSeekCloser
	read bool
}

func (r *cutReader) Read(p []byte) (int, error) {
	if r.read || len(p) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	r.read = true
	return r.ReadSeekCloser.Read(p[:1])
}

func (d *tap) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	if err := d.failed(ctx, "open", key); err != nil {
		return nil, err
	}
	f, err := d.Driver.Open(ctx, key)
	if err == nil && d.stalls("read", key) {
		return stalledReader{f, ctx}, nil
	}
	if err == nil && d.cut != nil && d.cut(key) {
		return &cutReader{ReadSeekCloser: f}, nil
	}
	if err != nil || d.corrupt == nil || !d.corrupt(key) {
		return f, err
	}
	defer f.Close()
	body, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	for i := range body {
		body[i] ^= 1
	}
	return bytesReader{bytes.NewReader(body)}, nil
}

// testBucket is an empty bucket: Memory, or a prefix of its own on the S3 server of make test-s3.
func testBucket(t *testing.T) storage.Driver {
	t.Helper()
	if os.Getenv("OPENHOLM_TEST_S3_ENDPOINT") == "" {
		return storage.NewMemory()
	}
	return s3Bucket(t, randomPrefix(t))
}

func randomPrefix(t *testing.T) string {
	t.Helper()
	var id [6]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(id[:])
}

// s3Bucket is a prefix on the S3 server of make test-s3.
func s3Bucket(t *testing.T, prefix string) *storage.S3 {
	t.Helper()
	endpoint := os.Getenv("OPENHOLM_TEST_S3_ENDPOINT")
	// Not the bucket of the storage tests: the packages run at the same time.
	cfg := config.S3Config{Endpoint: endpoint, Bucket: "openholm-test-migrate", Region: "us-east-1", PathStyle: true,
		AccessKey: os.Getenv("OPENHOLM_TEST_S3_ACCESS_KEY"), SecretKey: os.Getenv("OPENHOLM_TEST_S3_SECRET_KEY"), Prefix: prefix}
	c, err := minio.New(strings.TrimPrefix(endpoint, "http://"), &minio.Options{Creds: credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""), Region: cfg.Region})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if ok, err := c.BucketExists(ctx, cfg.Bucket); err != nil {
		t.Fatal(err)
	} else if !ok {
		if err := c.MakeBucket(ctx, cfg.Bucket, minio.MakeBucketOptions{Region: cfg.Region}); err != nil {
			t.Fatal(err)
		}
	}
	d, err := storage.NewS3(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// migrateStore is a store on a local directory, its driver and an empty bucket.
func migrateStore(t *testing.T) (s *Store, b *bun.DB, local, bucket *tap) {
	t.Helper()
	s, b, _ = newStore(t)
	local, bucket = newTap(s.drv), newTap(testBucket(t))
	s.drv = local
	return s, b, local, bucket
}

// addFile stores a file whose row has the SHA-256 of its bytes.
func addFile(t *testing.T, s *Store, siteID int64, body string) Item {
	t.Helper()
	sum := sha256.Sum256([]byte(body))
	it := Item{SiteID: siteID, Kind: KindImage, MIME: "image/png", Name: "Фото 1.png", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
	if err := s.Create(context.Background(), &it, strings.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	return it
}

// addTrashed is addFile of a file trashed with storage local.
func addTrashed(t *testing.T, s *Store, siteID int64, body string) Item {
	t.Helper()
	it := addFile(t, s, siteID, body)
	it, changed, err := s.Trash(context.Background(), siteID, it.PID)
	if err != nil || !changed {
		t.Fatalf("Trash = %t %v", changed, err)
	}
	return it
}

// overwrite stores body under key, for a file that went bad.
func overwrite(t *testing.T, d *tap, key, body string) {
	t.Helper()
	if err := d.Driver.Put(context.Background(), key, strings.NewReader(body), int64(len(body)), storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
}

func keyOf(t *testing.T, s *Store, it Item) string {
	t.Helper()
	now, err := s.Get(context.Background(), it.SiteID, it.PID)
	if err != nil {
		t.Fatal(err)
	}
	return now.StorageKey
}

func wantBody(t *testing.T, d *tap, key, want string) {
	t.Helper()
	if got := bodyOf(t, d.Driver, key); got != want {
		t.Errorf("object %s = %q, want %q", key, got, want)
	}
}

// runMigrate migrates and returns what was printed.
func runMigrate(b *bun.DB, src, dst storage.Driver, toS3, dry bool) (string, error) {
	var out bytes.Buffer
	err := Migrate(context.Background(), b, src, dst, MigrateOptions{ToS3: toS3, DryRun: dry, Out: &out})
	return out.String(), err
}

func wantOutput(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !regexp.MustCompile(`(?m)` + w).MatchString(out) {
			t.Errorf("output has no %q:\n%s", w, out)
		}
	}
}

// nothingDeleted fails when a driver was asked to delete.
func nothingDeleted(t *testing.T, ds ...*tap) {
	t.Helper()
	for _, d := range ds {
		if len(d.deletes) > 0 {
			t.Errorf("deleted %q", d.deletes)
		}
	}
}

func TestMigrateToS3(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	a, c := addFile(t, s, 1, "one"), addFile(t, s, 1, "second")
	d := addFile(t, s, 2, "site two")
	trashed := addTrashed(t, s, 2, "trashed")
	// Trashed on s3 before a return to local: its trash key stays.
	old := addTrashed(t, s, 2, "old trash")
	overwrite(t, local, "trash/00000000000000000000000000000001", "old trash")
	if _, err := b.Exec(`UPDATE core_media SET storage_key = 'trash/00000000000000000000000000000001' WHERE id = ?`, old.ID); err != nil {
		t.Fatal(err)
	}
	rows := []map[string]any{rowOf(t, b, a), rowOf(t, b, c), rowOf(t, b, d), rowOf(t, b, old)}
	local.puts = nil

	out, err := runMigrate(b, local, bucket, true, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for i, it := range []Item{a, c, d, old} {
		wantRow(t, b, it, rows[i])
	}
	for it, body := range map[*Item]string{&a: "one", &c: "second", &d: "site two", &trashed: "trashed", &old: "old trash"} {
		key := keyOf(t, s, *it)
		wantBody(t, bucket, key, body)
		wantBody(t, local, key, body)
		cache := storage.CachePublic
		if it.Trashed() {
			cache = storage.CacheNone
		}
		if o, want := bucket.opts[key], (storage.PutOptions{MIME: "image/png", CacheControl: cache}); o != want {
			t.Errorf("%s stored with %+v, want %+v", key, o, want)
		}
	}
	wantBody(t, local, trashed.StorageKey, "trashed")
	if len(bucket.puts) != 5 {
		t.Errorf("puts %q", bucket.puts)
	}
	nothingDeleted(t, local, bucket)
	wantQueued(t, b, trashed.StorageKey) // the one key a row left
	wantOutput(t, out, `^site +name +files +bytes +skipped +copied$`, `^1 +s +2 +9 +0 +2$`, `^2 +s +3 +24 +0 +3$`, `^total +5 +33 +0 +5$`,
		`^media migrate --to s3: 5 files, 33 bytes: 5 copied, 0 skipped, 0 missing in the trash, 0 failed$`)
	if strings.Contains(out, "problems") {
		t.Errorf("output %q", out)
	}
}

func TestMigrateTrashed(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	it := addTrashed(t, s, 1, "trashed")
	before := rowOf(t, b, it)

	// A bucket copy that reads back other bytes leaves the row, and nothing under the normal key.
	bucket.corrupt = func(string) bool { return true }
	if out, err := runMigrate(b, local, bucket, true, false); err == nil || !strings.Contains(out, it.PID) {
		t.Fatalf("err = %v, output %q", err, out)
	}
	wantRow(t, b, it, before)
	wantQueued(t, b)
	wantObject(t, bucket.Driver, it.StorageKey, false)
	wantBody(t, local, it.StorageKey, "trashed")

	bucket.corrupt = nil
	// The row still has its old key while the copy is put and read back.
	for _, d := range []*tap{local, bucket} {
		d.fail = func(op, key string) error {
			if isTrashKey(key) && keyOf(t, s, it) != it.StorageKey {
				t.Errorf("%s %s after the row changed", op, key)
			}
			return nil
		}
	}
	if out, err := runMigrate(b, local, bucket, true, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	key := keyOf(t, s, it)
	if !trashKeyRe.MatchString(key) {
		t.Fatalf("key = %q", key)
	}
	wantBody(t, bucket, key, "trashed")
	wantBody(t, local, key, "trashed")
	wantBody(t, local, it.StorageKey, "trashed")
	wantObject(t, bucket.Driver, it.StorageKey, false)
	before["storage_key"] = key
	wantRow(t, b, it, before)
	wantQueued(t, b, it.StorageKey)
	nothingDeleted(t, local, bucket)

	// A row whose file went to another key meanwhile is not changed.
	other := addTrashed(t, s, 1, "other")
	bucket.fail = func(op, key string) error {
		if op == "put" {
			if _, err := b.Exec(`UPDATE core_media SET storage_key = '1/elsewhere' WHERE id = ?`, other.ID); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	local.fail = nil
	if out, err := runMigrate(b, local, bucket, true, false); err == nil || !strings.Contains(out, other.PID) {
		t.Errorf("err = %v, output %q", err, out)
	}
	if got := keyOf(t, s, other); got != "1/elsewhere" {
		t.Errorf("key = %q", got)
	}
	wantQueued(t, b, it.StorageKey)
}

// What an earlier time on s3 left under the file's public key goes once the server runs on s3 again.
func TestMigrateTrashedPublicObject(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	it := addTrashed(t, s, 1, "trashed")
	overwrite(t, bucket, it.StorageKey, "trashed")
	if out, err := runMigrate(b, local, bucket, true, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantObject(t, bucket.Driver, it.StorageKey, true) // migrate deletes nothing itself
	s.drv = bucket
	s.SetRemote(testBase)
	wantDrain(t, s, 0)
	wantObject(t, bucket.Driver, it.StorageKey, false)
	wantBody(t, bucket, keyOf(t, s, it), "trashed")
	wantBody(t, local, it.StorageKey, "trashed")
}

func TestMigrateRepeat(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	it, bad := addFile(t, s, 1, "one"), addFile(t, s, 1, "second")
	addTrashed(t, s, 1, "trashed")
	if out, err := runMigrate(b, local, bucket, true, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	local.puts, bucket.puts = nil, nil
	out, err := runMigrate(b, local, bucket, true, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(bucket.puts)+len(local.puts) > 0 {
		t.Errorf("second run put %q %q", bucket.puts, local.puts)
	}
	wantOutput(t, out, `^1 +s +3 +16 +3 +0$`, ` 0 copied, 3 skipped, `)

	// A wrong object in the bucket is put again and named; a file that only the bucket has is fine.
	overwrite(t, bucket, bad.StorageKey, "SECOND")
	if err := local.Driver.Delete(context.Background(), it.StorageKey); err != nil {
		t.Fatal(err)
	}
	if out, err = runMigrate(b, local, bucket, true, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !slices.Equal(bucket.puts, []string{bad.StorageKey}) {
		t.Errorf("repair put %q", bucket.puts)
	}
	wantBody(t, bucket, bad.StorageKey, "second")
	wantOutput(t, out, `^ +`+bad.PID+` .*replaced`, ` 1 copied, 2 skipped, `)
}

func TestMigrateCorruptCopy(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	a, bad, c := addFile(t, s, 1, "one"), addFile(t, s, 1, "second"), addFile(t, s, 1, "third")
	bucket.corrupt = func(key string) bool { return key == bad.StorageKey }
	out, err := runMigrate(b, local, bucket, true, false)
	if err == nil || !strings.Contains(err.Error(), "1 of 3 files") {
		t.Errorf("err = %v", err)
	}
	wantObject(t, bucket.Driver, a.StorageKey, true)
	wantObject(t, bucket.Driver, c.StorageKey, true)
	wantOutput(t, out, `^problems:$`, `^ +`+bad.PID+` +`+regexp.QuoteMeta(bad.StorageKey)+`: .*SHA-256`, ` 2 copied, 0 skipped, 0 missing in the trash, 1 failed$`)

	// A corrupt source is not copied, and does not replace what the bucket has.
	overwrite(t, local, a.StorageKey, "ONE")
	overwrite(t, bucket, a.StorageKey, "one longer")
	overwrite(t, local, c.StorageKey, "third, longer") // the bucket has the right one
	tr := addTrashed(t, s, 1, "trashed")
	overwrite(t, local, tr.StorageKey, "TRASHED")
	bucket.corrupt, bucket.puts, local.puts = nil, nil, nil
	out, err = runMigrate(b, local, bucket, true, false)
	if err == nil || !strings.Contains(err.Error(), "2 of 4 files") {
		t.Errorf("err = %v", err)
	}
	if len(bucket.puts)+len(local.puts) > 0 {
		t.Errorf("put %q %q", bucket.puts, local.puts)
	}
	wantBody(t, bucket, a.StorageKey, "one longer")
	wantOutput(t, out, a.PID+` .*source.*SHA-256`, tr.PID+` .*source.*SHA-256`)
	if got := keyOf(t, s, tr); got != tr.StorageKey {
		t.Errorf("key = %q", got)
	}
}

func TestMigrateMissingSource(t *testing.T) {
	ctx := context.Background()
	s, b, local, bucket := migrateStore(t)
	ok, tr := addFile(t, s, 1, "one"), addTrashed(t, s, 1, "trashed")
	local.Driver.Delete(ctx, tr.StorageKey)
	// Only a trashed file has no bytes: told, not a failure, and the row stays.
	row := rowOf(t, b, tr)
	out, err := runMigrate(b, local, bucket, true, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantRow(t, b, tr, row)
	wantQueued(t, b)
	wantOutput(t, out, `^missing at the source`, `^ +`+tr.PID+` +`+regexp.QuoteMeta(tr.StorageKey)+`$`, `: 1 copied, 0 skipped, 1 missing in the trash, 0 failed$`)

	// A live file is one; the others are copied.
	lost, last := addFile(t, s, 1, "lost"), addFile(t, s, 1, "last")
	local.Driver.Delete(ctx, lost.StorageKey)
	out, err = runMigrate(b, local, bucket, true, false)
	if err == nil || !strings.Contains(err.Error(), "1 of 4 files") {
		t.Errorf("err = %v", err)
	}
	wantOutput(t, out, `^ +`+lost.PID+` .*missing at the source$`, `: 1 copied, 1 skipped, 1 missing in the trash, 1 failed$`)
	wantBody(t, bucket, last.StorageKey, "last")
	wantBody(t, bucket, ok.StorageKey, "one")

	// A trashed file whose copy is gone right after it was put is a failure, not a missing source.
	tr2 := addTrashed(t, s, 1, "trashed 2")
	bucket.fail = func(op, key string) error {
		if op == "open" && slices.Contains(bucket.puts, key) && isTrashKey(key) {
			return storage.ErrNotFound
		}
		return nil
	}
	out, err = runMigrate(b, local, bucket, true, false)
	if err == nil || !strings.Contains(err.Error(), "2 of 5 files") || keyOf(t, s, tr2) != tr2.StorageKey {
		t.Errorf("err = %v, output %s", err, out)
	}
	wantOutput(t, out, `^ +`+tr2.PID+` .*the copy at the destination: `)
	bucket.fail = nil

	// So is one whose new copy at the source vanished before it reached the bucket.
	opened := map[string]int{}
	local.fail = func(op, key string) error {
		if op == "open" && isTrashKey(key) {
			if opened[key]++; opened[key] > 1 {
				return storage.ErrNotFound
			}
		}
		return nil
	}
	out, err = runMigrate(b, local, bucket, true, false)
	if err == nil || !strings.Contains(err.Error(), "2 of 5 files") || keyOf(t, s, tr2) != tr2.StorageKey {
		t.Errorf("err = %v, output %s", err, out)
	}
	wantOutput(t, out, `^ +`+tr2.PID+` .*the copy at the source: `, ` 1 missing in the trash, 2 failed$`)
	wantQueued(t, b)
	if n := len(opened); n != 1 {
		t.Errorf("%d copies at the source", n)
	}
	local.fail = nil

	// A wrong object at the destination is told all the same.
	overwrite(t, bucket, lost.StorageKey, "LOST")
	overwrite(t, bucket, tr.StorageKey, "TRASHED")
	local.Driver.Delete(ctx, tr2.StorageKey)
	overwrite(t, bucket, tr2.StorageKey, "trashed 2")
	out, err = runMigrate(b, local, bucket, true, false)
	if err == nil || !strings.Contains(err.Error(), "1 of 5 files") {
		t.Errorf("err = %v", err)
	}
	wantOutput(t, out, `^ +`+lost.PID+` .*a wrong object at the destination stays \(`, `^ +`+tr.PID+` .*a wrong object at the destination stays under its public key until the trash is purged, .*\(`,
		`^ +`+tr2.PID+` .*the destination holds the file under its public key until the daily media purge on s3 hides it$`)
	wantQueued(t, b)
	wantBody(t, bucket, lost.StorageKey, "LOST")
}

// A bucket that does not answer ends the run instead of failing every file after its timeouts.
func TestMigrateStorageDown(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	for i := range 6 {
		addFile(t, s, 1, fmt.Sprintf("file %d", i))
	}
	calls := 0
	bucket.fail = func(string, string) error { calls++; return errDown }
	out, err := runMigrate(b, local, bucket, true, false)
	if err == nil || calls != 6 { // each file is tried twice
		t.Errorf("err = %v after %d calls", err, calls)
	}
	wantOutput(t, out, `connection refused`, `, 3 failed, 3 not reached$`)
}

// So does one that takes the requests and never ends them.
func TestMigrateStalled(t *testing.T) {
	for _, op := range []string{"open", "put", "read"} {
		t.Run(op, func(t *testing.T) {
			s, b, local, bucket := migrateStore(t)
			for i := range 5 {
				it := addFile(t, s, 1, fmt.Sprintf("file %d", i))
				if op == "read" {
					overwrite(t, bucket, it.StorageKey, fmt.Sprintf("file %d", i))
				}
			}
			bucket.stall = func(o, _ string) bool { return o == op }
			var out bytes.Buffer
			start := time.Now()
			err := Migrate(context.Background(), b, local, bucket, MigrateOptions{ToS3: true, Out: &out, fileTimeout: 30 * time.Millisecond})
			if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "interrupted") {
				t.Errorf("err = %v", err)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("took %s", d)
			}
			wantOutput(t, out.String(), `no end within 30ms`, `, 3 failed, 2 not reached$`)
		})
	}
}

// One failure of a storage does not fail the run: the file is tried once more.
func TestMigrateRetries(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, op string
		source   bool
	}{{"stat", "open", false}, {"put", "put", false}, {"source", "open", true}, {"source copy", "put", true}} {
		t.Run(c.name, func(t *testing.T) {
			s, b, local, bucket := migrateStore(t)
			live, tr := addFile(t, s, 1, "one"), addTrashed(t, s, 1, "trashed")
			overwrite(t, bucket, live.StorageKey, "ONE")
			local.puts = nil
			once := map[string]bool{}
			d := bucket
			if c.source {
				d = local
			}
			d.fail = func(op, key string) error {
				if isTrashKey(key) {
					key = tr.StorageKey
				}
				if op != c.op || once[key] {
					return nil
				}
				once[key] = true
				return errDown
			}
			out, err := runMigrate(b, local, bucket, true, false)
			if err != nil || len(once) == 0 {
				t.Fatalf("%v after %v\n%s", err, once, out)
			}
			wantBody(t, bucket, live.StorageKey, "one")
			wantBody(t, bucket, keyOf(t, s, tr), "trashed")
			if len(slices.Compact(local.puts)) != 1 {
				t.Errorf("trash copies at the source: %q", local.puts)
			}
			wantOutput(t, out, `: 2 copied, 0 skipped, 0 missing in the trash, 0 failed$`)
			if n := strings.Count(out, "a wrong object at the destination"); n != 1 || !strings.Contains(out, "replaced (") {
				t.Errorf("notes: %s", out)
			}
		})
	}

	// A Put that stored the object and then failed counts as a copy.
	t.Run("late put", func(t *testing.T) {
		s, b, local, bucket := migrateStore(t)
		it := addFile(t, s, 1, "one")
		bucket.fail = func(op, key string) error {
			if op != "put" {
				return nil
			}
			overwrite(t, bucket, key, "one")
			return errDown
		}
		out, err := runMigrate(b, local, bucket, true, false)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		wantBody(t, bucket, it.StorageKey, "one")
		wantOutput(t, out, `: 1 copied, 0 skipped, `)
	})

	// Two failures fail the file, and one that has its bytes wrong is not tried again.
	t.Run("twice", func(t *testing.T) {
		s, b, local, bucket := migrateStore(t)
		it := addFile(t, s, 1, "one")
		last := addFile(t, s, 1, "last")
		tries := 0
		bucket.fail = func(op, key string) error {
			if op == "put" && key == it.StorageKey {
				tries++
				return errDown
			}
			return nil
		}
		out, err := runMigrate(b, local, bucket, true, false)
		if err == nil || tries != 2 {
			t.Errorf("err = %v after %d tries", err, tries)
		}
		wantBody(t, bucket, last.StorageKey, "last")
		wantOutput(t, out, ` 1 copied, 0 skipped, 0 missing in the trash, 1 failed$`)
	})
	t.Run("wrong bytes", func(t *testing.T) {
		s, b, local, bucket := migrateStore(t)
		it := addFile(t, s, 1, "one")
		bucket.corrupt = func(string) bool { return true }
		if out, err := runMigrate(b, local, bucket, true, false); err == nil || len(bucket.puts) != 1 {
			t.Errorf("err = %v after %q\n%s", err, bucket.puts, out)
		}
		bucket.corrupt, bucket.puts = nil, nil
		if err := bucket.Driver.Delete(ctx, it.StorageKey); err != nil {
			t.Fatal(err)
		}
		overwrite(t, local, it.StorageKey, "ONE")
		opens := 0
		local.fail = func(op, _ string) error { opens++; return nil }
		if out, err := runMigrate(b, local, bucket, true, false); err == nil || opens != 1 {
			t.Errorf("err = %v after %d opens of a bad source\n%s", err, opens, out)
		}
	})

	// An interrupt ends the run at once.
	t.Run("interrupt", func(t *testing.T) {
		s, b, local, bucket := migrateStore(t)
		addFile(t, s, 1, "one")
		ictx, cancel := context.WithCancel(ctx)
		defer cancel()
		calls := 0
		bucket.fail = func(string, string) error { calls++; cancel(); return errDown }
		if err := Migrate(ictx, b, local, bucket, MigrateOptions{ToS3: true}); !errors.Is(err, context.Canceled) || calls != 1 {
			t.Errorf("err = %v after %d calls", err, calls)
		}
	})
}

// A row that does not change, or a database that fails, is not the storage's failure: the other files go on.
func TestMigrateRowFailures(t *testing.T) {
	for name, c := range map[string]struct {
		put  func(t *testing.T, b *bun.DB)
		want string
	}{
		"changed": {func(t *testing.T, b *bun.DB) {
			if _, err := b.Exec(`UPDATE core_media SET storage_key = storage_key || 'x'
				WHERE trashed_at IS NOT NULL AND storage_key NOT LIKE 'trash/%'`); err != nil {
				t.Error(err)
			}
		}, "changed"},
		"database": {func(t *testing.T, b *bun.DB) {
			dbtest.Trigger(t, b, "refuse", "BEFORE UPDATE OF storage_key ON core_media",
				"SELECT RAISE(ABORT, 'refused')", "RAISE EXCEPTION 'refused'")
		}, "refused"},
	} {
		t.Run(name, func(t *testing.T) {
			s, b, local, bucket := migrateStore(t)
			for i := range 4 {
				addTrashed(t, s, 1, fmt.Sprintf("trashed %d", i))
			}
			last := addFile(t, s, 2, "last")
			bucket.fail = func(op, _ string) error {
				if op == "put" {
					c.put(t, b)
				}
				return nil
			}
			out, err := runMigrate(b, local, bucket, true, false)
			if err == nil || !strings.Contains(err.Error(), "4 of 5 files") {
				t.Errorf("err = %v", err)
			}
			wantBody(t, bucket, last.StorageKey, "last")
			wantOutput(t, out, c.want, ` 1 copied, 0 skipped, 0 missing in the trash, 4 failed$`)
			wantQueued(t, b)
		})
	}
}

func TestMigrateInterrupted(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	a, c := addFile(t, s, 1, "one"), addFile(t, s, 1, "second")
	if _, err := b.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, 'p/1.webp', '1/v/x')`, a.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	bucket.fail = func(op, key string) error {
		if key == c.StorageKey {
			cancel()
			return ctx.Err()
		}
		return nil
	}
	var out bytes.Buffer
	err := Migrate(ctx, b, local, bucket, MigrateOptions{ToS3: true, Out: &out})
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "interrupted") {
		t.Errorf("err = %v", err)
	}
	wantOutput(t, out.String(), `: 1 copied, 0 skipped, 0 missing in the trash, 0 failed, 1 not reached$`)
	if strings.Contains(out.String(), "problems") {
		t.Errorf("output %s", out.String())
	}

	// Back to local, cut short: the variants stay recorded.
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if err := Migrate(ctx, b, bucket, local, MigrateOptions{Out: io.Discard}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if n := countVariants(t, b, a); n != 1 {
		t.Errorf("%d variant rows", n)
	}
}

func TestMigrateToLocal(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	first := addFile(t, s, 1, "first")
	if out, err := runMigrate(b, local, bucket, true, false); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// Life on s3: an upload, a trashed file, and the first one's local copy went bad.
	s.drv = bucket
	s.SetRemote(testBase)
	up, tr := addFile(t, s, 1, "uploaded on s3"), addTrashed(t, s, 2, "trashed on s3")
	overwrite(t, local, first.StorageKey, "FIRST")
	for i, it := range []Item{first, up} {
		if _, err := b.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, 'p/1.webp', ?)`, it.ID, fmt.Sprintf("1/v/%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	queueKeys(t, s, b, "1/queued", tr.StorageKey+"-old")
	before := queued(t, b)
	variants := func() int { return countVariants(t, b, first) + countVariants(t, b, up) }

	// A failure keeps the variants.
	bucket.corrupt = func(key string) bool { return key == up.StorageKey }
	if out, err := runMigrate(b, bucket, local, false, false); err == nil || variants() != 2 {
		t.Fatalf("err = %v, %d variant rows, output %s", err, variants(), out)
	}
	wantObject(t, local.Driver, up.StorageKey, false)

	bucket.corrupt = nil
	bucket.deletes, bucket.puts = nil, nil
	out, err := runMigrate(b, bucket, local, false, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for it, body := range map[*Item]string{&first: "first", &up: "uploaded on s3", &tr: "trashed on s3"} {
		wantBody(t, local, it.StorageKey, body)
		wantBody(t, bucket, it.StorageKey, body)
		if got := keyOf(t, s, *it); got != it.StorageKey {
			t.Errorf("key = %q, want %q", got, it.StorageKey)
		}
	}
	if variants() != 0 {
		t.Errorf("%d variant rows left", variants())
	}
	if got := queued(t, b); !slices.Equal(got, before) {
		t.Errorf("delete queue %q, want %q", got, before)
	}
	if len(bucket.puts) > 0 {
		t.Errorf("put into the bucket: %q", bucket.puts)
	}
	nothingDeleted(t, local, bucket)
	wantOutput(t, out, `^media migrate --to local: 3 files, 32 bytes: 1 copied, 2 skipped, `)
}

func TestMigrateDryRun(t *testing.T) {
	s, b, local, bucket := migrateStore(t)
	live, tr := addFile(t, s, 1, "one"), addTrashed(t, s, 1, "trashed")
	if _, err := b.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, 'p/1.webp', '1/v/x')`, live.ID); err != nil {
		t.Fatal(err)
	}
	rows := []map[string]any{rowOf(t, b, live), rowOf(t, b, tr)}
	local.puts = nil
	check := func() {
		t.Helper()
		if len(local.puts)+len(bucket.puts) > 0 || countVariants(t, b, live) != 1 {
			t.Errorf("dry run wrote: %q %q, %d variant rows", local.puts, bucket.puts, countVariants(t, b, live))
		}
		wantRow(t, b, live, rows[0])
		wantRow(t, b, tr, rows[1])
		wantQueued(t, b)
		nothingDeleted(t, local, bucket)
	}
	out, err := runMigrate(b, local, bucket, true, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	check()
	wantOutput(t, out, `^site +name +files +bytes +skipped +to copy$`, `^1 +s +2 +10 +0 +2$`, `^media migrate --to s3 --dry-run: .* 2 to copy, .*, 0 failed; nothing was written$`)

	// What is there already is told apart, and what would fail is told.
	overwrite(t, bucket, live.StorageKey, "one")
	overwrite(t, local, tr.StorageKey, "TRASHED")
	out, err = runMigrate(b, local, bucket, true, true)
	if err == nil {
		t.Error("a corrupt source passed")
	}
	check()
	wantOutput(t, out, `^ +`+tr.PID+` .*SHA-256`, ` 0 to copy, 1 skipped, 0 missing in the trash, 1 failed; nothing was written$`)

	out, err = runMigrate(b, bucket, local, false, true) // tr is not in the bucket
	if err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	check()

	// A missing source in the trash queues nothing either.
	if err := local.Driver.Delete(context.Background(), tr.StorageKey); err != nil {
		t.Fatal(err)
	}
	if out, err = runMigrate(b, local, bucket, true, true); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	check()

	// Nothing is made on a disk that has no media yet.
	dir := filepath.Join(t.TempDir(), "media")
	if out, err := runMigrate(b, bucket, storage.NewLocal(dir), false, true); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s was made: %v", dir, err)
	}
}
