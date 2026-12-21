package jobs

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db/dbtest"
	"openholm.com/core/instances"
	"openholm.com/core/jobs/jobstest"
)

// copyEnv is one Openholm copy of the tests: its own connection to the shared database, its registry and its runner.
type copyEnv struct {
	b   *bun.DB
	reg *instances.Registry
	r   *Runner
}

// newCopy registers a copy of release on the database at path (a schema shared by path under make test-pg).
func newCopy(t *testing.T, path string, clk *jobstest.Clock, release string) copyEnv {
	t.Helper()
	b := openDB(t, path)
	reg := instances.New(b, clk.Now)
	if _, err := reg.Start(context.Background(), release, nil); err != nil {
		t.Fatal(err)
	}
	r := newRunner(b, clk)
	r.SetInstances(reg)
	return copyEnv{b: b, reg: reg, r: r}
}

// twoCopies registers copies a and b of the releases on one database.
func twoCopies(t *testing.T, clk *jobstest.Clock, ra, rb string) (copyEnv, copyEnv) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "openholm.db")
	return newCopy(t, path, clk, ra), newCopy(t, path, clk, rb)
}

// outlive lets DeadAfter pass with only the survivors beating: the others are dead from then on.
func outlive(t *testing.T, clk *jobstest.Clock, survivors ...copyEnv) {
	t.Helper()
	clk.Advance(instances.DeadAfter + time.Second)
	for _, c := range survivors {
		if err := c.reg.Beat(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

func claimOne(t *testing.T, r *Runner) *claimed {
	t.Helper()
	j, err := r.claim(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func sweep(t *testing.T, r *Runner) {
	t.Helper()
	if err := r.requeueInterrupted(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func mustDef(t *testing.T, r *Runner, name string) *def {
	t.Helper()
	d, ok := r.def(name)
	if !ok {
		t.Fatalf("%s not defined", name)
	}
	return d
}

// lease is the status, attempts and holder of a row.
type lease struct {
	Status   string
	Attempts int
	Instance string
}

func leaseOf(t *testing.T, b *bun.DB, id int64) lease {
	t.Helper()
	var l lease
	var inst sql.NullString
	if err := b.QueryRowContext(context.Background(), `SELECT status, attempts, instance_id FROM core_jobs WHERE id = ?`,
		id).Scan(&l.Status, &l.Attempts, &inst); err != nil {
		t.Fatal(err)
	}
	l.Instance = inst.String
	return l
}

func nop(context.Context, Job) error { return nil }

// Two copies on one database run each of 50 due jobs exactly once.
func TestTwoRunnersClaimOnce(t *testing.T) {
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	var mu sync.Mutex
	runs := map[int64]int{}
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.work", Module: "t", Run: func(_ context.Context, j Job) error {
			mu.Lock()
			runs[j.ID]++
			mu.Unlock()
			time.Sleep(time.Millisecond)
			return nil
		}})
	}
	for i := range 50 {
		enqueue(t, a.r, a.b, "t.work", 0, nil, strconv.Itoa(i)) // keyed: runs of one key never overlap
	}
	start(t, a.r)
	start(t, b.r)
	eventually(t, "50 runs done", func() bool {
		n := 0
		for _, s := range statuses(t, a.b, "t.work") {
			if s == StatusDone {
				n++
			}
		}
		return n == 50
	})
	mu.Lock()
	defer mu.Unlock()
	if len(runs) != 50 {
		t.Fatalf("%d jobs ran, want 50", len(runs))
	}
	for id, n := range runs {
		if n != 1 {
			t.Errorf("job %d ran %d times", id, n)
		}
	}
	for _, x := range rows(t, a.b, "t.work") {
		if l := leaseOf(t, a.b, x.ID); l.Instance != "" || l.Attempts != 1 {
			t.Errorf("row %d = %+v, want released after one attempt", x.ID, l)
		}
	}
}

// A heavy run on copy A keeps copy B from starting a heavy one, until A is dead.
func TestHeavyCapGlobal(t *testing.T) {
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.encode", Module: "t", Heavy: true, Run: nop})
		define(t, c.r, Def{Name: "t.light", Module: "t", Run: nop})
	}
	enqueue(t, a.r, a.b, "t.encode", 0, nil, "1")
	enqueue(t, a.r, a.b, "t.encode", 0, nil, "2")
	enqueue(t, a.r, a.b, "t.light", 0, nil, "x")
	if j := claimOne(t, a.r); j == nil || j.Name != "t.encode" {
		t.Fatalf("A claimed %+v, want t.encode", j)
	}
	if j := claimOne(t, b.r); j == nil || j.Name != "t.light" {
		t.Fatalf("B claimed %+v, want t.light (the heavy one waits for A's)", j)
	}
	if j := claimOne(t, b.r); j != nil {
		t.Fatalf("B claimed %+v while A runs a heavy job", j)
	}
	outlive(t, clk, b)
	if j := claimOne(t, b.r); j == nil || j.Name != "t.encode" || j.dedupe.String != "2" {
		t.Fatalf("B claimed %+v, want t.encode 2 once A is dead", j)
	}
}

// Two copies claiming in the same instant never both start a heavy run: on Postgres the claim takes the
// row lock jobs.claim, so the second claim sees the first one's running row.
func TestHeavyCapStrictUnderConcurrentClaims(t *testing.T) {
	ctx := context.Background()
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.encode", Module: "t", Heavy: true, Run: nop})
	}
	for round := range 40 {
		enqueue(t, a.r, a.b, "t.encode", 0, nil, strconv.Itoa(2*round))
		enqueue(t, a.r, a.b, "t.encode", 0, nil, strconv.Itoa(2*round+1))
		var wg sync.WaitGroup
		got := make([]*claimed, 2)
		errs := make([]error, 2)
		gate := make(chan struct{})
		for i, c := range []copyEnv{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				got[i], errs[i] = c.r.claim(ctx)
			}()
		}
		close(gate)
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		if got[0] != nil && got[1] != nil {
			t.Fatalf("round %d: both copies claimed a heavy run at once (%d and %d)", round, got[0].ID, got[1].ID)
		}
		if got[0] == nil && got[1] == nil {
			t.Fatalf("round %d: no copy claimed", round)
		}
		// End the round: the claimed run is done, the other row goes.
		if _, err := a.b.ExecContext(ctx, `UPDATE core_jobs SET status = 'done', instance_id = NULL WHERE status = 'running'`); err != nil {
			t.Fatal(err)
		}
		if _, err := a.b.ExecContext(ctx, `DELETE FROM core_jobs WHERE status = 'queued'`); err != nil {
			t.Fatal(err)
		}
	}
}

