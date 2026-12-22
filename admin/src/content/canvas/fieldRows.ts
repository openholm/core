import type { Kind } from "../../forms/fields";
import { kindOf } from "../../forms/fields";
import { fieldLabel, orderedNames } from "../../forms/labels";
import { hiddenNames } from "../../forms/visible";
import { child } from "../../forms/pointer";
import type { Schema } from "../../forms/resolve";
import { resolveSchema } from "../../forms/resolve";
import { t, tOr } from "../../i18n/t";
import { isMediaValue } from "../../media/MediaField";
import { textOf } from "./cardSummary";

export type RowValue =
  | { kind: "text"; text: string }
  | { kind: "media"; pid: string; alt: string }
  | { kind: "form"; id: number }
  | { kind: "empty"; required: boolean }
  | { kind: "default"; text: string }
  // The list's own label, for the row's accessible name.
  | { kind: "more"; count: number; list: string };

// One line under a closed block card (Edit mode).
export interface FieldRow {
  // Stable React key: the pointer, "more:<list pointer>" for the more row.
  key: string;
  // "" for the more row.
  label: string;
  // Inside the block's data: "/title", "/items/0", "/items/5".
  pointer: string;
  value: RowValue;
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function propsOf(schema: Schema): Record<string, unknown> {
  return isObject(schema["properties"]) ? schema["properties"] : {};
}

function countText(n: number): string {
  return n === 1 ? t("editor.card.itemsOne") : t("editor.card.items", { n });
}

// An enum value as the form's select names it ("x-openholm-enum-labels", which may name a module string).
function enumText(schema: Schema, v: unknown): string {
  const names = isObject(schema["x-openholm-enum-labels"]) ? schema["x-openholm-enum-labels"] : {};
  const name = names[String(v)];
  return typeof name === "string" ? tOr(name, name) : String(v);
}

// A scalar value as text; "" when it holds nothing to read.
function scalarText(kind: Kind, schema: Schema, v: unknown): string {
  if (v === undefined || v === null) return "";
  if (kind === "select" || kind === "choice" || kind === "segmented") return v === "" ? "" : enumText(schema, v);
  if (typeof v === "boolean") return v ? t("editor.rows.yes") : t("editor.rows.no");
  if (typeof v === "number") return Number.isFinite(v) ? String(v) : "";
  return textOf(v);
}

// The readable parts of an object (a button: label, href; a list item), in form order with the fields marked
// "x-openholm-text" first, so machine values (anchors, addresses) never push the words out of the clamp; nested lists are
// counted, enum keys with no label (an icon name, a layout keyword) are left out.
function partsOf(root: Schema, schema: Schema | null, value: Record<string, unknown>): string[] {
  const props = schema ? propsOf(schema) : {};
  const names = schema && Object.keys(props).length > 0 ? orderedNames(schema) : Object.keys(value);
  const hidden = schema ? hiddenNames(root, schema, value) : null;
  const words: string[] = [];
  const rest: string[] = [];
  for (const name of names) {
    if (hidden?.has(name)) continue;
    const v = value[name];
    const sub = resolveSchema(root, props[name]) ?? {};
    const into = sub["x-openholm-text"] === true ? words : rest;
    if (Array.isArray(v)) {
      if (v.length === 0) continue;
      const kind = kindOf({ root }, sub);
      into.push(kind === "spans" ? textOf(v) : countText(v.length));
    } else if (isObject(v)) {
      if (!isMediaValue(v)) into.push(...partsOf(root, resolveSchema(root, sub), v));
    } else if (typeof v !== "boolean") {
      const kind = kindOf({ root }, sub);
      const labels = isObject(sub["x-openholm-enum-labels"]) ? sub["x-openholm-enum-labels"] : {};
      const isEnum = kind === "select" || kind === "choice" || kind === "segmented";
      if (isEnum && typeof labels[String(v)] !== "string") continue;
      into.push(scalarText(kind, sub, v));
    }
  }
  return [...words, ...rest].filter((p) => p !== "");
}

// The first media value inside an object, for a list item that holds only a picture.
function mediaIn(value: Record<string, unknown>): RowValue | null {
  for (const v of Object.values(value)) {
    if (isMediaValue(v)) return { kind: "media", pid: v.id, alt: v.alt ?? "" };
  }
  return null;
}

// One item of a list of objects: its texts joined, else its picture.
function itemValue(root: Schema, itemSchema: Schema | null, item: unknown): RowValue {
  if (!isObject(item)) {
    const text = textOf(item);
    return text === "" ? { kind: "empty", required: false } : { kind: "text", text };
  }
  // A gallery item is the picture itself: its id and alt are not texts.
  if (isMediaValue(item)) return { kind: "media", pid: item.id, alt: item.alt ?? "" };
  const parts = partsOf(root, itemSchema, item);
  if (parts.length > 0) return { kind: "text", text: parts.join(" · ") };
  return mediaIn(item) ?? { kind: "empty", required: false };
}

// The value of a single-row field; null when it holds nothing.
function valueOf(root: Schema, kind: Kind, schema: Schema, v: unknown): RowValue | null {
  if (kind === "media") return isMediaValue(v) ? { kind: "media", pid: v.id, alt: v.alt ?? "" } : null;
  if (kind === "form") return typeof v === "number" ? { kind: "form", id: v } : null;
  if (isObject(v)) {
    const parts = partsOf(root, schema, v);
    return parts.length > 0 ? { kind: "text", text: parts.join(" · ") } : null;
  }
  if (Array.isArray(v) && kind !== "spans") return null;
  const text = scalarText(kind, schema, v);
  return text === "" ? null : { kind: "text", text };
}

function emptyOrDefault(root: Schema, kind: Kind, schema: Schema, required: boolean): RowValue {
  if (schema["default"] !== undefined) {
    const d = valueOf(root, kind, schema, schema["default"]);
    if (d?.kind === "text") return { kind: "default", text: d.text };
  }
  return { kind: "empty", required };
}

// The rows of one top-level property.
function propRows(root: Schema, schema: Schema, name: string, v: unknown, required: boolean, limit: number): FieldRow[] {
  const pointer = child("", name);
  const kind = kindOf({ root }, schema);
  const label = fieldLabel(schema, name, kind);
  const row = (value: RowValue): FieldRow[] => [{ key: pointer, label, pointer, value }];

  if (schema["type"] === "array" && kind !== "spans") {
    const items = Array.isArray(v) ? v : [];
    if (items.length === 0) return row(emptyOrDefault(root, kind, schema, required));
    if (kind === "ref" || kind === "terms") return row({ kind: "text", text: countText(items.length) });
    const itemSchema = resolveSchema(root, schema["items"]);
    if (items.every((i) => typeof i === "string")) return row({ kind: "text", text: (items as string[]).join(", ") });
    const shown = limit > 0 ? items.slice(0, limit) : items;
    const rows: FieldRow[] = shown.map((item, i) => {
      const p = child(pointer, i);
      return { key: p, label: t("editor.rows.item", { list: label, n: i + 1 }), pointer: p, value: itemValue(root, itemSchema, item) };
    });
    if (shown.length < items.length) rows.push({ key: `more:${pointer}`, label: "", pointer: child(pointer, shown.length), value: { kind: "more", count: items.length - shown.length, list: label } });
    return rows;
  }
  if (kind === "switch") {
    if (typeof v === "boolean") return row({ kind: "text", text: scalarText(kind, schema, v) });
    return row(schema["default"] !== undefined ? emptyOrDefault(root, kind, schema, required) : { kind: "text", text: t("editor.rows.no") });
  }
  if (kind === "unsupported" && typeof v !== "string") return [];
  return row(valueOf(root, kind, schema, v) ?? emptyOrDefault(root, kind, schema, required));
}

// The rows under a closed block card: every top-level field in form order with the form's label; a list gives one
// row per item ("Questions · 1"), its first `limit` items (0: all) and then "+ M more".
export function fieldRows(schema: unknown, data: unknown, limit: number): FieldRow[] {
  if (!isObject(schema) || !isObject(data)) return [];
  const root = schema as Schema;
  const top = resolveSchema(root, root);
  if (!top) return [];
  const props = propsOf(top);
  const required = Array.isArray(top["required"]) ? top["required"] : [];
  const hidden = hiddenNames(root, top, data);
  return orderedNames(top).flatMap((name) => {
    if (hidden.has(name)) return [];
    const sub = resolveSchema(root, props[name]);
    return sub ? propRows(root, sub, name, data[name], required.includes(name), limit) : [];
  });
}
