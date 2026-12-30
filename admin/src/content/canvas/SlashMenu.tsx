import { Fragment, useEffect, useId } from "react";
import { t, tOr } from "../../i18n/t";
import { Segmented } from "../../ui";
import type { BlockDef, PatternDef } from "../draft";
import { onlyInNote } from "../draft";
import type { GlobalItem } from "../globals";
import { patternSummary } from "../globals";
import { blockIcon } from "./blockIcons";
import { textKindOf } from "./convert";
import { usedOn } from "./GlobalCard";
import type { Pick } from "./insert";
import styles from "./canvas.module.css";

export type SlashGroup = "text" | "media" | "sections";

export interface SlashItem {
  type: string;
  // The style a list entry makes: the list block has an entry for each.
  style?: "bullet" | "number";
  label: string;
  // The Markdown shortcut that makes the same block, if any.
  hint?: string;
  // The block type's icon name and "/" menu group (manifest).
  icon?: string;
  group: SlashGroup;
  // Which tested themes show the type, when not all do.
  onlyIn?: string;
}

export interface SlashSection {
  // Undefined while filtering: one list without captions.
  caption?: "recent" | SlashGroup;
  items: SlashItem[];
}

// The menu's tabs: blocks, or patterns (the theme's patterns and the site's global blocks).
export type SlashTab = "blocks" | "patterns";

// One row of the Patterns tab: a theme pattern (copied in) or a global block (placed by reference).
export interface PatternRow {
  key: string;
  label: string;
  // The sub line: the pattern's description or its blocks summed up; for a global block also its uses.
  sub: string;
  global: boolean;
}

const HINTS: Record<string, string> = { heading: "#", quote: ">", code: "```" };
const LIST_HINTS = { bullet: "-", number: "1." } as const;

// The reference block type of a collection: the block of kind global, if it offers one.
export function globalTypeOf(defs: Record<string, BlockDef>): string | undefined {
  return Object.keys(defs).find((type) => defs[type]!.kind === "global");
}

// The block types to choose from.
export function slashItems(defs: Record<string, BlockDef>): SlashItem[] {
  return Object.entries(defs).flatMap(([type, def]): SlashItem[] => {
    // The reference to a global block comes from the Patterns tab.
    if (def.kind === "global") return [];
    const kind = textKindOf(type, defs);
    // The list block has an entry for each style.
    // A text block without a declared group stays with the text.
    const look = { icon: def.icon, group: def.group ?? (kind ? "text" : "sections"), onlyIn: onlyInNote(def) } as const;
    if (kind === "list") {
      return [
        { type, style: "bullet", label: t("editor.list.bullet"), hint: LIST_HINTS.bullet, ...look },
        // Numbers get their own icon, so the two entries tell apart.
        { type, style: "number", label: t("editor.list.number"), hint: LIST_HINTS.number, ...look, icon: "list-ordered" },
      ];
    }
    return [{ type, label: def.label, hint: kind ? HINTS[type] : undefined, ...look }];
  });
}

// The Patterns tab: the site's global blocks (when the type can place one), then the theme's patterns.
export function patternRowsOf(defs: Record<string, BlockDef>, patterns: PatternDef[], globals: GlobalItem[] = []): PatternRow[] {
  const out: PatternRow[] = [];
  if (globalTypeOf(defs) !== undefined) {
    for (const g of globals) {
      out.push({ key: `global:${g.doc}`, label: g.title, sub: [patternSummary(g.blocks, defs), usedOn(g.uses)].filter(Boolean).join(" · "), global: true });
    }
  }
  for (const p of patterns) {
    out.push({ key: `pattern:${p.id}`, label: tOr(p.label, p.label), sub: p.description ? tOr(p.description, p.description) : patternSummary(p.blocks, defs), global: false });
  }
  return out;
}

// What a row of the Patterns tab adds.
export function pickOfRow(row: PatternRow): Pick {
  return row.global ? { kind: "global", doc: row.key.slice("global:".length) } : { kind: "pattern", id: row.key.slice("pattern:".length) };
}

