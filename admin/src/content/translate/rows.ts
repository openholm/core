import type { components } from "../../api/schema";
import { humanize, kindOf } from "../../forms/fields";
import { isUnused } from "../../forms/labels";
import { hiddenNames } from "../../forms/visible";
import { child, escapeToken, tokens } from "../../forms/pointer";
import type { Schema } from "../../forms/resolve";
import { resolveSchema } from "../../forms/resolve";
import type { Comparison } from "../../history/diff";
import { t, tOr } from "../../i18n/t";
import type { BlockDef } from "../draft";
import { blockData, blockThemes, blockType, defOf, isObject, sharedFields, themeTextFields } from "../draft";

export type RowKind = "text" | "rich" | "other";

// One field of the side-by-side screen: the source value on the left, the target's on the right.
export interface Row {
  // JSON pointer into the entry: "/fields/title", "/blocks/2/data/spans".
  key: string;
  // "Fields", "Block 2 · Paragraph", or the shared group's title.
  group: string;
  label: string;
  kind: RowKind;
  source: unknown;
  target: unknown;
  // Owned by the default language's row: shown once, read-only.
  shared: boolean;
  // The value's schema and the schema its $refs resolve against, so the screen renders the editor's own control.
  schema: Schema;
  root: Schema;
  required: boolean;
}

// Both sides blocks differ in count or type: no block rows, the field rows (and shared ones) only.
export interface Mismatch {
  mismatch: true;
  rows: Row[];
}

// What a side is read from: an entry, or a revision of one.
export interface Side {
  fields?: unknown;
  blocks?: unknown;
}

type Collection = Pick<components["schemas"]["ManifestCollection"], "fields" | "blocks">;

// Plain objects are opened into their properties this deep ("SEO · SEO title"); deeper ones stay one row.
const MAX_DEPTH = 3;

function isEmpty(v: unknown): boolean {
  if (v === undefined || v === null || v === "") return true;
  if (Array.isArray(v)) return v.length === 0;
  return isObject(v) && Object.keys(v).length === 0;
}

function rowKind(root: Schema, schema: Schema): RowKind | "object" {
  const kind = kindOf({ root }, schema);
  if (kind === "text" || kind === "textarea") return "text";
  if (kind === "spans") return "rich";
  return kind === "object" ? "object" : "other";
}

// The label the editor's form gives the field: its module string, its schema title, else its name.
function labelOf(schema: Schema, name: string, kind: RowKind | "object"): string {
  const title = typeof schema["title"] === "string" ? schema["title"] : kind === "rich" ? t("forms.spans.label") : humanize(name);
  return tOr(schema["x-openholm-label"], title);
}

function requiredIn(schema: Schema, name: string): boolean {
  return Array.isArray(schema["required"]) && schema["required"].includes(name);
}

// The fields of an object their condition hides on both sides; one that shows on either side keeps its row.
function hiddenOnBoth(root: Schema, schema: Schema, source: unknown, target: unknown): Set<string> {
  const there = hiddenNames(root, schema, target);
  return new Set([...hiddenNames(root, schema, source)].filter((name) => there.has(name)));
}

interface Walk {
  root: Schema;
  group: string;
  out: Row[];
}

// One property: a row, or the rows of its properties for a plain object. A value empty on both sides has none.
function walk(w: Walk, parent: Schema, name: string, pointer: string, prefix: string, source: unknown, target: unknown, depth: number) {
  const props = parent["properties"];
  const schema = isObject(props) ? resolveSchema(w.root, props[name]) : null;
  if (!schema) return;
  const kind = rowKind(w.root, schema);
  const own = labelOf(schema, name, kind);
  const label = prefix ? `${prefix} · ${own}` : own;
  if (kind === "object" && depth < MAX_DEPTH) {
    const src = isObject(source) ? source : {};
    const tgt = isObject(target) ? target : {};
    const hidden = hiddenOnBoth(w.root, schema, src, tgt);
    for (const key of Object.keys(schema["properties"] as Record<string, unknown>)) {
      if (hidden.has(key)) continue;
      walk(w, schema, key, child(pointer, key), label, src[key], tgt[key], depth + 1);
    }
    return;
  }
  if (isEmpty(source) && isEmpty(target)) return;
  w.out.push({
    key: pointer,
    group: w.group,
    label,
    kind: kind === "object" ? "other" : kind,
    source,
    target,
    shared: false,
    schema,
    root: w.root,
    required: requiredIn(parent, name),
  });
}

