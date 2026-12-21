package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"testing"

	"github.com/gen2brain/webp"
)

// exifTIFF is a little-endian EXIF block with the orientation and, when gps, a GPS IFD.
func exifTIFF(orientation int, gps bool) []byte {
	le := binary.LittleEndian
	n := 1
	if gps {
		n = 2
	}
	b := []byte("II*\x00\x08\x00\x00\x00")
	b = le.AppendUint16(b, uint16(n))
	// Orientation: SHORT, count 1, value in the entry.
	b = le.AppendUint16(b, 0x0112)
	b = le.AppendUint16(b, 3)
	b = le.AppendUint32(b, 1)
	b = le.AppendUint16(b, uint16(orientation))
	b = le.AppendUint16(b, 0)
	if gps {
		gpsAt := 8 + 2 + n*12 + 4
		b = le.AppendUint16(b, 0x8825)
		b = le.AppendUint16(b, 4)
		b = le.AppendUint32(b, 1)
		b = le.AppendUint32(b, uint32(gpsAt))
	}
	b = le.AppendUint32(b, 0) // no next IFD
	if gps {
		b = le.AppendUint16(b, 1)
		b = le.AppendUint16(b, 0x0001) // GPSLatitudeRef "N"
		b = le.AppendUint16(b, 2)
		b = le.AppendUint32(b, 2)
		b = append(b, 'N', 0, 0, 0)
		b = le.AppendUint32(b, 0)
	}
	return b
}

// jpegSegment is a JPEG marker segment with its length.
func jpegSegment(marker byte, payload []byte) []byte {
	b := []byte{0xff, marker}
	b = binary.BigEndian.AppendUint16(b, uint16(len(payload)+2))
	return append(b, payload...)
}

// cornerImage is a w×h blue image with a red 10×10 block at its top left.
func cornerImage(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{0, 0, 255, 255}
			if x < 10 && y < 10 {
				c = color.NRGBA{255, 0, 0, 255}
			}
			m.Set(x, y, c)
		}
	}
	return m
}

