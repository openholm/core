package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/instances"
)

// MaxAttempts is the first run plus one per retry delay: the run (Job.Attempt) whose failure marks the row failed.
func MaxAttempts() int { return len(retryDelays) + 1 }

const (
	errUndefined = "job not defined in this build"
	// errSuperseded is the last_error of a run skipped instead of queued again: a newer run of its key waits.
	errSuperseded = "superseded by a newer run"
	// errInterrupted is the last_error of a run that was running when its process stopped, on its last attempt.
	errInterrupted = "interrupted: the server stopped during the run"
	// unlease is the SET clause that gives a row back as it leaves running: no copy holds it any more, except a
	// pinned one, which stays on its copy for good.
	unlease = `instance_id = CASE WHEN pinned THEN instance_id ELSE NULL END`
)

// claimed is a row the runner took: the Job plus its dedupe key.
type claimed struct {
	Job
	dedupe sql.NullString
}

// Run runs due jobs until ctx is done, then waits up to StopWait for the runs in progress (their ctx is cancelled)
// and returns. Only the server calls it, once. The loop claims due rows while a slot is free, then sleeps until an
// enqueue in this process, the end of a run, the nearest run_at or the PollEvery poll, whichever comes first.
func (r *Runner) Run(ctx context.Context) error {
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return errors.New("jobs: Run called twice")
	}
	r.started = true
	timer := r.timer
	names := make([]string, 0, len(r.defs))
	for n := range r.defs {
		names = append(names, n)
	}
	r.mu.Unlock()
	slices.Sort(names)

	// Neither may end Run, or this process would run no jobs for its life: a failed sweep is tried again (every
	// healEvery among copies, at the next start alone), a missing scheduled run is healed within healEvery.
	if err := r.requeueInterrupted(ctx); err != nil && ctx.Err() == nil {
		slog.Error("jobs: recover", "err", err)
	}
	if err := r.scheduleAll(ctx, names); err != nil && ctx.Err() == nil {
		slog.Error("jobs: schedule", "err", err)
	}
	var wg sync.WaitGroup
	defer r.drain(&wg, timer)
	healed := r.now()
	for ctx.Err() == nil {
		r.fill(ctx, &wg)
		if now := r.now(); now.Sub(healed) >= healEvery {
			healed = now
			// Among copies a run is lost whenever its copy dies; alone, only by a stop, so at start.
			if r.self() != "" {
				if err := r.requeueInterrupted(ctx); err != nil && ctx.Err() == nil {
					slog.Error("jobs: recover", "err", err)
				}
			}
			r.healSchedules(ctx, names)
		}
		// The timer is stopped before the next fill reads the clock: a test's fake clock relies on it.
		c, stop := timer(r.sleep(ctx))
		select {
		case <-ctx.Done():
		case <-r.wake:
		case <-c:
		}
		stop()
	}
	return nil
}

// drain waits for the runs in progress, at most StopWait; then it logs the ones still running and gives up on them.
func (r *Runner) drain(wg *sync.WaitGroup, timer TimerFunc) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	c, stop := timer(StopWait)
	defer stop()
	select {
	case <-done:
	case <-c:
		r.mu.Lock()
		var left []string
		for id, name := range r.inflight {
			left = append(left, fmt.Sprintf("%s#%d", name, id))
		}
		r.mu.Unlock()
		slices.Sort(left)
		slog.Warn("jobs: still running at stop; they run again (on another copy, or at the next start)", "wait",
			StopWait, "jobs", strings.Join(left, ", "))
	}
}

