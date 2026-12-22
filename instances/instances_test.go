package instances

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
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

func liveIDs(t *testing.T, r *Registry) []string {
	t.Helper()
	live, err := r.Live(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, in := range live {
		ids = append(ids, in.ID)
	}
	return ids
}

func alive(t *testing.T, r *Registry, id string) bool {
	t.Helper()
	ok, err := r.Alive(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestRegistryLiveAndDead(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := New(b, clk.Now)
	versions := map[string]int64{"core": 20, "hello": 3}
	id, err := r.Start(ctx, "R1", versions)
	if err != nil {
		t.Fatal(err)
	}
	if id == "" || r.ID() != id {
		t.Fatalf("Start id = %q, ID() = %q", id, r.ID())
	}

	live, err := r.Live(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 {
		t.Fatalf("live = %+v, want one", live)
	}
	got := live[0]
	if got.ID != id || got.Release != "R1" || got.Hostname == "" || !reflect.DeepEqual(got.Versions, versions) ||
		!got.StartedAt.Equal(t0) || !got.SeenAt.Equal(t0) {
		t.Errorf("instance = %+v", got)
	}

	// Another copy registers beside it, a little later; the first one beats at t0+5s.
	clk.Advance(2 * time.Second)
	other := New(b, clk.Now)
	oid, err := other.Start(ctx, "R2", nil)
	if err != nil {
		t.Fatal(err)
	}
	clk.Advance(3 * time.Second)
	if err := r.Beat(ctx); err != nil {
		t.Fatal(err)
	}
	if ids := liveIDs(t, r); !reflect.DeepEqual(ids, []string{id, oid}) {
		t.Errorf("live = %v, want [%s %s] (by start)", ids, id, oid)
	}

	// Unseen for 29 s it is alive; for 31 s it is dead.
	clk.Advance(29 * time.Second)
	if !alive(t, other, id) {
		t.Error("alive 29 s after its beat: want true")
	}
	if ids := liveIDs(t, other); !reflect.DeepEqual(ids, []string{id}) {
		t.Errorf("live at beat+29s = %v, want [%s] (the other unseen for 32 s)", ids, id)
	}
	clk.Advance(2 * time.Second)
	if alive(t, other, id) {
		t.Error("alive 31 s after its beat: want false")
	}
	if ids := liveIDs(t, other); len(ids) != 0 {
		t.Errorf("live at beat+31s = %v, want none", ids)
	}
	if alive(t, r, "nope") {
		t.Error("an unknown id is alive")
	}

	// A beat brings it back.
	if err := r.Beat(ctx); err != nil {
		t.Fatal(err)
	}
	if !alive(t, other, id) {
		t.Error("alive after a new beat: want true")
	}
}

func TestStopRemovesRow(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := New(b, clk.Now)
	id, err := r.Start(ctx, "R1", map[string]int64{"core": 20})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if alive(t, r, id) {
		t.Error("alive after Stop")
	}
	var n int
	if err := b.QueryRowContext(ctx, `SELECT count(*) FROM core_instances`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("rows after Stop = %d, want 0", n)
	}
}

// A beat puts back a row that is gone (pruned while the copy was paused longer than DeadAfter).
func TestBeatRestoresRow(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := New(b, clk.Now)
	id, err := r.Start(ctx, "R1", map[string]int64{"core": 20})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ExecContext(ctx, `DELETE FROM core_instances`); err != nil {
		t.Fatal(err)
	}
	clk.Advance(BeatEvery)
	if err := r.Beat(ctx); err != nil {
		t.Fatal(err)
	}
	live, err := r.Live(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 || live[0].ID != id || live[0].Release != "R1" || !live[0].StartedAt.Equal(t0) ||
		!live[0].SeenAt.Equal(t0.Add(BeatEvery)) || live[0].Versions["core"] != 20 {
		t.Errorf("live = %+v", live)
	}
}

// Start drops the rows of copies that died without Stop.
func TestStartPrunesDeadRows(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	if _, err := New(b, clk.Now).Start(ctx, "crashed", nil); err != nil {
		t.Fatal(err)
	}
	clk.Advance(DeadAfter + time.Second)
	if _, err := New(b, clk.Now).Start(ctx, "R2", nil); err != nil {
		t.Fatal(err)
	}
	var releases []string
	if err := b.NewRaw(`SELECT release FROM core_instances`).Scan(ctx, &releases); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(releases, []string{"R2"}) {
		t.Errorf("rows = %v, want only R2", releases)
	}
}

// Run beats every BeatEvery on the registry's clock until its context ends.
func TestRunBeats(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := New(b, clk.Now)
	r.SetTimer(clk.Timer)
	if _, err := r.Start(ctx, "R1", nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Run(ctx)
	}()
	for i := 1; i <= 2; i++ {
		clk.WaitTimerAt(t, t0.Add(time.Duration(i)*BeatEvery))
		clk.Advance(BeatEvery)
		want := t0.Add(time.Duration(i) * BeatEvery)
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			live, err := r.Live(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(live) == 1 && live[0].SeenAt.Equal(want) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("beat %d: live = %+v, want seen at %s", i, live, want)
			}
		}
	}
	cancel()
	<-done
}

// Running says since when this copy's release runs: the earliest start of its live copies, so a copy added later does
// not move it; copies of another release and dead ones do not count.
func TestRunning(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	start := func(release string) *Registry {
		t.Helper()
		r := New(b, clk.Now)
		if _, err := r.Start(ctx, release, nil); err != nil {
			t.Fatal(err)
		}
		return r
	}
	since := func(r *Registry, want time.Time) {
		t.Helper()
		release, got, err := r.Running(ctx)
		if err != nil || release != "R2" || !got.Equal(want) {
			t.Errorf("Running = %q, %v, %v; want R2 since %v", release, got, err, want)
		}
	}
	if release, at, err := New(b, clk.Now).Running(ctx); err != nil || release != "" || !at.IsZero() {
		t.Errorf("Running before Start = %q, %v, %v; want nothing", release, at, err)
	}
	start("R1")
	clk.Advance(5 * time.Second)
	first := start("R2")
	clk.Advance(5 * time.Second)
	second := start("R2")
	since(first, t0.Add(5*time.Second))
	since(second, t0.Add(5*time.Second))

	// The first copy dies: the second one's own start counts, also while its row is stale.
	clk.Advance(DeadAfter)
	since(second, t0.Add(10*time.Second))
}
