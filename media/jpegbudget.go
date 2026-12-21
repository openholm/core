package media

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
)

// maxJPEGDecode caps a JPEG decode, whose memory depends on more than its pixels: Go's decoder holds one
// byte per sample, for a progressive file 4-byte coefficients for every sample until it is done, and for
// CMYK, YCCK and RGB files a 4-byte-per-pixel image beside the planes. A baseline 25 MP file takes 37 MB
// (4:2:0) to 75 MB (4:4:4); a progressive one is refused past about 22 MP (4:2:0), 11 MP (4:4:4) or
// 7 MP (CMYK).
const maxJPEGDecode = 160 << 20

const (
	// maxJPEGFill caps the 0xFF fill bytes in the whole file.
	maxJPEGFill = 4096
	// maxJPEGSegments caps the marker segments in the whole file (a progressive photo has a few dozen).
	maxJPEGSegments = 1024
)

// isSOF reports whether m is a frame header marker (SOF0…SOF15 but DHT, JPG and DAC).
func isSOF(m byte) bool { return m >= 0xc0 && m <= 0xcf && m != 0xc4 && m != 0xc8 && m != 0xcc }

// jpegWalk follows a JPEG's markers the way Go's decoder sees them, strictly.
type jpegWalk struct {
	ctx      context.Context
	r        *bufio.Reader
	fill     int
	jfif     bool // the last APP0 is JFIF (Go: d.jfif)
	adobe    int  // the last Adobe APP14 colour transform, -1 for none (Go: d.adobeTransform)
	sof      []byte
	sofMark  byte
	segments int
}

