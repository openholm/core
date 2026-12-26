import { Play, Timer } from "lucide-react";
import { useEffect, useState } from "react";
import { ApiError } from "../api/errors";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { PageHead } from "../settings/PageHead";
import { Button, EmptyState, InlineAlert, Table, useToast } from "../ui";
import type { MenuItem, TableColumn } from "../ui";
import type { Job } from "./api";
import {
  actionError,
  ageText,
  beforeRestart,
  durationText,
  jobLabel,
  scheduleText,
  scheduleTitle,
  shortError,
  useJobActions,
  useJobs,
  useRelease,
} from "./api";
import { JobDrawer } from "./JobDrawer";
import { JobStatus } from "./JobStatus";
import styles from "./jobs.module.css";

// The time, moved on once a minute: the ages of the runs stay right while nothing is read.
function useMinute(): number {
  const [now, setNow] = useState(0);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 60_000);
    return () => clearInterval(timer);
  }, []);
  return now;
}

// /settings/jobs: the installation's background jobs in a table, with their schedule and latest run. Run now for
// scheduled jobs; a row opens a drawer with its recent runs and Retry on the failed runs of queued jobs. Owners only:
// the manifest lists the item for them.
export function Jobs() {
  const jobs = useJobs();
  const now = Math.max(useMinute(), jobs.dataUpdatedAt);
  const release = useRelease().data;
  const since = release?.startedAt;
  const actions = useJobActions();
  const toast = useToast();
  const [open, setOpen] = useState<string | null>(null);
  const list = jobs.data ?? [];
  const openJob = list.find((j) => j.name === open);

  async function runNow(job: Job) {
    try {
      await actions.runNow(job.name);
      toast.push({ tone: "success", message: t("jobs.runQueued", { job: jobLabel(job.name) }) });
    } catch (err) {
      toast.push({ tone: "error", message: actionError(err) });
    }
  }

  const columns: TableColumn<Job>[] = [
    {
      key: "name",
      header: t("jobs.col.name"),
      render: (j) => (
        <div className={styles.nameCell}>
          <button type="button" className={styles.link} onClick={() => setOpen(j.name)}>
            {jobLabel(j.name)}
          </button>
          {jobLabel(j.name) !== j.name && <span className={styles.id}>{j.name}</span>}
        </div>
      ),
    },
    { key: "module", header: t("jobs.col.module"), width: "120px", render: (j) => <span className={styles.nowrap}>{j.module}</span> },
    {
      key: "schedule",
      header: t("jobs.col.schedule"),
      width: "160px",
      render: (j) => (
        <span className={`${j.schedule === "" ? styles.queue : styles.mono} ${styles.nowrap}`} title={scheduleTitle(j)}>
          {scheduleText(j)}
        </span>
      ),
    },
    {
      key: "last",
      header: t("jobs.col.lastRun"),
      width: "190px",
      render: (j) =>
        j.lastRun ? (
          <div className={styles.nameCell}>
            <span className={`${styles.mono} ${styles.nowrap}`}>{formatDateTime(j.lastRun)}</span>
            <span className={`${styles.muted} ${styles.nowrap}`}>
              {[ageText(j.lastRun, now), beforeRestart(j.lastRun, since) ? t("jobs.beforeRestart") : ""].filter(Boolean).join(" · ")}
            </span>
          </div>
        ) : (
          <span className={styles.muted}>{t("jobs.never")}</span>
        ),
    },
    {
      key: "status",
      header: t("jobs.col.status"),
      width: "200px",
      render: (j) => (
        <span className={styles.statusCell}>
          {j.lastStatus && <JobStatus status={j.lastStatus} retry />}
          {j.lastStatus === "failed" && j.lastError && (
            <span className={styles.why} title={j.lastError}>
              {shortError(j.lastError)}
            </span>
          )}
          {j.lastDuration !== undefined && <span className={styles.muted}>{durationText(j.lastDuration)}</span>}
          {j.failed > 0 && j.lastStatus !== "failed" && <span className={styles.failedCount}>{t("jobs.failedCount", { n: j.failed })}</span>}
        </span>
      ),
    },
  ];

  const rowActions = (j: Job): MenuItem[] =>
    j.schedule === "" ? [] : [{ id: "run", label: t("jobs.runNow"), icon: <Play size={16} />, onSelect: () => void runNow(j) }];

  return (
    <div className={styles.page}>
      <PageHead crumb={t("jobs.crumb")} title={t("jobs.title")} />
      <p className={styles.intro}>{t("jobs.intro")}</p>
      {release?.startedAt && (
        <p className={styles.intro}>
          {t("jobs.runningSince", { time: formatDateTime(release.startedAt), release: release.release, version: release.version })}
        </p>
      )}
      {jobs.isError ? (
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void jobs.refetch()}>{t("common.retry")}</Button>}>
          {jobs.error instanceof ApiError && jobs.error.status === 403 ? t("problem.forbidden") : t("jobs.loadFailed")}
        </InlineAlert>
      ) : (
        <Table
          label={t("jobs.title")}
          columns={columns}
          rows={list}
          getKey={(j) => j.name}
          rowActions={rowActions}
          rowLabel={(j) => jobLabel(j.name)}
          loading={jobs.isPending}
          empty={<EmptyState icon={<Timer size={24} />} title={t("jobs.empty")} />}
        />
      )}
      {openJob && <JobDrawer key={openJob.name} job={openJob} since={since} onRunNow={() => void runNow(openJob)} onClose={() => setOpen(null)} />}
    </div>
  );
}
