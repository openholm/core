package media

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/media/storage"
	"openholm.com/core/theme"
)

const testBase = "https://media.example.com/openholm"

// remoteVariantStore is newRemoteStore with a cache dir.
func remoteVariantStore(t *testing.T) (*Store, *bun.DB, *storage.Memory) {
	t.Helper()
	s, b, mem := newRemoteStore(t)
	s.tmpDir = t.TempDir()
	s.SetCacheDir(t.TempDir())
	return s, b, mem
}

// cardPresets are a theme preset with four sizes for a 1000 px wide file, admin-thumb and an icon.
func cardPresets(t *testing.T) map[string]theme.Preset {
	t.Helper()
	builtin := theme.BuiltinPresets()
	return map[string]theme.Preset{"card": preset(t, "fit 400x webp q75"), AdminThumb: builtin[AdminThumb], "icon-32": builtin["icon-32"]}
}

// sitePresetsOf gives every site ps.
func sitePresetsOf(ps map[string]theme.Preset) func(context.Context, int64) (map[string]theme.Preset, error) {
	return func(context.Context, int64) (map[string]theme.Preset, error) { return ps, nil }
}

func photoItem(t *testing.T, s *Store) Item {
	t.Helper()
	return mustUpload(t, s, "a.png", pngOf(t, 1000, 700, color.NRGBA{10, 120, 200, 255}))
}

// built builds it's variants for presets and returns the local files by name, with their bytes.
func built(t *testing.T, s *Store, it Item, presets map[string]theme.Preset) map[string]string {
	t.Helper()
	if err := s.BuildVariants(context.Background(), it.SiteID, it.PID, presets); err != nil {
		t.Fatal(err)
	}
	return localFiles(t, s, it)
}

// localFiles are the file's variants on disk by name, with their bytes.
func localFiles(t *testing.T, s *Store, it Item) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(s.cacheDir, it.PID, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, p := range paths {
		body, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[variant{path: p}.name()] = string(body)
	}
	return out
}

func recordedOf(t *testing.T, s *Store, it Item) map[string]string {
	t.Helper()
	rec, err := s.recorded(context.Background(), s.db, it.ID)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// uploadAll uploads the built variants of it and wants n of them.
func uploadAll(t *testing.T, s *Store, it Item, presets map[string]theme.Preset, n int) {
	t.Helper()
	if got, err := s.UploadVariants(context.Background(), it.SiteID, it.PID, presets); err != nil || got != n {
		t.Fatalf("UploadVariants = %d, %v, want %d", got, err, n)
	}
}

// variantKeys lists the variant objects of the bucket.
func variantKeys(t *testing.T, mem *storage.Memory) []string {
	t.Helper()
	return slices.DeleteFunc(objectKeys(t, mem), func(k string) bool { return !strings.Contains(k, "/v/") })
}

func getVariant(s *Store, it Item, name string, p theme.Preset, size int) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.ServeVariant(rec, httptest.NewRequest("GET", "/x", nil), it.SiteID, it.PID, name, filepath.Base(it.VariantURL(name, p, size)),
		map[string]theme.Preset{name: p})
	return rec
}

func countCalls(s *Store) *atomic.Int32 {
	n := new(atomic.Int32)
	s.encodeHook = func() func() { n.Add(1); return func() {} }
	return n
}

func TestUploadVariants(t *testing.T) {
	s, b, mem := remoteVariantStore(t)
	it := photoItem(t, s)
	presets := cardPresets(t)
	local := built(t, s, it, presets)
	thumb := ""
	for name := range local {
		if strings.HasPrefix(name, thumbDir()+"/") {
			thumb = name
		}
	}
	icon := presetDir(presets["icon-32"])
	if len(local) < 6 || thumb == "" || !slices.ContainsFunc(slices.Collect(maps.Keys(local)), func(n string) bool { return strings.HasPrefix(n, icon+"/") }) {
		t.Fatalf("built %q", slices.Sorted(maps.Keys(local)))
	}
	uploadAll(t, s, it, presets, len(local)-1)

	rec := recordedOf(t, s, it)
	if len(rec) != len(local)-1 || rec[thumb] != "" {
		t.Fatalf("recorded %v, want all of %q but the thumbnail", rec, slices.Sorted(maps.Keys(local)))
	}
	for name, key := range rec {
		ext := filepath.Ext(name)
		want := `^1/v/` + it.PID + `/` + regexp.QuoteMeta(strings.TrimSuffix(name, ext)) + `-[0-9a-f]{8}` + regexp.QuoteMeta(ext) + `$`
		if !regexp.MustCompile(want).MatchString(key) {
			t.Errorf("key %q, want %s", key, want)
		}
		if got := bodyOf(t, mem, key); got != local[name] {
			t.Errorf("%s: %d bytes in the bucket, %d were on disk", name, len(got), len(local[name]))
		}
		if o, want := mem.Options(key), (storage.PutOptions{MIME: "image/" + ext[1:], CacheControl: storage.CachePublic}); o != want {
			t.Errorf("%s stored with %+v, want %+v", name, o, want)
		}
	}
	wantObjects(t, mem, append(slices.Collect(maps.Values(rec)), it.StorageKey)...)
	if left := localFiles(t, s, it); len(left) != 1 || left[thumb] != local[thumb] {
		t.Errorf("left on disk %q, want the thumbnail only", slices.Sorted(maps.Keys(left)))
	}

	// Nothing more to do; a variant built again gets a key of its own.
	uploadAll(t, s, it, presets, 0)
	name, old := "", ""
	for name, old = range rec {
		break
	}
	if _, err := b.Exec(`DELETE FROM core_media_variants WHERE name = ?`, name); err != nil {
		t.Fatal(err)
	}
	built(t, s, it, presets)
	uploadAll(t, s, it, presets, 1)
	if key := recordedOf(t, s, it)[name]; key == "" || key == old {
		t.Errorf("uploaded again under %q, want a new key (was %q)", key, old)
	}

	// Gone and trashed files are no error.
	if n, err := s.UploadVariants(context.Background(), 1, "000000000000", presets); n != 0 || err != nil {
		t.Errorf("unknown file: %d, %v", n, err)
	}
}

