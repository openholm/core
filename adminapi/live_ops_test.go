package adminapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/auth"
	"openholm.com/core/events"
	"openholm.com/core/live"
	"openholm.com/core/module"
)

// liveEnv is a collEnv with a hub, a "shop" collection of a module that is off and an Inbox item for editors, served
// over HTTP: a recorder would hide a stream that is held back.
type liveEnv struct {
	*collEnv
	hub  *live.Hub
	deps *Deps
	srv  *httptest.Server
}

func newLiveEnv(t *testing.T, beat time.Duration) *liveEnv {
	t.Helper()
	old := liveBeat
	liveBeat = beat
	l := &liveEnv{hub: live.New()}
	perms := append(append([]module.Permission{}, collPerms...),
		module.Permission{ID: "forms.inbox", Label: "Inbox", Group: "Forms", Defaults: []string{"editor"}},
		module.Permission{ID: "shop.edit", Label: "Shop", Group: "Shop", Defaults: []string{"editor"}})
	l.collEnv = newCollEnvFull(t, perms, nil, func(_ *bun.DB, d *Deps) {
		d.Live = l.hub
		d.Menu = func() []module.MenuItem {
			return []module.MenuItem{{Section: module.SectionMessages, ID: "inbox", Label: "Inbox", Route: "/inbox", Perm: "forms.inbox"}}
		}
		d.ModuleOf = func(kind, id string) string {
			if kind == OwnedCollection && id == "shop.item" {
				return "shop"
			}
			return ""
		}
		d.ModuleOn = func(_ context.Context, _ int64, m string) (bool, error) { return m != "shop", nil }
		l.deps = d
	}, module.CollectionDef{Type: "shop.item", Label: "Items", Section: "content", TitleField: "title",
		Fields: json.RawMessage(`{"type":"object"}`), Perms: module.CollectionPerms{Edit: "shop.edit"}, Impl: newFakeColl()})
	l.srv = httptest.NewServer(l.h)
	t.Cleanup(func() {
		l.hub.Close()
		l.srv.Close()
		liveBeat = old
	})
	return l
}

func (l *liveEnv) request(who string, opts ...reqOpt) *http.Response {
	l.t.Helper()
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/api/v1/sites/%d/events", l.srv.URL, l.s1.ID), nil)
	if err != nil {
		l.t.Fatal(err)
	}
	withCookie(l.cookies[who])(req)
	for _, o := range opts {
		o(req)
	}
	res, err := l.srv.Client().Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { res.Body.Close() })
	return res
}

// open starts who's stream and returns its signals; the channel is closed when the stream ends.
func (l *liveEnv) open(who string) (*http.Response, <-chan live.Signal) {
	l.t.Helper()
	res := l.request(who)
	if res.StatusCode != 200 {
		l.t.Fatalf("%s: stream = %d", who, res.StatusCode)
	}
	r := bufio.NewReader(res.Body)
	if first, err := r.ReadString('\n'); err != nil || first != ": ok\n" {
		l.t.Fatalf("first line = %q, %v", first, err)
	}
	ch := make(chan live.Signal, 100)
	go func() {
		defer close(ch)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: "); ok {
				var s live.Signal
				if json.Unmarshal([]byte(data), &s) == nil {
					ch <- s
				}
			}
		}
	}()
	return res, ch
}

// next is the next signal of ch, "" when none comes within a while, "end" when the stream ended.
func next(ch <-chan live.Signal, wait time.Duration) string {
	select {
	case s, ok := <-ch:
		if !ok {
			return "end"
		}
		return s.Name + " " + s.Type + " " + s.Entry
	case <-time.After(wait):
		return ""
	}
}

func (l *liveEnv) saved(typ, entry string) {
	l.hub.Publish(live.Signal{SiteID: l.s1.ID, Name: events.ContentSaved, Type: typ, Entry: entry})
}

func TestLiveSendsAtOnce(t *testing.T) {
	l := newLiveEnv(t, time.Minute)
	res, ch := l.open("editor")
	for k, want := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-store, no-transform", "X-Accel-Buffering": "no"} {
		if got := strings.Join(res.Header.Values(k), "|"); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	l.saved("pages.page", "p1")
	if got := next(ch, time.Second); got != "content.saved pages.page p1" {
		t.Errorf("signal = %q", got)
	}
	l.hub.Publish(live.Signal{SiteID: l.s2.ID, Name: events.ContentSaved, Type: "pages.page", Entry: "far"})
	l.saved("pages.page", "p2")
	if got := next(ch, time.Second); got != "content.saved pages.page p2" {
		t.Errorf("after another site's change = %q", got)
	}
}

