import { Link } from "react-router";
import { t } from "../i18n/t";
import styles from "./BottomBar.module.css";
import { sectionIcon } from "./Rail";
import type { RailEntry } from "./railModel";

interface Props {
  entries: RailEntry[];
  active: string | undefined;
  // Counts drawn on an entry (Inbox unread), by entry id.
  counts?: Record<string, number>;
  // Opens the section sheet of an entry: Settings always, another one when it is already active.
  onSections: (id: string) => void;
}

// The rail's entries along the bottom of a phone.
export function BottomBar({ entries, active, counts = {}, onSections }: Props) {
  return (
    <nav aria-label={t("nav.sections")} className={styles.bar}>
      {entries.map((e) => {
        const on = e.id === active;
        const n = counts[e.id] ?? 0;
        const cls = `${styles.entry} ${on ? styles.on : ""}`;
        const body = (
          <>
            <span className={styles.icon}>
              {sectionIcon(e.id)}
              {n > 0 && (
                <span className={styles.count} aria-label={t("nav.unread", { n })}>
                  {n}
                </span>
              )}
            </span>
            <span className={styles.label}>{e.settings ? t("nav.settings") : e.label}</span>
          </>
        );
        if (e.settings) {
          return (
            <button key={e.id} type="button" className={cls} aria-haspopup="dialog" aria-current={on ? "page" : undefined} onClick={() => onSections(e.id)}>
              {body}
            </button>
          );
        }
        return (
          <Link
            key={e.id}
            to={e.route}
            className={cls}
            aria-current={on ? "page" : undefined}
            onClick={(ev) => {
              if (!on) return;
              ev.preventDefault();
              onSections(e.id);
            }}
          >
            {body}
          </Link>
        );
      })}
    </nav>
  );
}
