package schedule

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
)

var t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

// newStore opens a temp database with the core migrations applied; the clock is fixed at t0.
func newStore(t *testing.T) (*Store, *bun.DB) {
	t.Helper()
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	return NewStore(b, func() time.Time { return t0 }), b
}

func TestSetReplacesTime(t *testing.T) {
	ctx := context.Background()
	s, b := newStore(t)
	first, err := s.Set(ctx, b, 1, "pages", "e1", ActionPublish, t0.Add(time.Hour), 5)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == 0 || first.Failed || !first.At.Equal(t0.Add(time.Hour)) || first.CreatedBy != 5 || !first.CreatedAt.Equal(t0) {
		t.Fatalf("first = %+v", first)
	}
	second, err := s.Set(ctx, b, 1, "pages", "e1", ActionPublish, t0.Add(2*time.Hour), 6)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID || !second.At.Equal(t0.Add(2*time.Hour)) || second.CreatedBy != 6 {
		t.Fatalf("second = %+v, want id %d, new time and person", second, first.ID)
	}
	got, err := s.List(ctx, 1)
	if err != nil || len(got) != 1 {
		t.Fatalf("List = %+v, %v; want one row", got, err)
	}
	// The other action of the same entry is its own row.
	if _, err := s.Set(ctx, b, 1, "pages", "e1", ActionUnpublish, t0.Add(3*time.Hour), 5); err != nil {
		t.Fatal(err)
	}
	m, err := s.ForEntries(ctx, 1, []string{"e1", "e2"})
	if err != nil || len(m["e1"]) != 2 || len(m["e2"]) != 0 {
		t.Fatalf("ForEntries = %+v, %v", m, err)
	}
}

// The same entry id and action on two sites (or two types) are separate rows: the key is the site's and the type's.
func TestSetScopedBySiteAndType(t *testing.T) {
	ctx := context.Background()
	s, b := newStore(t)
	one, err := s.Set(ctx, b, 1, "pages", "e1", ActionPublish, t0.Add(time.Hour), 5)
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.Set(ctx, b, 2, "pages", "e1", ActionPublish, t0.Add(2*time.Hour), 6)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Set(ctx, b, 1, "posts", "e1", ActionPublish, t0.Add(3*time.Hour), 7)
	if err != nil {
		t.Fatal(err)
	}
	if one.ID == two.ID || one.ID == other.ID || two.SiteID != 2 || !two.At.Equal(t0.Add(2*time.Hour)) || other.Type != "posts" {
		t.Fatalf("rows = %+v / %+v / %+v; want three rows", one, two, other)
	}
	got, err := s.Get(ctx, one.ID)
	if err != nil || !got.At.Equal(t0.Add(time.Hour)) || got.CreatedBy != 5 {
		t.Fatalf("site 1 row = %+v, %v; want it untouched", got, err)
	}
	if l, err := s.List(ctx, 2); err != nil || len(l) != 1 || l[0].ID != two.ID {
		t.Fatalf("List(2) = %+v, %v", l, err)
	}
}

func TestSetClearsFailed(t *testing.T) {
	ctx := context.Background()
	s, b := newStore(t)
	sc, err := s.Set(ctx, b, 1, "pages", "e1", ActionPublish, t0.Add(time.Hour), 5)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Fail(ctx, sc.ID, "has issues"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, sc.ID)
	if err != nil || !got.Failed || got.Error != "has issues" || got.FailedAt == nil || !got.FailedAt.Equal(t0) {
		t.Fatalf("after Fail = %+v, %v", got, err)
	}
	again, err := s.Set(ctx, b, 1, "pages", "e1", ActionPublish, t0.Add(2*time.Hour), 5)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != sc.ID || again.Failed || again.Error != "" || again.FailedAt != nil {
		t.Fatalf("after Set = %+v, want the failed state cleared", again)
	}
	if _, err := s.Get(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing = %v, want ErrNotFound", err)
	}
}

