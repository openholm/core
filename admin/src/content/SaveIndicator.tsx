import { Check, Clock } from "lucide-react";
import type { ReactNode } from "react";
import { t } from "../i18n/t";
import { formatTime } from "./format";
import styles from "./SaveIndicator.module.css";
import type { SaveState } from "./useAutosave";

export interface SaveIndicatorProps {
  state: SaveState;
  savedAt: Date | null;
  onRetry: () => void;
}

// "Saving…", "Saved 12:04" (with a check icon), "Offline — changes kept" or the Retry button. A conflict has its own banner.
export function SaveIndicator({ state, savedAt, onRetry }: SaveIndicatorProps) {
  let content: ReactNode = null;
  let tone = styles.quiet;
  if (state === "pending" || state === "saving") {
    content = (
      <>
        <Clock size={14} aria-hidden="true" />
        {t("editor.saving")}
      </>
    );
  }
  else if (state === "saved" && savedAt) {
    content = (
      <>
        <Check size={14} aria-hidden="true" />
        {t("editor.saved", { time: formatTime(savedAt) })}
      </>
    );
  }
  else if (state === "offline") {
    content = (
      <>
        {t("editor.offline")}{" "}
        <button type="button" className={styles.retry} onClick={onRetry}>
          {t("editor.retry")}
        </button>
      </>
    );
    tone = styles.warn;
  } else if (state === "failed") {
    content = (
      <button type="button" className={styles.retry} onClick={onRetry}>
        {t("editor.saveError")}
      </button>
    );
    tone = styles.error;
  }
  return (
    <span role="status" className={`${styles.indicator} ${tone}`}>
      {content}
    </span>
  );
}
