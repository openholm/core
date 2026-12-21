package media

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gen2brain/webp"

	"openholm.com/core/theme"
)

// variantStore is a Store over a temp DB that keeps variants in a temp dir.
func variantStore(t *testing.T) *Store {
	t.Helper()
	s, _, _ := newStore(t)
	s.tmpDir = t.TempDir()
	s.SetCacheDir(t.TempDir())
	return s
}

// quiet sends the logs to nowhere for the test's lifetime.
func quiet(t *testing.T) {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
}

func preset(t *testing.T, spec string) theme.Preset {
	t.Helper()
	p, err := theme.ParsePreset(spec)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// encodePNG encodes m.
func encodePNG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// mustUpload uploads body to site 1.
func mustUpload(t *testing.T, s *Store, name string, body []byte) Item {
	t.Helper()
	it, err := upload(s, name, body)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// readVariant decodes the variant file at key.
func readVariant(t *testing.T, s *Store, key string) image.Image {
	t.Helper()
	f, err := os.Open(filepath.Join(s.cacheDir, filepath.FromSlash(key)))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := decodeWebP(f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFillKeepsFocal(t *testing.T) {
	s := variantStore(t)
	ctx := context.Background()
	// 2000x1000, blue with a red right edge (x ≥ 1800).
	m := image.NewNRGBA(image.Rect(0, 0, 2000, 1000))
	for y := range 1000 {
		for x := range 2000 {
			c := color.NRGBA{0, 0, 255, 255}
			if x >= 1800 {
				c = color.NRGBA{255, 0, 0, 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	it := mustUpload(t, s, "edge.png", encodePNG(t, m))
	p := preset(t, "fill 500x500 webp q80")

	hasRed := func(it Item) bool {
		key, err := s.Variant(ctx, it, p, 500)
		if err != nil {
			t.Fatal(err)
		}
		v := readVariant(t, s, key)
		if b := v.Bounds(); b.Dx() != 500 || b.Dy() != 500 {
			t.Fatalf("variant is %v, want 500x500", b)
		}
		return isRed(v.At(495, 250))
	}
	if hasRed(it) {
		t.Fatal("centred focal point: the crop reaches the red edge")
	}
	if _, err := s.db.Exec(`UPDATE core_media SET focal_x = 0.9, focal_y = 0.5 WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	moved, err := s.Get(ctx, 1, it.PID)
	if err != nil {
		t.Fatal(err)
	}
	if moved.VariantURL("x", p, 500) == it.VariantURL("x", p, 500) {
		t.Error("a new focal point keeps the variant URL")
	}
	if !hasRed(moved) {
		t.Error("focal point (0.9, 0.5): the crop misses the red edge")
	}
	// The variant of the old focal point is gone: one file per size.
	ents, _ := os.ReadDir(filepath.Join(s.cacheDir, it.PID, presetDir(p)))
	if len(ents) != 1 {
		t.Errorf("files of the size: %v, want one", ents)
	}
}

// photo is a w×h image of noise, which compresses poorly.
func photo(w, h int, seed uint64) *image.NRGBA {
	r := rand.New(rand.NewPCG(seed, 1))
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = uint8(r.IntN(256))
		if i%4 == 3 {
			m.Pix[i] = 255
		}
	}
	return m
}

// countEncodes counts the variant encodes running at once, each held for a moment.
func countEncodes(s *Store) (total, peak *atomic.Int32) {
	total, peak = new(atomic.Int32), new(atomic.Int32)
	var cur atomic.Int32
	s.encodeHook = func() func() {
		n := cur.Add(1)
		total.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		return func() { cur.Add(-1) }
	}
	return total, peak
}

func TestOneEncodeAtATime(t *testing.T) {
	s := variantStore(t)
	it := mustUpload(t, s, "a.png", pngOf(t, 1600, 1200, color.NRGBA{10, 120, 200, 255}))
	p := preset(t, "fit 800x webp")
	total, peak := countEncodes(s)
	// Every hold of the slot, the upload's included, is counted too.
	var holding, holds, holdPeak atomic.Int32
	s.slotHook = func() func() {
		n := holding.Add(1)
		holds.Add(1)
		for {
			p := holdPeak.Load()
			if n <= p || holdPeak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		return func() { holding.Add(-1) }
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for _, size := range []int{400, 800, 1200, 1600} {
		wg.Go(func() {
			_, err := s.Variant(context.Background(), it, p, size)
			errs <- err
		})
	}
	// An upload meanwhile shares the slot.
	other := pngOf(t, 300, 200, color.Black)
	wg.Go(func() {
		_, err := upload(s, "b.png", other)
		errs <- err
	})
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if total.Load() != 4 || peak.Load() != 1 {
		t.Fatalf("encodes %d, at once %d; want 4, 1", total.Load(), peak.Load())
	}
	if holds.Load() != 5 || holdPeak.Load() != 1 {
		t.Fatalf("slot holds %d (4 variants + 1 upload), at once %d; want 5, 1", holds.Load(), holdPeak.Load())
	}
}

func TestOnDemandBurstEncodesOnce(t *testing.T) {
	s := variantStore(t)
	it := mustUpload(t, s, "a.png", pngOf(t, 1600, 1200, color.NRGBA{10, 120, 200, 255}))
	p := preset(t, "fit 800x webp")
	total, _ := countEncodes(s)
	var wg sync.WaitGroup
	keys := make([]string, 8)
	for i := range keys {
		wg.Go(func() {
			k, err := s.Variant(context.Background(), it, p, 800)
			if err != nil {
				t.Error(err)
			}
			keys[i] = k
		})
	}
	wg.Wait()
	if total.Load() != 1 {
		t.Fatalf("encodes = %d, want 1", total.Load())
	}
	for _, k := range keys {
		if k != keys[0] || k == "" {
			t.Fatalf("keys %v", keys)
		}
	}
	// Sizes the preset does not offer, and files without variants, are refused.
	if _, err := s.Variant(context.Background(), it, p, 801); err != ErrNoVariant {
		t.Errorf("size 801: %v, want ErrNoVariant", err)
	}
	svg, err := upload(s, "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Variant(context.Background(), svg, p, 10); err != ErrNoVariant {
		t.Errorf("svg: %v, want ErrNoVariant", err)
	}
}

func TestLargerThanOriginalFallsBack(t *testing.T) {
	s := variantStore(t)
	ctx := context.Background()
	// A WebP original at quality 1: re-encoding it at q100 gives more bytes.
	var b bytes.Buffer
	if err := webp.Encode(&b, photo(300, 200, 1), webp.Options{Quality: 1}); err != nil {
		t.Fatal(err)
	}
	it := mustUpload(t, s, "tiny.webp", b.Bytes())
	key, err := s.Variant(ctx, it, preset(t, "fit 300x webp q100"), 300)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(s.cacheDir, key))
	if err != nil {
		t.Fatal(err)
	}
	rc, _ := s.Open(ctx, it)
	var orig bytes.Buffer
	orig.ReadFrom(rc)
	rc.Close()
	if !bytes.Equal(got, orig.Bytes()) {
		t.Fatalf("variant is %d bytes, the original %d: want the original's bytes", len(got), orig.Len())
	}

	// Another format family is not compared: a PNG original still gets its WebP.
	pngIt := mustUpload(t, s, "flat.png", pngOf(t, 300, 200, color.White))
	key, err = s.Variant(ctx, pngIt, preset(t, "fit 300x webp q100"), 300)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(s.cacheDir, key)); !bytes.HasPrefix(got, []byte("RIFF")) {
		t.Errorf("png original: variant starts %q, want a WebP", got[:min(4, len(got))])
	}

	// A fill crop keeps its aspect even when it has more bytes than the original.
	fill := preset(t, "fill 200x200 webp q100")
	key, err = s.Variant(ctx, it, fill, 200)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(filepath.Join(s.cacheDir, key))
	if bytes.Equal(got, orig.Bytes()) || len(got) <= orig.Len() {
		t.Fatalf("fill variant is %d bytes (original %d): want the encoded crop", len(got), orig.Len())
	}
	if m := readVariant(t, s, key); m.Bounds().Dx() != 200 || m.Bounds().Dy() != 200 {
		t.Errorf("fill variant %v, want 200x200", m.Bounds())
	}
	// A fill whose crop is the whole image (same aspect) still falls back.
	key, err = s.Variant(ctx, it, preset(t, "fill 300x200 webp q100"), 300)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(s.cacheDir, key)); !bytes.Equal(got, orig.Bytes()) {
		t.Error("uncropped fill: want the original's bytes")
	}
}

func TestBuildPanicIsContained(t *testing.T) {
	quiet(t)
	s := variantStore(t)
	it := mustUpload(t, s, "a.png", pngOf(t, 800, 600, color.White))
	next := mustUpload(t, s, "b.png", pngOf(t, 700, 600, color.Black))
	var panicked atomic.Bool
	s.encodeHook = func() func() {
		if panicked.CompareAndSwap(false, true) {
			panic("encoder blew up")
		}
		return func() {}
	}
	p := preset(t, "fit 400x webp")
	presets := map[string]theme.Preset{"card": p}
	file := filepath.Base(it.VariantURL("card", p, 400))
	serve := func() int {
		rec := httptest.NewRecorder()
		s.ServeVariant(rec, httptest.NewRequest("GET", "/x", nil), 1, it.PID, "card", file, presets)
		return rec.Code
	}
	if code := serve(); code != http.StatusInternalServerError {
		t.Fatalf("panicking build = %d, want 500", code)
	}
	// The slot and the flight were given back: the next request builds it.
	if code := serve(); code != http.StatusOK {
		t.Fatalf("after the panic = %d, want 200", code)
	}

	// In the background a build that panics marks its file failed (a scan skips it); the next file builds.
	panicked.Store(false)
	ctx := context.Background()
	if err := s.BuildVariants(ctx, 1, next.PID, presets); err != nil {
		t.Fatal(err)
	}
	if !panicked.Load() || !s.markedFailed(next) {
		t.Fatalf("panicked %v, marked failed %v: want both", panicked.Load(), s.markedFailed(next))
	}
	if err := s.BuildVariants(ctx, 1, it.PID, presets); err != nil {
		t.Fatal(err)
	}
	if n := len(lacking(t, s, it, presets)); n != 0 {
		t.Errorf("%d variants missing after the build", n)
	}
	if got := scanned(t, s, presets); len(got) != 0 {
		t.Errorf("scan lists %v, want none", got)
	}
}

// lacking is what missing lists.
func lacking(t *testing.T, s *Store, it Item, presets map[string]theme.Preset) []variant {
	t.Helper()
	todo, err := s.missing(context.Background(), it, presets)
	if err != nil {
		t.Fatal(err)
	}
	return todo
}

// scanned is what ScanVariants lists, by pid.
func scanned(t *testing.T, s *Store, presets map[string]theme.Preset) []string {
	t.Helper()
	var out []string
	err := s.ScanVariants(context.Background(), func(context.Context, int64) map[string]theme.Preset { return presets },
		func(siteID int64, pid string) error {
			if siteID != 1 {
				t.Errorf("site %d", siteID)
			}
			out = append(out, pid)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRotatedLargeWebPRefused(t *testing.T) {
	s, _ := tempStore(t)
	// Just over VariantMaxPixels with an EXIF turn: the re-encode would not fit the memory budget.
	big := extendedWebP(t, cornerImage(1733, 1732), 1733, 1732, exifTIFF(6, false))
	if _, err := upload(s, "big.webp", big); err != ErrTurnTooLarge {
		t.Fatalf("rotated 3 MP+ WebP: %v, want ErrTurnTooLarge", err)
	}
	if want := "media: a WebP image that needs turning upright can be at most 3 megapixels"; ErrTurnTooLarge.Error() != want {
		t.Errorf("ErrTurnTooLarge = %q, want %q", ErrTurnTooLarge, want)
	}
	// Upright, the same size is kept (no re-encode).
	if _, err := upload(s, "big.webp", extendedWebP(t, cornerImage(1733, 1732), 1733, 1732, exifTIFF(1, false))); err != nil {
		t.Fatalf("upright: %v", err)
	}
}

func TestBackgroundBuildsPrimarySizes(t *testing.T) {
	s := variantStore(t)
	it := mustUpload(t, s, "a.png", pngOf(t, 3000, 2000, color.White))
	small := mustUpload(t, s, "b.png", pngOf(t, 400, 300, color.White))
	builtin := theme.BuiltinPresets()
	presets := map[string]theme.Preset{AdminThumb: builtin[AdminThumb], Social: builtin[Social], "card": preset(t, "fit 600x webp")}
	sizes := func(it Item) map[string][]int {
		out := map[string][]int{}
		for _, v := range lacking(t, s, it, presets) {
			out[v.p.String()] = append(out[v.p.String()], v.size)
		}
		return out
	}
	want := map[string][]int{"fit 480x webp q75": {480}, "fill 1200x630 jpeg q85": {1200}, "fit 600x webp q80": {300, 600, 900, 1200}}
	if got := sizes(it); !reflect.DeepEqual(got, want) {
		t.Errorf("3000x2000: %v, want %v", got, want)
	}
	want = map[string][]int{"fit 480x webp q75": {240}, "fill 1200x630 jpeg q85": {400}, "fit 600x webp q80": {300}}
	if got := sizes(small); !reflect.DeepEqual(got, want) {
		t.Errorf("400x300: %v, want %v", got, want)
	}
}

// The scan lists the live images that lack a variant (after a restart or a CLI import), not the trashed ones, the
// complete ones or the ones a build gave up on.
func TestScanListsMissing(t *testing.T) {
	s := variantStore(t)
	it := mustUpload(t, s, "a.png", pngOf(t, 1000, 500, color.NRGBA{200, 10, 10, 255}))
	trashed := mustUpload(t, s, "b.png", pngOf(t, 900, 500, color.Black))
	if _, err := s.db.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, trashed.ID); err != nil {
		t.Fatal(err)
	}
	done := mustUpload(t, s, "c.png", pngOf(t, 800, 600, color.White))
	failed := mustUpload(t, s, "d.png", pngOf(t, 700, 600, color.White))
	presets := map[string]theme.Preset{"card": preset(t, "fit 400x webp q75"), "cover": preset(t, "fill 300x200 webp")}
	if n := len(lacking(t, s, it, presets)); n != 8 {
		t.Fatalf("missing before = %d, want 8", n)
	}
	ctx := context.Background()
	if err := s.BuildVariants(ctx, 1, done.PID, presets); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(s.cacheDir, failed.PID), 0o755)
	s.markFailed(failed)
	if got := scanned(t, s, presets); !reflect.DeepEqual(got, []string{it.PID}) {
		t.Errorf("scan = %v, want [%s]", got, it.PID)
	}
	if _, err := os.Stat(filepath.Join(s.cacheDir, trashed.PID)); err == nil {
		t.Error("the trashed file got variants")
	}

	// A file a build gave up on is not decoded in the background again, also when an edit names it (it may
	// have killed the process); a request still builds the variant it asks for, a replace tries again.
	before := len(lacking(t, s, failed, presets))
	var holds atomic.Int32
	s.slotHook = func() func() { holds.Add(1); return func() {} }
	if err := s.BuildVariants(ctx, 1, failed.PID, presets); err != nil {
		t.Fatal(err)
	}
	s.slotHook = nil
	if n := len(lacking(t, s, failed, presets)); before == 0 || n != before || holds.Load() != 0 {
		t.Errorf("failed file: %d missing after its build (want %d), %d slot holds (want 0)", n, before, holds.Load())
	}
	// A trashed or unknown file is no error.
	for _, pid := range []string{trashed.PID, "000000000000"} {
		if err := s.BuildVariants(ctx, 1, pid, presets); err != nil {
			t.Errorf("%s: %v", pid, err)
		}
	}
}

func TestThumbIsVariant(t *testing.T) {
	s := variantStore(t)
	it := mustUpload(t, s, "a.png", pngOf(t, 1000, 800, color.NRGBA{0, 200, 0, 255}))
	rec := httptest.NewRecorder()
	s.ServeThumb(rec, httptest.NewRequest("GET", "/thumb", nil), it, http.Header{"Cache-Control": {"private, no-cache"}})
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/webp" || rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("thumb = %d %v", rec.Code, rec.Header())
	}
	m, err := decodeWebP(rec.Body)
	if err != nil || m.Bounds().Dx() != 480 || m.Bounds().Dy() != 384 {
		t.Fatalf("thumb %v %v, want 480x384", m.Bounds(), err)
	}
	etag := rec.Header().Get("ETag")
	req := httptest.NewRequest("GET", "/thumb", nil)
	req.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	s.ServeThumb(rec, req, it, http.Header{"Cache-Control": {"private, no-cache"}})
	if rec.Code != http.StatusNotModified {
		t.Errorf("revalidation = %d, want 304", rec.Code)
	}
}

func TestResampleTransformMatchesScale(t *testing.T) {
	m := photo(400, 300, 2)
	scaled := resample(m, m.Bounds(), 150, 110)
	old := scaleTmpBudget
	scaleTmpBudget = 0
	defer func() { scaleTmpBudget = old }()
	transformed := resample(m, m.Bounds(), 150, 110)
	var diff, n float64
	for i := range scaled.Pix {
		d := float64(scaled.Pix[i]) - float64(transformed.Pix[i])
		diff += d * d
		n++
	}
	if rms := diff / n; rms > 4 {
		t.Errorf("mean squared difference %.2f between Scale and Transform", rms)
	}
}