// Runs of one job without a key and runs of one (job, key) never overlap across copies.
func TestBusyCapGlobal(t *testing.T) {
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	block := make(chan struct{})
	wait := func(context.Context, Job) error { <-block; return nil }
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.sync", Module: "t", Run: wait})
		define(t, c.r, Def{Name: "t.mail", Module: "t", Run: wait})
	}
	enqueue(t, a.r, a.b, "t.sync", 0, nil, "")
	enqueue(t, a.r, a.b, "t.sync", 0, nil, "")
	enqueue(t, a.r, a.b, "t.mail", 0, nil, "k")
	var wg sync.WaitGroup
	a.r.fill(context.Background(), &wg)         // a t.sync and t.mail k run on A
	enqueue(t, a.r, a.b, "t.mail", 0, nil, "k") // waits behind the running one
	j := claimOne(t, b.r)
	close(block)
	wg.Wait()
	if j != nil {
		t.Fatalf("B claimed %+v while A runs t.sync and t.mail k", j)
	}
	if got := statuses(t, a.b, "t.sync"); !slices.Equal(got, []string{StatusDone, StatusQueued}) {
		t.Errorf("t.sync statuses = %v", got)
	}
}

// A running row of a live copy is its own: another copy's sweep leaves it alone, and it counts as a run.
func TestRunningRowOfLiveCopyIsNotRequeued(t *testing.T) {
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.sync", Module: "t", Run: nop})
	}
	enqueue(t, a.r, a.b, "t.sync", 0, nil, "")
	j := claimOne(t, a.r)
	if j == nil {
		t.Fatal("A claimed nothing")
	}
	clk.Advance(instances.DeadAfter - time.Second)
	sweep(t, b.r)
	if l := leaseOf(t, b.b, j.ID); l != (lease{StatusRunning, 1, a.reg.ID()}) {
		t.Errorf("row = %+v, want running on A", l)
	}
	if got := claimOne(t, b.r); got != nil {
		t.Errorf("B claimed %+v", got)
	}
	if ok, err := b.r.hasRun(context.Background(), "t.sync"); err != nil || !ok {
		t.Errorf("B hasRun = %v, %v; want the run of A", ok, err)
	}
}

