package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/jobs/jobstest"
	"openholm.com/core/migrate"
)

var t0 = time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

func openDB(t *testing.T, path string) *bun.DB {
	t.Helper()
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	return b
}

func newDB(t *testing.T) *bun.DB { return openDB(t, filepath.Join(t.TempDir(), "openholm.db")) }

func newRunner(b *bun.DB, clk *jobstest.Clock) *Runner {
	r := NewRunner(b, clk.Now)
	r.SetTimer(clk.Timer)
	return r
}

// start runs r until the test ends; cleanup stops it and waits for it to return.
func start(t *testing.T, r *Runner) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Run did not return after cancel")
		}
	})
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// poll lets the sleeping runner look at the queue once more. An enqueue inside a transaction wakes the runner before
// the commit; on Postgres that look may miss the row, and the next poll finds it. Call it after the commit.
func poll(t *testing.T, clk *jobstest.Clock) {
	t.Helper()
	clk.WaitTimer(t)
	clk.Advance(PollEvery)
}

type row struct {
	ID         int64
	SiteID     int64
	Dedupe     sql.NullString
	Payload    string
	Status     string
	Attempts   int
	RunAt      string
	FinishedAt sql.NullString
	LastError  sql.NullString
}

func rows(t *testing.T, b *bun.DB, name string) []row {
	t.Helper()
	rs, err := b.QueryContext(context.Background(), `SELECT id, site_id, dedupe, payload, status, attempts, run_at,
		finished_at, last_error FROM core_jobs WHERE name = ? ORDER BY id`, name)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []row
	for rs.Next() {
		var x row
		if err := rs.Scan(&x.ID, &x.SiteID, &x.Dedupe, &x.Payload, &x.Status, &x.Attempts, &x.RunAt, &x.FinishedAt,
			&x.LastError); err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// statuses lists the statuses of name's rows by id.
func statuses(t *testing.T, b *bun.DB, name string) []string {
	var out []string
	for _, x := range rows(t, b, name) {
		out = append(out, x.Status)
	}
	return out
}

func define(t *testing.T, r *Runner, d Def) {
	t.Helper()
	if err := r.Define(d); err != nil {
		t.Fatal(err)
	}
}

func enqueue(t *testing.T, r *Runner, b bun.IDB, name string, siteID int64, payload any, dedupe string) {
	t.Helper()
	if err := r.Enqueue(context.Background(), b, name, siteID, payload, dedupe); err != nil {
		t.Fatal(err)
	}
}

// Review Focus 3: a job enqueued in a transaction that rolls back never exists; one that commits runs.
func TestEnqueueRollsBack(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	ran := make(chan Job, 4)
	define(t, r, Def{Name: "t.mail", Module: "t", Run: func(_ context.Context, j Job) error { ran <- j; return nil }})
	start(t, r)

	tx, err := b.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	enqueue(t, r, tx, "t.mail", 1, map[string]string{"to": "a"}, "")
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, b, "t.mail"); len(got) != 0 {
		t.Fatalf("rows after rollback = %+v, want none", got)
	}

	if err := b.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		return r.Enqueue(ctx, tx, "t.mail", 1, map[string]string{"to": "b"}, "")
	}); err != nil {
		t.Fatal(err)
	}
	poll(t, clk)
	select {
	case j := <-ran:
		if string(j.Payload) != `{"to":"b"}` || j.SiteID != 1 || j.Attempt != 1 {
			t.Errorf("job = %+v, want the committed one, attempt 1", j)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the committed job did not run")
	}
	eventually(t, "job done", func() bool { return slices.Equal(statuses(t, b, "t.mail"), []string{"done"}) })
	if len(ran) != 0 {
		t.Error("the rolled-back job ran")
	}
}

