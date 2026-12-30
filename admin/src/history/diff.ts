import { diffWords } from "diff";
import { blockData, blockId, blockThemes, blockType, defOf, isObject } from "../content/draft";
import type { BlockDef } from "../content/draft";
import { isSpanList } from "../forms/inline/spans";

// What two revisions (or a revision and the current draft) are compared by.
export interface Comparable {
  slug: string;
  fields?: unknown;
  blocks?: unknown;
}

export type WordKind = "same" | "ins" | "del";

export interface WordPart {
  text: string;
  kind: WordKind;
}

export type PropKind = "same" | "edited" | "added" | "removed";

// One field of the page or one property of a block, with the words that changed.
export interface PropChange {
  key: string;
  kind: PropKind;
  // The value as text on each side ("" when absent).
  a: string;
  b: string;
  parts: WordPart[];
  // Set for a block's text for one theme: key is then the field it replaces there.
  theme?: string;
}

export type FieldChange = PropChange;

export type BlockKind = "same" | "edited" | "added" | "removed" | "moved";

export interface BlockChange {
  id: string;
  type: string;
  label: string;
  // "moved" means the data is the same; an edited block that also moved has `moved` set.
  kind: BlockKind;
  moved: boolean;
  // 0-based positions in A and B; -1 when the block is not there.
  from: number;
  to: number;
  props: PropChange[];
}

export interface Comparison {
  fields: FieldChange[];
  blocks: BlockChange[];
}

// Words are cut by the browser's segmenter, so Cyrillic and other scripts diff by word, not by letter.
const segmenter = typeof Intl !== "undefined" && typeof Intl.Segmenter === "function" ? new Intl.Segmenter(undefined, { granularity: "word" }) : undefined;

// Word diff of two texts; the parts joined by kind give back either side.
export function wordParts(a: string, b: string): WordPart[] {
  const changes = diffWords(a, b, segmenter ? { intlSegmenter: segmenter } : undefined);
  return changes.map((c) => ({ text: c.value, kind: c.added ? "ins" : c.removed ? "del" : "same" }));
}

// A value as the text the screens show: strings as they are, spans as their text, lists of words joined.
export function display(value: unknown): string {
  if (value === undefined || value === null) return "";
  if (typeof value === "string") return value;
  if (isSpanList(value)) return value.map((s) => s.text).join("");
  if (Array.isArray(value) && value.every((v) => typeof v === "string" || typeof v === "number")) return value.join(", ");
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return JSON.stringify(value, null, 2);
}

