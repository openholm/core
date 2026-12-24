package adminapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"openholm.com/core/brand"
	"openholm.com/core/media"
	"openholm.com/core/settings"
	"openholm.com/core/site"
)

// defaultProductName is what the admin calls itself while no name is set.
const defaultProductName = "Openholm"

// BrandInfo is the installation's name, note and images, for the screens that show before anyone has signed in.
type BrandInfo struct {
	Name        string  `json:"name" doc:"The product name the installation set; empty: the admin says Openholm"`
	LogoHasName bool    `json:"logoHasName" doc:"The logo already shows the name, so the name text is left out beside it"`
	SignInNote  string  `json:"signInNote" doc:"A short plain-text line for the sign-in screen; empty: none"`
	Logo        *string `json:"logo" doc:"Address of the logo; null when not set"`
	LogoDark    *string `json:"logoDark" doc:"Address of the logo for the dark theme; null when not set"`
	Favicon     *string `json:"favicon" doc:"Address of the favicon; null when not set"`
}

// brandKinds are the files /api/brand/{kind} serves: the settings key and the types it may hold.
var brandKinds = map[string]struct {
	key   string
	types []string
}{
	"logo":      {"logo", brand.LogoTypes},
	"logo-dark": {"logoDark", brand.LogoTypes},
	"favicon":   {"favicon", brand.FaviconTypes},
}

// loadBrand reads the installation's branding value; empty when nothing is saved or there is no settings store.
func loadBrand(ctx context.Context, d Deps) (map[string]any, error) {
	return loadGroup(ctx, d, 0, settings.BrandingGroup)
}

// loadGroup reads a settings group as a plain object; empty when the store is missing or the value is no object.
func loadGroup(ctx context.Context, d Deps, siteID int64, group string) (map[string]any, error) {
	if d.Settings == nil {
		return map[string]any{}, nil
	}
	raw, err := d.Settings.Get(ctx, siteID, group)
	if err != nil {
		return nil, err
	}
	var v map[string]any
	if json.Unmarshal(raw, &v) != nil || v == nil {
		return map[string]any{}, nil
	}
	return v, nil
}

// brandData is the data URL of the image under key; "" when it is not set.
func brandData(v map[string]any, key string) string {
	img, _ := v[key].(map[string]any)
	s, _ := img["data"].(string)
	return s
}

// brandAccents are the two colours of a branding value ("" when not set).
func brandAccents(v map[string]any) (accent, accentDark string) {
	accent, _ = v["accent"].(string)
	accentDark, _ = v["accentDark"].(string)
	return accent, accentDark
}

// productName is the installation's name for itself: branding.name, or Openholm.
func (d Deps) productName(ctx context.Context) string {
	v, err := loadBrand(ctx, d)
	if err != nil {
		slog.WarnContext(ctx, "adminapi: brand name unreadable", "err", err)
		return defaultProductName
	}
	return productNameOf(v)
}

// brandName is the installation's name when one is set, else "": for texts that stay as they are with no name.
func (d Deps) brandName(ctx context.Context) string {
	v, err := loadBrand(ctx, d)
	if err != nil {
		slog.WarnContext(ctx, "adminapi: brand name unreadable", "err", err)
		return ""
	}
	name, _ := v["name"].(string)
	return strings.TrimSpace(name)
}

func productNameOf(v map[string]any) string {
	if name, _ := v["name"].(string); strings.TrimSpace(name) != "" {
		return strings.TrimSpace(name)
	}
	return defaultProductName
}

// brandInfo is the BrandInfo of a branding value.
func brandInfo(v map[string]any) BrandInfo {
	info := BrandInfo{LogoHasName: v["logoHasName"] == true}
	info.Name, _ = v["name"].(string)
	info.Name = strings.TrimSpace(info.Name)
	info.SignInNote, _ = v["signInNote"].(string)
	for kind, dst := range map[string]**string{"logo": &info.Logo, "logo-dark": &info.LogoDark, "favicon": &info.Favicon} {
		if data := brandData(v, brandKinds[kind].key); data != "" {
			url := "/api/brand/" + kind + "?v=" + brandVersion(data)
			*dst = &url
		}
	}
	return info
}

// brandVersion is the cache-busting version of an image: the start of its data URL's hash.
func brandVersion(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])[:12]
}

