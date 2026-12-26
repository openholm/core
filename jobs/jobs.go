// Package jobs is the background job queue: queued and scheduled jobs as rows of core_jobs, run by the
// Runner of each server process with retries, a timeout, a concurrency cap and per-site module gating. Several server
// copies on one database share the queue: each row runs on one copy at a time.
//
// Jobs must tolerate running twice: a crash, a stop during a run or a lost status write runs them again.
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/instances"
)

// Statuses of a core_jobs row.
const (
	StatusQueued  = "queued"
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
	StatusSkipped = "skipped" // the job's module is off on its site, or a newer run of its key superseded it
)

const (
	// DefaultTimeout is a run's timeout when Def.Timeout is 0.
	DefaultTimeout = 10 * time.Minute
	// MaxRunning is how many jobs run at once; heavy ones run one at a time.
	MaxRunning = 2
	// PollEvery is how often the runner looks for rows it was not woken for: enqueued by another process (a CLI
	// command), or on Postgres by a transaction that committed after its wake.
	PollEvery = 5 * time.Second
	// StopWait is how long Run waits for runs in progress once stopped.
	StopWait = 30 * time.Second
	// HistoryDays is how long done and skipped rows are kept.
	HistoryDays = 30
	// CleanupJob deletes old history daily.
	CleanupJob = "core.jobs_cleanup"
	// scheduleKey is the dedupe key of scheduled runs: one waiting or running row per scheduled job.
	scheduleKey = "schedule"
	timeFormat  = "2006-01-02T15:04:05Z"
	maxErrorLen = 2000
)

// retryDelays are the waits after the 1st..5th failure; the 6th failure marks the row failed.
var retryDelays = []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, time.Hour, 6 * time.Hour}

