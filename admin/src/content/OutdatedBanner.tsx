import { t } from "../i18n/t";
import { Button, InlineAlert } from "../ui";
import styles from "./ConflictBanner.module.css";
import { formatDateTime } from "./format";
import type { Lag } from "./useLanguages";

export interface OutdatedBannerProps {
  lag: Lag;
  // The translation has a live page that still shows the old text.
  live: boolean;
  onReview: () => void;
  // Missing without the right to edit.
  onMarkUpToDate?: () => void;
}

// The source changed after this translation was updated ("… is outdated"), with the actions of the editor and of
// the side-by-side screen.
export function OutdatedBanner({ lag, live, onReview, onMarkUpToDate }: OutdatedBannerProps) {
  const vars = { source: lag.source, locale: lag.locale, a: lag.from, b: lag.to, date: lag.at ? formatDateTime(lag.at) : "" };
  const key = lag.from === 0 ? "lang.banner.bodyNew" : live ? "lang.banner.body" : "lang.banner.bodyDraft";
  return (
    <InlineAlert
      tone="warning"
      action={
        <div className={styles.actions}>
          <Button size="sm" onClick={onReview}>
            {t("lang.review")}
          </Button>
          {onMarkUpToDate && (
            <Button size="sm" variant="ghost" onClick={onMarkUpToDate}>
              {t("lang.markUpToDate")}
            </Button>
          )}
        </div>
      }
    >
      <p className={styles.message}>{t("lang.banner.title", { locale: lag.locale })}</p>
      <p className={styles.hint}>{t(key, vars)}</p>
    </InlineAlert>
  );
}
