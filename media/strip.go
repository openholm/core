package media

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// Lossless removal of metadata (EXIF, GPS, XMP, IPTC, comments, text chunks) from JPEG, PNG and WebP:
// only what the pixels and their colours need is kept, and anything after the image's end (a polyglot's
// payload) is dropped.

var errMalformed = errors.New("media: malformed image")

// segment is a JPEG marker segment: raw is the whole segment from its 0xFF marker on.
type segment struct {
	marker  byte
	payload []byte
	raw     []byte
}

// jpegHeaderSegments returns the marker segments from SOI up to the first SOS, stopping at anything
// malformed.
func jpegHeaderSegments(b []byte) []segment {
	var segs []segment
	if !bytes.HasPrefix(b, []byte{0xff, 0xd8}) {
		return nil
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		m := b[i+1]
		if m == 0xda || m == 0xd9 {
			break
		}
		if m == 0xff { // fill byte
			i++
			continue
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			break
		}
		segs = append(segs, segment{marker: m, payload: b[i+4 : i+2+n], raw: b[i : i+2+n]})
		i += 2 + n
	}
	return segs
}

// keepJPEGSegment reports whether a segment is needed to show the image: everything but APPn and COM,
// plus the JFIF header, ICC profiles and the Adobe colour transform.
func keepJPEGSegment(m byte, payload []byte) bool {
	switch {
	case m == 0xe0:
		return bytes.HasPrefix(payload, []byte("JFIF\x00"))
	case m == 0xe2:
		return bytes.HasPrefix(payload, []byte("ICC_PROFILE\x00"))
	case m == 0xee:
		return bytes.HasPrefix(payload, []byte("Adobe"))
	case m > 0xe0 && m <= 0xef, m == 0xfe:
		return false
	}
	return true
}

// stripJPEG returns b without its metadata segments and without anything after EOI. A JFIF thumbnail is
// dropped too.
func stripJPEG(b []byte) ([]byte, error) {
	if !bytes.HasPrefix(b, []byte{0xff, 0xd8}) {
		return nil, errMalformed
	}
	out := make([]byte, 0, len(b))
	out = append(out, 0xff, 0xd8)
	i := 2
	for {
		if i >= len(b) || b[i] != 0xff {
			return nil, errMalformed
		}
		for i < len(b) && b[i] == 0xff { // fill bytes
			i++
		}
		if i >= len(b) {
			return nil, errMalformed
		}
		m := b[i]
		i++
		switch {
		case m == 0xd9:
			return append(out, 0xff, 0xd9), nil
		case m >= 0xd0 && m <= 0xd7, m == 0x01: // markers without a length
			out = append(out, 0xff, m)
			continue
		}
		if i+2 > len(b) {
			return nil, errMalformed
		}
		n := int(binary.BigEndian.Uint16(b[i:]))
		if n < 2 || i+n > len(b) {
			return nil, errMalformed
		}
		seg, payload := b[i:i+n], b[i+2:i+n]
		i += n
		if !keepJPEGSegment(m, payload) {
			continue
		}
		if m == 0xe0 && len(payload) >= 14 && (payload[12] != 0 || payload[13] != 0) {
			// A JFIF header with a thumbnail: keep the header, drop the thumbnail.
			seg = append([]byte{0, 16}, payload[:14]...)
			seg[14], seg[15] = 0, 0
		}
		out = append(out, 0xff, m)
		out = append(out, seg...)
		if m != 0xda {
			continue
		}
		// Entropy-coded data runs to the next marker other than a stuffed 0xFF00 or a restart marker.
		j := i
		for ; j+1 < len(b); j++ {
			if b[j] == 0xff && b[j+1] != 0 && b[j+1] != 0xff && (b[j+1] < 0xd0 || b[j+1] > 0xd7) {
				break
			}
		}
		if j+1 >= len(b) {
			return nil, errMalformed
		}
		out = append(out, b[i:j]...)
		i = j
	}
}

// withJPEGSegments puts the ICC profile segments of src right after the SOI of enc (a JPEG just
// encoded, which has none).
func withJPEGSegments(enc, src []byte) []byte {
	var keep [][]byte
	for _, s := range jpegHeaderSegments(src) {
		if s.marker == 0xe2 && bytes.HasPrefix(s.payload, []byte("ICC_PROFILE\x00")) {
			keep = append(keep, s.raw)
		}
	}
	if len(keep) == 0 || len(enc) < 2 {
		return enc
	}
	out := append([]byte{}, enc[:2]...)
	for _, k := range keep {
		out = append(out, k...)
	}
	return append(out, enc[2:]...)
}

// chunk is a PNG or WebP (RIFF) chunk: raw is the whole chunk with its header (and CRC or padding).
type chunk struct {
	typ  string
	data []byte
	raw  []byte
}