// Review Focus 4: rows left running by a crash go back to the queue when Run starts, and run.
func TestRecoverRunningAtStart(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	if _, err := b.Exec(`INSERT INTO core_jobs (name, site_id, payload, status, attempts, run_at, started_at, created_at)
		VALUES ('t.sync', 0, '{}', 'running', 1, ?, ?, ?)`, stamp(t0.Add(-time.Minute)), stamp(t0.Add(-time.Minute)),
		stamp(t0.Add(-time.Minute))); err != nil {
		t.Fatal(err)
	}
	r := newRunner(b, clk)
	ran := make(chan Job, 2)
	define(t, r, Def{Name: "t.sync", Module: "t", Run: func(_ context.Context, j Job) error { ran <- j; return nil }})
	start(t, r)
	select {
	case j := <-ran:
		if j.Attempt != 2 {
			t.Errorf("attempt = %d, want 2 (the interrupted run counts)", j.Attempt)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the interrupted job did not run again")
	}
	eventually(t, "job done", func() bool { return slices.Equal(statuses(t, b, "t.sync"), []string{"done"}) })
}

// Review Focus 3/4: a failing job is retried after 30 s, 2 m, 10 m, 1 h and 6 h; the 6th failure marks it failed.
func TestRetriesThenFailed(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	var mu sync.Mutex
	var attempts []int
	define(t, r, Def{Name: "t.flaky", Module: "t", Run: func(_ context.Context, j Job) error {
		mu.Lock()
		attempts = append(attempts, j.Attempt)
		mu.Unlock()
		return errors.New("boom")
	}})
	enqueue(t, r, b, "t.flaky", 0, nil, "")
	start(t, r)

	for i, d := range []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, time.Hour, 6 * time.Hour} {
		var x row
		eventually(t, "failed attempt waiting for its retry", func() bool {
			got := rows(t, b, "t.flaky")
			if len(got) != 1 {
				return false
			}
			x = got[0]
			return x.Status == StatusQueued && x.Attempts == i+1
		})
		if want := stamp(clk.Now().Add(d)); x.RunAt != want {
			t.Fatalf("after attempt %d run_at = %s, want %s", i+1, x.RunAt, want)
		}
		if x.LastError.String != "boom" {
			t.Errorf("after attempt %d last_error = %q", i+1, x.LastError.String)
		}
		if i == 0 {
			// The failed attempt keeps its times while it waits for the retry: the jobs screen shows it as the last run.
			runs, err := r.Runs(context.Background(), "t.flaky", 5)
			if err != nil || len(runs) != 1 || runs[0].StartedAt.IsZero() || !runs[0].FinishedAt.Equal(t0) {
				t.Errorf("runs after attempt 1 = %+v, %v; want started and finished at %s", runs, err, t0)
			}
		}
		clk.WaitTimer(t)
		clk.Advance(d)
	}
	var x row
	eventually(t, "job failed", func() bool {
		x = rows(t, b, "t.flaky")[0]
		return x.Status == StatusFailed
	})
	if x.Attempts != 6 || x.LastError.String != "boom" || !x.FinishedAt.Valid {
		t.Errorf("failed row = %+v, want 6 attempts, last_error boom, finished_at", x)
	}
	mu.Lock()
	if !slices.Equal(attempts, []int{1, 2, 3, 4, 5, 6}) {
		t.Errorf("attempts = %v", attempts)
	}
	mu.Unlock()

	// Retry puts it back with the attempts reset.
	if err := r.Retry(context.Background(), x.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "retried job failed again once", func() bool {
		y := rows(t, b, "t.flaky")[0]
		return y.Status == StatusQueued && y.Attempts == 1
	})
	if err := r.Retry(context.Background(), x.ID); !errors.Is(err, ErrNotFailed) {
		t.Errorf("Retry of a queued job = %v, want ErrNotFailed", err)
	}
}