var (
	ErrUnknown      = errors.New("jobs: no such job")
	ErrNotFound     = errors.New("jobs: no such run")
	ErrNotFailed    = errors.New("jobs: the run has not failed")
	ErrNotScheduled = errors.New("jobs: not a scheduled job")
	ErrRunning      = errors.New("jobs: the job is running")
	ErrDuplicate    = errors.New("jobs: the same job is already waiting")
	ErrUploadGone   = errors.New("jobs: this run's upload is gone; upload again")
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*$`)

// Def defines a job.
type Def struct {
	Name     string        // "<module>.<job>", core uses "core.<job>"
	Module   string        // set by the registrar; "core" for core jobs
	Schedule string        // "" = queued only; "every 15m" | "every 1h" | "daily HH:MM" (UTC)
	Heavy    bool          // runs alone among heavy jobs (image encoding)
	Timeout  time.Duration // 0 = 10 min
	Run      func(ctx context.Context, j Job) error
}

// Job is one run handed to Def.Run. Attempt counts from 1.
type Job struct {
	ID, SiteID int64
	Name       string
	Payload    json.RawMessage
	Attempt    int
}

// Runner defines jobs, enqueues them and, in the server only, runs them (Run). Several copies of the server may run
// jobs from one database (SetInstances).
type Runner struct {
	db       *bun.DB
	now      func() time.Time
	timer    TimerFunc
	moduleOn func(ctx context.Context, siteID int64, module string) (bool, error)
	reg      *instances.Registry

	onChange func(ctx context.Context) // SetOnChange; nil: nobody listens

	wake chan struct{} // an enqueue or a finished run; capacity 1

	mu      sync.Mutex
	defs    map[string]*def
	started bool
	// This process's runs; the claim counts other copies' from their running rows.
	running  int                // runs in progress
	heavy    int                // heavy runs in progress
	busy     map[string]bool    // names with a run in progress that has no dedupe key
	busyKeys map[[2]string]bool // (name, dedupe) pairs with a run in progress
	inflight map[int64]string   // runs in progress: id → name
}

// def is a Def with its parsed schedule.
type def struct {
	Def
	sched *schedule
}

// NewRunner returns a runner with the core's cleanup job defined. It touches no table until used.
func NewRunner(db *bun.DB, now func() time.Time) *Runner {
	r := &Runner{db: db, now: now, timer: realTimer, wake: make(chan struct{}, 1), defs: map[string]*def{},
		busy: map[string]bool{}, busyKeys: map[[2]string]bool{}, inflight: map[int64]string{}}
	if err := r.Define(Def{Name: CleanupJob, Module: "core", Schedule: "daily 04:00", Run: r.cleanup}); err != nil {
		panic(err)
	}
	return r
}

// SetOnChange sets f to be told after each step of a run that its row holds by then: it started, ended (done, failed,
// skipped or waiting for a retry) or was queued by RunNow or Retry. Call it before Run; f must not block for long.
func (r *Runner) SetOnChange(f func(ctx context.Context)) { r.onChange = f }

func (r *Runner) changed(ctx context.Context) {
	if r.onChange != nil {
		r.onChange(context.WithoutCancel(ctx))
	}
}

// TimerFunc starts a timer: c receives once d has passed; stop releases it. jobstest.Clock.Timer is a fake one.
type TimerFunc func(d time.Duration) (c <-chan time.Time, stop func())

// SetTimer replaces the runner's timers (time.NewTimer); call it before Run. Tests pair it with the now func
// given to NewRunner (see package jobstest).
func (r *Runner) SetTimer(f TimerFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.timer = f
}

func realTimer(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

// SetModuleOn sets the per-site module check; without it no job is skipped.
func (r *Runner) SetModuleOn(f func(ctx context.Context, siteID int64, module string) (bool, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.moduleOn = f
}

// SetInstances sets the register of copies; call it before Run. Once reg has started (this process is
// a registered copy), the runner shares core_jobs with the other copies on the database: a claimed row records this
// copy's id, the heavy and per-key limits count the runs of every live copy, and a running row is lost only when its
// copy is dead. With nil, or before reg started (the CLI, tests), the runner is the only one: today's single process.
func (r *Runner) SetInstances(reg *instances.Registry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reg = reg
}

// self is this copy's id in the register; "" when the runner is the only one (no register, or not started).
func (r *Runner) self() string {
	r.mu.Lock()
	reg := r.reg
	r.mu.Unlock()
	if reg == nil {
		return ""
	}
	return reg.ID()
}

// EnqueueOpts are the options of EnqueueWith.
type EnqueueOpts struct {
	// Pinned keeps the run on this copy: only it claims the row, through its retries, because the run needs what this
	// copy alone has (an upload in its data directory). When the copy dies first, a restart or a deploy included, the
	// run fails (errPinnedGone). Pins hold on Postgres only: SQLite copies share one data directory, so there the run
	// is enqueued as any other. A process that is not a registered copy (the CLI) runs alone and pins nothing.
	Pinned bool
}

// errPinnedGone is the last_error of a pinned run whose copy died before it ended.
const errPinnedGone = "the copy that received the upload stopped; upload again"

// EnqueueWith is Enqueue with options.
func (r *Runner) EnqueueWith(ctx context.Context, idb bun.IDB, name string, siteID int64, payload any, dedupe string, o EnqueueOpts) error {
	pinned := o.Pinned && db.DialectOf(idb) == db.Postgres
	return r.enqueue(ctx, idb, name, siteID, payload, dedupe, r.now(), false, pinned)
}

// Define adds a job definition. It must happen before Run.
func (r *Runner) Define(d Def) error {
	switch {
	case !namePattern.MatchString(d.Name):
		return fmt.Errorf("job %q: name must be \"<module>.<job>\" in lower-case letters, digits and _", d.Name)
	case d.Module == "" || !strings.HasPrefix(d.Name, d.Module+"."):
		return fmt.Errorf("job %q: name must start with %q", d.Name, d.Module+".")
	case d.Run == nil:
		return fmt.Errorf("job %q: Run is nil", d.Name)
	case d.Timeout < 0:
		return fmt.Errorf("job %q: negative timeout", d.Name)
	}
	if d.Timeout == 0 {
		d.Timeout = DefaultTimeout
	}
	e := &def{Def: d}
	if d.Schedule != "" {
		s, err := parseSchedule(d.Schedule)
		if err != nil {
			return fmt.Errorf("job %q: %w", d.Name, err)
		}
		e.sched = &s
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		return fmt.Errorf("job %q: defined after the runner started", d.Name)
	}
	if _, dup := r.defs[d.Name]; dup {
		return fmt.Errorf("job %q already defined", d.Name)
	}
	r.defs[d.Name] = e
	return nil
}

func (r *Runner) def(name string) (*def, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.defs[name]
	return d, ok
}

// Enqueue adds a run of the queued job name for siteID (0 = installation-wide), due now. Call it with the transaction of the
// change that needs the job, so a rollback drops it too. With a dedupe key, a run of name with the same key that is
// still waiting absorbs this one; one that is running does not, and this run starts after it. payload is marshalled to JSON (nil = {}).
func (r *Runner) Enqueue(ctx context.Context, db bun.IDB, name string, siteID int64, payload any, dedupe string) error {
	return r.enqueue(ctx, db, name, siteID, payload, dedupe, r.now(), false, false)
}

// EnqueueAt is Enqueue for a run due at the given instant. Unlike Enqueue, a run of name with the same dedupe key
// that is still waiting is not an absorber but is moved: its run_at becomes at (its payload and site stay), so a
// caller that reschedules one timed run per key keeps exactly one row. A running run is not touched and this one
// waits behind it. With no dedupe key it just inserts.
func (r *Runner) EnqueueAt(ctx context.Context, db bun.IDB, name string, siteID int64, payload any, dedupe string, at time.Time) error {
	return r.enqueue(ctx, db, name, siteID, payload, dedupe, at, true, false)
}

// enqueue inserts a queued run due at at. move picks what a waiting run with the same (name, dedupe) does: it is
// moved to at, or it absorbs this run unchanged. pinned pins the run to this copy (EnqueueOpts.Pinned).
func (r *Runner) enqueue(ctx context.Context, db bun.IDB, name string, siteID int64, payload any, dedupe string, at time.Time, move, pinned bool) error {
	d, ok := r.def(name)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknown, name)
	}
	if d.sched != nil {
		return fmt.Errorf("job %q is scheduled; use RunNow", name)
	}
	raw := []byte("{}")
	if payload != nil {
		var err error
		if raw, err = json.Marshal(payload); err != nil {
			return fmt.Errorf("job %q: payload: %w", name, err)
		}
	}
	// The conflict target is the partial unique index core_jobs_dedupe, so only a waiting row with a key conflicts.
	conflict := `ON CONFLICT DO NOTHING`
	if move {
		conflict = `ON CONFLICT (name, dedupe) WHERE status = 'queued' AND dedupe IS NOT NULL DO UPDATE SET run_at = excluded.run_at`
	}
	var holder sql.NullString
	if pinned {
		holder.String = r.self()
		holder.Valid = holder.String != ""
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO core_jobs (name, site_id, dedupe, payload, status, run_at, created_at,
		instance_id, pinned) VALUES (?, ?, ?, ?, 'queued', ?, ?, ?, ?) `+conflict,
		name, siteID, sql.NullString{String: dedupe, Valid: dedupe != ""}, string(raw), stamp(at), stamp(r.now()),
		holder, holder.Valid); err != nil {
		return fmt.Errorf("enqueue %q: %w", name, err)
	}
	// When db is a transaction, this comes before its commit. On SQLite the runner then waits for the one connection;
	// on Postgres it may look too early and miss the row, which the next poll finds (PollEvery). With no runner in this
	// process nobody listens.
	r.signal()
	return nil
}

