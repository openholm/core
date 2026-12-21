package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"runtime"
	"testing"
)

// box is an ISO media box.
func box(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(8+len(body))), typ...), body...)
}

// phoneMP4 is a small MP4 as phones write it: the location in udta/©xyz, in a trak's loci and in the
// QuickTime meta keys, next to a camera make that stays.
func phoneMP4() []byte {
	xyz := append([]byte{0, 18, 0x15, 0xc7}, "+37.7749-122.4194/"...)
	key := func(name string) []byte { return box("mdta", []byte(name)) }
	keys := box("keys", []byte{0, 0, 0, 0, 0, 0, 0, 2}, key("com.apple.quicktime.location.ISO6709"), key("com.apple.quicktime.make"))
	item := func(idx uint32, v string) []byte {
		return append(binary.BigEndian.AppendUint32(nil, uint32(8+8+8+len(v))), append(binary.BigEndian.AppendUint32(nil, idx), box("data", []byte{0, 0, 0, 1, 0, 0, 0, 0}, []byte(v))...)...)
	}
	meta := box("meta", box("hdlr", make([]byte, 24)), keys, box("ilst", item(1, "+37.7749-122.4194+010.000/"), item(2, "Apple")))
	loci := box("loci", []byte{0, 0, 0, 0, 0x15, 0xc7}, []byte("Home\x00\x00"), []byte{0, 0x25, 0xc7, 0x1d, 0xfc, 0x86, 0x47, 0x7e})
	moov := box("moov", box("mvhd", make([]byte, 100)), box("udta", box("\xa9xyz", xyz)), meta,
		box("trak", box("tkhd", make([]byte, 84)), box("udta", loci)))
	return bytes.Join([][]byte{mp4Of("isom", "isom", "mp41")[:24], moov, box("mdat", []byte("frames +37.7749 in the picture"))}, nil)
}

func TestMP4LocationScrubbed(t *testing.T) {
	s, tmp := tempStore(t)
	src := phoneMP4()
	it, err := upload(s, "clip.mp4", src)
	if err != nil {
		t.Fatal(err)
	}
	out := stored(t, s, it)
	if len(out) != len(src) || it.Size != int64(len(src)) || it.Kind != KindVideo {
		t.Fatalf("stored %d bytes of %d, kind %s", len(out), len(src), it.Kind)
	}
	for _, bad := range []string{"+37.7749-122.4194", "Home", "\x25\xc7\x1d\xfc"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("stored MP4 keeps %q", bad)
		}
	}
	// Only location values change: the camera make, the box layout and the media data stay.
	for _, keep := range []string{"Apple", "com.apple.quicktime.location.ISO6709", "\xa9xyz", "loci", "frames +37.7749 in the picture"} {
		if !bytes.Contains(out, []byte(keep)) {
			t.Errorf("stored MP4 lost %q", keep)
		}
	}
	if k, _, err := detect(out); err != nil || k != KindVideo {
		t.Errorf("stored file detected as %q, %v", k, err)
	}
	noTemp(t, tmp)
}

// A layout the walk cannot read refuses the file: it cannot be shown to be clean.
func TestMP4ScrubMalformed(t *testing.T) {
	moov := func(inner []byte) []byte {
		return append(append(mp4Of("isom", "isom")[:20], box("moov", inner)...), box("mdat", []byte("x"))...)
	}
	deep := box("udta")
	for range maxMP4Depth + 1 {
		deep = box("udta", deep)
	}
	for name, src := range map[string][]byte{
		"box past its parent": moov(box("udta", append(box("\xa9xyz", []byte("+1+2/")), 0, 0, 0, 99, 'f', 'r', 'e', 'e'))),
		"short tail":          moov(append(box("mvhd", nil), 1, 2, 3)),
		"size below header":   moov([]byte{0, 0, 0, 4, 'u', 'd', 't', 'a'}),
		"top-level garbage":   append(mp4Of("isom", "isom")[:20], 0xff, 0xff, 0xff, 0xff, 'm', 'o', 'o', 'v', 1, 2, 3),
		"deep nesting":        moov(deep),
	} {
		f := &memFile{b: append([]byte{}, src...)}
		if err := scrubMP4(f, int64(len(f.b))); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: err = %v, want ErrUnsupported", name, err)
		}
	}
	s, tmp := tempStore(t)
	if _, err := upload(s, "bad.mp4", moov(box("udta", []byte{0, 0, 0, 200, 'l', 'o', 'c', 'i'}))); !errors.Is(err, ErrUnsupported) {
		t.Errorf("upload: err = %v, want ErrUnsupported", err)
	}
	if n := countRows(t, s); n != 0 {
		t.Errorf("rows = %d", n)
	}
	noTemp(t, tmp)
}