// The same job never runs twice at once, even with a free slot; a different dedupe key is another job.
func TestSameJobNeverParallel(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	var mu sync.Mutex
	cur, peak := map[string]int{}, map[string]int{}
	gate := make(chan struct{})
	run := func(ctx context.Context, j Job) error {
		mu.Lock()
		cur[j.Name]++
		peak[j.Name] = max(peak[j.Name], cur[j.Name])
		mu.Unlock()
		select {
		case <-gate:
		case <-ctx.Done():
		}
		mu.Lock()
		cur[j.Name]--
		mu.Unlock()
		return nil
	}
	define(t, r, Def{Name: "t.same", Module: "t", Run: run})
	define(t, r, Def{Name: "t.keyed", Module: "t", Run: run})
	enqueue(t, r, b, "t.same", 0, nil, "")
	enqueue(t, r, b, "t.same", 0, nil, "")
	start(t, r)

	eventually(t, "first run started", func() bool { mu.Lock(); defer mu.Unlock(); return cur["t.same"] == 1 })
	time.Sleep(200 * time.Millisecond) // a second claim would have happened in the same pass
	if got := statuses(t, b, "t.same"); !slices.Equal(got, []string{"running", "queued"}) {
		t.Fatalf("statuses = %v, want one running, one waiting", got)
	}
	close(gate)
	eventually(t, "both done", func() bool { return slices.Equal(statuses(t, b, "t.same"), []string{"done", "done"}) })
	mu.Lock()
	if peak["t.same"] != 1 {
		t.Errorf("t.same ran %d at once", peak["t.same"])
	}
	mu.Unlock()

	// One waiting row per key: the second "a" is dropped, "b" is another job. One transaction, or the runner could
	// take the first "a" before the second is enqueued, which would then rightly get a row of its own.
	if err := b.RunInTx(context.Background(), nil, func(_ context.Context, tx bun.Tx) error {
		enqueue(t, r, tx, "t.keyed", 0, nil, "a")
		enqueue(t, r, tx, "t.keyed", 0, nil, "a")
		enqueue(t, r, tx, "t.keyed", 0, nil, "b")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	poll(t, clk)
	eventually(t, "keyed done", func() bool { return slices.Equal(statuses(t, b, "t.keyed"), []string{"done", "done"}) })
}

// Heavy jobs run one at a time, light ones beside them, two in all.
func TestHeavyOneAtATime(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	var mu sync.Mutex
	var curHeavy, curAll, peakHeavy, peakAll, finished int
	release := make(chan struct{})
	run := func(heavy bool) func(context.Context, Job) error {
		return func(ctx context.Context, _ Job) error {
			mu.Lock()
			curAll++
			if heavy {
				curHeavy++
			}
			peakAll, peakHeavy = max(peakAll, curAll), max(peakHeavy, curHeavy)
			mu.Unlock()
			select {
			case <-release:
			case <-ctx.Done():
			}
			mu.Lock()
			curAll--
			if heavy {
				curHeavy--
			}
			finished++
			mu.Unlock()
			return nil
		}
	}
	define(t, r, Def{Name: "t.encode", Module: "t", Heavy: true, Run: run(true)})
	define(t, r, Def{Name: "t.light", Module: "t", Run: run(false)})
	for _, k := range []string{"1", "2", "3"} {
		enqueue(t, r, b, "t.encode", 0, nil, k)
	}
	for _, k := range []string{"a", "b", "c"} {
		enqueue(t, r, b, "t.light", 0, nil, k)
	}
	start(t, r)

	eventually(t, "a heavy and a light job running", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return curHeavy == 1 && curAll == 2
	})
	for n := 1; n <= 6; n++ {
		release <- struct{}{}
		eventually(t, "a job finished", func() bool { mu.Lock(); defer mu.Unlock(); return finished == n })
		if n < 6 {
			eventually(t, "the next job started", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return curAll == min(2, 6-n)
			})
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if peakHeavy != 1 || peakAll != 2 {
		t.Errorf("peak heavy = %d, all = %d; want 1 and 2", peakHeavy, peakAll)
	}
}

func TestScheduleDaily(t *testing.T) {
	s, err := parseSchedule("daily 03:30")
	if err != nil {
		t.Fatal(err)
	}
	at := func(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, time.UTC) }
	if got := s.next(at(21, 3, 31)); !got.Equal(at(22, 3, 30)) {
		t.Errorf("next from 03:31 = %v, want next day 03:30", got)
	}
	if got := s.next(at(21, 3, 29)); !got.Equal(at(21, 3, 30)) {
		t.Errorf("next from 03:29 = %v, want same day 03:30", got)
	}
	e, err := parseSchedule("every 15m")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.next(at(21, 3, 31)); !got.Equal(at(21, 3, 46)) {
		t.Errorf("every 15m next = %v", got)
	}
	for _, bad := range []string{"daily 3:30", "daily 24:00", "daily 03:60", "every", "every 0s", "every -5m",
		"every 10s", "hourly", "Daily 03:30"} {
		if _, err := parseSchedule(bad); err == nil {
			t.Errorf("parseSchedule(%q) = nil error", bad)
		}
	}

	b := newDB(t)
	clk := jobstest.NewClock(at(21, 3, 31))
	r := newRunner(b, clk)
	if err := r.Define(Def{Name: "t.bad", Module: "t", Schedule: "daily 3:30", Run: func(context.Context, Job) error { return nil }}); err == nil {
		t.Error("Define with a bad schedule = nil error")
	}
	ran := make(chan time.Time, 4)
	define(t, r, Def{Name: "t.daily", Module: "t", Schedule: "daily 03:30", Run: func(context.Context, Job) error {
		ran <- clk.Now()
		return nil
	}})
	if err := r.Enqueue(context.Background(), b, "t.daily", 0, nil, ""); err == nil {
		t.Error("Enqueue of a scheduled job = nil error")
	}
	start(t, r)
	eventually(t, "the next run queued", func() bool { return len(rows(t, b, "t.daily")) == 1 })
	x := rows(t, b, "t.daily")[0]
	if x.RunAt != stamp(at(22, 3, 30)) || x.Status != StatusQueued || x.Dedupe.String != "schedule" {
		t.Fatalf("scheduled row = %+v, want queued for 2026-11-22 03:30 with dedupe schedule", x)
	}

	clk.WaitTimer(t)
	clk.Advance(at(22, 3, 30).Sub(clk.Now()))
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the daily job did not run at 03:30")
	}
	eventually(t, "the run after queued", func() bool {
		got := rows(t, b, "t.daily")
		return len(got) == 2 && got[0].Status == StatusDone && got[1].RunAt == stamp(at(23, 3, 30))
	})

	// Run now pulls the waiting run forward; the one after keeps the schedule.
	if err := r.RunNow(context.Background(), "t.daily"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("Run now did not run the job")
	}
	eventually(t, "the run after Run now queued", func() bool {
		got := rows(t, b, "t.daily")
		return len(got) == 3 && got[1].Status == StatusDone && got[2].RunAt == stamp(at(23, 3, 30))
	})
	if err := r.RunNow(context.Background(), "t.mail"); err == nil {
		t.Error("RunNow of an unknown job = nil error")
	}
}

func TestSkippedWhenModuleOff(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	r.SetModuleOn(func(_ context.Context, siteID int64, module string) (bool, error) {
		return siteID != 2 || module != "blog", nil
	})
	var mu sync.Mutex
	var sites []int64
	define(t, r, Def{Name: "blog.notify", Module: "blog", Run: func(_ context.Context, j Job) error {
		mu.Lock()
		sites = append(sites, j.SiteID)
		mu.Unlock()
		return nil
	}})
	for _, s := range []int64{2, 1, 0} {
		enqueue(t, r, b, "blog.notify", s, nil, "")
	}
	start(t, r)
	eventually(t, "all settled", func() bool {
		return slices.Equal(statuses(t, b, "blog.notify"), []string{"skipped", "done", "done"})
	})
	x := rows(t, b, "blog.notify")[0]
	if !x.FinishedAt.Valid || x.Attempts != 0 {
		t.Errorf("skipped row = %+v, want finished_at and no attempt", x)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(sites, []int64{1, 0}) {
		t.Errorf("ran for sites %v, want [1 0]", sites)
	}
}

// A row another process (a CLI command) inserted is seen by the 5 s poll.
func TestCLIEnqueuePickedByPoll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "openholm.db")
	server := openDB(t, path)
	cli := openDB(t, path)
	clk := jobstest.NewClock(t0)
	ran := make(chan Job, 1)
	def := Def{Name: "t.cli", Module: "t", Run: func(_ context.Context, j Job) error { ran <- j; return nil }}
	r := newRunner(server, clk)
	define(t, r, def)
	start(t, r)
	clk.WaitTimer(t)

	other := NewRunner(cli, clk.Now)
	define(t, other, def)
	enqueue(t, other, cli, "t.cli", 0, nil, "")
	select {
	case <-ran:
		t.Fatal("ran before the poll")
	case <-time.After(200 * time.Millisecond):
	}
	clk.Advance(PollEvery)
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the CLI job did not run within the 5 s poll")
	}
}

