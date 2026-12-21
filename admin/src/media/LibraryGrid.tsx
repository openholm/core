import { Check, TriangleAlert } from "lucide-react";
import type { KeyboardEvent, MouseEvent } from "react";
import { useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n/t";
import type { MediaItem } from "./api";
import { libraryMeta, monthOf, noAltText } from "./libraryFormat";
import { Thumb } from "./MediaTile";
import type { Selection } from "./useSelection";
import styles from "./library.module.css";

export interface LibraryGridProps {
  site: number;
  items: MediaItem[];
  // Month headers ("2026-11 · 12 files") when the order is by date.
  byMonth: boolean;
  // media.manage: Space and ⇧-click select.
  selectable: boolean;
  selection: Selection;
  onOpen: (pid: string) => void;
}

interface Group {
  key: string;
  items: MediaItem[];
}

// Runs of files uploaded in the same month, in the order shown.
function groupsOf(items: MediaItem[], byMonth: boolean): Group[] {
  if (!byMonth) return [{ key: "", items }];
  const out: Group[] = [];
  for (const it of items) {
    const key = monthOf(it.createdAt);
    const last = out.at(-1);
    if (last?.key === key) last.items.push(it);
    else out.push({ key, items: [it] });
  }
  return out;
}

// The option below (step 1) or above (-1) el in the laid-out grid: the nearest row, then the nearest column.
function vertical(all: HTMLElement[], el: HTMLElement, step: 1 | -1): HTMLElement | undefined {
  const rows = all.filter((o) => (step > 0 ? o.offsetTop > el.offsetTop : o.offsetTop < el.offsetTop));
  if (rows.length === 0) return undefined;
  const top = step > 0 ? Math.min(...rows.map((o) => o.offsetTop)) : Math.max(...rows.map((o) => o.offsetTop));
  const row = rows.filter((o) => o.offsetTop === top);
  return row.reduce((a, b) => (Math.abs(b.offsetLeft - el.offsetLeft) < Math.abs(a.offsetLeft - el.offsetLeft) ? b : a));
}

// The library's grid of tiles: a listbox, arrows move, Space selects, ⇧-click selects a range, Enter and a click
// open the file.
export function LibraryGrid({ site, items, byMonth, selectable, selection, onOpen }: LibraryGridProps) {
  const [active, setActive] = useState<string | undefined>(items[0]?.pid);
  const box = useRef<HTMLDivElement>(null);
  const uid = useId();
  const order = items.map((i) => i.pid);
  const current = active !== undefined && order.includes(active) ? active : order[0];

  // A file that went away (deleted) hands the tab stop to the first.
  useEffect(() => {
    if (current !== active) setActive(current);
  }, [current, active]);

  const options = () => Array.from(box.current?.querySelectorAll<HTMLElement>("[role=option]") ?? []);
  const focus = (pid: string | undefined) => {
    if (pid === undefined) return;
    setActive(pid);
    options()
      .find((o) => o.dataset.pid === pid)
      ?.focus();
  };

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (current === undefined) return;
    const at = order.indexOf(current);
    const el = options().find((o) => o.dataset.pid === current);
    switch (e.key) {
      case "ArrowRight":
        focus(order[Math.min(order.length - 1, at + 1)]);
        break;
      case "ArrowLeft":
        focus(order[Math.max(0, at - 1)]);
        break;
      case "ArrowDown":
      case "ArrowUp": {
        const next = el && vertical(options(), el, e.key === "ArrowDown" ? 1 : -1);
        if (next) focus(next.dataset.pid);
        break;
      }
      case "Home":
        focus(order[0]);
        break;
      case "End":
        focus(order.at(-1));
        break;
      case " ":
        if (!selectable) return;
        if (e.shiftKey) selection.range(current, order);
        else selection.toggle(current);
        break;
      case "Enter":
        onOpen(current);
        break;
      case "Escape":
        if (selection.pids.length === 0) return;
        selection.clear();
        break;
      default:
        return;
    }
    e.preventDefault();
  }

  function onClick(e: MouseEvent, pid: string) {
    setActive(pid);
    if (selectable && e.shiftKey) selection.range(pid, order);
    else if (selectable && (e.metaKey || e.ctrlKey)) selection.toggle(pid);
    else onOpen(pid);
  }

  return (
    <div
      ref={box}
      role="listbox"
      aria-label={t("media.lib.files")}
      aria-multiselectable={selectable || undefined}
      className={styles.grid}
      onKeyDown={onKeyDown}
    >
      {groupsOf(items, byMonth).map((g) => (
        <div key={g.key} role={byMonth ? "group" : "presentation"} aria-labelledby={byMonth ? `month-${g.key}` : undefined} className={styles.group}>
          {byMonth && (
            <div className={styles.month}>
              <span id={`month-${g.key}`}>{g.key}</span>
              <span className={styles.monthN}>{g.items.length === 1 ? t("media.lib.monthOne") : t("media.lib.month", { n: g.items.length })}</span>
            </div>
          )}
          {g.items.map((it) => {
            const picked = selection.has(it.pid);
            const noAlt = noAltText(it);
            // Named by the file, described by its meta and badges ("No alt · uk, en", "Unused").
            const id = `${uid}-${it.pid}`;
            return (
              <div
                key={it.pid}
                role="option"
                data-pid={it.pid}
                aria-labelledby={`${id}-name`}
                aria-describedby={`${id}-meta ${id}-badges`}
                aria-selected={selectable ? picked : undefined}
                tabIndex={it.pid === current ? 0 : -1}
                className={`${styles.tile} ${picked ? styles.tileOn : ""}`}
                onClick={(e) => onClick(e, it.pid)}
                onFocus={() => setActive(it.pid)}
              >
                <span className={styles.tileImage}>
                  <Thumb site={site} item={it} />
                  {selectable && (
                    <span
                      className={`${styles.check} ${picked ? styles.checkOn : ""}`}
                      aria-hidden="true"
                      onClick={(e) => {
                        e.stopPropagation();
                        if (e.shiftKey) selection.range(it.pid, order);
                        else selection.toggle(it.pid);
                      }}
                    >
                      {picked && <Check size={12} />}
                    </span>
                  )}
                  {selectable && <span className={styles.tileFocus}>{t("media.lib.tileKeys")}</span>}
                </span>
                <span className={styles.tileText}>
                  <span id={`${id}-name`} className={styles.tileName} title={it.name}>
                    {it.name}
                  </span>
                  <span id={`${id}-meta`} className={styles.tileMeta}>
                    {libraryMeta(it)}
                  </span>
                  <span id={`${id}-badges`} className={styles.badges}>
                    {noAlt && (
                      <span className={styles.warn}>
                        <TriangleAlert size={12} aria-hidden="true" />
                        {noAlt}
                      </span>
                    )}
                    {it.uses === 0 && <span className={styles.unused}>{t("media.lib.unusedBadge")}</span>}
                  </span>
                </span>
              </div>
            );
          })}
        </div>
      ))}
    </div>
  );
}
