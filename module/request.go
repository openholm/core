package module

import (
	"context"
	"net/http"
)

// siteRequest is what the core puts in the context of every site request.
type siteRequest struct {
	r    *http.Request
	text func(ctx context.Context, key string, count ...int) string
}

type siteRequestKey struct{}

type rerenderKey struct{}

// WithSiteRequest is for the core: it returns a copy of r whose context carries the request itself (RequestFrom) and
// the resolver of public strings (Text, with the count it is given). The site middleware calls it for every request
// of a site.
func WithSiteRequest(r *http.Request, text func(ctx context.Context, key string, count ...int) string) *http.Request {
	sr := &siteRequest{text: text}
	r = r.WithContext(context.WithValue(r.Context(), siteRequestKey{}, sr))
	sr.r = r
	return r
}

// RequestFrom is the site request ctx belongs to (a block's prepare step reads the query or the host from it); nil
// outside a site request (a command, a job, the admin API). During Registrar.Rerender it is the GET of the page.
func RequestFrom(ctx context.Context) *http.Request {
	if sr, _ := ctx.Value(siteRequestKey{}).(*siteRequest); sr != nil {
		return sr.r
	}
	return nil
}

// Text is a public string of a module (Registrar.PublicStrings) or the theme for the request site and language of
// ctx: the theme's i18n/<locale>.json, then the modules' strings in that language, then both in the site's default
// language, then key itself. A theme overrides a module string by defining the same key. With a count it is what
// templates get from {{ .T key count }}: a plural form picked by the count, {{.Count}} replaced by it. Outside a site
// request it is key. Plain text.
func Text(ctx context.Context, key string, count ...int) string {
	if sr, _ := ctx.Value(siteRequestKey{}).(*siteRequest); sr != nil && sr.text != nil {
		return sr.text(ctx, key, count...)
	}
	return key
}

// WithRerenderState is for the core: ctx carrying the state Registrar.Rerender passes to the page it renders.
func WithRerenderState(ctx context.Context, state any) context.Context {
	return context.WithValue(ctx, rerenderKey{}, state)
}

// RerenderState is the state of a Registrar.Rerender in progress (the visitor's values and errors of a form); nil on
// an ordinary request.
func RerenderState(ctx context.Context) any {
	return ctx.Value(rerenderKey{})
}
