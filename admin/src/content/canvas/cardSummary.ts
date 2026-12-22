import { isSpanList } from "../../forms/inline/spans";
import { isUnused } from "../../forms/labels";
import { hiddenNames } from "../../forms/visible";
import { resolveSchema } from "../../forms/resolve";
import type { Schema } from "../../forms/SchemaForm";
import { t } from "../../i18n/t";

// Fields that name a block or an item, tried in this order before any other text.
const HEAD_FIELDS = ["title", "headline", "heading", "name", "label"];
// A small label above the title ("$ ./audit"): never the head.
const SKIPPED = new Set(["eyebrow"]);
// An object field holding a button: its label is quoted after the head (e.g. "View catalogue").
const BUTTON_FIELDS = ["action", "link", "button"];
const MAX_NAMES = 3;
const MAX_LEN = 120;

type Props = Record<string, unknown>;

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function propsOf(root: Schema, schema: unknown): Props {
  const s = isObject(schema) ? resolveSchema(root, schema) : null;
  return s && isObject(s["properties"]) ? s["properties"] : {};
}

export function textOf(v: unknown): string {
  const text = typeof v === "string" ? v : isSpanList(v) ? v.map((s) => s.text).join("") : "";
  return text.replace(/\s+/g, " ").trim();
}

// data without the fields a condition hides.
function visibleData(root: Schema, schema: unknown, data: Record<string, unknown>): Record<string, unknown> {
  const s = resolveSchema(root, schema);
  const hidden = s ? hiddenNames(root, s, data) : null;
  return hidden && hidden.size > 0 ? Object.fromEntries(Object.entries(data).filter(([k]) => !hidden.has(k))) : data;
}

// The first non-empty text among HEAD_FIELDS, else the first non-empty text field in schema order (not eyebrow).
function headOf(props: Props, data: Record<string, unknown>): string {
  for (const name of HEAD_FIELDS) {
    const line = textOf(data[name]);
    if (line !== "") return line;
  }
  for (const name of Object.keys(props)) {
    if (SKIPPED.has(name) || HEAD_FIELDS.includes(name)) continue;
    const line = textOf(data[name]);
    if (line !== "") return line;
  }
  return "";
}

function buttonOf(data: Record<string, unknown>): string {
  for (const name of BUTTON_FIELDS) {
    const v = data[name];
    if (!isObject(v)) continue;
    const label = textOf(v["label"]) || textOf(v["text"]);
    if (label !== "") return `«${label}»`;
  }
  return "";
}

// "3 items: Shopify, WooCommerce, Magento" for the first top-level list of objects with an item.
function listOf(root: Schema, props: Props, data: Record<string, unknown>): string {
  for (const [name, prop] of Object.entries(props)) {
    const v = data[name];
    // Spans are text, not a list.
    if (!Array.isArray(v) || v.length === 0 || !v.every(isObject) || isSpanList(v)) continue;
    const itemSchema = isObject(prop) ? resolveSchema(root, prop) : null;
    const itemProps = propsOf(root, itemSchema?.["items"]);
    const names = v.slice(0, MAX_NAMES).map((item) => headOf(itemProps, visibleData(root, itemSchema?.["items"], item))).filter((n) => n !== "");
    const count = v.length === 1 ? t("editor.card.itemsOne") : t("editor.card.items", { n: v.length });
    if (names.length === 0) return count;
    return `${count}: ${names.join(", ")}${v.length > MAX_NAMES ? ", …" : ""}`;
  }
  return "";
}

// One line about a block card: its head and button, then its first list; at most 120 characters.
export function cardSummary(schema: unknown, data: unknown): string {
  if (!isObject(data) || !isObject(schema)) return "";
  const root = schema as Schema;
  // Fields the site's theme does not use and those a condition hides are left out, as the form leaves them out.
  const all = propsOf(root, root);
  const props = Object.fromEntries(Object.entries(all).filter(([, p]) => !isUnused(p)));
  const shown = Object.fromEntries(Object.entries(visibleData(root, root, data)).filter(([k]) => !Object.hasOwn(all, k) || !isUnused(all[k])));
  const line = [headOf(props, shown), buttonOf(shown), listOf(root, props, shown)].filter((p) => p !== "").join(" · ");
  return line.length > MAX_LEN ? `${line.slice(0, MAX_LEN - 1)}…` : line;
}
