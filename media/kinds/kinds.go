// Package kinds names the kinds of media file. It has no dependencies, so the module contracts (package module) can
// use it without pulling in the media store and its codecs.
package kinds

// Kinds of file.
const (
	Image = "image"
	GIF   = "gif"
	SVG   = "svg"
	PDF   = "pdf"
	Video = "video"
)

// IsPicture reports whether files of kind are pictures: shown by img, and needing alt text where used.
func IsPicture(kind string) bool { return kind == Image || kind == GIF || kind == SVG }
