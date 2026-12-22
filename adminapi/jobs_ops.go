package adminapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/jobs"
	"openholm.com/core/version"
)

// Jobs is what the jobs screen reads and does (*jobs.Runner).
type Jobs interface {
	List(ctx context.Context) ([]jobs.Info, error)
	Runs(ctx context.Context, name string, limit int) ([]jobs.Run, error)
	RunNow(ctx context.Context, name string) error
	Retry(ctx context.Context, id int64) error
}

// JobOut is a job definition with its latest run.
type JobOut struct {
	Name         string `json:"name" doc:"<module>.<job>"`
	Module       string `json:"module"`
	Schedule     string `json:"schedule" doc:"\"every 15m\" or \"daily HH:MM\" (UTC); empty for a queued job"`
	LastRun      string `json:"lastRun,omitempty" doc:"When the latest run started, UTC, 2006-01-02T15:04:05Z; absent when none has"`
	LastStatus   string `json:"lastStatus,omitempty" enum:"queued,running,done,failed,skipped" doc:"The latest run's status; queued: it failed and waits for a retry; absent without a run"`
	LastDuration *int64 `json:"lastDuration,omitempty" doc:"Milliseconds the latest run took; absent while it runs or without one"`
	LastError    string `json:"lastError,omitempty" doc:"The latest run's error"`
	Waiting      int    `json:"waiting" doc:"Runs queued, retries included"`
	Failed       int    `json:"failed" doc:"Runs that failed for good; for a scheduled job only those after its last done run"`
}

// JobRunOut is one run of a job.
type JobRunOut struct {
	ID         int64  `json:"id"`
	Site       int64  `json:"site" doc:"The site it ran for; 0 for the installation"`
	Status     string `json:"status" enum:"queued,running,done,failed,skipped" doc:"queued with attempts: waits for a retry"`
	RunAt      string `json:"runAt" doc:"When it is or was due, UTC"`
	StartedAt  string `json:"startedAt,omitempty" doc:"UTC; absent when it has not started"`
	FinishedAt string `json:"finishedAt,omitempty" doc:"UTC; absent while it runs or waits"`
	Error      string `json:"error,omitempty"`
	Attempts   int    `json:"attempts"`
}

// ReleaseOut is what the installation runs.
type ReleaseOut struct {
	Release   string `json:"release" doc:"The release of the build, OPENHOLM_RELEASE; empty when unknown"`
	Version   string `json:"version" doc:"The version of the core"`
	StartedAt string `json:"startedAt,omitempty" doc:"UTC, the earliest start of the release's live copies; absent when unknown"`
}

type releaseOut struct{ Body ReleaseOut }

type jobsOut struct{ Body []JobOut }

type jobRunsIn struct {
	Name  string `path:"name"`
	Limit int    `query:"limit" default:"20" minimum:"1" maximum:"100" doc:"Runs to give, newest first"`
}

type jobRunsOut struct{ Body []JobRunOut }

type jobNameIn struct {
	Name string `path:"name"`
}

type jobItemIn struct {
	ID int64 `path:"id"`
}

func stampOf(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(timeLayout)
}

func jobRunOut(r jobs.Run) JobRunOut {
	return JobRunOut{ID: r.ID, Site: r.SiteID, Status: r.Status, RunAt: stampOf(r.RunAt), StartedAt: stampOf(r.StartedAt),
		FinishedAt: stampOf(r.FinishedAt), Error: r.Error, Attempts: r.Attempts}
}

