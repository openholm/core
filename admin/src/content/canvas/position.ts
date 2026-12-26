import type { Node as PMNode } from "@tiptap/pm/model";

// Position of the top-level block at index.
export function posOf(doc: PMNode, index: number): number {
  let pos = 0;
  for (let i = 0; i < index && i < doc.childCount; i++) pos += doc.child(i).nodeSize;
  return pos;
}

// An empty paragraph nothing points to: a new block may take its place.
export const isBlankNode = (node: PMNode) => node.type.name === "paragraph" && node.content.size === 0 && typeof node.attrs["anchor"] !== "string";

// Behind the last block: before the empty paragraphs at the end, where the caret waits and which are not saved.
export function endOfBlocks(doc: PMNode): number {
  let n = doc.childCount;
  while (n > 0 && isBlankNode(doc.child(n - 1))) n--;
  return posOf(doc, n);
}
