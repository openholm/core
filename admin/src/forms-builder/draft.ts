import { t } from "../i18n/t";
import type { Field, FieldText, FieldType, FormBody, FormDetail, FormText } from "./api";
import { hasOptions } from "./api";

// The editor's working copy of a form. Numbers are kept as typed (strings) so a half-typed value is not lost;
// uid keys React rows and never reaches the server.

export interface DraftOption {
  uid: number;
  id: string;
  labels: Record<string, string>;
}

export interface DraftField {
  uid: number;
  key: string;
  // The key the field was loaded with; empty for a field added now.
  prevKey: string;
  // The author typed the key: it stops following the label.
  keyTouched: boolean;
  type: FieldType;
  required: boolean;
  maxLength: string;
  min: string;
  max: string;
  step: string;
  minDate: string;
  maxDate: string;
  options: DraftOption[];
  texts: Record<string, FieldText>;
}

export interface Draft {
  name: string;
  fields: DraftField[];
  texts: Record<string, FormText>;
  emails: string[];
  chat: string;
}

let counter = 0;
export const nextUid = () => ++counter;

const str = (n: number | undefined) => (n === undefined ? "" : String(n));

export function fromDetail(d: FormDetail): Draft {
  return {
    name: d.name,
    fields: d.fields.map((f) => ({
      uid: nextUid(),
      key: f.key,
      prevKey: f.key,
      keyTouched: true,
      type: f.type,
      required: f.required,
      maxLength: str(f.maxLength),
      min: str(f.min),
      max: str(f.max),
      step: str(f.step),
      minDate: f.minDate ?? "",
      maxDate: f.maxDate ?? "",
      options: (f.options ?? []).map((o) => ({ uid: nextUid(), id: o.id, labels: { ...o.labels } })),
      texts: structuredClone(f.texts ?? {}),
    })),
    texts: structuredClone(d.texts ?? {}),
    emails: [...d.notifyEmails],
    chat: d.telegramChatId,
  };
}

// What the editor compares to know about unsaved changes.
export const signature = (d: Draft) => JSON.stringify(d, (k, v: unknown) => (k === "uid" ? undefined : v));

const slug = (s: string) =>
  s
    .normalize("NFKD")
    .replace(/\p{M}/gu, "") // "é" is "e" plus a mark: the key keeps the "e"
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "");

// A key (^[a-z][a-z0-9_]{0,39}$) from a label: letters and digits, "_" between words; another one when taken.
export function keyFrom(label: string, taken: string[]): string {
  let base = slug(label);
  if (base === "") base = "field";
  if (!/^[a-z]/.test(base)) base = `f_${base}`;
  base = base.slice(0, 36).replace(/_+$/, "");
  let key = base;
  for (let n = 2; taken.includes(key); n++) key = `${base}_${n}`;
  return key;
}

export function newField(taken: string[]): DraftField {
  return {
    uid: nextUid(),
    key: keyFrom("", taken),
    prevKey: "",
    keyTouched: false,
    type: "text",
    required: false,
    maxLength: "",
    min: "",
    max: "",
    step: "",
    minDate: "",
    maxDate: "",
    options: [],
    texts: {},
  };
}

// A value id for a new option: stable once saved, never shown.
export function newOption(taken: DraftOption[]): DraftOption {
  const ids = taken.map((o) => o.id);
  let n = taken.length + 1;
  while (ids.includes(`o${n}`)) n++;
  return { uid: nextUid(), id: `o${n}`, labels: {} };
}

const num = (s: string): number | undefined => {
  const n = Number(s);
  return s.trim() !== "" && Number.isFinite(n) ? n : undefined;
};

const clean = (t: FieldText): FieldText => {
  const out: FieldText = { label: t.label };
  if (t.help) out.help = t.help;
  if (t.placeholder) out.placeholder = t.placeholder;
  return out;
};

