import type { ReactNode } from "react";
import { t } from "../../i18n/t";
import type { MenuItem } from "../../ui";
import { Button, Menu } from "../../ui";
import cardStyles from "../BlockCard.module.css";
import type { BlockDef } from "../draft";
import type { GlobalItem } from "../globals";
import { patternSummary } from "../globals";
import { blockIcon } from "./blockIcons";
import { cardSummary } from "./cardSummary";
import styles from "./canvas.module.css";

export interface GlobalCardProps {
  // The global block the reference places; undefined while it is not known (the card names the type only).
  global?: GlobalItem;
  // The reference block type's label ("Global block").
  label: string;
  defs: Record<string, BlockDef>;
  selected: boolean;
  readOnly: boolean;
  // Which tested themes show the block, when not all do.
  onlyIn?: string;
  // A word after the name, e.g. "Selected in preview".
  note?: string;
  menu?: MenuItem[];
  onEdit?: () => void;
  onDetach?: () => void;
}

// "used on 4 pages".
export function usedOn(n: number): string {
  return n === 1 ? t("editor.patterns.usedOnOne") : t("editor.patterns.usedOn", { n });
}

// One line of the global block's blocks: the block's label and its summary.
function blockLine(block: unknown, defs: Record<string, BlockDef>): { label: string; text: string } {
  const b = typeof block === "object" && block !== null ? (block as { type?: unknown; data?: unknown }) : {};
  const type = typeof b.type === "string" ? b.type : "";
  const def = Object.hasOwn(defs, type) ? defs[type] : undefined;
  return { label: def?.label ?? type, text: def ? cardSummary(def.schema, b.data) : "" };
}

// The card of a block that places a global block on the page: its name, its blocks (read only: they are edited in
// the global block), how many pages show it, Edit global block and Detach.
export function GlobalCard(props: GlobalCardProps) {
  const { global: g, label, defs, selected, readOnly, onlyIn, note, menu, onEdit, onDetach } = props;
  const blocks = g?.blocks ?? [];
  const sub: ReactNode = g ? [patternSummary(blocks, defs), `${t("editor.global.card")} · ${usedOn(g.uses)}`].filter(Boolean).join(" · ") : "";
  return (
    <div className={`${cardStyles.card} ${selected ? cardStyles.selected : ""}`}>
      <div className={cardStyles.header}>
        <span className={cardStyles.icon}>{blockIcon("box")}</span>
        <div className={cardStyles.text}>
          <div className={cardStyles.line}>
            <span className={cardStyles.name}>{g?.title ?? label}</span>
            {onlyIn && <span className={cardStyles.note}>{onlyIn}</span>}
            {note && <span className={cardStyles.marked}>{note}</span>}
            {g?.draftChanged && <span className={styles.patChip}>{t("editor.global.unpublished")}</span>}
          </div>
          {sub !== "" && <div className={cardStyles.summary}>{sub}</div>}
        </div>
        {g && onEdit && (
          <Button size="sm" variant="ghost" onClick={onEdit}>
            {t("editor.global.edit")}
          </Button>
        )}
        {g && !readOnly && onDetach && (
          <Button size="sm" variant="ghost" onClick={onDetach}>
            {t("editor.global.detach")}
          </Button>
        )}
        {menu && menu.length > 0 && (
          <span className={cardStyles.menu} onClick={(e) => e.stopPropagation()}>
            <Menu label={t("editor.card.menu")} items={menu} />
          </span>
        )}
      </div>
      {blocks.length > 0 && (
        <ul className={styles.globalBlocks}>
          {blocks.map((b, i) => {
            const line = blockLine(b, defs);
            return (
              <li key={i} className={styles.globalBlock}>
                <span className={styles.globalBlockLabel}>{line.label}</span>
                {line.text && <span className={styles.globalBlockText}>{line.text}</span>}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