// A running row of a dead copy is queued again by the next sweep and taken by a live copy.
func TestRunningRowOfDeadCopyIsRequeued(t *testing.T) {
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.sync", Module: "t", Run: nop})
	}
	enqueue(t, a.r, a.b, "t.sync", 0, nil, "")
	j := claimOne(t, a.r)
	outlive(t, clk, b)
	if ok, err := b.r.hasRun(context.Background(), "t.sync"); err != nil || ok {
		t.Errorf("B hasRun = %v, %v; want none (A is dead)", ok, err)
	}
	sweep(t, b.r)
	if l := leaseOf(t, b.b, j.ID); l != (lease{StatusQueued, 1, ""}) {
		t.Errorf("row = %+v, want queued again", l)
	}
	got := claimOne(t, b.r)
	if got == nil || got.ID != j.ID || got.Attempt != 2 {
		t.Fatalf("B claimed %+v, want row %d attempt 2", got, j.ID)
	}
	if l := leaseOf(t, b.b, j.ID); l.Instance != b.reg.ID() {
		t.Errorf("row = %+v, want held by B", l)
	}
}

// A copy counted dead that comes back must not overwrite the run another copy took over: its late writes find the
// row no longer theirs and change nothing.
func TestLateFinishAfterRequeueIsIgnored(t *testing.T) {
	ctx := context.Background()
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.sync", Module: "t", Run: nop})
	}
	enqueue(t, a.r, a.b, "t.sync", 0, nil, "")
	ja := claimOne(t, a.r)
	outlive(t, clk, b)
	sweep(t, b.r)
	jb := claimOne(t, b.r)
	if jb == nil || jb.ID != ja.ID {
		t.Fatalf("B claimed %+v", jb)
	}
	if err := a.reg.Beat(ctx); err != nil { // A is back
		t.Fatal(err)
	}
	want := lease{StatusRunning, 2, b.reg.ID()}
	for _, err := range []error{nil, errors.New("boom"), context.Canceled} {
		a.r.finish(ctx, mustDef(t, a.r, "t.sync"), ja, err)
		if l := leaseOf(t, a.b, ja.ID); l != want {
			t.Fatalf("after A's late finish (%v) row = %+v, want %+v", err, l, want)
		}
	}
	a.r.failUndefined(ctx, ja)
	if a.r.skip(ctx, mustDef(t, a.r, "t.sync"), ja) {
		t.Fatal("skip without a module switch")
	}
	if l := leaseOf(t, a.b, ja.ID); l != want {
		t.Fatalf("after A's late fail row = %+v, want %+v", l, want)
	}
	b.r.finish(ctx, mustDef(t, b.r, "t.sync"), jb, nil)
	if l := leaseOf(t, b.b, jb.ID); l != (lease{StatusDone, 2, ""}) {
		t.Errorf("after B's finish row = %+v, want done", l)
	}
}