// XMP in uuid boxes (at the top and in moov/udta) is zeroed after its user type.
func TestMP4XMPUUIDScrubbed(t *testing.T) {
	xmp := func(v string) []byte { return box("uuid", []byte(xmpUUID), []byte(v)) }
	other := box("uuid", bytes.Repeat([]byte{7}, 16), []byte("keep me"))
	src := bytes.Join([][]byte{mp4Of("isom", "isom")[:20], xmp("<exif:GPSLatitude>37,46.49N</exif:GPSLatitude>"),
		box("moov", box("udta", xmp("<exif:GPSLongitude>122,25.16W</exif:GPSLongitude>")), other), box("mdat", []byte("x"))}, nil)
	f := &memFile{b: append([]byte{}, src...)}
	if err := scrubMP4(f, int64(len(f.b))); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(f.b, []byte("GPS")) || !bytes.Contains(f.b, []byte(xmpUUID)) || !bytes.Contains(f.b, []byte("keep me")) || len(f.b) != len(src) {
		t.Errorf("scrubbed %q", f.b)
	}
}

// XMP in an ISO meta box's xml child (HEIF-style files written by some cameras) is zeroed after its version and
// flags; the handler stays.
func TestMP4MetaXMLScrubbed(t *testing.T) {
	meta := box("meta", []byte{0, 0, 0, 0}, box("hdlr", make([]byte, 8), []byte("mp7t"), make([]byte, 13)),
		box("xml ", []byte{0, 0, 0, 0}, []byte("<exif:GPSLatitude>37,46.49N</exif:GPSLatitude>")))
	src := bytes.Join([][]byte{mp4Of("isom", "isom")[:20], box("moov", box("mvhd", make([]byte, 100)), meta), box("mdat", []byte("x"))}, nil)
	f := &memFile{b: append([]byte{}, src...)}
	if err := scrubMP4(f, int64(len(f.b))); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(f.b, []byte("GPS")) || !bytes.Contains(f.b, []byte("mp7t")) || !bytes.Contains(f.b, []byte("xml ")) || len(f.b) != len(src) {
		t.Errorf("scrubbed %q", f.b)
	}
}

// A file of tiny boxes is walked in constant memory and refused past the per-level cap.
func TestMP4ManyBoxesBounded(t *testing.T) {
	head := mp4Of("isom", "isom")[:20]
	free := box("free")
	ok := append(append([]byte{}, head...), bytes.Repeat(free, maxMP4Level-1)...)
	if err := scrubMP4(&memFile{b: ok}, int64(len(ok))); err != nil {
		t.Errorf("%d boxes: %v", maxMP4Level, err)
	}
	many := append(append([]byte{}, head...), bytes.Repeat(free, 1<<20)...) // 8 MB of 8-byte boxes
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	err := scrubMP4(&memFile{b: many}, int64(len(many)))
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("1M boxes: err = %v, want ErrUnsupported", err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 1<<20 {
		t.Errorf("walking tiny boxes allocated %d KB", alloc>>10)
	}
}

type memFile struct{ b []byte }

func (m *memFile) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(m.b)) {
		return 0, bytes.ErrTooLarge
	}
	n := copy(p, m.b[off:])
	if n < len(p) {
		return n, bytes.ErrTooLarge
	}
	return n, nil
}

func (m *memFile) WriteAt(p []byte, off int64) (int, error) { return copy(m.b[off:], p), nil }

// Box sizes the walk must read right: 64-bit sizes, a last box running to the end, moov after mdat.
func TestMP4BoxSizes(t *testing.T) {
	head := mp4Of("isom", "isom")[:20]
	xyz := box("moov", box("udta", box("\xa9xyz", []byte("\x00\x10\x15\xc7+48.85+002.35/"))))
	large := func(size uint64, body []byte) []byte {
		return append(append(binary.BigEndian.AppendUint32(nil, 1), "mdat"...), append(binary.BigEndian.AppendUint64(nil, size), body...)...)
	}
	toEnd := append([]byte{0, 0, 0, 0}, "mdat frames to the end of the file"...)
	for _, c := range []struct {
		name string
		src  []byte
		err  error
	}{
		{"64-bit mdat, then moov", bytes.Join([][]byte{head, large(16+6, []byte("frames")), xyz}, nil), nil},
		{"moov, then mdat to the end (size 0)", bytes.Join([][]byte{head, xyz, toEnd}, nil), nil},
		{"moov after mdat", bytes.Join([][]byte{head, box("mdat", []byte("frames")), xyz}, nil), nil},
		{"64-bit size overflowing to negative", bytes.Join([][]byte{head, large(1<<63, []byte("frames")), xyz}, nil), ErrUnsupported},
		{"64-bit size past the end", bytes.Join([][]byte{head, large(1<<40, []byte("frames")), xyz}, nil), ErrUnsupported},
		{"uuid too short for its user type", bytes.Join([][]byte{head, box("uuid", []byte("short")), xyz}, nil), ErrUnsupported},
	} {
		f := &memFile{b: append([]byte{}, c.src...)}
		err := scrubMP4(f, int64(len(f.b)))
		switch {
		case c.err != nil && !errors.Is(err, c.err):
			t.Errorf("%s: err = %v, want %v", c.name, err, c.err)
		case c.err == nil && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.err == nil && (bytes.Contains(f.b, []byte("+48.85")) || !bytes.Contains(f.b, []byte("frames"))):
			t.Errorf("%s: scrubbed %q", c.name, f.b)
		}
	}
}
