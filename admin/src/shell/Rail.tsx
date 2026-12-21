import { FileText, Image, Inbox, SlidersHorizontal, Square } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { MouseEvent, ReactNode } from "react";
import { Link } from "react-router";
import { t } from "../i18n/t";
import type { RailEntry } from "./railModel";
import styles from "./Rail.module.css";

// Sections are a core-owned set, so their icons live here; an unknown one gets a plain square.
const icons: Record<string, LucideIcon> = {
  content: FileText,
  media: Image,
  messages: Inbox,
  settings: SlidersHorizontal,
};

// The rail's icon of a section (the tab bar's screen tab draws it at 16px).
export function sectionIcon(id: string, size = 20): ReactNode {
  const Icon = icons[id] ?? Square;
  return <Icon size={size} aria-hidden="true" />;
}

interface Props {
  entries: RailEntry[];
  active: string | undefined;
  // Counts drawn on an entry (Inbox unread), by entry id.
  counts?: Record<string, number>;
  // A click on the entry already active (narrow windows: it unfolds the panel over the content).
  onActiveClick?: () => void;
}

// The icon rail (76px, icon above a short label, Settings at the bottom).
export function Rail({ entries, active, counts = {}, onActiveClick }: Props) {
  const main = entries.filter((e) => !e.settings);
  const settings = entries.find((e) => e.settings);
  const link = (e: RailEntry) => {
    const on = e.id === active;
    const n = counts[e.id] ?? 0;
    const label = e.settings ? t("nav.settings") : e.label;
    const click = (ev: MouseEvent) => {
      if (on && onActiveClick) {
        ev.preventDefault();
        onActiveClick();
      }
    };
    return (
      <Link key={e.id} to={e.route} className={`${styles.entry} ${on ? styles.on : ""}`} aria-current={on ? "page" : undefined} onClick={click}>
        <span className={styles.icon}>
          {sectionIcon(e.id)}
          {n > 0 && (
            <span className={styles.count} aria-label={t("nav.unread", { n })}>
              {n}
            </span>
          )}
        </span>
        {label}
      </Link>
    );
  };
  return (
    <nav aria-label={t("nav.sections")} className={styles.rail}>
      {main.map(link)}
      <span className={styles.spacer} />
      {settings && link(settings)}
    </nav>
  );
}

// The rail while the person's data loads.
export function RailLoading() {
  return <nav aria-label={t("nav.sections")} className={styles.rail} />;
}
