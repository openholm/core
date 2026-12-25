package admin

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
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
// A built index.html (the app mounts on #root) carries the import map of the shared libraries that module
// extensions import; the policy allows that one inline script by its hash. A built page without a map is an error.
func Handler(frameSrc func(r *http.Request) []string) (http.Handler, error) {
	files := distFS
	policy, err := indexPolicy(files)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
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
				h.Set("Content-Security-Policy", policy+"; frame-src 'self' "+strings.Join(origins, " "))
			}
		}
		serveIndex(w, r, files)
	}), nil
}

const importMapOpen, scriptClose = `<script type="importmap">`, `</script>`

// indexPolicy is the policy of the pages: csp, plus a script-src that allows the import map of a built index.html
// by the sha256 of its exact text. The placeholder page of a checkout has no app and no map and keeps csp.
func indexPolicy(files fs.FS) (string, error) {
	page, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return "", fmt.Errorf("admin index: %w", err)
	}
	if !bytes.Contains(page, []byte(`id="root"`)) {
		return csp, nil
	}
	_, after, ok := bytes.Cut(page, []byte(importMapOpen))
	if !ok {
		return "", errors.New(`admin index: the built page has no import map (<script type="importmap">)`)
	}
	body, _, ok := bytes.Cut(after, []byte(scriptClose))
	if !ok {
		return "", errors.New("admin index: the import map is not closed")
	}
	sum := sha256.Sum256(body)
	return csp + "; script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'", nil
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