// Cancel deletes the waiting run of name with the dedupe key; nothing waiting is not an error. A run in progress is
// left alone (jobs tolerate running twice, and a stale timed run must check its own state). Call it with the
// transaction of the change that makes the run pointless.
func (r *Runner) Cancel(ctx context.Context, db bun.IDB, name, dedupe string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM core_jobs WHERE name = ? AND dedupe = ? AND status = 'queued'`,
		name, dedupe); err != nil {
		return fmt.Errorf("cancel %q: %w", name, err)
	}
	r.signal()
	return nil
}

// RunNow pulls the waiting run of the scheduled job name forward to now. The run after it keeps the schedule.
func (r *Runner) RunNow(ctx context.Context, name string) error {
	d, ok := r.def(name)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknown, name)
	}
	if d.sched == nil {
		return fmt.Errorf("%w: %q", ErrNotScheduled, name)
	}
	now := stamp(r.now())
	res, err := r.db.ExecContext(ctx, `UPDATE core_jobs SET run_at = ? WHERE name = ? AND dedupe = ? AND status = 'queued'`,
		now, name, scheduleKey)
	if err != nil {
		return fmt.Errorf("run %q now: %w", name, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var running int
		if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM core_jobs WHERE name = ? AND status = 'running'`,
			name).Scan(&running); err != nil {
			return fmt.Errorf("run %q now: %w", name, err)
		}
		if running > 0 {
			return fmt.Errorf("%w: %q", ErrRunning, name)
		}
		if err := r.insertScheduled(ctx, name, r.now()); err != nil {
			return err
		}
	}
	r.signal()
	r.changed(ctx)
	return nil
}

