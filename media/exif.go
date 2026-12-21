package media

import (
	"bytes"
	"encoding/binary"
)

// tagOrientation is the EXIF orientation tag.
const tagOrientation = 0x0112

// exifOrientation reads the orientation (1…8) from an EXIF block (TIFF header and IFD0); anything
// missing or malformed is 1, upright.
func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(tiff[2:]) != 42 {
		return 1
	}
	ifd := int(bo.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 1
	}
	n := int(bo.Uint16(tiff[ifd:]))
	for i := range n {
		e := ifd + 2 + i*12
		if e+12 > len(tiff) {
			break
		}
		// SHORT, count 1: the value sits in the entry's first two value bytes.
		if bo.Uint16(tiff[e:]) == tagOrientation && bo.Uint16(tiff[e+2:]) == 3 && bo.Uint32(tiff[e+4:]) == 1 {
			if o := int(bo.Uint16(tiff[e+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 1
		}
	}
	return 1
}

// jpegExif returns the EXIF block of the first APP1 "Exif" segment before the image data, or nil.
func jpegExif(b []byte) []byte {
	for _, seg := range jpegHeaderSegments(b) {
		if seg.marker == 0xe1 && bytes.HasPrefix(seg.payload, []byte("Exif\x00\x00")) {
			return seg.payload[6:]
		}
	}
	return nil
}

// pngExif returns the data of the eXIf chunk, or nil.
func pngExif(b []byte) []byte {
	for _, c := range pngChunks(b) {
		if c.typ == "eXIf" {
			return c.data
		}
	}
	return nil
}

// webpExif returns the data of the EXIF chunk of an extended WebP, or nil.
func webpExif(b []byte) []byte {
	for _, c := range webpChunks(b) {
		if c.typ == "EXIF" {
			// Some writers keep the JPEG APP1 prefix.
			return bytes.TrimPrefix(c.data, []byte("Exif\x00\x00"))
		}
	}
	return nil
}

// fileOrientation is the EXIF orientation of a JPEG, PNG or WebP file by its MIME type.
func fileOrientation(b []byte, mime string) int {
	switch mime {
	case "image/jpeg":
		return exifOrientation(jpegExif(b))
	case "image/png":
		return exifOrientation(pngExif(b))
	case "image/webp":
		return exifOrientation(webpExif(b))
	}
	return 1
}
