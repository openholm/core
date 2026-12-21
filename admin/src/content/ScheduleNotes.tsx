import { Clock } from "lucide-react";
import { t } from "../i18n/t";
import { Button, InlineAlert } from "../ui";
import type { Schedule, ScheduleFailure } from "./schedule";
import { scheduleLabel } from "./schedule";
import styles from "./ScheduleNotes.module.css";

// The note under the editor header while something is scheduled: when the draft goes out, that later edits go with
// it after a second check, and what happens when that check fails (we send an e-mail).
export function ScheduledNote({ schedule, zone }: { schedule: Schedule; zone: string }) {
  const { publishAt, unpublishAt } = schedule;
  if (!publishAt && !unpublishAt) return null;
  return (
    <div role="note" className={styles.note}>
      <Clock size={16} aria-hidden="true" className={styles.icon} />
      <span className={styles.text}>
        {publishAt && (
          <>
            <b>{t("schedule.note", { when: scheduleLabel(publishAt, zone) })}</b> {t("schedule.note.rest", { when: scheduleLabel(publishAt, zone) })}
          </>
        )}
        {publishAt && unpublishAt && " "}
        {unpublishAt && t("schedule.note.unpublish", { when: scheduleLabel(unpublishAt, zone) })}
      </span>
    </div>
  );
}

export interface ScheduleFailedProps {
  failed: ScheduleFailure;
  zone: string;
  busy: boolean;
  // Opens the normal publish (a failed publish only).
  onReview: () => void;
  onDismiss: () => void;
}

// A scheduled run that failed, shown in the document header: what failed, when and why, with Review and publish… and
// Dismiss.
export function ScheduleFailed({ failed, zone, busy, onReview, onDismiss }: ScheduleFailedProps) {
  const publish = failed.action === "publish";
  const vars = { when: scheduleLabel(failed.at, zone), error: failed.error };
  return (
    <InlineAlert
      tone="error"
      action={
        <span className={styles.actions}>
          {publish && (
            <Button size="sm" onClick={onReview}>
              {t("schedule.review")}
            </Button>
          )}
          <Button size="sm" variant="ghost" loading={busy} onClick={onDismiss}>
            {t("schedule.dismiss")}
          </Button>
        </span>
      }
    >
      {t(publish ? "schedule.failed.publish" : "schedule.failed.unpublish", vars)}
    </InlineAlert>
  );
}
