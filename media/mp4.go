package media

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// MP4 location scrubbing: phones write where a video
// was shot into udta/©xyz, loci, XMP and the QuickTime meta keys com.apple.quicktime.location.*. Those
// values are overwritten with zeros in place: no box changes size and nothing moves, so the sample
// offsets (stco/co64) stay valid and the file is otherwise as uploaded.

// A box layout that does not add up, or more boxes than any real file has, refuses the upload: a file the
// walk cannot fully read cannot be shown to be clean.

// mp4Containers are the boxes walked into on the way to the metadata.
var mp4Containers = map[string]bool{"moov": true, "trak": true, "mdia": true, "minf": true, "udta": true}

// mp4Location are boxes zeroed whole: a location (©xyz, loci) or XMP, which may carry GPS.
var mp4Location = map[string]bool{"\xa9xyz": true, "loci": true, "XMP_": true}

// xmpUUID is the user type of a uuid box holding XMP (BE7ACFCB-97A9-42E8-9C71-999491E3AFAC).
const xmpUUID = "\xbe\x7a\xcf\xcb\x97\xa9\x42\xe8\x9c\x71\x99\x94\x91\xe3\xaf\xac"

const (
	// maxMP4Meta caps what is read of a keys box.
	maxMP4Meta = 1 << 20
	// maxMP4Level and maxMP4Boxes cap the boxes walked at one level and in all.
	maxMP4Level = 4096
	maxMP4Boxes = 65536
	// maxMP4Depth caps nesting.
	maxMP4Depth = 8
)

// readWriterAt is the spooled upload, patched in place.
type readWriterAt interface {
	io.ReaderAt
	io.WriterAt
}

// mp4Box is a box: its type, where its payload starts and where it ends.
type mp4Box struct {
	typ       string
	body, end int64
}

// mp4Walker reads box headers through a 64 KB window, so a file of tiny boxes costs few reads and no
// memory per box.
type mp4Walker struct {
	f      readWriterAt
	buf    []byte
	bufOff int64
	bufLen int
	boxes  int
}

// read fills p from off.
func (w *mp4Walker) read(p []byte, off int64) error {
	if off < w.bufOff || off+int64(len(p)) > w.bufOff+int64(w.bufLen) {
		n, err := w.f.ReadAt(w.buf, off)
		w.bufOff, w.bufLen = off, n
		if n < len(p) {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return err
		}
	}
	copy(p, w.buf[off-w.bufOff:])
	return nil
}

// zero overwrites [from, to) with zeros.
func (w *mp4Walker) zero(from, to int64) error {
	w.bufLen = 0 // the window may hold the old bytes
	zeros := make([]byte, min(32<<10, to-from))
	for off := from; off < to; {
		n := min(int64(len(zeros)), to-off)
		if _, err := w.f.WriteAt(zeros[:n], off); err != nil {
			return fmt.Errorf("media: scrub video: %w", err)
		}
		off += n
	}
	return nil
}

// each calls fn for the boxes laid out exactly between from and to, one at a time.
func (w *mp4Walker) each(from, to int64, fn func(mp4Box) error) error {
	var h [16]byte
	for n, off := 0, from; off < to; n++ {
		if n >= maxMP4Level || w.boxes >= maxMP4Boxes || to-off < 8 {
			return ErrUnsupported
		}
		w.boxes++
		if err := w.read(h[:8], off); err != nil {
			return ErrUnsupported
		}
		size, hdr := int64(binary.BigEndian.Uint32(h[:4])), int64(8)
		switch size {
		case 0: // to the end of the parent
			size = to - off
		case 1: // 64-bit size
			if err := w.read(h[8:16], off+8); err != nil {
				return ErrUnsupported
			}
			size, hdr = int64(binary.BigEndian.Uint64(h[8:16])), 16
		}
		if size < hdr || size > to-off {
			return ErrUnsupported
		}
		if err := fn(mp4Box{typ: string(h[4:8]), body: off + hdr, end: off + size}); err != nil {
			return err
		}
		off += size
	}
	return nil
}

