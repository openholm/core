package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// manifestPath is the web manifest of a site with an icon.
const manifestPath = "/_openholm/manifest.webmanifest"

// iconVariant is the site icon through a built-in icon preset (PNG); ok is false for a file without variants (SVG).
func iconVariant(icon *module.MediaRef, preset string) (module.MediaVariant, bool) {
	set, ok := srcsetOf(icon, preset)
	if !ok || len(set.Sizes) == 0 {
		return module.MediaVariant{}, false
	}
	return set.Src, true
}

// faviconTags is the <link> tags of the site icon: 32 px icon and 180 px apple-touch icon (PNG variants), or the
// file as is when it has no variants (SVG), then the web manifest.
func faviconTags(icon *module.MediaRef) template.HTML {
	if !icon.Picture() {
		return ""
	}
	esc := template.HTMLEscapeString
	var lines []string
	if v, ok := iconVariant(icon, "icon-32"); ok {
		lines = append(lines, fmt.Sprintf(`<link rel="icon" type="image/png" sizes="%dx%d" href="%s">`, v.Width, v.Height, esc(v.URL)))
		if v, ok := iconVariant(icon, "icon-180"); ok {
			lines = append(lines, fmt.Sprintf(`<link rel="apple-touch-icon" sizes="%dx%d" href="%s">`, v.Width, v.Height, esc(v.URL)))
		}
	} else {
		lines = append(lines, fmt.Sprintf(`<link rel="icon" type="%s" href="%s">`, esc(icon.MIME), esc(icon.URL)))
	}
	lines = append(lines, `<link rel="manifest" href="`+manifestPath+`">`)
	return template.HTML(strings.Join(lines, "\n"))
}

type manifestIcon struct {
	Src   string `json:"src"`
	Sizes string `json:"sizes"`
	Type  string `json:"type"`
}

// serveFavicon answers /favicon.ico, which browsers ask for whatever the page links: the site icon's icon-32
// PNG, from the core also when it is uploaded. Its address never changes, so it is no-cache with the variant's ETag
// so a new icon shows at once. 404 for a site without an icon or with an icon that has no variants (SVG).
func (a *App) serveFavicon(w http.ResponseWriter, r *http.Request) {
	s, _ := site.FromContext(r.Context())
	h := newViewHelpers(r.Context(), a.settings, s.ID, false)
	h.app = a
	icon := h.Media("general.icon")
	if !icon.Picture() {
		http.NotFound(w, r)
		return
	}
	it, err := a.media.Get(r.Context(), s.ID, icon.PID)
	if err != nil && !errors.Is(err, media.ErrNotFound) {
		slog.ErrorContext(r.Context(), "favicon", "site", s.ID, "pid", icon.PID, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	const preset = "icon-32"
	presets := a.sitePresets(s.Theme)
	if err != nil || !it.HasVariants() {
		http.NotFound(w, r)
		return
	}
	// The name of the core's variant: the icon's own address may be the bucket's.
	file := path.Base(media.ItemSet(it, preset, presets[preset], media.Public{}).Src.URL)
	a.media.ServeVariantWith(w, r, s.ID, icon.PID, preset, file, presets, "no-cache")
}

// serveWebManifest answers the site's web manifest: its name and the 192 and 512 px icons; 404 without an icon.
func (a *App) serveWebManifest(w http.ResponseWriter, r *http.Request) {
	s, _ := site.FromContext(r.Context())
	h := newViewHelpers(r.Context(), a.settings, s.ID, false)
	h.app = a
	icon := h.Media("general.icon")
	if !icon.Picture() {
		http.NotFound(w, r)
		return
	}
	var icons []manifestIcon
	for _, preset := range []string{"icon-192", "icon-512"} {
		if v, ok := iconVariant(icon, preset); ok {
			icons = append(icons, manifestIcon{Src: v.URL, Sizes: fmt.Sprintf("%dx%d", v.Width, v.Height), Type: "image/png"})
		}
	}
	if len(icons) == 0 {
		icons = []manifestIcon{{Src: icon.URL, Sizes: "any", Type: icon.MIME}}
	}
	body, err := json.Marshal(struct {
		Name  string         `json:"name"`
		Icons []manifestIcon `json:"icons"`
	}{s.Name, icons})
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(body)
}
