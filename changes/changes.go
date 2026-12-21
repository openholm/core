// Package changes is the change log of the caches (core_changes). Several copies of Openholm may serve one
// database, each with its own memory: after a committed change that drops cached data, the copy that made it appends
// a row, and every other copy polls the log every PollEvery and drops the same (an event replayed on its bus, the site
// store, or everything). CLI commands run in a process of their own and append a flush row.
//
// Ids may commit out of order on Postgres (a lower id after a higher one was read), so a poll reads by time: the rows
// of the last Window it has not applied yet, remembered by id for as long as they are in the window. A copy that
// starts applies what the last Window holds once more; every drop is idempotent, so this costs a few renders at most.
//
// Only the events with a SubscribeEverywhere handler are written. A release that adds such a handler for an event name
// that had none gets no rows for it from the older copies during a rolling deploy.
//
// at is written and compared with each copy's clock, so the hosts of the copies need synced clocks (NTP), as for the
// register of copies (package instances): a writer whose clock lags by more than Window goes unseen.
package changes

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/events"
)

const (
	// Window is how far back a poll reads: a row older than that is never applied.
	Window = 10 * time.Second
	// PollEvery is how often a serving copy polls the log.
	PollEvery = time.Second
	// KeepFor is how long a row stays; Prune deletes the older ones.
	KeepFor = time.Hour
	// PruneEvery is how often a serving copy prunes the log.
	PruneEvery = time.Minute
)

// The kinds of rows.
const (
	KindEvent = "event" // an event to replay (events.Bus.Replay)
	KindSites = "sites" // the site store's cache (site.Store.InvalidateLocal)
	KindFlush = "flush" // everything: a CLI command wrote
)

// timeLayout is the core's UTC time column format: it sorts as text.
const timeLayout = "2006-01-02T15:04:05Z"

// Change is a row of the log.
type Change struct {
	ID       int64
	At       string // timeLayout
	Instance string // the copy that wrote it; "" for a process that is not a copy
	Kind     string
	Event    *events.Event // KindEvent only
}

// Log appends to the log and polls it for one process.
type Log struct {
	db       *bun.DB
	now      func() time.Time
	instance func() string

	mu      sync.Mutex
	applied map[int64]string // ids returned by Poll → their at, while within the window
}

// New returns the log on db with the clock now. instance gives this copy's id (instances.Registry.ID): it is set once
// serve registered, and "" in a process that is not a copy, whose rows every copy applies (none are its own).
func New(db *bun.DB, now func() time.Time, instance func() string) *Log {
	return &Log{db: db, now: now, instance: instance, applied: map[int64]string{}}
}

func stamp(t time.Time) string { return t.UTC().Format(timeLayout) }

// Append records a change of kind (KindEvent with its event e; the others take nil). Call it after the change
// committed, never inside a transaction: on SQLite that one connection is taken.
func (l *Log) Append(ctx context.Context, kind string, e *events.Event) error {
	payload := ""
	switch kind {
	case KindEvent:
		if e == nil {
			return fmt.Errorf("changes: an event row without its event")
		}
		b, err := json.Marshal(e)
		if err != nil {
			return fmt.Errorf("changes: %w", err)
		}
		payload = string(b)
	case KindSites, KindFlush:
	default:
		return fmt.Errorf("changes: unknown kind %q", kind)
	}
	if _, err := l.db.ExecContext(ctx, `INSERT INTO core_changes (at, instance_id, kind, event) VALUES (?, ?, ?, ?)`,
		stamp(l.now()), l.instance(), kind, payload); err != nil {
		return fmt.Errorf("changes: append: %w", err)
	}
	return nil
}

type row struct {
	ID       int64  `bun:"id"`
	At       string `bun:"at"`
	Instance string `bun:"instance_id"`
	Kind     string `bun:"kind"`
	Event    string `bun:"event"`
}

// Poll returns the rows of the last Window that other processes wrote and this Log has not returned yet, oldest
// first, and remembers them as applied. A row whose event cannot be read is returned without it (Event nil), so the
// caller can log it; a kind it does not know (a newer release's) is the caller's to skip.
func (l *Log) Poll(ctx context.Context) ([]Change, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := stamp(l.now().Add(-Window))
	var rows []row
	if err := l.db.NewRaw(`SELECT id, at, instance_id, kind, event FROM core_changes
		WHERE at >= ? AND (instance_id <> ? OR instance_id = '') ORDER BY id`, cutoff, l.instance()).
		Scan(ctx, &rows); err != nil {
		return nil, fmt.Errorf("changes: poll: %w", err)
	}
	for id, at := range l.applied {
		if at < cutoff {
			delete(l.applied, id)
		}
	}
	var out []Change
	for _, r := range rows {
		if _, done := l.applied[r.ID]; done {
			continue
		}
		l.applied[r.ID] = r.At
		c := Change{ID: r.ID, At: r.At, Instance: r.Instance, Kind: r.Kind}
		if r.Kind == KindEvent {
			var e events.Event
			if err := json.Unmarshal([]byte(r.Event), &e); err == nil {
				c.Event = &e
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// Prune deletes the rows older than KeepFor. Any copy may run it: the delete is idempotent.
func (l *Log) Prune(ctx context.Context) error {
	if _, err := l.db.ExecContext(ctx, `DELETE FROM core_changes WHERE at < ?`, stamp(l.now().Add(-KeepFor))); err != nil {
		return fmt.Errorf("changes: prune: %w", err)
	}
	return nil
}
