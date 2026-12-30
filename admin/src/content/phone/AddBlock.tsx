import { useId, useRef, useState } from "react";
import { t } from "../../i18n/t";
import { Segmented } from "../../ui";
import controls from "../../ui/control.module.css";
import { blockIcon } from "../canvas/blockIcons";
import type { Pick } from "../canvas/insert";
import { recentBlocks } from "../canvas/recentBlocks";
import type { PatternRow, SlashItem, SlashTab } from "../canvas/SlashMenu";
import { patternRows, pickOfRow, slashKey, slashSections } from "../canvas/SlashMenu";
import { LayerScreen } from "./LayerScreen";
import styles from "./blocks.module.css";

export interface AddBlockProps {
  items: SlashItem[];
  // The theme's patterns and the site's global blocks; none: no tabs.
  rows: PatternRow[];
  // The site, for the Recent group (shared with the "/" menu).
  site: number;
  onPick: (pick: Pick) => void;
  onBack: () => void;
}

// The "/" menu as a screen of a phone. The keyboard opens only when the search is tapped.
export function AddBlock({ items, rows, site, onPick, onBack }: AddBlockProps) {
  const id = useId();
  const [query, setQuery] = useState("");
  const [tab, setTab] = useState<SlashTab>("blocks");
  const [recent] = useState(() => recentBlocks(site));
  // One pick per opening: a second quick tap adds nothing.
  const picked = useRef(false);
  const pick = (p: Pick) => {
    if (picked.current) return;
    picked.current = true;
    onPick(p);
  };
  const q = query.trim();
  const patterns = rows.length > 0 && tab === "patterns";
  const sections = patterns ? [] : slashSections(items, q, recent);
  const found = patterns ? patternRows(rows, q) : [];
  const nothing = patterns ? found.length === 0 : sections.every((s) => s.items.length === 0);
  const search = t(patterns ? "editor.phone.searchPatterns" : "editor.phone.search");

  return (
    <LayerScreen title={t("editor.phone.add")} onBack={onBack}>
      <div className={styles.find}>
        <input type="search" aria-label={search} placeholder={search} className={controls.control} value={query} maxLength={100} onChange={(e) => setQuery(e.target.value)} />
        {rows.length > 0 && (
          <Segmented
            label={t("editor.patterns.tabs")}
            value={tab}
            onChange={(v) => setTab(v as SlashTab)}
            options={[
              { value: "blocks", label: t("editor.patterns.blocks") },
              { value: "patterns", label: t("editor.patterns.patterns") },
            ]}
          />
        )}
      </div>
      {nothing && <p className={styles.nothing}>{t(patterns ? "editor.patterns.noneFor" : "editor.slash.none", { query: q })}</p>}
      {sections.map((s, n) => (
        <section key={s.caption ?? n}>
          {s.caption && (
            <h3 id={`${id}-${s.caption}`} className={styles.caption}>
              {t(`editor.slash.${s.caption}`)}
            </h3>
          )}
          <ul className={styles.rows} {...(s.caption ? { "aria-labelledby": `${id}-${s.caption}` } : { "aria-label": t("editor.slash.label") })}>
            {s.items.map((item) => (
              <li key={slashKey(item)}>
                <button type="button" className={styles.item} onClick={() => pick({ kind: "block", item })}>
                  {blockIcon(item.icon, 20)}
                  {item.label}
                  {item.onlyIn && <span className={styles.onlyIn}>{item.onlyIn}</span>}
                </button>
              </li>
            ))}
          </ul>
        </section>
      ))}
      {found.length > 0 && (
        <ul className={styles.rows} aria-label={t("editor.patterns.label")}>
          {found.map((row) => (
            <li key={row.key} className={styles.row}>
              <button type="button" className={styles.show} onClick={() => pick(pickOfRow(row))}>
                <span className={styles.name}>
                  {row.label}
                  {row.global && <span className={styles.chip}>{t("editor.patterns.global")}</span>}
                </span>
                {row.sub !== "" && <span className={styles.line}>{row.sub}</span>}
              </button>
            </li>
          ))}
        </ul>
      )}
    </LayerScreen>
  );
}