// The Patterns tab's rows matching query: labels that start with it first, then those that contain it.
export function patternRows(rows: PatternRow[], query: string): PatternRow[] {
  const q = query.toLowerCase();
  if (q === "") return rows;
  const starts = rows.filter((r) => r.label.toLowerCase().startsWith(q));
  return [...starts, ...rows.filter((r) => !starts.includes(r) && r.label.toLowerCase().includes(q))];
}

// One entry of the menu: a list block has one per style.
export const slashKey = (it: SlashItem) => `${it.type}:${it.style ?? ""}`;

const GROUPS: SlashGroup[] = ["text", "media", "sections"];
const MAX_RECENT = 3;

// The menu's sections: with no query Recent (keys in `recent` order), then Text, Media and Sections, empty ones left
// out; with a query one list, labels that start with it first, then those that contain it (label or type), each in
// manifest order.
export function slashSections(items: SlashItem[], query: string, recent: string[]): SlashSection[] {
  const q = query.toLowerCase();
  if (q !== "") {
    const starts = items.filter((it) => it.label.toLowerCase().startsWith(q));
    const contains = items.filter((it) => !starts.includes(it) && (it.label.toLowerCase().includes(q) || it.type.toLowerCase().includes(q)));
    return [{ items: [...starts, ...contains] }];
  }
  const out: SlashSection[] = [];
  const byKey = new Map(items.map((it) => [slashKey(it), it]));
  const last = recent.map((k) => byKey.get(k)).filter((it): it is SlashItem => it !== undefined).slice(0, MAX_RECENT);
  if (last.length > 0) out.push({ caption: "recent", items: last });
  for (const g of GROUPS) {
    const inGroup = items.filter((it) => it.group === g);
    if (inGroup.length > 0) out.push({ caption: g, items: inGroup });
  }
  return out;
}

// The label cut around the first case-insensitive match of query, for bold matched letters.
export function matchParts(label: string, query: string): { text: string; hit: boolean }[] {
  const at = query === "" ? -1 : label.toLowerCase().indexOf(query.toLowerCase());
  if (at < 0) return [{ text: label, hit: false }];
  const parts = [
    { text: label.slice(0, at), hit: false },
    { text: label.slice(at, at + query.length), hit: true },
    { text: label.slice(at + query.length), hit: false },
  ];
  return parts.filter((p) => p.text !== "");
}

export interface SlashMenuProps {
  sections: SlashSection[];
  query: string;
  // Index into the sections' items, in order.
  active: number;
  top: number;
  left: number;
  onPick: (item: SlashItem) => void;
  onHover: (index: number) => void;
  // "Keep as text" when nothing matches: the same as Escape.
  onKeep: () => void;
  // With a Patterns tab: the tab shown, its rows (already filtered) and the switch; undefined: Blocks only.
  tabs?: { tab: SlashTab; rows: PatternRow[]; onTab: (tab: SlashTab) => void; onPickRow: (row: PatternRow) => void };
}

// The bars of a pattern row's preview.
const BARS = ["80%", "100%", "60%"];

