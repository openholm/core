import type { Editor } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
import { NodeSelection, TextSelection } from "@tiptap/pm/state";
import { ArrowDown, ArrowUp, Box, Copy, Trash2 } from "lucide-react";
import { t } from "../../i18n/t";
import type { MenuItem } from "../../ui";
import { REMOVE_CARD } from "./keepCards";

// Position of the top-level block at index.
export function posOf(doc: PMNode, index: number): number {
  let pos = 0;
  for (let i = 0; i < index && i < doc.childCount; i++) pos += doc.child(i).nodeSize;
  return pos;
}

// ---- Block actions (the block menu, the card's ⋯, the preview's tag; a phone's Blocks screen, which leaves the focus,
// and with it the keyboard, alone) ----
export function moveBlock(ed: Editor, from: number, to: number, focus = true) {
  const { state, view } = ed;
  if (to < 0 || to >= state.doc.childCount || from === to) return;
  const node = state.doc.child(from);
  const at = posOf(state.doc, from);
  const tr = state.tr.delete(at, at + node.nodeSize);
  const target = posOf(tr.doc, to);
  tr.insert(target, node);
  tr.setSelection(node.isAtom ? NodeSelection.create(tr.doc, target) : TextSelection.near(tr.doc.resolve(target + 1)));
  view.dispatch(focus ? tr.scrollIntoView() : tr);
  if (focus) view.focus();
}

export function duplicateBlock(ed: Editor, index: number) {
  const { state, view } = ed;
  const node = state.doc.child(index);
  const at = posOf(state.doc, index) + node.nodeSize;
  // The copy gets a new id (from the id plugin) and no anchor: an anchor names one place on the page.
  const attrs: Record<string, unknown> = { ...node.attrs, id: null, anchor: null };
  if ("data" in attrs) attrs["data"] = structuredClone(attrs["data"]);
  view.dispatch(state.tr.insert(at, node.type.create(attrs, node.content, node.marks)));
}

export function deleteBlock(ed: Editor, index: number, focus = true) {
  const { state, view } = ed;
  const at = posOf(state.doc, index);
  const end = at + state.doc.child(index).nodeSize;
  // The document always keeps one block: the last one gives way to an empty paragraph.
  const tr = state.doc.childCount === 1 ? state.tr.replaceWith(at, end, state.schema.nodes["paragraph"]!.create()) : state.tr.delete(at, end);
  view.dispatch(tr.setMeta(REMOVE_CARD, true));
  if (focus) view.focus();
}

export interface Removed {
  node: PMNode;
  // The id of the block that stood before it; null when it was the first.
  after: string | null;
}

// Deletes a block without focus, and returns what brings it back.
export function takeBlock(ed: Editor, index: number): Removed | null {
  const { doc } = ed.state;
  if (index < 0 || index >= doc.childCount) return null;
  // A block without an id is never found again: "" sends the deleted one to the end.
  const after = index === 0 ? null : String(doc.child(index - 1).attrs["id"] ?? "");
  const removed = { node: doc.child(index), after };
  deleteBlock(ed, index, false);
  return removed;
}

// Puts a deleted block back behind the block it followed, or at the end when that one is gone. Nothing happens when it
// is there already (Undo brought it back).
export function putBackBlock(ed: Editor, { node, after }: Removed) {
  const { state, view } = ed;
  const { doc } = state;
  const id: unknown = node.attrs["id"];
  let at = after === null ? 0 : doc.content.size;
  let there = false;
  doc.forEach((n, pos) => {
    if (typeof id === "string" && n.attrs["id"] === id) there = true;
    if (after !== null && after !== "" && n.attrs["id"] === after) at = pos + n.nodeSize;
  });
  if (there) return;
  const only = doc.childCount === 1 ? doc.child(0) : null;
  // The empty paragraph that stands in for a document without blocks.
  const blank = only !== null && only.type.name === "paragraph" && only.content.size === 0 && only.attrs["anchor"] === null;
  view.dispatch(blank ? state.tr.replaceWith(0, doc.content.size, node) : state.tr.insert(at, node));
}

// The block menu's items for the block at index: a block of another theme can only be deleted, a locked one is not
// duplicated; saveGlobal, when given, saves the block (or the blocks the selection covers) as a global block.
export function blockMenuItems(ed: Editor, index: number, opts: { locked: boolean; otherTheme: boolean; saveGlobal?: () => void }): MenuItem[] {
  const del: MenuItem = { id: "delete", label: t("editor.block.delete"), icon: <Trash2 size={16} />, danger: true, onSelect: () => deleteBlock(ed, index) };
  if (opts.otherTheme) return [del];
  const last = ed.state.doc.childCount - 1;
  return [
    { id: "up", label: t("editor.block.moveUp"), icon: <ArrowUp size={16} />, disabled: index === 0, onSelect: () => moveBlock(ed, index, index - 1) },
    { id: "down", label: t("editor.block.moveDown"), icon: <ArrowDown size={16} />, disabled: index === last, onSelect: () => moveBlock(ed, index, index + 1) },
    ...(opts.locked ? [] : [{ id: "duplicate", label: t("editor.block.duplicate"), icon: <Copy size={16} />, onSelect: () => duplicateBlock(ed, index) }]),
    ...(opts.saveGlobal ? [{ id: "global", label: t("editor.global.save"), icon: <Box size={16} />, onSelect: opts.saveGlobal }] : []),
    del,
  ];
}