// jpegDecodeBytes estimates the memory Go's decoder takes for a JPEG. The walk is strict so it sees what Go
// decodes: SOI, then APPn, COM, DQT, DHT and DRI up to one frame header (SOF), then scans (SOS and its
// entropy-coded data, in which only stuffed 0xFF00, RSTn and fill appear) with DHT, DQT, DRI, DNL, APPn and
// COM between them, up to EOI. Junk between segments, a second SOF or SOI, any other marker, a missing
// EOI, too many segments or fill bytes are ErrUnsupported. The colour conversion Go picks at the end
// depends on the last APP0 and APP14 anywhere in the file, so the walk reads to EOI.
func jpegDecodeBytes(ctx context.Context, f io.ReaderAt) (int64, error) {
	w := &jpegWalk{ctx: ctx, r: bufio.NewReaderSize(io.NewSectionReader(f, 0, MaxSize), 16<<10), adobe: -1}
	var b [2]byte
	if _, err := io.ReadFull(w.r, b[:]); err != nil || b != [2]byte{0xff, 0xd8} {
		return 0, ErrUnsupported
	}
	m, err := w.marker()
	for err == nil {
		if w.segments++; w.segments > maxJPEGSegments {
			return 0, ErrUnsupported
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		switch {
		case m == 0xd9: // EOI
			if w.sof == nil {
				return 0, ErrUnsupported
			}
			return sofBytes(w.sofMark, w.sof, w.adobe, w.jfif)
		case isSOF(m):
			if w.sof != nil {
				return 0, ErrUnsupported
			}
			if w.sof, err = w.segment(); err != nil {
				return 0, ErrUnsupported
			}
			w.sofMark = m
			// The frame alone may be over the budget: no need to read on.
			if n, err := sofBytes(m, w.sof, 1, true); err != nil || n > maxJPEGDecode {
				return n, err
			}
			m, err = w.marker()
		case m == 0xda: // SOS: its header, then entropy-coded data up to the next marker
			if w.sof == nil {
				return 0, ErrUnsupported
			}
			if err = w.skip(); err == nil {
				m, err = w.entropy()
			}
		case m == 0xe0 || m == 0xee:
			var app []byte
			if app, err = w.segment(); err != nil {
				return 0, ErrUnsupported
			}
			// Go reads APP0 from 5 bytes on and APP14 from 12; shorter ones change nothing.
			if m == 0xe0 && len(app) >= 5 {
				w.jfif = string(app[:5]) == "JFIF\x00"
			}
			if m == 0xee && len(app) >= 12 && string(app[:5]) == "Adobe" {
				w.adobe = int(app[11])
			}
			m, err = w.marker()
		case m > 0xe0 && m <= 0xef, m == 0xfe, m == 0xdb, m == 0xc4, m == 0xdd, m == 0xdc && w.sof != nil:
			if err = w.skip(); err == nil {
				m, err = w.marker()
			}
		default:
			return 0, ErrUnsupported
		}
	}
	if err == w.ctx.Err() && err != nil {
		return 0, err
	}
	return 0, ErrUnsupported
}

// marker reads the next marker: 0xFF, optional fill bytes, the marker byte. Anything else is an error.
func (w *jpegWalk) marker() (byte, error) {
	c, err := w.r.ReadByte()
	if err != nil || c != 0xff {
		return 0, ErrUnsupported
	}
	return w.afterFF()
}

// afterFF reads the marker byte after a 0xFF, skipping fill bytes.
func (w *jpegWalk) afterFF() (byte, error) {
	m, err := w.r.ReadByte()
	for err == nil && m == 0xff {
		if w.fill++; w.fill > maxJPEGFill {
			return 0, ErrUnsupported
		}
		m, err = w.r.ReadByte()
	}
	if err != nil || m == 0 {
		return 0, ErrUnsupported
	}
	return m, nil
}

// length reads a segment's length field and returns the size of its body.
func (w *jpegWalk) length() (int, error) {
	var b [2]byte
	if _, err := io.ReadFull(w.r, b[:]); err != nil {
		return 0, ErrUnsupported
	}
	n := int(binary.BigEndian.Uint16(b[:])) - 2
	if n < 0 {
		return 0, ErrUnsupported
	}
	return n, nil
}

// segment reads a segment's body.
func (w *jpegWalk) segment() ([]byte, error) {
	n, err := w.length()
	if err != nil {
		return nil, err
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(w.r, body); err != nil {
		return nil, ErrUnsupported
	}
	return body, nil
}

// skip passes over a segment's body.
func (w *jpegWalk) skip() error {
	n, err := w.length()
	if err != nil {
		return err
	}
	if _, err := w.r.Discard(n); err != nil {
		return ErrUnsupported
	}
	return nil
}

// entropy reads entropy-coded data up to the marker that ends it and returns that marker. Inside, a 0xFF
// is only stuffing (0xFF00) or a restart marker (RSTn).
func (w *jpegWalk) entropy() (byte, error) {
	for n := 0; ; n++ {
		if n&(1<<20-1) == 0 {
			if err := w.ctx.Err(); err != nil {
				return 0, err
			}
		}
		c, err := w.r.ReadByte()
		if err != nil {
			return 0, ErrUnsupported
		}
		if c != 0xff {
			continue
		}
		m, err := w.r.ReadByte()
		for err == nil && m == 0xff {
			if w.fill++; w.fill > maxJPEGFill {
				return 0, ErrUnsupported
			}
			m, err = w.r.ReadByte()
		}
		switch {
		case err != nil:
			return 0, ErrUnsupported
		case m == 0, m >= 0xd0 && m <= 0xd7:
		default:
			return m, nil
		}
	}
}

// sofBytes is the decode memory for a frame header: the samples of every component at its sampling,
// times 5 for a progressive frame (samples plus int32 coefficients), plus the 4-byte-per-pixel image Go
// converts into at the end for four components (CMYK, YCCK) or RGB (Go's isRGB: three components, the last
// APP0 not JFIF, and Adobe transform 0 or components named R, G, B).
func sofBytes(m byte, sof []byte, adobe int, jfif bool) (int64, error) {
	if len(sof) < 6 {
		return 0, ErrUnsupported
	}
	height, width, nf := int64(binary.BigEndian.Uint16(sof[1:])), int64(binary.BigEndian.Uint16(sof[3:])), int(sof[5])
	if nf < 1 || len(sof) < 6+3*nf {
		return 0, ErrUnsupported
	}
	comp := func(i int) (id byte, h, v int64) {
		c := sof[6+3*i:]
		return c[0], int64(c[1] >> 4), int64(c[1] & 15)
	}
	var hmax, vmax int64 = 1, 1
	for i := range nf {
		_, h, v := comp(i)
		hmax, vmax = max(hmax, h), max(vmax, v)
	}
	px := width * height
	var samples int64
	for i := range nf {
		_, h, v := comp(i)
		samples += px * h * v / (hmax * vmax)
	}
	if m == 0xc2 || m == 0xc6 || m == 0xca || m == 0xce { // progressive
		samples *= 5
	}
	rgb := false
	if nf == 3 && !jfif {
		r, _, _ := comp(0)
		g, _, _ := comp(1)
		b, _, _ := comp(2)
		rgb = adobe == 0 || (r == 'R' && g == 'G' && b == 'B')
	}
	if nf == 4 || rgb {
		samples += 4 * px
	}
	return samples, nil
}
