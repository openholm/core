package app

import (
	"context"
	"errors"
	"html"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"

	"github.com/go-chi/chi/v5"

	"openholm.com/core/module"
	"openholm.com/core/preview"
	"openholm.com/core/site"
)

// previewKey marks a request context as a draft preview; the renderer then marks the page.
type previewKey struct{}

func isPreview(ctx context.Context) bool {
	v, _ := ctx.Value(previewKey{}).(bool)
	return v
}

// adminOrigin is the origin the admin page runs on; "" when the admin is off.
func (a *App) adminOrigin() string {
	if a.cfg.AdminHost == "" {
		return ""
	}
	return site.Origin(a.cfg.AdminHost, a.cfg.DevAdminPort)
}

// cspHost matches a host that is safe to put into a CSP source list.
var cspHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// siteOrigins lists the origins of every site host, for the admin's frame-src.
// A failed lookup gives none: the admin then frames nothing.
func (a *App) siteOrigins(r *http.Request) []string {
	hosts, err := a.sites.AllHosts(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "admin: site hosts for frame-src", "err", err)
		return nil
	}
	var out []string
	for _, h := range hosts {
		if cspHost.MatchString(h) {
			out = append(out, site.Origin(h, a.cfg.DevSitePort))
		}
	}
	return out
}

// collection returns the registered collection of type typ.
func (a *App) collection(typ string) (module.CollectionDef, bool) {
	for _, c := range a.collections {
		if c.def.Type == typ {
			return c.def, true
		}
	}
	return module.CollectionDef{}, false
}

// servePreview renders the draft a token names, on the token's own site only. Anything that
// does not lead to a live token for an existing entry of this site answers 410.
// ?theme=<id> renders it in another theme of the site's test; the cookie of the test counts for nothing here.
func (a *App) servePreview(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Referrer-Policy", "no-referrer")
	ancestors := "'none'"
	if o := a.adminOrigin(); o != "" {
		ancestors = o
	}
	h.Set("Content-Security-Policy", "frame-ancestors "+ancestors)

	ctx := r.Context()
	s, _ := site.FromContext(ctx)
	if theme := r.URL.Query().Get("theme"); slices.Contains(s.Themes(), theme) && a.themes()[theme] != nil {
		s.Theme = theme
		ctx = site.WithSite(ctx, s)
		r = r.WithContext(ctx)
	}
	tok, err := a.previews.Resolve(ctx, chi.URLParam(r, "token"), a.now())
	if errors.Is(err, preview.ErrExpired) {
		a.previewExpired(w, r)
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "preview: resolve token", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	def, ok := a.collection(tok.Type)
	if tok.SiteID != s.ID || !ok || def.Preview == nil {
		a.previewExpired(w, r)
		return
	}
	e, err := def.Impl.Get(ctx, s.ID, tok.EntryID)
	if errors.Is(err, module.ErrEntryNotFound) {
		a.previewExpired(w, r)
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "preview: load entry", "type", tok.Type, "entry", tok.EntryID, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// A preview has no language prefix: it renders in the entry's language.
	ctx = context.WithValue(ctx, previewKey{}, true)
	if e.Locale != "" {
		ctx = site.WithLocale(ctx, e.Locale)
	}
	// Only a share link shows the guest bar: the editor's own panel preview never does.
	if tok.Kind == preview.KindShare {
		ctx = context.WithValue(ctx, guestBarKey{}, a.guestBar(ctx, tok))
	}
	def.Preview(w, r.WithContext(ctx), e)
}

const expiredPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>Preview expired</title>
</head>
<body style="font-family:system-ui,sans-serif;display:grid;place-items:center;min-height:90vh;color:#444">
<p>This preview link has expired</p>
</body>
</html>
`

// previewExpired answers 410 with the theme's "preview-expired" template, else the core page.
func (a *App) previewExpired(w http.ResponseWriter, r *http.Request) {
	s, _ := site.FromContext(r.Context())
	if t := a.themes()[s.Theme]; t != nil && t.Has("preview-expired") {
		renderer{a}.Render(w, r, http.StatusGone, "preview-expired", nil)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusGone)
	io.WriteString(w, expiredPage)
}

// serveBridge serves the bridge script; under its current version it is cached for good.
func serveBridge(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	if r.URL.Query().Get("v") == preview.BridgeVersion {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	w.Write(preview.Bridge)
}

// markPreview adds the robots and referrer metas right after <head> (when there is one; the referrer
// meta repeats the Referrer-Policy header for links the page opens), the guest bar (when not nil) right after
// <body> (see bodyStart) and, when the admin is on, the bridge script before the last </body> (else at the end).
func markPreview(page []byte, adminOrigin string, bar []byte) []byte {
	if len(bar) > 0 {
		page = slices.Insert(page, bodyStart(page), bar...)
	}
	if i := headEnd(page); i >= 0 {
		page = slices.Insert(page, i, []byte(`<meta name="robots" content="noindex"><meta name="referrer" content="no-referrer">`)...)
	}
	if adminOrigin == "" {
		return page
	}
	tag := `<script src="/_openholm/bridge.js?v=` + preview.BridgeVersion + `" data-admin-origin="` +
		html.EscapeString(adminOrigin) + `" defer></script>`
	i := lastIndexFold(page, "</body")
	if i < 0 {
		i = len(page)
	}
	return slices.Insert(page, i, []byte(tag)...)
}

// headEnd is the index just after the first <head> start tag (any case, attributes allowed); -1 if none.
func headEnd(page []byte) int {
	for from := 0; ; {
		i := indexFold(page, "<head", from)
		if i < 0 || i+5 >= len(page) {
			return -1
		}
		switch page[i+5] {
		case '>', ' ', '\t', '\n', '\r', '\f', '/':
			for j := i + 5; j < len(page); j++ {
				if page[j] == '>' {
					return j + 1
				}
			}
			return -1
		}
		from = i + 5 // <header and the like
	}
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// matchFold reports whether b at i starts with s (lowercase ASCII), ignoring ASCII case.
func matchFold(b []byte, i int, s string) bool {
	for k := 0; k < len(s); k++ {
		if lowerASCII(b[i+k]) != s[k] {
			return false
		}
	}
	return true
}

func indexFold(b []byte, s string, from int) int {
	for i := from; i+len(s) <= len(b); i++ {
		if matchFold(b, i, s) {
			return i
		}
	}
	return -1
}

func lastIndexFold(b []byte, s string) int {
	for i := len(b) - len(s); i >= 0; i-- {
		if matchFold(b, i, s) {
			return i
		}
	}
	return -1
}
