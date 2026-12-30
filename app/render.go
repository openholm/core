package app

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"openholm.com/core/module"
	"openholm.com/core/rendercache"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// renderer looks up themes on the App at request time: modules get it
// during Register, before the themes are loaded.
type renderer struct{ app *App }

// Render implements module.Renderer.
func (rd renderer) Render(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	rd.RenderFirst(w, r, status, []string{name}, data)
}

// RenderFirst implements module.Renderer.
func (rd renderer) RenderFirst(w http.ResponseWriter, r *http.Request, status int, names []string, data any) {
	s, ok := site.FromContext(r.Context())
	if !ok {
		slog.ErrorContext(r.Context(), "render: no site in request context", "templates", names)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if rd.toPrefixed(w, r, s, status) {
		return
	}
	t := rd.app.themes()[s.Theme]
	if t == nil {
		slog.ErrorContext(r.Context(), "render: theme not installed", "theme", s.Theme, "site", s.ID)
		markAnswered(r.Context()) // the reason, not the plain text errorPages would give without a theme
		http.Error(w, fmt.Sprintf("theme %q is not installed", s.Theme), http.StatusInternalServerError)
		return
	}
	rd.app.refreshAssets(t)
	name, ok := t.First(names...)
	if !ok {
		slog.ErrorContext(r.Context(), "render: no template defined", "theme", s.Theme, "templates", names)
		rd.errorPage(w, r)
		return
	}
	// Buffer the whole page so a failing template leaks no partial HTML.
	var buf bytes.Buffer
	preview := isPreview(r.Context())
	if preview {
		// A draft is never public. /_preview/ bypasses the render cache today, so this is a no-op kept on purpose: a
		// preview served through the cache some day must still never be stored.
		rendercache.NoStore(r.Context())
	}
	h := newViewHelpers(r.Context(), rd.app.settings, s.ID, preview)
	h.theme, h.site, h.menus, h.pages, h.app = t, s, rd.app.menus, rd.app.resolvePage, rd.app
	h.requestPath = requestPath(r)
	view := module.View{Site: s, Data: data, Preview: preview, Locale: site.LocaleFrom(r.Context()), H: h}
	var warnings []string // deprecations met (dev)
	var err error
	if rd.app.dev != nil {
		warnings, err = rd.app.devExecute(t, &buf, name, view)
	} else {
		err = t.Execute(&buf, name, view)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "render failed", "theme", s.Theme, "template", name, "err", err)
		if rd.app.dev != nil {
			markAnswered(r.Context())
			rd.app.devExecError(w, t, name, err)
			return
		}
		rd.errorPage(w, r)
		return
	}
	page := buf.Bytes()
	if preview {
		page = markPreview(page, rd.app.adminOrigin(), rd.guestBarHTML(r.Context(), h, t))
	} else if status >= 200 && status < 300 {
		page = rd.app.preconnect(page) // before the snippet, which may hold a "</head" of its own
		// Analytics go on public pages only: never in a preview, a 404, a 500 or any other error page. The theme of a
		// theme test goes directly before the snippet, which reads it, and is there without one too.
		head := themeTestScript(site.VariantFrom(r.Context()))
		if snippet, _ := h.Setting("analytics.snippet").(string); strings.TrimSpace(snippet) != "" {
			if head != "" {
				head += "\n"
			}
			head += snippet
		}
		if head != "" {
			page = injectHead(page, head)
		}
	}
	if rd.app.dev != nil {
		page = rd.app.injectDevPage(page, s.Theme, warnings) // the script is served by the openholm dev supervisor
	}
	markAnswered(r.Context()) // a page the theme rendered goes out with its status, a 500 too
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(page)
}

// fallbacksTriedKey marks the context of a request whose fallbacks toPrefixed already ran: a fallback that renders
// the same request again gets the 302, not another round of fallbacks.
type fallbacksTriedKey struct{}

