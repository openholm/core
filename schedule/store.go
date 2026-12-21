// Package schedule keeps the publish and unpublish times set on entries: at most one of each per entry. The rows
// only say what is due and when; the core.scheduled_publish job does the work, and a failed run leaves its row
// marked so the editor can show why.
package schedule

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/instances"
	"openholm.com/core/module"
)

// ErrNotFound is returned by Get for a schedule that does not exist.
var ErrNotFound = errors.New("schedule not found")

// Action is what a schedule does to its entry when it runs.
type Action string

// The two things that can be scheduled.
const (
	ActionPublish   Action = "publish"
	ActionUnpublish Action = "unpublish"
)

// Status values of a stored row.
const (
	statusQueued = "queued"
	statusFailed = "failed"
)

// Limits on how far ahead a run may be set, measured from now. A year is 365 days.
const (
	MinLead = time.Minute
	MaxLead = 365 * 24 * time.Hour
)

const timeLayout = "2006-01-02T15:04:05Z"

// Schedule is one pending (or failed) run on an entry. CreatedBy is the user the run acts as. Error and FailedAt
// are set only while Failed is true.
type Schedule struct {
	ID, SiteID int64
	Type       string
	EntryID    string
	Action     Action
	At         time.Time
	CreatedBy  int64
	CreatedAt  time.Time
	Failed     bool
	Error      string
	FailedAt   *time.Time
}

// Store persists schedules.
type Store struct {
	db  *bun.DB
	now func() time.Time
}

// NewStore returns a Store over db (core migrations applied); now is the clock.
func NewStore(db *bun.DB, now func() time.Time) *Store { return &Store{db: db, now: now} }

const cols = "id, site_id, type, entry_id, action, run_at, created_by, created_at, status, error, failed_at"

func scan(row interface{ Scan(...any) error }) (Schedule, error) {
	var s Schedule
	var action, runAt, createdAt, status string
	var msg, failedAt sql.NullString
	if err := row.Scan(&s.ID, &s.SiteID, &s.Type, &s.EntryID, &action, &runAt, &s.CreatedBy, &createdAt, &status, &msg, &failedAt); err != nil {
		return Schedule{}, err
	}
	s.Action = Action(action)
	s.Failed = status == statusFailed
	s.Error = msg.String
	var err error
	if s.At, err = time.Parse(timeLayout, runAt); err != nil {
		return Schedule{}, err
	}
	if s.CreatedAt, err = time.Parse(timeLayout, createdAt); err != nil {
		return Schedule{}, err
	}
	if failedAt.Valid {
		t, err := time.Parse(timeLayout, failedAt.String)
		if err != nil {
			return Schedule{}, err
		}
		s.FailedAt = &t
	}
	return s, nil
}

