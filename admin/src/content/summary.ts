import type { BlockDef } from "./draft";
import { blockData, defOf, isObject } from "./draft";

// The admin's copy of the text helpers of module blocks (openholm.com/modules/blocks/text.go), so the SEO panel
// shows the description the site generates while the draft is edited. Keep the two in step.

// The text of one property value: a string, or the joined "text" of a list of spans.
function textOf(v: unknown): string {
  if (typeof v === "string") return v;
  if (!Array.isArray(v)) return "";
  return v.map((span) => (isObject(span) && typeof span["text"] === "string" ? span["text"] : "")).join("");
}

// Properties that hold text, in schema order: "spans" and those marked "x-openholm-text": true; and, as "items[].title",
// the marked properties (and "spans", as in a list's items) of the objects inside a top-level array.
function textProps(schema: unknown): string[] {
  const props = isObject(schema) && isObject(schema["properties"]) ? schema["properties"] : {};
  const out: string[] = [];
  for (const [name, p] of Object.entries(props)) {
    if (name === "spans" || (isObject(p) && p["x-openholm-text"] === true)) out.push(name);
    const item = isObject(p) && isObject(p["items"]) && isObject(p["items"]["properties"]) ? p["items"]["properties"] : {};
    for (const [sub, sp] of Object.entries(item)) {
      if (sub === "spans" || (isObject(sp) && sp["x-openholm-text"] === true)) out.push(`${name}[].${sub}`);
    }
  }
  return out;
}

// The trimmed non-empty text at paths (textProps); consecutive paths of one array are read item by item, so an item's
// texts stay together.
function textParts(data: Record<string, unknown>, paths: string[]): string[] {
  const parts: string[] = [];
  const add = (v: unknown) => {
    const s = textOf(v).trim();
    if (s !== "") parts.push(s);
  };
  for (let i = 0; i < paths.length; ) {
    const at = paths[i]!.indexOf("[].");
    if (at < 0) {
      add(data[paths[i]!]);
      i++;
      continue;
    }
    const arr = paths[i]!.slice(0, at);
    let j = i;
    while (j < paths.length && paths[j]!.startsWith(`${arr}[].`)) j++;
    const items = data[arr];
    for (const item of Array.isArray(items) ? items : []) {
      if (!isObject(item)) continue;
      for (const p of paths.slice(i, j)) add(item[p.slice(arr.length + 3)]);
    }
    i = j;
  }
  return parts;
}

// Per block with text, its trimmed non-empty text properties in schema order; blocks of unknown types skipped.
function textsOf(blocks: unknown[], defs: Record<string, BlockDef>): string[][] {
  const out: string[][] = [];
  for (const block of blocks) {
    const def = defOf(defs, block);
    if (!def) continue;
    const raw = blockData(block);
    const parts = textParts(isObject(raw) ? raw : {}, textProps(def.schema));
    if (parts.length > 0) out.push(parts);
  }
  return out;
}

// Within a block its text properties one per line; blocks joined by a blank line.
export function plainOf(blocks: unknown[], defs: Record<string, BlockDef>): string {
  return textsOf(blocks, defs)
    .map((parts) => parts.join("\n"))
    .join("\n\n");
}

// At most n characters of text on one line: when longer it is cut at a word boundary (inside a single long word,
// within the word) and `tail` is added, the tail included in n.
export function cutText(text: string, n: number, tail = "…"): string {
  const one = text.split(/\s+/).filter(Boolean).join(" ");
  const chars = [...one];
  if (n <= 0) return "";
  if (chars.length <= n) return one;
  const room = n - [...tail].length;
  let cut = chars.slice(0, room);
  if (chars[room] !== " ") {
    const i = cut.lastIndexOf(" ");
    if (i > 0) cut = cut.slice(0, i);
  }
  return cut.join("").trimEnd() + tail;
}

// summary … 160 of the site (blocks.Module.Summary), the description used when a page has none: every text property is
// a piece, pieces joined by ". " (by " " when the previous one ends in .!?…:;); when cut, trailing " .,;:" is dropped
// before the "…". summary.fixture.json is shared with the Go tests.
export function summaryOf(blocks: unknown[], defs: Record<string, BlockDef>, n = 160): string {
  let text = "";
  for (const piece of textsOf(blocks, defs).flat()) {
    if (text !== "") text += /[.!?…:;]$/u.test(text) ? " " : ". ";
    text += piece.split(/\s+/).filter(Boolean).join(" ");
  }
  if (n <= 0) return "";
  if (lengthOf(text) <= n) return text;
  return cutText(text, n).slice(0, -1).replace(/[ .,;:]+$/u, "") + "…";
}

// Characters as the site counts them (code points).
export const lengthOf = (s: string) => [...s].length;
