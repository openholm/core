package site

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Middleware resolves the site from r.Host and the request language, and stores both in the request
// context. Unknown hosts get a plain 404. In order:
//   - a host of the site other than its primary one answers 301 to the same path and query on the
//     primary host;
//   - a "locale" query parameter answers notFound (legacy ?locale= URLs; nil notFound is a plain 404);
//   - on an unprefixed site, a first path segment equal to the default language answers 301 to the
//     path without it ("/en/about" → "/about", "/en" and "/en/" → "/"), query kept;
//   - one equal to a hidden language answers notFound;
//   - one equal to a shown language is stripped and sets the language ("/uk/about" is served as
//     "/about" in uk; "/uk" answers 301 to "/uk/"; "/uk/_…" and "/uk/admin" answer notFound); on a
//     prefixed site the default language is such a shown language too ("/en/about" is served as
//     "/about" in en, "/en" answers 301 to "/en/");
//   - anything else is served in the default language; on a prefixed site the request is marked
//     with WithUnprefixed (the page layer redirects it to its prefixed address).
//
// Paths under "/_" (theme assets, preview, bridge) are the core's own: served on any host of the site,
// in the default language, untouched.
func Middleware(s *Store, notFound http.Handler) func(http.Handler) http.Handler {
	if notFound == nil {
		notFound = http.HandlerFunc(http.NotFound)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			st, err := s.ByHost(r.Context(), r.Host)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					w.WriteHeader(http.StatusNotFound)
					w.Write([]byte("unknown site\n"))
					return
				}
				slog.ErrorContext(r.Context(), "site: resolve host", "host", r.Host, "err", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			r = r.WithContext(WithLocale(WithSite(r.Context(), st), st.DefaultLocale))
			if strings.HasPrefix(r.URL.Path, "/_") {
				next.ServeHTTP(w, r)
				return
			}
			if st.PrimaryHost != "" && st.Host != st.PrimaryHost {
				moved(w, Origin(st.PrimaryHost, requestPort(r.Host))+r.URL.EscapedPath(), r.URL.RawQuery)
				return
			}
			if r.URL.Query().Has("locale") {
				notFound.ServeHTTP(w, r)
				return
			}
			// Split the escaped path on real slashes only: an encoded "%2F" never ends the prefix, and a
			// first segment spelled with escapes ("%75k") is no prefix.
			code, rest, slash := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
			loc, ok := st.locale(code)
			switch {
			case !ok:
				if st.URLMode == URLPrefixed {
					r = r.WithContext(WithUnprefixed(r.Context())) // the module layer decides what to do with it
				}
				next.ServeHTTP(w, r)
			case code == st.DefaultLocale && st.URLMode != URLPrefixed:
				// The escaped rest keeps the Location what the client sent; leading slashes collapse
				// so it can never name another host ("//x", "/\x").
				moved(w, "/"+strings.TrimLeft(rest, "/"), r.URL.RawQuery)
			case loc.Hidden:
				notFound.ServeHTTP(w, r)
			case !slash: // "/uk"
				moved(w, "/"+code+"/", r.URL.RawQuery)
			default:
				path, err := url.PathUnescape("/" + rest)
				if err != nil || reserved(path) {
					notFound.ServeHTTP(w, r) // the core's own paths have no language copies
					return
				}
				r2 := r.WithContext(WithLocale(r.Context(), code))
				u := *r.URL
				u.Path, u.RawPath = path, ""
				if r.URL.RawPath != "" { // set only when the path has escapes; keep it in step
					u.RawPath = "/" + rest
				}
				r2.URL = &u
				next.ServeHTTP(w, r2)
			}
		})
	}
}

// reserved reports whether p is a path of the core rather than of a page: "/_…" and the admin redirect.
func reserved(p string) bool {
	return strings.HasPrefix(p, "/_") || p == "/admin" || strings.HasPrefix(p, "/admin/")
}

// moved answers 301 to target plus the query, without http.Redirect's path rewriting.
func moved(w http.ResponseWriter, target, rawQuery string) {
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusMovedPermanently)
}

// requestPort is the port of a Host header when it is a valid number, else "".
func requestPort(host string) string {
	_, port, err := net.SplitHostPort(host)
	if err != nil {
		return ""
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 || port[0] == '+' {
		return ""
	}
	return port
}