func TestUploadNeedsPublicURL(t *testing.T) {
	for _, set := range []func(*Store){
		func(s *Store) { s.SetRemote("") },
		func(s *Store) { s.remote, s.publicBase = false, "" },
	} {
		s, _, mem := remoteVariantStore(t)
		set(s)
		s.SetOnBuilt(func(int64, string) { t.Error("onBuilt called") })
		it := photoItem(t, s)
		presets := cardPresets(t)
		local := built(t, s, it, presets)
		uploadAll(t, s, it, presets, 0)
		if got := localFiles(t, s, it); !maps.Equal(got, local) {
			t.Errorf("local files %q, want %q", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(local)))
		}
		if keys := variantKeys(t, mem); len(keys) != 0 {
			t.Errorf("uploaded %q", keys)
		}
		if err := s.ScanUploads(context.Background(), sitePresetsOf(presets), func(int64, string) error { t.Error("listed"); return nil }); err != nil {
			t.Error(err)
		}
	}
}

// Review Focus 3: what the variant is made of changes while it uploads. It is not recorded, and its object goes.
func TestUploadStaleNotRecorded(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(t *testing.T, s *Store, it Item){
		"focal": func(t *testing.T, s *Store, it Item) {
			if _, _, _, err := s.Update(ctx, 1, it.PID, Patch{Focal: &[2]float64{0.9, 0.5}}); err != nil {
				t.Error(err)
			}
		},
		"bytes": func(t *testing.T, s *Store, it Item) {
			if _, err := s.Replace(ctx, 1, it.PID, UploadInput{Name: "b.png", Body: bytes.NewReader(pngOf(t, 1000, 700, color.Black))}); err != nil {
				t.Error(err)
			}
		},
		"trashed": func(t *testing.T, s *Store, it Item) {
			if _, changed, err := s.Trash(ctx, 1, it.PID); err != nil || !changed {
				t.Error(changed, err)
			}
		},
		"gone": func(t *testing.T, s *Store, it Item) {
			if _, err := s.db.Exec(`DELETE FROM core_media WHERE id = ?`, it.ID); err != nil {
				t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, b, mem := remoteVariantStore(t)
			it := photoItem(t, s)
			presets := cardPresets(t)
			built(t, s, it, presets)
			puts := 0
			s.beforeRecord = func() { puts++; change(t, s, it) }
			uploadAll(t, s, it, presets, 0)
			if puts != 1 {
				t.Errorf("%d uploads, want it to end after the first", puts)
			}
			if n := countVariants(t, b, it); n != 0 {
				t.Errorf("%d rows", n)
			}
			keys := variantKeys(t, mem)
			if len(keys) != 1 || !slices.Contains(queued(t, b), keys[0]) {
				t.Errorf("objects %q, queue %q: want the new object queued", keys, queued(t, b))
			}
			wantDrain(t, s, 0)
			if keys := variantKeys(t, mem); len(keys) != 0 {
				t.Errorf("left in the bucket: %q", keys)
			}
		})
	}
}