func TestCleanupDeletesOldHistory(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	old, recent := stamp(t0.Add(-31*24*time.Hour)), stamp(t0.Add(-29*24*time.Hour))
	for _, x := range []struct{ status, finished string }{
		{"done", old}, {"skipped", old}, {"failed", old}, {"done", recent},
	} {
		if _, err := b.Exec(`INSERT INTO core_jobs (name, status, run_at, finished_at, created_at) VALUES ('t.x', ?, ?, ?, ?)`,
			x.status, x.finished, x.finished, x.finished); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.cleanup(ctx, Job{}); err != nil {
		t.Fatal(err)
	}
	if got := statuses(t, b, "t.x"); !slices.Equal(got, []string{"failed", "done"}) {
		t.Errorf("left %v, want the failed row and the recent one", got)
	}
}

// A run for a key that is running waits as a second row and runs after it, never beside it. A run that
// fails while a newer one of its key waits is skipped as superseded: the waiting run redoes the work.
func TestKeyedRunWaitsForRunningKey(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	var mu sync.Mutex
	var cur, peak int
	gate := make(chan error)
	define(t, r, Def{Name: "t.key", Module: "t", Run: func(ctx context.Context, _ Job) error {
		mu.Lock()
		cur++
		peak = max(peak, cur)
		mu.Unlock()
		defer func() { mu.Lock(); cur--; mu.Unlock() }()
		select {
		case err := <-gate:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	running := func(n int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return cur == n }
	}
	enqueue(t, r, b, "t.key", 0, nil, "k")
	start(t, r)
	eventually(t, "first run", running(1))

	enqueue(t, r, b, "t.key", 0, nil, "k") // kept: the first one runs
	enqueue(t, r, b, "t.key", 0, nil, "k") // dropped: one waits already
	time.Sleep(200 * time.Millisecond)
	if got := statuses(t, b, "t.key"); !slices.Equal(got, []string{"running", "queued"}) {
		t.Fatalf("statuses = %v, want the second run waiting", got)
	}

	gate <- errors.New("boom")
	eventually(t, "second run", func() bool {
		return slices.Equal(statuses(t, b, "t.key"), []string{"skipped", "running"})
	})
	first := rows(t, b, "t.key")[0]
	if first.LastError.String != "superseded by a newer run" || !first.FinishedAt.Valid {
		t.Errorf("superseded run = %+v", first)
	}

	// Retry of a failed run of the key: refused while one waits, allowed while one only runs.
	var failed int64
	err := b.QueryRow(`INSERT INTO core_jobs (name, dedupe, status, attempts, run_at, finished_at, created_at)
		VALUES ('t.key', 'k', 'failed', 6, ?, ?, ?) RETURNING id`, stamp(t0), stamp(t0), stamp(t0)).Scan(&failed)
	if err != nil {
		t.Fatal(err)
	}
	enqueue(t, r, b, "t.key", 0, nil, "k") // a fourth run waits
	if err := r.Retry(ctx, failed); !errors.Is(err, ErrDuplicate) {
		t.Errorf("Retry with a run of the key waiting = %v, want ErrDuplicate", err)
	}
	gate <- nil
	eventually(t, "fourth run", func() bool {
		return slices.Equal(statuses(t, b, "t.key"), []string{"skipped", "done", "failed", "running"})
	})
	if err := r.Retry(ctx, failed); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got := statuses(t, b, "t.key"); !slices.Equal(got, []string{"skipped", "done", "queued", "running"}) {
		t.Fatalf("statuses after Retry = %v", got)
	}
	gate <- nil
	eventually(t, "retried run", func() bool {
		return slices.Equal(statuses(t, b, "t.key"), []string{"skipped", "done", "running", "done"})
	})
	gate <- nil
	eventually(t, "all done", func() bool {
		return slices.Equal(statuses(t, b, "t.key"), []string{"skipped", "done", "done", "done"})
	})
	mu.Lock()
	defer mu.Unlock()
	if peak != 1 {
		t.Errorf("key k ran %d at once", peak)
	}
}

// A keyed run of a job does not hold back its unkeyed runs, nor the other way round.
func TestKeyedAndUnkeyedRunsOfOneJob(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	var mu sync.Mutex
	cur := 0
	gate := make(chan struct{})
	define(t, r, Def{Name: "t.mix", Module: "t", Run: func(ctx context.Context, _ Job) error {
		mu.Lock()
		cur++
		g := gate
		mu.Unlock()
		defer func() { mu.Lock(); cur--; mu.Unlock() }()
		select {
		case <-g:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	running := func(n int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return cur == n }
	}
	enqueue(t, r, b, "t.mix", 0, nil, "k")
	start(t, r)
	eventually(t, "the keyed run", running(1))
	enqueue(t, r, b, "t.mix", 0, nil, "")
	eventually(t, "the unkeyed run beside the keyed one", running(2))
	close(gate)
	eventually(t, "both done", func() bool { return slices.Equal(statuses(t, b, "t.mix"), []string{"done", "done"}) })

	mu.Lock()
	gate = make(chan struct{})
	mu.Unlock()
	enqueue(t, r, b, "t.mix", 0, nil, "")
	eventually(t, "the unkeyed run", running(1))
	enqueue(t, r, b, "t.mix", 0, nil, "k")
	eventually(t, "the keyed run beside the unkeyed one", running(2))
	mu.Lock()
	close(gate)
	mu.Unlock()
	eventually(t, "all done", func() bool {
		return slices.Equal(statuses(t, b, "t.mix"), []string{"done", "done", "done", "done"})
	})
}

// A run a crash left running next to a waiting run of its key is superseded at start; the waiting one runs.
func TestRecoverRunningKeyWithWaitingRun(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	at := stamp(t0.Add(-time.Minute))
	if _, err := b.Exec(`INSERT INTO core_jobs (name, dedupe, status, attempts, run_at, started_at, created_at)
		VALUES ('t.ksync', 'k', 'running', 1, ?, ?, ?), ('t.ksync', 'k', 'queued', 0, ?, NULL, ?)`,
		at, at, at, at, at); err != nil {
		t.Fatal(err)
	}
	r := newRunner(b, clk)
	define(t, r, Def{Name: "t.ksync", Module: "t", Run: func(context.Context, Job) error { return nil }})
	start(t, r)
	eventually(t, "settled", func() bool {
		return slices.Equal(statuses(t, b, "t.ksync"), []string{"skipped", "done"})
	})
	if x := rows(t, b, "t.ksync")[0]; !x.FinishedAt.Valid || x.LastError.String != "superseded by a newer run" {
		t.Errorf("interrupted run = %+v", x)
	}
}

// A row of a job this build does not define fails instead of waiting forever.
func TestUndefinedJobFails(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	if _, err := b.Exec(`INSERT INTO core_jobs (name, site_id, status, run_at, created_at) VALUES ('gone.job', 1, 'queued', ?, ?)`,
		stamp(t0), stamp(t0)); err != nil {
		t.Fatal(err)
	}
	r := newRunner(b, clk)
	define(t, r, Def{Name: "t.ok", Module: "t", Run: func(context.Context, Job) error { return nil }})
	enqueue(t, r, b, "t.ok", 0, nil, "")
	start(t, r)
	eventually(t, "undefined job failed", func() bool {
		return slices.Equal(statuses(t, b, "gone.job"), []string{"failed"})
	})
	x := rows(t, b, "gone.job")[0]
	if x.LastError.String != "job not defined in this build" || !x.FinishedAt.Valid {
		t.Errorf("row = %+v", x)
	}
	eventually(t, "the defined job ran", func() bool { return slices.Equal(statuses(t, b, "t.ok"), []string{"done"}) })
}

// A failing scheduled job retries no later than its next slot, so "every 15m" keeps its cadence; the 6th
// failure marks it failed and queues the next slot.
func TestScheduledRetryKeepsCadence(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	define(t, r, Def{Name: "t.every", Module: "t", Schedule: "every 15m", Run: func(context.Context, Job) error {
		return errors.New("down")
	}})
	start(t, r)
	clk.WaitTimer(t)
	clk.Advance(15 * time.Minute)
	for i, d := range retryDelays {
		var x row
		eventually(t, "failed attempt waiting", func() bool {
			got := rows(t, b, "t.every")
			if len(got) != 1 {
				return false
			}
			x = got[0]
			return x.Status == StatusQueued && x.Attempts == i+1
		})
		wait := min(d, 15*time.Minute)
		if want := stamp(clk.Now().Add(wait)); x.RunAt != want {
			t.Fatalf("after attempt %d run_at = %s, want %s", i+1, x.RunAt, want)
		}
		clk.WaitTimer(t)
		clk.Advance(wait)
	}
	var got []row
	eventually(t, "failed and the next slot queued", func() bool {
		got = rows(t, b, "t.every")
		return len(got) == 2 && got[0].Status == StatusFailed && got[1].Status == StatusQueued
	})
	if want := stamp(clk.Now().Add(15 * time.Minute)); got[1].RunAt != want || got[0].Attempts != 6 {
		t.Errorf("rows = %+v, want 6 attempts and the next slot at %s", got, want)
	}
}

// Run waits StopWait for runs that ignore the stop, then returns.
func TestStopWaitIsBounded(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	started, release := make(chan struct{}), make(chan struct{})
	define(t, r, Def{Name: "t.stuck", Module: "t", Run: func(context.Context, Job) error {
		close(started)
		<-release
		return nil
	}})
	enqueue(t, r, b, "t.stuck", 0, nil, "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	<-started
	cancel()
	clk.WaitTimerAt(t, clk.Now().Add(StopWait))
	select {
	case <-done:
		t.Fatal("Run returned before the stop wait")
	case <-time.After(100 * time.Millisecond):
	}
	clk.Advance(StopWait)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the stop wait")
	}
	close(release)
	eventually(t, "the late run recorded", func() bool { return slices.Equal(statuses(t, b, "t.stuck"), []string{"done"}) })
}

// List gives every defined job by name with its latest run and its counts; Runs gives a job's runs, newest first,
// leaving out the waiting ones that never ran.
func TestListAndRuns(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	noop := func(context.Context, Job) error { return nil }
	define(t, r, Def{Name: "t.mail", Module: "t", Run: noop})
	define(t, r, Def{Name: "t.daily", Module: "t", Schedule: "daily 03:00", Timeout: time.Minute, Run: noop})
	at := func(d time.Duration) string { return stamp(t0.Add(d)) }
	ins := func(status string, site int64, attempts int, runAt string, started, finished, lastErr any) int64 {
		t.Helper()
		var id int64
		err := b.QueryRow(`INSERT INTO core_jobs (name, site_id, status, attempts, run_at, started_at, finished_at, last_error,
			created_at) VALUES ('t.mail', ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, site, status, attempts, runAt, started, finished, lastErr, runAt).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// A queued job's failures all count, also one older than a done run of other work.
	old := ins(StatusFailed, 1, 6, at(-5*time.Hour), at(-5*time.Hour), at(-5*time.Hour+time.Second), "old failure")
	done := ins(StatusDone, 1, 1, at(-3*time.Hour), at(-3*time.Hour), at(-3*time.Hour+2*time.Second), nil)
	failed := ins(StatusFailed, 2, 6, at(-2*time.Hour), at(-2*time.Hour), at(-2*time.Hour+time.Second), "smtp down")
	retrying := ins(StatusQueued, 1, 2, at(time.Minute), at(-time.Hour), at(-time.Hour+5*time.Second), "timeout")
	ins(StatusQueued, 1, 0, at(-time.Minute), nil, nil, nil) // waits, never ran
	retried := ins(StatusQueued, 2, 0, at(-30*time.Minute), nil, nil, "old")
	// A scheduled job counts only the failures after its last done run: the one before is history.
	for _, x := range []struct {
		status string
		d      time.Duration
	}{{StatusFailed, -5 * time.Hour}, {StatusDone, -3 * time.Hour}, {StatusFailed, -time.Hour}} {
		if _, err := b.Exec(`INSERT INTO core_jobs (name, status, attempts, run_at, started_at, finished_at, created_at)
			VALUES ('t.daily', ?, 1, ?, ?, ?, ?)`, x.status, at(x.d), at(x.d), at(x.d+time.Second), at(x.d)); err != nil {
			t.Fatal(err)
		}
	}

	ctx := context.Background()
	list, err := r.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, i := range list {
		names = append(names, i.Name)
	}
	if !slices.Equal(names, []string{CleanupJob, "t.daily", "t.mail"}) {
		t.Fatalf("list = %v", names)
	}
	daily, mail := list[1], list[2]
	if daily.Module != "t" || daily.Schedule != "daily 03:00" || daily.Timeout != time.Minute || daily.Last == nil ||
		daily.Last.Status != StatusFailed || daily.Waiting != 0 || daily.Failed != 1 {
		t.Errorf("daily = %+v, want 1 failed since the last done run", daily)
	}
	if mail.Schedule != "" || mail.Timeout != DefaultTimeout || mail.Waiting != 3 || mail.Failed != 2 {
		t.Errorf("mail = %+v, want 3 waiting, 2 failed", mail)
	}
	if l := mail.Last; l == nil || l.ID != retrying || l.Status != StatusQueued || l.Error != "timeout" || l.Attempts != 2 ||
		!l.StartedAt.Equal(t0.Add(-time.Hour)) || !l.FinishedAt.Equal(t0.Add(-time.Hour+5*time.Second)) {
		t.Errorf("mail last = %+v, want the attempt waiting for its retry", mail.Last)
	}

	runs, err := r.Runs(ctx, "t.mail", 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, x := range runs {
		ids = append(ids, x.ID)
	}
	if !slices.Equal(ids, []int64{retried, retrying, failed, done, old}) {
		t.Fatalf("runs = %v, want %v", ids, []int64{retried, retrying, failed, done, old})
	}
	if x := runs[2]; x.SiteID != 2 || x.Status != StatusFailed || x.Error != "smtp down" || x.Attempts != 6 ||
		!x.RunAt.Equal(t0.Add(-2*time.Hour)) {
		t.Errorf("failed run = %+v", x)
	}
	if x := runs[0]; !x.StartedAt.IsZero() || !x.FinishedAt.IsZero() || !x.RunAt.Equal(t0.Add(-30*time.Minute)) {
		t.Errorf("retried run = %+v, want no times but run_at", x)
	}
	if runs, err := r.Runs(ctx, "t.mail", 2); err != nil || len(runs) != 2 || runs[1].ID != retrying {
		t.Errorf("runs limit 2 = %+v, %v", runs, err)
	}
	if _, err := r.Runs(ctx, "t.nope", 10); !errors.Is(err, ErrUnknown) {
		t.Errorf("runs of an unknown job = %v, want ErrUnknown", err)
	}
}

// A scheduled job left with no waiting run (a status write that failed at the end of a run, or a row left running
// that no run holds) gets its next run within a minute, not at the next start.
func TestScheduleHealsItself(t *testing.T) {
	b := newDB(t)
	at := func(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, time.UTC) }
	clk := jobstest.NewClock(at(21, 3, 31))
	r := newRunner(b, clk)
	define(t, r, Def{Name: "t.daily", Module: "t", Schedule: "daily 03:30", Run: func(context.Context, Job) error { return nil }})
	start(t, r)
	eventually(t, "the next run queued", func() bool { return len(rows(t, b, "t.daily")) == 1 })
	clk.WaitTimer(t)
	if _, err := b.ExecContext(context.Background(), `UPDATE core_jobs SET status = 'running' WHERE name = 't.daily'`); err != nil {
		t.Fatal(err)
	}
	for range 12 { // the 5 s poll, up to a minute
		clk.Advance(PollEvery)
		clk.WaitTimer(t)
	}
	eventually(t, "a new run queued", func() bool {
		got := rows(t, b, "t.daily")
		return len(got) == 2 && got[1].Status == StatusQueued && got[1].RunAt == stamp(at(22, 3, 30))
	})
}

// An idle poll only reads: a CLI process holding the write lock does not stall it.
func TestIdleClaimOnlyReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "openholm.db")
	server := openDB(t, path)
	cli := openDB(t, path)
	r := newRunner(server, jobstest.NewClock(t0))
	ctx := context.Background()
	tx, err := cli.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO core_jobs (name, status, run_at, created_at) VALUES ('t.x', 'done', ?, ?)`,
		stamp(t0), stamp(t0)); err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	began := time.Now()
	j, err := r.claim(cctx)
	if err != nil || j != nil || time.Since(began) > 500*time.Millisecond {
		t.Errorf("claim = %v, %v after %s; want nothing at once", j, err, time.Since(began))
	}
}

// MaxAttempts is the run whose failure marks a row failed: the first run plus one per retry delay.
func TestMaxAttempts(t *testing.T) {
	if MaxAttempts() != len(retryDelays)+1 || MaxAttempts() != 6 {
		t.Errorf("MaxAttempts() = %d, want 6", MaxAttempts())
	}
}

// A timed run is not claimed before its instant and is claimed once the clock reaches it.
func TestEnqueueAtWaitsUntilDue(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	ran := make(chan Job, 1)
	r := newRunner(b, clk)
	define(t, r, Def{Name: "t.timed", Module: "t", Run: func(_ context.Context, j Job) error { ran <- j; return nil }})
	start(t, r)
	clk.WaitTimer(t)

	at := t0.Add(10 * time.Minute)
	if err := r.EnqueueAt(ctx, b, "t.timed", 7, map[string]int{"n": 1}, "k", at); err != nil {
		t.Fatal(err)
	}
	got := rows(t, b, "t.timed")
	if len(got) != 1 || got[0].RunAt != stamp(at) || got[0].Status != StatusQueued || got[0].SiteID != 7 {
		t.Fatalf("rows = %+v, want one queued row for site 7 due %s", got, stamp(at))
	}
	select {
	case <-ran:
		t.Fatal("ran before its instant")
	case <-time.After(200 * time.Millisecond):
	}

	clk.Advance(9 * time.Minute)
	select {
	case <-ran:
		t.Fatal("ran one minute early")
	case <-time.After(200 * time.Millisecond):
	}

	clk.Advance(time.Minute)
	select {
	case j := <-ran:
		if j.SiteID != 7 || string(j.Payload) != `{"n":1}` {
			t.Errorf("job = %+v", j)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not run at its instant")
	}
}

// A second EnqueueAt for a waiting (name, dedupe) moves that row; Enqueue still absorbs without moving.
func TestEnqueueAtMovesWaitingRow(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	define(t, r, Def{Name: "t.timed", Module: "t", Run: func(context.Context, Job) error { return nil }})

	first, second := t0.Add(time.Hour), t0.Add(3*time.Hour)
	if err := r.EnqueueAt(ctx, b, "t.timed", 1, nil, "k", first); err != nil {
		t.Fatal(err)
	}
	if err := r.EnqueueAt(ctx, b, "t.timed", 1, nil, "k", second); err != nil {
		t.Fatal(err)
	}
	got := rows(t, b, "t.timed")
	if len(got) != 1 || got[0].RunAt != stamp(second) {
		t.Fatalf("rows = %+v, want one row due %s", got, stamp(second))
	}

	// Enqueue keeps absorbing: the waiting row stays where it is.
	enqueue(t, r, b, "t.timed", 1, nil, "k")
	got = rows(t, b, "t.timed")
	if len(got) != 1 || got[0].RunAt != stamp(second) {
		t.Fatalf("after Enqueue rows = %+v, want the row untouched", got)
	}

	// Another key is another row; an empty key just inserts.
	if err := r.EnqueueAt(ctx, b, "t.timed", 1, nil, "other", first); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := r.EnqueueAt(ctx, b, "t.timed", 1, nil, "", first); err != nil {
			t.Fatal(err)
		}
	}
	if got = rows(t, b, "t.timed"); len(got) != 4 {
		t.Fatalf("rows = %d, want 4 (k, other, two unkeyed)", len(got))
	}

	if err := r.EnqueueAt(ctx, b, "t.nope", 1, nil, "k", first); !errors.Is(err, ErrUnknown) {
		t.Errorf("EnqueueAt of an unknown job = %v, want ErrUnknown", err)
	}
	define(t, r, Def{Name: "t.daily", Module: "t", Schedule: "daily 03:30", Run: func(context.Context, Job) error { return nil }})
	if err := r.EnqueueAt(ctx, b, "t.daily", 0, nil, "", first); err == nil {
		t.Error("EnqueueAt of a scheduled job = nil error")
	}
}

// Cancel drops the waiting row of (name, dedupe) and leaves other rows, running ones included.
func TestCancelDropsWaitingRow(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	define(t, r, Def{Name: "t.timed", Module: "t", Run: func(context.Context, Job) error { return nil }})

	if err := r.EnqueueAt(ctx, b, "t.timed", 1, nil, "k", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := r.EnqueueAt(ctx, b, "t.timed", 1, nil, "other", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := r.Cancel(ctx, b, "t.timed", "k"); err != nil {
		t.Fatal(err)
	}
	got := rows(t, b, "t.timed")
	if len(got) != 1 || got[0].Dedupe.String != "other" {
		t.Fatalf("rows = %+v, want only the other key", got)
	}
	// Nothing waiting is not an error.
	if err := r.Cancel(ctx, b, "t.timed", "k"); err != nil {
		t.Errorf("Cancel of nothing = %v", err)
	}

	// A running row is left alone.
	if _, err := b.ExecContext(ctx, `UPDATE core_jobs SET status = 'running' WHERE dedupe = 'other'`); err != nil {
		t.Fatal(err)
	}
	if err := r.Cancel(ctx, b, "t.timed", "other"); err != nil {
		t.Fatal(err)
	}
	if got = rows(t, b, "t.timed"); len(got) != 1 || got[0].Status != StatusRunning {
		t.Fatalf("rows = %+v, want the running row kept", got)
	}
}

// A requeue that meets the dedupe index (a newer run of the key waits) marks the run skipped and reports no error:
// the conflict must not spoil the work that follows it (on Postgres a failed statement aborts its transaction).
func TestRequeueConflictKeepsTx(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	r := newRunner(b, jobstest.NewClock(t0))
	for _, q := range []string{
		`INSERT INTO core_jobs (id, name, dedupe, status, attempts, run_at, started_at, created_at)
			VALUES (1, 't.key', 'k', 'running', 1, '` + stamp(t0) + `', '` + stamp(t0) + `', '` + stamp(t0) + `')`,
		`INSERT INTO core_jobs (id, name, dedupe, status, attempts, run_at, created_at)
			VALUES (2, 't.key', 'k', 'queued', 0, '` + stamp(t0) + `', '` + stamp(t0) + `')`,
	} {
		if _, err := b.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	j := &claimed{Job: Job{ID: 1, Name: "t.key"}}
	_, err := r.requeue(ctx, j, `UPDATE core_jobs SET status = 'queued', started_at = NULL, last_error = 'retry'`)
	if err != nil {
		t.Fatalf("requeue = %v, want nil", err)
	}
	if got := statuses(t, b, "t.key"); !slices.Equal(got, []string{"skipped", "queued"}) {
		t.Fatalf("statuses = %v, want [skipped queued]", got)
	}
	first := rows(t, b, "t.key")[0]
	if first.LastError.String != errSuperseded || !first.FinishedAt.Valid {
		t.Errorf("superseded run = %+v", first)
	}
	// The refused update left nothing behind: started_at is as it was.
	var started sql.NullString
	if err := b.QueryRowContext(ctx, `SELECT started_at FROM core_jobs WHERE id = 1`).Scan(&started); err != nil || !started.Valid {
		t.Errorf("started_at = %v, %v; want it kept", started, err)
	}
	// Without a conflict the update goes through.
	if _, err := b.ExecContext(ctx, `UPDATE core_jobs SET status = 'running' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.requeue(ctx, &claimed{Job: Job{ID: 2}}, `UPDATE core_jobs SET status = 'queued'`); err != nil {
		t.Fatalf("plain requeue = %v", err)
	}
	if got := statuses(t, b, "t.key"); !slices.Equal(got, []string{"skipped", "queued"}) {
		t.Errorf("statuses = %v, want [skipped queued]", got)
	}
}

// The hook is told of every step of a run once its row says so.
func TestOnChange(t *testing.T) {
	ctx := context.Background()
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	r := newRunner(b, clk)
	var mu sync.Mutex
	var seen []string
	r.SetOnChange(func(ctx context.Context) {
		var status string
		var attempts int
		if err := b.QueryRowContext(ctx, `SELECT status, attempts FROM core_jobs WHERE name = 'm.once'`).Scan(&status, &attempts); err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, fmt.Sprintf("%s %d", status, attempts))
	})
	fail := true
	define(t, r, Def{Name: "m.once", Module: "m", Run: func(context.Context, Job) error {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return errors.New("no")
		}
		return nil
	}})
	enqueue(t, r, b, "m.once", 0, nil, "")
	start(t, r)
	got := func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(seen, ", ") }
	eventually(t, "the failed run", func() bool { return got() == "running 1, queued 1" })

	// A run that failed for good, queued again by hand.
	if _, err := b.ExecContext(ctx, `UPDATE core_jobs SET status = 'failed' WHERE name = 'm.once'`); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := b.QueryRowContext(ctx, `SELECT id FROM core_jobs WHERE name = 'm.once'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	seen, fail = nil, false
	mu.Unlock()
	if err := r.Retry(ctx, id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the retried run", func() bool { return strings.HasSuffix(got(), "running 1, done 1") })
}

func TestOnChangeRunNow(t *testing.T) {
	b := newDB(t)
	r := newRunner(b, jobstest.NewClock(t0))
	n := 0
	r.SetOnChange(func(context.Context) { n++ })
	if err := r.RunNow(context.Background(), CleanupJob); err != nil || n != 1 {
		t.Errorf("RunNow = %v, told %d times, want once", err, n)
	}
	if err := r.RunNow(context.Background(), "no.job"); err == nil || n != 1 {
		t.Errorf("an unknown job = %v, told %d times", err, n)
	}
}