// Retry puts a failed run back in the queue with its attempts reset. For a scheduled job it is RunNow. A pinned run
// whose copy died (errPinnedGone) is refused with ErrUploadGone: what it needs went with that copy.
func (r *Runner) Retry(ctx context.Context, id int64) error {
	var name, status string
	var dedupe, lastErr sql.NullString
	var pinned bool
	err := r.db.QueryRowContext(ctx, `SELECT name, status, dedupe, last_error, pinned FROM core_jobs WHERE id = ?`,
		id).Scan(&name, &status, &dedupe, &lastErr, &pinned)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("%w: %d", ErrNotFound, id)
	case err != nil:
		return fmt.Errorf("retry %d: %w", id, err)
	case status != StatusFailed:
		return fmt.Errorf("%w: %d is %s", ErrNotFailed, id, status)
	case pinned && lastErr.String == errPinnedGone:
		return fmt.Errorf("%w: %d", ErrUploadGone, id)
	}
	d, ok := r.def(name)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknown, name)
	}
	if d.sched != nil {
		return r.RunNow(ctx, name)
	}
	if dedupe.Valid {
		var waiting int
		if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM core_jobs WHERE name = ? AND dedupe = ?
			AND status = 'queued'`, name, dedupe.String).Scan(&waiting); err != nil {
			return fmt.Errorf("retry %d: %w", id, err)
		}
		if waiting > 0 {
			return fmt.Errorf("%w: %q %q", ErrDuplicate, name, dedupe.String)
		}
	}
	res, err := r.db.ExecContext(ctx, `UPDATE core_jobs SET status = 'queued', attempts = 0, run_at = ?, started_at = NULL,
		finished_at = NULL WHERE id = ? AND status = 'failed'`, stamp(r.now()), id)
	if db.IsUnique(err, "dedupe") { // the index core_jobs_dedupe
		return fmt.Errorf("%w: %q %q", ErrDuplicate, name, dedupe.String)
	}
	if err != nil {
		return fmt.Errorf("retry %d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %d", ErrNotFailed, id)
	}
	r.signal()
	r.changed(ctx)
	return nil
}

// insertScheduled queues the next run of a scheduled job unless one is waiting already.
func (r *Runner) insertScheduled(ctx context.Context, name string, at time.Time) error {
	now := stamp(r.now())
	if _, err := r.db.ExecContext(ctx, `INSERT INTO core_jobs (name, site_id, dedupe, payload, status, run_at, created_at)
		VALUES (?, 0, ?, '{}', 'queued', ?, ?) ON CONFLICT DO NOTHING`, name, scheduleKey, stamp(at), now); err != nil {
		return fmt.Errorf("schedule %q: %w", name, err)
	}
	return nil
}

// cleanup is CleanupJob: it deletes done and skipped rows finished more than HistoryDays ago.
func (r *Runner) cleanup(ctx context.Context, _ Job) error {
	cutoff := stamp(r.now().Add(-HistoryDays * 24 * time.Hour))
	_, err := r.db.ExecContext(ctx, `DELETE FROM core_jobs WHERE status IN ('done', 'skipped') AND finished_at < ?`, cutoff)
	return err
}

// signal wakes the runner loop without blocking.
func (r *Runner) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func stamp(t time.Time) string { return t.UTC().Format(timeFormat) }