// toPrefixed answers a page about to be rendered at an address without a language segment on a prefixed site
// ("/about" where the pages live at "/en/about") and reports whether it did: a module's fallback when one answers
// (a manual redirect from that exact path wins), else 302 to the address in the default language, query kept. Only
// a 2xx GET or HEAD outside a preview is sent on: a 404, a 500 and a form's POST render where they are.
func (rd renderer) toPrefixed(w http.ResponseWriter, r *http.Request, s site.Site, status int) bool {
	ctx := r.Context()
	if s.URLMode != site.URLPrefixed || !site.Unprefixed(ctx) || status/100 != 2 ||
		(r.Method != http.MethodGet && r.Method != http.MethodHead) || isPreview(ctx) {
		return false
	}
	if ctx.Value(fallbacksTriedKey{}) == nil &&
		rd.fallback(w, r.WithContext(context.WithValue(ctx, fallbacksTriedKey{}, true))) {
		return true
	}
	markAnswered(ctx)
	rendercache.NoStore(ctx)
	// The escaped path keeps the Location what the client sent; leading slashes collapse so it can never name
	// another host ("//x").
	loc := site.PublicURL(s, s.DefaultLocale, "/"+strings.TrimLeft(r.URL.EscapedPath(), "/"), false)
	if r.URL.RawQuery != "" {
		loc += "?" + r.URL.RawQuery
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Location", loc)
	w.WriteHeader(http.StatusFound)
	return true
}

// NotFound implements module.Renderer.
func (rd renderer) NotFound(w http.ResponseWriter, r *http.Request) {
	if rd.fallback(w, r) {
		return
	}
	rd.notFoundPage(w, r)
}

// fallback runs the fallbacks of the modules on for the request site in order and reports whether one answered.
func (rd renderer) fallback(w http.ResponseWriter, r *http.Request) bool {
	for _, f := range rd.app.fallbacks {
		if !rd.app.moduleOnFor(r, f.module) {
			continue // the module is off on the request site
		}
		if f.h(w, r) {
			return true
		}
	}
	return false
}

// noRoute answers a request no route matched: a module's fallback, else at / the theme's "empty" page (no
// module answers the home page, so the site has no content), else the 404. A module that has / and finds no
// page there answers with NotFound: a 404, not the empty page.
func (rd renderer) noRoute(w http.ResponseWriter, r *http.Request) {
	if rd.fallback(w, r) {
		return
	}
	if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		s, _ := site.FromContext(r.Context())
		if t := rd.app.themes()[s.Theme]; t != nil && t.Has("empty") {
			rendercache.NoStore(r.Context()) // the first page published replaces it
			rd.Render(w, r, http.StatusOK, "empty", nil)
			return
		}
	}
	rd.notFoundPage(w, r)
}

// notFoundPage answers 404 with the theme's "404" template, or a plain 404 when the theme has none;
// no fallback runs (a hidden language, a ?locale= URL).
func (rd renderer) notFoundPage(w http.ResponseWriter, r *http.Request) {
	s, _ := site.FromContext(r.Context())
	if t := rd.app.themes()[s.Theme]; t != nil && t.Has("404") {
		rd.Render(w, r, http.StatusNotFound, "404", nil)
		return
	}
	http.NotFound(w, r)
}

// preconnect adds to the head of a page that names the public media host the link that opens the connection to it. The
// rendered bytes decide, so media in a cached fragment counts.
func (a *App) preconnect(page []byte) []byte {
	if a.mediaBase == "" {
		return page
	}
	origin := a.cfg.S3.PublicURL
	if !bytes.Contains(page, []byte(origin+"/")) { // not a longer host's beginning
		return page
	}
	return injectHead(page, `<link rel="preconnect" href="`+template.HTMLEscapeString(origin)+`">`)
}

// injectHead puts snippet before the first </head> (not </header>); a page without one is left alone.
func injectHead(page []byte, snippet string) []byte {
	for from := 0; ; {
		i := indexFold(page, "</head", from)
		if i < 0 {
			return page
		}
		if j := i + len("</head"); j < len(page) {
			switch page[j] {
			case '>', ' ', '\t', '\n', '\r', '\f':
				return slices.Insert(page, i, []byte(snippet+"\n")...)
			}
		}
		from = i + 1
	}
}

