package app

import (
	"context"
	"database/sql"
	"testing"
)

// A graceful stop gives back the job runs this copy still holds, queued for the other copies, then removes its row.
func TestLeaveGivesBackRuns(t *testing.T) {
	ctx := context.Background()
	a, _ := cmdApp(t, "R1")
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	leave, err := a.register(ctx)
	if err != nil {
		t.Fatal(err)
	}
	at := a.now().UTC().Format("2006-01-02T15:04:05Z")
	if _, err := a.db.ExecContext(ctx, `INSERT INTO core_jobs (name, site_id, payload, status, attempts, run_at, started_at,
		created_at, instance_id) VALUES ('core.jobs_cleanup', 0, '{}', 'running', 1, ?, ?, ?, ?)`, at, at, at,
		a.instances.ID()); err != nil {
		t.Fatal(err)
	}
	leave()
	var status string
	var holder sql.NullString
	if err := a.db.QueryRowContext(ctx, `SELECT status, instance_id FROM core_jobs WHERE name = 'core.jobs_cleanup'
		AND started_at IS NULL`).Scan(&status, &holder); err != nil {
		t.Fatal(err)
	}
	if status != "queued" || holder.Valid {
		t.Errorf("run = %s on %q, want queued on none", status, holder.String)
	}
	var n int
	if err := a.db.QueryRowContext(ctx, `SELECT count(*) FROM core_instances`).Scan(&n); err != nil || n != 0 {
		t.Errorf("instance rows = %d, %v; want none", n, err)
	}
}
