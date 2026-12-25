package app

import (
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"

	"openholm.com/core/adminapi"
)

// extPrefix is where the admin host serves the module admin extensions: /assets/ext/<module>/<file of the build>.
const extPrefix = "/assets/ext/"

// extFiles returns the build of ext to serve and its entry's JS and CSS files: in dev, with the module's source dir
// known, read from <srcDir>/admin/dist on every call, so a rebuild shows without a restart; otherwise the embedded
// build parsed at start. A dev build that cannot be read falls back to the embedded one, with one warning until it reads
// again: a rebuild leaves it unreadable for a moment, and every request comes here.
func (a *App) extFiles(ext regExtension) (fsys fs.FS, js string, css []string) {
	if a.cfg.Dev && ext.srcDir != "" {
		dev := os.DirFS(filepath.Join(ext.srcDir, "admin", "dist"))
		js, css, err := parseViteManifest(dev, ext.entry)
		if err == nil {
			a.extUnread.Delete(ext.module)
			return dev, js, css
		}
		if _, warned := a.extUnread.LoadOrStore(ext.module, true); !warned {
			slog.Warn("admin extension: dev build not readable, serving the embedded one", "module", ext.module, "err", err)
		}
	}
	return ext.fsys, ext.js, ext.css
}

// extensionURLs lists the admin extensions of every module, by name, with the URLs the admin loads.
func (a *App) extensionURLs() map[string]adminapi.ManifestExtension {
	out := make(map[string]adminapi.ManifestExtension, len(a.extensions))
	for _, ext := range a.extensions {
		_, js, css := a.extFiles(ext)
		base := extPrefix + ext.module + "/"
		e := adminapi.ManifestExtension{Entry: base + js, CSS: make([]string, len(css))}
		for i, c := range css {
			e.CSS[i] = base + c
		}
		out[ext.module] = e
	}
	return out
}

// serveExtension serves one file of a module's admin extension. Only regular files under the build's assets/ dir
// are served (no index.html, no .vite/manifest.json), with long caching: Vite hashes their names. Anything else is
// 404, never the SPA page.
func (a *App) serveExtension(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	ext, ok := a.extensionOf(chi.URLParam(r, "module"))
	name := chi.URLParam(r, "*")
	if !ok || !fs.ValidPath(name) || !strings.HasPrefix(name, "assets/") {
		http.NotFound(w, r)
		return
	}
	fsys, _, _ := a.extFiles(ext)
	if st, err := fs.Stat(fsys, name); err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFileFS(w, r, fsys, name)
}
