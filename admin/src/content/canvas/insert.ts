import type { Node as PMNode, Schema as PMSchema } from "@tiptap/pm/model";
import { newValueFor } from "../../forms/fields";
import type { Schema } from "../../forms/SchemaForm";
import type { BlockDef, PatternDef } from "../draft";
import { posOf } from "./blockMenu";
import { headingLevels, LIST_NODE, newBlockId, TEXT_NODE, textKindOf } from "./convert";
import type { SlashItem } from "./SlashMenu";
import { starterNodes } from "./Starters";

// Where a block goes. Indexes are those of the document's top-level blocks, the same as in the saved list; "caret" is
// the block with the caret in it.
export type Place = { at: "end" } | { at: "before" | "after" | "caret"; index: number };

// What is added: a block type, a theme pattern (as copies) or a global block (as one reference).
export type Pick = { kind: "block"; item: SlashItem } | { kind: "pattern"; id: string } | { kind: "global"; doc: string };

// An empty paragraph nothing points to: a new block may take its place.
export const isBlankNode = (node: PMNode) => node.type.name === "paragraph" && node.content.size === 0 && typeof node.attrs["anchor"] !== "string";

// Where new nodes go; from < to: the empty paragraphs there give way. An index out of range means the end.
export function rangeOf(doc: PMNode, place: Place): { from: number; to: number } {
  if (place.at === "end" || place.index < 0 || place.index >= doc.childCount) {
    let first = doc.childCount;
    while (first > 0 && isBlankNode(doc.child(first - 1))) first--;
    return { from: posOf(doc, first), to: doc.content.size };
  }
  const at = posOf(doc, place.index);
  const end = at + doc.child(place.index).nodeSize;
  if (place.at === "before") return { from: at, to: at };
  return { from: place.at === "caret" && isBlankNode(doc.child(place.index)) ? at : end, to: end };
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