// The beat is an event a script can hear.
func TestLiveBeats(t *testing.T) {
	l := newLiveEnv(t, 50*time.Millisecond)
	res := l.request("editor")
	buf := make([]byte, len(": ok\n\nevent: beat\ndata: 1\n\n"))
	if _, err := io.ReadFull(res.Body, buf); err != nil || string(buf) != ": ok\n\nevent: beat\ndata: 1\n\n" {
		t.Errorf("stream = %q, %v", buf, err)
	}
}

func TestLiveRights(t *testing.T) {
	l := newLiveEnv(t, time.Minute)
	sig := func(name, typ string) live.Signal { return live.Signal{SiteID: l.s1.ID, Name: name, Type: typ} }
	for _, c := range []struct {
		who  string
		s    live.Signal
		want bool
	}{
		{"owner", sig(events.ContentSaved, "pages.page"), true},
		{"editor", sig(events.ContentPublished, "pages.page"), true},
		{"author", sig(events.ContentSaved, "pages.page"), true}, // edits their own
		{"clerk", sig(events.ContentSaved, "pages.page"), false},
		{"clerk", sig(events.SchedulesChanged, "pages.page"), false},
		{"editor", sig(events.SchedulesChanged, "pages.page"), true},
		{"editor", sig(events.ContentSaved, "no.type"), false},
		{"owner", sig(events.ContentSaved, "shop.item"), false}, // its module is off
		{"owner", sig(events.JobsChanged, ""), true},
		{"editor", sig(events.JobsChanged, ""), false},
		{"editor", sig("forms.submitted", ""), true},
		{"author", sig("forms.changed", ""), false},
		{"clerk", sig(live.Resync, ""), true},
		{"owner", sig(events.SettingsChanged, ""), false}, // not a signal
	} {
		if got := l.deps.maySignal(context.Background(), l.users[c.who], l.s1, c.s); got != c.want {
			t.Errorf("%s, %s %s = %t, want %t", c.who, c.s.Name, c.s.Type, got, c.want)
		}
	}
}

func TestLiveRoleTakenAway(t *testing.T) {
	l := newLiveEnv(t, 300*time.Millisecond)
	_, ch := l.open("editor")
	if err := l.auth.SetSiteRole(context.Background(), l.users["editor"].ID, l.s1.ID, nil); err != nil {
		t.Fatal(err)
	}
	l.saved("pages.page", "p1")
	if got := next(ch, 5*time.Second); got != "end" {
		t.Errorf("after the role went = %q, want the end", got)
	}
}

func TestLiveEndsOnSignOut(t *testing.T) {
	l := newLiveEnv(t, 50*time.Millisecond)
	_, ch := l.open("editor")
	if got := next(ch, 200*time.Millisecond); got != "" {
		t.Fatalf("a signed-in stream gave %q", got)
	}
	if err := l.auth.RevokeSession(context.Background(), l.cookies["editor"].Value); err != nil {
		t.Fatal(err)
	}
	if got := next(ch, 5*time.Second); got != "end" {
		t.Errorf("after the sign-out = %q, want the end", got)
	}
}

func TestLiveEndsWithTheHub(t *testing.T) {
	l := newLiveEnv(t, time.Minute)
	_, ch := l.open("owner")
	l.hub.Close()
	if got := next(ch, 2*time.Second); got != "end" {
		t.Errorf("after Close = %q, want the end", got)
	}
}

func TestLiveRefused(t *testing.T) {
	l := newLiveEnv(t, time.Minute)
	if res := l.request("no one"); res.StatusCode != 401 {
		t.Errorf("no session = %d, want 401", res.StatusCode)
	}
	if res := l.request("other"); res.StatusCode != 403 {
		t.Errorf("no role on the site = %d, want 403", res.StatusCode)
	}
	_, secret, err := l.auth.CreateAccessToken(context.Background(), auth.NewAccessToken{UserID: l.users["owner"].ID, Name: "t", AllSites: true})
	if err != nil {
		t.Fatal(err)
	}
	res := l.request("no one", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+secret) })
	if res.StatusCode != 403 {
		t.Errorf("a token = %d, want 403", res.StatusCode)
	}
}
