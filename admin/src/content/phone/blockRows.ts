import type { ReactNode } from "react";
import { t } from "../../i18n/t";
import { summaryOf } from "../canvas/BlockNode";
import { textKindOf } from "../canvas/convert";
import { textOf } from "../canvas/cardSummary";
import type { BlockDef } from "../draft";
import { blockId, blockType, onlyInNote } from "../draft";
import type { CanvasGlobals } from "../globals";

// A block as a line of the Blocks screen.
export interface BlockRow {
  index: number;
  // Left out when the block has none.
  id?: string;
  key: string;
  name: string;
  // Which tested themes show the type, when not all do.
  onlyIn?: string;
  line: ReactNode;
  // False: Delete is the only thing to do with it.
  movable: boolean;
  up: boolean;
  down: boolean;
  duplicate: boolean;
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

// The start of a text block: its text, or a list's first item.
function textLine(data: unknown): string {
  if (!isObject(data)) return "";
  const items = data["items"];
  const first: unknown = Array.isArray(items) ? items[0] : data;
  return isObject(first) ? textOf(first["spans"] ?? first["text"]) : "";
}

// One row per block of the draft. What a block allows is what its menu on a desktop allows: a block of another theme,
// or a global block that is gone, can only be deleted; an unknown block and a global one are not duplicated.
export function blockRows(blocks: unknown[], defs: Record<string, BlockDef>, locked: Record<string, { label: string }>, globals?: CanvasGlobals): BlockRow[] {
  return blocks.map((block, index) => {
    const type = blockType(block);
    const data = isObject(block) ? block["data"] : undefined;
    const def = type !== undefined && Object.hasOwn(defs, type) ? defs[type] : undefined;
    const other = !def && type !== undefined && Object.hasOwn(locked, type) ? locked[type] : undefined;
    const id = blockId(block);
    const row = (name: string, line: ReactNode, movable = true, duplicate = true): BlockRow => ({
      index,
      ...(id !== undefined ? { id } : {}),
      key: id ?? `#${index}`,
      name,
      onlyIn: onlyInNote(def),
      line,
      movable,
      up: movable && index > 0,
      down: movable && index < blocks.length - 1,
      duplicate: duplicate && id !== undefined,
    });
    if (other) return row(other.label, "", false, false);
    if (!def) return row(type ?? t("editor.block.unknown"), "", true, false);
    if (def.kind === "global") {
      const doc = isObject(data) ? data["doc"] : undefined;
      const g = typeof doc === "string" ? globals?.byDoc?.get(doc) : undefined;
      if (globals?.byDoc && !g) return row(def.label, t("editor.global.notFound"), false, false);
      return row(def.label, g?.title ?? "", true, false);
    }
    if (textKindOf(type!, defs)) return row(def.label, textLine(data) || t("editor.phone.empty"));
    return row(def.label, summaryOf(def, data, true));
  });
}
