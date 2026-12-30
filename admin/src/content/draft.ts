import { shownPointers } from "../forms/fields";
import { orderedNames } from "../forms/labels";
import { tokens } from "../forms/pointer";
import type { FieldErrors, Schema } from "../forms/SchemaForm";
import { validate } from "../forms/validate";
import { t, tOr } from "../i18n/t";
import { blocksToDoc, docToBlocks, isTextBlock } from "./canvas/convert";
import type { Entry } from "./useEntry";

export interface Draft {
  slug: string;
  fields: Record<string, unknown>;
  // Blocks as stored: {id, type, data, anchor?}. Unknown blocks are never touched, so they save unchanged.
  blocks: unknown[];
}

export interface BlockDef {
  label: string;
  schema: unknown;
  // The block type's icon (one of the core's BlockIcons) and "/" menu group; absent: the generic icon, Sections.
  icon?: string;
  group?: "text" | "media" | "sections";
  // "global": the block places a global block (data {doc}); it is not in the "/" menu's Blocks list.
  kind?: "global";
  // The tested themes that show the type, set while a theme test runs and not all of them do.
  onlyIn?: string[];
  // Theme id to the text fields that tested theme does not use, set while a theme test runs.
  unusedBy?: Record<string, string[]>;
  // A block type of the theme: it takes no text for a theme.
  themeOwn?: boolean;
}

// "Only in Vantage" for such a type, else undefined.
export function onlyInNote(def: BlockDef | undefined): string | undefined {
  return def?.onlyIn?.length ? t("editor.onlyIn", { themes: def.onlyIn.join(", ") }) : undefined;
}

// A block type of a theme the site no longer uses (the manifest's unavailableBlocks): kept, shown locked.
export interface UnavailableDef {
  theme: string;
  themeName: string;
  label: string;
}

// A module block type the site's theme does not render (the manifest's unsupportedBlocks): kept, shown locked.
export interface UnsupportedDef {
  label: string;
}

// A block pattern of the site's theme (the manifest's patterns): blocks without ids inserted, as copies, at the cursor.
export interface PatternDef {
  id: string;
  // An admin string key, or the text itself.
  label: string;
  // The menu's sub line, a string key or the text; empty: the blocks summed up.
  description: string;
  // [{type, data}]
  blocks: unknown[];
}

// A page starter of the site's theme (the manifest's starters): blocks without ids an empty page can start from.
export interface StarterDef {
  id: string;
  // An admin string key, or the text itself.
  label: string;
  // [{type, data}]
  blocks: unknown;
}

export function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

export function blockType(block: unknown): string | undefined {
  return isObject(block) && typeof block["type"] === "string" ? block["type"] : undefined;
}

export function blockData(block: unknown): unknown {
  return isObject(block) ? block["data"] : undefined;
}

// A block's texts for single themes: theme id -> field -> text.
export type ThemeTexts = Record<string, Record<string, string>>;

export function isThemeTexts(v: unknown): v is ThemeTexts {
  return isObject(v) && Object.values(v).every((texts) => isObject(texts) && Object.values(texts).every((s) => typeof s === "string"));
}

export function blockThemes(block: unknown): ThemeTexts | undefined {
  const themes = isObject(block) ? block["themes"] : undefined;
  return isThemeTexts(themes) ? themes : undefined;
}

// The top-level text fields that take a text for a theme, in form order (orderedNames).
export function themeTextFields(schema: Schema): string[] {
  const props = isObject(schema["properties"]) ? schema["properties"] : {};
  return orderedNames(schema).filter((name) => {
    const p = props[name];
    return isObject(p) && p["type"] === "string" && (p["x-openholm-text"] === true || p["x-openholm-theme-text"] === true);
  });
}

export function blockId(block: unknown): string | undefined {
  return isObject(block) && typeof block["id"] === "string" ? block["id"] : undefined;
}

// The definition of a block type, or undefined when this build does not know it.
export function defOf(defs: Record<string, BlockDef>, block: unknown): BlockDef | undefined {
  const type = blockType(block);
  return type !== undefined && Object.hasOwn(defs, type) ? defs[type] : undefined;
}

// The field holding the meta description, which the SEO section edits, and its label for the hint.
export interface MetaField {
  name: string;
  label: string;
}

export interface DocFields {
  rest: Schema | null;
  // The field edited as the lead line under the title: the top-level string field marked "x-openholm-widget": "lead"
  // (a post's summary), else `description` when the schema has a string one; null for none.
  lead: LeadField | null;
  seo: Schema | null;
  meta: MetaField | null;
}

