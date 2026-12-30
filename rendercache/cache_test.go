package rendercache

import (
	"context"
	"html/template"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"openholm.com/core/site"
)

// page is a handler answering body with status, tagging the request with tags.
func page(status int, body string, tags ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Tag(r.Context(), tags...)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		w.Write([]byte(body))
	})
}

// do serves one request for host and target on site s (default locale) through h.
func do(h http.Handler, s site.Site, method, target string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = s.Host
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	ctx := site.WithLocale(site.WithSite(req.Context(), s), s.DefaultLocale)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

var siteA = site.Site{ID: 1, Host: "a.localhost", DefaultLocale: "en"}

// counting wraps h and counts its calls.
type counting struct {
	h http.Handler
	n int
}

func (c *counting) ServeHTTP(w http.ResponseWriter, r *http.Request) { c.n++; c.h.ServeHTTP(w, r) }

// The cap is checked on the cache's own byte accounting; the least recently used entry goes first.
func TestCacheCapEvicts(t *testing.T) {
	body := strings.Repeat("x", 1000)
	c := New(4000)
	next := &counting{h: page(200, body, "doc:1")}
	h := c.Middleware(next)
	for _, p := range []string{"/a", "/b", "/c"} {
		do(h, siteA, "GET", p)
	}
	if c.Bytes() > 4000 {
		t.Fatalf("Bytes = %d over the cap 4000", c.Bytes())
	}
	if c.Len() != 3 {
		t.Fatalf("Len = %d, want 3 (each entry ~1.2 KB)", c.Len())
	}
	do(h, siteA, "GET", "/a") // /a is now the most recent; /b the oldest
	next.n = 0
	do(h, siteA, "GET", "/d") // overfills: /b goes
	if c.Bytes() > 4000 {
		t.Errorf("Bytes = %d after overfill, over the cap", c.Bytes())
	}
	do(h, siteA, "GET", "/a")
	do(h, siteA, "GET", "/c")
	do(h, siteA, "GET", "/d")
	if next.n != 1 {
		t.Errorf("renders after the overfill = %d, want 1 (/d only)", next.n)
	}
	do(h, siteA, "GET", "/b")
	if next.n != 2 {
		t.Errorf("/b was not evicted (renders = %d)", next.n)
	}
	// An entry larger than the whole cache is never stored.
	big := New(500)
	do(big.Middleware(page(200, body)), siteA, "GET", "/")
	if big.Len() != 0 || big.Bytes() != 0 {
		t.Errorf("oversized entry stored: Len %d Bytes %d", big.Len(), big.Bytes())
	}
}

// Random missing paths cannot push real pages out: 404 entries keep to an eighth of the cap.
func TestNotFoundKeepsToItsShare(t *testing.T) {
	c := New(80_000)
	h := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/real" {
			page(200, strings.Repeat("r", 5000), "doc:1").ServeHTTP(w, r)
			return
		}
		page(404, strings.Repeat("n", 1000)).ServeHTTP(w, r)
	}))
	do(h, siteA, "GET", "/real")
	for i := 0; i < 200; i++ {
		do(h, siteA, "GET", "/missing-"+strings.Repeat("m", i%7)+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	if !c.has(pageKey{siteA.ID, siteA.Host, "en", "/real", false, ""}) {
		t.Error("404s evicted a real page")
	}
	if c.notFound > 10_000 {
		t.Errorf("404 bytes = %d, over an eighth of the cap", c.notFound)
	}
}

func TestDropSemantics(t *testing.T) {
	c := New(1 << 20)
	siteB := site.Site{ID: 2, Host: "b.localhost", DefaultLocale: "en"}
	routes := map[string][]string{"/doc1": {"doc:1"}, "/doc2": {"doc:2", "menus"}, "/list": {"type:pages.page"}, "/plain": nil}
	h := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page(200, "ok", routes[r.URL.Path]...).ServeHTTP(w, r)
	}))
	fill := func() {
		for p := range routes {
			do(h, siteA, "GET", p)
			do(h, siteB, "GET", p)
		}
	}
	key := func(s site.Site, p string) pageKey { return pageKey{s.ID, s.Host, "en", p, false, ""} }
	want := func(step string, s site.Site, present ...string) {
		t.Helper()
		for p := range routes {
			if got, w := c.has(key(s, p)), contains(present, p); got != w {
				t.Errorf("%s: site %d %s cached = %v, want %v", step, s.ID, p, got, w)
			}
		}
	}

	fill()
	c.Drop(siteA.ID, "doc:1", "type:pages.page")
	want("doc drop", siteA, "/doc2") // /plain is untagged: any drop of its site takes it
	want("doc drop", siteB, "/doc1", "/doc2", "/list", "/plain")

	fill()
	c.Drop(siteA.ID, "menus")
	want("menus drop", siteA, "/doc1", "/list")

	fill()
	c.DropSite(siteB.ID)
	want("site drop", siteA, "/doc1", "/doc2", "/list", "/plain")
	want("site drop", siteB)

	fill()
	c.DropAll()
	if c.Len() != 0 || c.Bytes() != 0 {
		t.Errorf("after DropAll Len %d Bytes %d", c.Len(), c.Bytes())
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// A render that overlaps a drop is served but not stored: it may hold what the drop removed.
func TestRenderRacingDropIsNotStored(t *testing.T) {
	c := New(1 << 20)
	h := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.Drop(siteA.ID, "doc:9") // a write committed while this page was rendering
		page(200, "old", "doc:1").ServeHTTP(w, r)
	}))
	if rec := do(h, siteA, "GET", "/"); rec.Code != 200 || rec.Body.String() != "old" {
		t.Fatalf("GET / = %d %q", rec.Code, rec.Body)
	}
	if c.Len() != 0 {
		t.Error("a page rendered across a drop was stored")
	}
}

