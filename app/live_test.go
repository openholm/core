package app

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/changes"
	"openholm.com/core/config"
	"openholm.com/core/events"
	"openholm.com/core/live"
	"openholm.com/core/schedule"
)

// A change made in one copy reaches the streams of another through the change log, a draft save included.
func TestLiveFromAnotherCopy(t *testing.T) {
	a, b, _, _, siteID := twoCacheApps(t)
	registered(t, a)
	registered(t, b)
	sub := b.live.Subscribe(siteID)
	defer sub.Close()
	own := a.live.Subscribe(siteID)
	defer own.Close()

	a.events.Publish(context.Background(), events.Event{Name: events.ContentSaved, SiteID: siteID, Type: "pages.page", Doc: "d", Entry: "e", Version: "v2"})
	want := live.Signal{SiteID: siteID, Name: events.ContentSaved, Type: "pages.page", Doc: "d", Entry: "e", Version: "v2"}
	if got := own.Take(); len(got) != 1 || got[0] != want {
		t.Errorf("own copy = %+v, want %+v", got, want)
	}
	pollChanges(t, b)
	if got := sub.Take(); len(got) != 1 || got[0] != want {
		t.Errorf("other copy = %+v, want %+v", got, want)
	}

	if err := a.changes.Append(context.Background(), changes.KindFlush, nil); err != nil {
		t.Fatal(err)
	}
	pollChanges(t, b)
	if got := sub.Take(); len(got) != 1 || got[0].Name != live.Resync {
		t.Errorf("after a flush = %+v, want a resync", got)
	}
}

// Other events stay inside.
func TestLiveOnlyItsEvents(t *testing.T) {
	a, _, _, _, siteID := twoCacheApps(t)
	sub := a.live.Subscribe(siteID)
	defer sub.Close()
	a.events.Publish(context.Background(), events.Event{Name: events.MenusChanged, SiteID: siteID})
	if got := sub.Take(); len(got) != 0 {
		t.Errorf("signals = %+v, want none", got)
	}
}

// A stop ends the open streams at once; the server does not wait for the tabs.
func TestStopDoesNotWaitForStreams(t *testing.T) {
	ctx := context.Background()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	cfg := testConfig(t)
	cfg.Addr, cfg.AdminHost = addr, "admin.localhost"
	a := liveApp(t, cfg)
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := createSite(t, a, "t.localhost", "t")
	u, err := a.auth.CreateUser(ctx, "o@site.test", "O", "correct horse battery", true)
	if err != nil {
		t.Fatal(err)
	}
	token, err := a.auth.NewSession(ctx, u.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	srv := startServe(t, a)
	waitCopies(t, a, 1, srv)

	req, _ := http.NewRequest("GET", fmt.Sprintf("http://%s/api/v1/sites/%d/events", addr, s.ID), nil)
	req.Host = "admin.localhost"
	req.AddCookie(&http.Cookie{Name: "openholm_session", Value: token})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("stream = %d", res.StatusCode)
	}
	if line, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil || line != ": ok\n" {
		t.Fatalf("first line = %q, %v", line, err)
	}
	from := time.Now()
	srv.stop(t)
	if took := time.Since(from); took > 2*time.Second {
		t.Errorf("the stop took %s with a stream open", took)
	}
}

func liveApp(t *testing.T, cfg config.Config) *App {
	t.Helper()
	a := openApp(t, cfg, time.Now())
	a.now = time.Now
	return a
}

// An entry that goes to the trash takes its schedule with it, and the tabs hear of that; one without says nothing.
func TestTrashAnnouncesItsSchedule(t *testing.T) {
	ctx := context.Background()
	a, _, _, _, siteID := twoCacheApps(t)
	if err := a.schedules.InTx(ctx, func(ctx context.Context, tx bun.IDB) error {
		_, err := a.schedules.Set(ctx, tx, siteID, "pages.page", "e1", schedule.ActionPublish, t0.Add(time.Hour), 1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sub := a.live.Subscribe(siteID)
	defer sub.Close()
	names := func() string {
		out := []string{}
		for _, s := range sub.Take() {
			out = append(out, s.Name+" "+s.Entry)
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	for entry, want := range map[string]string{"e1": "content.trashed e1, schedules.changed e1", "e2": "content.trashed e2"} {
		a.events.Publish(ctx, events.Event{Name: events.ContentTrashed, SiteID: siteID, Type: "pages.page", Entry: entry})
		if got := names(); got != want {
			t.Errorf("%s: signals = %s, want %s", entry, got, want)
		}
	}
}
