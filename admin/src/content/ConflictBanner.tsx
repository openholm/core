import { t } from "../i18n/t";
import { Button, InlineAlert } from "../ui";
import styles from "./ConflictBanner.module.css";
import { formatTime } from "./format";

export interface ConflictBannerProps {
  // Who changed the page and when (UTC text), as the 409 said; both may be missing.
  name?: string;
  at?: string;
  // Own words for what is edited when it is not a page (a form); the page words are the default.
  message?: string;
  hint?: string;
  busy: boolean;
  onReload: () => void;
  // Missing when there is nothing of mine to keep: only Reload is offered.
  onKeepMine?: () => void;
}

// Autosave has stopped; the edits stay in the tab until the author picks a side.
export function ConflictBanner({ name, at, message: own, hint, busy, onReload, onKeepMine }: ConflictBannerProps) {
  const when = at ? new Date(at) : null;
  const time = when && !Number.isNaN(when.getTime()) ? formatTime(when) : "";
  const message = own ?? (!time ? t("editor.conflict.unknown") : name ? t("editor.conflict.by", { name, time }) : t("editor.conflict.byAnon", { time }));
  return (
    <InlineAlert
      tone="warning"
      action={
        <div className={styles.actions}>
          <Button size="sm" disabled={busy} onClick={onReload}>
            {t("editor.conflict.reload")}
          </Button>
          {onKeepMine && (
            <Button size="sm" variant="primary" disabled={busy} onClick={onKeepMine}>
              {t("editor.conflict.keep")}
            </Button>
          )}
        </div>
      }
    >
      <p className={styles.message}>{message}</p>
      {onKeepMine && <p className={styles.hint}>{hint ?? t("editor.conflict.hint")}</p>}
    </InlineAlert>
  );
}