func jpegOf(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withSegments puts segments right after the JPEG's SOI.
func withSegments(j []byte, segs ...[]byte) []byte {
	out := append([]byte{}, j[:2]...)
	for _, s := range segs {
		out = append(out, s...)
	}
	return append(out, j[2:]...)
}

func stored(t *testing.T, s *Store, it Item) []byte {
	t.Helper()
	f, err := s.Open(context.Background(), it)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func isRed(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r>>8 > 180 && g>>8 < 80 && b>>8 < 80
}

func TestExifOrientationApplied(t *testing.T) {
	s, tmp := tempStore(t)
	icc := jpegSegment(0xe2, append([]byte("ICC_PROFILE\x00\x01\x01"), bytes.Repeat([]byte{7}, 64)...))
	src := withSegments(jpegOf(t, cornerImage(40, 20)), jpegSegment(0xe1, append([]byte("Exif\x00\x00"), exifTIFF(6, true)...)), icc)
	it, err := upload(s, "phone.jpg", src)
	if err != nil {
		t.Fatal(err)
	}
	if it.Width != 20 || it.Height != 40 || it.MIME != "image/jpeg" {
		t.Fatalf("item %dx%d %s, want 20x40 image/jpeg", it.Width, it.Height, it.MIME)
	}
	out := stored(t, s, it)
	if bytes.Contains(out, []byte("Exif\x00")) {
		t.Error("stored file keeps EXIF")
	}
	if !bytes.Contains(out, []byte("ICC_PROFILE\x00")) {
		t.Error("stored file lost its colour profile")
	}
	m, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	// Turned 90° clockwise: the red top-left corner is now top right.
	if b := m.Bounds(); b.Dx() != 20 || b.Dy() != 40 || !isRed(m.At(15, 3)) || isRed(m.At(3, 3)) {
		t.Errorf("stored %v, (15,3) %v, (3,3) %v", m.Bounds(), m.At(15, 3), m.At(3, 3))
	}
	noTemp(t, tmp)
}

// Without a turn the metadata is cut out and the pixels are not re-encoded.
func TestExifStrippedWithoutReencode(t *testing.T) {
	s, _ := tempStore(t)
	plain := jpegOf(t, cornerImage(40, 20))
	src := withSegments(plain,
		jpegSegment(0xe1, append([]byte("Exif\x00\x00"), exifTIFF(1, true)...)),
		jpegSegment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta/>")),
		jpegSegment(0xed, []byte("Photoshop 3.0\x00IPTC")),
		jpegSegment(0xfe, []byte("a comment")))
	src = append(src, []byte("PK\x03\x04trailing zip")...)
	it, err := upload(s, "gps.jpg", src)
	if err != nil {
		t.Fatal(err)
	}
	if out := stored(t, s, it); !bytes.Equal(out, plain) {
		t.Errorf("stored %d bytes, want the %d bytes of the JPEG without metadata", len(out), len(plain))
	}
	if it.Width != 40 || it.Height != 20 {
		t.Errorf("size %dx%d", it.Width, it.Height)
	}
}

func TestPNGMetadataStripped(t *testing.T) {
	s, _ := tempStore(t)
	var b bytes.Buffer
	if err := png.Encode(&b, cornerImage(40, 20)); err != nil {
		t.Fatal(err)
	}
	plain := b.Bytes()
	ihdrEnd := 8 + 8 + 13 + 4
	withMeta := func(chunks ...[]byte) []byte {
		out := append([]byte{}, plain[:ihdrEnd]...)
		for _, c := range chunks {
			out = append(out, c...)
		}
		return append(out, plain[ihdrEnd:]...)
	}

	// Orientation 1: chunks cut out, pixels untouched.
	it, err := upload(s, "a.png", withMeta(pngChunk("tEXt", []byte("Author\x00me")), pngChunk("eXIf", exifTIFF(1, true))))
	if err != nil {
		t.Fatal(err)
	}
	if out := stored(t, s, it); !bytes.Equal(out, plain) {
		t.Errorf("stored %d bytes, want %d", len(out), len(plain))
	}

	// Orientation 8 (turn 90° counter-clockwise): re-encoded losslessly.
	it, err = upload(s, "b.png", withMeta(pngChunk("eXIf", exifTIFF(8, false))))
	if err != nil {
		t.Fatal(err)
	}
	out := stored(t, s, it)
	if bytes.Contains(out, []byte("eXIf")) {
		t.Error("stored PNG keeps eXIf")
	}
	m, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	// The red top-left corner is now bottom left.
	if it.Width != 20 || it.Height != 40 || !isRed(m.At(3, 36)) || isRed(m.At(3, 3)) {
		t.Errorf("item %dx%d, (3,36) %v, (3,3) %v", it.Width, it.Height, m.At(3, 36), m.At(3, 3))
	}
}

func TestOrientAll(t *testing.T) {
	// A 3×2 image with distinct pixels, and where each one lands for every orientation.
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := range 6 {
		src.Pix[i*4] = uint8(i + 1)
		src.Pix[i*4+3] = 255
	}
	want := map[int][]uint8{
		1: {1, 2, 3, 4, 5, 6},
		2: {3, 2, 1, 6, 5, 4},
		3: {6, 5, 4, 3, 2, 1},
		4: {4, 5, 6, 1, 2, 3},
		5: {1, 4, 2, 5, 3, 6},
		6: {4, 1, 5, 2, 6, 3},
		7: {6, 3, 5, 2, 4, 1},
		8: {3, 6, 2, 5, 1, 4},
	}
	for o, w := range want {
		m := orient(src, o)
		var got []uint8
		b := m.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, _, _, _ := m.At(x, y).RGBA()
				got = append(got, uint8(r>>8))
			}
		}
		if !bytes.Equal(got, w) {
			t.Errorf("orientation %d: %v, want %v", o, got, w)
		}
	}
}

