import type { JSONContent } from "@tiptap/core";
import type { Span } from "../../forms/inline/spans";
import { inlineToSpans, isSpanList, spansToInline } from "../../forms/inline/spans";
import type { BlockDef, ThemeTexts } from "../draft";
import { isThemeTexts } from "../draft";

// Block types the canvas edits as text, and the canvas node each one becomes.
export type TextKind = "paragraph" | "heading" | "quote" | "code" | "list";
export type ListStyle = "bullet" | "number";
// A list is two nodes, one per style; its items are the node "listItem".
export const LIST_NODE: Record<ListStyle, string> = { bullet: "bulletList", number: "orderedList" };
export const TEXT_NODE: Record<Exclude<TextKind, "list">, string> = { paragraph: "paragraph", heading: "heading", quote: "quote", code: "codeBlock" };
// Every property the canvas keeps for a text block; a schema or data with any other goes to a card.
const TEXT_KEYS: Record<TextKind, string[]> = {
  paragraph: ["spans"],
  heading: ["level", "spans"],
  quote: ["spans", "attribution"],
  code: ["text", "language"],
  list: ["style", "start", "items"],
};

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function propertiesOf(def: BlockDef | undefined): Record<string, unknown> | undefined {
  const schema = def?.schema;
  return isObject(schema) && isObject(schema["properties"]) ? schema["properties"] : undefined;
}

// Heading levels the schema allows: its integer enum, or minimum..maximum.
export function headingLevels(def: BlockDef | undefined): number[] {
  const level = propertiesOf(def)?.["level"];
  if (!isObject(level)) return [];
  const e = level["enum"];
  if (Array.isArray(e)) return e.filter((v): v is number => Number.isInteger(v)).sort((a, b) => a - b);
  const min = level["minimum"];
  const max = level["maximum"];
  if (!Number.isInteger(min) || !Number.isInteger(max) || (max as number) < (min as number) || (max as number) - (min as number) > 5) return [];
  return Array.from({ length: (max as number) - (min as number) + 1 }, (_, i) => (min as number) + i);
}

// How the canvas edits a block type: as text (its kind) or as a card (undefined).
export function textKindOf(type: string, defs: Record<string, BlockDef>): TextKind | undefined {
  if (!Object.hasOwn(TEXT_KEYS, type) || !Object.hasOwn(defs, type)) return undefined;
  const kind = type as TextKind;
  const props = propertiesOf(defs[type]);
  if (!props || Object.keys(props).some((k) => !TEXT_KEYS[kind].includes(k))) return undefined;
  if (kind === "heading" && headingLevels(defs[type]).length === 0) return undefined;
  // Without a style and items there is nothing for the list nodes to keep.
  if (kind === "list" && !(Object.hasOwn(props, "style") && Object.hasOwn(props, "items"))) return undefined;
  return kind;
}

function onlyKeys(data: Record<string, unknown>, keys: string[]): boolean {
  return Object.keys(data).every((k) => keys.includes(k));
}

const optionalString = (v: unknown) => v === undefined || typeof v === "string";

// A list's data: a style, a start only on a numbered list (a first number of 1 or more), and items of spans alone.
function fitsList(data: Record<string, unknown>): boolean {
  const { style, start, items } = data;
  if (style !== "bullet" && style !== "number") return false;
  if (start !== undefined && !(style === "number" && Number.isInteger(start) && (start as number) >= 1)) return false;
  return Array.isArray(items) && items.length > 0 && items.every((it) => isObject(it) && onlyKeys(it, ["spans"]) && isSpanList(it["spans"]));
}

// True when the data fits the text node exactly, so editing it as text loses nothing.
function fitsText(kind: TextKind, data: unknown, def: BlockDef | undefined): data is Record<string, unknown> {
  if (!isObject(data) || !onlyKeys(data, TEXT_KEYS[kind])) return false;
  switch (kind) {
    case "paragraph":
      return isSpanList(data["spans"]);
    case "heading":
      return isSpanList(data["spans"]) && headingLevels(def).includes(data["level"] as number);
    case "quote":
      return isSpanList(data["spans"]) && optionalString(data["attribution"]);
    case "code":
      return typeof data["text"] === "string" && optionalString(data["language"]);
    case "list":
      return fitsList(data);
  }
}

// A block in the stored shape: an object with a string type, data, and optional string id and anchor and texts for
// themes.
function parts(block: unknown) {
  if (!isObject(block) || !onlyKeys(block, ["id", "type", "data", "anchor", "themes"]) || !("data" in block)) return null;
  const { id, type, data, anchor, themes } = block;
  if (typeof type !== "string" || !optionalString(id) || !optionalString(anchor)) return null;
  if ("themes" in block && !isThemeTexts(themes)) return null;
  return { id: (id as string | undefined) ?? null, type, data, anchor: (anchor as string | undefined) ?? null, themes: themes as ThemeTexts | undefined };
}

// True when the canvas shows the block as text (not as a card).
export function isTextBlock(block: unknown, defs: Record<string, BlockDef>): boolean {
  const p = parts(block);
  if (!p) return false;
  const kind = textKindOf(p.type, defs);
  return kind !== undefined && fitsText(kind, p.data, defs[p.type]);
}

