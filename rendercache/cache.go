// Package rendercache keeps rendered public pages and template fragments in memory, under a
// byte cap with LRU eviction. Each entry carries the tags of what it shows ("doc:<id>", "type:<collection
// type>", "menus"); a change drops exactly the entries with its tag, plus the site's untagged entries, so
// an edit shows on the next request. Every public HTML response gets a strong ETag and no-cache.
package rendercache

import (
	"container/list"
	"net/http"
	"slices"
	"sync"
)

// entryOverhead is a rough per-entry cost of the maps, list element and struct, counted in Bytes.
const entryOverhead = 128

// pageKey identifies a stored response: the site, the request host, the request language, the
// escaped path (without its language prefix) and whether the request came without a language segment on a
// prefixed site (site.Unprefixed): "/about" there is sent to "/en/about", whose page shares the rest of the key.
// variant is the theme of a visitor in a theme test (site.VariantFrom), "" outside one: a page of one theme is never
// served to a visitor of another, and the pages of a visitor in the test carry a script the others do not.
// A query string never makes it here.
type pageKey struct {
	site               int64
	host, locale, path string
	unprefixed         bool
	variant            string
}

// fragKey identifies a stored fragment: the site, the theme, the template name and the caller's keys.
type fragKey struct {
	site              int64
	theme, name, keys string
}

type entry struct {
	key    any // pageKey or fragKey
	site   int64
	tags   []string // sorted, unique; none = untagged
	status int
	header http.Header
	body   []byte
	size   int64
}

func (e *entry) fragment() bool { _, ok := e.key.(fragKey); return ok }

func (e *entry) hasAny(tags []string) bool {
	for _, t := range tags {
		if _, ok := slices.BinarySearch(e.tags, t); ok {
			return true
		}
	}
	return false
}

// Cache is the render and fragment cache. Safe for concurrent use.
type Cache struct {
	max int64

	mu       sync.Mutex
	items    map[any]*list.Element // of *entry
	lru      *list.List            // front = most recently used
	bytes    int64
	notFound int64  // bytes of 404 entries, kept to an eighth of max
	epoch    uint64 // bumped by every drop; a fill that started before it is not stored
}

// New returns a cache holding at most maxBytes (by its own accounting, see Bytes).
func New(maxBytes int64) *Cache {
	return &Cache{max: maxBytes, items: map[any]*list.Element{}, lru: list.New()}
}

// Bytes is the size of everything stored: bodies, keys, headers, tags and a fixed overhead per entry.
func (c *Cache) Bytes() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes
}

// Len is the number of stored pages and fragments.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Len()
}

// Drop removes the entries of the site that carry any of tags, plus the site's untagged ones (they could
// show anything). With no tags it drops the untagged entries only.
func (c *Cache) Drop(siteID int64, tags ...string) {
	c.drop(func(e *entry) bool { return e.site == siteID && (len(e.tags) == 0 || e.hasAny(tags)) })
}

// DropSite removes every page and fragment of the site.
func (c *Cache) DropSite(siteID int64) { c.drop(func(e *entry) bool { return e.site == siteID }) }

// DropFragments removes every fragment of every site.
func (c *Cache) DropFragments() { c.drop((*entry).fragment) }

// DropAll empties the cache.
func (c *Cache) DropAll() { c.drop(func(*entry) bool { return true }) }

func (c *Cache) drop(match func(*entry) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	for el := c.lru.Front(); el != nil; {
		next := el.Next()
		if match(el.Value.(*entry)) {
			c.remove(el)
		}
		el = next
	}
}

// begin returns the epoch a fill starts in; put stores only if no drop happened since.
func (c *Cache) begin() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.epoch
}

// get returns the entry under key and marks it used; nil when there is none.
func (c *Cache) get(key any) *entry {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil
	}
	c.lru.MoveToFront(el)
	return el.Value.(*entry)
}

// put stores e unless a drop happened since epoch (the render may show what the drop removed) or e is
// larger than the whole cache; then evicts the least recently used entries down to the caps.
func (c *Cache) put(e *entry, epoch uint64) {
	e.size = sizeOf(e)
	c.mu.Lock()
	defer c.mu.Unlock()
	if epoch != c.epoch || e.size > c.max {
		return
	}
	if el, ok := c.items[e.key]; ok {
		c.remove(el)
	}
	if e.status == http.StatusNotFound {
		// Missing paths are endless (bots, typos): they get an eighth of the cache, oldest out first.
		if e.size > c.max/8 {
			return
		}
		for el := c.lru.Back(); el != nil && c.notFound+e.size > c.max/8; {
			prev := el.Prev()
			if el.Value.(*entry).status == http.StatusNotFound {
				c.remove(el)
			}
			el = prev
		}
		c.notFound += e.size
	}
	c.items[e.key] = c.lru.PushFront(e)
	c.bytes += e.size
	for c.bytes > c.max {
		c.remove(c.lru.Back())
	}
}

func (c *Cache) remove(el *list.Element) {
	e := c.lru.Remove(el).(*entry)
	delete(c.items, e.key)
	c.bytes -= e.size
	if e.status == http.StatusNotFound {
		c.notFound -= e.size
	}
}

func sizeOf(e *entry) int64 {
	n := entryOverhead + len(e.body)
	switch k := e.key.(type) {
	case pageKey:
		n += len(k.host) + len(k.locale) + len(k.path) + len(k.variant)
	case fragKey:
		n += len(k.theme) + len(k.name) + len(k.keys)
	}
	for k, vs := range e.header {
		n += len(k)
		for _, v := range vs {
			n += len(v)
		}
	}
	for _, t := range e.tags {
		n += len(t)
	}
	return int64(n)
}
