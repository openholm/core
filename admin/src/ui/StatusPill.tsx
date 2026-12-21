import { CircleCheck, Clock, EyeOff, PenLine, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import { t } from "../i18n/t";
import styles from "./StatusPill.module.css";

export type PublicationStatus = "draft" | "scheduled" | "published" | "changed" | "unpublished" | "trashed";

// Changed: a ring with a filled dot.
const changedIcon = (
  <svg width={12} height={12} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round">
    <circle cx="12" cy="12" r="9" />
    <circle cx="12" cy="12" r="3.5" fill="currentColor" />
  </svg>
);

// The status icons: pencil, clock, check, dot, crossed eye, bin.
const icons: Record<PublicationStatus, ReactNode> = {
  draft: <PenLine size={12} />,
  scheduled: <Clock size={12} />,
  published: <CircleCheck size={12} />,
  changed: changedIcon,
  unpublished: <EyeOff size={12} />,
  trashed: <Trash2 size={12} />,
};

// Publication status: icon plus label, so colour is never the only signal.
export function StatusPill({ status, size = "md" }: { status: PublicationStatus; size?: "sm" | "md" }) {
  return (
    <span className={`${styles.pill} ${styles[status]} ${size === "sm" ? styles.sm : ""}`}>
      <span aria-hidden="true" className={styles.icon}>
        {icons[status]}
      </span>
      {t(`ui.status.${status}`)}
    </span>
  );
}
