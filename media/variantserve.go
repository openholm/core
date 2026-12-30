package media

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"openholm.com/core/theme"
)

// CacheVariant is the Cache-Control of a variant: its URL carries the hash of everything it is made of.
const CacheVariant = "public, max-age=31536000, immutable"

// ServeVariant answers GET /_media/{pid}/v/{preset}/{file} on a host of site siteID, presets being the site's.
// Only a named preset, a size of its srcset for this file and the current hash are served (never an
// arbitrary size from a URL); anything else is 404. A variant that is not on disk is fetched from the bucket when it is
// there and built otherwise, while the request waits.
func (s *Store) ServeVariant(w http.ResponseWriter, r *http.Request, siteID int64, pid, preset, file string, presets map[string]theme.Preset) {
	s.ServeVariantOf(w, r, siteID, pid, preset, file, []map[string]theme.Preset{presets})
}

// ServeVariantOf is ServeVariant for a site with several sets of presets, one per theme: the first set whose preset
// gives exactly this file answers.
func (s *Store) ServeVariantOf(w http.ResponseWriter, r *http.Request, siteID int64, pid, preset, file string,
	sets []map[string]theme.Preset) {
	s.serveVariant(w, r, siteID, pid, preset, file, sets, CacheVariant)
}

// ServeVariantWith is ServeVariant with another Cache-Control, for an address that does not carry the hash
// (/favicon.ico). The ETag is the variant's either way.
func (s *Store) ServeVariantWith(w http.ResponseWriter, r *http.Request, siteID int64, pid, preset, file string, presets map[string]theme.Preset, cacheControl string) {
	s.serveVariant(w, r, siteID, pid, preset, file, []map[string]theme.Preset{presets}, cacheControl)
}

func (s *Store) serveVariant(w http.ResponseWriter, r *http.Request, siteID int64, pid, preset, file string,
	sets []map[string]theme.Preset, cacheControl string) {
	it, err := s.Get(r.Context(), siteID, pid)
	if err != nil && !errors.Is(err, ErrNotFound) {
		slog.ErrorContext(r.Context(), "media: serve variant", "pid", pid, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	sizeStr, _, _ := strings.Cut(file, ".")
	size, serr := strconv.Atoi(sizeStr)
	if err != nil || it.Trashed() || serr != nil || strconv.Itoa(size) != sizeStr {
		http.NotFound(w, r)
		return
	}
	for _, presets := range sets {
		p, ok := presets[preset]
		if !ok {
			continue
		}
		if v, err := s.variantFor(it, p, size); err == nil && filepath.Base(v.path) == file {
			s.serveBuilt(w, r, it, v, http.Header{"Cache-Control": {cacheControl}})
			return
		}
	}
	http.NotFound(w, r)
}

// ServeThumb writes the admin's thumbnail of it: the admin-thumb variant of an image, else the original. extra
// (Cache-Control) is added either way.
func (s *Store) ServeThumb(w http.ResponseWriter, r *http.Request, it Item, extra http.Header) {
	p := theme.BuiltinPresets()[AdminThumb]
	v, err := s.variantFor(it, p, PrimarySize(p, it.Width, it.Height))
	if err != nil {
		s.Serve(w, r, it, extra)
		return
	}
	s.serveBuilt(w, r, it, v, extra)
}

// serveBuilt makes v for a request and writes it with its ETag and the headers in extra; it answers a failure itself.
func (s *Store) serveBuilt(w http.ResponseWriter, r *http.Request, it Item, v variant, extra http.Header) {
	f, err := s.openBuilt(r.Context(), it, v)
	if err != nil {
		if r.Context().Err() == nil {
			slog.ErrorContext(r.Context(), "media: build variant", "pid", it.PID, "preset", v.p.String(), "size", v.size, "err", err)
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "internal error", http.StatusInternalServerError)
		}
		return
	}
	defer f.Close()
	h := extra.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("ETag", `"`+strings.Split(filepath.Base(v.path), ".")[1]+`"`)
	serveOpened(w, r, f, v.p.MIME(), h)
}

// openBuilt makes v and opens its file. An upload or the purge may take the file between the two: then it is made
// again, once.
func (s *Store) openBuilt(ctx context.Context, it Item, v variant) (*os.File, error) {
	for again := false; ; again = true {
		if err := s.ensureVariant(ctx, it, v); err != nil {
			return nil, err
		}
		f, err := os.Open(v.path)
		if err == nil || again || !errors.Is(err, os.ErrNotExist) {
			return f, err
		}
	}
}

// ServeFile writes a built file (a variant) with its type and the headers in h; Range and conditional requests are answered
// by http.ServeContent.
func ServeFile(w http.ResponseWriter, r *http.Request, path, mime string, h http.Header) {
	f, err := os.Open(path)
	if err != nil {
		slog.ErrorContext(r.Context(), "media: open variant", "path", path, "err", err)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	serveOpened(w, r, f, mime, h)
}

// serveOpened is ServeFile for a file that is open.
func serveOpened(w http.ResponseWriter, r *http.Request, f *os.File, mime string, h http.Header) {
	for k, v := range h {
		w.Header()[http.CanonicalHeaderKey(k)] = v // "ETag" in a literal is not the canonical "Etag"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, f)
}