// BrandHandler serves the installation's appearance without a session: the sign-in screen needs it before anyone is
// known. It only reads: /api/brand.css and /api/brand/{logo|logo-dark|favicon}.
func BrandHandler(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/brand.css", func(w http.ResponseWriter, r *http.Request) {
		v, err := loadBrand(r.Context(), d)
		if err != nil {
			slog.ErrorContext(r.Context(), "adminapi: brand css", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		css := ""
		if t, ok := brand.Derive(brandAccents(v)); ok {
			css = brand.CSS(t)
		}
		sum := sha256.Sum256([]byte(css))
		etag := `"` + hex.EncodeToString(sum[:])[:16] + `"`
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", etag)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte(css))
	})
	mux.HandleFunc("GET /api/brand/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind, ok := brandKinds[r.PathValue("kind")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		v, err := loadBrand(r.Context(), d)
		if err != nil {
			slog.ErrorContext(r.Context(), "adminapi: brand file", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		data := brandData(v, kind.key)
		if data == "" {
			http.NotFound(w, r)
			return
		}
		mime, body, err := brand.DecodeImage(data)
		if err != nil || !slices.Contains(kind.types, mime) {
			http.NotFound(w, r)
			return
		}
		// An SVG may carry script: serve it sanitised, and sandboxed besides.
		if mime == "image/svg+xml" {
			if body, err = media.SanitizeSVG(body); err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Security-Policy", "sandbox")
		}
		w.Header().Set("Content-Type", mime)
		// Only the address the page was given may be kept for a year; an old or missing version is revalidated.
		if r.URL.Query().Get("v") == brandVersion(data) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(body)
	})
	return mux
}

// etagMatches reports whether an If-None-Match header names etag (weak or strong, or *).
func etagMatches(header, etag string) bool {
	for _, p := range strings.Split(header, ",") {
		p = strings.TrimPrefix(strings.TrimSpace(p), "W/")
		if p == etag || p == "*" {
			return true
		}
	}
	return false
}

// ManifestBrand is what one site changes about the admin's look; absent when it changes nothing.
type ManifestBrand struct {
	Logo        *ManifestBrandLogo `json:"logo,omitempty" doc:"The site's logo, a file of its media library; absent: the installation's"`
	LogoDark    *ManifestBrandLogo `json:"logoDark,omitempty" doc:"The site's logo for the dark theme; absent: its logo, else the installation's"`
	LogoHasName bool               `json:"logoHasName" doc:"The site's logo already shows the name; counts only when the site's logo is shown"`
	Tokens      *ManifestTokens    `json:"tokens,omitempty" doc:"The colour tokens derived from the site's accent; absent: the installation's"`
}

// ManifestBrandLogo is a library file; the admin builds its address from the site and these two.
type ManifestBrandLogo struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// ManifestTokens are colour tokens by theme, keyed without the --openholm-color- prefix.
type ManifestTokens struct {
	Light map[string]string `json:"light" nullable:"false"`
	Dark  map[string]string `json:"dark" nullable:"false"`
}

// siteBrand reads the site's override; nil when it changes nothing. A logo in the trash or gone from the library is
// left out, so the admin falls back to the installation's.
func siteBrand(ctx context.Context, d Deps, st site.Site) (*ManifestBrand, error) {
	v, err := loadGroup(ctx, d, st.ID, settings.SiteBrandingGroup)
	if err != nil {
		return nil, err
	}
	out := &ManifestBrand{}
	for key, dst := range map[string]**ManifestBrandLogo{"logo": &out.Logo, "logoDark": &out.LogoDark} {
		ref, _ := v[key].(map[string]any)
		id, _ := ref["id"].(string)
		if id == "" || d.Media == nil {
			continue
		}
		it, err := d.Media.Get(ctx, st.ID, id)
		if err != nil {
			if errors.Is(err, media.ErrNotFound) {
				continue
			}
			return nil, err
		}
		if !it.Trashed() {
			*dst = &ManifestBrandLogo{ID: it.PID, Version: it.Version()}
		}
	}
	out.LogoHasName = (out.Logo != nil || out.LogoDark != nil) && v["logoHasName"] == true
	accent, accentDark := brandAccents(v)
	if accent == "" && accentDark != "" {
		// Not set means the installation's: a dark-only site keeps the installation's light accent.
		inst, err := loadBrand(ctx, d)
		if err != nil {
			return nil, err
		}
		accent, _ = brandAccents(inst)
	}
	if t, ok := brand.Derive(accent, accentDark); ok {
		out.Tokens = &ManifestTokens{Light: t.Light, Dark: t.Dark}
	}
	if out.Logo == nil && out.LogoDark == nil && out.Tokens == nil {
		return nil, nil
	}
	return out, nil
}