// The lead line of the canvas: the field it edits and its texts (module strings by key, the schema's own as fallback).
export interface LeadField {
  name: string;
  // Its label ("Summary"); empty for `description`, which the canvas names itself.
  label: string;
  // "x-openholm-placeholder" (a string key) of a marked field; empty: the canvas's own.
  placeholder: string;
  // "x-openholm-help" (a string key), else the schema's description; empty: the canvas's own.
  hint: string;
}

// The fields the canvas edits itself — the title, and the lead line (a field marked "x-openholm-widget": "lead", else
// `description` when the schema has a string one) — the `seo` object the SEO section edits (module seo's fragment,
// null when the type has none), the meta description field (descriptionField from the manifest, else `description`;
// null when the schema has no such string field, so the SEO section never writes a field the type does not allow),
// and the schema of the rest for the panel: null when nothing is left, the whole schema when it cannot be split ($ref).
export function docFields(schema: Schema, titleField: string, descriptionField = ""): DocFields {
  const props = schema["properties"];
  if (schema["$ref"] !== undefined || !isObject(props)) return { rest: schema, lead: null, seo: null, meta: null };
  const stringField = (name: string) => {
    const prop = Object.hasOwn(props, name) ? props[name] : undefined;
    return isObject(prop) && prop["type"] === "string" ? prop : null;
  };
  const str = (v: unknown) => (typeof v === "string" ? v : "");
  const marked = Object.keys(props).find((name) => name !== titleField && stringField(name)?.["x-openholm-widget"] === "lead");
  let lead: LeadField | null = null;
  if (marked !== undefined) {
    const prop = stringField(marked)!;
    lead = {
      name: marked,
      label: tOr(prop["x-openholm-label"], str(prop["title"]) || marked),
      placeholder: tOr(prop["x-openholm-placeholder"], ""),
      hint: tOr(prop["x-openholm-help"], str(prop["description"])),
    };
  } else if (stringField("description") !== null) {
    lead = { name: "description", label: "", placeholder: "", hint: "" };
  }
  const seoProp = props["seo"];
  const seo = isObject(seoProp) && seoProp["type"] === "object" && isObject(seoProp["properties"]) ? seoProp : null;
  const metaName = descriptionField || "description";
  const metaProp = stringField(metaName);
  const meta = metaProp === null ? null : { name: metaName, label: tOr(metaProp["x-openholm-label"], typeof metaProp["title"] === "string" ? metaProp["title"] : metaName) };
  const shown = (name: string) => name === titleField || name === lead?.name || (seo !== null && name === "seo");
  const rest = Object.fromEntries(Object.entries(props).filter(([name]) => !shown(name)));
  if (Object.keys(rest).length === 0) return { rest: null, lead, seo, meta };
  const required = Array.isArray(schema["required"]) ? schema["required"].filter((n) => Object.hasOwn(rest, String(n))) : [];
  return { rest: { ...schema, properties: rest, required }, lead, seo, meta };
}

// The type label of the block with this id ("Hero"), for the preview's tag.
export function labelOfBlock(blocks: unknown[], id: string, defs: Record<string, BlockDef>): string {
  const block = blocks.find((b) => blockId(b) === id);
  return defOf(defs, block)?.label ?? blockType(block) ?? t("editor.block.unknown");
}

// The blocks pass through the canvas conversion once, so the draft compares equal to what the canvas reports.
export function seedDraft(entry: Entry | undefined, defs: Record<string, BlockDef>): Draft {
  const blocks = Array.isArray(entry?.blocks) ? (entry.blocks as unknown[]) : [];
  return {
    slug: entry?.slug ?? "",
    fields: isObject(entry?.fields) ? entry.fields : {},
    blocks: docToBlocks(blocksToDoc(blocks, defs)),
  };
}

// What goes over the wire. A type without blocks (manifest hasBlocks false: terms, authors) sends none.
export function payloadOf(d: Draft, withBlocks = true): { slug: string; fields: Record<string, unknown>; blocks?: unknown[] } {
  return withBlocks ? { slug: d.slug, fields: d.fields, blocks: d.blocks } : { slug: d.slug, fields: d.fields };
}

// The top-level fields of a type's schema marked "x-openholm-shared": one value per document, owned by the row in the
// site's default language.
export function sharedFields(schema: unknown): string[] {
  const props = isObject(schema) ? schema["properties"] : undefined;
  if (!isObject(props)) return [];
  return Object.keys(props).filter((name) => {
    const prop = props[name];
    return isObject(prop) && prop["x-openholm-shared"] === true;
  });
}

