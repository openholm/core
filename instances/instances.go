// Package instances is the register of the Openholm copies serving from one database. Each serve process
// enters a row in core_instances, refreshes its seen_at every BeatEvery and removes the row when it stops; a copy
// unseen for DeadAfter is dead. CLI commands do not register.
//
// seen_at is written and compared with the clock of each copy, not the database's, so the hosts of the copies need
// roughly synced clocks (NTP): a copy whose clock lags by more than DeadAfter looks dead to the others.
package instances

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/uptrace/bun"
)

const (
	// BeatEvery is how often a live copy refreshes its row.
	BeatEvery = 5 * time.Second
	// DeadAfter is how long a copy may stay unseen before the others count it as dead.
	DeadAfter = 30 * time.Second
)

// timeLayout is the UTC layout of started_at and seen_at, the core's time column format: it sorts as text.
const timeLayout = "2006-01-02T15:04:05Z"

// Instance is a registered copy.
type Instance struct {
	ID       string
	Release  string
	Hostname string
	// Versions are the latest migration version per owner (core, then modules) of the copy's build.
	Versions  map[string]int64
	StartedAt time.Time
	SeenAt    time.Time
}

// TimerFunc returns a channel that receives once d has passed, and a func that stops the timer (jobs.TimerFunc).
type TimerFunc func(d time.Duration) (<-chan time.Time, func())

// Registry registers this process as a copy and reads the register.
type Registry struct {
	db    *bun.DB
	now   func() time.Time
	timer TimerFunc

	// This copy's row, set by Start: a beat writes it whole, so a row that went missing comes back.
	id, release, hostname, versions, started string
}

// New returns a registry on db with the clock now.
func New(db *bun.DB, now func() time.Time) *Registry {
	return &Registry{db: db, now: now, timer: realTimer}
}

func realTimer(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

// SetTimer replaces the timer Run waits with (tests: a fake clock).
func (r *Registry) SetTimer(t TimerFunc) { r.timer = t }

func stamp(t time.Time) string { return t.UTC().Format(timeLayout) }

// cutoff is the seen_at a live copy is newer than.
func (r *Registry) cutoff() string { return Cutoff(r.now()) }

// LiveIDs is an SQL subquery of the ids of the live copies, for queries that join the register (jobs, schedules). Its
// one argument is Cutoff of the current time.
const LiveIDs = `SELECT id FROM core_instances WHERE seen_at > ?`

// Cutoff is the seen_at a copy live at now was seen after.
func Cutoff(now time.Time) string { return stamp(now.Add(-DeadAfter)) }

// Start registers this process under a new random id, with its release and the latest migration version per owner of
// its build, and returns the id. It also drops the rows of dead copies, which a crash left behind.
func (r *Registry) Start(ctx context.Context, release string, versions map[string]int64) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	v, err := json.Marshal(versions)
	if err != nil {
		return "", err
	}
	if versions == nil {
		v = []byte("{}")
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM core_instances WHERE seen_at <= ?`, r.cutoff()); err != nil {
		return "", fmt.Errorf("instances: prune: %w", err)
	}
	r.id, r.release, r.hostname, r.versions, r.started = hex.EncodeToString(b), release, host, string(v), stamp(r.now())
	if err := r.Beat(ctx); err != nil {
		r.id = ""
		return "", err
	}
	return r.id, nil
}

// ID is this process's id; empty before Start.
func (r *Registry) ID() string { return r.id }

// Beat refreshes this copy's seen_at. It writes the whole row, so a row removed meanwhile (the copy was paused longer
// than DeadAfter and pruned) is back.
func (r *Registry) Beat(ctx context.Context) error {
	if r.id == "" {
		return fmt.Errorf("instances: beat before start")
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO core_instances (id, release, hostname, versions, started_at, seen_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (id) DO UPDATE SET seen_at = excluded.seen_at`,
		r.id, r.release, r.hostname, r.versions, r.started, stamp(r.now()))
	if err != nil {
		return fmt.Errorf("instances: beat: %w", err)
	}
	return nil
}

