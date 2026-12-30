package rendercache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"openholm.com/core/site"
)

// stateKey is the context key of a request's *reqState.
type stateKey struct{}

// reqState collects what one request's render reports: its tags, NoStore, and the tags of the
// fragments being recorded.
type reqState struct {
	mu      sync.Mutex
	tags    map[string]struct{}
	noStore bool
	open    []*recording // fragments being rendered, outermost first
}

// recording collects the tags and NoStore of one fragment while it renders.
type recording struct {
	tags    map[string]struct{}
	noStore bool
}

func state(ctx context.Context) *reqState {
	st, _ := ctx.Value(stateKey{}).(*reqState)
	return st
}

// Detach returns ctx without the cache state of its request: Tag, NoStore and Fragment act as outside a request
// the cache serves (a render that must neither read nor fill the cache, nor mark the page around it).
func Detach(ctx context.Context) context.Context {
	if state(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, stateKey{}, (*reqState)(nil))
}

// Tag records that the response of the request in ctx shows what tags name: "doc:<doc id>", "type:<collection
// type>" (a list of that type), "menus". A response without any tag is dropped by every change of its site.
// A no-op outside a request the cache serves.
func Tag(ctx context.Context, tags ...string) {
	st := state(ctx)
	if st == nil || len(tags) == 0 {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, t := range tags {
		st.tags[t] = struct{}{}
		for _, r := range st.open {
			r.tags[t] = struct{}{}
		}
	}
}

// NoStore marks the response of the request in ctx as one that must not be stored (a form, anything per
// visitor); it is sent with Cache-Control: no-store. A no-op outside a request the cache serves.
func NoStore(ctx context.Context) {
	st := state(ctx)
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.noStore = true
	for _, r := range st.open {
		r.noStore = true
	}
}

func (st *reqState) sortedTags() []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return sortedSet(st.tags)
}

func sortedSet(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for t := range m {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

// Middleware serves a site's public pages from the cache and fills it. It runs after site.Middleware.
// Only GET and HEAD of a path outside "/_" are looked at; a request with a query string is rendered every
// time and never stored, and only a GET fills. A 200 or 404 (untagged) is stored unless it sets a cookie or a Cache-Control, NoStore was
// called or the request's context ended during the render. Every 200 HTML response gets a strong ETag and Cache-Control: no-cache, and a matching
// If-None-Match gets 304.
func (c *Cache) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, ok := site.FromContext(r.Context())
		if !ok || (r.Method != http.MethodGet && r.Method != http.MethodHead) || strings.HasPrefix(r.URL.Path, "/_") {
			next.ServeHTTP(w, r)
			return
		}
		storable := r.URL.RawQuery == "" && !r.URL.ForceQuery // a bare "?" counts as a query too
		// The host as the site was found by (case, port and a trailing dot do not count), so spellings of
		// one host share entries. The path stays escaped as sent: the router tells "/%61bout" from "/about".
		variant, _ := site.VariantFrom(r.Context())
		key := pageKey{s.ID, site.NormalizeHost(r.Host), site.LocaleFrom(r.Context()), r.URL.EscapedPath(),
			site.Unprefixed(r.Context()), variant.Theme}
		if storable {
			if e := c.get(key); e != nil {
				respond(w, r, e.status, e.header, e.body)
				return
			}
		}
		epoch := c.begin()
		st := &reqState{tags: map[string]struct{}{}}
		buf := &bufferWriter{header: http.Header{}}
		next.ServeHTTP(buf, r.WithContext(context.WithValue(r.Context(), stateKey{}, st)))

		h, status, body := buf.header, buf.statusCode(), buf.body.Bytes()
		html := strings.HasPrefix(h.Get("Content-Type"), "text/html")
		st.mu.Lock()
		// A request whose client left (or that timed out) had its later reads cancelled, and the render may have
		// carried on without them (a listing, an image, a link): it is answered, never stored.
		noStore := st.noStore || r.Context().Err() != nil
		st.mu.Unlock()
		switch {
		case noStore:
			if h.Get("Cache-Control") == "" {
				h.Set("Cache-Control", "no-store")
			}
			storable = false
		case h.Get("Cache-Control") != "":
			storable = false // the handler decided itself (a preview's no-store, a feed's max-age)
		case html && status == http.StatusOK:
			h.Set("Cache-Control", "no-cache")
			if h.Get("ETag") == "" {
				h.Set("ETag", etag(body))
			}
		case html && status == http.StatusNotFound:
			h.Set("Cache-Control", "no-cache")
		}
		// HEAD answers from the cache but never fills it.
		if storable && r.Method == http.MethodGet && (status == http.StatusOK || status == http.StatusNotFound) &&
			len(h.Values("Set-Cookie")) == 0 {
			stored := h.Clone()
			stored.Del("Content-Length")
			tags := st.sortedTags()
			if status == http.StatusNotFound {
				// A 404 shows no document, but its layout may tag menus; untagged, any change of the site drops
				// it, so a page published (or renamed) at its path shows at once.
				tags = nil
			}
			c.put(&entry{key: key, site: s.ID, tags: tags, status: status, header: stored,
				body: bytes.Clone(body)}, epoch)
		}
		respond(w, r, status, h, body)
	})
}

// respond writes a response, answering 304 when the request's If-None-Match matches its ETag. A cookie or a Vary
// already on w (of a theme test) stays beside the response's own: neither is part of what is stored.
func respond(w http.ResponseWriter, r *http.Request, status int, h http.Header, body []byte) {
	dst := w.Header()
	for k, vs := range h {
		if k == "Set-Cookie" || k == "Vary" {
			dst[k] = append(dst[k], vs...)
		} else {
			dst[k] = slices.Clone(vs)
		}
	}
	if status == http.StatusOK && matches(r.Header.Get("If-None-Match"), h.Get("ETag")) {
		dst.Del("Content-Type")
		dst.Del("Content-Length")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	dst.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
}

// etag is the strong validator of a body: the first 16 hex digits of its SHA-256, quoted.
func etag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

// matches reports whether an If-None-Match value names tag (weak comparison, RFC 9110 section 13.1.2).
func matches(ifNoneMatch, tag string) bool {
	if ifNoneMatch == "" || tag == "" {
		return false
	}
	for _, v := range strings.Split(ifNoneMatch, ",") {
		v = strings.TrimSpace(v)
		if v == "*" || strings.TrimPrefix(v, "W/") == strings.TrimPrefix(tag, "W/") {
			return true
		}
	}
	return false
}

// bufferWriter holds a whole response, so it can be hashed, stored and answered with 304.
type bufferWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *bufferWriter) Header() http.Header { return b.header }

func (b *bufferWriter) WriteHeader(code int) {
	if b.status == 0 {
		b.status = code
	}
}

func (b *bufferWriter) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(p)
}

func (b *bufferWriter) statusCode() int {
	if b.status == 0 {
		return http.StatusOK
	}
	return b.status
}