// A field key as a readable name: "metaDescription" and "meta_description" become "Meta description".
export function titleCase(key: string): string {
  const spaced = key.replace(/([a-z0-9])([A-Z])/g, "$1 $2").replaceAll(/[_-]+/g, " ").trim();
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

function equal(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (Array.isArray(a) && Array.isArray(b)) return a.length === b.length && a.every((v, i) => equal(v, b[i]));
  if (isObject(a) && isObject(b)) {
    const keys = Object.keys(a);
    return keys.length === Object.keys(b).length && keys.every((k) => Object.hasOwn(b, k) && equal(a[k], b[k]));
  }
  return false;
}

function propChange(key: string, a: unknown, b: unknown): PropChange {
  const da = display(a);
  const db = display(b);
  if (a === undefined && b === undefined) return { key, kind: "same", a: da, b: db, parts: [] };
  if (a === undefined) return { key, kind: "added", a: da, b: db, parts: [{ text: db, kind: "ins" }] };
  if (b === undefined) return { key, kind: "removed", a: da, b: db, parts: [{ text: da, kind: "del" }] };
  if (equal(a, b)) return { key, kind: "same", a: da, b: db, parts: [{ text: da, kind: "same" }] };
  return { key, kind: "edited", a: da, b: db, parts: wordParts(da, db) };
}

// Properties of both sides: A's order first, then what only B has.
function propsOf(a: unknown, b: unknown): PropChange[] {
  if (!isObject(a) && !isObject(b)) return [propChange("data", a, b)];
  const oa = isObject(a) ? a : {};
  const ob = isObject(b) ? b : {};
  const keys = [...Object.keys(oa), ...Object.keys(ob).filter((k) => !Object.hasOwn(oa, k))];
  return keys.map((k) => propChange(k, oa[k], ob[k]));
}

// The texts for single themes of both sides of a block, after its data.
function themeChanges(a: unknown, b: unknown): PropChange[] {
  const ta = blockThemes(a) ?? {};
  const tb = blockThemes(b) ?? {};
  const union = (x: object, y: object) => [...new Set([...Object.keys(x), ...Object.keys(y)])];
  return union(ta, tb).flatMap((theme) =>
    union(ta[theme] ?? {}, tb[theme] ?? {}).map((key) => ({ ...propChange(key, ta[theme]?.[key], tb[theme]?.[key]), theme })),
  );
}

// The changes inside one block; a side that is not there is undefined.
function blockProps(a: unknown, b: unknown): PropChange[] {
  return [...propsOf(a === undefined ? undefined : blockData(a), b === undefined ? undefined : blockData(b)), ...themeChanges(a, b)];
}

// One key per block: its id, or its position when it has none (or repeats one).
function keysOf(blocks: unknown[]): string[] {
  const seen = new Set<string>();
  return blocks.map((block, i) => {
    let key = blockId(block) ?? `#${i}`;
    if (seen.has(key)) key = `${key}#${i}`;
    seen.add(key);
    return key;
  });
}

// Keys of the blocks that kept their order relative to each other (the longest increasing run of B positions);
// every other block present on both sides has moved.
function stableKeys(aKeys: string[], bKeys: string[]): Set<string> {
  const at = new Map(bKeys.map((k, i) => [k, i]));
  const common = aKeys.filter((k) => at.has(k));
  const pos = common.map((k) => at.get(k)!);
  const len: number[] = [];
  const prev: number[] = [];
  let best = -1;
  pos.forEach((p, i) => {
    len[i] = 1;
    prev[i] = -1;
    for (let j = 0; j < i; j++) {
      if (pos[j]! < p && len[j]! + 1 > len[i]!) {
        len[i] = len[j]! + 1;
        prev[i] = j;
      }
    }
    if (best < 0 || len[i]! > len[best]!) best = i;
  });
  const out = new Set<string>();
  for (let i = best; i >= 0; i = prev[i]!) out.add(common[i]!);
  return out;
}

function listOf(v: unknown): unknown[] {
  return Array.isArray(v) ? v : [];
}

// Compares two entries: fields by key, blocks by id (Edited / Added / Removed / Moved), text word by word.
// Every field and block is listed, unchanged ones as "same", so a screen can fold them away.
export function compareEntries(a: Comparable, b: Comparable, defs: Record<string, BlockDef>): Comparison {
  const fields: FieldChange[] = [propChange("slug", a.slug, b.slug), ...propsOf(isObject(a.fields) ? a.fields : {}, isObject(b.fields) ? b.fields : {})];

  const ba = listOf(a.blocks);
  const bb = listOf(b.blocks);
  const ka = keysOf(ba);
  const kb = keysOf(bb);
  const indexA = new Map(ka.map((k, i) => [k, i]));
  const indexB = new Map(kb.map((k, i) => [k, i]));
  const stable = stableKeys(ka, kb);

  const describe = (block: unknown) => {
    const type = blockType(block) ?? "";
    return { type, label: defOf(defs, block)?.label ?? type };
  };

  const blocks: BlockChange[] = [];
  const removedAfter = new Map<string, BlockChange[]>();
  const leading: BlockChange[] = [];
  // A removed block is listed right after the nearest block before it that B still has.
  ba.forEach((block, i) => {
    const key = ka[i]!;
    if (indexB.has(key)) return;
    const change: BlockChange = { id: key, ...describe(block), kind: "removed", moved: false, from: i, to: -1, props: blockProps(block, undefined) };
    let anchor: string | undefined;
    for (let j = i - 1; j >= 0 && anchor === undefined; j--) if (indexB.has(ka[j]!)) anchor = ka[j];
    if (anchor === undefined) leading.push(change);
    else removedAfter.set(anchor, [...(removedAfter.get(anchor) ?? []), change]);
  });
  blocks.push(...leading);

  bb.forEach((block, i) => {
    const key = kb[i]!;
    const from = indexA.get(key) ?? -1;
    if (from < 0) {
      blocks.push({ id: key, ...describe(block), kind: "added", moved: false, from: -1, to: i, props: blockProps(undefined, block) });
    } else {
      const before = ba[from];
      const props = blockProps(before, block);
      const same = blockType(before) === blockType(block) && props.every((p) => p.kind === "same");
      const moved = !stable.has(key);
      blocks.push({ id: key, ...describe(block), kind: !same ? "edited" : moved ? "moved" : "same", moved, from, to: i, props });
    }
    blocks.push(...(removedAfter.get(key) ?? []));
  });

  return { fields, blocks };
}

// How many of the changes are not "same".
export function changedCount(changes: { kind: string }[]): number {
  return changes.filter((c) => c.kind !== "same").length;
}