// Set stores the run for (site, type, entry, action) on tx, which may be a transaction or the database itself: callers write
// the schedule and its job in one transaction. Setting again keeps the row and its id but takes the new time and
// person, and clears a failed state. It returns the stored row.
func (s *Store) Set(ctx context.Context, tx bun.IDB, siteID int64, typ, entryID string, a Action, at time.Time, by int64) (Schedule, error) {
	if a != ActionPublish && a != ActionUnpublish {
		return Schedule{}, fmt.Errorf("schedule: unknown action %q", a)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO core_schedules (site_id, type, entry_id, action, run_at, created_by, created_at, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (site_id, type, entry_id, action) DO UPDATE SET
		     run_at = excluded.run_at, created_by = excluded.created_by, created_at = excluded.created_at,
		     status = excluded.status, error = NULL, failed_at = NULL`,
		siteID, typ, entryID, string(a), at.UTC().Format(timeLayout), by, s.now().UTC().Format(timeLayout), statusQueued); err != nil {
		return Schedule{}, fmt.Errorf("schedule: set: %w", err)
	}
	out, err := scan(tx.QueryRowContext(ctx, "SELECT "+cols+" FROM core_schedules WHERE site_id = ? AND type = ? AND entry_id = ? AND action = ?",
		siteID, typ, entryID, string(a)))
	if err != nil {
		return Schedule{}, fmt.Errorf("schedule: read back: %w", err)
	}
	return out, nil
}

// InTx runs fn in a transaction of the store's database, for a change of schedules and their jobs that must land
// together. fn must use only tx: the database may have one connection.
func (s *Store) InTx(ctx context.Context, fn func(ctx context.Context, tx bun.IDB) error) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error { return fn(ctx, tx) })
}

// Get returns one schedule, or ErrNotFound.
func (s *Store) Get(ctx context.Context, id int64) (Schedule, error) {
	out, err := scan(s.db.QueryRowContext(ctx, "SELECT "+cols+" FROM core_schedules WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Schedule{}, ErrNotFound
	}
	if err != nil {
		return Schedule{}, fmt.Errorf("schedule: get: %w", err)
	}
	return out, nil
}

// query runs a SELECT of schedule rows and scans them all.
func (s *Store) query(ctx context.Context, q string, args ...any) ([]Schedule, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Schedule
	for rows.Next() {
		sc, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// ForEntries returns the schedules of the given entries of a site, keyed by entry id; an entry with none is
// absent. It serves the entry list and the editor, which show the pill and the failed notice.
func (s *Store) ForEntries(ctx context.Context, siteID int64, entryIDs []string) (map[string][]Schedule, error) {
	out := map[string][]Schedule{}
	if len(entryIDs) == 0 {
		return out, nil
	}
	rows, err := s.query(ctx, "SELECT "+cols+" FROM core_schedules WHERE site_id = ? AND entry_id IN (?) ORDER BY run_at, id",
		siteID, bun.In(entryIDs))
	if err != nil {
		return nil, fmt.Errorf("schedule: for entries: %w", err)
	}
	for _, sc := range rows {
		out[sc.EntryID] = append(out[sc.EntryID], sc)
	}
	return out, nil
}

// List returns all schedules of a site by time; among equal times the failed ones come first, as they need
// attention.
func (s *Store) List(ctx context.Context, siteID int64) ([]Schedule, error) {
	out, err := s.query(ctx, "SELECT "+cols+" FROM core_schedules WHERE site_id = ? ORDER BY run_at, (status = 'failed') DESC, id", siteID)
	if err != nil {
		return nil, fmt.Errorf("schedule: list: %w", err)
	}
	return out, nil
}

// Lost returns the queued schedules of every site that have no waiting run of the job named job, whose dedupe key is
// keyPrefix and the schedule id: their run ran out of retries, or a version without schedules dropped it. The server
// queues them again at start. A failed row waits for the person and is not lost. A run that is running counts as
// waiting while its copy of Openholm lives (instances); one of a dead copy, or of a release before copies, is lost.
func (s *Store) Lost(ctx context.Context, job, keyPrefix string) ([]Schedule, error) {
	out, err := s.query(ctx, "SELECT "+cols+" FROM core_schedules s WHERE status = ? AND NOT EXISTS (SELECT 1 FROM core_jobs j "+
		"WHERE j.name = ? AND j.dedupe = ? || s.id AND (j.status = 'queued' OR (j.status = 'running' "+
		"AND j.instance_id IN ("+instances.LiveIDs+")))) ORDER BY run_at, id",
		statusQueued, job, keyPrefix, instances.Cutoff(s.now()))
	if err != nil {
		return nil, fmt.Errorf("schedule: lost: %w", err)
	}
	return out, nil
}

// Delete removes a schedule on tx (a transaction or the database), so the caller can drop its job in the same
// transaction. A missing row is not an error.
func (s *Store) Delete(ctx context.Context, tx bun.IDB, id int64) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM core_schedules WHERE id = ?", id); err != nil {
		return fmt.Errorf("schedule: delete: %w", err)
	}
	return nil
}

// DeleteEntry removes the schedules of one entry of a type on tx (a transaction or the database): the given action,
// or both when a is empty. It returns the ids removed, so the caller can drop their queued jobs in the same
// transaction.
func (s *Store) DeleteEntry(ctx context.Context, tx bun.IDB, siteID int64, typ, entryID string, a Action) ([]int64, error) {
	q := "DELETE FROM core_schedules WHERE site_id = ? AND type = ? AND entry_id = ?"
	args := []any{siteID, typ, entryID}
	if a != "" {
		q += " AND action = ?"
		args = append(args, string(a))
	}
	rows, err := tx.QueryContext(ctx, q+" RETURNING id", args...)
	if err != nil {
		return nil, fmt.Errorf("schedule: delete entry: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("schedule: delete entry: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("schedule: delete entry: %w", err)
	}
	return ids, nil
}

// runMatch is the condition of DeleteRun and FailRun: the row is still the one the run started with, its time and
// action unchanged and not failed. Setting the time again while the run works keeps the id but moves the time, and
// queues a run of its own.
const runMatch = " WHERE id = ? AND run_at = ? AND action = ? AND status = '" + statusQueued + "'"

// DeleteRun removes sc once its run is over, only while the row is as the run saw it; false when it changed or went
// meanwhile (the new time has its own job).
func (s *Store) DeleteRun(ctx context.Context, sc Schedule) (bool, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM core_schedules"+runMatch, sc.ID, sc.At.UTC().Format(timeLayout), string(sc.Action))
	if err != nil {
		return false, fmt.Errorf("schedule: delete run: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("schedule: delete run: %w", err)
	}
	return n > 0, nil
}

// FailRun is Fail for the run that started with sc: only while the row is as the run saw it; false when it changed or
// went meanwhile.
func (s *Store) FailRun(ctx context.Context, sc Schedule, msg string) (bool, error) {
	res, err := s.db.ExecContext(ctx, "UPDATE core_schedules SET status = ?, error = ?, failed_at = ?"+runMatch,
		statusFailed, msg, s.now().UTC().Format(timeLayout), sc.ID, sc.At.UTC().Format(timeLayout), string(sc.Action))
	if err != nil {
		return false, fmt.Errorf("schedule: fail run: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("schedule: fail run: %w", err)
	}
	return n > 0, nil
}

// Fail marks a schedule as failed with the reason and the time, keeping the row so the editor can show it. The
// run is not retried; setting the time again or dismissing the row ends the state.
func (s *Store) Fail(ctx context.Context, id int64, msg string) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE core_schedules SET status = ?, error = ?, failed_at = ? WHERE id = ?",
		statusFailed, msg, s.now().UTC().Format(timeLayout), id); err != nil {
		return fmt.Errorf("schedule: fail: %w", err)
	}
	return nil
}

// Validate checks the times of a schedule request against now; a zero time is unset. Each must be at least a
// minute and at most a year ahead, and an unpublish must come after the publish when both are set. The errors point
// at /publishAt and /unpublishAt, the fields of the schedule request.
func Validate(now, publishAt, unpublishAt time.Time) error {
	var errs []module.FieldError
	limit := func(pointer string, at time.Time) bool {
		switch {
		case at.Before(now.Add(MinLead)):
			errs = append(errs, module.FieldError{Pointer: pointer, Message: "at least 1 minute from now"})
		case at.After(now.Add(MaxLead)):
			errs = append(errs, module.FieldError{Pointer: pointer, Message: "at most 1 year from now"})
		default:
			return true
		}
		return false
	}
	if !publishAt.IsZero() {
		limit("/publishAt", publishAt)
	}
	if !unpublishAt.IsZero() {
		// The order is only worth a message when both times are themselves fine.
		ok := limit("/unpublishAt", unpublishAt)
		if ok && !publishAt.IsZero() && !unpublishAt.After(publishAt) {
			errs = append(errs, module.FieldError{Pointer: "/unpublishAt", Message: "must be after the publish time"})
		}
	}
	if len(errs) > 0 {
		return module.ValidationError{Errors: errs}
	}
	return nil
}