function listOf(v: unknown): unknown[] {
  return Array.isArray(v) ? v : [];
}

function fieldsOf(side: Side): Record<string, unknown> {
  return isObject(side.fields) ? side.fields : {};
}

// The target's blocks are not the source's: another count, or another type somewhere.
export function blocksMismatch(source: Side, target: Side): boolean {
  const a = listOf(source.blocks);
  const b = listOf(target.blocks);
  return a.length !== b.length || a.some((block, i) => blockType(block) !== blockType(b[i]));
}

// A row per theme that has a text of its own for the block field name on either side, below the field's row. themes
// name them (manifest site.themes), in that order; a theme they lack comes after, under its id.
function themeRows(w: Walk, parent: Schema, name: string, at: string, source: unknown, target: unknown, themes: { id: string; name: string }[]) {
  const props = parent["properties"] as Record<string, unknown>;
  const schema = resolveSchema(w.root, props[name]);
  if (!schema) return;
  const a = blockThemes(source) ?? {};
  const b = blockThemes(target) ?? {};
  const known = themes.map((th) => th.id);
  const others = [...new Set([...Object.keys(a), ...Object.keys(b)])].filter((id) => !known.includes(id)).sort();
  for (const id of [...known, ...others]) {
    const from = a[id]?.[name];
    const to = b[id]?.[name];
    if (isEmpty(from) && isEmpty(to)) continue;
    w.out.push({
      key: `${at}/themes/${escapeToken(id)}/${escapeToken(name)}`,
      group: w.group,
      label: `${labelOf(schema, name, "text")} · ${t("translate.onlyIn", { theme: themes.find((th) => th.id === id)?.name ?? id })}`,
      kind: "text",
      source: from,
      target: to,
      shared: false,
      schema,
      root: w.root,
      required: false,
    });
  }
}

// The rows of the screen, in the source's order: the top fields (schema order), each block's fields (group
// "Block N · <label>"), then the shared fields (shared: true). When the blocks do not match, the field rows only.
export function buildRows(source: Side, target: Side, coll: Collection, themes: { id: string; name: string }[] = []): Row[] | Mismatch {
  const fieldsSchema = (isObject(coll.fields) ? coll.fields : {}) as Schema;
  const top = resolveSchema(fieldsSchema, fieldsSchema) ?? {};
  const props = isObject(top["properties"]) ? top["properties"] : {};
  const shared = sharedFields(top);
  const src = fieldsOf(source);
  const tgt = fieldsOf(target);

  const fields: Row[] = [];
  const sharedRows: Row[] = [];
  const hidden = hiddenOnBoth(fieldsSchema, top, src, tgt);
  const sharedGroup = t("translate.shared.title");
  for (const name of Object.keys(props)) {
    if (hidden.has(name)) continue;
    if (isUnused(props[name])) continue; // the site's theme does not use it
    const pointer = `/fields/${escapeToken(name)}`;
    if (!shared.includes(name)) {
      walk({ root: fieldsSchema, group: t("translate.group.fields"), out: fields }, top, name, pointer, "", src[name], tgt[name], 0);
      continue;
    }
    const schema = resolveSchema(fieldsSchema, props[name]);
    if (!schema || (isEmpty(src[name]) && isEmpty(tgt[name]))) continue;
    sharedRows.push({
      key: pointer,
      group: sharedGroup,
      label: labelOf(schema, name, "other"),
      kind: "other",
      source: src[name],
      target: tgt[name],
      shared: true,
      schema,
      root: fieldsSchema,
      required: requiredIn(top, name),
    });
  }

  if (blocksMismatch(source, target)) return { mismatch: true, rows: [...fields, ...sharedRows] };

  const defs = coll.blocks as Record<string, BlockDef>;
  const targetBlocks = listOf(target.blocks);
  const blocks: Row[] = [];
  listOf(source.blocks).forEach((block, i) => {
    const def = defOf(defs, block);
    if (!def || !isObject(def.schema)) return;
    const root = def.schema as Schema;
    const schema = resolveSchema(root, root) ?? {};
    const blockProps = schema["properties"];
    if (!isObject(blockProps)) return;
    const a = blockData(block);
    const b = blockData(targetBlocks[i]);
    const w = { root, group: t("translate.group.block", { n: i + 1, label: def.label }), out: blocks };
    const hiddenHere = hiddenOnBoth(root, schema, a, b);
    const themed = def.themeOwn ? [] : themeTextFields(schema);
    for (const key of Object.keys(blockProps)) {
      if (hiddenHere.has(key) || isUnused(blockProps[key])) continue;
      walk(w, schema, key, `/blocks/${i}/data/${escapeToken(key)}`, "", isObject(a) ? a[key] : undefined, isObject(b) ? b[key] : undefined, 0);
      if (themed.includes(key)) themeRows(w, schema, key, `/blocks/${i}`, block, targetBlocks[i], themes);
    }
  });
  return [...fields, ...blocks, ...sharedRows];
}

