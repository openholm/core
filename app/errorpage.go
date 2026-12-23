package app

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"runtime/debug"

	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// errorView is what the theme's "500" template receives. It has nothing that reads the database (no Setting, Menu,
// Media, Favicons or ModuleOn): the failure may be the database. A template calling one fails, and the visitor gets
// the plain text. URL only builds an address from the request site: no read.
type errorView struct {
	// Locale is the language of the request, as in module.View.
	Locale string
	// SiteName is the site's name.
	SiteName string

	theme         *theme.Theme
	over, extra   theme.Strings // the site's overrides; the core's and modules' strings
	defaultLocale string
	site          site.Site // the request site, as the middleware loaded it: no database read here
}

// T is the theme's string for key in the request language, else a module's public string; same fallbacks as the
// T of module.View.
func (v errorView) T(key string, count ...int) string {
	return v.theme.TLookup(v.over, v.extra, v.Locale, v.defaultLocale, key, count...)
}

// URL is the address of path (a page address within its language: "/", "/about") in locale, in the site's URL mode;
// the same contract as the URL of module.View: "/en/" on a prefixed site, "/" on an unprefixed one.
func (v errorView) URL(locale, path string) string {
	return site.PublicURL(v.site, locale, path, false)
}

// errorPage answers 500 with the theme's "500" template: never stored, never with analytics. A request without a
// site, a theme without the template or a template that fails gets the plain text "internal error".
func (rd renderer) errorPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	markAnswered(ctx)
	h := w.Header()
	h.Del("Content-Length")
	h.Set("Cache-Control", "no-store")
	page, ok := rd.errorHTML(ctx)
	if !ok {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	w.Write(page)
}

// errorHTML executes the "500" template of the theme of the request site; ok is false when there is none or it fails.
func (rd renderer) errorHTML(ctx context.Context) (page []byte, ok bool) {
	s, ok := site.FromContext(ctx)
	if !ok {
		return nil, false
	}
	t := rd.app.themes()[s.Theme]
	if t == nil || !t.Has("500") {
		return nil, false
	}
	rd.app.refreshAssets(t)
	v := errorView{Locale: site.LocaleFrom(ctx), SiteName: s.Name, theme: t, over: rd.app.overrides(ctx, s.ID), extra: rd.app.publicStrings,
		defaultLocale: s.DefaultLocale, site: s}
	var buf bytes.Buffer
	if err := t.Execute(&buf, "500", v); err != nil {
		slog.ErrorContext(ctx, "render failed", "theme", s.Theme, "template", "500", "err", err)
		return nil, false
	}
	page = buf.Bytes()
	if rd.app.dev != nil {
		page = rd.app.injectDevPage(page, s.Theme, nil)
	}
	return page, true
}

// errorPageKey holds the *errorPageState of a request errorPages serves.
type errorPageKey struct{}

// errorPageState: answered is set once the renderer wrote the response itself (a page, its error page, the dev
// error page), which errorPages then passes through whatever its status.
type errorPageState struct{ answered bool }

// markAnswered tells errorPages the response is the renderer's own; a no-op outside errorPages.
func markAnswered(ctx context.Context) {
	if st, _ := ctx.Value(errorPageKey{}).(*errorPageState); st != nil {
		st.answered = true
	}
}

// errorPages answers a failed public request with the theme's "500" page: a handler that sends 500 before any byte
// of its body (http.Error), or one that panics. What it sent is dropped and the headers are reset to those the
// request had on the way in. A response already under way is left alone; one that panics then is cut off.
func errorPages(a *App) func(http.Handler) http.Handler {
	rd := renderer{a}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			st := &errorPageState{}
			r = r.WithContext(context.WithValue(r.Context(), errorPageKey{}, st))
			before := w.Header().Clone()
			ew := &errorWriter{ResponseWriter: w, st: st}
			replace := func() {
				h := w.Header()
				clear(h)
				maps.Copy(h, before)
				rd.errorPage(w, r)
			}
			defer func() {
				p := recover()
				switch {
				case p == nil:
					if ew.swallowed {
						replace()
					}
					return
				case p == http.ErrAbortHandler:
					panic(p)
				}
				slog.ErrorContext(r.Context(), "panic serving a request", "path", r.URL.Path, "panic", p,
					"stack", string(debug.Stack()))
				if ew.started {
					panic(http.ErrAbortHandler) // the client has part of a response: end it broken, not complete
				}
				replace()
			}()
			next.ServeHTTP(ew, r)
		})
	}
}

// errorWriter holds back a 500 sent before any byte of the body, and what follows it.
type errorWriter struct {
	http.ResponseWriter
	st        *errorPageState
	started   bool // a final status went out
	swallowed bool // a 500 errorPages replaces
}

func (e *errorWriter) WriteHeader(code int) {
	if e.swallowed {
		return
	}
	if !e.started && code == http.StatusInternalServerError && !e.st.answered {
		e.swallowed = true
		return
	}
	if code >= 200 {
		e.started = true
	}
	e.ResponseWriter.WriteHeader(code)
}

func (e *errorWriter) Write(p []byte) (int, error) {
	if e.swallowed {
		return len(p), nil
	}
	e.started = true
	return e.ResponseWriter.Write(p)
}

// ReadFrom keeps io.Copy on the fast path of the writer underneath (sendfile, http.ServeContent) while
// the 500 bookkeeping of Write holds: a swallowed body is read and discarded.
func (e *errorWriter) ReadFrom(r io.Reader) (int64, error) {
	if e.swallowed {
		return io.Copy(io.Discard, r)
	}
	e.started = true
	return io.Copy(e.ResponseWriter, r)
}

// Flush sends the status (200 unless one was written) and what is buffered.
func (e *errorWriter) Flush() {
	if e.swallowed {
		return
	}
	e.started = true
	http.NewResponseController(e.ResponseWriter).Flush()
}

// Unwrap gives http.ResponseController the writer underneath.
func (e *errorWriter) Unwrap() http.ResponseWriter { return e.ResponseWriter }

// requestPath is the path of r as the client sent it (a language prefix included), unescaped, without the query.
func requestPath(r *http.Request) string {
	if u, err := url.ParseRequestURI(r.RequestURI); err == nil && u.Path != "" {
		return u.Path
	}
	return r.URL.Path
}
