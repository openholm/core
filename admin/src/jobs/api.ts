import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { ApiError, expectOk, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { t, tOr } from "../i18n/t";

export type Job = components["schemas"]["JobOut"];
export type JobRun = components["schemas"]["JobRunOut"];
export type JobState = NonNullable<Job["lastStatus"]>;

const jobsKey = ["jobs"] as const;
const runsKey = (name: string) => ["jobs", name, "runs"] as const;

// Runs the drawer lists.
const RUNS = 20;

export function useJobs() {
  return useQuery({ queryKey: jobsKey, queryFn: async () => unwrap(await api.GET("/jobs")) ?? [] });
}

export function useJobRuns(name: string) {
  return useQuery({
    queryKey: runsKey(name),
    queryFn: async () => unwrap(await api.GET("/jobs/{name}/runs", { params: { path: { name }, query: { limit: RUNS } } })) ?? [],
  });
}

// Run now and Retry: the call, then the list and the drawer read again.
export function useJobActions() {
  const client = useQueryClient();
  const refresh = () => client.invalidateQueries({ queryKey: jobsKey });
  return {
    async runNow(name: string) {
      try {
        expectOk(await api.POST("/jobs/{name}/run", { params: { path: { name } } }));
      } finally {
        void refresh();
      }
    },
    async retry(id: number) {
      try {
        expectOk(await api.POST("/jobs/items/{id}/retry", { params: { path: { id } } }));
      } finally {
        void refresh();
      }
    },
  };
}

// A job's name for people: the core's "jobs.name.<name>", else its module's "<module>.job.<job>" for "<module>.<job>".
export function jobLabel(name: string): string {
  const dot = name.indexOf(".");
  const own = dot > 0 ? `${name.slice(0, dot)}.job.${name.slice(dot + 1)}` : "";
  return tOr(`jobs.name.${name}`, tOr(own, name));
}

// What the schedule column says: the schedule (daily times are UTC) or, for a queued job, its queue.
export function scheduleText(job: Job): string {
  if (job.schedule === "") return t("jobs.queue", { n: job.waiting });
  return job.schedule.startsWith("daily ") ? t("jobs.utc", { schedule: job.schedule }) : job.schedule;
}

// The table's few words of an error ("✕ timeout"): its first line, cut at 40 characters.
export function shortError(text: string): string {
  const line = text.split("\n", 1)[0]!;
  return line.length > 40 ? `${line.slice(0, 40).trimEnd()}…` : line;
}

// "<1 s", "2 s", "4 min", "2 h".
export function durationText(ms: number): string {
  if (ms < 1000) return t("jobs.dur.lt1s");
  if (ms < 60_000) return t("jobs.dur.s", { n: Math.round(ms / 1000) });
  if (ms < 3_600_000) return t("jobs.dur.min", { n: Math.round(ms / 60_000) });
  return t("jobs.dur.h", { n: Math.round(ms / 3_600_000) });
}

// How long a run took; undefined while it runs or before it started.
export function runDuration(run: JobRun): number | undefined {
  if (!run.startedAt || !run.finishedAt || run.status === "running") return undefined;
  return Date.parse(run.finishedAt) - Date.parse(run.startedAt);
}

// The words for a refused Run now or Retry.
export function actionError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case "running":
        return t("jobs.err.running");
      case "duplicate":
        return t("jobs.err.duplicate");
      case "not_failed":
        return t("jobs.err.notFailed");
      case "not_defined":
        return t("jobs.err.notDefined");
      case "upload_gone":
        return t("jobs.err.uploadGone");
    }
    if (err.status === 403) return t("problem.forbidden");
  }
  return t("problem.generic");
}
