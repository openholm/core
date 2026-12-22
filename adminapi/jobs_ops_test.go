package adminapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"openholm.com/core/jobs"
	"openholm.com/core/version"
)

// lateJobs lets a test build the runner over the env's DB after the env is built.
type lateJobs struct{ *jobs.Runner }

// jobsEnv is an env whose API has a runner with a scheduled backup and a queued variants job (not running).
func jobsEnv(t *testing.T, now time.Time) (*env, *jobs.Runner) {
	t.Helper()
	lj := &lateJobs{}
	e := newEnvWith(t, "admin.example", testPerms, func(d *Deps) { d.Jobs = lj })
	r := jobs.NewRunner(e.db, func() time.Time { return now })
	noop := func(context.Context, jobs.Job) error { return nil }
	for _, d := range []jobs.Def{
		{Name: "core.backup", Module: "core", Schedule: "daily 03:30", Run: noop},
		{Name: "core.variants", Module: "core", Run: noop},
	} {
		if err := r.Define(d); err != nil {
			t.Fatal(err)
		}
	}
	lj.Runner = r
	return e, r
}

// jobRow inserts a row of core_jobs and returns its id.
func (e *env) jobRow(name, status string, site int64, attempts int, runAt string, started, finished, lastErr any) int64 {
	e.t.Helper()
	var id int64
	err := e.db.QueryRow(`INSERT INTO core_jobs (name, site_id, status, attempts, run_at, started_at, finished_at, last_error,
		created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, name, site, status, attempts, runAt, started, finished, lastErr, runAt).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

type jobOut struct {
	Name, Module, Schedule string
	LastRun                string `json:"lastRun"`
	LastStatus             string `json:"lastStatus"`
	LastDuration           *int64 `json:"lastDuration"`
	LastError              string `json:"lastError"`
	Waiting, Failed        int
}

type jobRunRec struct {
	ID, Site                     int64
	Status                       string
	RunAt, StartedAt, FinishedAt string
	Error                        string
	Attempts                     int
}

func TestJobsListAndRunNow(t *testing.T) {
	now := time.Date(2026, 11, 20, 14, 12, 0, 0, time.UTC)
	e, _ := jobsEnv(t, now)
	e.user("owner@site.test", true)
	s := e.site("one.localhost")
	c := e.signIn("owner@site.test", goodPw)

	e.jobRow("core.backup", jobs.StatusDone, 0, 1, "2026-11-20T03:30:00Z", "2026-11-20T03:30:00Z", "2026-11-20T03:30:02Z", nil)
	next := e.jobRow("core.backup", jobs.StatusQueued, 0, 0, "2026-11-21T03:30:00Z", nil, nil, nil)
	if _, err := e.db.Exec(`UPDATE core_jobs SET dedupe = 'schedule' WHERE id = ?`, next); err != nil { // as the runner writes it
		t.Fatal(err)
	}
	failed := e.jobRow("core.variants", jobs.StatusFailed, s.ID, 6, "2026-11-20T13:00:00Z", "2026-11-20T13:00:00Z",
		"2026-11-20T13:00:01Z", "decode: bad header")
	e.jobRow("core.variants", jobs.StatusQueued, s.ID, 0, "2026-11-20T14:00:00Z", nil, nil, nil)
	e.jobRow("core.variants", jobs.StatusQueued, s.ID, 0, "2026-11-20T14:01:00Z", nil, nil, nil)

	rec := e.do("GET", "/jobs", nil, withCookie(c))
	if rec.Code != 200 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	var list []jobOut
	decode(t, rec, &list)
	byName := map[string]jobOut{}
	var names []string
	for _, j := range list {
		byName[j.Name] = j
		names = append(names, j.Name)
	}
	if fmt.Sprint(names) != "[core.backup core.jobs_cleanup core.variants]" {
		t.Fatalf("jobs = %v", names)
	}
	if b := byName["core.backup"]; b.Module != "core" || b.Schedule != "daily 03:30" || b.LastRun != "2026-11-20T03:30:00Z" ||
		b.LastStatus != "done" || b.LastDuration == nil || *b.LastDuration != 2000 || b.Waiting != 1 || b.Failed != 0 {
		t.Errorf("backup = %+v", b)
	}
	if v := byName["core.variants"]; v.Schedule != "" || v.LastStatus != "failed" || v.LastError != "decode: bad header" ||
		v.Waiting != 2 || v.Failed != 1 {
		t.Errorf("variants = %+v", v)
	}
	if cl := byName["core.jobs_cleanup"]; cl.LastRun != "" || cl.LastStatus != "" || cl.LastDuration != nil {
		t.Errorf("cleanup without runs = %+v", cl)
	}

	// Run now pulls the scheduled run forward; a queued-only job has nothing to run now.
	if rec := e.do("POST", "/jobs/core.backup/run", nil, withCookie(c)); rec.Code != 204 {
		t.Fatalf("run now = %d %s", rec.Code, rec.Body)
	}
	var runAt string
	if err := e.db.QueryRow(`SELECT run_at FROM core_jobs WHERE name = 'core.backup' AND status = 'queued'`).Scan(&runAt); err != nil ||
		runAt != "2026-11-20T14:12:00Z" {
		t.Errorf("backup run_at = %q, %v; want now", runAt, err)
	}
	wantProblem(t, e.do("POST", "/jobs/core.variants/run", nil, withCookie(c)), 409, "not_scheduled")
	wantProblem(t, e.do("POST", "/jobs/core.nope/run", nil, withCookie(c)), 404, "not_found")

	// The drawer: runs newest first, the failed one with its error, retried once.
	rec = e.do("GET", "/jobs/core.variants/runs?limit=20", nil, withCookie(c))
	if rec.Code != 200 {
		t.Fatalf("runs = %d %s", rec.Code, rec.Body)
	}
	var runs []jobRunRec
	decode(t, rec, &runs)
	if len(runs) != 1 || runs[0].ID != failed || runs[0].Site != s.ID || runs[0].Status != "failed" || runs[0].Attempts != 6 ||
		runs[0].Error != "decode: bad header" || runs[0].StartedAt != "2026-11-20T13:00:00Z" || runs[0].FinishedAt != "2026-11-20T13:00:01Z" {
		t.Fatalf("runs = %+v", runs)
	}
	wantProblem(t, e.do("GET", "/jobs/core.nope/runs", nil, withCookie(c)), 404, "not_found")
	wantProblem(t, e.do("GET", "/jobs/core.variants/runs?limit=500", nil, withCookie(c)), 400, "validation")

	path := fmt.Sprintf("/jobs/items/%d/retry", failed)
	if rec := e.do("POST", path, nil, withCookie(c)); rec.Code != 204 {
		t.Fatalf("retry = %d %s", rec.Code, rec.Body)
	}
	var status string
	if err := e.db.QueryRow(`SELECT status FROM core_jobs WHERE id = ?`, failed).Scan(&status); err != nil || status != "queued" {
		t.Errorf("retried row = %q, %v", status, err)
	}
	wantProblem(t, e.do("POST", path, nil, withCookie(c)), 409, "not_failed")
	wantProblem(t, e.do("POST", "/jobs/items/9999/retry", nil, withCookie(c)), 404, "not_found")
}

// Jobs are installation-level work: owners only. A site admin, who holds every site permission, reaches no
// operation and has no menu item.
func TestJobsOwnerOnly(t *testing.T) {
	e, _ := jobsEnv(t, time.Date(2026, 11, 20, 14, 12, 0, 0, time.UTC))
	s1 := e.site("one.localhost")
	adm, ed := e.user("adm@site.test", false), e.user("ed@site.test", false)
	e.user("owner@site.test", true)
	e.grant(adm, s1, "admin")
	e.grant(ed, s1, "editor")
	failed := e.jobRow("core.variants", jobs.StatusFailed, s1.ID, 6, "2026-11-20T13:00:00Z", "2026-11-20T13:00:00Z",
		"2026-11-20T13:00:01Z", "boom")
	cAdm, cEd, cOwner := e.signIn("adm@site.test", goodPw), e.signIn("ed@site.test", goodPw), e.signIn("owner@site.test", goodPw)

	calls := []struct{ method, path string }{
		{"GET", "/jobs"}, {"GET", "/jobs/core.variants/runs"}, {"POST", "/jobs/core.backup/run"},
		{"POST", fmt.Sprintf("/jobs/items/%d/retry", failed)},
	}
	for _, call := range calls {
		wantProblem(t, e.do(call.method, call.path, nil), 401, "unauthenticated")
		wantProblem(t, e.do(call.method, call.path, nil, withCookie(cAdm)), 403, "forbidden")
		wantProblem(t, e.do(call.method, call.path, nil, withCookie(cEd)), 403, "forbidden")
	}
	for _, call := range calls {
		if rec := e.do(call.method, call.path, nil, withCookie(cOwner)); rec.Code >= 300 {
			t.Errorf("owner %s %s = %d %s", call.method, call.path, rec.Code, rec.Body)
		}
	}

	cookies := map[string]*http.Cookie{"admin": cAdm, "ed": cEd, "owner": cOwner}
	for who, want := range map[string]bool{"admin": false, "ed": false, "owner": true} {
		rec := e.do("GET", fmt.Sprintf("/sites/%d/manifest", s1.ID), nil, withCookie(cookies[who]))
		if rec.Code != 200 {
			t.Fatalf("manifest for %s = %d %s", who, rec.Code, rec.Body)
		}
		var m manifestOut
		decode(t, rec, &m)
		got := false
		for _, sec := range m.Sections {
			for _, it := range sec.Items {
				if it.ID == "jobs" {
					got = sec.ID == "workspace" && it.Route == "/settings/jobs" && it.Label == "Background jobs"
				}
			}
		}
		if got != want {
			t.Errorf("%s: jobs item = %v, want %v (items %s)", who, got, want, m.items())
		}
	}
}

// The jobs screen says since when the running release runs, to tell its runs from those before it.
func TestReleaseGet(t *testing.T) {
	running := func(context.Context) (string, time.Time, error) {
		return "abc1234", time.Date(2026, 12, 22, 11, 16, 0, 0, time.UTC), nil
	}
	e := newEnvWith(t, "admin.example", testPerms, func(d *Deps) { d.Running = running })
	e.user("owner@site.test", true)
	e.user("someone@site.test", false)
	rec := e.do("GET", "/release", nil, withCookie(e.signIn("owner@site.test", goodPw)))
	if rec.Code != 200 {
		t.Fatalf("release = %d %s", rec.Code, rec.Body)
	}
	var got struct{ Release, Version, StartedAt string }
	decode(t, rec, &got)
	if got.Release != "abc1234" || got.Version != version.Version || got.StartedAt != "2026-12-22T11:16:00Z" {
		t.Errorf("release = %+v", got)
	}
	wantProblem(t, e.do("GET", "/release", nil, withCookie(e.signIn("someone@site.test", goodPw))), 403, "forbidden")
}