func TestFragmentKeysAndTags(t *testing.T) {
	c := New(1 << 20)
	runs := 0
	render := func(ctx context.Context) func() (template.HTML, error) {
		return func() (template.HTML, error) {
			runs++
			Tag(ctx, "menus")
			return "<footer>f</footer>", nil
		}
	}
	var lastTags []string
	h := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, _ := site.FromContext(r.Context())
		out, err := c.Fragment(r.Context(), s.ID, "t", "footer", []any{"en"}, render(r.Context()))
		if err != nil {
			t.Fatal(err)
		}
		lastTags = state(r.Context()).sortedTags()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(out))
	}))
	siteB := site.Site{ID: 2, Host: "b.localhost", DefaultLocale: "en"}
	do(h, siteA, "GET", "/one")
	do(h, siteA, "GET", "/two")
	if runs != 1 {
		t.Fatalf("fragment ran %d times on one site, want 1", runs)
	}
	if len(lastTags) != 1 || lastTags[0] != "menus" {
		t.Errorf("a fragment hit gave the page tags %v, want [menus]", lastTags)
	}
	do(h, siteB, "GET", "/one")
	if runs != 2 {
		t.Errorf("another site reused the fragment (runs = %d, want 2)", runs)
	}
	c.DropFragments()
	do(h, siteA, "GET", "/three")
	if runs != 3 {
		t.Errorf("DropFragments kept the fragment (runs = %d, want 3)", runs)
	}
	// Without a request state (a POST, a preview) the fragment is rendered every time.
	if _, err := c.Fragment(context.Background(), siteA.ID, "t", "footer", []any{"en"}, render(context.Background())); err != nil || runs != 4 {
		t.Errorf("fragment outside a request: runs %d err %v", runs, err)
	}
}

// A 404 larger than the 404 share is refused before any stored 404 is evicted for it.
func TestOversizedNotFoundEvictsNothing(t *testing.T) {
	c := New(80_000) // 404 share: 10 000
	h := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := 500
		if r.URL.Path == "/huge" {
			n = 12_000
		}
		page(404, strings.Repeat("n", n)).ServeHTTP(w, r)
	}))
	do(h, siteA, "GET", "/a")
	do(h, siteA, "GET", "/b")
	do(h, siteA, "GET", "/huge")
	for _, p := range []string{"/a", "/b"} {
		if !c.has(pageKey{siteA.ID, siteA.Host, "en", p, false, ""}) {
			t.Errorf("%s evicted by a 404 too large to store", p)
		}
	}
	if c.has(pageKey{siteA.ID, siteA.Host, "en", "/huge", false, ""}) {
		t.Error("oversized 404 stored")
	}
}

// has reports whether key is stored, without touching its LRU position.
func (c *Cache) has(key any) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.items[key]
	return ok
}

// A fragment rendered after the client went away may hold what a failed read left out: like the page, it is not stored.
func TestFragmentOfCancelledRenderNotStored(t *testing.T) {
	c := New(1 << 20)
	runs := 0
	h := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out, err := c.Fragment(r.Context(), siteA.ID, "t", "footer", []any{"en"}, func() (template.HTML, error) {
			runs++
			return "<footer>f</footer>", nil
		})
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(out))
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = siteA.Host
	req = req.WithContext(site.WithLocale(site.WithSite(ctx, siteA), siteA.DefaultLocale))
	h.ServeHTTP(httptest.NewRecorder(), req)
	do(h, siteA, "GET", "/one")
	if runs != 2 {
		t.Fatalf("fragment ran %d times, want 2 (the cancelled render stored nothing)", runs)
	}
	do(h, siteA, "GET", "/two")
	if runs != 2 {
		t.Errorf("fragment ran %d times, want 2 (the live render was stored)", runs)
	}
}

