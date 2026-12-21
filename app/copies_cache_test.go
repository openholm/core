package app

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"openholm.com/core/changes"
	"openholm.com/core/config"
	"openholm.com/core/events"
	"openholm.com/core/menus"
)

// twoCacheApps opens two Apps with the cache module on one database (one SQLite file, or one test schema under make
// test-pg), as two copies of Openholm; a migrates and creates the site.
func twoCacheApps(t *testing.T) (a, b *App, ma, mb *cacheMod, siteID int64) {
	t.Helper()
	quietLogs(t)
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}
	ma = &cacheMod{renders: map[string]int{}, live: map[string]bool{}}
	mb = &cacheMod{renders: map[string]int{}, live: map[string]bool{}}
	a = openApp(t, cfg, t0, ma)
	b = openApp(t, cfg, t0, mb)
	if err := a.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a, b, ma, mb, createSite(t, a, "t.localhost", "t").ID
}

// registered enters a as a copy (as serve does), so its own rows are skipped by its polls.
func registered(t *testing.T, a *App) {
	t.Helper()
	leave, err := a.register(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(leave)
}

func pollChanges(t *testing.T, a *App) {
	t.Helper()
	if err := a.applyChanges(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func saveFooter(t *testing.T, a *App, siteID int64, label string) {
	t.Helper()
	items := []menus.Item{{ID: -1, Kind: menus.KindLink, URL: "/x", Labels: map[string]string{"en": label}}}
	if err := a.menus.Save(context.Background(), siteID, "footer", items, 0); err != nil {
		t.Fatal(err)
	}
}

// A change published on copy A drops what copy B cached once B polls the change log: B serves the new page.
func TestPublishOnAReplaysOnB(t *testing.T) {
	a, b, ma, mb, siteID := twoCacheApps(t)
	registered(t, a)
	registered(t, b)
	saveFooter(t, a, siteID, "A")
	if body := get(b, "t.localhost", "/f/one").Body.String(); !strings.Contains(body, "[A]") {
		t.Fatalf("B's first page:\n%s", body)
	}
	saveFooter(t, a, siteID, "B")
	a.events.Publish(context.Background(), events.Event{Name: events.MenusChanged, SiteID: siteID})
	if body := get(b, "t.localhost", "/f/one").Body.String(); !strings.Contains(body, "[A]") || mb.renders["/f/one"] != 1 {
		t.Fatalf("B dropped its page before it polled (renders %d):\n%s", mb.renders["/f/one"], body)
	}
	pollChanges(t, b)
	if body := get(b, "t.localhost", "/f/one").Body.String(); !strings.Contains(body, "[B]") || mb.renders["/f/one"] != 2 {
		t.Errorf("B after its poll (renders %d):\n%s", mb.renders["/f/one"], body)
	}
	// A skips its own rows: its poll drops nothing of what it cached.
	get(a, "t.localhost", "/f/one")
	pollChanges(t, a)
	get(a, "t.localhost", "/f/one")
	if ma.renders["/f/one"] != 1 {
		t.Errorf("A's poll applied its own change (renders %d)", ma.renders["/f/one"])
	}
	// A row is applied once: B's second poll drops nothing.
	pollChanges(t, b)
	if body := get(b, "t.localhost", "/f/one").Body.String(); mb.renders["/f/one"] != 2 {
		t.Errorf("B's second poll dropped the page again (renders %d):\n%s", mb.renders["/f/one"], body)
	}
}

// A CLI write in another process (a CLI-style App on the same SQLite file or test schema) reaches the server: its poll
// drops the cached pages and the site store's cache (here the primary host, which the old one now redirects to).
func TestCLIWriteFlushes(t *testing.T) {
	srv, cli, ms, _, siteID := twoCacheApps(t)
	registered(t, srv)
	ctx := context.Background()
	if rec := get(srv, "t.localhost", "/p/about"); rec.Code != 200 {
		t.Fatalf("first page = %d", rec.Code)
	}
	ref := strconv.FormatInt(siteID, 10)
	for _, verb := range []string{"add", "primary"} {
		if err := cli.RunCommand(ctx, []string{"site", "host", verb, "--site", ref, "--host", "www.t.localhost"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := flushRows(t, srv); n != 2 {
		t.Fatalf("flush rows = %d, want 2", n)
	}
	// The CLI process appended its own sites and event rows too: only the flush rows stay, so the poll proves that a
	// flush alone drops the site store and the render cache.
	if _, err := srv.db.ExecContext(ctx, `DELETE FROM core_changes WHERE kind <> 'flush'`); err != nil {
		t.Fatal(err)
	}
	if rec := get(srv, "t.localhost", "/p/about"); rec.Code != 200 || ms.renders["/p/about"] != 1 {
		t.Fatalf("before the poll = %d (renders %d), want the cached page", rec.Code, ms.renders["/p/about"])
	}
	pollChanges(t, srv)
	if n := srv.cache.Len(); n != 0 {
		t.Errorf("render cache holds %d entries after the poll, want none", n)
	}
	if rec := get(srv, "t.localhost", "/p/about"); rec.Code != 301 {
		t.Errorf("old host after the poll = %d, want 301 to the new primary", rec.Code)
	}
}

// flushRows counts the flush rows of the change log.
func flushRows(t *testing.T, a *App) int {
	t.Helper()
	var n int
	if err := a.db.QueryRowContext(context.Background(), `SELECT count(*) FROM core_changes WHERE kind = 'flush'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A copy whose last good poll is older than the window (less a margin) may have missed rows: it fails closed and drops
// every cache. Here a row written at t0 left the window before the stalled copy polled again.
func TestStalledPollDropsEverything(t *testing.T) {
	a, b, _, _, siteID := twoCacheApps(t)
	ctx := context.Background()
	clock := t0
	b.now = func() time.Time { return clock }
	registered(t, b)
	pollChanges(t, b)
	get(b, "t.localhost", "/p/about")
	clock = clock.Add(time.Second)
	pollChanges(t, b) // a good poll in time: nothing dropped
	if b.cache.Len() == 0 {
		t.Fatal("a poll in time dropped the cache")
	}
	missed := events.Event{Name: events.ContentPublished, SiteID: siteID, Type: "x.y", Doc: "other"}
	if err := changes.New(a.db, func() time.Time { return clock }, func() string { return "a" }).Append(ctx, changes.KindEvent, &missed); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(changes.Window + time.Second)
	pollChanges(t, b)
	if n := b.cache.Len(); n != 0 {
		t.Errorf("after a stalled poll the render cache holds %d entries, want none", n)
	}
}

// Polls that fail for longer than the window (less a margin) drop every cache, as the rows of that time may be lost.
func TestFailingPollsDropEverything(t *testing.T) {
	_, b, _, _, _ := twoCacheApps(t)
	ctx := context.Background()
	clock := t0
	b.now = func() time.Time { return clock }
	pollChanges(t, b)
	get(b, "t.localhost", "/p/about")
	if _, err := b.db.ExecContext(ctx, `DROP TABLE core_changes`); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Second)
	if err := b.applyChanges(ctx); err == nil {
		t.Fatal("a poll without its table succeeded")
	}
	if b.cache.Len() == 0 {
		t.Fatal("a short failure dropped the cache")
	}
	clock = clock.Add(changes.Window)
	if err := b.applyChanges(ctx); err == nil {
		t.Fatal("a poll without its table succeeded")
	}
	if n := b.cache.Len(); n != 0 {
		t.Errorf("after failing polls the render cache holds %d entries, want none", n)
	}
}

// A change whose row could not be appended (the database refused it) leaves a flush owed: the next poll tick appends
// one, and the other copy drops what it cached once it polls.
func TestFailedAppendOwesFlush(t *testing.T) {
	a, b, _, mb, siteID := twoCacheApps(t)
	ctx := context.Background()
	registered(t, a)
	registered(t, b)
	saveFooter(t, a, siteID, "A")
	get(b, "t.localhost", "/f/one")
	if _, err := a.db.ExecContext(ctx, `ALTER TABLE core_changes RENAME TO core_changes_away`); err != nil {
		t.Fatal(err)
	}
	saveFooter(t, a, siteID, "B")
	a.events.Publish(ctx, events.Event{Name: events.MenusChanged, SiteID: siteID})
	if _, err := a.db.ExecContext(ctx, `ALTER TABLE core_changes_away RENAME TO core_changes`); err != nil {
		t.Fatal(err)
	}
	if n := flushRows(t, a); n != 0 {
		t.Fatalf("flush rows before the tick = %d", n)
	}
	pollChanges(t, a)
	if n := flushRows(t, a); n != 1 {
		t.Fatalf("flush rows after A's tick = %d, want 1", n)
	}
	pollChanges(t, a) // paid: no second row
	if n := flushRows(t, a); n != 1 {
		t.Errorf("flush rows after A's second tick = %d, want 1", n)
	}
	pollChanges(t, b)
	if body := get(b, "t.localhost", "/f/one").Body.String(); !strings.Contains(body, "[B]") || mb.renders["/f/one"] != 2 {
		t.Errorf("B after its poll (renders %d):\n%s", mb.renders["/f/one"], body)
	}
}

// A stall logs its warning once, then once a minute while it lasts, not on every poll.
func TestStalledPollWarnsOncePerMinute(t *testing.T) {
	_, b, _, _, _ := twoCacheApps(t)
	logs := quietLogs(t)
	ctx := context.Background()
	clock := t0
	b.now = func() time.Time { return clock }
	pollChanges(t, b)
	if _, err := b.db.ExecContext(ctx, `DROP TABLE core_changes`); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(changes.Window)
	for range 30 { // 30 failing polls a second apart
		b.applyChanges(ctx)
		clock = clock.Add(time.Second)
	}
	if n := strings.Count(logs.String(), "no good poll for too long"); n != 1 {
		t.Errorf("warnings in 30 s = %d, want 1", n)
	}
	for range 40 {
		b.applyChanges(ctx)
		clock = clock.Add(time.Second)
	}
	if n := strings.Count(logs.String(), "no good poll for too long"); n != 2 {
		t.Errorf("warnings in 70 s = %d, want 2", n)
	}
}
