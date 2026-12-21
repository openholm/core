import { TriangleAlert } from "lucide-react";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import type { MediaItem } from "./api";
import { formatSize } from "./api";
import { altCell, formatName, sizeCell, usedText } from "./libraryFormat";
import { Thumb } from "./MediaTile";
import type { Selection } from "./useSelection";
import styles from "./library.module.css";

export interface LibraryListProps {
  site: number;
  items: MediaItem[];
  locale: string;
  selectable: boolean;
  selection: Selection;
  onOpen: (pid: string) => void;
}

// The library's list view: Name, Type, Size, File size, Used in, Alt text, Uploaded. A row's checkbox selects
// (⇧-click a range); its name opens the file.
export function LibraryList({ site, items, locale, selectable, selection, onOpen }: LibraryListProps) {
  const order = items.map((i) => i.pid);
  const all = items.length > 0 && items.every((i) => selection.has(i.pid));
  const some = !all && items.some((i) => selection.has(i.pid));
  return (
    <div role="table" aria-label={t("media.lib.files")} className={`${styles.table} ${selectable ? styles.tableSel : ""}`}>
      <div role="row" className={`${styles.tr} ${styles.th}`}>
        {selectable && (
          <span role="columnheader">
            <input
              type="checkbox"
              className={styles.box}
              aria-label={t("media.lib.selectShown")}
              checked={all}
              ref={(el) => {
                if (el) el.indeterminate = some;
              }}
              onChange={() => selection.set(all ? [] : order)}
            />
          </span>
        )}
        <span role="columnheader" />
        <span role="columnheader">{t("media.lib.col.name")}</span>
        <span role="columnheader">{t("media.lib.col.type")}</span>
        <span role="columnheader">{t("media.lib.col.size")}</span>
        <span role="columnheader">{t("media.lib.col.fileSize")}</span>
        <span role="columnheader">{t("media.lib.col.used")}</span>
        <span role="columnheader">{t("media.lib.col.alt")}</span>
        <span role="columnheader">{t("media.lib.col.uploaded")}</span>
      </div>
      {items.map((it) => {
        const picked = selection.has(it.pid);
        const alt = altCell(it, locale);
        return (
          <div role="row" key={it.pid} className={`${styles.tr} ${picked ? styles.trOn : ""}`}>
            {selectable && (
              <span role="cell">
                <input
                  type="checkbox"
                  className={styles.box}
                  aria-label={t("media.lib.select", { name: it.name })}
                  checked={picked}
                  onChange={() => {}}
                  onClick={(e) => {
                    if (e.shiftKey) selection.range(it.pid, order);
                    else selection.toggle(it.pid);
                  }}
                />
              </span>
            )}
            <span role="cell" className={styles.rowThumb}>
              <Thumb site={site} item={it} />
            </span>
            <span role="cell" className={styles.nameCell}>
              <button type="button" className={styles.nameButton} title={it.name} onClick={() => onOpen(it.pid)}>
                {it.name}
              </button>
            </span>
            <span role="cell" className={styles.c2}>
              {formatName(it)}
            </span>
            <span role="cell" className={styles.c2}>
              {sizeCell(it)}
            </span>
            <span role="cell" className={styles.c2}>
              {formatSize(it.size)}
            </span>
            <span role="cell" className={it.uses === 0 ? styles.c3 : styles.c2}>
              {usedText(it.uses)}
            </span>
            <span role="cell">
              {alt.missing ? (
                <span className={styles.warn}>
                  <TriangleAlert size={12} aria-hidden="true" />
                  {alt.text}
                </span>
              ) : (
                <span className={styles.c3}>{alt.text}</span>
              )}
            </span>
            <span role="cell" className={`${styles.c3} ${styles.date}`}>
              {formatDateTime(it.createdAt)}
            </span>
          </div>
        );
      })}
    </div>
  );
}
