package media

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

// mp4Of is an ISO media file head: an ftyp box with the major brand and compatible brands, then mdat.
func mp4Of(major string, compat ...string) []byte {
	box := []byte("ftyp" + major + "\x00\x00\x02\x00")
	for _, c := range compat {
		box = append(box, c...)
	}
	size := len(box) + 4
	out := append([]byte{0, 0, byte(size >> 8), byte(size)}, box...)
	return append(out, []byte("\x00\x00\x00\x14mdat0123456789ab")...)
}

func gifOf(t *testing.T, w, h int) []byte {
	t.Helper()
	m := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.NRGBA{0, 128, 0, 255}, color.Black})
	var b bytes.Buffer
	if err := gif.Encode(&b, m, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDetect(t *testing.T) {
	jpg := jpegOf(t, cornerImage(12, 12))
	for name, c := range map[string]struct {
		body       []byte
		kind, mime string
	}{
		"jpeg":          {jpg, KindImage, "image/jpeg"},
		"png":           {pngOf(t, 2, 2, color.White), KindImage, "image/png"},
		"gif":           {gifOf(t, 3, 3), KindGIF, "image/gif"},
		"webp":          {[]byte("RIFF\x24\x00\x00\x00WEBPVP8 \x18\x00\x00\x00"), KindImage, "image/webp"},
		"pdf":           {pdfOf(1), KindPDF, "application/pdf"},
		"mp4 isom":      {mp4Of("isom", "isom", "iso2", "avc1", "mp41"), KindVideo, "video/mp4"},
		"mp4 mp42":      {mp4Of("mp42", "mp42", "isom"), KindVideo, "video/mp4"},
		"svg":           {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), KindSVG, "image/svg+xml"},
		"svg with head": {[]byte("\xef\xbb\xbf<?xml version=\"1.0\"?>\n<!-- made by hand -->\n<!DOCTYPE svg [<!ENTITY a \"b\">]>\n<svg>"), KindSVG, "image/svg+xml"},
	} {
		kind, mime, err := detect(c.body)
		if err != nil || kind != c.kind || mime != c.mime {
			t.Errorf("%s: %s %s %v, want %s %s", name, kind, mime, err, c.kind, c.mime)
		}
	}
	for name, body := range map[string][]byte{
		"docx":      []byte("PK\x03\x04\x14\x00\x06\x00[Content_Types].xml"),
		"quicktime": mp4Of("qt  ", "qt  "),
		"m4a":       mp4Of("M4A ", "M4A ", "mp42", "isom"),
		"avif":      mp4Of("avif", "avif", "mif1", "miaf"),
		"heic":      mp4Of("heic", "mif1", "heic"),
		"html":      []byte("<!DOCTYPE html><html><svg></svg></html>"),
		"svgz":      {0x1f, 0x8b, 0x08, 0x00},
		"text":      []byte("just words"),
		"empty":     nil,
		"bmp":       []byte("BM\x36\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00"),
		"svg later": []byte("<foo/><svg/>"),
		"riff wave": []byte("RIFF\x24\x00\x00\x00WAVEfmt "),
	} {
		if _, _, err := detect(body); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: err = %v, want ErrUnsupported", name, err)
		}
	}
}

// The type comes from the bytes; the name's extension is ignored.
func TestTypeByContent(t *testing.T) {
	s, tmp := tempStore(t)
	it, err := upload(s, "x.jpg", pngOf(t, 5, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	if it.Kind != KindImage || it.MIME != "image/png" || it.Name != "x.jpg" {
		t.Errorf("PNG named x.jpg: %+v", it)
	}
	if _, err := upload(s, "report.docx", []byte("PK\x03\x04\x14\x00\x06\x00[Content_Types].xml")); !errors.Is(err, ErrUnsupported) {
		t.Errorf(".docx: err = %v, want ErrUnsupported", err)
	}
	// A truncated image with a valid head is refused too.
	png := pngOf(t, 40, 40, color.White)
	if _, err := upload(s, "cut.png", png[:len(png)-30]); !errors.Is(err, ErrUnsupported) {
		t.Errorf("truncated PNG: err = %v, want ErrUnsupported", err)
	}
	if n := countRows(t, s); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
	noTemp(t, tmp)
}

// GIF is kept as is with its size; MP4 as is without one.
func TestUploadGIFAndVideo(t *testing.T) {
	s, _ := tempStore(t)
	g := gifOf(t, 7, 5)
	it, err := upload(s, "anim.gif", g)
	if err != nil {
		t.Fatal(err)
	}
	if it.Kind != KindGIF || it.Width != 7 || it.Height != 5 || it.Color != "#008000" || !bytes.Equal(stored(t, s, it), g) {
		t.Errorf("gif %+v", it)
	}
	v := mp4Of("isom", "isom", "mp41")
	it, err = upload(s, "clip.mp4", v)
	if err != nil {
		t.Fatal(err)
	}
	if it.Kind != KindVideo || it.MIME != "video/mp4" || it.Width != 0 || !bytes.Equal(stored(t, s, it), v) {
		t.Errorf("video %+v", it)
	}
}
