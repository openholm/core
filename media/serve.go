package media

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"openholm.com/core/media/storage"
)

// cacheOriginal is the Cache-Control of an original on a site.
const cacheOriginal = "public, max-age=3600"

// ServeSite answers GET /_media/{pid}/{name} on a host of site siteID. name is the unescaped last path
// segment. Unknown, trashed and other sites' files are 404; a name other than the file's safe name
// answers 301 to the file's path.
func (s *Store) ServeSite(w http.ResponseWriter, r *http.Request, siteID int64, pid, name string) {
	it, err := s.Get(r.Context(), siteID, pid)
	if errors.Is(err, ErrNotFound) || (err == nil && it.Trashed()) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "media: serve", "pid", pid, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if name != it.FileName() {
		// Cached like the file: a later rename moves the target, so the redirect must not live forever.
		w.Header().Set("Cache-Control", cacheOriginal)
		http.Redirect(w, r, it.Path(), http.StatusMovedPermanently)
		return
	}
	s.Serve(w, r, it, http.Header{"Cache-Control": {cacheOriginal}})
}

// Serve writes the original of it with its type and ETag (the sha256), Range and conditional requests
// answered by http.ServeContent. SVG gets "Content-Security-Policy: sandbox", so a script in it never
// runs with the host's origin. extra (Cache-Control, Content-Disposition) is added only when the file is
// served; a missing original is 404 and a storage failure 500, both no-store.
func (s *Store) Serve(w http.ResponseWriter, r *http.Request, it Item, extra http.Header) {
	f, err := s.Open(r.Context(), it)
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		if errors.Is(err, storage.ErrNotFound) {
			slog.ErrorContext(r.Context(), "media: original missing", "pid", it.PID, "key", it.StorageKey)
			http.NotFound(w, r)
			return
		}
		slog.ErrorContext(r.Context(), "media: open", "pid", it.PID, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	h := w.Header()
	for k, v := range extra {
		h[k] = v
	}
	h.Set("Content-Type", it.MIME)
	h.Set("ETag", `"`+it.SHA256+`"`)
	h.Set("X-Content-Type-Options", "nosniff")
	if it.Kind == KindSVG {
		h.Set("Content-Security-Policy", "sandbox")
	}
	http.ServeContent(w, r, "", time.Time{}, f)
}