// A translation's payload without the shared fields: the server refuses a value there that differs from the default
// language's, and reads them from that row anyway.
export function withoutShared<P extends { fields: Record<string, unknown> }>(payload: P, shared: string[]): P {
  if (shared.length === 0) return payload;
  const fields = Object.fromEntries(Object.entries(payload.fields).filter(([name]) => !shared.includes(name)));
  return { ...payload, fields };
}

export function snapshotOf(d: Draft): string {
  return JSON.stringify(payloadOf(d));
}

const SLUG = /^[a-z0-9]+(-[a-z0-9]+)*$/;

// Ukrainian (and Russian) letters in Latin for an address, after the Ukrainian national system. The same table as
// the server's (openholm.com/core/slug/slug.go): a title gets the same address in the admin and on the server.
const TRANSLIT = new Map<string, string>([
  ["а", "a"], ["б", "b"], ["в", "v"], ["г", "h"], ["ґ", "g"], ["д", "d"], ["е", "e"], ["є", "ie"], ["ж", "zh"], ["з", "z"], ["и", "y"],
  ["і", "i"], ["ї", "i"], ["й", "i"], ["к", "k"], ["л", "l"], ["м", "m"], ["н", "n"], ["о", "o"], ["п", "p"], ["р", "r"], ["с", "s"],
  ["т", "t"], ["у", "u"], ["ф", "f"], ["х", "kh"], ["ц", "ts"], ["ч", "ch"], ["ш", "sh"], ["щ", "shch"], ["ь", ""], ["ю", "iu"],
  ["я", "ia"], ["ё", "io"], ["ы", "y"], ["э", "e"], ["ъ", ""], ["'", ""], ["’", ""], ["ʼ", ""],
]);

// The address of a title, as slug.Make makes it: lower case, Cyrillic in Latin, accents dropped, any other run of
// characters one hyphen, none at either end, at most max characters (max <= 0: no limit). "" when nothing is left.
// "About me!" -> "about-me"; "Про мене" -> "pro-mene".
export function slugify(title: string, max = 80): string {
  let spelled = "";
  for (const ch of title.toLowerCase()) spelled += TRANSLIT.get(ch) ?? ch;
  let out = "";
  let dash = false;
  for (const ch of spelled.normalize("NFKD")) {
    if (/\p{Mn}/u.test(ch)) continue;
    if ((ch >= "a" && ch <= "z") || (ch >= "0" && ch <= "9")) {
      if (dash && out !== "") out += "-";
      dash = false;
      out += ch;
    } else {
      dash = true;
    }
  }
  // Only ASCII is left: a code unit is a character.
  return max > 0 && out.length > max ? out.slice(0, max).replace(/-+$/, "") : out;
}

// The problems of a block's texts for themes, as pointers inside them ("/console/eyebrow"): a text is checked as the
// common value would be; an empty one stands for it.
function themeErrors(def: BlockDef, data: unknown, themes: ThemeTexts | undefined): FieldErrors {
  const out: FieldErrors = {};
  if (def.themeOwn || !themes || !isObject(data)) return out;
  const fields = themeTextFields(def.schema as Schema);
  for (const [theme, texts] of Object.entries(themes)) {
    const own = Object.entries(texts).filter(([name, text]) => text !== "" && fields.includes(name));
    if (own.length === 0) continue;
    const errors = validate(def.schema as Schema, { ...data, ...Object.fromEntries(own) });
    for (const [name] of own) {
      const message = errors[`/${name}`];
      if (message !== undefined) out[`/${theme}/${name}`] = message;
    }
  }
  return out;
}

// Browser-side mirror of the server's checks, keyed by pointer into the saved document. home: the type holds the home
// page, so an empty address names "home".
export function validateDraft(d: Draft, fieldsSchema: unknown, defs: Record<string, BlockDef>, slugLocked: boolean, home = false): FieldErrors {
  const out: FieldErrors = {};
  const add = (prefix: string, errors: FieldErrors) => {
    for (const [p, message] of Object.entries(errors)) if (!(prefix + p in out)) out[prefix + p] = message;
  };
  if (!slugLocked) {
    if (d.slug === "") out["/slug"] = t(home ? "doc.address.emptyHome" : "forms.error.required");
    else if (!SLUG.test(d.slug)) out["/slug"] = t("editor.slugInvalid");
  }
  add("/fields", validate(fieldsSchema as Schema, d.fields));
  d.blocks.forEach((block, i) => {
    const def = defOf(defs, block);
    if (!def) return;
    const data = blockData(block);
    add(`/blocks/${i}/data`, validate(def.schema as Schema, data));
    add(`/blocks/${i}/themes`, themeErrors(def, data, blockThemes(block)));
  });
  return out;
}

