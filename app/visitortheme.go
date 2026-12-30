package app

import (
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"

	"openholm.com/core/site"
)

// A running theme test shows each visitor one of the site's themes. The choice goes into the request context as the
// site's Theme, which selects templates, strings, settings and menus, and as a site.Variant, which keys the render
// cache and tells the analytics snippet. A visitor is remembered by a cookie with the test and the theme only.

const (
	themeCookie       = "openholm_theme"  // value: <test name>.<theme id>
	themeCookieMaxAge = 90 * 24 * 60 * 60 // seconds
)

// botMarks are the parts of a User-Agent, in small letters, of clients that always see the current theme.
var botMarks = []string{"bot", "crawl", "spider", "slurp", "preview", "facebookexternalhit", "lighthouse", "headless"}

// isBot reports whether userAgent is that of a robot; an empty one is.
func isBot(userAgent string) bool {
	ua := strings.ToLower(userAgent)
	return ua == "" || slices.ContainsFunc(botMarks, func(m string) bool { return strings.Contains(ua, m) })
}

// drawShare draws the percent that decides the theme of a new visitor: 0 to 99.
func drawShare() int { return rand.IntN(100) }

// chooseTheme gives a public request of a site with a running test the theme of its visitor. It runs after
// site.Middleware, outside the render cache and the error pages.
//
// Under "/_" the theme of a valid cookie counts, and none is set; a preview keeps the current theme. Elsewhere a bot
// gets the current theme, a valid cookie its theme, a browser's GET of a page a new draw and the cookie; anything
// else (a feed, HEAD, a form sent without a cookie) the current theme.
func (a *App) chooseTheme(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, ok := site.FromContext(r.Context())
		if !ok || !a.testActive(s) || strings.HasPrefix(r.URL.Path, "/_preview/") {
			next.ServeHTTP(w, r)
			return
		}
		core := strings.HasPrefix(r.URL.Path, "/_")
		if !core {
			w.Header().Add("Vary", "Cookie")
			if isBot(r.UserAgent()) {
				next.ServeHTTP(w, r)
				return
			}
		}
		theme, ok := cookieTheme(r, s)
		if !ok && !core && r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
			theme, ok = drawTheme(s, a.drawShare()), true
			// On w, never on the response the cache stores.
			http.SetCookie(w, &http.Cookie{Name: themeCookie, Value: s.Test.Name + "." + theme, Path: "/",
				MaxAge: themeCookieMaxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode,
				Secure: !site.IsDevHost(r.Host)})
		}
		if ok {
			ctx := site.WithVariant(r.Context(), site.Variant{Test: s.Test.Name, Theme: theme})
			s.Theme = theme
			r = r.WithContext(site.WithSite(ctx, s))
		}
		next.ServeHTTP(w, r)
	})
}

// keepTheme gives a re-render (Registrar.Rerender) the theme chosen for the request it answers, which its context
// carries; it never draws and never sets a cookie. It runs after site.Middleware, which put the current theme back.
func (a *App) keepTheme(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, chosen := site.VariantFrom(r.Context())
		if s, ok := site.FromContext(r.Context()); ok && chosen {
			s.Theme = v.Theme
			r = r.WithContext(site.WithSite(r.Context(), s))
		}
		next.ServeHTTP(w, r)
	})
}

// cookieTheme is the theme of a cookie that names the site's test and one of its themes. Any other cookie, of an
// ended test or of a theme no longer in it, counts as none.
func cookieTheme(r *http.Request, s site.Site) (string, bool) {
	for _, c := range r.CookiesNamed(themeCookie) {
		name, theme, ok := strings.Cut(c.Value, ".")
		if ok && name == s.Test.Name && slices.Contains(s.Themes(), theme) {
			return theme, true
		}
	}
	return "", false
}

// drawTheme is the theme that the draw n (0 to 99) gives: the first arm whose shares, added up, go above n, else the
// current theme.
func drawTheme(s site.Site, n int) string {
	sum := 0
	for _, arm := range s.Test.Arms {
		if sum += arm.Share; n < sum {
			return arm.Theme
		}
	}
	return s.Theme
}

// themeTestScript tells the analytics snippet the test and the theme of v; "" without a variant.
func themeTestScript(v site.Variant, ok bool) string {
	if !ok {
		return ""
	}
	// Marshal escapes "<", so a value can never end the script element.
	raw, _ := json.Marshal(struct {
		Name  string `json:"name"`
		Theme string `json:"theme"`
	}{v.Test, v.Theme})
	return "<script>window.openholmThemeTest=" + string(raw) + "</script>"
}