// scrubMP4 zeroes the location metadata of the MP4 in f (size bytes) in place. A layout it cannot walk is
// ErrUnsupported.
func scrubMP4(f readWriterAt, size int64) error {
	w := &mp4Walker{f: f, buf: make([]byte, 64<<10)}
	return w.scrub(0, size, 0)
}

func (w *mp4Walker) scrub(from, to int64, depth int) error {
	if depth > maxMP4Depth {
		return ErrUnsupported
	}
	return w.each(from, to, func(b mp4Box) error { return w.box(b, depth) })
}

// box applies the rules to one box at depth.
func (w *mp4Walker) box(b mp4Box, depth int) error {
	switch {
	case mp4Containers[b.typ]:
		return w.scrub(b.body, b.end, depth+1)
	case mp4Location[b.typ]:
		return w.zero(b.body, b.end)
	case b.typ == "uuid":
		// A uuid box whose user type cannot be read might be XMP: fail closed.
		var ut [16]byte
		if b.end-b.body < 16 || w.read(ut[:], b.body) != nil {
			return ErrUnsupported
		}
		if string(ut[:]) == xmpUUID {
			return w.zero(b.body+16, b.end)
		}
	case b.typ == "meta":
		return w.scrubMeta(b, depth+1)
	}
	return nil
}

// scrubMeta zeroes the location values of a meta box: ilst items named by a keys entry containing
// "location", ©xyz items and an ISO xml or bxml child.
func (w *mp4Walker) scrubMeta(meta mp4Box, depth int) error {
	if depth > maxMP4Depth {
		return ErrUnsupported
	}
	// An ISO meta box has version and flags before its children; a QuickTime one starts with hdlr.
	start := meta.body
	var peek [8]byte
	if err := w.read(peek[:], start); err != nil {
		return ErrUnsupported
	}
	if string(peek[4:8]) != "hdlr" {
		start += 4
	}
	located := map[uint32]bool{}
	err := w.each(start, meta.end, func(c mp4Box) error {
		switch {
		case c.typ == "xml " || c.typ == "bxml":
			// ISO XML metadata (XMP, which may carry GPS): zeroed after its version and flags.
			return w.zero(min(c.body+4, c.end), c.end)
		case c.typ != "keys":
			return w.box(c, depth) // the same rules as anywhere else
		case c.end-c.body > maxMP4Meta || c.end-c.body < 8:
			return ErrUnsupported
		}
		keys := make([]byte, c.end-c.body)
		if _, err := w.f.ReadAt(keys, c.body); err != nil {
			return ErrUnsupported
		}
		n := binary.BigEndian.Uint32(keys[4:8])
		at := 8
		for i := uint32(1); i <= n; i++ {
			if at+8 > len(keys) {
				return ErrUnsupported
			}
			ks := int(binary.BigEndian.Uint32(keys[at:]))
			if ks < 8 || ks > len(keys)-at {
				return ErrUnsupported
			}
			if strings.Contains(strings.ToLower(string(keys[at+8:at+ks])), "location") {
				located[i] = true
			}
			at += ks
		}
		return nil
	})
	if err != nil {
		return err
	}
	return w.each(start, meta.end, func(c mp4Box) error {
		if c.typ != "ilst" {
			return nil
		}
		return w.each(c.body, c.end, func(item mp4Box) error {
			if !located[binary.BigEndian.Uint32([]byte(item.typ))] && item.typ != "\xa9xyz" {
				return nil
			}
			return w.each(item.body, item.end, func(d mp4Box) error {
				// A data box: type indicator and locale (8 bytes), then the value.
				if d.typ == "data" && d.end-d.body > 8 {
					return w.zero(d.body+8, d.end)
				}
				return nil
			})
		})
	})
}
