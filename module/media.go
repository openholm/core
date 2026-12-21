package module

import (
	"context"
	"io"
	"sync"

	"openholm.com/core/media/kinds"
)

// MediaInfo is what a module may read of a file of a site.
type MediaInfo struct {
	PID  string
	Kind string // image, gif, svg, pdf or video
	MIME string
	Name string // display name, as uploaded
	// URL is where the request's page loads the original from: /_media/<pid>/<safe name> on the site's hosts, or an absolute
	// address on the public media host (storage s3 with a public URL, a published page). Print it as it is.
	URL string
	// Width and Height in pixels; 0 when unknown (PDF, video).
	Width, Height int
	Color         string // dominant colour "#rrggbb"; "" when none
	FocalX        float64
	FocalY        float64
	// Hidden files are left out of pickers and still served; a trashed file is not served.
	Hidden, Trashed bool
	// DefaultAlt is the file's default alt text by language code.
	DefaultAlt map[string]string
	// Caption is the file's caption by language code.
	Caption map[string]string
	// PosterPID is a video's poster image; "" for none.
	PosterPID string
}

// MediaVariant is one file of a picture: its URL, a path on the site's hosts or an absolute address on the public media
// host as MediaInfo.URL, and size in pixels (0 when unknown).
type MediaVariant struct {
	URL           string
	Width, Height int
}

// MediaSrcset is a file through a preset: Src is the size shown by default (src, width, height), Sizes every
// size of the srcset, smallest first. A file without variants (SVG, GIF) has its original as Src and no Sizes. The URLs
// may mix the public media host (what is uploaded there) and the site's own.
type MediaSrcset struct {
	Src   MediaVariant
	Sizes []MediaVariant
}

// MediaRef is a media field value resolved for one request: what the img func prints. Modules get one from
// MediaLookup.Resolve, templates from .Media; nil means nothing to show.
type MediaRef struct {
	MediaInfo
	// Alt is the use's alt text, else the file's default alt in the request language.
	Alt string
	// Caption is the file's caption in the request language, else in the site's default language.
	Caption string
	// LCP marks the page's main image: it loads eagerly with high priority.
	LCP  bool
	Dark *MediaRef // the dark version of a pair, or nil
	// Poster is a video's poster image, resolved like the video; nil for none.
	Poster *MediaRef
	// Srcset gives the file through a preset of its site; ok is false for a preset the site does not have.
	Srcset func(preset string) (set MediaSrcset, ok bool) `json:"-"`
	// Page is the image state of the request that resolved it; nil outside a request.
	Page *ImagePage `json:"-"`
}

// Picture reports whether img can show the file: an image, a GIF or an SVG.
func (r *MediaRef) Picture() bool { return r != nil && kinds.IsPicture(r.Kind) }

// Src is the default size of the file through preset (the src img prints): a variant, or the original of a file
// without variants. Zero for a preset the site does not have.
func (r *MediaRef) Src(preset string) MediaVariant {
	if r == nil {
		return MediaVariant{}
	}
	if r.Srcset == nil {
		return MediaVariant{URL: r.URL, Width: r.Width, Height: r.Height}
	}
	set, _ := r.Srcset(preset)
	return set.Src
}

// ImagePage is the image state of one page render: the first image of the page loads eagerly, unless the page
// marks its main image itself (a value with "lcp": true). Safe for concurrent use; one per request.
type ImagePage struct {
	mu       sync.Mutex
	seen     bool // an image was printed
	marked   bool // a value marked lcp was resolved
	fragment int  // depth of cached fragments being rendered
}

// EnterFragment starts the render of a cached fragment: until LeaveFragment, images ignore the page's state (a
// fragment is stored once and shown on many pages), so they are lazy unless marked, and take no first-image priority.
func (p *ImagePage) EnterFragment() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.fragment++
	p.mu.Unlock()
}

// LeaveFragment ends what EnterFragment started.
func (p *ImagePage) LeaveFragment() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.fragment > 0 {
		p.fragment--
	}
	p.mu.Unlock()
}

// MarkLCP records that the page marks its main image, so no other image takes the first-image priority.
func (p *ImagePage) MarkLCP() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.marked = true
	p.mu.Unlock()
}

// Eager reports whether the next image of the page loads eagerly: always when marked (an LCP value or an
// explicit "eager"); otherwise only the page's first image, when the page marks none. Inside a cached fragment only
// the mark counts.
func (p *ImagePage) Eager(marked bool) bool {
	if p == nil {
		return marked
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fragment > 0 {
		return marked
	}
	first := !p.seen
	p.seen = true
	return marked || (first && !p.marked)
}

// MediaLookup reads the sites' files for modules (read-only). Registrar.Media returns the core's. Every call made
// with a request's ctx tags the page "media:<pid>" for the render cache, so a change of the file, or of what of it is on
// the public media host, drops it. In a draft preview every URL is the site's own.
type MediaLookup interface {
	// Lookup describes the site's file pid; ok is false for an unknown pid or another site's file. A trashed file
	// is returned with Trashed set.
	Lookup(ctx context.Context, siteID int64, pid string) (MediaInfo, bool)
	// Variants gives the file through the site's preset. ok is false for an unknown preset, a trashed file and a
	// file that is not an image.
	Variants(ctx context.Context, siteID int64, pid, preset string) (MediaSrcset, bool)
	// Resolve turns a media field value ({"id", "alt", "dark"?, "lcp"?}), a pid or a MediaRef into what img prints,
	// for the request in ctx: the page is tagged "media:<pid>" for the render cache. An unknown, trashed or other
	// site's file is nil (logged once).
	Resolve(ctx context.Context, siteID int64, v any) *MediaRef
}

// MediaResolver resolves a media field value for one request: a module building template data (the blocks
// module's views) is given one bound to the request's ctx and site.
type MediaResolver func(v any) *MediaRef

// MediaWriter stores and reads the sites' files for modules that move content between installations (import,
// export). Registrar.MediaWriter returns the core's: its uploads go through the same checks as the admin's
// (type from the bytes, metadata stripped, size and pixel limits) and publish media.uploaded for a new file.
type MediaWriter interface {
	// Upload stores body as a new file of the site named name; by is the uploader's user id (0: none). dup is true,
	// and pid the existing file's, when the site already has the same bytes among its live files; nothing is
	// stored then. A body over media.MaxSize is media.ErrTooLarge; other refusals are the errors of media.Store.Upload
	// (media.ErrUnsupported, media.ErrTooManyPixels, ...).
	Upload(ctx context.Context, siteID int64, name string, body io.Reader, by int64) (pid string, dup bool, err error)
	// FromURL fetches rawURL and uploads it as Upload does, named by the last segment of its final address and
	// credited with its host in every language of the site that has no credit. The address must be https and public,
	// also after redirects (media.ErrURLRefused); any other failure to get the file is media.ErrURLFailed.
	FromURL(ctx context.Context, siteID int64, rawURL string, by int64) (pid string, dup bool, err error)
	// Open reads the original of the site's file pid, from the local disk or the bucket, whichever stores it; name
	// is its display name. The caller closes body. An unknown pid, a trashed file and another site's file are
	// media.ErrNotFound.
	Open(ctx context.Context, siteID int64, pid string) (body io.ReadCloser, name string, err error)
}
