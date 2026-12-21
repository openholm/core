package app

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"openholm.com/core/adminapi"
	"openholm.com/core/changes"
	"openholm.com/core/config"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/events"
	"openholm.com/core/jobs"
	"openholm.com/core/jobs/jobstest"
	"openholm.com/core/media"
	"openholm.com/core/schedule"
)

// runJobs runs a's jobs until the test ends.
func runJobs(t *testing.T, a *App) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := a.jobs.Run(ctx); err != nil {
			t.Errorf("jobs: %v", err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
}

type jobRow struct {
	SiteID          int64
	Dedupe, Payload string
	Status, RunAt   string
}

// jobRows lists the core_jobs rows of name by id.
func jobRows(t *testing.T, a *App, name string) []jobRow {
	t.Helper()
	rs, err := a.db.Query(`SELECT site_id, dedupe, payload, status, run_at FROM core_jobs WHERE name = ? ORDER BY id`, name)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []jobRow
	for rs.Next() {
		var r jobRow
		var dedupe sql.NullString
		if err := rs.Scan(&r.SiteID, &dedupe, &r.Payload, &r.Status, &r.RunAt); err != nil {
			t.Fatal(err)
		}
		r.Dedupe = dedupe.String
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func jobStatuses(t *testing.T, a *App, name string) []string {
	t.Helper()
	var out []string
	for _, r := range jobRows(t, a, name) {
		out = append(out, r.Status)
	}
	return out
}

// The daily backup is the job core.backup at 03:30 UTC; Run now takes one at once. The media purge waits for 04:00.
func TestBackupJob(t *testing.T) {
	dbtest.SQLiteOnly(t) // the daily backup job
	a := newPresetApp(t)
	at := func(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, time.UTC) }
	clk := jobstest.NewClock(at(20, 3, 0))
	a.now = clk.Now
	a.jobs.SetTimer(clk.Timer)
	list, err := a.jobs.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range list {
		if j.Name == jobBackup && j.Timeout != 30*time.Minute {
			t.Errorf("backup timeout = %s, want 30m", j.Timeout)
		}
	}
	runJobs(t, a)
	waitUntil(t, func() bool { return len(jobRows(t, a, jobBackup)) == 1 && len(jobRows(t, a, jobMediaPurge)) == 1 })
	if r := jobRows(t, a, jobBackup)[0]; r.RunAt != "2026-11-20T03:30:00Z" || r.Status != jobs.StatusQueued {
		t.Fatalf("backup row = %+v, want queued for 03:30", r)
	}
	if r := jobRows(t, a, jobMediaPurge)[0]; r.RunAt != "2026-11-20T04:00:00Z" {
		t.Errorf("media purge row = %+v, want queued for 04:00", r)
	}
	exists := func(name string) func() bool {
		return func() bool { _, err := os.Stat(filepath.Join(a.backupsDir(), name)); return err == nil }
	}

	clk.WaitTimer(t)
	clk.Advance(30 * time.Minute)
	waitUntil(t, exists("openholm-2026-11-20T03-30-00Z-daily.db"))
	waitUntil(t, func() bool {
		rs := jobRows(t, a, jobBackup)
		return len(rs) == 2 && rs[0].Status == jobs.StatusDone && rs[1].RunAt == "2026-11-21T03:30:00Z"
	})

	clk.Advance(time.Minute)
	if err := a.jobs.RunNow(context.Background(), jobBackup); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, exists("openholm-2026-11-20T03-31-00Z-daily.db"))
	waitUntil(t, func() bool {
		rs := jobRows(t, a, jobBackup)
		return len(rs) == 3 && rs[1].Status == jobs.StatusDone && rs[2].RunAt == "2026-11-21T03:30:00Z"
	})
}

// An upload, a replace or a focal point change queues one core.variants run of the file; running it builds them.
func TestUploadEnqueuesVariants(t *testing.T) {
	a := newPresetApp(t)
	ctx := context.Background()
	s, _ := a.sites.ByHost(ctx, "a.localhost")
	it := uploadPNG(t, a, s.ID, 800, 500)
	for _, name := range []string{events.MediaUploaded, events.MediaReplaced, events.MediaUpdated} {
		a.events.Publish(ctx, events.Event{Name: name, SiteID: s.ID, Media: it.PID})
	}
	rs := jobRows(t, a, jobVariants)
	if len(rs) != 1 {
		t.Fatalf("variants rows = %+v, want one", rs)
	}
	if r := rs[0]; r.SiteID != s.ID || r.Dedupe != it.PID || r.Payload != `{"pid":"`+it.PID+`"}` || r.Status != jobs.StatusQueued {
		t.Errorf("variants row = %+v", r)
	}

	runJobs(t, a)
	waitUntil(t, func() bool { return slices.Equal(jobStatuses(t, a, jobVariants), []string{jobs.StatusDone}) })
	webps, _ := filepath.Glob(filepath.Join(a.cfg.DataDir, "cache", "media", it.PID, "*", "*.webp"))
	if len(webps) == 0 {
		t.Error("no variant files after the run")
	}

	// A file with every variant built queues nothing (an alt text edit).
	a.events.Publish(ctx, events.Event{Name: events.MediaUpdated, SiteID: s.ID, Media: it.PID})
	if n := len(jobRows(t, a, jobVariants)); n != 1 {
		t.Errorf("an edit of a complete file queued a run: %d rows", n)
	}
}

// The scan queues core.variants for every live image that lacks a variant; a flush row (a CLI write) queues a scan.
func TestScanEnqueuesMissing(t *testing.T) {
	a := newPresetApp(t)
	ctx := context.Background()
	s, _ := a.sites.ByHost(ctx, "a.localhost")
	first := uploadPNG(t, a, s.ID, 800, 500) // no event: a CLI import of an older build
	built := uploadPNG(t, a, s.ID, 700, 500)
	if err := a.media.BuildVariants(ctx, s.ID, built.PID, a.buildPresets(ctx, s.ID)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := a.scanVariants(ctx, jobs.Job{}); err != nil {
			t.Fatal(err)
		}
	}
	rs := jobRows(t, a, jobVariants)
	if len(rs) != 1 || rs[0].Dedupe != first.PID || rs[0].SiteID != s.ID {
		t.Fatalf("variants rows = %+v, want one for %s", rs, first.PID)
	}

	if err := a.changes.Append(ctx, changes.KindFlush, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.applyChanges(ctx); err != nil {
		t.Fatal(err)
	}
	rs = jobRows(t, a, jobVariantsScan)
	if len(rs) != 1 || rs[0].Dedupe != "scan" || rs[0].Status != jobs.StatusQueued {
		t.Errorf("scan rows = %+v, want one queued", rs)
	}
}

// A theme switch queues a variant scan: the new theme's presets get their variants in the background.
func TestThemeSwitchEnqueuesScan(t *testing.T) {
	a := newPresetApp(t)
	ctx := context.Background()
	s, _ := a.sites.ByHost(ctx, "a.localhost")
	a.events.Publish(ctx, events.Event{Name: events.ThemeSwitched, SiteID: s.ID})
	rs := jobRows(t, a, jobVariantsScan)
	if len(rs) != 1 || rs[0].Dedupe != scanKey || rs[0].Status != jobs.StatusQueued {
		t.Errorf("scan rows = %+v, want one queued", rs)
	}
}

// With storage s3 core.storage_deletes empties the queue of bucket deletes and fails while the bucket keeps refusing;
// with storage local it leaves both alone.
func TestStorageDeletesJob(t *testing.T) {
	quietLogs(t)
	ctx := context.Background()
	var refuse atomic.Bool
	var deleted atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/files/openholm/1/old" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		if refuse.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		deleted.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	storageApp := func(kind string) *App {
		cfg := themeCfg(t)
		cfg.Storage = kind
		cfg.S3 = config.S3Config{Endpoint: srv.URL, Bucket: "files", Region: "auto", AccessKey: "AK", SecretKey: "SK", Prefix: "openholm/", PathStyle: true}
		a, err := New(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { a.Close() })
		if err := a.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := a.db.Exec(`INSERT INTO core_storage_deletes (object_key, queued_at) VALUES ('1/old', 'x')`); err != nil {
			t.Fatal(err)
		}
		return a
	}
	left := func(a *App) (n int) {
		if err := a.db.QueryRow(`SELECT count(*) FROM core_storage_deletes`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	a := storageApp("s3")
	list, err := a.jobs.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list, func(j jobs.Info) bool { return j.Name == "core.storage_deletes" && j.Schedule == "every 15m" }) {
		t.Errorf("no core.storage_deletes every 15m in %+v", list)
	}
	refuse.Store(true)
	if err := a.storageDeletesJob(ctx, jobs.Job{}); err == nil || !strings.Contains(err.Error(), "from the bucket: 1: ") || !strings.Contains(err.Error(), "Access Denied") || left(a) != 1 {
		t.Errorf("refused: err %v, %d left, want the count, the bucket's reason and the key kept", err, left(a))
	}
	refuse.Store(false)
	if err := a.storageDeletesJob(ctx, jobs.Job{}); err != nil || left(a) != 0 || deleted.Load() != 1 {
		t.Errorf("err %v, %d left, %d deleted", err, left(a), deleted.Load())
	}

	if dbtest.Postgres() {
		return // Postgres refuses local storage
	}
	a = storageApp("local")
	if err := a.storageDeletesJob(ctx, jobs.Job{}); err != nil || left(a) != 1 || deleted.Load() != 1 {
		t.Errorf("local: err %v, %d left, %d deleted", err, left(a), deleted.Load())
	}
}

// A change that queued bucket deletes gets them run soon, not at the next slot; several in a row get one run.
func TestQueuedDeletesRunSoon(t *testing.T) {
	quietLogs(t)
	ctx := context.Background()
	var deleted atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			io.Copy(io.Discard, r.Body)
			w.Header().Set("ETag", `"x"`)
		case http.MethodDelete:
			deleted.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	cfg := themeCfg(t)
	cfg.Storage = "s3"
	cfg.S3 = config.S3Config{Endpoint: srv.URL, Bucket: "files", Region: "auto", AccessKey: "AK", SecretKey: "SK", Prefix: "openholm/", PathStyle: true}
	a, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := createSite(t, a, "one.localhost", "t")
	a.deletesDelay = 100 * time.Millisecond
	stop := a.runBackground(ctx)
	defer stop()
	// The bytes of a refused duplicate are queued: one request stored them, one deletes them.
	for i := range 4 {
		it := media.Item{SiteID: s.ID, Kind: media.KindPDF, MIME: "application/pdf", Name: "a.pdf", Size: 1, SHA256: "abc"}
		if err := a.media.Create(ctx, &it, strings.NewReader("x")); (i == 0) != (err == nil) {
			t.Fatalf("create %d: %v", i, err)
		}
	}
	waitFor(t, "the deletes", func() bool { return deleted.Load() == 3 })
	var runs int
	waitFor(t, "the run to end", func() bool {
		if err := a.db.QueryRow(`SELECT count(*) FROM core_jobs WHERE name = ? AND status = 'done'`, jobStorageDeletes).Scan(&runs); err != nil {
			t.Fatal(err)
		}
		return runs > 0
	})
	if runs != 1 {
		t.Errorf("%d runs, want 1", runs)
	}
}

// A scheduled run that fails on its last attempt fails its row, so it does not wait as queued with no job behind it;
// an earlier attempt, or a run the server's stop cut short, leaves the row for the retry.
func TestScheduledJobLastAttemptFails(t *testing.T) {
	a, _, s := newIndexApp(t)
	ctx := context.Background()
	row, err := a.schedules.Set(ctx, a.db, s.ID, "pages.page", "e1", schedule.ActionPublish, a.now().UTC().Add(-time.Minute).Truncate(time.Minute), 1)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(fmt.Sprintf(`{"id":%d}`, row.ID))
	// An expired deadline makes the run fail the way a timed-out one does; a cancelled ctx is the server stopping.
	expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	stopped, stop := context.WithCancel(ctx)
	stop()
	for _, c := range []struct {
		ctx     context.Context
		attempt int
	}{{expired, jobs.MaxAttempts() - 1}, {stopped, jobs.MaxAttempts()}} {
		if err := a.scheduledPublishJob(c.ctx, jobs.Job{Name: adminapi.JobScheduledPublish, SiteID: s.ID, Payload: payload, Attempt: c.attempt}); err == nil {
			t.Fatalf("attempt %d: run = nil, want the error", c.attempt)
		}
		if got, _ := a.schedules.Get(ctx, row.ID); got.Failed {
			t.Fatalf("attempt %d: row = %+v, want queued", c.attempt, got)
		}
	}
	if err := a.scheduledPublishJob(expired, jobs.Job{Name: adminapi.JobScheduledPublish, SiteID: s.ID, Payload: payload, Attempt: jobs.MaxAttempts()}); err == nil {
		t.Fatal("last attempt: run = nil, want the error")
	}
	got, err := a.schedules.Get(ctx, row.ID)
	if err != nil || !got.Failed || !strings.HasPrefix(got.Error, "could not run: ") {
		t.Fatalf("row after the last attempt = %+v, %v", got, err)
	}
}

// The server's start queues again the run of a queued schedule that has none (lost to a job that ran out of retries,
// or to a version without schedules).
func TestRunBackgroundHealsSchedules(t *testing.T) {
	a, _, s := newIndexApp(t)
	ctx := context.Background()
	at := a.now().UTC().Add(time.Hour).Truncate(time.Minute)
	row, err := a.schedules.Set(ctx, a.db, s.ID, "pages.page", "e1", schedule.ActionPublish, at, 1)
	if err != nil {
		t.Fatal(err)
	}
	a.runBackground(ctx)()
	var got []jobRow
	for _, j := range jobRows(t, a, adminapi.JobScheduledPublish) {
		if j.Status == "queued" {
			got = append(got, j)
		}
	}
	if len(got) != 1 || got[0].Dedupe != "schedule:"+strconv.FormatInt(row.ID, 10) || got[0].RunAt != at.Format("2006-01-02T15:04:05Z") {
		t.Fatalf("runs = %+v, want one at %s", got, at)
	}
}

// The job core.throttle_prune forgets the throttles' old failures every 15 minutes (a row outlives its
// window by at most that, so the daily backup holds only the last minutes).
func TestThrottlePruneJob(t *testing.T) {
	a, _, _ := newApp(t)
	list, err := a.jobs.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range list {
		if j.Name == "core.throttle_prune" {
			if j.Schedule != "every 15m" || j.Module != "core" {
				t.Errorf("job = %+v, want core, every 15m", j)
			}
			return
		}
	}
	t.Fatal("no job core.throttle_prune")
}