// The value at a pointer ("/fields/seo/title"); undefined when the path is not there.
export function getAt(doc: unknown, pointer: string): unknown {
  let cur: unknown = doc;
  for (const token of tokens(pointer) ?? []) {
    if (Array.isArray(cur)) cur = cur[Number(token)];
    else if (isObject(cur)) cur = cur[token];
    else return undefined;
  }
  return cur;
}

// A copy of doc with value at pointer; only the objects and lists on the path are copied, the rest is shared.
// undefined removes the key.
export function setAt<T>(doc: T, pointer: string, value: unknown): T {
  const path = tokens(pointer) ?? [];
  const put = (node: unknown, i: number): unknown => {
    if (i === path.length) return value;
    const token = path[i]!;
    if (Array.isArray(node)) {
      const copy = [...node];
      copy[Number(token)] = put(node[Number(token)], i + 1);
      return copy;
    }
    const obj = isObject(node) ? { ...node } : {};
    const next = put(obj[token], i + 1);
    if (next === undefined) delete obj[token];
    else obj[token] = next;
    return obj;
  };
  return put(doc, 0) as T;
}

// The pointers a comparison of two source revisions marks as changed: edited or added top fields, and the edited
// properties or whole added blocks at their position in the newer revision.
export function changedKeys(cmp: Comparison): string[] {
  const out: string[] = [];
  for (const f of cmp.fields) {
    if (f.key !== "slug" && f.kind !== "same") out.push(`/fields/${escapeToken(f.key)}`);
  }
  for (const b of cmp.blocks) {
    if (b.to < 0) continue;
    if (b.kind === "added") {
      out.push(`/blocks/${b.to}`);
      continue;
    }
    if (b.kind !== "edited") continue;
    for (const p of b.props) {
      if (p.kind === "same") continue;
      // A block whose data is not an object compares as one "data" property.
      if (p.theme !== undefined) out.push(`/blocks/${b.to}/themes/${escapeToken(p.theme)}/${escapeToken(p.key)}`);
      else out.push(p.key === "data" ? `/blocks/${b.to}` : `/blocks/${b.to}/data/${escapeToken(p.key)}`);
    }
  }
  return out;
}

// A row is changed when its pointer or one above it is.
export function isChanged(key: string, changed: string[]): boolean {
  return changed.some((p) => key === p || key.startsWith(`${p}/`));
}
