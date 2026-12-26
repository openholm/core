package live

import (
	"fmt"
	"testing"
	"time"

	"openholm.com/core/events"
)

func names(ss []Signal) []string {
	out := []string{}
	for _, s := range ss {
		out = append(out, s.Name+":"+s.Entry)
	}
	return out
}

func done(s *Sub) bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}

func TestPublishReachesTheSite(t *testing.T) {
	h := New()
	s := h.Subscribe(1)
	defer s.Close()
	h.Publish(Signal{SiteID: 1, Name: events.ContentSaved, Entry: "a"})
	h.Publish(Signal{SiteID: 2, Name: events.ContentSaved, Entry: "b"})
	h.Publish(Signal{Name: events.JobsChanged})
	select {
	case <-s.Wake():
	default:
		t.Fatal("not woken")
	}
	if got := fmt.Sprint(names(s.Take())); got != "[content.saved:a jobs.changed:]" {
		t.Errorf("signals = %s", got)
	}
	if got := s.Take(); len(got) != 0 {
		t.Errorf("a second Take = %v, want none", got)
	}
}

func TestOverflowBecomesResync(t *testing.T) {
	h := New()
	s := h.Subscribe(1)
	defer s.Close()
	for i := range queue + 1 {
		h.Publish(Signal{SiteID: 1, Name: events.ContentSaved, Entry: fmt.Sprint(i)})
	}
	if got := fmt.Sprint(names(s.Take())); got != "[resync:]" {
		t.Errorf("signals = %s, want one resync", got)
	}
	h.Publish(Signal{SiteID: 1, Name: events.ContentSaved, Entry: "x"})
	if got := fmt.Sprint(names(s.Take())); got != "[content.saved:x]" {
		t.Errorf("after the overflow = %s", got)
	}
}

// Nothing is added behind a pending resync: it covers what follows.
func TestResyncCoversTheRest(t *testing.T) {
	h := New()
	s := h.Subscribe(1)
	defer s.Close()
	for range 3*queue + 5 {
		h.Publish(Signal{SiteID: 1, Name: events.ContentSaved})
	}
	if got := fmt.Sprint(names(s.Take())); got != "[resync:]" {
		t.Errorf("signals = %s, want one resync", got)
	}
}

func TestPublishDoesNotWaitForAReader(t *testing.T) {
	h := New()
	defer h.Subscribe(1).Close()
	end := make(chan struct{})
	go func() {
		defer close(end)
		for range 10_000 {
			h.Publish(Signal{SiteID: 1, Name: events.ContentSaved})
		}
	}()
	select {
	case <-end:
	case <-time.After(5 * time.Second):
		t.Fatal("Publish waits for a reader")
	}
}

func TestCloseEndsSubs(t *testing.T) {
	h := New()
	s := h.Subscribe(1)
	if done(s) {
		t.Fatal("done before Close")
	}
	h.Close()
	h.Close()
	if !done(s) {
		t.Error("the sub goes on after Close")
	}
	if !done(h.Subscribe(1)) {
		t.Error("a sub of a closed hub goes on")
	}
	h.Publish(Signal{SiteID: 1, Name: events.ContentSaved})
	s.Close()
}

func TestSubClose(t *testing.T) {
	h := New()
	s := h.Subscribe(1)
	s.Close()
	s.Close()
	h.Publish(Signal{SiteID: 1, Name: events.ContentSaved})
	if !done(s) || len(s.Take()) != 0 {
		t.Error("a closed sub still gets signals")
	}
	if len(h.subs) != 0 {
		t.Errorf("the hub keeps %d subs", len(h.subs))
	}
}