// The "/" menu: groups with captions, icons, matched letters in bold, the Markdown shortcut or ↵ on the right;
// arrows move, Enter inserts, Escape closes. Keys are handled by the canvas, so focus stays in the text.
export function SlashMenu({ sections, query, active, top, left, onPick, onHover, onKeep, tabs }: SlashMenuProps) {
  const id = useId();
  const patterns = tabs?.tab === "patterns";
  const total = patterns ? tabs!.rows.length : sections.reduce((n, s) => n + s.items.length, 0);
  // The list scrolls inside the menu; arrows keep the active row in view.
  useEffect(() => {
    document.getElementById(`${id}-${active}`)?.scrollIntoView?.({ block: "nearest" });
  }, [id, active, query]);
  let index = -1;
  const option = (it: SlashItem) => {
    const i = ++index;
    const on = i === active;
    return (
      <li
        key={`${i}:${slashKey(it)}`}
        id={`${id}-${i}`}
        role="option"
        aria-selected={on}
        className={`${styles.slashItem} ${on ? styles.slashActive : ""}`}
        onMouseEnter={() => onHover(i)}
        onClick={() => onPick(it)}
      >
        <span className={styles.slashIcon}>{blockIcon(it.icon, 14)}</span>
        <span className={styles.slashText}>
          <span className={styles.slashLabel}>
            {matchParts(it.label, query).map((p, n) =>
              p.hit ? <b key={n}>{p.text}</b> : <Fragment key={n}>{p.text}</Fragment>,
            )}
          </span>
          {it.onlyIn && <span className={styles.slashOnlyIn}>{it.onlyIn}</span>}
        </span>
        {it.hint ? <kbd className={styles.slashHint}>{it.hint}</kbd> : on && (
            <kbd className={styles.slashHint} aria-hidden="true">
              ↵
            </kbd>
          )}
      </li>
    );
  };
  const row = (r: PatternRow, i: number) => {
    const on = i === active;
    return (
      <li
        key={r.key}
        id={`${id}-${i}`}
        role="option"
        aria-selected={on}
        className={`${styles.pat} ${on ? styles.slashActive : ""}`}
        onMouseEnter={() => onHover(i)}
        onClick={() => tabs!.onPickRow(r)}
      >
        <span className={styles.patPreview} aria-hidden="true">
          {BARS.map((w) => (
            <i key={w} style={{ width: w }} />
          ))}
        </span>
        <span className={styles.patText}>
          <span className={styles.patName}>
            {matchParts(r.label, query).map((p, n) => (p.hit ? <b key={n}>{p.text}</b> : <Fragment key={n}>{p.text}</Fragment>))}
            {r.global && <span className={styles.patChip}>{t("editor.patterns.global")}</span>}
          </span>
          <span className={styles.patSub}>{r.sub}</span>
        </span>
        {on && (
          <kbd className={styles.slashHint} aria-hidden="true">
            ↵
          </kbd>
        )}
      </li>
    );
  };
  return (
    <div className={styles.slash} style={{ top, left }} onMouseDown={(e) => e.preventDefault()}>
      {tabs && (
        <div className={styles.slashTabs}>
          <Segmented
            label={t("editor.patterns.tabs")}
            value={tabs.tab}
            onChange={(v) => tabs.onTab(v as SlashTab)}
            options={[
              { value: "blocks", label: t("editor.patterns.blocks") },
              { value: "patterns", label: t("editor.patterns.patterns") },
            ]}
          />
          <kbd className={styles.slashHint} aria-hidden="true">
            /
          </kbd>
        </div>
      )}
      {patterns ? (
        total === 0 ? (
          <p className={styles.slashEmpty}>{query === "" ? t("editor.patterns.none") : t("editor.patterns.noneFor", { query })}</p>
        ) : (
          <ul role="listbox" aria-label={t("editor.patterns.label")} className={`${styles.slashList} ${styles.slashScroll}`}>
            {tabs!.rows.map(row)}
          </ul>
        )
      ) : total === 0 ? (
        <>
          <p className={styles.slashEmpty}>{t("editor.slash.none", { query })}</p>
          <button type="button" className={styles.slashKeep} onClick={onKeep}>
            <span>{t("editor.slash.keep")}</span>
            <kbd className={styles.slashHint}>Esc</kbd>
          </button>
        </>
      ) : (
        <ul role="listbox" aria-label={t("editor.slash.label")} className={`${styles.slashList} ${styles.slashScroll}`}>
          {sections.map((s, n) =>
            s.caption ? (
              <li key={s.caption} role="group" aria-label={t(`editor.slash.${s.caption}`)} className={styles.slashGroup}>
                <span className={styles.slashCaption} aria-hidden="true">
                  {t(`editor.slash.${s.caption}`)}
                </span>
                <ul className={styles.slashList}>{s.items.map(option)}</ul>
              </li>
            ) : (
              <Fragment key={n}>{s.items.map(option)}</Fragment>
            ),
          )}
        </ul>
      )}
      <p className={styles.slashFoot}>{t("editor.slash.keys")}</p>
    </div>
  );
}
