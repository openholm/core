// Package live tells the open admin tabs that something changed on their site. A Signal names what changed and never
// carries data: the tab reads it again over the API, which checks the rights as always. The Hub hands the signals of a
// process to its streams; those of the other copies of Openholm come through the change log (package changes).
package live

import (
	"slices"
	"sync"

	"openholm.com/core/events"
)

// Resync is the name of the signal "read everything on screen again": signals were lost.
const Resync = "resync"

// queue is how many signals wait for a slow stream; one more replaces them all with a Resync.
const queue = 64

// Names are the events of the bus that become signals. The forms.* ones are of the forms module.
var Names = []string{
	events.ContentSaved, events.ContentPublished, events.ContentUnpublished, events.ContentTrashed, events.ContentDeleted,
	events.SchedulesChanged, events.JobsChanged, "forms.submitted", "forms.changed",
}

// Signal says what changed. Only the fields of its kind are set.
type Signal struct {
	SiteID  int64  `json:"-"` // 0 = every site
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Doc     string `json:"doc,omitempty"`
	Entry   string `json:"entry,omitempty"`
	Locale  string `json:"locale,omitempty"`
	Version string `json:"version,omitempty"` // the entry's version after the change
}

// FromEvent is the signal of an event.
func FromEvent(e events.Event) Signal {
	return Signal{SiteID: e.SiteID, Name: e.Name, Type: e.Type, Doc: e.Doc, Entry: e.Entry, Locale: e.Locale, Version: e.Version}
}

// Hub hands signals to its subscribers.
type Hub struct {
	mu     sync.Mutex
	subs   map[*Sub]struct{}
	closed bool
}

// New returns a hub without subscribers.
func New() *Hub { return &Hub{subs: map[*Sub]struct{}{}} }

// Publish queues s for the subscribers of its site, or for all when it has none. It never waits for a reader.
func (h *Hub) Publish(s Signal) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subs {
		if s.SiteID == 0 || s.SiteID == sub.site {
			sub.add(s)
		}
	}
}

// Subscribe returns a subscription to the signals of a site; of a closed hub, one that is done already.
func (h *Hub) Subscribe(siteID int64) *Sub {
	s := &Sub{hub: h, site: siteID, wake: make(chan struct{}, 1), done: make(chan struct{})}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		close(s.done)
		return s
	}
	h.subs[s] = struct{}{}
	return s
}

// Close ends every subscription, now and later: the server stops.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		h.drop(s)
	}
}

// drop ends s; h.mu is held.
func (h *Hub) drop(s *Sub) {
	if _, ok := h.subs[s]; ok {
		delete(h.subs, s)
		close(s.done)
	}
}

// Sub is the queue of one stream.
type Sub struct {
	hub  *Hub
	site int64
	wake chan struct{}
	done chan struct{}

	mu      sync.Mutex
	waiting []Signal
}

func (s *Sub) add(sig Signal) {
	s.mu.Lock()
	switch {
	case len(s.waiting) > 0 && s.waiting[0].Name == Resync: // covers sig too
	case sig.Name == Resync || len(s.waiting) == queue:
		s.waiting = []Signal{{Name: Resync}}
	default:
		s.waiting = append(s.waiting, sig)
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default: // woken already
	}
}

// Wake receives after signals were queued.
func (s *Sub) Wake() <-chan struct{} { return s.wake }

// Done is closed once the subscription ended.
func (s *Sub) Done() <-chan struct{} { return s.done }

// Take empties the queue, oldest first.
func (s *Sub) Take() []Signal {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clip(s.waiting)
	s.waiting = nil
	return out
}

// Close ends the subscription.
func (s *Sub) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.drop(s)
}
