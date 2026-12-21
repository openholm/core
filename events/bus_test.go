package events

import (
	"context"
	"io"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestBusOrderAndPanic(t *testing.T) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	b := New()
	var got []string
	rec := func(tag string) Handler { return func(context.Context, Event) { got = append(got, tag) } }
	b.Subscribe(ContentSaved, 10, rec("10"))
	b.Subscribe(ContentSaved, 0, func(context.Context, Event) {
		got = append(got, "0")
		panic("boom") // must not stop the next handler
	})
	b.Subscribe("*", 10, rec("*"))
	b.Subscribe("content.*", 5, rec("content.*"))
	b.Subscribe(MediaUploaded, 0, rec("media")) // another name: not called

	b.Publish(context.Background(), Event{Name: ContentSaved, SiteID: 1})
	if want := []string{"0", "content.*", "10", "*"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

// Priorities come from modules (Registrar.Subscribe): extreme values still sort, they never overflow.
func TestBusExtremePriorities(t *testing.T) {
	b := New()
	var got []string
	rec := func(tag string) Handler { return func(context.Context, Event) { got = append(got, tag) } }
	b.Subscribe(ContentSaved, math.MaxInt, rec("max"))
	b.Subscribe(ContentSaved, math.MinInt, rec("min"))
	b.Subscribe(ContentSaved, 0, rec("0"))
	b.Publish(context.Background(), Event{Name: ContentSaved})
	if want := []string{"min", "0", "max"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestPatterns(t *testing.T) {
	b := New()
	var got []string
	b.Subscribe("content.*", 0, func(_ context.Context, e Event) { got = append(got, e.Name) })
	for _, n := range []string{ContentPublished, "contents.x", "content", MediaDeleted, "content.a.b"} {
		b.Publish(context.Background(), Event{Name: n})
	}
	if want := []string{ContentPublished, "content.a.b"}; !slices.Equal(got, want) {
		t.Errorf("content.* saw %v, want %v", got, want)
	}
	for _, bad := range []string{"", "content*", "*.saved", "a|b", ".*", "content.*.x"} {
		if ValidPattern(bad) {
			t.Errorf("ValidPattern(%q) = true", bad)
		}
	}
	for _, ok := range []string{"*", "content.saved", "content.*", "x"} {
		if !ValidPattern(ok) {
			t.Errorf("ValidPattern(%q) = false", ok)
		}
	}
}

func TestNilBusIsSilent(t *testing.T) {
	var b *Bus
	b.Publish(context.Background(), Event{Name: ContentSaved}) // no panic
}

// A handler may subscribe or publish while an event is dispatched.
func TestReentrantPublish(t *testing.T) {
	b := New()
	n := 0
	b.Subscribe(ContentSaved, 0, func(ctx context.Context, _ Event) {
		b.Subscribe(MenusChanged, 0, func(context.Context, Event) { n++ })
		b.Publish(ctx, Event{Name: MenusChanged})
	})
	b.Publish(context.Background(), Event{Name: ContentSaved})
	if n != 1 {
		t.Errorf("nested publish ran %d handlers, want 1", n)
	}
}

// A handler sees the publisher's values but not its cancellation, so a client that hung up
// cannot make a cache or an index skip its update.
func TestPublishOutlivesCancel(t *testing.T) {
	type key struct{}
	b := New()
	var err error
	var val any
	b.Subscribe("*", 0, func(ctx context.Context, _ Event) { err, val = ctx.Err(), ctx.Value(key{}) })
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "v"))
	cancel()
	b.Publish(ctx, Event{Name: ContentPublished})
	if err != nil || val != "v" {
		t.Errorf("handler ctx err = %v value = %v, want nil and v", err, val)
	}
}

func TestPanicLogsStack(t *testing.T) {
	var buf strings.Builder
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	b := New()
	b.Subscribe("*", 0, func(context.Context, Event) { panic("boom") })
	b.Publish(context.Background(), Event{Name: ContentSaved})
	if out := buf.String(); !strings.Contains(out, "boom") || !strings.Contains(out, "TestPanicLogsStack") {
		t.Errorf("panic log lacks the panic or the stack:\n%s", out)
	}
}

// Publish runs every handler, then hands the event to the outbox when one handler is subscribed everywhere; Replay runs
// those handlers only, in order, and never the outbox.
func TestEverywhereOutboxAndReplay(t *testing.T) {
	b := New()
	var got []string
	rec := func(tag string) Handler { return func(context.Context, Event) { got = append(got, tag) } }
	b.Subscribe(ContentPublished, 0, rec("index"))
	b.SubscribeEverywhere(ContentPublished, 1000, rec("cache"))
	b.SubscribeEverywhere("content.*", 500, rec("memo"))
	b.Subscribe(ContentSaved, 0, rec("saved"))
	var out []Event
	b.SetOutbox(func(_ context.Context, e Event) { out = append(out, e); got = append(got, "outbox") })

	e := Event{Name: ContentPublished, SiteID: 2, Doc: "d"}
	b.Publish(context.Background(), e)
	if want := []string{"index", "memo", "cache", "outbox"}; !slices.Equal(got, want) {
		t.Errorf("publish ran %v, want %v", got, want)
	}
	got = nil
	b.Replay(context.Background(), e)
	if want := []string{"memo", "cache"}; !slices.Equal(got, want) {
		t.Errorf("replay ran %v, want %v", got, want)
	}
	// content.saved has a handler everywhere too (content.*); media.uploaded has none: no outbox.
	got, out = nil, nil
	b.Publish(context.Background(), Event{Name: MediaUploaded})
	if len(out) != 0 {
		t.Errorf("outbox got %v for an event without a handler everywhere", out)
	}
	b.Publish(context.Background(), Event{Name: ContentPublished, SiteID: 3})
	if len(out) != 1 || out[0].SiteID != 3 {
		t.Errorf("outbox got %v, want the published event", out)
	}
	var nilBus *Bus
	nilBus.Replay(context.Background(), e) // silent
}
