import type { ReactNode } from "react";
import { useRef } from "react";
import { t, tOr } from "../i18n/t";
import { Combobox, InlineAlert, Repeater, Segmented, Select, Switch, TextArea, TextField } from "../ui";
import control from "../ui/control.module.css";
import { usePhone } from "../ui/usePhone";
import styles from "./forms.module.css";
import type { MediaKind } from "../media/api";
import { MediaField } from "../media/MediaField";
import { MediaGallery } from "../media/MediaGallery";
import { ColorField } from "./ColorField";
import { DateTimeField } from "./DateTimeField";
import { ExtensionField } from "../ext/ExtensionField";
import { FormField } from "./FormField";
import { ImageFileField } from "./ImageFileField";
import { RefField } from "./RefField";
import { SharedLock } from "./SharedLock";
import { TagsField } from "./TagsField";
import { TermsField } from "../taxonomy/TermsField";
import { InlineEditor } from "./inline/InlineEditor";
import type { Span } from "./inline/spans";
import { child } from "./pointer";
import type { Schema } from "./resolve";
import { resolveSchema } from "./resolve";
import type { FieldErrors } from "./validate";
import { hiddenNames } from "./visible";
import { timeZones } from "./zones";
import { fieldLabel, humanize, isUnused, orderedNames } from "./labels";

export interface Ctx {
  root: Schema;
  errors: FieldErrors;
  // The disabled fieldset covers native controls; the text editor needs the flag itself.
  readOnly?: boolean;
  // The site's languages, default first: an object marked "x-openholm-locales" gets one row each.
  locales?: string[];
  // Hidden languages: no row, their value kept.
  hiddenLocales?: string[];
  // Set in a translation: the top-level fields marked "x-openholm-shared" are edited in the default language (locale)
  // only, on its row's editor (href; none when the document has no such row); here they are shown disabled.
  shared?: { locale: string; href?: string };
  // The numbers (from 1) of the list items around a node, the outermost first; none outside a list.
  path?: number[];
  // Drawn under a field of the form itself (SchemaFormProps.under).
  under?: (name: string) => ReactNode;
}

// Deepest schema nesting rendered; guards recursive $refs.
const MAX_DEPTH = 8;
const LONG_TEXT = 200;
const MAX_SEGMENTS = 5;

export type Kind =
  | "media"
  | "mediaList"
  | "tags"
  | "terms"
  | "ref"
  | "datetime"
  | "color"
  | "imageFile"
  | "date"
  | "checks"
  | "object"
  | "locales"
  | "spans"
  | "repeater"
  | "select"
  | "choice"
  | "text"
  | "timezone"
  | "textarea"
  | "segmented"
  | "number"
  | "switch"
  | "form"
  | "extension"
  | "unsupported";