// An unknown critical chunk makes the PNG unsupported.
func TestPNGUnknownCriticalRefused(t *testing.T) {
	s, _ := tempStore(t)
	plain := pngOf(t, 4, 4, color.White)
	at := 8 + 8 + 13 + 4
	bad := append(append(append([]byte{}, plain[:at]...), pngChunk("XyZw", []byte("payload"))...), plain[at:]...)
	if _, err := upload(s, "bad.png", bad); !errors.Is(err, ErrUnsupported) {
		t.Errorf("err = %v, want ErrUnsupported", err)
	}
}

// riffChunk is one WebP chunk with its padding.
func riffChunk(typ string, data []byte) []byte {
	b := append([]byte(typ), binary.LittleEndian.AppendUint32(nil, uint32(len(data)))...)
	b = append(b, data...)
	if len(data)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

// extendedWebP wraps the image of a simple WebP in VP8X with EXIF and XMP chunks.
func extendedWebP(t *testing.T, m image.Image, w, h int, exif []byte) []byte {
	t.Helper()
	var enc bytes.Buffer
	if err := webp.Encode(&enc, m, webp.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	img := enc.Bytes()[12:] // the VP8 chunk
	vp8x := []byte{0x08 | 0x04, 0, 0, 0}
	vp8x = append(vp8x, byte(w-1), byte((w-1)>>8), byte((w-1)>>16), byte(h-1), byte((h-1)>>8), byte((h-1)>>16))
	body := append(riffChunk("VP8X", vp8x), img...)
	body = append(body, riffChunk("EXIF", exif)...)
	body = append(body, riffChunk("XMP ", []byte("<x:xmpmeta>GPS 12.34</x:xmpmeta>"))...)
	out := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(4+len(body)))...)
	return append(append(out, "WEBP"...), body...)
}

func TestWebPMetadataStripped(t *testing.T) {
	s, _ := tempStore(t)
	src := extendedWebP(t, cornerImage(40, 20), 40, 20, exifTIFF(1, true))
	it, err := upload(s, "meta.webp", src)
	if err != nil {
		t.Fatal(err)
	}
	out := stored(t, s, it)
	for _, bad := range []string{"EXIF", "XMP ", "GPS"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("stored WebP keeps %q", bad)
		}
	}
	if out[20]&(0x08|0x04) != 0 || binary.LittleEndian.Uint32(out[4:]) != uint32(len(out)-8) || string(out[12:16]) != "VP8X" {
		t.Errorf("VP8X flags %#x, RIFF size %d of %d bytes", out[20], binary.LittleEndian.Uint32(out[4:]), len(out))
	}
	if m, err := decodeWebP(bytes.NewReader(out)); err != nil || m.Bounds().Dx() != 40 || it.Width != 40 {
		t.Errorf("stored WebP decodes to %v, %v", m, err)
	}
}

func TestWebPOrientationApplied(t *testing.T) {
	s, _ := tempStore(t)
	it, err := upload(s, "turn.webp", extendedWebP(t, cornerImage(40, 20), 40, 20, exifTIFF(6, false)))
	if err != nil {
		t.Fatal(err)
	}
	out := stored(t, s, it)
	if bytes.Contains(out, []byte("EXIF")) || bytes.Contains(out, []byte("XMP ")) {
		t.Error("re-encoded WebP keeps metadata")
	}
	m, err := decodeWebP(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if it.Width != 20 || it.Height != 40 || m.Bounds().Dx() != 20 || !isRed(m.At(15, 3)) || isRed(m.At(3, 3)) {
		t.Errorf("item %dx%d, (15,3) %v, (3,3) %v", it.Width, it.Height, m.At(15, 3), m.At(3, 3))
	}
}