// cachedFuncs builds the theme-bound cached: {{cached "footer" . .Locale}} executes the template with the
// data and keeps its HTML per site, theme, name and keys until an event drops the fragments. The data must
// be the page's View (the site comes from it); anything else, and a preview, executes every time. Images inside it
// are lazy unless an option makes them eager, on every page alike.
func (a *App) cachedFuncs(th theme.Handle) template.FuncMap {
	return template.FuncMap{"cached": func(name string, data any, keys ...any) (template.HTML, error) {
		v, ok := data.(module.View)
		h, _ := v.H.(*viewHelpers)
		exec := func() (template.HTML, error) {
			// A fragment is shown on many pages: its images ignore the page's first-image state.
			if h != nil {
				p := imagePageFrom(h.ctx)
				p.EnterFragment()
				defer p.LeaveFragment()
			}
			out, err := th.Execute(name, data)
			if err != nil {
				return "", fmt.Errorf("cached %q: %w", name, err)
			}
			return out, nil
		}
		if !ok || v.Preview || h == nil || h.theme == nil {
			return exec()
		}
		return a.cache.Fragment(h.ctx, v.Site.ID, h.theme.Manifest.ID, name, keys, exec)
	}}
}

// withSiteRequest puts the request and the resolver of public strings in the context (module.RequestFrom, module.Text).
func (a *App) withSiteRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, module.WithSiteRequest(r, a.publicText))
	})
}

// publicText is module.Text: the theme's string, else a module's, in the request language, then the default one.
func (a *App) publicText(ctx context.Context, key string, count ...int) string {
	s, ok := site.FromContext(ctx)
	if !ok {
		return key
	}
	return a.themes()[s.Theme].TLookup(a.overrides(ctx, s.ID), a.publicStrings, site.LocaleFrom(ctx), s.DefaultLocale, key, count...)
}

// isPublicString reports whether a module ships key as a public string, in any language.
func (a *App) isPublicString(key string) bool {
	for _, m := range a.publicStrings {
		if _, ok := m[key]; ok {
			return true
		}
	}
	return false
}

// rerenderingKey marks the context of a page rendered by rerender: a page that re-renders again gets false.
type rerenderingKey struct{}

// rerender is Registrar.Rerender: it serves GET path (with its query) on r's site through the public routes,
// bypassing the render cache, into a buffer, and sends it with status only when the page answered 200.
func (a *App) rerender(w http.ResponseWriter, r *http.Request, path string, status int, state any) bool {
	u, err := url.Parse(path)
	if err != nil || a.rerenderH == nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/") ||
		strings.HasPrefix(u.Path, "//") || strings.HasPrefix(u.Path, "/_") || r.Context().Value(rerenderingKey{}) != nil {
		return false
	}
	// A routing of its own: chi reuses a route context it finds, and that one is r's.
	ctx := context.WithValue(r.Context(), chi.RouteCtxKey, nil)
	ctx = context.WithValue(ctx, rerenderingKey{}, true)
	// Called from a GET page the cache serves, the re-render must neither read nor fill its fragments.
	ctx = rendercache.Detach(ctx)
	// The page rendered is not r's response: it must not mark r as answered for errorPages.
	ctx = context.WithValue(ctx, errorPageKey{}, nil)
	ctx = module.WithRerenderState(ctx, state)
	req := r.Clone(ctx)
	req.Method = http.MethodGet
	req.URL = &url.URL{Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery}
	req.RequestURI = req.URL.RequestURI()
	req.Body, req.ContentLength, req.Form, req.PostForm, req.MultipartForm = http.NoBody, 0, nil, nil, nil
	req.Header.Del("Content-Type")
	req.Header.Del("Content-Length")
	buf := &bufferedResponse{header: http.Header{}}
	a.rerenderH.ServeHTTP(buf, req)
	if buf.status != http.StatusOK {
		return false
	}
	rendercache.NoStore(r.Context()) // never stored, whatever route called it
	h := w.Header()
	for k, vs := range buf.header {
		h[k] = vs
	}
	h.Del("ETag")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(buf.body.Bytes())
	return true
}

// bufferedResponse holds a response until it is known to be wanted.
type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(code int) {
	if b.status == 0 {
		b.status = code
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(p)
}