// A detached render neither reads nor fills the fragment store, and its NoStore leaves the page alone.
func TestDetach(t *testing.T) {
	c := New(1 << 20)
	runs := 0
	frag := func(ctx context.Context) {
		if _, err := c.Fragment(ctx, siteA.ID, "t", "footer", nil, func() (template.HTML, error) {
			runs++
			return "<footer>f</footer>", nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	h := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fill" {
			frag(r.Context())
		} else {
			d := Detach(r.Context())
			frag(d)
			NoStore(d)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("ok"))
	}))
	do(h, siteA, "GET", "/detached")
	if c.Len() != 1 || runs != 1 {
		t.Fatalf("after a detached render: %d entries, %d runs; want the page alone stored", c.Len(), runs)
	}
	do(h, siteA, "GET", "/fill")
	do(h, siteA, "GET", "/detached2")
	if runs != 3 {
		t.Errorf("runs = %d, want 3 (a detached render never reads the stored fragment)", runs)
	}
	if Detach(context.Background()) != context.Background() {
		t.Error("Detach outside a request changed the context")
	}
}

// On a prefixed site "/about" without a language segment and "/en/about" (served as "/about" in en) keep entries
// of their own, and drops by site and by tag reach both.
func TestUnprefixedKeyOfItsOwn(t *testing.T) {
	c := New(1 << 20)
	inner := &counting{h: page(200, "ok", "doc:1")}
	h := c.Middleware(inner)
	prefixed := site.Site{ID: 1, Host: "a.localhost", DefaultLocale: "en", URLMode: site.URLPrefixed}
	unprefixed := func(target string) {
		req := httptest.NewRequest("GET", target, nil)
		req.Host = prefixed.Host
		ctx := site.WithUnprefixed(site.WithLocale(site.WithSite(req.Context(), prefixed), "en"))
		h.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
	}
	prefixedKey := pageKey{prefixed.ID, prefixed.Host, "en", "/about", false, ""}
	unprefixedKey := pageKey{prefixed.ID, prefixed.Host, "en", "/about", true, ""}

	do(h, prefixed, "GET", "/about") // "/en/about", stripped
	unprefixed("/about")
	if inner.n != 2 || !c.has(prefixedKey) || !c.has(unprefixedKey) {
		t.Fatalf("renders = %d, prefixed stored %t, unprefixed stored %t; want 2, each its own entry", inner.n,
			c.has(prefixedKey), c.has(unprefixedKey))
	}
	unprefixed("/about")
	do(h, prefixed, "GET", "/about")
	if inner.n != 2 {
		t.Errorf("renders = %d, want 2 (each answered from its own entry)", inner.n)
	}

	c.Drop(prefixed.ID, "doc:1")
	if c.has(prefixedKey) || c.has(unprefixedKey) {
		t.Error("Drop by tag left an entry")
	}
	do(h, prefixed, "GET", "/about")
	unprefixed("/about")
	c.DropSite(prefixed.ID)
	if c.has(prefixedKey) || c.has(unprefixedKey) {
		t.Error("DropSite left an entry")
	}
}

// Each theme of a theme test keeps entries of its own, apart from the requests outside the test.
func TestVariantKeyOfItsOwn(t *testing.T) {
	c := New(1 << 20)
	inner := &counting{h: page(200, "ok")}
	h := c.Middleware(inner)
	visit := func(theme string) {
		req := httptest.NewRequest("GET", "/p", nil)
		req.Host = siteA.Host
		ctx := site.WithLocale(site.WithSite(req.Context(), siteA), "en")
		if theme != "" {
			ctx = site.WithVariant(ctx, site.Variant{Test: "t1", Theme: theme})
		}
		h.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
	}
	for range 2 {
		for _, theme := range []string{"", "a", "b"} {
			visit(theme)
		}
	}
	if inner.n != 3 || c.Len() != 3 {
		t.Errorf("renders = %d, entries = %d, want 3 and 3", inner.n, c.Len())
	}
}

// A cookie and a Vary set on the outer response stay beside those of the page.
func TestOuterHeadersKept(t *testing.T) {
	c := New(1 << 20)
	h := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Set-Cookie", "inner=1")
		w.Header().Set("Vary", "Accept")
	}))
	rec := httptest.NewRecorder()
	rec.Header().Set("Set-Cookie", "outer=1")
	rec.Header().Set("Vary", "Cookie")
	req := httptest.NewRequest("GET", "/p", nil)
	h.ServeHTTP(rec, req.WithContext(site.WithSite(req.Context(), siteA)))
	for name, want := range map[string][]string{"Set-Cookie": {"outer=1", "inner=1"}, "Vary": {"Cookie", "Accept"}} {
		if got := rec.Header().Values(name); !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}
