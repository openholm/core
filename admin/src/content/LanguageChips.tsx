import { Lock } from "lucide-react";
import { t } from "../i18n/t";
import type { Lang } from "./coverage";
import { Dot, shapeOf, shapeWord } from "./coverage";
import { formatTime } from "./format";
import styles from "./LanguageChips.module.css";
import type { Lag } from "./useLanguages";

// "en · Outdated · source changed 11:40": what a chip's dot means, spelled out (the tooltip).
export function chipLabel(l: Lang, lag: Lag | undefined): string {
  const shape = shapeOf(l);
  const status = shapeWord(shape);
  const at = lag?.at ? new Date(lag.at) : null;
  if (shape === "old" && at && !Number.isNaN(at.getTime())) return t("lang.chip.since", { locale: l.locale, status, time: formatTime(at) });
  return t("lang.chip", { locale: l.locale, status });
}

export interface LanguageChipsProps {
  // Every language of the site, default first.
  languages: Lang[];
  // The entry open in this editor.
  current: string;
  lags: Record<string, Lag>;
  // Languages the member may read but not change: marked with a lock.
  locked?: string[];
  onOpen: (l: Lang) => void;
  // Missing when the user may not create entries: a missing chip then only tells.
  onAdd?: (locale: string) => void;
}

// One chip per site language in the editor header: the active one outlined, a missing one dashed, opening the Add
// dialog.
export function LanguageChips({ languages, current, lags, locked = [], onOpen, onAdd }: LanguageChipsProps) {
  return (
    <div role="group" aria-label={t("lang.chips")} className={styles.chips}>
      {languages.map((l) => {
        const isLocked = locked.includes(l.locale);
        const label = isLocked ? t("lang.chip.locked", { label: chipLabel(l, lags[l.locale]) }) : chipLabel(l, lags[l.locale]);
        const missing = l.status === "missing";
        const active = !missing && l.id === current;
        // A language outside the member's scope cannot be added.
        const onClick = missing ? (onAdd && !isLocked ? () => onAdd(l.locale) : undefined) : active ? undefined : () => onOpen(l);
        return (
          <button
            key={l.locale}
            type="button"
            className={`${styles.loc} ${active ? styles.on : ""} ${missing ? styles.missing : ""}`}
            aria-label={label}
            title={label}
            aria-pressed={active}
            aria-disabled={onClick === undefined && !active ? true : undefined}
            onClick={onClick}
          >
            <Dot shape={shapeOf(l)} />
            {l.locale}
            {isLocked && <Lock size={12} aria-hidden="true" />}
          </button>
        );
      })}
    </div>
  );
}
