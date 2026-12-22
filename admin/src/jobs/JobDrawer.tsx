import type { KeyboardEvent } from "react";
import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Play, RotateCw, X } from "lucide-react";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, IconButton, InlineAlert, Skeleton, useToast } from "../ui";
import type { Job, JobRun } from "./api";
import { actionError, beforeRestart, durationText, jobLabel, runDuration, scheduleText, scheduleTitle, useJobActions, useJobRuns } from "./api";
import { JobStatus } from "./JobStatus";
import styles from "./jobs.module.css";

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

export interface JobDrawerProps {
  job: Job;
  // When the running release started: runs before it are marked.
  since?: string;
  onRunNow: () => void;
  onClose: () => void;
}

// A job's recent runs (a drawer on the right, 480 px, built as a dialog): time, duration, status, site and error of
// each; Retry on a failed run of a queued job (never on a skipped one), Run now for a scheduled job. Focus stays
// inside, Escape closes and focus goes back to the row.
export function JobDrawer({ job, since, onRunNow, onClose }: JobDrawerProps) {
  const { me } = useShell();
  const runs = useJobRuns(job.name);
  const actions = useJobActions();
  const toast = useToast();
  const aside = useRef<HTMLElement>(null);
  const [busy, setBusy] = useState<number>();
  const [failed, setFailed] = useState<string>();
  const label = jobLabel(job.name);
  // A scheduled job's failed run is not retried: Run now covers it.
  const retryable = job.schedule === "";

  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    aside.current?.focus();
    return () => {
      if (opener?.isConnected) opener.focus();
    };
  }, []);

  function onKeyDown(e: KeyboardEvent<HTMLElement>) {
    if (!aside.current?.contains(e.target as Node)) return;
    if (e.key === "Escape") {
      e.preventDefault();
      onClose();
      return;
    }
    if (e.key !== "Tab") return;
    const nodes = Array.from(aside.current.querySelectorAll<HTMLElement>(FOCUSABLE));
    const first = nodes[0];
    const last = nodes[nodes.length - 1];
    if (!first || !last) return;
    if (e.shiftKey && (document.activeElement === first || document.activeElement === aside.current)) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  }

  async function retry(run: JobRun) {
    setFailed(undefined);
    setBusy(run.id);
    try {
      await actions.retry(run.id);
      toast.push({ tone: "success", message: t("jobs.retried") });
    } catch (err) {
      setFailed(actionError(err));
    } finally {
      setBusy(undefined);
    }
  }

  const siteName = (id: number) => (id === 0 ? undefined : (me.sites.find((s) => s.id === id)?.name ?? t("jobs.siteId", { id })));
  const list = runs.data ?? [];

  return createPortal(
    <>
      <div className={styles.scrim} aria-hidden="true" onMouseDown={onClose} />
      <aside ref={aside} role="dialog" aria-modal="true" aria-label={label} tabIndex={-1} className={styles.drawer} onKeyDown={onKeyDown}>
        <header className={styles.dh}>
          <h2 className={styles.dTitle}>{label}</h2>
          <IconButton label={t("ui.close")} icon={<X size={16} />} onClick={onClose} />
        </header>
        <div className={styles.db}>
          <p className={styles.dMeta}>
            <span className={styles.mono}>{job.name}</span> · {job.module} · <span title={scheduleTitle(job)}>{scheduleText(job)}</span>
            {job.failed > 0 && <> · <span className={styles.failedCount}>{t("jobs.failedCount", { n: job.failed })}</span></>}
          </p>
          {failed && <InlineAlert tone="error">{failed}</InlineAlert>}
          <h3 id="job-runs" className={styles.dSub}>
            {t("jobs.runs")}
          </h3>
          {runs.isError ? (
            <InlineAlert tone="error" action={<Button size="sm" onClick={() => void runs.refetch()}>{t("common.retry")}</Button>}>
              {t("jobs.runsFailed")}
            </InlineAlert>
          ) : runs.isPending ? (
            <Skeleton height={48} />
          ) : list.length === 0 ? (
            <p className={styles.muted}>{t("jobs.noRuns")}</p>
          ) : (
            <ul className={styles.runs} aria-labelledby="job-runs">
              {list.map((r) => {
                const ms = runDuration(r);
                const site = siteName(r.site);
                return (
                  <li key={r.id} className={styles.run}>
                    <div className={styles.runHead}>
                      <span className={styles.mono}>{formatDateTime(r.startedAt ?? r.runAt)}</span>
                      {ms !== undefined && <span className={styles.muted}>{durationText(ms)}</span>}
                      <JobStatus status={r.status} retry={r.attempts > 0} />
                      {site && <span className={styles.muted}>{site}</span>}
                      {beforeRestart(r.startedAt, since) && <span className={styles.muted}>{t("jobs.beforeRestart")}</span>}
                      <span className={styles.grow} />
                      {retryable && r.status === "failed" && (
                        <Button size="sm" icon={<RotateCw size={14} />} loading={busy === r.id} disabled={busy !== undefined} onClick={() => void retry(r)}>
                          {t("jobs.retry")}
                        </Button>
                      )}
                    </div>
                    {r.error && <p className={r.status === "skipped" ? styles.runNote : styles.runError}>{r.error}</p>}
                    {r.attempts > 1 && <span className={styles.muted}>{t("jobs.attempts", { n: r.attempts })}</span>}
                  </li>
                );
              })}
            </ul>
          )}
        </div>
        <footer className={styles.df}>
          <Button variant="ghost" onClick={onClose}>
            {t("ui.close")}
          </Button>
          {job.schedule !== "" && (
            <Button icon={<Play size={16} />} onClick={onRunNow}>
              {t("jobs.runNow")}
            </Button>
          )}
        </footer>
      </aside>
    </>,
    document.body,
  );
}
