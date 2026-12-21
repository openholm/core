import { Link } from "react-router";
import { t } from "../i18n/t";
import { Button, StatusPill } from "../ui";
import type { Lang } from "./coverage";
import { Dot, Warning } from "./coverage";
import { Section } from "./DocPanel";
import { formatDateTime, formatTime } from "./format";
import styles from "./TranslationsPanel.module.css";
import { pillOf } from "./useEntry";
import type { Lag } from "./useLanguages";
import type { PanelState } from "./usePanel";

export interface TranslationsPanelProps {
  type: string;
  languages: Lang[];
  current: string;
  defaultLocale: string;
  lags: Record<string, Lag>;
  state: PanelState;
  onReview: (lag: Lag) => void;
  // Missing without the right to create entries.
  onAdd?: (locale: string) => void;
}

// The Translations section of the panel: a row per site language with its state and what to do.
export function TranslationsPanel({ type, languages, current, defaultLocale, lags, state, onReview, onAdd }: TranslationsPanelProps) {
  const outdated = languages.filter((l) => l.outdated).map((l) => l.locale);
  const meta = outdated.length > 0 && (
    <span className={styles.meta}>
      <Dot shape="old" />
      {t("lang.section.outdated", { codes: outdated.join(", ") })}
    </span>
  );
  return (
    <Section id="translations" title={t("lang.chips")} meta={meta} state={state}>
      <ul className={styles.rows} aria-label={t("lang.chips")}>
        {languages.map((l) => (
          <Row key={l.locale} l={l} type={type} editing={l.id !== "" && l.id === current} isDefault={l.locale === defaultLocale} lag={lags[l.locale]} onReview={onReview} onAdd={onAdd} />
        ))}
      </ul>
    </Section>
  );
}

interface RowProps {
  l: Lang;
  type: string;
  editing: boolean;
  isDefault: boolean;
  lag: Lag | undefined;
  onReview: (lag: Lag) => void;
  onAdd?: (locale: string) => void;
}

function Row({ l, type, editing, isDefault, lag, onReview, onAdd }: RowProps) {
  const code = editing || l.status === "missing" ? (
    <span className={styles.code}>{l.locale}</span>
  ) : (
    <Link to={`/c/${type}/${l.id}`} className={`${styles.code} ${styles.codeLink}`} aria-label={t("lang.row.open", { locale: l.locale })}>
      {l.locale}
    </Link>
  );

  if (l.status === "missing") {
    return (
      <li className={styles.row}>
        <div className={styles.line}>
          {code}
          <span className={styles.status}>{t("lang.missing")}</span>
          {onAdd && (
            <Button size="sm" variant="ghost" className={styles.small} onClick={() => onAdd(l.locale)}>
              {t("lang.row.add")}
            </Button>
          )}
        </div>
      </li>
    );
  }

  let status = "";
  if (editing) status = isDefault ? t("lang.row.defaultEditing") : t("lang.row.editing");
  else if (isDefault) status = t("lang.row.default");
  const at = lag?.at ? new Date(lag.at) : null;
  const since = at && !Number.isNaN(at.getTime()) ? at : null;

  if (l.outdated) {
    return (
      <li className={`${styles.row} ${editing ? styles.current : ""}`}>
        <div className={styles.line}>
          {code}
          <span className={`${styles.status} ${styles.changed}`} title={since ? t("lang.row.sourceChangedAt", { date: formatDateTime(lag!.at!) }) : undefined}>
            {since ? t("lang.row.sourceChanged", { time: formatTime(since) }) : status}
          </span>
          <Warning>{t("lang.outdated")}</Warning>
        </div>
        {lag && (
          <div className={styles.actions}>
            <Button size="sm" className={styles.small} onClick={() => onReview(lag)}>
              {t("lang.review")}
            </Button>
          </div>
        )}
      </li>
    );
  }

  return (
    <li className={`${styles.row} ${editing ? styles.current : ""}`}>
      <div className={styles.line}>
        {code}
        <span className={styles.status}>{status}</span>
        <StatusPill status={pillOf(l)} size="sm" />
      </div>
    </li>
  );
}