// A job this build does not define waits while a copy of another release lives (it may be that release's job), and
// fails once none does.
func TestUndefinedJobWaitsForNewerCopy(t *testing.T) {
	ctx := context.Background()
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R2")
	define(t, b.r, Def{Name: "t.new", Module: "t", Run: nop})
	enqueue(t, b.r, b.b, "t.new", 0, nil, "")
	var wg sync.WaitGroup
	a.r.fill(ctx, &wg)
	wg.Wait()
	if got := statuses(t, a.b, "t.new"); !slices.Equal(got, []string{StatusQueued}) {
		t.Fatalf("beside R2 statuses = %v, want queued", got)
	}
	outlive(t, clk, a)
	a.r.fill(ctx, &wg)
	wg.Wait()
	x := rows(t, a.b, "t.new")
	if len(x) != 1 || x[0].Status != StatusFailed || x[0].LastError.String != errUndefined {
		t.Fatalf("once R2 is dead rows = %+v, want failed as undefined", x)
	}
}

// A copy of the same release does not define the job either: it fails at once.
func TestUndefinedJobFailsBesideSameRelease(t *testing.T) {
	ctx := context.Background()
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	define(t, b.r, Def{Name: "t.new", Module: "t", Run: nop})
	enqueue(t, b.r, b.b, "t.new", 0, nil, "")
	var wg sync.WaitGroup
	a.r.fill(ctx, &wg)
	wg.Wait()
	if got := statuses(t, a.b, "t.new"); !slices.Equal(got, []string{StatusFailed}) {
		t.Fatalf("statuses = %v, want failed", got)
	}
}

// On Postgres a pinned run is taken only by the copy that enqueued it, stays pinned across its retries, and fails
// once that copy is dead; a retry of it is refused.
func TestPinnedJobFailsWhenCopyDies(t *testing.T) {
	if !dbtest.Postgres() {
		t.Skip("pins are Postgres only (make test-pg)")
	}
	ctx := context.Background()
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.import", Module: "t", Run: nop})
	}
	for _, k := range []string{"run:1", "run:2"} {
		if err := a.r.EnqueueWith(ctx, a.b, "t.import", 0, nil, k, EnqueueOpts{Pinned: true}); err != nil {
			t.Fatal(err)
		}
	}
	if j := claimOne(t, b.r); j != nil {
		t.Fatalf("B claimed %+v, pinned to A", j)
	}
	ja := claimOne(t, a.r)
	if ja == nil || ja.dedupe.String != "run:1" {
		t.Fatalf("A claimed %+v", ja)
	}
	a.r.finish(ctx, mustDef(t, a.r, "t.import"), ja, errors.New("boom")) // a retry later, still on A
	if l := leaseOf(t, a.b, ja.ID); l != (lease{StatusQueued, 1, a.reg.ID()}) {
		t.Fatalf("after a failed attempt row = %+v, want queued on A", l)
	}
	if j := claimOne(t, a.r); j == nil || j.dedupe.String != "run:2" { // run:1 waits for its retry
		t.Fatalf("A claimed %+v, want run:2", j)
	}
	outlive(t, clk, b)
	sweep(t, b.r)
	for _, x := range rows(t, b.b, "t.import") {
		if x.Status != StatusFailed || x.LastError.String != errPinnedGone || !x.FinishedAt.Valid {
			t.Errorf("row %s = %+v, want failed: %s", x.Dedupe.String, x, errPinnedGone)
		}
		if err := b.r.Retry(ctx, x.ID); !errors.Is(err, ErrUploadGone) {
			t.Errorf("Retry of %s = %v, want ErrUploadGone", x.Dedupe.String, err)
		}
	}
	if got := statuses(t, b.b, "t.import"); !slices.Equal(got, []string{StatusFailed, StatusFailed}) {
		t.Errorf("after the retries statuses = %v, want both still failed", got)
	}
}