// The request for a save. Only what the field's type has is sent (the server refuses a length on an e-mail field),
// and only languages the site still has: the texts of a language that was removed are dropped here.
export function toBody(d: Draft, locales: string[], main: string, version: string): FormBody {
  const fields: Field[] = d.fields.map((f) => {
    const out: Field = { key: f.key, type: f.type, required: f.required };
    if (f.prevKey !== "") out.prevKey = f.prevKey;
    const length = num(f.maxLength);
    if ((f.type === "text" || f.type === "phone" || f.type === "textarea") && length !== undefined) out.maxLength = length;
    if (f.type === "number") {
      const min = num(f.min);
      const max = num(f.max);
      const step = num(f.step);
      if (min !== undefined) out.min = min;
      if (max !== undefined) out.max = max;
      if (step !== undefined) out.step = step;
    }
    if (f.type === "date") {
      if (f.minDate !== "") out.minDate = f.minDate;
      if (f.maxDate !== "") out.maxDate = f.maxDate;
    }
    if (hasOptions(f.type)) {
      out.options = f.options.map((o) => ({
        id: o.id,
        labels: Object.fromEntries(locales.filter((l) => (o.labels[l] ?? "") !== "").map((l) => [l, o.labels[l]!])),
      }));
    }
    const texts: Record<string, FieldText> = {};
    for (const l of locales) {
      const t = f.texts[l];
      if (t && (t.label !== "" || t.help || t.placeholder)) texts[l] = clean(t);
    }
    // The main language always carries a label, so a missing one is refused at its field.
    texts[main] ??= { label: "" };
    out.texts = texts;
    return out;
  });
  const texts: Record<string, FormText> = {};
  for (const l of locales) {
    const t = d.texts[l];
    if (t && (t.button || t.success)) texts[l] = { ...(t.button ? { button: t.button } : {}), ...(t.success ? { success: t.success } : {}) };
  }
  return { name: d.name.trim(), fields, texts, notifyEmails: d.emails, telegramChatId: d.chat.trim(), version };
}

// How many texts of a language are empty where the main language has one: what a visitor reading that language
// sees in the main language instead. Only the site's languages count.
export function missingIn(d: Draft, locale: string, main: string): number {
  let n = 0;
  const need = (base: string | undefined, own: string | undefined) => {
    if ((base ?? "").trim() !== "" && (own ?? "").trim() === "") n++;
  };
  for (const f of d.fields) {
    need(f.texts[main]?.label, f.texts[locale]?.label);
    need(f.texts[main]?.help, f.texts[locale]?.help);
    need(f.texts[main]?.placeholder, f.texts[locale]?.placeholder);
    if (hasOptions(f.type)) for (const o of f.options) need(o.labels[main], o.labels[locale]);
  }
  need(d.texts[main]?.button, d.texts[locale]?.button);
  need(d.texts[main]?.success, d.texts[locale]?.success);
  return n;
}

// Longest value of a field (def.go): short text and phone, then long text; the defaults are what an empty box means.
export const LENGTH = { short: { max: 500, def: 200 }, long: { max: 10000, def: 3000 } } as const;
export const lengthOf = (type: FieldType) => (type === "textarea" ? LENGTH.long : LENGTH.short);

// What the editor refuses before sending, by pointer like the server's: a longest answer that is not a whole number
// in range (the server cannot read a fraction at all).
export function localErrors(d: Draft): Record<string, string> {
  const out: Record<string, string> = {};
  d.fields.forEach((f, i) => {
    if (f.type !== "text" && f.type !== "phone" && f.type !== "textarea") return;
    const raw = f.maxLength.trim();
    const { max } = lengthOf(f.type);
    if (raw !== "" && (!/^\d+$/.test(raw) || Number(raw) < 1 || Number(raw) > max)) {
      out[`/fields/${i}/maxLength`] = t("formBuilder.maxLength.invalid", { max });
    }
  });
  return out;
}

// The value at a JSON pointer ("/fields/2/texts/en/label") of a request body; undefined when it is not there.
function at(v: unknown, pointer: string): unknown {
  let cur = v;
  for (const part of pointer.split("/").slice(1)) {
    if (cur === null || typeof cur !== "object") return undefined;
    cur = (cur as Record<string, unknown>)[part.replace(/~1/g, "/").replace(/~0/g, "~")];
  }
  return cur;
}

// The refusals an edit leaves standing: those whose value did not change between the two request bodies.
export function keepErrors(errors: Record<string, string>, before: FormBody, after: FormBody): Record<string, string> {
  return Object.fromEntries(Object.entries(errors).filter(([p]) => JSON.stringify(at(before, p)) === JSON.stringify(at(after, p))));
}

// Splits "/fields/2/texts/en/label" into the field index and the rest: "/texts/en/label".
export function fieldPointer(pointer: string): { index: number; rest: string } | null {
  const m = /^\/fields\/(\d+)(\/.*)?$/.exec(pointer);
  return m ? { index: Number(m[1]), rest: m[2] ?? "" } : null;
}
