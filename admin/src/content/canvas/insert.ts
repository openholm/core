import type { Node as PMNode, Schema as PMSchema } from "@tiptap/pm/model";
import { newValueFor } from "../../forms/fields";
import type { Schema } from "../../forms/SchemaForm";
import type { BlockDef, PatternDef } from "../draft";
import { blockId } from "../draft";
import { headingLevels, LIST_NODE, newBlockId, TEXT_NODE, textKindOf } from "./convert";
import { endOfBlocks, isBlankNode, posOf } from "./position";
import type { SlashItem } from "./SlashMenu";
import { starterNodes } from "./Starters";

// Where a block goes. Indexes are those of the document's top-level blocks, the same as in the saved list; "caret" is
// the block with the caret in it. The id of the block at the index, when it has one, finds it after the blocks changed.
export type Place = { at: "end" } | { at: "before" | "after" | "caret"; index: number; id?: string };

// What is added: a block type, a theme pattern (as copies) or a global block (as one reference).
export type Pick = { kind: "block"; item: SlashItem } | { kind: "pattern"; id: string } | { kind: "global"; doc: string };

// The index of the block with the id, -1 when it is gone. A block kept whole has its id in it.
function indexOfBlock(doc: PMNode, id: string): number {
  let at = -1;
  doc.forEach((node, _pos, i) => {
    if (at < 0 && (node.attrs["id"] ?? blockId(node.attrs["raw"])) === id) at = i;
  });
  return at;
}

// Where new nodes go; from < to: the empty paragraphs there give way. A block that is gone and an index
// out of range mean the end.
export function rangeOf(doc: PMNode, place: Place): { from: number; to: number } {
  const index = place.at === "end" ? -1 : place.id === undefined ? place.index : indexOfBlock(doc, place.id);
  if (place.at === "end" || index < 0 || index >= doc.childCount) return { from: endOfBlocks(doc), to: doc.content.size };
  const at = posOf(doc, index);
  const end = at + doc.child(index).nodeSize;
  if (place.at === "before") return { from: at, to: at };
  return { from: place.at === "caret" && isBlankNode(doc.child(index)) ? at : end, to: end };
}

// The nodes of a pick, with fresh ids; none when the site does not offer it (any more).
export function nodesOf(pick: Pick, schema: PMSchema, defs: Record<string, BlockDef>, patterns: PatternDef[], globalType?: string): PMNode[] {
  const card = (type: string, data: unknown) => schema.nodes["openholmBlock"]!.create({ id: newBlockId(), type, data });
  if (pick.kind === "global") return globalType === undefined ? [] : [card(globalType, { doc: pick.doc })];
  if (pick.kind === "pattern") {
    const p = patterns.find((x) => x.id === pick.id);
    return p ? starterNodes({ id: p.id, label: p.label, blocks: p.blocks }, defs).map((n) => schema.nodeFromJSON(n)) : [];
  }
  const { type, style } = pick.item;
  const def = Object.hasOwn(defs, type) ? defs[type] : undefined;
  if (!def) return [];
  const kind = textKindOf(type, defs);
  if (kind === "list") return [schema.nodes[LIST_NODE[style ?? "bullet"]]!.create({ id: newBlockId() }, schema.nodes["listItem"]!.create())];
  if (kind) return [schema.nodes[TEXT_NODE[kind]]!.create({ id: newBlockId(), ...(kind === "heading" ? { level: headingLevels(def)[0] } : {}) })];
  return [card(type, newValueFor(def.schema as Schema, def.schema as Schema))];
}