// requeueInterrupted puts the lost running rows back in the queue. Alone (no register) every running row is lost at
// start: a crash left it, nobody else holds it. Among copies a running row is lost when its copy is dead, or unknown
// (NULL: a crash of a release before copies), or when it is this copy's own and no run of this process holds it (a
// status write that failed at the end of a run); it runs at start and every healEvery. A pinned row whose copy is dead
// fails (errPinnedGone): no other copy has what it needs. A row interrupted on its last attempt fails instead, so a
// job that kills the process cannot loop. One whose key has a newer run waiting is skipped as superseded: that run
// redoes the work.
func (r *Runner) requeueInterrupted(ctx context.Context) error {
	me := r.self()
	if me == "" {
		n, err := r.recover(ctx, `status = 'running'`)
		if n > 0 {
			slog.Warn("jobs: runs interrupted by the last stop are queued again", "rows", n)
		}
		return err
	}
	now, cutoff := stamp(r.now()), instances.Cutoff(r.now())
	res, err := r.db.ExecContext(ctx, `UPDATE core_jobs SET status = 'failed', finished_at = ?, last_error = ?
		WHERE pinned AND status IN ('queued', 'running') AND instance_id <> ? AND instance_id NOT IN (`+instances.LiveIDs+`)`,
		now, errPinnedGone, me, cutoff)
	if err != nil {
		return fmt.Errorf("jobs: recover: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		slog.Warn("jobs: "+errPinnedGone, "rows", n)
	}
	lost := `status = 'running' AND (instance_id IS NULL OR (instance_id <> ? AND instance_id NOT IN (` + instances.LiveIDs + `))
		OR (instance_id = ?`
	args := []any{me, cutoff, me}
	r.mu.Lock()
	held := make([]int64, 0, len(r.inflight))
	for id := range r.inflight {
		held = append(held, id)
	}
	r.mu.Unlock()
	if len(held) > 0 {
		lost += ` AND id NOT IN (?)`
		args = append(args, bun.In(held))
	}
	lost += `))`
	n, err := r.recover(ctx, lost, args...)
	if n > 0 {
		slog.Warn("jobs: runs of stopped copies are queued again", "rows", n)
		r.signal()
	}
	return err
}

// ReleaseLeases gives back the runs this copy still holds, for the other copies to take at once: the last step of a
// graceful stop, after Run returned. They are the runs it gave up on (StopWait): queued again as after a crash (the
// attempt counts), a pinned one still on this copy, to fail as soon as another copy finds this one gone. A run given
// up on that ends later finds its row no longer its own and writes nothing. Alone (no register) it does nothing: the
// next start queues them again.
func (r *Runner) ReleaseLeases(ctx context.Context) error {
	me := r.self()
	if me == "" {
		return nil
	}
	n, err := r.recover(ctx, `status = 'running' AND instance_id = ?`, me)
	if n > 0 {
		slog.Warn("jobs: runs still going at stop are queued again", "rows", n)
	}
	return err
}

// recover puts the running rows that match lost (a WHERE condition on core_jobs, with args) back in the queue: failed
// on their last attempt, skipped as superseded when a newer run of their key waits or ran after them, queued
// otherwise. Each row is queued on its own, so one that cannot be (a waiting run of its key appeared meanwhile: it is
// skipped as superseded; any other error: it stays running for the next sweep) does not hold back the others. It
// returns how many were queued again and the errors met.
func (r *Runner) recover(ctx context.Context, lost string, args ...any) (int64, error) {
	now := stamp(r.now())
	if _, err := r.db.ExecContext(ctx, `UPDATE core_jobs SET status = 'failed', finished_at = ?, last_error = ?, `+unlease+`
		WHERE `+lost+` AND attempts >= ?`, append(append([]any{now, errInterrupted}, args...), MaxAttempts())...); err != nil {
		return 0, fmt.Errorf("jobs: recover: %w", err)
	}
	// Of two lost runs of one key (a copy took up a run whose first copy had died, then died too) the newer stays.
	if _, err := r.db.ExecContext(ctx, `UPDATE core_jobs SET status = 'skipped', finished_at = ?, last_error = ?, `+unlease+`
		WHERE `+lost+` AND dedupe IS NOT NULL AND EXISTS (SELECT 1 FROM core_jobs q WHERE q.name = core_jobs.name
		AND q.dedupe = core_jobs.dedupe AND (q.status = 'queued' OR (q.status = 'running' AND q.id > core_jobs.id)))`,
		append([]any{now, errSuperseded}, args...)...); err != nil {
		return 0, fmt.Errorf("jobs: recover: %w", err)
	}
	var ids []int64
	if err := r.db.NewRaw(`SELECT id FROM core_jobs WHERE `+lost+` ORDER BY id`, args...).Scan(ctx, &ids); err != nil {
		return 0, fmt.Errorf("jobs: recover: %w", err)
	}
	var n int64
	var errs []error
	for _, id := range ids {
		queued, err := r.recoverRow(ctx, id, lost, args)
		if err != nil {
			errs = append(errs, fmt.Errorf("jobs: recover %d: %w", id, err))
			continue
		}
		if queued {
			n++
		}
	}
	return n, errors.Join(errs...)
}

// recoverRow queues the lost row id again, still under lost; when a waiting run of its key took its place meanwhile,
// it is skipped as superseded. It reports whether the row was queued.
func (r *Runner) recoverRow(ctx context.Context, id int64, lost string, args []any) (queued bool, err error) {
	rowArgs := append([]any{id}, args...)
	err = r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		err := db.Savepoint(ctx, tx, "recover", func() error {
			res, err := tx.ExecContext(ctx, `UPDATE core_jobs SET status = 'queued', started_at = NULL, `+unlease+`
				WHERE id = ? AND `+lost, rowArgs...)
			if err == nil {
				n, _ := res.RowsAffected()
				queued = n > 0
			}
			return err
		})
		if !db.IsUnique(err, "dedupe") { // the index core_jobs_dedupe
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE core_jobs SET status = 'skipped', finished_at = ?, last_error = ?, `+unlease+`
			WHERE id = ? AND `+lost, append([]any{stamp(r.now()), errSuperseded}, rowArgs...)...)
		return err
	})
	return queued && err == nil, err
}

// scheduleAll makes sure every scheduled job has a waiting run, no later than its schedule's next time from now (the
// schedule may have changed since the row was written). A run missed while the server was down is due at once.
func (r *Runner) scheduleAll(ctx context.Context, names []string) error {
	now := r.now()
	for _, n := range names {
		d, _ := r.def(n)
		if d.sched == nil {
			continue
		}
		next := stamp(d.sched.next(now))
		if _, err := r.db.ExecContext(ctx, `UPDATE core_jobs SET run_at = ? WHERE name = ? AND dedupe = ?
			AND status = 'queued' AND run_at > ?`, next, n, scheduleKey, next); err != nil {
			return fmt.Errorf("jobs: schedule %q: %w", n, err)
		}
		if err := r.insertScheduled(ctx, n, d.sched.next(now)); err != nil {
			return err
		}
	}
	return nil
}

// healEvery is how often the loop checks that every scheduled job has a run waiting.
const healEvery = time.Minute

// healSchedules queues the next run of every scheduled job that has no queued row and no row running (hasRun): a
// status write that failed at the end of a run (finish logs it) would otherwise stop the schedule, daily backups
// included, until the next start.
func (r *Runner) healSchedules(ctx context.Context, names []string) {
	for _, n := range names {
		d, _ := r.def(n)
		if d.sched == nil {
			continue
		}
		waiting, err := r.hasRun(ctx, n)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("jobs: check schedule", "job", n, "err", err)
			}
			continue
		}
		if waiting {
			continue
		}
		slog.Warn("jobs: scheduled job had no waiting run; queued again", "job", n)
		if err := r.insertScheduled(ctx, n, d.sched.next(r.now())); err != nil {
			slog.Error("jobs: schedule next run", "job", n, "err", err)
		}
	}
}

// hasRun reports whether job name has a queued row or a running one that a run holds: of this process, or of
// another live copy. A row left running that no run holds counts as none.
func (r *Runner) hasRun(ctx context.Context, name string) (bool, error) {
	me := r.self()
	rs, err := r.db.QueryContext(ctx, `SELECT id, status, instance_id, CASE WHEN instance_id IN (`+instances.LiveIDs+`)
		THEN 1 ELSE 0 END FROM core_jobs WHERE name = ? AND status IN ('queued', 'running')`, instances.Cutoff(r.now()), name)
	if err != nil {
		return false, err
	}
	defer rs.Close()
	for rs.Next() {
		var id int64
		var status string
		var holder sql.NullString
		var live int
		if err := rs.Scan(&id, &status, &holder, &live); err != nil {
			return false, err
		}
		r.mu.Lock()
		_, inflight := r.inflight[id]
		r.mu.Unlock()
		other := me != "" && holder.Valid && holder.String != me && live == 1
		if status == StatusQueued || inflight || other {
			return true, nil
		}
	}
	return false, rs.Err()
}

// fill claims and starts due runs while a slot is free.
func (r *Runner) fill(ctx context.Context, wg *sync.WaitGroup) {
	for ctx.Err() == nil {
		j, err := r.claim(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("jobs: claim", "err", err)
			}
			return
		}
		if j == nil {
			return
		}
		d, ok := r.def(j.Name)
		if !ok {
			r.failUndefined(ctx, j)
			r.changed(ctx)
			continue
		}
		if r.skip(ctx, d, j) {
			r.changed(ctx)
			continue
		}
		r.start(ctx, wg, d, j)
	}
}

// claim takes the oldest due row the caps allow in one statement: not a heavy job while one runs, not a
// job without a dedupe key while the same job runs, not a (job, key) pair that is running. Rows of jobs this build
// does not define are claimed too, to be failed.
//
// Among copies the row records this copy's id, and the caps count the running rows of the other live copies too (a
// running row of a dead copy does not count: it will be queued again); this process's own runs count from memory, as
// alone. A row pinned to another copy is not taken, nor one of a job this build does not define while a copy of
// another release lives (the job may be that release's). On Postgres a claim runs in a transaction behind the row
// lock jobs.claim, so the copies claim one after the other and each sees the running rows the earlier claims
// committed: the caps hold across copies. The candidate row is also locked (FOR UPDATE SKIP LOCKED). On
// SQLite the single writer serializes the claims.
func (r *Runner) claim(ctx context.Context) (*claimed, error) {
	r.mu.Lock()
	if r.running >= MaxRunning {
		r.mu.Unlock()
		return nil, nil
	}
	var heavy, heavyDefs, busy, defined []string
	for n, d := range r.defs {
		defined = append(defined, n)
		if d.Heavy {
			heavyDefs = append(heavyDefs, n)
		}
	}
	if r.heavy > 0 {
		heavy = heavyDefs
	}
	for n := range r.busy {
		busy = append(busy, n)
	}
	var keys [][2]string
	for k := range r.busyKeys {
		keys = append(keys, k)
	}
	r.mu.Unlock()

	now := stamp(r.now())
	// An idle poll only reads: the UPDATE below takes the database's write lock, which a CLI process may want.
	var due int
	err := r.db.QueryRowContext(ctx, `SELECT 1 FROM core_jobs WHERE status = 'queued' AND run_at <= ? LIMIT 1`, now).Scan(&due)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	me := r.self()
	q := `UPDATE core_jobs SET status = 'running', started_at = ?, finished_at = NULL, attempts = attempts + 1`
	args := []any{now}
	if me != "" {
		q += `, instance_id = ?`
		args = append(args, me)
	}
	q += ` WHERE status = 'queued' AND id = (SELECT q.id FROM core_jobs q WHERE q.status = 'queued' AND q.run_at <= ?`
	args = append(args, now)
	if len(heavy) > 0 {
		q += ` AND q.name NOT IN (?)`
		args = append(args, bun.In(heavy))
	}
	if len(busy) > 0 {
		q += ` AND NOT (q.dedupe IS NULL AND q.name IN (?))`
		args = append(args, bun.In(busy))
	}
	for _, k := range keys { // at most MaxRunning; the IS NOT NULL keeps unkeyed runs of the name claimable
		q += ` AND NOT (q.name = ? AND q.dedupe IS NOT NULL AND q.dedupe = ?)`
		args = append(args, k[0], k[1])
	}
	if me != "" {
		newer, err := r.otherRelease(ctx, me)
		if err != nil {
			return nil, err
		}
		if newer {
			q += ` AND q.name IN (?)`
			args = append(args, bun.In(defined))
		}
		// The caps of the other live copies' runs: heavy, the same job without a key, the same (job, key).
		capped := `(o.name = q.name AND ((o.dedupe IS NULL AND q.dedupe IS NULL) OR o.dedupe = q.dedupe))`
		capArgs := []any{}
		if len(heavyDefs) > 0 {
			capped = `((o.name IN (?) AND q.name IN (?)) OR ` + capped + `)`
			capArgs = append(capArgs, bun.In(heavyDefs), bun.In(heavyDefs))
		}
		q += ` AND (q.instance_id IS NULL OR q.instance_id = ?) AND NOT EXISTS (SELECT 1 FROM core_jobs o
			WHERE o.status = 'running' AND o.instance_id <> ? AND o.instance_id IN (` + instances.LiveIDs + `) AND ` + capped + `)`
		args = append(append(args, me, me, instances.Cutoff(r.now())), capArgs...)
	}
	q += ` ORDER BY q.run_at, q.id LIMIT 1`
	pg := db.DialectOf(r.db) == db.Postgres
	if pg {
		q += ` FOR UPDATE SKIP LOCKED`
	}
	q += `) RETURNING id, name, site_id, dedupe, payload, attempts`
	var j claimed
	var payload string
	scan := func(ctx context.Context, conn bun.IDB) error {
		return conn.QueryRowContext(ctx, q, args...).Scan(&j.ID, &j.Name, &j.SiteID, &j.dedupe, &payload, &j.Attempt)
	}
	if pg {
		// Two copies claiming in the same instant would each miss the other's uncommitted running row and pass the
		// global caps (heavy, per job, per key) together: the row lock runs the claims one after the other, so each
		// reads the runs the earlier claims committed. SQLite's one writer already orders them.
		err = r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
			if err := db.Lock(ctx, tx, "jobs.claim"); err != nil {
				return err
			}
			return scan(ctx, tx)
		})
	} else {
		err = scan(ctx, r.db)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.Payload = []byte(payload)
	return &j, nil
}

// otherRelease reports whether a live copy runs another release than this one (me). Without this copy's own row in
// the register (pruned while it was paused) any other live copy counts.
func (r *Runner) otherRelease(ctx context.Context, me string) (bool, error) {
	r.mu.Lock()
	reg := r.reg
	r.mu.Unlock()
	live, err := reg.Live(ctx)
	if err != nil {
		return false, err
	}
	mine, known := "", false
	for _, in := range live {
		if in.ID == me {
			mine, known = in.Release, true
		}
	}
	for _, in := range live {
		if in.ID != me && (!known || in.Release != mine) {
			return true, nil
		}
	}
	return false, nil
}

// failUndefined fails a claimed row whose job this build does not define (its module left the build).
func (r *Runner) failUndefined(ctx context.Context, j *claimed) {
	slog.Warn("jobs: "+errUndefined, "job", j.Name, "id", j.ID)
	if _, err := r.write(context.WithoutCancel(ctx), r.db, j, `UPDATE core_jobs SET status = 'failed', finished_at = ?,
		last_error = ?, `+unlease, stamp(r.now()), errUndefined); err != nil {
		slog.Error("jobs: write status", "job", j.Name, "id", j.ID, "err", err)
	}
}

// skip marks a claimed run skipped when its module is off on its site. Core jobs and installation-wide runs (site 0)
// always run; a switch that cannot be read counts as on.
func (r *Runner) skip(ctx context.Context, d *def, j *claimed) bool {
	r.mu.Lock()
	on := r.moduleOn
	r.mu.Unlock()
	if on == nil || j.SiteID == 0 || d.Module == "core" {
		return false
	}
	ok, err := on(ctx, j.SiteID, d.Module)
	if err != nil {
		slog.Error("jobs: read module switch", "job", j.Name, "site", j.SiteID, "err", err)
		return false
	}
	if ok {
		return false
	}
	if _, err := r.write(context.WithoutCancel(ctx), r.db, j, `UPDATE core_jobs SET status = 'skipped', finished_at = ?,
		attempts = attempts - 1, `+unlease, stamp(r.now())); err != nil {
		slog.Error("jobs: mark skipped", "job", j.Name, "id", j.ID, "err", err)
	}
	return true
}

// start runs j in its own goroutine; the slot is freed once its status is written.
func (r *Runner) start(ctx context.Context, wg *sync.WaitGroup, d *def, j *claimed) {
	key := [2]string{j.Name, j.dedupe.String}
	r.mu.Lock()
	r.running++
	if d.Heavy {
		r.heavy++
	}
	if j.dedupe.Valid {
		r.busyKeys[key] = true
	} else {
		r.busy[j.Name] = true
	}
	r.inflight[j.ID] = j.Name
	r.mu.Unlock()
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.changed(ctx) // it runs now
		err := r.exec(ctx, d, j.Job)
		r.finish(ctx, d, j, err)
		r.changed(ctx)
		r.mu.Lock()
		r.running--
		if d.Heavy {
			r.heavy--
		}
		if j.dedupe.Valid {
			delete(r.busyKeys, key)
		} else {
			delete(r.busy, j.Name)
		}
		delete(r.inflight, j.ID)
		r.mu.Unlock()
		r.signal()
	}()
}

// exec calls d.Run with the timeout; a panic is an error.
func (r *Runner) exec(ctx context.Context, d *def, j Job) (err error) {
	tctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			slog.Error("jobs: panic", "job", j.Name, "id", j.ID, "panic", p, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	err = d.Run(tctx, j)
	if err != nil && ctx.Err() == nil && errors.Is(tctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("timeout after %s: %w", d.Timeout, err)
	}
	return err
}

// finish writes the outcome of a run: done; queued again after the next retry delay (a scheduled job no later than
// its next slot); failed after the last attempt; or, when the server stops, queued as it was (that run is not an
// attempt). A run that would be queued again while a newer run of its key waits is skipped as superseded: that
// one redoes the work. A scheduled job that is done or failed gets its next run. Among copies a row that is no longer
// this run's (another copy took it over) is left as it is.
func (r *Runner) finish(ctx context.Context, d *def, j *claimed, runErr error) {
	wctx := context.WithoutCancel(ctx)
	now := r.now()
	var err error
	owned, final := true, false
	switch {
	case runErr != nil && ctx.Err() != nil:
		owned, err = r.requeue(wctx, j, `UPDATE core_jobs SET status = 'queued', started_at = NULL,
			attempts = attempts - 1, `+unlease)
	case runErr == nil:
		final = true
		owned, err = r.write(wctx, r.db, j, `UPDATE core_jobs SET status = 'done', finished_at = ?, last_error = NULL, `+
			unlease, stamp(now))
	case j.Attempt >= MaxAttempts():
		final = true
		slog.Error("jobs: failed", "job", j.Name, "id", j.ID, "attempts", j.Attempt, "err", runErr)
		owned, err = r.write(wctx, r.db, j, `UPDATE core_jobs SET status = 'failed', finished_at = ?, last_error = ?, `+
			unlease, stamp(now), errText(runErr))
	default:
		at := now.Add(retryDelays[max(j.Attempt, 1)-1])
		if d.sched != nil {
			if next := d.sched.next(now); next.Before(at) {
				at = next
			}
		}
		slog.Warn("jobs: run failed, will retry", "job", j.Name, "id", j.ID, "attempt", j.Attempt, "at", stamp(at),
			"err", runErr)
		// The row keeps the times of this attempt: the jobs screen shows it as the last run until the retry.
		owned, err = r.requeue(wctx, j, `UPDATE core_jobs SET status = 'queued', finished_at = ?, run_at = ?,
			last_error = ?, `+unlease, stamp(now), stamp(at), errText(runErr))
	}
	if err != nil {
		// The row stays running; it is queued again at the next start (among copies: by the next sweep).
		slog.Error("jobs: write status", "job", j.Name, "id", j.ID, "err", err)
		return
	}
	if final && owned && d.sched != nil {
		if err := r.insertScheduled(wctx, j.Name, d.sched.next(now)); err != nil {
			slog.Error("jobs: schedule next run", "job", j.Name, "err", err)
		}
	}
}

// fence is the WHERE condition of a status write of the claimed row j. Among copies it holds only while the row is
// still this run's: a copy counted dead may come back after another copy queued its row again and took it, and the
// late writes of the first must change nothing. Alone the runner owns every row.
func (r *Runner) fence(j *claimed) (string, []any) {
	if me := r.self(); me != "" {
		return `id = ? AND status = 'running' AND instance_id = ? AND attempts = ?`, []any{j.ID, me, j.Attempt}
	}
	return `id = ?`, []any{j.ID}
}

// write runs set (an UPDATE of core_jobs up to its WHERE, with args) on the row of j, within its fence. It reports
// whether the row was still this run's; when not, it logs that and the caller writes nothing more.
func (r *Runner) write(ctx context.Context, idb bun.IDB, j *claimed, set string, args ...any) (bool, error) {
	where, wargs := r.fence(j)
	res, err := idb.ExecContext(ctx, set+` WHERE `+where, append(args, wargs...)...)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 && r.self() != "" {
		slog.Warn("jobs: the run lost its row to another copy; its outcome is dropped", "job", j.Name, "id", j.ID)
		return false, nil
	}
	return true, nil
}

// requeue runs set (as write) to put j back in the queue. When a newer run of j's key waits already (the unique
// index), j is skipped as superseded instead: not a failure, the newer run redoes the work.
//
// The refused update runs inside a savepoint: where a failed statement aborts its transaction (Postgres), the skip
// that follows still has a transaction to run in.
func (r *Runner) requeue(ctx context.Context, j *claimed, set string, args ...any) (owned bool, err error) {
	err = r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		err := db.Savepoint(ctx, tx, "requeue", func() error {
			var err error
			owned, err = r.write(ctx, tx, j, set, args...)
			return err
		})
		if !db.IsUnique(err, "dedupe") { // the index core_jobs_dedupe
			return err
		}
		owned, err = r.write(ctx, tx, j, `UPDATE core_jobs SET status = 'skipped', finished_at = ?, last_error = ?, `+
			unlease, stamp(r.now()), errSuperseded)
		return err
	})
	return owned, err
}

// sleep is how long the loop may sleep: until the nearest run_at, at most PollEvery. A due row that could not be
// claimed waits for a slot, and the end of a run wakes the loop.
func (r *Runner) sleep(ctx context.Context) time.Duration {
	var next sql.NullString
	err := r.db.QueryRowContext(ctx, `SELECT MIN(run_at) FROM core_jobs WHERE status = 'queued'`).Scan(&next)
	if err != nil || !next.Valid {
		return PollEvery
	}
	t, err := time.Parse(timeFormat, next.String)
	if err != nil {
		return PollEvery
	}
	if d := t.Sub(r.now()); d > 0 && d < PollEvery {
		return d
	}
	return PollEvery
}

func errText(err error) string {
	s := err.Error()
	if len(s) > maxErrorLen {
		s = strings.ToValidUTF8(s[:maxErrorLen], "")
	}
	return s
}