// SQLite copies share one data directory (one file database, one host), so a pin protects nothing there: the run is
// enqueued as any other, any copy takes it, and a restart resumes it.
func TestPinIgnoredOnSQLite(t *testing.T) {
	dbtest.SQLiteOnly(t)
	ctx := context.Background()
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.import", Module: "t", Run: nop})
	}
	if err := a.r.EnqueueWith(ctx, a.b, "t.import", 0, nil, "run:1", EnqueueOpts{Pinned: true}); err != nil {
		t.Fatal(err)
	}
	var pinned bool
	if err := a.b.QueryRowContext(ctx, `SELECT pinned FROM core_jobs WHERE name = 't.import'`).Scan(&pinned); err != nil || pinned {
		t.Fatalf("pinned = %v, %v; want false", pinned, err)
	}
	j := claimOne(t, b.r)
	if j == nil || j.Name != "t.import" {
		t.Fatalf("B claimed %+v, want the import", j)
	}
	outlive(t, clk, a) // B is gone mid-run: A queues it again rather than failing it
	sweep(t, a.r)
	if l := leaseOf(t, a.b, j.ID); l != (lease{StatusQueued, 1, ""}) {
		t.Errorf("row = %+v, want queued again", l)
	}
}

// A graceful stop gives back the runs this copy still holds: queued again at once for the others (a pinned one, on
// Postgres, stays this copy's, to fail as such), and a late end of such a run changes nothing.
func TestReleaseLeasesRequeuesOwnRuns(t *testing.T) {
	ctx := context.Background()
	clk := jobstest.NewClock(t0)
	a, b := twoCopies(t, clk, "R1", "R1")
	for _, c := range []copyEnv{a, b} {
		define(t, c.r, Def{Name: "t.sync", Module: "t", Run: nop})
		define(t, c.r, Def{Name: "t.import", Module: "t", Run: nop})
	}
	enqueue(t, a.r, a.b, "t.sync", 0, nil, "")
	if err := a.r.EnqueueWith(ctx, a.b, "t.import", 0, nil, "run:1", EnqueueOpts{Pinned: true}); err != nil {
		t.Fatal(err)
	}
	js, ji := claimOne(t, a.r), claimOne(t, a.r)
	if js == nil || ji == nil || js.Name != "t.sync" || ji.Name != "t.import" {
		t.Fatalf("A claimed %+v and %+v", js, ji)
	}
	if err := a.r.ReleaseLeases(ctx); err != nil {
		t.Fatal(err)
	}
	if l := leaseOf(t, a.b, js.ID); l != (lease{StatusQueued, 1, ""}) {
		t.Errorf("t.sync = %+v, want queued for anyone", l)
	}
	holder := "" // pins are Postgres only
	if dbtest.Postgres() {
		holder = a.reg.ID()
	}
	if l := leaseOf(t, a.b, ji.ID); l != (lease{StatusQueued, 1, holder}) {
		t.Errorf("t.import = %+v, want queued on %q", l, holder)
	}
	a.r.finish(ctx, mustDef(t, a.r, "t.sync"), js, nil)
	if l := leaseOf(t, a.b, js.ID); l.Status != StatusQueued {
		t.Errorf("after a late finish t.sync = %+v, want still queued", l)
	}
	if j := claimOne(t, b.r); j == nil || j.ID != js.ID {
		t.Errorf("B claimed %+v, want t.sync", j)
	}
}