function blockToNode(block: unknown, defs: Record<string, BlockDef>): JSONContent {
  const p = parts(block);
  // Anything off the stored shape is kept whole and shown as a locked card.
  if (!p) return { type: "openholmBlock", attrs: { raw: structuredClone(block) } };
  const { id, type, data, anchor } = p;
  // The attribute is set only for a block that has texts for themes.
  const themes = p.themes ? { themes: structuredClone(p.themes) } : {};
  const kind = textKindOf(type, defs);
  if (!kind || !fitsText(kind, data, defs[type])) {
    return { type: "openholmBlock", attrs: { id, type, data: structuredClone(data), anchor, ...themes } };
  }
  if (kind === "list") {
    const items = (data["items"] as { spans: Span[] }[]).map((it) => {
      const content = spansToInline(it.spans);
      return content.length > 0 ? { type: "listItem", content } : { type: "listItem" };
    });
    // A numbered list keeps the start it had, if any; a new one from "1. " has none.
    const attrs = data["style"] === "number" ? { id, anchor, ...themes, start: data["start"] ?? null } : { id, anchor, ...themes };
    return { type: LIST_NODE[data["style"] as ListStyle], attrs, content: items };
  }
  const withContent = (attrs: Record<string, unknown>, content: JSONContent[]): JSONContent =>
    content.length > 0 ? { type: TEXT_NODE[kind], attrs: { id, anchor, ...themes, ...attrs }, content } : { type: TEXT_NODE[kind], attrs: { id, anchor, ...themes, ...attrs } };
  switch (kind) {
    case "paragraph":
      return withContent({}, spansToInline(data["spans"] as never));
    case "heading":
      return withContent({ level: data["level"] }, spansToInline(data["spans"] as never));
    case "quote":
      return withContent({ attribution: data["attribution"] ?? null }, spansToInline(data["spans"] as never));
    case "code": {
      const text = data["text"] as string;
      return withContent({ language: data["language"] ?? null }, text === "" ? [] : [{ type: "text", text }]);
    }
  }
}

// The canvas document of a block list: one top-level node per block. An empty list is one empty paragraph.
export function blocksToDoc(blocks: unknown[], defs: Record<string, BlockDef>): JSONContent {
  const content = blocks.map((b) => blockToNode(b, defs));
  return { type: "doc", content: content.length > 0 ? content : [{ type: "paragraph", attrs: { id: null, anchor: null } }] };
}

// A text block's spans; an empty one keeps one empty span (the schema wants at least one).
function spansOf(node: JSONContent): Span[] {
  const spans = inlineToSpans(node.content);
  return spans.length > 0 ? spans : [{ text: "" }];
}

function nodeToBlock(node: JSONContent): unknown {
  const attrs = (node.attrs ?? {}) as Record<string, unknown>;
  if (node.type === "openholmBlock" && attrs["raw"] !== undefined && attrs["raw"] !== null) return structuredClone(attrs["raw"]);
  let type: string;
  let data: unknown;
  switch (node.type) {
    case "paragraph":
      type = "paragraph";
      data = { spans: spansOf(node) };
      break;
    case "heading":
      type = "heading";
      data = { level: attrs["level"], spans: spansOf(node) };
      break;
    case "quote":
      type = "quote";
      data = typeof attrs["attribution"] === "string" ? { spans: spansOf(node), attribution: attrs["attribution"] } : { spans: spansOf(node) };
      break;
    case "bulletList":
    case "orderedList": {
      type = "list";
      const items = (node.content ?? []).map((item) => ({ spans: spansOf(item) }));
      data = node.type === "bulletList" ? { style: "bullet", items } : typeof attrs["start"] === "number" ? { style: "number", start: attrs["start"], items } : { style: "number", items };
      break;
    }
    case "codeBlock": {
      type = "code";
      const text = (node.content ?? []).map((c) => c.text ?? "").join("");
      data = typeof attrs["language"] === "string" ? { text, language: attrs["language"] } : { text };
      break;
    }
    default:
      type = attrs["type"] as string;
      data = structuredClone(attrs["data"]);
  }
  const block: Record<string, unknown> = {};
  if (typeof attrs["id"] === "string") block["id"] = attrs["id"];
  block["type"] = type;
  block["data"] = data;
  if (attrs["themes"] !== undefined && attrs["themes"] !== null) block["themes"] = structuredClone(attrs["themes"]);
  if (typeof attrs["anchor"] === "string") block["anchor"] = attrs["anchor"];
  return block;
}

const isBlankParagraph = (n: JSONContent) =>
  n.type === "paragraph" && (n.content ?? []).length === 0 && typeof (n.attrs as Record<string, unknown> | undefined)?.["anchor"] !== "string";

// The block list of a canvas document. Empty paragraphs at the end are where the caret waits, not blocks.
export function docToBlocks(doc: JSONContent): unknown[] {
  const nodes = [...(doc.content ?? [])];
  while (nodes.length > 0 && isBlankParagraph(nodes[nodes.length - 1]!)) nodes.pop();
  return nodes.map(nodeToBlock);
}

// A fresh block id: 10 lowercase hex characters (the server accepts ^[a-z0-9]{6,32}$).
export function newBlockId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(5));
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}