// Run beats every BeatEvery until ctx is done. A failed beat is logged: the next one may succeed, and the copy keeps
// serving meanwhile.
func (r *Registry) Run(ctx context.Context) {
	for {
		c, stop := r.timer(BeatEvery)
		select {
		case <-ctx.Done():
			stop()
			return
		case <-c:
		}
		stop()
		if err := r.Beat(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("instance beat failed", "id", r.id, "err", err)
		}
	}
}

// Clear removes every row: the caller knows that no copy runs (on SQLite, a server holding the data dir lock alone),
// so the rows left are those of copies that died without a stop, and their running job rows count as lost at once.
func (r *Registry) Clear(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM core_instances`); err != nil {
		return fmt.Errorf("instances: clear: %w", err)
	}
	return nil
}

// Stop removes this copy's row.
func (r *Registry) Stop(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM core_instances WHERE id = ?`, r.id); err != nil {
		return fmt.Errorf("instances: stop: %w", err)
	}
	return nil
}

type row struct {
	ID        string `bun:"id"`
	Release   string `bun:"release"`
	Hostname  string `bun:"hostname"`
	Versions  string `bun:"versions"`
	StartedAt string `bun:"started_at"`
	SeenAt    string `bun:"seen_at"`
}

// Live lists the copies seen within DeadAfter, by start time.
func (r *Registry) Live(ctx context.Context) ([]Instance, error) {
	var rows []row
	if err := r.db.NewRaw(`SELECT id, release, hostname, versions, started_at, seen_at FROM core_instances
		WHERE seen_at > ? ORDER BY started_at, id`, r.cutoff()).Scan(ctx, &rows); err != nil {
		return nil, fmt.Errorf("instances: %w", err)
	}
	out := make([]Instance, 0, len(rows))
	for _, x := range rows {
		in := Instance{ID: x.ID, Release: x.Release, Hostname: x.Hostname}
		var err error
		if in.StartedAt, err = time.Parse(timeLayout, x.StartedAt); err != nil {
			return nil, fmt.Errorf("instances: %s: %w", x.ID, err)
		}
		if in.SeenAt, err = time.Parse(timeLayout, x.SeenAt); err != nil {
			return nil, fmt.Errorf("instances: %s: %w", x.ID, err)
		}
		if err := json.Unmarshal([]byte(x.Versions), &in.Versions); err != nil {
			return nil, fmt.Errorf("instances: %s versions: %w", x.ID, err)
		}
		out = append(out, in)
	}
	return out, nil
}

// Running gives this copy's release and since when it runs: the earliest start of the live copies of that release, so a
// copy added later does not move it. Before Start both are zero.
func (r *Registry) Running(ctx context.Context) (release string, since time.Time, err error) {
	if r.id == "" {
		return "", time.Time{}, nil
	}
	started := r.started
	var first sql.NullString
	if err := r.db.QueryRowContext(ctx, `SELECT MIN(started_at) FROM core_instances WHERE release = ? AND seen_at > ?`,
		r.release, r.cutoff()).Scan(&first); err != nil {
		return "", time.Time{}, fmt.Errorf("instances: %w", err)
	}
	// This copy counts also while its own row is stale.
	if first.Valid && first.String < started {
		started = first.String
	}
	if since, err = time.Parse(timeLayout, started); err != nil {
		return "", time.Time{}, fmt.Errorf("instances: %w", err)
	}
	return r.release, since, nil
}

// Alive reports whether the copy id was seen within DeadAfter. An unknown id is dead.
func (r *Registry) Alive(ctx context.Context, id string) (bool, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM core_instances WHERE id = ? AND seen_at > ?`,
		id, r.cutoff()).Scan(&n); err != nil {
		return false, fmt.Errorf("instances: %w", err)
	}
	return n > 0, nil
}
