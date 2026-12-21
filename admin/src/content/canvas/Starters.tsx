import type { JSONContent } from "@tiptap/core";
import { t, tOr } from "../../i18n/t";
import { Menu } from "../../ui";
import type { BlockDef, StarterDef } from "../draft";
import { isObject } from "../draft";
import { blocksToDoc, newBlockId } from "./convert";
import styles from "./canvas.module.css";

// The canvas nodes of a starter's blocks, each with a fresh id. Blocks of a type the theme does not have are
// skipped (the theme check keeps that from happening). The starter itself stays as it was.
export function starterNodes(starter: StarterDef, defs: Record<string, BlockDef>): JSONContent[] {
  if (!Array.isArray(starter.blocks)) return [];
  const blocks = starter.blocks
    .filter((b) => isObject(b) && typeof b["type"] === "string" && Object.hasOwn(defs, b["type"]))
    .map((b) => ({ ...(b as Record<string, unknown>), id: newBlockId() }));
  return blocks.length > 0 ? (blocksToDoc(blocks, defs).content ?? []) : [];
}

// Sentinel standing where the link goes in the hint's string.
const LINK = "%link%";

export interface EmptyHintProps {
  starters: StarterDef[];
  // Top of the hint in the canvas box: the empty first line.
  top: number;
  onPick: (starter: StarterDef) => void;
}

// The hint on an empty page ("Type / to add a block — or start from a template"). With starters, the
// last words open the list of them; without, the hint is only the first half.
export function EmptyHint({ starters, top, onPick }: EmptyHintProps) {
  if (starters.length === 0) {
    return (
      <div role="note" className={styles.emptyHint} style={{ top }}>
        {t("editor.empty.hint")}
      </div>
    );
  }
  const [before = "", after = ""] = t("editor.empty.hintWithStarters", { link: LINK }).split(LINK);
  return (
    <div role="note" className={styles.emptyHint} style={{ top }}>
      <span>{before}</span>
      <Menu
        label={t("editor.starters.label")}
        menuLabel={t("editor.starters.menu")}
        align="start"
        trigger={t("editor.empty.startFromTemplate")}
        triggerProps={{ className: styles.hintLink }}
        items={starters.map((s) => ({ id: s.id, label: tOr(s.label, s.label), onSelect: () => onPick(s) }))}
      />
      <span>{after}</span>
    </div>
  );
}
