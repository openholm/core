package adminapi

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/jobs"
	"openholm.com/core/module"
	"openholm.com/core/schedule"
)

// countsEnv is a schedEnv whose menu holds a module's Inbox item (Perm perm) with an unread badge of 3; calls counts
// the badge's runs and on switches the module.
type countsEnv struct {
	*schedEnv
	calls int
	on    bool
}

func newCountsEnv(t *testing.T, perm string) *countsEnv {
	t.Helper()
	c := &countsEnv{on: true}
	s := &schedEnv{mail: &fakeMailer{}}
	s.collEnv = newCollEnvFull(t, collPerms, nil, func(b *bun.DB, d *Deps) {
		r := jobs.NewRunner(b, time.Now)
		if err := r.Define(jobs.Def{Name: JobScheduledPublish, Module: "core", Run: func(context.Context, jobs.Job) error { return nil }}); err != nil {
			t.Fatal(err)
		}
		s.store, s.db = schedule.NewStore(b, time.Now), b
		d.Schedules, d.Scheduler, d.Mailer = s.store, r, s.mail
		d.Menu = func() []module.MenuItem {
			return []module.MenuItem{{Section: module.SectionMessages, ID: "inbox", Label: "Inbox", Route: "/inbox", Perm: perm}}
		}
		d.Badges = []ModuleBadge{{Section: module.SectionMessages, Item: "inbox", Label: "inbox.unread",
			Count: func(context.Context, int64, int64) (int, string) { c.calls++; return 3, "/inbox" }}}
		d.ModuleOf = func(kind, id string) string {
			if kind == OwnedMenu && id == "messages/inbox" {
				return "forms"
			}
			return ""
		}
		d.ModuleOn = func(_ context.Context, _ int64, m string) (bool, error) { return m != "forms" || c.on, nil }
		s.deps = d
	})
	c.schedEnv = s
	return c
}

type countsOut struct {
	InboxUnread     int `json:"inboxUnread"`
	ScheduledFailed int `json:"scheduledFailed"`
}

func (c *countsEnv) counts(who string) countsOut {
	c.t.Helper()
	rec := c.do("GET", fmt.Sprintf("/sites/%d/counts", c.s1.ID), nil, withCookie(c.cookies[who]))
	if rec.Code != 200 {
		c.t.Fatalf("%s counts = %d %s", who, rec.Code, rec.Body)
	}
	var out countsOut
	decode(c.t, rec, &out)
	return out
}

// failOne schedules draft-own and fails the run, as the runner does when it gives up.
func (c *countsEnv) failOne() {
	c.t.Helper()
	c.seed()
	pub, _ := at(2)
	if rec := c.schedule("editor", "draft-own", map[string]any{"publishAt": pub}); rec.Code != 200 {
		c.t.Fatalf("schedule = %d %s", rec.Code, rec.Body)
	}
	if err := c.store.Fail(context.Background(), c.rows()[0].ID, "boom"); err != nil {
		c.t.Fatal(err)
	}
}

// The bell's numbers: the Inbox item's unread badge and the failed runs the person sees.
func TestCountsInboxAndFailed(t *testing.T) {
	c := newCountsEnv(t, "")
	if got := c.counts("editor"); got != (countsOut{InboxUnread: 3}) {
		t.Errorf("before = %+v, want 3 unread, no failed", got)
	}
	c.failOne()
	if got := c.counts("editor"); got != (countsOut{InboxUnread: 3, ScheduledFailed: 1}) {
		t.Errorf("after = %+v, want 3 unread and 1 failed", got)
	}
}

// Without the Inbox item's permission, or with its module off, the unread count is 0 and never asked; failed runs
// still count.
func TestCountsHiddenInbox(t *testing.T) {
	c := newCountsEnv(t, "users.manage")
	c.failOne()
	if got := c.counts("editor"); got != (countsOut{ScheduledFailed: 1}) || c.calls != 0 {
		t.Errorf("editor without the permission = %+v (badge asked %d times), want only the failed run", got, c.calls)
	}
	if got := c.counts("owner"); got.InboxUnread != 3 {
		t.Errorf("owner = %+v, want 3 unread", got)
	}
	c.on, c.calls = false, 0
	if got := c.counts("owner"); got.InboxUnread != 0 || c.calls != 0 {
		t.Errorf("module off = %+v (badge asked %d times), want 0 unread", got, c.calls)
	}
}

// A person with no role on the site gets no numbers.
func TestCountsNonMember(t *testing.T) {
	c := newCountsEnv(t, "")
	if rec := c.do("GET", fmt.Sprintf("/sites/%d/counts", c.s1.ID), nil, withCookie(c.cookies["other"])); rec.Code != 403 {
		t.Errorf("other site's editor = %d %s, want 403", rec.Code, rec.Body)
	}
}