// A module widget names its module: "organization.hours"; the core's own names have no dot.
export function isModuleWidget(schema: Schema): boolean {
  const w = schema["x-openholm-widget"];
  return typeof w === "string" && w.includes(".");
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function num(v: unknown): number | undefined {
  return typeof v === "number" && Number.isFinite(v) ? v : undefined;
}

export { humanize };

function itemsOf(ctx: Pick<Ctx, "root">, schema: Schema): Schema | null {
  return resolveSchema(ctx.root, schema["items"]);
}

function isSpansShape(items: Schema): boolean {
  const props = items["properties"];
  return items["type"] === "object" && isObject(props) && "text" in props && "marks" in props;
}

// The widget a schema node gets; the side-by-side screen reads it to pick its rows' controls.
export function kindOf(ctx: Pick<Ctx, "root">, schema: Schema): Kind {
  // "x-openholm-widget": "<module>.<name>": a widget of the module's admin extension, for a value of any type, also a
  // schema that names none (oneOf, anyOf).
  if (isModuleWidget(schema)) return "extension";
  const type = schema["type"];
  if (typeof type !== "string") return "unsupported";
  if (Array.isArray(schema["enum"]) && !(type === "string" && schema["enum"].every((v) => typeof v === "string"))) return "unsupported";
  switch (type) {
    case "object":
      // "x-openholm-widget": "media": a file of the library with its alt text.
      if (schema["x-openholm-widget"] === "media") return "media";
      // "x-openholm-widget": "image-file": a small image kept as a data URL ({data}), scaled down in the browser.
      if (schema["x-openholm-widget"] === "image-file") return "imageFile";
      // "x-openholm-locales": a string per site language (a tagline), keyed by language code.
      if (schema["x-openholm-locales"] === true && isObject(schema["additionalProperties"]) && schema["additionalProperties"]["type"] === "string") return "locales";
      return isObject(schema["properties"]) ? "object" : "unsupported";
    case "string":
      // "x-openholm-widget": "segmented" shows a short enum as a segmented control.
      if (Array.isArray(schema["enum"])) return schema["x-openholm-widget"] === "segmented" ? "choice" : "select";
      // "x-openholm-widget": "line" keeps a long-limit value (an e-mail address) on one line.
      if (schema["x-openholm-widget"] === "line") return "text";
      // "x-openholm-widget": "timezone" picks an IANA time zone from a searchable list.
      if (schema["x-openholm-widget"] === "timezone") return "timezone";
      // "x-openholm-widget": "ref": one document id of the types "x-openholm-ref" names (content.RefField, max 1).
      if (schema["x-openholm-widget"] === "ref") return "ref";
      // "x-openholm-widget": "datetime": an RFC 3339 date-time, edited in the site's time zone.
      if (schema["x-openholm-widget"] === "datetime") return "datetime";
      // "x-openholm-widget": "color": #rrggbb, with a picker; "x-openholm-derive" adds previews of the derived accent.
      if (schema["x-openholm-widget"] === "color") return "color";
      // "format": "date": a calendar date, YYYY-MM-DD, with the browser's date input.
      if (schema["format"] === "date") return "date";
      return (num(schema["maxLength"]) ?? 0) > LONG_TEXT ? "textarea" : "text";
    case "integer":
    case "number": {
      // "x-openholm-widget": "form" picks one of the site's forms by name (the form block).
      if (type === "integer" && schema["x-openholm-widget"] === "form") return "form";
      const min = num(schema["minimum"]);
      const max = num(schema["maximum"]);
      if (type === "integer" && min !== undefined && max !== undefined && max >= min && max - min + 1 <= MAX_SEGMENTS) return "segmented";
      return "number";
    }
    case "boolean":
      return "switch";
    case "array": {
      const items = itemsOf(ctx, schema);
      if (!items) return "unsupported";
      if (isSpansShape(items)) return "spans";
      // An ordered list of media values: a gallery.
      if (items["type"] === "object" && items["x-openholm-widget"] === "media") return "mediaList";
      // "x-openholm-widget": "tags" on a list of strings: chips with a text input.
      if (items["type"] === "string" && schema["x-openholm-widget"] === "tags") return "tags";
      // "x-openholm-widget": "terms" on a list of strings: term ids of a taxonomy vocabulary ("x-openholm-terms").
      if (items["type"] === "string" && schema["x-openholm-widget"] === "terms") return "terms";
      // "x-openholm-widget": "ref" on a list of strings: document ids in order ("x-openholm-ref", content.RefField).
      if (items["type"] === "string" && schema["x-openholm-widget"] === "ref") return "ref";
      // "x-openholm-widget": "checks" on a list of enum strings: one toggle per value (opening days).
      if (items["type"] === "string" && schema["x-openholm-widget"] === "checks" && Array.isArray(items["enum"]) && items["enum"].every((v) => typeof v === "string")) return "checks";
      return items["type"] === "object" && isObject(items["properties"]) ? "repeater" : "unsupported";
    }
    default:
      return "unsupported";
  }
}

// An empty optional value is left out of the data instead of stored as "" / {} / [].
function blank(v: unknown): boolean {
  if (v === undefined || v === "") return true;
  if (Array.isArray(v)) return v.length === 0;
  return isObject(v) && Object.values(v).every(blank);
}

// A fresh row for a repeater: required fields get a neutral starting value.
function emptyValue(ctx: Ctx, schema: Schema): unknown {
  switch (schema["type"]) {
    case "object": {
      // A media or image field starts empty: picking a file fills it.
      if (schema["x-openholm-widget"] === "media" || schema["x-openholm-widget"] === "image-file") return undefined;
      const out: Record<string, unknown> = {};
      const required = Array.isArray(schema["required"]) ? schema["required"] : [];
      const props = isObject(schema["properties"]) ? schema["properties"] : {};
      for (const name of required) {
        const sub = typeof name === "string" ? resolveSchema(ctx.root, props[name]) : null;
        const v = sub && typeof name === "string" ? emptyValue(ctx, sub) : undefined;
        if (v !== undefined) out[name as string] = v;
      }
      return out;
    }
    case "string": {
      // A reference or a date starts empty: picking one fills it.
      if (schema["x-openholm-widget"] === "ref" || schema["x-openholm-widget"] === "datetime") return undefined;
      const e = schema["enum"];
      return Array.isArray(e) && typeof e[0] === "string" ? e[0] : "";
    }
    case "integer":
    case "number":
      // A form block starts without a form: picking one is the author's call.
      if (schema["x-openholm-widget"] === "form") return undefined;
      return num(schema["minimum"]) ?? 0;
    case "boolean":
      return false;
    case "array":
      return [];
    default:
      return undefined;
  }
}

// Starting value of a new object (a block): required fields get a neutral value.
// Pointers of `errors` that a SchemaForm over `value` (placed at `pointer`) shows beside a field. Mirrors Node:
// every node shows its own pointer, a spans editor also the first error under it.
export function shownPointers(root: Schema, value: unknown, errors: FieldErrors, pointer = ""): string[] {
  const out: string[] = [];
  const ctx: Ctx = { root, errors };
  const walk = (schema: Schema, v: unknown, p: string, depth: number) => {
    const kind = depth > MAX_DEPTH ? "unsupported" : kindOf(ctx, schema);
    if (p in errors) out.push(p);
    if (kind === "media") {
      // The card marks the file, the alt row its text, the dark slot its own file.
      out.push(...[`${p}/id`, `${p}/alt`, `${p}/dark/id`].filter((k) => k in errors));
    } else if (kind === "mediaList") {
      // The gallery shows the alt text of its picked image with its error, and every other error of its images
      // in a list under them.
      out.push(...Object.keys(errors).filter((k) => k.startsWith(`${p}/`)));
    } else if (kind === "tags" || kind === "terms" || kind === "ref" || kind === "imageFile") {
      // The field shows the first error of its items (an image's data) under it.
      const under = Object.keys(errors).find((k) => k.startsWith(`${p}/`));
      if (!(p in errors) && under !== undefined) out.push(under);
    } else if (kind === "extension") {
      // A module widget gets every error under its field and shows them its own way.
      out.push(...Object.keys(errors).filter((k) => k.startsWith(`${p}/`)));
    } else if (kind === "spans") {
      const prefix = `${p}/`;
      const under = Object.keys(errors).find((k) => k.startsWith(prefix));
      if (!(p in errors) && under !== undefined) out.push(under);
    } else if (kind === "locales") {
      // Each language row shows its own error.
      out.push(...Object.keys(errors).filter((k) => k.startsWith(`${p}/`) && !k.slice(p.length + 1).includes("/")));
    } else if (kind === "object") {
      const props = schema["properties"] as Record<string, unknown>;
      const obj = isObject(v) ? v : {};
      const hidden = hiddenNames(root, schema, obj);
      for (const name of Object.keys(props)) {
        if (hidden.has(name)) {
          // An error the server sent before a condition hid the field: nothing to fix, so not one to list elsewhere.
          const at = child(p, name);
          out.push(...Object.keys(errors).filter((k) => k === at || k.startsWith(`${at}/`)));
        } else if (!isUnused(props[name])) walk(resolveSchema(root, props[name]) ?? {}, obj[name], child(p, name), depth + 1);
      }
    } else if (kind === "repeater") {
      const items = Array.isArray(v) ? v : [];
      const itemSchema = itemsOf(ctx, schema) ?? {};
      items.forEach((item, i) => walk(itemSchema, item, child(p, i), depth + 1));
    }
  };
  walk(resolveSchema(root, root) ?? {}, value, pointer, 0);
  return out;
}

export function newValueFor(root: Schema, schema: Schema): unknown {
  return emptyValue({ root, errors: {} }, resolveSchema(root, schema) ?? schema);
}

function firstUnder(errors: FieldErrors, pointer: string): string | undefined {
  const prefix = `${pointer}/`;
  const key = Object.keys(errors).find((k) => k.startsWith(prefix));
  return key === undefined ? undefined : errors[key];
}

export interface NodeProps {
  ctx: Ctx;
  schema: Schema;
  name: string;
  value: unknown;
  // undefined removes the value.
  onChange: (value: unknown) => void;
  pointer: string;
  required: boolean;
  depth: number;
  // Object without its own fieldset (the form root and repeater rows).
  bare?: boolean;
  // The object this field sits in, for a field that reads its siblings.
  parent?: Record<string, unknown>;
}

// One schema node: picks the widget by kind and wires label, hint, error and required. Text-like controls carry
// their pointer (data-pointer), so a checklist "Go to" finds them.
export function Node(p: NodeProps) {
  const { ctx, schema, name, value, onChange, pointer, required } = p;
  const kind = p.depth > MAX_DEPTH ? "unsupported" : kindOf(ctx, schema);
  // "x-openholm-label" / "x-openholm-help" name strings of the module; the schema's own title and description are the fallback.
  const label = fieldLabel(schema, name, kind);
  const hint = tOr(schema["x-openholm-help"], typeof schema["description"] === "string" ? schema["description"] : "") || undefined;
  // Errors under a spans, tags, terms or ref field (/spans/0/href, /stack/1) have no node of their own: the field
  // shows the first one.
  const error = ctx.errors[pointer] ?? (kind === "spans" || kind === "tags" || kind === "terms" || kind === "ref" || kind === "imageFile" ? firstUnder(ctx.errors, pointer) : undefined);

  switch (kind) {
    case "media":
    case "mediaList": {
      const media = isObject(schema["x-openholm-media"]) ? schema["x-openholm-media"] : {};
      const listItems = kind === "mediaList" ? itemsOf(ctx, schema) : null;
      const opts = listItems && isObject(listItems["x-openholm-media"]) ? listItems["x-openholm-media"] : media;
      const types = (Array.isArray(opts["types"]) ? opts["types"].filter((k): k is MediaKind => typeof k === "string") : []) as MediaKind[];
      const common = { label, hint, error, value, onChange, pointer, readOnly: ctx.readOnly, errors: ctx.errors, types: types.length > 0 ? types : (["image"] as MediaKind[]) };
      if (kind === "mediaList") return <MediaGallery {...common} max={num(schema["maxItems"])} />;
      return <MediaField {...common} required={required} pair={opts["pair"] === true} />;
    }
    case "object":
      return <ObjectNode {...p} label={label} hint={hint} error={error} />;
    case "locales":
      return <LocalesNode {...p} label={label} hint={hint} error={error} />;
    case "repeater":
      return <RepeaterNode {...p} label={label} hint={hint} error={error} />;
    case "tags":
      return (
        <TagsField
          label={label}
          hint={hint}
          error={error}
          required={required}
          value={value}
          onChange={onChange}
          pointer={pointer}
          maxItems={num(schema["maxItems"])}
          maxLength={num(itemsOf(ctx, schema)?.["maxLength"])}
        />
      );
    case "terms": {
      const opts = isObject(schema["x-openholm-terms"]) ? schema["x-openholm-terms"] : {};
      return (
        <TermsField
          label={label}
          hint={hint}
          error={error}
          required={required}
          value={value}
          onChange={onChange}
          pointer={pointer}
          vocabulary={typeof opts["vocabulary"] === "string" ? opts["vocabulary"] : ""}
          max={num(opts["max"]) ?? 0}
          create={opts["create"] === true}
          readOnly={ctx.readOnly}
        />
      );
    }
    case "ref": {
      const opts = isObject(schema["x-openholm-ref"]) ? schema["x-openholm-ref"] : {};
      const types = Array.isArray(opts["types"]) ? opts["types"].filter((x): x is string => typeof x === "string") : [];
      // A string holds one document; a list holds up to "max" (0: no limit).
      const single = schema["type"] === "string";
      return (
        <RefField
          label={label}
          hint={hint}
          error={error}
          required={required}
          value={value}
          onChange={onChange}
          pointer={pointer}
          types={types}
          single={single}
          max={single ? 1 : (num(schema["maxItems"]) ?? num(opts["max"]) ?? 0)}
          readOnly={ctx.readOnly}
        />
      );
    }
    case "datetime":
      return <DateTimeField label={label} hint={hint} error={error} required={required} value={value} onChange={onChange} pointer={pointer} readOnly={ctx.readOnly} />;
    case "color": {
      // The accent's previews take the dark accent set beside it ("accentDark" of the appearance groups).
      const dark = p.parent?.["accentDark"];
      const derived = schema["x-openholm-derive"] === true ? { accentDark: typeof dark === "string" ? dark : "" } : undefined;
      return <ColorField label={label} hint={hint} error={error} required={required} value={value} onChange={onChange} pointer={pointer} readOnly={ctx.readOnly} derived={derived} />;
    }
    case "imageFile": {
      const rules = isObject(schema["x-openholm-image"]) ? schema["x-openholm-image"] : {};
      const image = {
        maxBytes: num(rules["maxBytes"]) ?? 0,
        types: Array.isArray(rules["types"]) ? rules["types"].filter((x): x is string => typeof x === "string") : [],
        maxSide: num(rules["maxSide"]) ?? 256,
      };
      return <ImageFileField label={label} hint={hint} error={error} required={required} value={value} onChange={onChange} pointer={pointer} readOnly={ctx.readOnly} image={image} />;
    }
    case "spans":
      return (
        <InlineEditor
          label={label}
          hint={hint}
          error={error}
          required={required}
          value={Array.isArray(value) ? (value as Span[]) : []}
          onChange={onChange}
          readOnly={ctx.readOnly}
          pointer={pointer}
        />
      );
    case "select": {
      // "x-openholm-enum-labels": {value: label} names the options; a value without one shows as is.
      const names = isObject(schema["x-openholm-enum-labels"]) ? schema["x-openholm-enum-labels"] : {};
      const options = (schema["enum"] as string[]).map((v) => {
        const name = names[v];
        return { value: v, label: typeof name === "string" ? tOr(name, name) : v };
      });
      return (
        <Select
          label={label}
          hint={hint}
          error={error}
          required={required}
          options={options}
          value={typeof value === "string" ? value : ""}
          onChange={onChange}
          data-pointer={pointer}
        />
      );
    }
    case "choice": {
      const names = isObject(schema["x-openholm-enum-labels"]) ? schema["x-openholm-enum-labels"] : {};
      // A label may name a module string ("x-openholm-label" style); else it shows as written.
      const options = (schema["enum"] as string[]).map((v) => {
        const name = names[v];
        return { value: v, label: typeof name === "string" ? tOr(name, name) : v };
      });
      return (
        <Part label={label} hint={hint} error={error} required={required}>
          <div className={styles.choice}>
            <Segmented label={label} options={options} value={typeof value === "string" ? value : ""} onChange={onChange} pointer={pointer} />
          </div>
        </Part>
      );
    }
    case "checks": {
      const names = isObject(schema["x-openholm-enum-labels"]) ? schema["x-openholm-enum-labels"] : {};
      const all = (itemsOf(ctx, schema)?.["enum"] ?? []) as string[];
      const chosen = new Set(Array.isArray(value) ? value.filter((v): v is string => typeof v === "string") : []);
      // Stored in enum order, whatever order the toggles were pressed in.
      const toggle = (v: string) => {
        const next = new Set(chosen);
        if (next.has(v)) next.delete(v);
        else next.add(v);
        onChange(all.filter((x) => next.has(x)));
      };
      return (
        <Part label={label} hint={hint} error={error} required={required}>
          <div className={styles.checks} role="group" aria-label={label} data-pointer={pointer}>
            {all.map((v) => {
              const name = names[v];
              return (
                <button key={v} type="button" className={styles.check} aria-pressed={chosen.has(v)} disabled={ctx.readOnly} onClick={() => toggle(v)}>
                  {typeof name === "string" ? tOr(name, name) : v}
                </button>
              );
            })}
          </div>
        </Part>
      );
    }
    case "date":
      return (
        <TextField
          type="date"
          label={label}
          hint={hint}
          error={error}
          required={required}
          data-pointer={pointer}
          value={typeof value === "string" ? value : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "textarea":
      return (
        <TextArea
          label={label}
          hint={hint}
          error={error}
          required={required}
          maxLength={num(schema["maxLength"])}
          data-pointer={pointer}
          value={typeof value === "string" ? value : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "text":
      return (
        <TextField
          label={label}
          hint={hint}
          error={error}
          required={required}
          data-pointer={pointer}
          value={typeof value === "string" ? value : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "timezone": {
      const v = typeof value === "string" ? value : "";
      const zones = timeZones(v);
      if (zones.length === 0) {
        return (
          <TextField label={label} hint={hint} error={error} required={required} data-pointer={pointer} value={v} onChange={(e) => onChange(e.target.value)} />
        );
      }
      return (
        <Combobox
          label={label}
          hint={hint}
          error={error}
          required={required}
          data-pointer={pointer}
          options={zones}
          value={v}
          onChange={onChange}
          nothing={(query) => t("forms.zone.none", { query })}
        />
      );
    }
    case "number":
      return (
        <TextField
          type="number"
          data-pointer={pointer}
          label={label}
          hint={hint}
          error={error}
          required={required}
          min={num(schema["minimum"])}
          max={num(schema["maximum"])}
          step={schema["type"] === "integer" ? 1 : "any"}
          value={typeof value === "number" ? String(value) : ""}
          onChange={(e) => onChange(e.target.value === "" ? undefined : Number(e.target.value))}
        />
      );
    case "segmented": {
      const min = num(schema["minimum"]) ?? 0;
      const max = num(schema["maximum"]) ?? min;
      const options = Array.from({ length: max - min + 1 }, (_, i) => ({ value: String(min + i), label: String(min + i) }));
      return (
        <Part label={label} hint={hint} error={error} required={required}>
          <Segmented label={label} options={options} value={typeof value === "number" ? String(value) : ""} onChange={(v) => onChange(Number(v))} pointer={pointer} />
        </Part>
      );
    }
    case "form":
      return <FormField label={label} hint={hint} error={error} required={required} value={value} onChange={onChange} pointer={pointer} />;
    case "extension": {
      // The same schema without the module widget: the core's control for its type, when the widget is not there.
      const { ["x-openholm-widget"]: widget, ...plain } = schema;
      return (
        <ExtensionField
          widget={widget as string}
          schema={schema}
          value={value}
          onChange={onChange}
          pointer={pointer}
          errors={ctx.errors}
          readOnly={ctx.readOnly ?? false}
          label={label}
          hint={hint}
          error={error}
          required={required}
          frame={(control, bare) => (
            <Part {...(bare ? {} : { label, hint, error, required })}>
              {control}
            </Part>
          )}
          generic={() => <Node {...p} schema={plain} />}
        />
      );
    }
    case "switch":
      return (
        <Part hint={hint} error={error}>
          <Switch label={label} checked={value === true} onChange={onChange} />
        </Part>
      );
    default:
      return (
        <Part label={label} hint={hint} error={error}>
          <InlineAlert>{t("forms.unsupported")}</InlineAlert>
          <pre className={styles.json} tabIndex={0}>
            {value === undefined ? "" : JSON.stringify(value, null, 2)}
          </pre>
        </Part>
      );
  }
}

// Label (a visible title, not a <label>) plus hint and error around controls that bring their own name.
function Part({ label, hint, error, required, children }: { label?: string; hint?: string; error?: string; required?: boolean; children: ReactNode }) {
  return (
    <div className={styles.part}>
      {label && (
        <span className={styles.label}>
          {label}
          {required && <span className={styles.star} aria-hidden="true">{" *"}</span>}
        </span>
      )}
      {children}
      {error && <p className={styles.error}>{error}</p>}
      {hint && <p className={styles.hint}>{hint}</p>}
    </div>
  );
}

interface Decorated extends NodeProps {
  label: string;
  hint?: string;
  error?: string;
}

// A group of the form itself is "top": on a phone it starts with a line across the screen.
const groupClass = (depth: number) => (depth === 1 ? `${styles.group} ${styles.top}` : styles.group);

function ObjectNode({ ctx, schema, value, onChange, pointer, depth, bare, label, hint, error }: Decorated) {
  const obj = isObject(value) ? value : {};
  const props = schema["properties"] as Record<string, unknown>;
  const requiredNames = Array.isArray(schema["required"]) ? schema["required"] : [];

  const hidden = hiddenNames(ctx.root, schema, obj);

  const fields = orderedNames(schema).filter((name) => !hidden.has(name)).map((name) => {
    const sub = resolveSchema(ctx.root, props[name]);
    const isRequired = requiredNames.includes(name);
    // A shared field of a translation: the whole field is disabled (its widgets read readOnly) and says where it
    // is edited.
    const lock = depth === 0 && ctx.shared !== undefined && sub?.["x-openholm-shared"] === true ? ctx.shared : undefined;
    const node = (
      <Node
        key={name}
        ctx={lock ? { ...ctx, readOnly: true } : ctx}
        // An unresolvable property still shows up, as an unsupported box.
        schema={sub ?? {}}
        name={name}
        value={obj[name]}
        parent={obj}
        required={isRequired}
        pointer={child(pointer, name)}
        depth={depth + 1}
        onChange={(v) => {
          const next = { ...obj };
          if (v === undefined || (!isRequired && blank(v))) delete next[name];
          else next[name] = v;
          onChange(next);
        }}
      />
    );
    const field = lock ? (
      <SharedLock key={name} locale={lock.locale} href={lock.href}>
        {node}
      </SharedLock>
    ) : (
      node
    );
    // Wrapped whether or not there is something to draw, so the field keeps its focus when that changes.
    return depth === 0 && ctx.under ? (
      <div key={name}>
        {field}
        {ctx.under(name)}
      </div>
    ) : (
      field
    );
  });

  if (bare) {
    return (
      <div className={styles.stack}>
        {fields}
        {error && <p className={styles.error}>{error}</p>}
      </div>
    );
  }
  return (
    <fieldset className={groupClass(depth)}>
      <legend className={styles.legend}>{label}</legend>
      {hint && <p className={styles.hint}>{hint}</p>}
      {fields}
      {error && <p className={styles.error}>{error}</p>}
    </fieldset>
  );
}

function RepeaterNode({ ctx, schema, value, onChange, pointer, depth, label, hint, error }: Decorated) {
  const items = Array.isArray(value) ? (value as unknown[]) : [];
  const itemSchema = itemsOf(ctx, schema) ?? {};
  // Rows are replaced on every edit, so keys follow the row through edits, moves and deletes.
  const keys = useRef(new WeakMap<object, number>());
  const counter = useRef(0);
  const keyOf = (item: unknown): number => {
    if (typeof item !== "object" || item === null) return -1;
    let k = keys.current.get(item);
    if (k === undefined) {
      k = ++counter.current;
      keys.current.set(item, k);
    }
    return k;
  };
  // An item replaced from outside the form (a photo that finished uploading) is the same row: it takes over the key, so
  // the person stays in the field they type in.
  const before = useRef<unknown[]>([]);
  if (before.current !== items) {
    const old = before.current;
    items.forEach((item, i) => {
      const was = old[i];
      if (old.length !== items.length || typeof item !== "object" || item === null || typeof was !== "object" || was === null) return;
      const k = keys.current.get(was);
      if (k !== undefined && !keys.current.has(item) && !items.includes(was)) keys.current.set(item, k);
    });
    before.current = items;
  }
  const max = num(schema["maxItems"]);
  // On a phone inner items have no indent: their number says where they are ("Item 1.2"), and the buttons name the list.
  const phone = usePhone();
  const path = ctx.path ?? [];
  const place = (i: number) => [...path, i + 1].join(".");
  const list = label.split(" · ")[0] ?? label;

  return (
    <fieldset className={groupClass(depth)}>
      <legend className={styles.legend}>{label}</legend>
      {hint && <p className={styles.hint}>{hint}</p>}
      <Repeater
        items={items}
        getKey={keyOf}
        getLabel={(_, i) => (phone ? t("forms.itemOf", { list, n: place(i) }) : t("forms.item", { n: i + 1 }))}
        getTitle={(_, i) => t("forms.item", { n: place(i) })}
        addLabel={typeof schema["x-openholm-add"] === "string" ? tOr(schema["x-openholm-add"], schema["x-openholm-add"]) : t("forms.add")}
        empty={<p className={styles.hint}>{t("forms.repeater.empty")}</p>}
        max={max}
        onAdd={() => onChange([...items, emptyValue(ctx, itemSchema)])}
        onChange={onChange}
        renderItem={(item, i) => (
          <Node
            ctx={{ ...ctx, path: [...path, i + 1] }}
            schema={itemSchema}
            name={String(i)}
            value={item}
            required
            bare
            pointer={child(pointer, i)}
            depth={depth + 1}
            onChange={(next) => {
              if (typeof item === "object" && item !== null && typeof next === "object" && next !== null) {
                const k = keys.current.get(item);
                if (k !== undefined) keys.current.set(next, k);
              }
              onChange(items.map((it, n) => (n === i ? next : it)));
            }}
          />
        )}
      />
      {error && <p className={styles.error}>{error}</p>}
    </fieldset>
  );
}

// One text row per site language (mono code + input), the default language first; a language the value has but
// the site no longer lists keeps its row, a hidden one gets none (its value is kept). An emptied row drops the key,
// so the theme falls back to the default.
function LocalesNode({ ctx, value, onChange, pointer, label, hint, error }: Decorated) {
  const obj = isObject(value) ? value : {};
  const site = ctx.locales ?? [];
  const hidden = ctx.hiddenLocales ?? [];
  const codes = [...site, ...Object.keys(obj).filter((c) => !site.includes(c) && !hidden.includes(c))];
  // "Tagline · per language" names its rows "Tagline · en".
  const base = label.split(" · ")[0] ?? label;
  return (
    <Part label={label} hint={hint} error={error}>
      <div className={styles.locales}>
        {codes.map((code, i) => {
          const rowError = ctx.errors[child(pointer, code)];
          return (
            <div key={code} className={styles.localeRow}>
              <span className={styles.localeCode} aria-hidden="true">
                {code}
              </span>
              <input
                type="text"
                className={control.control}
                aria-label={`${base} · ${code}`}
                aria-invalid={rowError ? true : undefined}
                data-pointer={child(pointer, code)}
                placeholder={i > 0 ? t("siteSettings.taglineEmpty") : undefined}
                value={typeof obj[code] === "string" ? obj[code] : ""}
                onChange={(e) => {
                  const next = { ...obj };
                  if (e.target.value === "") delete next[code];
                  else next[code] = e.target.value;
                  onChange(next);
                }}
              />
              {rowError && <p className={`${styles.error} ${styles.localeError}`}>{rowError}</p>}
            </div>
          );
        })}
      </div>
    </Part>
  );
}
