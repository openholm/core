package jobs

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Info is a job definition with its latest run and its queue, for the jobs screen.
type Info struct {
	Name, Module string
	Schedule     string // "" for a queued job
	Heavy        bool
	Timeout      time.Duration
	Last         *Run // the latest run that started; nil when none has
	Waiting      int  // runs queued, retries included
	Failed       int  // runs that failed for good; for a scheduled job only those after its last done run
}

// Run is one row of core_jobs. A zero time is unset; a queued run with attempts waits for its retry and keeps the
// times of its failed attempt.
type Run struct {
	ID, SiteID            int64
	Status                string
	Attempts              int
	RunAt                 time.Time
	StartedAt, FinishedAt time.Time
	Error                 string
}

const runCols = `id, site_id, status, attempts, run_at, started_at, finished_at, last_error`

// List gives every defined job by name, with its latest run, its waiting runs and its failed runs (a scheduled job's:
// only those newer than its last done run).
func (r *Runner) List(ctx context.Context) ([]Info, error) {
	r.mu.Lock()
	out := make([]Info, 0, len(r.defs))
	for _, d := range r.defs {
		out = append(out, Info{Name: d.Name, Module: d.Module, Schedule: d.Schedule, Heavy: d.Heavy, Timeout: d.Timeout})
	}
	r.mu.Unlock()
	slices.SortFunc(out, func(a, b Info) int { return strings.Compare(a.Name, b.Name) })

	// Waiting, failed, and failed after the job's last done run.
	rows, err := r.db.QueryContext(ctx, `SELECT name, COUNT(*) FILTER (WHERE status = 'queued'), COUNT(*) FILTER (WHERE status = 'failed'),
		COUNT(*) FILTER (WHERE status = 'failed'
		AND finished_at > COALESCE((SELECT MAX(d.finished_at) FROM core_jobs d WHERE d.name = core_jobs.name
		AND d.status = 'done'), '')) FROM core_jobs GROUP BY name`)
	if err != nil {
		return nil, fmt.Errorf("jobs: list: %w", err)
	}
	counts := map[string][3]int{}
	for rows.Next() {
		var name string
		var c [3]int
		if err := rows.Scan(&name, &c[0], &c[1], &c[2]); err != nil {
			rows.Close()
			return nil, fmt.Errorf("jobs: list: %w", err)
		}
		counts[name] = c
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, fmt.Errorf("jobs: list: %w", err)
	}
	for i := range out {
		c := counts[out[i].Name]
		out[i].Waiting, out[i].Failed = c[0], c[1]
		if out[i].Schedule != "" {
			// A scheduled run that failed before a done one is history; a queued job's failures are each
			// other work, all still to look at.
			out[i].Failed = c[2]
		}
		last, err := r.runs(ctx, `SELECT `+runCols+` FROM core_jobs WHERE name = ? AND started_at IS NOT NULL
			ORDER BY started_at DESC, id DESC LIMIT 1`, out[i].Name)
		if err != nil {
			return nil, err
		}
		if len(last) > 0 {
			out[i].Last = &last[0]
		}
	}
	return out, nil
}

// Runs gives up to limit runs of the job name, newest first: the ones that started and the queued ones that failed
// before (retried), not those still waiting for their first run.
func (r *Runner) Runs(ctx context.Context, name string, limit int) ([]Run, error) {
	if _, ok := r.def(name); !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknown, name)
	}
	return r.runs(ctx, `SELECT `+runCols+` FROM core_jobs WHERE name = ?
		AND (started_at IS NOT NULL OR last_error IS NOT NULL)
		ORDER BY COALESCE(started_at, run_at) DESC, id DESC LIMIT ?`, name, limit)
}

func (r *Runner) runs(ctx context.Context, query string, args ...any) ([]Run, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("jobs: runs: %w", err)
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var x Run
		var runAt string
		var started, finished, lastErr sql.NullString
		if err := rows.Scan(&x.ID, &x.SiteID, &x.Status, &x.Attempts, &runAt, &started, &finished, &lastErr); err != nil {
			return nil, fmt.Errorf("jobs: runs: %w", err)
		}
		x.RunAt, x.StartedAt, x.FinishedAt = parseStamp(runAt), parseStamp(started.String), parseStamp(finished.String)
		x.Error = lastErr.String
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("jobs: runs: %w", err)
	}
	return out, nil
}

// parseStamp reads a stored time; "" or a bad value is the zero time.
func parseStamp(s string) time.Time {
	t, err := time.Parse(timeFormat, s)
	if err != nil {
		return time.Time{}
	}
	return t
}
