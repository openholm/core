import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { ApiError, expectOk, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { formatTime } from "../content/format";
import { t, tOr } from "../i18n/t";

export type Job = components["schemas"]["JobOut"];
export type JobRun = components["schemas"]["JobRunOut"];
export type JobState = NonNullable<Job["lastStatus"]>;

const jobsKey = ["jobs"] as const;
const runsKey = (name: string) => ["jobs", name, "runs"] as const;

// Runs the drawer lists.
const RUNS = 20;

// The list is read again this often, which also keeps the ages of the runs right.
const EVERY = 60_000;

export function useJobs() {
  return useQuery({ queryKey: jobsKey, queryFn: async () => unwrap(await api.GET("/jobs")) ?? [], refetchInterval: EVERY });
}

// The running release and since when it runs; the screen does without it when it cannot be read.
export function useRelease() {
  return useQuery({ queryKey: ["release"], queryFn: async () => unwrap(await api.GET("/release")), refetchInterval: EVERY });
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

// A schedule as people read it: a daily time, UTC in the API, in the browser's zone at the next run after now.
export function scheduleLocal(schedule: string, now: Date): string {
  const m = /^daily (\d{2}):(\d{2})$/.exec(schedule);
  if (!m) return schedule;
  const next = new Date(now);
  next.setUTCHours(Number(m[1]), Number(m[2]), 0, 0);
  if (next <= now) next.setUTCDate(next.getUTCDate() + 1);
  return t("jobs.daily", { time: formatTime(next) });
}

// What the schedule column says: the schedule or, for a queued job, its queue.
export function scheduleText(job: Job): string {
  return job.schedule === "" ? t("jobs.queue", { n: job.waiting }) : scheduleLocal(job.schedule, new Date());
}

// The tooltip of a daily schedule: its time in UTC, as the job defines it.
export function scheduleTitle(job: Job): string | undefined {
  return job.schedule.startsWith("daily ") ? t("jobs.utc", { schedule: job.schedule }) : undefined;
}

// "just now", "12 min ago", "2 h ago", "3 d ago".
export function ageText(iso: string, now: number): string {
  const min = Math.floor((now - Date.parse(iso)) / 60_000);
  if (min < 1) return t("jobs.age.now");
  if (min < 60) return t("jobs.age.min", { n: min });
  if (min < 24 * 60) return t("jobs.age.h", { n: Math.floor(min / 60) });
  return t("jobs.age.d", { n: Math.floor(min / (24 * 60)) });
}

// Whether a run started before the running release did; false when that is unknown.
export function beforeRestart(startedAt: string | undefined, since: string | undefined): boolean {
  return !!startedAt && !!since && Date.parse(startedAt) < Date.parse(since);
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