const pngSignature = "\x89PNG\r\n\x1a\n"

// pngChunks returns the chunks up to and including IEND, stopping at anything malformed.
func pngChunks(b []byte) []chunk {
	var cs []chunk
	if !bytes.HasPrefix(b, []byte(pngSignature)) {
		return nil
	}
	for i := len(pngSignature); i+12 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[i:]))
		if n < 0 || n > len(b)-i-12 {
			break
		}
		c := chunk{typ: string(b[i+4 : i+8]), data: b[i+8 : i+8+n], raw: b[i : i+12+n]}
		cs = append(cs, c)
		i += 12 + n
		if c.typ == "IEND" {
			break
		}
	}
	return cs
}

// pngKeep are the ancillary chunks kept: transparency, colour, physical size and APNG animation.
var pngKeep = map[string]bool{
	"tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true, "iCCP": true, "cICP": true, "mDCV": true, "cLLI": true,
	"sBIT": true, "bKGD": true, "pHYs": true, "acTL": true, "fcTL": true, "fdAT": true,
}

// pngColour are the chunks that describe colours, carried over to a re-encoded PNG.
var pngColour = map[string]bool{"gAMA": true, "cHRM": true, "sRGB": true, "iCCP": true, "cICP": true}

// pngCritical are the critical chunks PNG defines.
var pngCritical = map[string]bool{"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true}

// stripPNG returns b with only its critical chunks and pngKeep, ending at IEND. An unknown critical chunk
// (upper-case first letter) makes the file malformed: a viewer must not show it, and Go's decoder skips it.
func stripPNG(b []byte) ([]byte, error) {
	cs := pngChunks(b)
	if len(cs) == 0 || cs[len(cs)-1].typ != "IEND" {
		return nil, errMalformed
	}
	out := append(make([]byte, 0, len(b)), pngSignature...)
	for _, c := range cs {
		switch {
		case pngCritical[c.typ] || pngKeep[c.typ]:
			out = append(out, c.raw...)
		case c.typ[0]&0x20 == 0:
			return nil, errMalformed
		}
	}
	return out, nil
}

// withPNGColour puts the colour chunks of src right after the IHDR of enc (a PNG just encoded).
func withPNGColour(enc, src []byte) []byte {
	var keep []byte
	for _, c := range pngChunks(src) {
		if pngColour[c.typ] {
			keep = append(keep, c.raw...)
		}
	}
	at := len(pngSignature) + 12 + 13 // after IHDR
	if len(keep) == 0 || len(enc) < at {
		return enc
	}
	out := append([]byte{}, enc[:at]...)
	out = append(out, keep...)
	return append(out, enc[at:]...)
}

// webpChunks returns the chunks of a WebP file's RIFF container, stopping at anything malformed.
func webpChunks(b []byte) []chunk {
	if !isWebP(b) {
		return nil
	}
	end := 8 + int(binary.LittleEndian.Uint32(b[4:]))
	if end > len(b) || end < 12 {
		end = len(b)
	}
	var cs []chunk
	for i := 12; i+8 <= end; {
		n := int(binary.LittleEndian.Uint32(b[i+4:]))
		if n < 0 || n > end-i-8 {
			break
		}
		next := i + 8 + n + n&1
		if next > end {
			next = end
		}
		cs = append(cs, chunk{typ: string(b[i : i+4]), data: b[i+8 : i+8+n], raw: b[i:next]})
		i = next
	}
	return cs
}

// webpKeep are the WebP chunks kept: image data, alpha, animation and the colour profile.
var webpKeep = map[string]bool{"VP8 ": true, "VP8L": true, "VP8X": true, "ALPH": true, "ANIM": true, "ANMF": true, "ICCP": true}

// stripWebP returns b without its EXIF, XMP and unknown chunks, the VP8X flags updated to match.
func stripWebP(b []byte) ([]byte, error) {
	cs := webpChunks(b)
	if len(cs) == 0 {
		return nil, errMalformed
	}
	out := append(make([]byte, 0, len(b)), "RIFF\x00\x00\x00\x00WEBP"...)
	for _, c := range cs {
		if !webpKeep[c.typ] {
			continue
		}
		at := len(out)
		out = append(out, c.raw...)
		if c.typ == "VP8X" && len(c.data) > 0 {
			out[at+8] &^= 0x08 | 0x04 // the EXIF and XMP flags
		}
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out, nil
}

// stripMetadata dispatches by MIME type.
func stripMetadata(b []byte, mime string) ([]byte, error) {
	switch mime {
	case "image/jpeg":
		return stripJPEG(b)
	case "image/png":
		return stripPNG(b)
	case "image/webp":
		return stripWebP(b)
	}
	return b, nil
}