func registerJobsOps(api huma.API, d Deps) {
	// Jobs are installation-level work, every site's runs together: owners only, not a site permission.
	access := Access{Owner: true}
	tags := []string{"jobs"}
	noJob := func() error { return problem(http.StatusNotFound, "not_found", "no such job") }

	Register(api, access, huma.Operation{
		OperationID: "jobs-list", Method: http.MethodGet, Path: "/jobs", Tags: tags,
		Summary: "The background jobs of the installation by name, with their latest run and their waiting and failed runs",
	}, func(ctx context.Context, _ *struct{}) (*jobsOut, error) {
		out := []JobOut{}
		if d.Jobs == nil {
			return &jobsOut{Body: out}, nil
		}
		list, err := d.Jobs.List(ctx)
		if err != nil {
			return nil, fail(ctx, "jobs", err)
		}
		for _, j := range list {
			o := JobOut{Name: j.Name, Module: j.Module, Schedule: j.Schedule, Waiting: j.Waiting, Failed: j.Failed}
			if l := j.Last; l != nil {
				o.LastRun, o.LastStatus, o.LastError = stampOf(l.StartedAt), l.Status, l.Error
				if l.Status != jobs.StatusRunning && !l.FinishedAt.IsZero() {
					ms := l.FinishedAt.Sub(l.StartedAt).Milliseconds()
					o.LastDuration = &ms
				}
			}
			out = append(out, o)
		}
		return &jobsOut{Body: out}, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "release-get", Method: http.MethodGet, Path: "/release", Tags: tags,
		Summary: "The release the installation runs and since when, to tell the job runs before it from those after",
	}, func(ctx context.Context, _ *struct{}) (*releaseOut, error) {
		out := ReleaseOut{Version: version.Version}
		if d.Running != nil {
			release, since, err := d.Running(ctx)
			if err != nil {
				return nil, fail(ctx, "release", err)
			}
			out.Release, out.StartedAt = release, stampOf(since)
		}
		return &releaseOut{Body: out}, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "job-runs", Method: http.MethodGet, Path: "/jobs/{name}/runs", Tags: tags,
		Summary: "A job's latest runs, newest first: the ones that started and the retried ones, not those waiting for their first run",
	}, func(ctx context.Context, in *jobRunsIn) (*jobRunsOut, error) {
		if d.Jobs == nil {
			return nil, noJob()
		}
		runs, err := d.Jobs.Runs(ctx, in.Name, in.Limit)
		if errors.Is(err, jobs.ErrUnknown) {
			return nil, noJob()
		}
		if err != nil {
			return nil, fail(ctx, "job runs", err)
		}
		out := make([]JobRunOut, len(runs))
		for i, r := range runs {
			out[i] = jobRunOut(r)
		}
		return &jobRunsOut{Body: out}, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "job-run", Method: http.MethodPost, Path: "/jobs/{name}/run", Tags: tags,
		Summary: "Run a scheduled job now; the run after it keeps the schedule. " +
			"409 not_scheduled for a queued job, 409 running while it runs and no run waits",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *jobNameIn) (*struct{}, error) {
		if d.Jobs == nil {
			return nil, noJob()
		}
		switch err := d.Jobs.RunNow(ctx, in.Name); {
		case errors.Is(err, jobs.ErrUnknown):
			return nil, noJob()
		case errors.Is(err, jobs.ErrNotScheduled):
			return nil, problem(http.StatusConflict, "not_scheduled", "a queued job runs when something needs it")
		case errors.Is(err, jobs.ErrUploadGone):
			return nil, problem(http.StatusConflict, "upload_gone", "this run's upload is gone; upload again")
		case errors.Is(err, jobs.ErrRunning):
			return nil, problem(http.StatusConflict, "running", "the job is running")
		case err != nil:
			return nil, fail(ctx, "run job", err)
		}
		return nil, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "job-retry", Method: http.MethodPost, Path: "/jobs/items/{id}/retry", Tags: tags,
		Summary: "Queue a failed run again with its attempts reset. 409 not_failed for a run that has not failed (skipped " +
			"ones included), 409 duplicate when the same work waits already, 409 not_defined when its job left the build, " +
			"409 upload_gone when the copy of Openholm that held its upload stopped (upload again)",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *jobItemIn) (*struct{}, error) {
		if d.Jobs == nil {
			return nil, problem(http.StatusNotFound, "not_found", "no such run")
		}
		switch err := d.Jobs.Retry(ctx, in.ID); {
		case errors.Is(err, jobs.ErrNotFound):
			return nil, problem(http.StatusNotFound, "not_found", "no such run")
		case errors.Is(err, jobs.ErrNotFailed):
			return nil, problem(http.StatusConflict, "not_failed", "the run has not failed")
		case errors.Is(err, jobs.ErrDuplicate):
			return nil, problem(http.StatusConflict, "duplicate", "the same work waits already")
		case errors.Is(err, jobs.ErrUnknown):
			return nil, problem(http.StatusConflict, "not_defined", "the job is not defined in this build")
		case errors.Is(err, jobs.ErrUploadGone):
			return nil, problem(http.StatusConflict, "upload_gone", "this run's upload is gone; upload again")
		case errors.Is(err, jobs.ErrRunning):
			return nil, problem(http.StatusConflict, "running", "the job is running")
		case err != nil:
			return nil, fail(ctx, "retry job", err)
		}
		return nil, nil
	})
}
