package media

import (
	"bytes"
	"net/http"
	"strings"
)

// mp4Brands are the ftyp major brands taken as MP4 video. QuickTime ("qt  "), audio (M4A), HEIF/AVIF
// images and other ISO media files are not.
var mp4Brands = map[string]bool{
	"isom": true, "iso2": true, "iso3": true, "iso4": true, "iso5": true, "iso6": true,
	"mp41": true, "mp42": true, "avc1": true, "M4V ": true, "M4VH": true, "M4VP": true,
}

// detect returns the kind and MIME type of a file from its first bytes (up to 4 KB): JPEG, PNG and GIF
// by http.DetectContentType, WebP, MP4 and SVG by their own signatures. Anything else is ErrUnsupported.
// The file name is never looked at.
func detect(head []byte) (kind, mime string, err error) {
	switch {
	case isWebP(head):
		return KindImage, "image/webp", nil
	case isMP4(head):
		return KindVideo, "video/mp4", nil
	}
	switch http.DetectContentType(head) {
	case "image/jpeg":
		return KindImage, "image/jpeg", nil
	case "image/png":
		return KindImage, "image/png", nil
	case "image/gif":
		return KindGIF, "image/gif", nil
	case "application/pdf":
		return KindPDF, "application/pdf", nil
	}
	if isSVG(head) {
		return KindSVG, "image/svg+xml", nil
	}
	return "", "", ErrUnsupported
}

// isWebP matches "RIFF" <size> "WEBP" followed by a VP8, VP8L or VP8X chunk.
func isWebP(b []byte) bool {
	return len(b) >= 16 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" && string(b[12:15]) == "VP8"
}

// isMP4 matches an ISO media file whose ftyp box comes first with an MP4 major brand.
func isMP4(b []byte) bool {
	return len(b) >= 12 && string(b[4:8]) == "ftyp" && mp4Brands[string(b[8:12])]
}

// isSVG skips a BOM, white space, the XML declaration, processing instructions, comments and a DOCTYPE,
// then wants the root element <svg. The full check is sanitizeSVG's.
func isSVG(b []byte) bool {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	for {
		b = bytes.TrimLeft(b, " \t\r\n")
		var end int
		switch {
		case bytes.HasPrefix(b, []byte("<?")):
			end = indexAfter(b, "?>")
		case bytes.HasPrefix(b, []byte("<!--")):
			end = indexAfter(b, "-->")
		case bytes.HasPrefix(b, []byte("<!DOCTYPE")):
			end = doctypeEnd(b)
		default:
			rest := string(b)
			return strings.HasPrefix(rest, "<svg") && len(rest) > 4 && strings.ContainsRune(" \t\r\n/>", rune(rest[4]))
		}
		if end < 0 {
			return false
		}
		b = b[end:]
	}
}

// indexAfter is the index just past the first sep in b, or -1.
func indexAfter(b []byte, sep string) int {
	i := bytes.Index(b, []byte(sep))
	if i < 0 {
		return -1
	}
	return i + len(sep)
}

// doctypeEnd is the index just past a DOCTYPE's closing ">", skipping an internal subset in brackets,
// or -1.
func doctypeEnd(b []byte) int {
	depth := 0
	for i, c := range b {
		switch c {
		case '[':
			depth++
		case ']':
			depth--
		case '>':
			if depth <= 0 {
				return i + 1
			}
		}
	}
	return -1
}