// Without a registry (the CLI, tests, a server not registered) the runner is the only one: whatever the rows say
// about other copies, a running row left behind is queued again at start, a pinned row runs, and a job this build
// does not define fails.
func TestRunnerSingleProcessUnchanged(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	ctx := context.Background()
	if _, err := b.ExecContext(ctx, `INSERT INTO core_instances (id, release, hostname, started_at, seen_at)
		VALUES ('other', 'R9', 'h', ?, ?)`, stamp(t0), stamp(t0)); err != nil {
		t.Fatal(err)
	}
	ago := stamp(t0.Add(-time.Minute))
	for _, q := range []struct {
		name, status string
		pinned       bool
	}{{"t.sync", "running", false}, {"t.import", "queued", true}, {"gone.job", "queued", false}} {
		attempts := 0
		if q.status == StatusRunning {
			attempts = 1
		}
		if _, err := b.ExecContext(ctx, `INSERT INTO core_jobs (name, site_id, payload, status, attempts, run_at,
			started_at, created_at, instance_id, pinned) VALUES (?, 0, '{}', ?, ?, ?, ?, ?, 'other', ?)`, q.name, q.status,
			attempts, ago, ago, ago, q.pinned); err != nil {
			t.Fatal(err)
		}
	}
	r := newRunner(b, clk)
	ran := make(chan Job, 4)
	run := func(_ context.Context, j Job) error { ran <- j; return nil }
	define(t, r, Def{Name: "t.sync", Module: "t", Run: run})
	define(t, r, Def{Name: "t.import", Module: "t", Run: run})
	start(t, r)
	eventually(t, "both runs done and the undefined one failed", func() bool {
		return slices.Equal(statuses(t, b, "t.sync"), []string{StatusDone}) &&
			slices.Equal(statuses(t, b, "t.import"), []string{StatusDone}) &&
			slices.Equal(statuses(t, b, "gone.job"), []string{StatusFailed})
	})
	for range 2 {
		if j := <-ran; j.Name == "t.sync" && j.Attempt != 2 {
			t.Errorf("t.sync attempt = %d, want 2 (the interrupted run counts)", j.Attempt)
		}
	}
}

// Two lost running rows of one (job, key) (a dead copy's and the run another copy took up after it, both dead now)
// cannot both be queued (one waiting row per key): the older is skipped as superseded, the newer runs again.
func TestSweepTwoLostRunsOfOneKey(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	ago := stamp(t0.Add(-time.Minute))
	for range 2 {
		if _, err := b.Exec(`INSERT INTO core_jobs (name, site_id, dedupe, payload, status, attempts, run_at, started_at,
			created_at) VALUES ('t.mail', 0, 'k', '{}', 'running', 1, ?, ?, ?)`, ago, ago, ago); err != nil {
			t.Fatal(err)
		}
	}
	r := newRunner(b, clk)
	define(t, r, Def{Name: "t.mail", Module: "t", Run: nop})
	start(t, r)
	eventually(t, "older skipped, newer done", func() bool {
		return slices.Equal(statuses(t, b, "t.mail"), []string{StatusSkipped, StatusDone})
	})
	if x := rows(t, b, "t.mail")[0]; x.LastError.String != errSuperseded {
		t.Errorf("older row = %+v, want superseded", x)
	}
}

// A sweep that fails on one row is logged: the other rows are recovered and Run goes on running jobs.
func TestSweepErrorDoesNotStopRun(t *testing.T) {
	b := newDB(t)
	clk := jobstest.NewClock(t0)
	ago := stamp(t0.Add(-time.Minute))
	for _, name := range []string{"t.bad", "t.sync"} {
		if _, err := b.Exec(`INSERT INTO core_jobs (name, site_id, payload, status, attempts, run_at, started_at,
			created_at) VALUES (?, 0, '{}', 'running', 1, ?, ?, ?)`, name, ago, ago, ago); err != nil {
			t.Fatal(err)
		}
	}
	dbtest.Trigger(t, b, "refuse_requeue", "BEFORE UPDATE ON core_jobs",
		"SELECT RAISE(ABORT, 'refused') WHERE OLD.name = 't.bad' AND NEW.status = 'queued'",
		"IF OLD.name = 't.bad' AND NEW.status = 'queued' THEN RAISE EXCEPTION 'refused'; END IF")
	r := newRunner(b, clk)
	define(t, r, Def{Name: "t.bad", Module: "t", Run: nop})
	define(t, r, Def{Name: "t.sync", Module: "t", Run: nop})
	define(t, r, Def{Name: "t.new", Module: "t", Run: nop})
	start(t, r)
	enqueue(t, r, b, "t.new", 0, nil, "")
	eventually(t, "the other lost run and a new one done", func() bool {
		return slices.Equal(statuses(t, b, "t.sync"), []string{StatusDone}) &&
			slices.Equal(statuses(t, b, "t.new"), []string{StatusDone})
	})
	if got := statuses(t, b, "t.bad"); !slices.Equal(got, []string{StatusRunning}) {
		t.Errorf("t.bad = %v, want still running", got)
	}
}