// An upload that does not get its row (another run was first, the local file went, the database failed): the object is
// queued and what is on disk stays.
func TestUploadNotRecorded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for name, c := range map[string]struct {
		change  func(s *Store, it Item, v variant)
		wantErr bool
	}{
		"recorded meanwhile": {change: func(s *Store, it Item, v variant) {
			s.db.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, ?, 'other')`, it.ID, v.name())
		}},
		"file gone": {change: func(s *Store, it Item, v variant) { os.Remove(v.path) }},
		"cancelled": {change: func(*Store, Item, variant) { cancel() }, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, b, mem := remoteVariantStore(t)
			it := photoItem(t, s)
			p := preset(t, "fit 400x webp q75")
			presets := map[string]theme.Preset{"card": p}
			local := built(t, s, it, presets)
			v, err := s.variantFor(it, p, 400)
			if err != nil {
				t.Fatal(err)
			}
			s.beforeRecord = func() { c.change(s, it, v) }
			ctx := ctx
			if !c.wantErr {
				ctx = context.Background()
			}
			if ok, err := s.uploadVariant(ctx, it, v); ok || (err != nil) != c.wantErr {
				t.Errorf("uploadVariant = %t, %v", ok, err)
			}
			wantQueued(t, b, variantKeys(t, mem)...)
			if n := len(queued(t, b)); n != 1 {
				t.Errorf("%d keys queued, want 1", n)
			}
			if name != "file gone" && !maps.Equal(localFiles(t, s, it), local) {
				t.Error("a local file was removed")
			}
		})
	}
}

func TestUploadPutFails(t *testing.T) {
	s, b, mem := remoteVariantStore(t)
	it := photoItem(t, s)
	presets := map[string]theme.Preset{"card": preset(t, "fit 400x webp q75")}
	local := built(t, s, it, presets)
	mem.Fail = failing("put")
	if n, err := s.UploadVariants(context.Background(), 1, it.PID, presets); n != 0 || !errors.Is(err, ErrStorage) || !errors.Is(err, errDown) {
		t.Errorf("UploadVariants = %d, %v", n, err)
	}
	if got := localFiles(t, s, it); !maps.Equal(got, local) || countVariants(t, b, it) != 0 {
		t.Errorf("local files %q, %d rows", slices.Sorted(maps.Keys(got)), countVariants(t, b, it))
	}

	// Down after the first: what was uploaded counts.
	puts := 0
	mem.Fail = func(op, _ string) error {
		if op == "put" {
			if puts++; puts > 1 {
				return errDown
			}
		}
		return nil
	}
	if n, err := s.UploadVariants(context.Background(), 1, it.PID, presets); n != 1 || !errors.Is(err, ErrStorage) || puts != 2 {
		t.Errorf("UploadVariants = %d, %v after %d puts, want 1 and an error after 2", n, err, puts)
	}
	mem.Fail = nil
	uploadAll(t, s, it, presets, len(local)-1)
	if n := countVariants(t, b, it); n != len(local) || len(localFiles(t, s, it)) != 0 {
		t.Errorf("%d rows, %d local files", n, len(localFiles(t, s, it)))
	}
}

// A hanging bucket does not hold an upload for ever.
func TestUploadIsBounded(t *testing.T) {
	s, _, mem := remoteVariantStore(t)
	it := photoItem(t, s)
	presets := cardPresets(t)
	built(t, s, it, presets)
	var left time.Duration
	s.drv = putDeadline{Driver: mem, left: &left}
	if _, err := s.UploadVariants(context.Background(), 1, it.PID, presets); err != nil {
		t.Fatal(err)
	}
	if left <= 0 || left > transferTimeout {
		t.Errorf("a put has %s left, want up to %s", left, transferTimeout)
	}
}

// A read that stalls does not hold the image slot, or a request, for ever: on-demand builds and fetches have a deadline.
func TestOnDemandIsBounded(t *testing.T) {
	logs := captureLogs(t)
	s, _, mem := remoteVariantStore(t)
	it, other := photoItem(t, s), mustUpload(t, s, "b.png", pngOf(t, 900, 700, color.White))
	fetched := mustUpload(t, s, "c.png", pngOf(t, 800, 600, color.Black))
	p := preset(t, "fit 400x webp q75")
	presets := map[string]theme.Preset{"card": p}
	uploadAll(t, s, fetched, presets, len(built(t, s, fetched, presets)))
	if s.flightTimeout != 2*time.Minute {
		t.Errorf("on-demand limit %s", s.flightTimeout)
	}

	holding := make(chan struct{}, 1)
	s.slotHook = func() func() { holding <- struct{}{}; return func() { <-holding } }
	s.flightTimeout = 50 * time.Millisecond
	s.drv = &tap{Driver: mem, stall: func(op, key string) bool { return op == "read" && key != other.StorageKey }}
	for _, f := range []Item{it, fetched} { // a build, then a fetch
		start := time.Now()
		if rec := getVariant(s, f, "card", p, 400); rec.Code != http.StatusInternalServerError || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("stalled %s: %d %v", f.Name, rec.Code, rec.Header())
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("took %s", d)
		}
		if !strings.Contains(logs.String(), "no end within 50ms") {
			t.Errorf("logs %s", logs)
		}
		logs.Reset()
	}
	if len(s.slot) != 0 || len(holding) != 0 {
		t.Error("the image slot is still held")
	}

	// A flight that waits for the slot ends too, and leaves it to who holds it.
	release, err := s.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Variant(context.Background(), other, p, 400); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting for the slot: %v", err)
	}
	release()

	// The next request is served.
	s.flightTimeout = flightTimeout
	if rec := getVariant(s, other, "card", p, 400); rec.Code != http.StatusOK {
		t.Errorf("another file after it: %d", rec.Code)
	}
	s.drv = mem
	for _, f := range []Item{it, fetched} {
		if rec := getVariant(s, f, "card", p, 400); rec.Code != http.StatusOK {
			t.Errorf("%s after it: %d", f.Name, rec.Code)
		}
	}
}

// The deadline ends reads and waits. Work on the pixels that is past it is kept, and a background build has only the
// limits of its job.
func TestOnDemandLimitKeepsWork(t *testing.T) {
	quiet(t)
	s := variantStore(t)
	it := mustUpload(t, s, "a.png", pngOf(t, 1000, 700, color.Black))
	p := preset(t, "fit 400x webp q75")
	s.flightTimeout = 200 * time.Millisecond
	s.encodeHook = func() func() { time.Sleep(300 * time.Millisecond); return func() {} }
	if _, err := s.Variant(context.Background(), it, p, 400); err != nil {
		t.Errorf("a slow encode: %v", err)
	}
	s.flightTimeout = time.Nanosecond
	presets := map[string]theme.Preset{"card": p}
	if err := s.BuildVariants(context.Background(), 1, it.PID, presets); err != nil || len(lacking(t, s, it, presets)) != 0 || s.markedFailed(it) {
		t.Errorf("background: %v, %d missing", err, len(lacking(t, s, it, presets)))
	}
}

// putDeadline notes the time a Put has.
type putDeadline struct {
	storage.Driver
	left *time.Duration
}

func (d putDeadline) Put(ctx context.Context, key string, r io.Reader, size int64, o storage.PutOptions) error {
	if at, ok := ctx.Deadline(); ok {
		*d.left = time.Until(at)
	}
	return d.Driver.Put(ctx, key, r, size, o)
}

func TestRecordedCountsAsPresent(t *testing.T) {
	ctx := context.Background()
	s, _, _ := remoteVariantStore(t)
	it := photoItem(t, s)
	p := preset(t, "fit 400x webp q75")
	presets := map[string]theme.Preset{"card": p}
	local := built(t, s, it, presets)
	uploadAll(t, s, it, presets, len(local))
	check := func(what string, want int) {
		t.Helper()
		if n := len(lacking(t, s, it, presets)); n != want {
			t.Errorf("%s: missing %d, want %d", what, n, want)
		}
		if got := s.NeedsVariants(ctx, 1, it.PID, presets); got != (want > 0) {
			t.Errorf("%s: NeedsVariants = %t", what, got)
		}
		if got := scanned(t, s, presets); (len(got) > 0) != (want > 0) {
			t.Errorf("%s: scan lists %q", what, got)
		}
	}
	check("uploaded", 0)
	encodes := countCalls(s)
	if err := s.BuildVariants(ctx, 1, it.PID, presets); err != nil || encodes.Load() != 0 {
		t.Errorf("built again: %v, %d encodes", err, encodes.Load())
	}
	s.SetRemote("")
	check("no public URL", 0)
	s.SetRemote(testBase)
	if _, err := s.db.Exec(`DELETE FROM core_media_variants WHERE name LIKE '%/400.%'`); err != nil {
		t.Fatal(err)
	}
	check("one row gone", 1)
	s.remote, s.publicBase = false, ""
	check("storage local", len(local))
}

func TestServeFetchesRecorded(t *testing.T) {
	captureLogs(t)
	for _, base := range []string{testBase, ""} {
		s, b, mem := remoteVariantStore(t)
		it := photoItem(t, s)
		forgotten := 0
		s.SetOnForgotten(func(siteID int64, pid string) {
			if forgotten++; siteID != 1 || pid != it.PID {
				t.Errorf("onForgotten(%d, %s)", siteID, pid)
			}
			// Announced at once: the row is gone, nothing is built yet.
			if v, _ := s.variantFor(it, preset(t, "fit 400x webp q75"), 400); recordedOf(t, s, it)[v.name()] != "" || fileExists(v.path) {
				t.Error("announced too early or too late")
			}
		})
		p := preset(t, "fit 400x webp q75")
		presets := map[string]theme.Preset{"card": p}
		local := built(t, s, it, presets)
		uploadAll(t, s, it, presets, len(local))
		s.SetRemote(base)
		s.SetOnBuilt(func(int64, string) { t.Error("a fetch is announced as a build") })
		encodes := countCalls(s)
		v, _ := s.variantFor(it, p, 400)
		key := recordedOf(t, s, it)[v.name()]

		// The bucket does not answer: the request fails, nothing is encoded, the row stays.
		mem.Fail = func(op, k string) error {
			if op == "open" && k == key {
				return errDown
			}
			return nil
		}
		if rec := getVariant(s, it, "card", p, 400); rec.Code != http.StatusInternalServerError || rec.Header().Get("Cache-Control") != "no-store" || encodes.Load() != 0 {
			t.Errorf("bucket down: %d %v, %d encodes", rec.Code, rec.Header(), encodes.Load())
		}
		if recordedOf(t, s, it)[v.name()] != key {
			t.Error("bucket down: the row is gone")
		}

		// A burst fetches once; another request needs no fetch.
		var opens atomic.Int32
		mem.Fail = func(op, _ string) error {
			if op == "open" {
				opens.Add(1)
				time.Sleep(20 * time.Millisecond)
			}
			return nil
		}
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				rec := getVariant(s, it, "card", p, 400)
				if rec.Code != 200 || rec.Body.String() != local[v.name()] || rec.Header().Get("Content-Type") != "image/webp" ||
					rec.Header().Get("Cache-Control") != CacheVariant || rec.Header().Get("ETag") != `"`+strings.Split(v.name(), ".")[1]+`"` {
					t.Errorf("base %q: %d, %d bytes, %v", base, rec.Code, rec.Body.Len(), rec.Header())
				}
			})
		}
		wg.Wait()
		if rec := getVariant(s, it, "card", p, 400); rec.Code != 200 || opens.Load() != 1 || encodes.Load() != 0 {
			t.Errorf("base %q: %d, %d fetches, %d encodes, want 200, 1, 0", base, rec.Code, opens.Load(), encodes.Load())
		}
		if got := localFiles(t, s, it); len(got) != 1 || got[v.name()] != local[v.name()] {
			t.Errorf("local files %q", slices.Sorted(maps.Keys(got)))
		}

		if forgotten != 0 {
			t.Error("announced without a missing object")
		}
		// The object is gone: the stale row is dropped, its key is not queued, the variant is built.
		s.SetOnBuilt(nil)
		mem.Fail = nil
		os.Remove(v.path)
		if err := mem.Delete(context.Background(), key); err != nil {
			t.Fatal(err)
		}
		if rec := getVariant(s, it, "card", p, 400); rec.Code != 200 || encodes.Load() != 1 {
			t.Errorf("missing object: %d, %d encodes", rec.Code, encodes.Load())
		}
		rec := recordedOf(t, s, it)
		if _, ok := rec[v.name()]; ok || len(rec) != len(local)-1 {
			t.Errorf("rows %v, want all but %s", rec, v.name())
		}
		if forgotten != 1 {
			t.Errorf("announced %d times, want 1", forgotten)
		}
		wantQueued(t, b)
	}
}

// A request whose file an upload takes before it is opened gets it from the bucket.
func TestServeUploadedMeanwhile(t *testing.T) {
	s, _, _ := remoteVariantStore(t)
	it := photoItem(t, s)
	p := preset(t, "fit 400x webp q75")
	presets := map[string]theme.Preset{"card": p}
	encodes := countCalls(s)
	s.SetOnBuilt(func(siteID int64, pid string) {
		if n, err := s.UploadVariants(context.Background(), siteID, pid, presets); n != 1 || err != nil {
			t.Errorf("UploadVariants = %d, %v", n, err)
		}
	})
	if rec := getVariant(s, it, "card", p, 400); rec.Code != 200 || rec.Body.Len() == 0 || encodes.Load() != 1 {
		t.Errorf("%d, %d bytes, %d encodes", rec.Code, rec.Body.Len(), encodes.Load())
	}
	if n := len(recordedOf(t, s, it)); n != 1 {
		t.Errorf("%d rows", n)
	}
}

// A build announces its file once when it left something to upload; the admin's thumbnail is not.
func TestOnBuilt(t *testing.T) {
	s, _, _ := remoteVariantStore(t)
	it := photoItem(t, s)
	presets := cardPresets(t)
	calls := 0
	s.SetOnBuilt(func(siteID int64, pid string) {
		if siteID != 1 || pid != it.PID {
			t.Errorf("onBuilt(%d, %s)", siteID, pid)
		}
		calls++
	})
	want := func(what string, n int) {
		t.Helper()
		if calls != n {
			t.Errorf("%s: %d calls, want %d", what, calls, n)
		}
		calls = 0
	}
	s.ServeThumb(httptest.NewRecorder(), httptest.NewRequest("GET", "/thumb", nil), it, nil)
	want("thumbnail", 0)
	getVariant(s, it, "card", presets["card"], 400)
	want("on demand", 1)
	getVariant(s, it, "card", presets["card"], 400)
	want("from disk", 0)
	built(t, s, it, presets)
	want("background", 1)
	built(t, s, it, presets)
	want("nothing to build", 0)

	// A build that fails half way announces what it made.
	quiet(t)
	half := mustUpload(t, s, "b.png", pngOf(t, 900, 700, color.White))
	encodes := 0
	s.encodeHook = func() func() {
		if encodes++; encodes == 2 {
			panic("encoder blew up")
		}
		return func() {}
	}
	it = half
	built(t, s, half, map[string]theme.Preset{"card": presets["card"]})
	want("half", 1)
}

func TestPurgeRecorded(t *testing.T) {
	ctx := context.Background()
	for _, base := range []string{testBase, ""} {
		s, b, mem := remoteVariantStore(t)
		presets := cardPresets(t)
		dropped := preset(t, "fit 300x webp")
		withDropped := maps.Clone(presets)
		withDropped["old"] = dropped
		it := photoItem(t, s)
		local := built(t, s, it, withDropped)
		uploadAll(t, s, it, withDropped, len(local)-1)
		thumbOnly := localFiles(t, s, it)

		// Local copies of what is in the bucket, and an object of an older hash.
		v, _ := s.variantFor(it, presets["card"], 400)
		if rec := getVariant(s, it, "card", presets["card"], 400); rec.Code != 200 {
			t.Fatal(rec.Code)
		}
		older := addVariant(t, b, mem, it, presetDir(presets["card"])+"/400.00000000.webp")
		// A file no directory on disk is left of.
		other := mustUpload(t, s, "o.png", pngOf(t, 900, 600, color.White))
		otherStale := addVariant(t, b, mem, other, presetDir(presets["card"])+"/400.11111111.webp")
		want := []string{older, otherStale}
		for name, key := range recordedOf(t, s, it) {
			if strings.HasPrefix(name, presetDir(dropped)+"/") {
				want = append(want, key)
			}
		}
		if len(want) < 4 {
			t.Fatalf("stale keys %q", want)
		}
		slices.Sort(want)
		s.SetRemote(base)
		wakes := 0
		s.SetOnQueued(func() { wakes++ })
		var forgotten []string
		s.SetOnForgotten(func(_ int64, pid string) { forgotten = append(forgotten, pid) })

		// A failing lookup of the presets leaves everything.
		captureLogs(t)
		if err := s.PurgeCache(ctx, func(context.Context, int64) (map[string]theme.Preset, error) { return nil, errDown }); err != nil {
			t.Fatal(err)
		}
		wantQueued(t, b)

		if err := s.PurgeCache(ctx, sitePresetsOf(presets)); err != nil {
			t.Fatal(err)
		}
		wantQueued(t, b, want...)
		if wakes != 1 || !slices.Equal(forgotten, []string{it.PID, other.PID}) {
			t.Errorf("%d wakes, want 1; announced %q, want both files once", wakes, forgotten)
		}
		if n := countVariants(t, b, it); n != len(recordedOf(t, s, it)) || n == 0 || countVariants(t, b, other) != 0 {
			t.Errorf("%d rows, %d of the other file", n, countVariants(t, b, other))
		}
		for name := range recordedOf(t, s, it) {
			if strings.HasPrefix(name, presetDir(dropped)+"/") || strings.Contains(name, "00000000") {
				t.Errorf("%s still recorded", name)
			}
		}
		wantDrain(t, s, 0)
		for _, key := range recordedOf(t, s, it) {
			wantObject(t, mem, key, true)
		}

		wantLocal := maps.Clone(thumbOnly)
		if base == "" { // the core serves it: it stays
			wantLocal[v.name()] = local[v.name()]
		}
		if got := localFiles(t, s, it); !maps.Equal(got, wantLocal) {
			t.Errorf("base %q: local files %q, want %q", base, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(wantLocal)))
		}
		// Nothing left to do, nothing to announce.
		if err := s.PurgeCache(ctx, sitePresetsOf(presets)); err != nil || wakes != 1 || len(forgotten) != 2 {
			t.Errorf("again: %v, %d wakes, %d announced", err, wakes, len(forgotten))
		}
	}
}

// Local storage does not touch the table or the queue.
func TestPurgeRecordedLocal(t *testing.T) {
	s, b, mem := remoteVariantStore(t)
	it := photoItem(t, s)
	addVariant(t, b, mem, it, "p/400.00000000.webp")
	s.remote, s.publicBase = false, ""
	if err := s.PurgeCache(context.Background(), sitePresetsOf(cardPresets(t))); err != nil {
		t.Fatal(err)
	}
	if n := countVariants(t, b, it); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
	wantQueued(t, b)
}

// A focal point moved back, between the purge's look and its transaction, makes the old variants current again.
func TestPurgeRecordedRechecks(t *testing.T) {
	ctx := context.Background()
	s, b, _ := remoteVariantStore(t)
	it := photoItem(t, s)
	presets := map[string]theme.Preset{"card": preset(t, "fit 400x webp q75")}
	local := built(t, s, it, presets)
	uploadAll(t, s, it, presets, len(local))
	seen := it
	seen.FocalX = 0.9 // as read while it was moved
	if n, err := s.purgeFileRecorded(ctx, seen, sitePresetsOf(presets)); n != 0 || err != nil {
		t.Errorf("purged %d, %v", n, err)
	}
	if n := countVariants(t, b, it); n != len(local) {
		t.Errorf("%d rows, want %d", n, len(local))
	}
	wantQueued(t, b)

	// So does a theme switched while the presets were looked at.
	looks := 0
	if err := s.PurgeCache(ctx, func(context.Context, int64) (map[string]theme.Preset, error) {
		if looks++; looks == 1 {
			return map[string]theme.Preset{"other": preset(t, "fit 300x webp")}, nil
		}
		return presets, nil
	}); err != nil || looks < 2 || countVariants(t, b, it) != len(local) {
		t.Errorf("theme switched: %v, %d looks, %d rows", err, looks, countVariants(t, b, it))
	}
	// The second look may fail.
	captureLogs(t)
	looks = 0
	if err := s.PurgeCache(ctx, func(context.Context, int64) (map[string]theme.Preset, error) {
		if looks++; looks == 1 {
			return nil, nil
		}
		return nil, errDown
	}); err != nil || countVariants(t, b, it) != len(local) {
		t.Errorf("presets fail: %v, %d rows", err, countVariants(t, b, it))
	}
	wantQueued(t, b)
}

// A preset directory that cannot be read is not one with nothing built; the scan goes on past it.
func TestUnreadableDir(t *testing.T) {
	ctx := context.Background()
	s, _, _ := remoteVariantStore(t)
	p := preset(t, "fit 400x webp q75")
	presets := map[string]theme.Preset{"card": p}
	bad := mustUpload(t, s, "bad.png", pngOf(t, 900, 700, color.White))
	if err := writeAtomic(filepath.Join(s.cacheDir, bad.PID, presetDir(p)), []byte("x")); err != nil { // a file in its place
		t.Fatal(err)
	}
	if n, err := s.UploadVariants(ctx, 1, bad.PID, presets); n != 0 || !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("UploadVariants = %d, %v", n, err)
	}
	if !s.NeedsUpload(ctx, 1, bad.PID, presets) {
		t.Error("NeedsUpload = false")
	}
	var good []string
	for _, w := range []int{800, 810, 820, 830, 840, 850} { // some sort after the bad one
		it := mustUpload(t, s, "good.png", pngOf(t, w, 700, color.White))
		built(t, s, it, presets)
		good = append(good, it.PID)
	}
	slices.Sort(good)
	var got []string
	err := s.ScanUploads(ctx, sitePresetsOf(presets), func(_ int64, pid string) error { got = append(got, pid); return nil })
	if !errors.Is(err, syscall.ENOTDIR) || !slices.Equal(got, good) {
		t.Errorf("scan = %q, %v, want %q and the error", got, err, good)
	}
}

// A panic outside the build (the driver, a callback) fails the request, not the server; the next request is served.
func TestServePanicIsContained(t *testing.T) {
	captureLogs(t)
	s, _, mem := remoteVariantStore(t)
	it := photoItem(t, s)
	p := preset(t, "fit 400x webp q75")
	presets := map[string]theme.Preset{"card": p}
	local := built(t, s, it, presets)
	uploadAll(t, s, it, presets, len(local))
	mem.Fail = func(op, _ string) error { panic("driver blew up") }
	if rec := getVariant(s, it, "card", p, 400); rec.Code != http.StatusInternalServerError {
		t.Errorf("driver panics: %d", rec.Code)
	}
	mem.Fail = nil
	if rec := getVariant(s, it, "card", p, 400); rec.Code != http.StatusOK {
		t.Errorf("after it: %d", rec.Code)
	}

	other := mustUpload(t, s, "b.png", pngOf(t, 900, 700, color.White))
	s.SetOnBuilt(func(int64, string) { panic("callback blew up") })
	if rec := getVariant(s, other, "card", p, 400); rec.Code != http.StatusInternalServerError {
		t.Errorf("callback panics: %d", rec.Code)
	}
	if rec := getVariant(s, other, "card", p, 400); rec.Code != http.StatusOK {
		t.Errorf("after it: %d", rec.Code)
	}
}

func TestNeedsUpload(t *testing.T) {
	ctx := context.Background()
	s, b, _ := remoteVariantStore(t)
	it := photoItem(t, s)
	presets := cardPresets(t)
	want := func(what string, want bool) {
		t.Helper()
		if got := s.NeedsUpload(ctx, 1, it.PID, presets); got != want {
			t.Errorf("%s: %t", what, got)
		}
	}
	want("nothing built", false)
	local := built(t, s, it, presets)
	want("built", true)
	s.SetRemote("")
	want("no public URL", false)
	s.SetRemote(testBase)
	if _, err := b.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	want("trashed", false)
	if _, err := b.Exec(`UPDATE core_media SET trashed_at = NULL WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	uploadAll(t, s, it, presets, len(local)-1)
	want("uploaded", false)
	if s.NeedsUpload(ctx, 1, "000000000000", presets) {
		t.Error("unknown file")
	}
}

func TestScanUploads(t *testing.T) {
	ctx := context.Background()
	s, _, _ := remoteVariantStore(t)
	presets := cardPresets(t)
	write := func(parts ...string) {
		t.Helper()
		if err := writeAtomic(filepath.Join(append([]string{s.cacheDir}, parts...)...), []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	body := func(w int) []byte { return pngOf(t, w, 700, color.White) }
	waiting := mustUpload(t, s, "a.png", body(1000))
	built(t, s, waiting, presets)
	icon := mustUpload(t, s, "icon.png", body(990))
	if _, err := s.Variant(ctx, icon, presets["icon-32"], 32); err != nil {
		t.Fatal(err)
	}
	done := mustUpload(t, s, "b.png", body(980))
	uploadAll(t, s, done, presets, len(built(t, s, done, presets))-1)
	// A copy fetched back, as after a crash between the row and the file's removal.
	getVariant(s, done, "card", presets["card"], 400)
	thumb := mustUpload(t, s, "c.png", body(970))
	s.ServeThumb(httptest.NewRecorder(), httptest.NewRequest("GET", "/thumb", nil), thumb, nil)
	stale := mustUpload(t, s, "d.png", body(960))
	card := presetDir(presets["card"])
	write(stale.PID, card, "400.00000000.webp")
	write(stale.PID, card, ".tmp-1")
	write(stale.PID, "deadbeef", "400.00000000.webp")
	write(stale.PID, markFailed)
	write(stale.PID, markBuilding)
	write("0123456789ab", card, "400.00000000.webp")
	write("other", card, "400.00000000.webp")
	write("file")
	trashed := mustUpload(t, s, "e.png", body(950))
	built(t, s, trashed, presets)
	if _, err := s.db.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, trashed.ID); err != nil {
		t.Fatal(err)
	}

	var holds atomic.Int32
	s.slotHook = func() func() { holds.Add(1); return func() {} }
	var got []string
	if err := s.ScanUploads(ctx, sitePresetsOf(presets), func(siteID int64, pid string) error {
		if siteID != 1 {
			t.Errorf("site %d", siteID)
		}
		got = append(got, pid)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{waiting.PID, icon.PID}
	slices.Sort(want)
	if !slices.Equal(got, want) || holds.Load() != 0 {
		t.Errorf("scan = %q, want %q; %d slot holds", got, want, holds.Load())
	}
	if err := s.ScanUploads(ctx, sitePresetsOf(presets), func(int64, string) error { return errDown }); !errors.Is(err, errDown) {
		t.Errorf("an error of each: %v", err)
	}
	s.SetCacheDir(filepath.Join(t.TempDir(), "none"))
	if err := s.ScanUploads(ctx, sitePresetsOf(presets), func(int64, string) error { t.Error("listed"); return nil }); err != nil {
		t.Errorf("no cache dir yet: %v", err)
	}
}

// brokenReader fails in the middle of an original.
type brokenReader struct {
	io.ReadSeekCloser
	left int
}

func (r *brokenReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, errDown
	}
	n, err := r.ReadSeekCloser.Read(p[:min(len(p), r.left)])
	r.left -= n
	return n, err
}

// breakingDriver opens objects whose reading fails.
type breakingDriver struct {
	storage.Driver
	after int
}

func (d breakingDriver) Open(ctx context.Context, key string) (io.ReadSeekCloser, error) {
	f, err := d.Driver.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	return &brokenReader{ReadSeekCloser: f, left: d.after}, nil
}

// With storage s3 only an image that cannot be decoded or encoded is given up on: not one the storage did not give, and
// not one that was trashed or replaced while it was built. With storage local every failed build is marked, without an
// error.
func TestBuildFailureNotMarked(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	p := preset(t, "fit 400x webp q75")
	presets := map[string]theme.Preset{"card": p}
	change := func(what func(t *testing.T, s *Store, it Item)) func(t *testing.T, s *Store, it Item, mem *storage.Memory) {
		return func(t *testing.T, s *Store, it Item, _ *storage.Memory) {
			s.encodeHook = func() func() {
				what(t, s, it)
				panic("encoder blew up")
			}
		}
	}
	for name, c := range map[string]struct {
		set     func(t *testing.T, s *Store, it Item, mem *storage.Memory)
		wantErr error // nil: BuildVariants returns none
	}{
		"bucket down": {func(_ *testing.T, _ *Store, _ Item, mem *storage.Memory) { mem.Fail = failing("open") }, errDown},
		"read fails at once": {func(_ *testing.T, s *Store, _ Item, mem *storage.Memory) {
			s.drv = breakingDriver{Driver: mem, after: 0}
		}, errDown},
		"read fails half way": {func(_ *testing.T, s *Store, it Item, mem *storage.Memory) {
			s.drv = breakingDriver{Driver: mem, after: int(it.Size / 2)}
		}, errDown},
		"original missing": {func(t *testing.T, _ *Store, it Item, mem *storage.Memory) {
			if err := mem.Delete(ctx, it.StorageKey); err != nil {
				t.Fatal(err)
			}
		}, nil},
		"cannot be kept": {func(t *testing.T, s *Store, it Item, _ *storage.Memory) {
			// A file where the directory of the variants goes.
			if err := writeAtomic(filepath.Join(s.cacheDir, it.PID, presetDir(p)), []byte("x")); err != nil {
				t.Fatal(err)
			}
		}, syscall.ENOTDIR},
		"trashed": {change(func(t *testing.T, s *Store, it Item) {
			if _, _, err := s.Trash(ctx, 1, it.PID); err != nil {
				t.Error(err)
			}
		}), nil},
		"replaced": {change(func(t *testing.T, s *Store, it Item) {
			if _, err := s.db.Exec(`UPDATE core_media SET sha256 = 'other' WHERE id = ?`, it.ID); err != nil {
				t.Error(err)
			}
		}), nil},
		"gone": {change(func(t *testing.T, s *Store, it Item) {
			if _, err := s.db.Exec(`DELETE FROM core_media WHERE id = ?`, it.ID); err != nil {
				t.Error(err)
			}
		}), nil},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, mem := remoteVariantStore(t)
			it := photoItem(t, s)
			c.set(t, s, it, mem)
			err := s.BuildVariants(ctx, 1, it.PID, presets)
			if !errors.Is(err, c.wantErr) {
				t.Errorf("BuildVariants = %v, want %v", err, c.wantErr)
			}
			if s.markedFailed(it) {
				t.Error("marked failed")
			}

			l, _, lmem := remoteVariantStore(t)
			l.remote, l.publicBase = false, ""
			lit := photoItem(t, l)
			c.set(t, l, lit, lmem)
			if err := l.BuildVariants(ctx, 1, lit.PID, presets); err != nil || !l.markedFailed(lit) {
				t.Errorf("storage local: %v, marked %t, want no error and the mark", err, l.markedFailed(lit))
			}
			if fileExists(filepath.Join(s.cacheDir, it.PID, markBuilding)) {
				t.Error("building marker left")
			}
		})
	}

	// The image itself.
	s, _, mem := remoteVariantStore(t)
	it := photoItem(t, s)
	if err := mem.Put(ctx, it.StorageKey, strings.NewReader("no png"), 6, storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.BuildVariants(ctx, 1, it.PID, presets); err != nil || !s.markedFailed(it) {
		t.Errorf("broken image: %v, marked %t", err, s.markedFailed(it))
	}
	// A large WebP is read to see whether it may be decoded: a read that fails there does not make it one that may not.
	heavy := heavyStored(t, s)
	s.drv = breakingDriver{Driver: mem, after: 16}
	if err := s.BuildVariants(ctx, 1, heavy.PID, presets); !errors.Is(err, errDown) || s.markedFailed(heavy) {
		t.Errorf("webp read fails: %v, marked %t", err, s.markedFailed(heavy))
	}
}
