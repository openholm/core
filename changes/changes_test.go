package changes

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/events"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/jobs/jobstest"
	"openholm.com/core/migrate"
)

var t0 = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

// newDB opens a migrated core database (a schema of its own under make test-pg).
func newDB(t *testing.T) *bun.DB {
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
	return b
}

func id(s string) func() string { return func() string { return s } }

// insert writes a row as another copy would, with the id given.
func insert(t *testing.T, b *bun.DB, rowID int64, at time.Time, instance, kind string) {
	t.Helper()
	if _, err := b.ExecContext(context.Background(), `INSERT INTO core_changes (id, at, instance_id, kind, event)
		VALUES (?, ?, ?, ?, '')`, rowID, at.UTC().Format(timeLayout), instance, kind); err != nil {
		t.Fatal(err)
	}
}

func poll(t *testing.T, l *Log) []int64 {
	t.Helper()
	cs, err := l.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, c := range cs {
		ids = append(ids, c.ID)
	}
	return ids
}

// On Postgres a row with a lower id may commit after one with a higher id was read: the window still finds it, once.
func TestPollWindowOutOfOrder(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	l := New(b, clk.Now, id("b"))
	insert(t, b, 2, t0, "a", KindSites)
	if got := poll(t, l); !reflect.DeepEqual(got, []int64{2}) {
		t.Fatalf("first poll = %v, want [2]", got)
	}
	insert(t, b, 1, t0, "a", KindFlush) // committed late
	clk.Advance(time.Second)
	if got := poll(t, l); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("second poll = %v, want [1]", got)
	}
	if got := poll(t, l); len(got) != 0 {
		t.Fatalf("third poll = %v, want none", got)
	}
	// Beyond the window a row is not read any more, even one never applied.
	insert(t, b, 3, t0, "a", KindSites)
	clk.Advance(Window + time.Second)
	if got := poll(t, l); len(got) != 0 {
		t.Errorf("poll after the window = %v, want none", got)
	}
	insert(t, b, 4, clk.Now(), "a", KindSites)
	if got := poll(t, l); !reflect.DeepEqual(got, []int64{4}) {
		t.Errorf("poll of a fresh row = %v, want [4]", got)
	}
}

// A copy skips its own rows; the rows of a process that is not a copy (instance "") are everyone's, its own included.
func TestPollSkipsOwnRows(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	la, lb, cli := New(b, clk.Now, id("a")), New(b, clk.Now, id("b")), New(b, clk.Now, id(""))
	e := events.Event{Name: events.ContentPublished, SiteID: 3, Type: "pages.page", Doc: "d1", Entry: "e1", Locale: "en"}
	if err := la.Append(ctx, KindEvent, &e); err != nil {
		t.Fatal(err)
	}
	if err := lb.Append(ctx, KindSites, nil); err != nil {
		t.Fatal(err)
	}
	if err := cli.Append(ctx, KindFlush, nil); err != nil {
		t.Fatal(err)
	}
	ca, err := la.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ca) != 2 || ca[0].Kind != KindSites || ca[0].Instance != "b" || ca[1].Kind != KindFlush || ca[1].Instance != "" {
		t.Errorf("a polled %+v, want b's sites then the CLI's flush", ca)
	}
	cb, err := lb.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cb) != 2 || cb[0].Kind != KindEvent || cb[0].Event == nil || *cb[0].Event != e || cb[1].Kind != KindFlush {
		t.Errorf("b polled %+v, want a's event then the CLI's flush", cb)
	}
	if got := poll(t, cli); len(got) != 3 {
		t.Errorf("a process without an id polled %v, want all 3 rows", got)
	}
	if err := la.Append(ctx, "bogus", nil); err == nil {
		t.Error("an unknown kind was appended")
	}
	if err := la.Append(ctx, KindEvent, nil); err == nil {
		t.Error("an event row without its event was appended")
	}
}

// Prune drops the rows older than an hour.
func TestPrune(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	l := New(b, clk.Now, id("a"))
	insert(t, b, 1, t0.Add(-2*time.Hour), "b", KindSites)
	insert(t, b, 2, t0.Add(-KeepFor-time.Second), "b", KindSites)
	insert(t, b, 3, t0.Add(-30*time.Minute), "b", KindSites)
	insert(t, b, 4, t0, "b", KindSites)
	if err := l.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	if err := b.NewRaw(`SELECT id FROM core_changes ORDER BY id`).Scan(ctx, &ids); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ids, []int64{3, 4}) {
		t.Errorf("rows left = %v, want [3 4]", ids)
	}
}
