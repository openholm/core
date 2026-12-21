package admin

import (
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
)

// blob: lets the admin preview local files and capture a video's poster frame before upload.
const csp = "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// Handler serves the embedded SPA: /assets/* immutable, every other GET/HEAD is index.html with no-store.
// frameSrc, when not nil, lists the origins the page may frame (the sites' previews); the policy of
// index.html then gains a frame-src with them, after 'self' (the admin frames its own files, e.g. a PDF).
func Handler(frameSrc func(r *http.Request) []string) http.Handler {
	files := distFS
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Content-Type-Options", "nosniff")

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if name, ok := strings.CutPrefix(r.URL.Path, "/"); ok && strings.HasPrefix(name, "assets/") {
			serveAsset(w, r, files, name)
			return
		}
		if frameSrc != nil {
			if origins := frameSrc(r); len(origins) > 0 {
				h.Set("Content-Security-Policy", csp+"; frame-src 'self' "+strings.Join(origins, " "))
			}
		}
		serveIndex(w, r, files)
	})
}

// serveAsset serves one file under assets/; a missing path or a directory is 404, never index.html.
func serveAsset(w http.ResponseWriter, r *http.Request, files fs.FS, name string) {
	if !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	if st, err := fs.Stat(files, name); err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFileFS(w, r, files, name)
}

func serveIndex(w http.ResponseWriter, r *http.Request, files fs.FS) {
	f, err := files.Open("index.html")
	if err != nil {
		slog.Error("admin index", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	io.Copy(w, f)
}