function valueAt(doc: unknown, pointer: string): string {
  let cur: unknown = doc;
  for (const token of tokens(pointer) ?? []) {
    if (Array.isArray(cur)) cur = cur[Number(token)];
    else if (isObject(cur)) cur = cur[token];
    else return "undefined";
  }
  return JSON.stringify(cur) ?? "undefined";
}

const BLOCK_POINTER = /^\/blocks\/(\d+)(\/.*)?$/;

// Where a pointer into a block points after the edit: blocks are followed by id, so moving a block
// takes its errors along. Null when the block is gone; a block without an id stays at its index.
function follow(pointer: string, before: unknown[], after: unknown[]): string | null {
  const m = BLOCK_POINTER.exec(pointer);
  if (!m) return pointer;
  const id = blockId(before[Number(m[1])]);
  if (id === undefined) return pointer;
  const at = after.findIndex((b) => blockId(b) === id);
  return at < 0 ? null : `/blocks/${at}${m[2] ?? ""}`;
}

// Drops the errors whose value the edit changed; the rest still apply (block errors move with their block).
export function pruneErrors(errors: FieldErrors, before: Draft, after: Draft): FieldErrors {
  const a = payloadOf(before);
  const b = payloadOf(after);
  const out: FieldErrors = {};
  for (const [pointer, message] of Object.entries(errors)) {
    const next = follow(pointer, before.blocks, after.blocks);
    if (next !== null && valueAt(a, pointer) === valueAt(b, next)) out[next] = message;
  }
  return out;
}

// The block index of a pointer into a block, or -1 for any other pointer.
export function blockIndexOf(pointer: string): number {
  const m = BLOCK_POINTER.exec(pointer);
  return m ? Number(m[1]) : -1;
}

// Pointers no field shows: the address, the document fields' form and the forms of block cards (open while
// they have errors) show theirs; everything else — text blocks, locked blocks, the root — is listed.
export function unshownPointers(errors: FieldErrors, d: Draft, fieldsSchema: unknown, defs: Record<string, BlockDef>): string[] {
  const shown = new Set<string>(["/slug"]);
  for (const p of shownPointers(fieldsSchema as Schema, d.fields, errors, "/fields")) shown.add(p);
  d.blocks.forEach((block, i) => {
    const def = defOf(defs, block);
    if (!def || isTextBlock(block, defs)) return;
    for (const p of shownPointers(def.schema as Schema, blockData(block), errors, `/blocks/${i}/data`)) shown.add(p);
    // The form's rows for theme texts.
    const fields = def.themeOwn ? [] : themeTextFields(def.schema as Schema);
    for (const [theme, texts] of Object.entries(blockThemes(block) ?? {}))
      for (const name of Object.keys(texts)) if (fields.includes(name)) shown.add(`/blocks/${i}/themes/${theme}/${name}`);
  });
  return Object.keys(errors).filter((p) => !shown.has(p));
}

// The blocks to save against the server's copy. A block sent without the themes key keeps what the server has, so where
// that has texts and ours no key (an undo took the key away) it goes as {}: the editor shows none, so none stay.
export function clearedThemes(blocks: unknown[], server: unknown): unknown[] {
  const themed = new Set((Array.isArray(server) ? server : []).filter((b) => Object.keys(blockThemes(b) ?? {}).length > 0).map(blockId));
  themed.delete(undefined);
  return blocks.map((b) => (isObject(b) && !("themes" in b) && themed.has(blockId(b)) ? { ...b, themes: {} } : b));
}

// The block ids of the server's copy (same blocks, same order), so the next save sends the same ids.
export function adoptIds(sent: unknown[], saved: unknown): unknown[] {
  if (!Array.isArray(saved) || saved.length !== sent.length) return sent;
  return sent.map((block, i) => {
    const id = blockId(saved[i]);
    if (!isObject(block) || id === undefined || blockId(block) === id || blockType(saved[i]) !== blockType(block)) return block;
    const { id: _old, ...rest } = block;
    return { id, ...rest };
  });
}