func TestListOrder(t *testing.T) {
	ctx := context.Background()
	s, b := newStore(t)
	late, _ := s.Set(ctx, b, 1, "pages", "late", ActionPublish, t0.Add(3*time.Hour), 1)
	ok, _ := s.Set(ctx, b, 1, "pages", "ok", ActionPublish, t0.Add(time.Hour), 1)
	bad, _ := s.Set(ctx, b, 1, "pages", "bad", ActionPublish, t0.Add(time.Hour), 1)
	if _, err := s.Set(ctx, b, 2, "pages", "other-site", ActionPublish, t0.Add(time.Hour), 1); err != nil {
		t.Fatal(err)
	}
	if err := s.Fail(ctx, bad.ID, "x"); err != nil {
		t.Fatal(err)
	}
	got, err := s.List(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{bad.ID, ok.ID, late.ID}
	if len(got) != len(want) {
		t.Fatalf("List = %+v, want %d rows", got, len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("List[%d] = %d, want %d (by time, failed first on a tie)", i, got[i].ID, id)
		}
	}
}

func TestDeleteEntryBothActions(t *testing.T) {
	ctx := context.Background()
	s, b := newStore(t)
	p, _ := s.Set(ctx, b, 1, "pages", "e1", ActionPublish, t0.Add(time.Hour), 1)
	u, _ := s.Set(ctx, b, 1, "pages", "e1", ActionUnpublish, t0.Add(2*time.Hour), 1)
	keep, _ := s.Set(ctx, b, 1, "pages", "e2", ActionPublish, t0.Add(time.Hour), 1)
	// The same entry id of another type is another entry.
	other, _ := s.Set(ctx, b, 1, "posts", "e1", ActionPublish, t0.Add(time.Hour), 1)

	ids, err := s.DeleteEntry(ctx, b, 1, "pages", "e1", ActionUnpublish)
	if err != nil || len(ids) != 1 || ids[0] != u.ID {
		t.Fatalf("DeleteEntry(unpublish) = %v, %v; want [%d]", ids, err, u.ID)
	}
	ids, err = s.DeleteEntry(ctx, b, 1, "pages", "e1", "")
	if err != nil || len(ids) != 1 || ids[0] != p.ID {
		t.Fatalf("DeleteEntry(both) = %v, %v; want [%d]", ids, err, p.ID)
	}
	if ids, err = s.DeleteEntry(ctx, b, 1, "pages", "e1", ""); err != nil || len(ids) != 0 {
		t.Fatalf("DeleteEntry again = %v, %v; want none", ids, err)
	}
	if _, err := s.Get(ctx, keep.ID); err != nil {
		t.Fatalf("other entry lost its schedule: %v", err)
	}
	if _, err := s.Get(ctx, other.ID); err != nil {
		t.Fatalf("the entry of another type lost its schedule: %v", err)
	}
	if err := s.Delete(ctx, b, keep.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, keep.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
	}
}

func TestValidateLimits(t *testing.T) {
	pointer := func(err error) string {
		var ve module.ValidationError
		if !errors.As(err, &ve) || len(ve.Errors) != 1 {
			t.Fatalf("err = %v, want one validation error", err)
		}
		return ve.Errors[0].Pointer
	}
	if p := pointer(Validate(t0, t0.Add(59*time.Second), time.Time{})); p != "/publishAt" {
		t.Fatalf("59 s ahead: pointer %q", p)
	}
	if p := pointer(Validate(t0, t0.Add(366*24*time.Hour), time.Time{})); p != "/publishAt" {
		t.Fatalf("366 days ahead: pointer %q", p)
	}
	if p := pointer(Validate(t0, time.Time{}, t0.Add(366*24*time.Hour))); p != "/unpublishAt" {
		t.Fatalf("unpublish 366 days ahead: pointer %q", p)
	}
	pub := t0.Add(time.Hour)
	if p := pointer(Validate(t0, pub, pub)); p != "/unpublishAt" {
		t.Fatalf("unpublish == publish: pointer %q", p)
	}
	if p := pointer(Validate(t0, pub, pub.Add(-time.Minute))); p != "/unpublishAt" {
		t.Fatalf("unpublish < publish: pointer %q", p)
	}
	// Edges and the good cases.
	for name, args := range map[string][2]time.Time{
		"exactly 1 minute": {t0.Add(time.Minute), {}},
		"exactly 1 year":   {t0.Add(365 * 24 * time.Hour), {}},
		"both":             {pub, pub.Add(time.Hour)},
		"unpublish only":   {{}, pub},
		"none":             {{}, {}},
	} {
		if err := Validate(t0, args[0], args[1]); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// DeleteRun and FailRun act on the row as the run saw it: a row set again meanwhile (a new time) or failed is left
// alone, and so is one that is gone.
func TestRunGuards(t *testing.T) {
	ctx := context.Background()
	s, b := newStore(t)
	seen, _ := s.Set(ctx, b, 1, "pages", "e1", ActionPublish, t0.Add(-time.Minute), 1)

	// Set again at another time: the run's view is stale.
	if _, err := s.Set(ctx, b, 1, "pages", "e1", ActionPublish, t0.Add(time.Hour), 1); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.DeleteRun(ctx, seen); err != nil || ok {
		t.Fatalf("DeleteRun of a moved row = %v, %v; want false", ok, err)
	}
	if ok, err := s.FailRun(ctx, seen, "boom"); err != nil || ok {
		t.Fatalf("FailRun of a moved row = %v, %v; want false", ok, err)
	}
	if got, err := s.Get(ctx, seen.ID); err != nil || got.Failed || !got.At.Equal(t0.Add(time.Hour)) {
		t.Fatalf("moved row = %+v, %v; want it untouched", got, err)
	}

	// The row as it is now: FailRun marks it, then DeleteRun no longer takes it (it is failed, not due).
	now, _ := s.Get(ctx, seen.ID)
	if ok, err := s.FailRun(ctx, now, "boom"); err != nil || !ok {
		t.Fatalf("FailRun = %v, %v; want true", ok, err)
	}
	if got, _ := s.Get(ctx, seen.ID); !got.Failed || got.Error != "boom" || got.FailedAt == nil || !got.FailedAt.Equal(t0) {
		t.Fatalf("failed row = %+v", got)
	}
	if ok, err := s.DeleteRun(ctx, now); err != nil || ok {
		t.Fatalf("DeleteRun of a failed row = %v, %v; want false", ok, err)
	}

	// Set again at the same time: the run may delete it.
	again, _ := s.Set(ctx, b, 1, "pages", "e1", ActionPublish, t0.Add(time.Hour), 2)
	if ok, err := s.DeleteRun(ctx, again); err != nil || !ok {
		t.Fatalf("DeleteRun = %v, %v; want true", ok, err)
	}
	if _, err := s.Get(ctx, again.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after DeleteRun = %v, want ErrNotFound", err)
	}
	if ok, err := s.DeleteRun(ctx, again); err != nil || ok {
		t.Fatalf("DeleteRun of a gone row = %v, %v; want false", ok, err)
	}
	if ok, err := s.FailRun(ctx, again, "x"); err != nil || ok {
		t.Fatalf("FailRun of a gone row = %v, %v; want false", ok, err)
	}
}

// Lost lists the queued rows of every site that have no waiting run of the job: not a failed row, not one whose run
// waits or runs on a live copy, but one whose run failed, never was, or is running on a dead copy (or one before copies).
func TestLost(t *testing.T) {
	ctx := context.Background()
	s, b := newStore(t)
	set := func(site int64, entry string) Schedule {
		t.Helper()
		row, err := s.Set(ctx, b, site, "pages", entry, ActionPublish, t0.Add(time.Hour), 1)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	job := func(row Schedule, status, instance string) {
		t.Helper()
		if _, err := b.ExecContext(ctx, `INSERT INTO core_jobs (name, site_id, dedupe, payload, status, run_at, created_at,
			instance_id) VALUES ('core.scheduled_publish', ?, ?, '{}', ?, '2026-12-07T11:00:00Z', '2026-12-07T10:00:00Z', ?)`,
			row.SiteID, "schedule:"+strconv.FormatInt(row.ID, 10), status,
			sql.NullString{String: instance, Valid: instance != ""}); err != nil {
			t.Fatal(err)
		}
	}
	for id, seen := range map[string]time.Time{"live": t0, "dead": t0.Add(-time.Minute)} {
		if _, err := b.ExecContext(ctx, `INSERT INTO core_instances (id, release, hostname, started_at, seen_at)
			VALUES (?, 'R1', 'h', ?, ?)`, id, seen.Format(timeLayout), seen.Format(timeLayout)); err != nil {
			t.Fatal(err)
		}
	}
	waiting := set(1, "waiting")
	job(waiting, "queued", "")
	none := set(1, "none")
	gaveUp := set(2, "gave-up")
	job(gaveUp, "failed", "")
	runsLive := set(1, "runs-live")
	job(runsLive, "running", "live")
	runsDead := set(1, "runs-dead")
	job(runsDead, "running", "dead")
	runsOld := set(2, "runs-old")
	job(runsOld, "running", "")
	failed := set(1, "failed")
	if err := s.Fail(ctx, failed.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Lost(ctx, "core.scheduled_publish", "schedule:")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	if want := []int64{none.ID, gaveUp.ID, runsDead.ID, runsOld.ID}; !slices.Equal(ids, want) {
		t.Fatalf("Lost = %v, want %v", ids, want)
	}
}
