package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/text/unicode/norm"

	"openholm.com/core/db"
	"openholm.com/core/media/storage"
)

// pngOf encodes a w×h image filled with c.
func pngOf(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pngChunk is one PNG chunk with its length and CRC.
func pngChunk(typ string, data []byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(len(data)))
	b.WriteString(typ)
	b.Write(data)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	return b.Bytes()
}

// tempStore is newStore with the upload temp dir inside the test's temp dir.
func tempStore(t *testing.T) (*Store, string) {
	t.Helper()
	s, _, _ := newStore(t)
	s.tmpDir = t.TempDir()
	return s, s.tmpDir
}

// noTemp fails when an upload left a temp file behind.
func noTemp(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) > 0 {
		t.Errorf("temp files left: %v", ents)
	}
}

func upload(s *Store, name string, body []byte) (Item, error) {
	return s.Upload(context.Background(), UploadInput{SiteID: 1, Name: name, Body: bytes.NewReader(body), By: 0})
}

func countRows(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM core_media`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A small PNG that declares 20000×20000 pixels is refused from its header: nothing near the 1.6 GB its
// pixels would take is ever allocated (Review Focus #1).
func TestUploadRefusesOverPixelCap(t *testing.T) {
	s, tmp := tempStore(t)
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:], 20000)
	binary.BigEndian.PutUint32(ihdr[4:], 20000)
	ihdr[8], ihdr[9] = 8, 2 // 8-bit RGB
	junk := make([]byte, 300<<10)
	rand.Read(junk)
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	b.Write(pngChunk("IHDR", ihdr[:]))
	b.Write(pngChunk("IDAT", junk))
	b.Write(pngChunk("IEND", nil))

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := upload(s, "bomb.png", b.Bytes())
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrTooManyPixels) {
		t.Fatalf("err = %v, want ErrTooManyPixels", err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 50<<20 {
		t.Errorf("allocated %d MB refusing the file", alloc>>20)
	}
	if n := countRows(t, s); n != 0 {
		t.Errorf("rows = %d", n)
	}
	noTemp(t, tmp)
}

// zeros reads n zero bytes.
type zeros struct{ n int64 }

func (z *zeros) Read(p []byte) (int, error) {
	if z.n <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > z.n {
		p = p[:z.n]
	}
	clear(p)
	z.n -= int64(len(p))
	return len(p), nil
}

func TestUploadRefusesOverSize(t *testing.T) {
	s, tmp := tempStore(t)
	ctx := context.Background()
	_, err := s.Upload(ctx, UploadInput{SiteID: 1, Name: "big.png", Body: &zeros{MaxSize + 1}})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("32 MB + 1: err = %v, want ErrTooLarge", err)
	}
	// Exactly 32 MB passes the size check; zeros are no known type.
	_, err = s.Upload(ctx, UploadInput{SiteID: 1, Name: "big.png", Body: &zeros{MaxSize}})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("32 MB: err = %v, want ErrUnsupported", err)
	}
	noTemp(t, tmp)
}

// Two uploads of the same bytes at once end as one row; the other gets the duplicate answer naming it
// (Review Focus #2). "Upload copy" then keeps a second file on purpose.
func TestConcurrentDuplicateUpload(t *testing.T) {
	s, tmp := tempStore(t)
	body := pngOf(t, 8, 8, color.NRGBA{200, 10, 10, 255})
	var wg sync.WaitGroup
	start := make(chan struct{})
	items := make([]Item, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			items[i], errs[i] = upload(s, "same.png", body)
		}()
	}
	close(start)
	wg.Wait()

	var won Item
	var dup *DuplicateError
	nWon, nDup := 0, 0
	for i, err := range errs {
		switch {
		case err == nil:
			won, nWon = items[i], nWon+1
		case errors.As(err, &dup):
			nDup++
		default:
			t.Fatalf("upload %d: %v", i, err)
		}
	}
	if nWon != 1 || nDup != 1 {
		t.Fatalf("won %d, duplicates %d; want 1 and 1", nWon, nDup)
	}
	if dup.Existing.PID != won.PID || !errors.Is(dup, ErrDuplicate) {
		t.Errorf("duplicate names %q, want %q", dup.Existing.PID, won.PID)
	}
	if n := countRows(t, s); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}

	cp, err := s.Upload(context.Background(), UploadInput{SiteID: 1, Name: "same.png", Body: bytes.NewReader(body), Copy: true})
	if err != nil {
		t.Fatalf("upload copy: %v", err)
	}
	if cp.CopyN != 1 || cp.PID == won.PID || cp.SHA256 != won.SHA256 {
		t.Errorf("copy = %+v", cp)
	}
	// A plain upload still answers the duplicate.
	if _, err := upload(s, "same.png", body); !errors.As(err, &dup) {
		t.Errorf("third upload = %v, want a duplicate", err)
	}
	noTemp(t, tmp)
}

// Odd names stay readable in the admin; the URL and the storage key use the safe form (Review Focus #3).
func TestUploadKeepsDisplayName(t *testing.T) {
	s, tmp := tempStore(t)
	nfd := norm.NFD.String("Йод й.png")
	rlo := string(rune(0x202e)) // right-to-left override, a spoofing trick
	for i, c := range []struct{ name, want, url string }{
		{"Знімок екрана 2026-11-17 о 12.14.png", "Знімок екрана 2026-11-17 о 12.14.png", "Знімок-екрана-2026-11-17-о-12.14.png"},
		{"../../x.png", "../../x.png", "x.png"},
		{`a"b.png`, `a"b.png`, "ab.png"},
		{nfd, "Йод й.png", "Йод-й.png"},
		{" \tlogo" + rlo + ".png\x00 ", "logo.png", "logo.png"},
		{"", "file", "file"},
	} {
		body := pngOf(t, 4, 4, color.NRGBA{uint8(i * 30), 0, 0, 255})
		it, err := upload(s, c.name, body)
		if err != nil {
			t.Fatalf("%q: %v", c.name, err)
		}
		got, err := s.Get(context.Background(), 1, it.PID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != c.want || got.FileName() != c.url {
			t.Errorf("%q: name %q url name %q, want %q %q", c.name, got.Name, got.FileName(), c.want, c.url)
		}
		if !strings.HasSuffix(got.StorageKey, "/"+got.PID+"-"+c.url) {
			t.Errorf("%q: key %q", c.name, got.StorageKey)
		}
	}
	noTemp(t, tmp)
}

// An upload is measured: kind, type, size, dimensions and the dominant colour.
func TestUploadMeasuresImage(t *testing.T) {
	s, _ := tempStore(t)
	body := pngOf(t, 30, 20, color.NRGBA{0x20, 0x40, 0x80, 0xff})
	it, err := upload(s, "blue.png", body)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(context.Background(), 1, it.PID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != KindImage || got.MIME != "image/png" || got.Width != 30 || got.Height != 20 || got.Color != "#204080" {
		t.Errorf("item = %+v", got)
	}
	if got.Size != int64(len(body)) || got.SHA256 == "" || got != it {
		t.Errorf("size %d sha %q; Upload returned %+v, Get %+v", got.Size, got.SHA256, it, got)
	}
}

// jpegHeader is SOI and a frame header (marker sof) of w×h with three components at sampling hv.
func jpegHeader(sof byte, w, h int, hv byte) []byte {
	b := []byte{0xff, 0xd8, 0xff, sof, 0, 17, 8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), 3}
	for id := byte(1); id <= 3; id++ {
		b = append(b, id, hv, 0)
	}
	// A scan header: Go's DecodeConfig stops there when the file has no JFIF segment.
	return append(b, 0xff, 0xda, 0, 12, 3, 1, 0, 2, 0x11, 3, 0x11, 0, 63, 0, 0xff, 0xd9)
}

// A progressive JPEG under 25 MP can still need several hundred MB to decode (Go keeps int32 coefficients
// for every sample): it is refused from its header like a pixel bomb.
func TestUploadRefusesProgressiveJPEGBomb(t *testing.T) {
	s, tmp := tempStore(t)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := upload(s, "prog.jpg", jpegHeader(0xc2, 5000, 5000, 0x11))
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrTooManyPixels) {
		t.Fatalf("progressive 25 MP 4:4:4: err = %v, want ErrTooManyPixels", err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 50<<20 {
		t.Errorf("allocated %d MB refusing the file", alloc>>20)
	}
	for _, c := range []struct {
		sof  byte
		w, h int
		hv   byte
		ok   bool
	}{
		{0xc0, 5000, 5000, 0x11, true},  // baseline 25 MP 4:4:4: 75 MB
		{0xc2, 3000, 3000, 0x11, true},  // progressive 9 MP 4:4:4: 135 MB
		{0xc2, 4000, 3000, 0x11, false}, // progressive 12 MP 4:4:4: 180 MB
	} {
		_, err := checkConfig(context.Background(), bytes.NewReader(jpegHeader(c.sof, c.w, c.h, c.hv)), "image/jpeg")
		if (err == nil) != c.ok {
			t.Errorf("SOF %x %dx%d: err = %v, want ok %v", c.sof, c.w, c.h, err, c.ok)
		}
	}
	noTemp(t, tmp)
}

// The race the database settles: another upload of the same bytes lands between the duplicate check and
// the insert. The unique index refuses the insert; the check runs again and answers the duplicate.
func TestDuplicateRaceRetries(t *testing.T) {
	s, tmp := tempStore(t)
	body := pngOf(t, 8, 8, color.NRGBA{9, 99, 9, 255})
	var winner Item
	calls := 0
	s.beforeCreate = func() {
		calls++
		if calls == 1 {
			s.beforeCreate = nil
			var err error
			if winner, err = upload(s, "first.png", body); err != nil {
				t.Errorf("winner: %v", err)
			}
		}
	}
	_, err := upload(s, "second.png", body)
	var dup *DuplicateError
	if !errors.As(err, &dup) || dup.Existing.PID != winner.PID {
		t.Fatalf("loser: err = %v, want a duplicate of %q", err, winner.PID)
	}
	if n := countRows(t, s); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
	noTemp(t, tmp)
}

// The walk to the frame header is strict: anything Go's decoder would skip or read differently (junk,
// 0xFF00, stray markers, endless fill) refuses the file, so the budget always sees Go's frame.
func TestJPEGHeaderWalkStrict(t *testing.T) {
	prog := jpegHeader(0xc2, 5000, 5000, 0x11)[2:] // the progressive frame and scan, without SOI
	app0 := []byte{0xff, 0xe0, 0, 16, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0}
	for name, src := range map[string][]byte{
		"junk":          append(append(append([]byte{0xff, 0xd8}, app0...), 0, 0), prog...),
		"ff00":          append([]byte{0xff, 0xd8, 0xff, 0x00}, prog...),
		"rst":           append([]byte{0xff, 0xd8, 0xff, 0xd0}, prog...),
		"second soi":    append([]byte{0xff, 0xd8, 0xff, 0xd8}, prog...),
		"dac":           append([]byte{0xff, 0xd8, 0xff, 0xcc, 0, 2}, prog...),
		"endless fill":  append(append([]byte{0xff, 0xd8}, bytes.Repeat([]byte{0xff}, maxJPEGFill+2)...), prog[1:]...),
		"no frame":      {0xff, 0xd8, 0xff, 0xd9},
		"short segment": {0xff, 0xd8, 0xff, 0xe1, 0, 200, 'E'},
	} {
		if _, err := jpegDecodeBytes(context.Background(), bytes.NewReader(src)); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: err = %v, want ErrUnsupported", name, err)
		}
	}
	// APPn, COM, DQT, DHT, DRI and fill bytes before the frame are fine.
	okSrc := append([]byte{0xff, 0xd8}, app0...)
	okSrc = append(okSrc, 0xff, 0xff, 0xfe, 0, 4, 'h', 'i', 0xff, 0xdb, 0, 3, 0, 0xff, 0xc4, 0, 3, 0, 0xff, 0xdd, 0, 4, 0, 0)
	okSrc = append(okSrc, jpegHeader(0xc0, 100, 100, 0x11)[2:]...)
	if n, err := jpegDecodeBytes(context.Background(), bytes.NewReader(okSrc)); err != nil || n != 30000 {
		t.Errorf("standard segments: %d, %v", n, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := jpegDecodeBytes(ctx, bytes.NewReader(okSrc)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// CMYK and RGB JPEGs get Go's extra 4-byte-per-pixel image counted.
func TestJPEGBudgetColourModels(t *testing.T) {
	frame := func(w, h int, ids ...byte) []byte {
		b := []byte{8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), byte(len(ids))}
		for _, id := range ids {
			b = append(b, id, 0x11, 0)
		}
		return b
	}
	for _, c := range []struct {
		name  string
		sof   []byte
		adobe int
		want  int64
	}{
		{"ycbcr", frame(10, 10, 1, 2, 3), -1, 300},
		{"cmyk", frame(10, 10, 1, 2, 3, 4), 2, 800},
		{"adobe rgb", frame(10, 10, 1, 2, 3), 0, 700},
		{"named rgb", frame(10, 10, 'R', 'G', 'B'), -1, 700},
	} {
		if got, err := sofBytes(0xc0, c.sof, c.adobe, false); err != nil || got != c.want {
			t.Errorf("%s: %d %v, want %d", c.name, got, err, c.want)
		}
	}
	// Baseline CMYK takes 8 bytes per pixel: 20 MP fits, 22 MP does not.
	if n, _ := sofBytes(0xc0, frame(5000, 4000, 1, 2, 3, 4), 2, false); n > maxJPEGDecode {
		t.Errorf("baseline 20 MP CMYK: %d MB refused", n>>20)
	}
	if n, _ := sofBytes(0xc0, frame(5500, 4000, 1, 2, 3, 4), 2, false); n <= maxJPEGDecode {
		t.Errorf("baseline 22 MP CMYK: %d MB fits, want refused", n>>20)
	}
}

// jpegSeg is a JPEG marker segment.
func jpegSeg(m byte, body ...byte) []byte {
	return append([]byte{0xff, m, byte((len(body) + 2) >> 8), byte(len(body) + 2)}, body...)
}

// jpegOfParts is SOI, the parts, EOI.
func jpegOfParts(parts ...[]byte) []byte {
	out := []byte{0xff, 0xd8}
	for _, p := range parts {
		out = append(out, p...)
	}
	return append(out, 0xff, 0xd9)
}

// Go decides at EOI whether to convert to RGB, from the last APP0 and APP14 anywhere in the file; the
// budget follows it through every scan.
func TestJPEGBudgetLateMarkers(t *testing.T) {
	// A progressive 4:2:0 frame of 5400×4100 (22.1 MP): 158 MiB as YCbCr, 243 MiB once converted to RGB.
	sof := jpegSeg(0xc2, 8, 4100>>8, 4100&0xff, 5400>>8, 5400&0xff, 3, 1, 0x22, 0, 2, 0x11, 0, 3, 0x11, 0)
	sos := append(jpegSeg(0xda, 3, 1, 0, 2, 0x11, 3, 0x11, 0, 63, 0), 0x12, 0xff, 0x00, 0x34, 0xff, 0xd0, 0x56, 0xff, 0xff, 0xd1, 0x78)
	app14 := jpegSeg(0xee, []byte("Adobe\x00\x64\x00\x00\x00\x00\x00")...) // transform 0
	jfif := jpegSeg(0xe0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")...)
	jfxx := jpegSeg(0xe0, []byte("JFXX\x00\x10")...)
	dht := jpegSeg(0xc4, 0)
	for _, c := range []struct {
		name string
		src  []byte
		err  error
	}{
		{"plain progressive", jpegOfParts(sof, sos, dht, sos), nil},
		{"APP14 between SOF and SOS", jpegOfParts(sof, app14, sos), ErrTooManyPixels},
		{"APP14 between scans", jpegOfParts(sof, sos, app14, dht, sos), ErrTooManyPixels},
		{"APP14 after the last scan", jpegOfParts(sof, sos, app14), ErrTooManyPixels},
		{"JFIF after APP14", jpegOfParts(sof, app14, sos, jfif), nil},
		{"JFIF then a later non-JFIF APP0", jpegOfParts(jfif, sof, app14, sos, jfxx), ErrTooManyPixels},
		{"second SOF", jpegOfParts(sof, sos, sof, sos), ErrUnsupported},
		{"SOI inside", jpegOfParts(sof, sos, []byte{0xff, 0xd8}, sos), ErrUnsupported},
		{"JPG marker between scans", jpegOfParts(sof, sos, jpegSeg(0xc8)), ErrUnsupported},
		{"junk between segments", jpegOfParts(sof, dht, []byte{1, 2}, sos), ErrUnsupported},
		{"no EOI", jpegOfParts(sof, sos)[:len(jpegOfParts(sof, sos))-2], ErrUnsupported},
	} {
		_, err := checkConfig(context.Background(), bytes.NewReader(c.src), "image/jpeg")
		if c.err == nil && err != nil || c.err != nil && !errors.Is(err, c.err) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.err)
		}
	}
}

// Uploads "as a copy" of the same bytes at once, on two copies of Openholm, take the next copy numbers one by one: the
// row lock media.copy:<site> orders the read of MAX(copy_n) and the insert, so none collides and none gives up.
func TestCopyNUniqueConcurrent(t *testing.T) {
	ctx := context.Background()
	s1, _, mediaDir := newStore(t)
	b2, err := db.Open(ctx, db.Options{Path: filepath.Join(filepath.Dir(mediaDir), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b2.Close() })
	s2 := NewStore(b2, storage.NewLocal(mediaDir), s1.now)
	body := pngOf(t, 8, 8, color.NRGBA{1, 2, 3, 255})
	if _, err := upload(s1, "photo.png", body); err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wg sync.WaitGroup
	copies := make([]int, n)
	errs := make([]error, n)
	gate := make(chan struct{})
	for i := range n {
		s := s1
		if i%2 == 1 {
			s = s2
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			it, err := s.Upload(ctx, UploadInput{SiteID: 1, Name: "photo.png", Body: bytes.NewReader(body), Copy: true})
			copies[i], errs[i] = it.CopyN, err
		}()
	}
	close(gate)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("upload %d: %v", i, err)
		}
	}
	slices.Sort(copies)
	if want := []int{1, 2, 3, 4, 5, 6, 7, 8}; !slices.Equal(copies, want) {
		t.Errorf("copy numbers = %v, want %v", copies, want)
	}
}
