import { Check, CircleAlert, CircleDot, CircleOff, Clock, RotateCw } from "lucide-react";
import type { ReactNode } from "react";
import { t } from "../i18n/t";
import type { JobState } from "./api";
import styles from "./jobs.module.css";

type Shown = JobState | "retry";

const icons: Record<Shown, ReactNode> = {
  done: <Check size={12} />,
  failed: <CircleAlert size={12} />,
  running: <CircleDot size={12} />,
  queued: <Clock size={12} />,
  retry: <RotateCw size={12} />,
  skipped: <CircleOff size={12} />,
};

// A run's status as a semantic badge (the status palette is publication-only): icon plus label, so colour is
// never the only signal. retry: a queued run whose last attempt failed and that waits for the next one.
export function JobStatus({ status, retry = false }: { status: JobState; retry?: boolean }) {
  const shown: Shown = status === "queued" && retry ? "retry" : status;
  return (
    <span className={`${styles.status} ${styles[shown]}`}>
      <span aria-hidden="true" className={styles.statusIcon}>
        {icons[shown]}
      </span>
      {t(`jobs.status.${shown}`)}
    </span>
  );
}
