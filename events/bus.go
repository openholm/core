// Package events is the core's in-process event bus: the core announces what changed after a write
// committed, and caches and indexes subscribe to it. Handlers run synchronously on the writer's
// goroutine, so keep them short.
//
// Several copies of Openholm may serve one database. A handler that keeps this process's memory in step (a
// cache drop) subscribes with SubscribeEverywhere: Publish hands such an event to the outbox, which writes it to the
// change log (package changes), and every other copy runs the same handlers on it with Replay. A handler that writes
// to the database (an index, a queued job) subscribes with Subscribe and runs once, in the copy that made the change.
package events

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
)

// Event names.
const (
	ContentSaved       = "content.saved"
	ContentPublished   = "content.published"
	ContentUnpublished = "content.unpublished"
	ContentDeleted     = "content.deleted" // erased for good (deleted forever from the trash, or purged after module.TrashDays)
	// ContentTrashed: the entry moved to the trash; it left the site, and may come back as a draft (content.saved).
	ContentTrashed  = "content.trashed"
	MediaUploaded   = "media.uploaded"
	MediaReplaced   = "media.replaced"
	MediaUpdated    = "media.updated"
	MediaDeleted    = "media.deleted"
	MenusChanged    = "menus.changed"
	SettingsChanged = "settings.changed"
	// StringsChanged: the site's overrides of public texts changed (texts.Store.Put).
	StringsChanged = "strings.changed"
	ThemeSwitched  = "theme.switched"
	SiteChanged    = "site.changed"
	ModuleEnabled  = "module.enabled"
	ModuleDisabled = "module.disabled"
	// CacheDrop asks the render cache to drop the pages tagged with Tag (rendercache.Tag): a module
	// publishes it when data its pages show changed outside the content store. One tag per event.
	CacheDrop = "cache.drop"
	// SchedulesChanged: a scheduled publish or unpublish of an entry was set, dropped, done or failed.
	SchedulesChanged = "schedules.changed"
	// JobsChanged: a run of a background job started, ended or was queued by hand (no site).
	JobsChanged = "jobs.changed"
)

// Event says what changed. Only the fields of its kind are set.
// The JSON form is what the change log keeps of it.
type Event struct {
	Name   string `json:"name"`             // one of the names above
	SiteID int64  `json:"siteID,omitempty"` // 0 = installation-wide
	Type   string `json:"type,omitempty"`   // collection type ("pages.page") for content.*
	Doc    string `json:"doc,omitempty"`    // doc id for content.*
	Entry  string `json:"entry,omitempty"`  // entry id for content.*
	Locale string `json:"locale,omitempty"`
	Media  string `json:"media,omitempty"`  // media pid for media.*
	Group  string `json:"group,omitempty"`  // settings group for settings.changed
	Module string `json:"module,omitempty"` // module name for module.*
	Tag    string `json:"tag,omitempty"`    // render cache tag for cache.drop
	// Version is the entry's version after the change, for the content.* events of the core; a move to the trash and an
	// erasure leave the version as it was.
	Version string `json:"version,omitempty"`
}

// Handler reacts to an event. It runs after the change committed.
type Handler func(ctx context.Context, e Event)

type subscription struct {
	pattern    string
	priority   int
	h          Handler
	everywhere bool // SubscribeEverywhere: runs on Replay too
}

// Bus delivers events to their subscribers. The zero value is not usable; a nil *Bus drops events.
type Bus struct {
	mu     sync.RWMutex
	subs   []subscription // registration order
	outbox func(ctx context.Context, e Event)
}

// New returns an empty bus.
func New() *Bus { return &Bus{} }

// ValidPattern reports whether p is a pattern Subscribe accepts: "*" (every event), an exact event
// name, or a name prefix ending in ".*" ("content.*"). There is no alternation: subscribe twice.
func ValidPattern(p string) bool {
	switch {
	case p == "" || strings.ContainsAny(p, "|, "):
		return false
	case p == "*":
		return true
	case strings.HasSuffix(p, ".*"):
		prefix := strings.TrimSuffix(p, ".*")
		return prefix != "" && !strings.Contains(prefix, "*")
	}
	return !strings.Contains(p, "*")
}

func matches(pattern, name string) bool {
	switch {
	case pattern == "*":
		return true
	case strings.HasSuffix(pattern, ".*"):
		return strings.HasPrefix(name, strings.TrimSuffix(pattern, "*")) // keeps the dot: "content.*" is not "contents.x"
	}
	return pattern == name
}

// Subscribe registers h for the events named by pattern (see ValidPattern; an invalid one panics, it is
// a programming error). Lower priority runs first; equal priorities run in subscription order. h runs in
// the process that published the event only.
func (b *Bus) Subscribe(pattern string, priority int, h Handler) {
	b.subscribe(pattern, priority, h, false)
}

// SubscribeEverywhere is Subscribe for a handler that must run in every copy of Openholm on the database: one
// that drops what this process keeps in memory (a cache). It runs on Publish here and on Replay in the
// other copies, so it must be idempotent and must not write to the database.
func (b *Bus) SubscribeEverywhere(pattern string, priority int, h Handler) {
	b.subscribe(pattern, priority, h, true)
}

func (b *Bus) subscribe(pattern string, priority int, h Handler, everywhere bool) {
	if !ValidPattern(pattern) {
		panic(fmt.Sprintf("events: invalid pattern %q", pattern))
	}
	if h == nil {
		panic("events: nil handler")
	}
	b.mu.Lock()
	b.subs = append(b.subs, subscription{pattern, priority, h, everywhere})
	b.mu.Unlock()
}

// SetOutbox sets f to receive, after the handlers, each published event that has a SubscribeEverywhere
// handler: the app writes it to the change log for the other copies. Set it before use.
func (b *Bus) SetOutbox(f func(ctx context.Context, e Event)) { b.outbox = f }

// Publish calls the handlers of e.Name in order, synchronously, then hands e to the outbox when one of them
// was subscribed everywhere. Call it after the change committed. A handler that panics is recovered and
// logged with its stack; the next one still runs. Handlers get ctx without its cancellation: the change
// committed, so a client that hung up must not make a cache or an index skip its update.
func (b *Bus) Publish(ctx context.Context, e Event) {
	if b == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	hs := b.handlers(e.Name, false)
	everywhere := false
	for _, s := range hs {
		call(ctx, s.h, e)
		everywhere = everywhere || s.everywhere
	}
	if everywhere && b.outbox != nil {
		b.outbox(ctx, e)
	}
}

// Replay runs the SubscribeEverywhere handlers of e, which another copy of Openholm published, in order. The
// other handlers ran in that copy, and the outbox is not called: e is in the change log already.
func (b *Bus) Replay(ctx context.Context, e Event) {
	if b == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	for _, s := range b.handlers(e.Name, true) {
		call(ctx, s.h, e)
	}
}

// handlers returns the subscriptions matching name (only those subscribed everywhere when onlyEverywhere)
// by priority.
func (b *Bus) handlers(name string, onlyEverywhere bool) []subscription {
	b.mu.RLock()
	var hs []subscription
	for _, s := range b.subs {
		if matches(s.pattern, name) && (s.everywhere || !onlyEverywhere) {
			hs = append(hs, s)
		}
	}
	b.mu.RUnlock()
	// Stable, so equal priorities keep the subscription order.
	slices.SortStableFunc(hs, func(a, c subscription) int { return cmp.Compare(a.priority, c.priority) })
	return hs
}

func call(ctx context.Context, h Handler, e Event) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("event handler panicked", "event", e.Name, "panic", p, "stack", string(debug.Stack()))
		}
	}()
	h(ctx, e)
}
