package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"openholm.com/core/theme"
)

// riffWebP wraps chunks in a RIFF WEBP container.
func riffWebP(chunks ...[]byte) []byte {
	body := bytes.Join(chunks, nil)
	out := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(4+len(body)))...)
	return append(append(out, "WEBP"...), body...)
}

// vp8lHead is a VP8L chunk whose header declares w×h (the pixel data is junk: only the header is read).
func vp8lHead(w, h int, alpha bool) []byte {
	bits := uint32(w-1) | uint32(h-1)<<14
	if alpha {
		bits |= 1 << 28
	}
	return riffChunk("VP8L", append(append([]byte{0x2f}, binary.LittleEndian.AppendUint32(nil, bits)...), make([]byte, 59)...))
}

// vp8Head is a lossy VP8 key frame chunk whose header declares w×h.
func vp8Head(w, h int) []byte {
	tag := uint32(1<<4 | 1<<5) // key frame, profile 0, shown, first partition of 1 byte
	b := []byte{byte(tag), byte(tag >> 8), byte(tag >> 16), 0x9d, 0x01, 0x2a}
	b = binary.LittleEndian.AppendUint16(b, uint16(w))
	b = binary.LittleEndian.AppendUint16(b, uint16(h))
	return riffChunk("VP8 ", append(b, make([]byte, 54)...))
}

// vp8xHead is a VP8X chunk with flags and a w×h canvas.
func vp8xHead(flags byte, w, h int) []byte {
	b := []byte{flags, 0, 0, 0, byte(w - 1), byte((w - 1) >> 8), byte((w - 1) >> 16), byte(h - 1), byte((h - 1) >> 8), byte((h - 1) >> 16)}
	return riffChunk("VP8X", b)
}

// A lossless, alpha or animated WebP costs about 15 bytes a pixel to decode (25 MP with alpha peaked at ~380 MiB,
// final review C1): over 12 MP it is refused from its header like a pixel bomb. A lossy opaque WebP keeps 25 MP.
func TestUploadRefusesHeavyWebP(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		file []byte
		ok   bool
	}{
		{"lossless 14 MP", riffWebP(vp8lHead(4000, 3500, false)), false},
		{"lossless 9 MP", riffWebP(vp8lHead(3000, 3000, false)), true},
		{"lossy opaque 25 MP", riffWebP(vp8Head(5000, 5000)), true},
		{"lossy with alpha flag 14 MP", riffWebP(vp8xHead(0x10, 4000, 3500), riffChunk("ALPH", []byte{0}), vp8Head(4000, 3500)), false},
		{"ALPH chunk without the flag 14 MP", riffWebP(vp8xHead(0, 4000, 3500), riffChunk("ALPH", []byte{0}), vp8Head(4000, 3500)), false},
		{"animated 14 MP", riffWebP(vp8xHead(0x02, 4000, 3500), riffChunk("ANIM", make([]byte, 6))), false},
		{"extended lossy opaque 14 MP", riffWebP(vp8xHead(0, 4000, 3500), vp8Head(4000, 3500)), true},
	} {
		_, err := checkConfig(ctx, bytes.NewReader(c.file), "image/webp")
		if c.ok && err != nil {
			t.Errorf("%s: %v, want accepted", c.name, err)
		}
		if !c.ok && !errors.Is(err, ErrTooManyPixels) {
			t.Errorf("%s: %v, want ErrTooManyPixels", c.name, err)
		}
	}

	s, tmp := tempStore(t)
	if _, err := upload(s, "big.webp", riffWebP(vp8lHead(4000, 3500, true))); !errors.Is(err, ErrTooManyPixels) {
		t.Fatalf("upload: %v, want ErrTooManyPixels", err)
	}
	if n := countRows(t, s); n != 0 {
		t.Errorf("rows = %d", n)
	}
	noTemp(t, tmp)
}

// heavyStored is a lossless WebP whose row says it is 4000×3500: a file stored before uploads refused it.
func heavyStored(t *testing.T, s *Store) Item {
	t.Helper()
	it := mustUpload(t, s, "old.webp", webpOf(t, color.NRGBA{9, 99, 9, 128}, true))
	if _, err := s.db.Exec(`UPDATE core_media SET width = 4000, height = 3500 WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	it, err := s.Get(context.Background(), 1, it.PID)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// A stored heavy WebP over the cap is never decoded: a request for its variant is refused, and a background build
// marks it, so every later scan (the start scan after each restart) skips it.
func TestStoredHeavyWebPNotDecoded(t *testing.T) {
	quiet(t)
	s := variantStore(t)
	it := heavyStored(t, s)
	p := preset(t, "fit 400x webp")
	if _, err := s.Variant(context.Background(), it, p, 400); !errors.Is(err, ErrTooManyPixels) {
		t.Fatalf("variant: %v, want ErrTooManyPixels", err)
	}

	var holds atomic.Int32
	s.slotHook = func() func() { holds.Add(1); return func() {} }
	presets := map[string]theme.Preset{"card": p}
	if err := s.BuildVariants(context.Background(), 1, it.PID, presets); err != nil {
		t.Fatal(err)
	}
	failed := filepath.Join(s.cacheDir, it.PID, markFailed)
	if _, err := os.Stat(failed); err != nil {
		t.Fatalf("no failed marker: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.cacheDir, it.PID, markBuilding)); !os.IsNotExist(err) {
		t.Errorf("building marker left: %v", err)
	}
	holds.Store(0)
	if got := scanned(t, s, presets); len(got) != 0 {
		t.Errorf("scan lists the marked file: %v", got)
	}
	if n := holds.Load(); n != 0 {
		t.Errorf("a scan of a marked file took the slot %d times", n)
	}

	// The daily purge keeps the marker; a new original (another sha256) is tried again.
	if err := s.PurgeCache(context.Background(), func(context.Context, int64) (map[string]theme.Preset, error) { return presets, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(failed); err != nil {
		t.Errorf("purge removed the marker: %v", err)
	}
	it.SHA256 = "0" + it.SHA256[1:]
	if s.markedFailed(it) {
		t.Error("a marker of another original skips this one")
	}
}

// A build the process died in (an out-of-memory kill cannot be caught) leaves its building marker: the run again
// after the restart marks the file failed instead of decoding it again.
func TestBuildSkipsFileItDiedOn(t *testing.T) {
	quiet(t)
	s := variantStore(t)
	it := mustUpload(t, s, "a.png", pngOf(t, 800, 600, color.White))
	dir := filepath.Join(s.cacheDir, it.PID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, markBuilding), []byte(it.SHA256), 0o644); err != nil {
		t.Fatal(err)
	}
	var holds atomic.Int32
	s.slotHook = func() func() { holds.Add(1); return func() {} }
	presets := map[string]theme.Preset{"card": preset(t, "fit 400x webp")}
	if err := s.BuildVariants(context.Background(), 1, it.PID, presets); err != nil {
		t.Fatal(err)
	}
	if n := holds.Load(); n != 0 {
		t.Errorf("the file was decoded again (%d holds)", n)
	}
	if !s.markedFailed(it) {
		t.Error("no failed marker")
	}
	// A request still builds its variant on demand.
	if _, err := s.Variant(context.Background(), it, presets["card"], 400); err != nil {
		t.Fatalf("on demand: %v", err)
	}
}
