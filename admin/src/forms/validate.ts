import { t } from "../i18n/t";
import { child } from "./pointer";
import type { Schema } from "./resolve";
import { resolveSchema } from "./resolve";
import { hiddenNames } from "./visible";

export type FieldErrors = Record<string, string>;

interface Issue {
  pointer: string;
  keyword: string;
  limit?: number;
}

function messageOf({ keyword, limit }: Issue): string {
  switch (keyword) {
    case "required":
      return t("forms.error.required");
    case "minLength":
      return limit === 1 ? t("forms.error.required") : t("forms.error.minLength", { min: limit ?? 0 });
    case "maxLength":
      return t("forms.error.maxLength", { max: limit ?? 0 });
    case "minItems":
      return limit === 1 ? t("forms.error.required") : t("forms.error.minItems", { min: limit ?? 0 });
    case "maxItems":
      return t("forms.error.maxItems", { max: limit ?? 0 });
    case "minimum":
      return t("forms.error.minimum", { min: limit ?? 0 });
    case "maximum":
      return t("forms.error.maximum", { max: limit ?? 0 });
    case "pattern":
      return t("forms.error.pattern");
    case "enum":
      return t("forms.error.enum");
    case "type":
      return t("forms.error.type");
    default:
      return t("forms.error.invalid");
  }
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function typeOk(type: unknown, v: unknown): boolean {
  switch (type) {
    case "string":
      return typeof v === "string";
    case "integer":
      return typeof v === "number" && Number.isInteger(v);
    case "number":
      return typeof v === "number" && Number.isFinite(v);
    case "boolean":
      return typeof v === "boolean";
    case "object":
      return isObject(v);
    case "array":
      return Array.isArray(v);
    case "null":
      return v === null;
    default:
      return true;
  }
}

// Own checker for the subset of JSON Schema the forms render: type, enum, required, properties,
// additionalProperties:false, items (one schema), minLength/maxLength, minItems/maxItems, minimum/maximum,
// pattern and local $ref. It is hand-written because ajv builds validators with new Function(), which the
// admin CSP (no 'unsafe-eval') forbids. A field hidden by "x-openholm-visible-when" has no errors.
// NOT checked (the server is the authority): const, exclusiveMinimum/Maximum, multipleOf, uniqueItems,
// allOf/anyOf/oneOf/not, if/then/else, format, tuple items. Fields using them render as unsupported anyway.
function interpret(root: Schema, schemaIn: unknown, value: unknown, pointer: string, out: Issue[]): void {
  const schema = resolveSchema(root, schemaIn);
  if (!schema) return;
  if (!typeOk(schema["type"], value)) {
    out.push({ pointer, keyword: "type" });
    return;
  }
  const enumValues = schema["enum"];
  if (Array.isArray(enumValues) && !enumValues.some((e) => JSON.stringify(e) === JSON.stringify(value))) {
    out.push({ pointer, keyword: "enum" });
  }
  if (typeof value === "string") {
    const length = [...value].length;
    const min = schema["minLength"];
    const max = schema["maxLength"];
    if (typeof min === "number" && length < min) out.push({ pointer, keyword: "minLength", limit: min });
    if (typeof max === "number" && length > max) out.push({ pointer, keyword: "maxLength", limit: max });
    if (typeof schema["pattern"] === "string") {
      try {
        if (!new RegExp(schema["pattern"], "u").test(value)) out.push({ pointer, keyword: "pattern" });
      } catch {
        // Not a pattern the browser understands; the server decides.
      }
    }
  }
  if (typeof value === "number") {
    const min = schema["minimum"];
    const max = schema["maximum"];
    if (typeof min === "number" && value < min) out.push({ pointer, keyword: "minimum", limit: min });
    if (typeof max === "number" && value > max) out.push({ pointer, keyword: "maximum", limit: max });
  }
  if (Array.isArray(value)) {
    const min = schema["minItems"];
    const max = schema["maxItems"];
    if (typeof min === "number" && value.length < min) out.push({ pointer, keyword: "minItems", limit: min });
    if (typeof max === "number" && value.length > max) out.push({ pointer, keyword: "maxItems", limit: max });
    if (schema["items"] !== undefined) value.forEach((item, i) => interpret(root, schema["items"], item, child(pointer, i), out));
  }
  if (isObject(value)) {
    const props = isObject(schema["properties"]) ? schema["properties"] : {};
    const hidden = hiddenNames(root, schema, value);
    if (Array.isArray(schema["required"])) {
      for (const name of schema["required"]) {
        if (typeof name === "string" && !hidden.has(name) && !Object.hasOwn(value, name)) out.push({ pointer: child(pointer, name), keyword: "required" });
      }
    }
    if (schema["additionalProperties"] === false && Object.keys(value).some((k) => !Object.hasOwn(props, k))) {
      out.push({ pointer, keyword: "additionalProperties" });
    }
    for (const [name, sub] of Object.entries(props)) {
      if (!hidden.has(name) && Object.hasOwn(value, name)) interpret(root, sub, value[name], child(pointer, name), out);
    }
  }
}

// Mirrors the schema in the browser; the server stays the authority.
// Pointers are relative to `value`; the first message per pointer wins.
export function validate(schema: Schema, value: unknown): FieldErrors {
  const issues: Issue[] = [];
  interpret(schema, schema, value, "", issues);
  const out: FieldErrors = {};
  for (const issue of issues) {
    if (!(issue.pointer in out)) out[issue.pointer] = messageOf(issue);
  }
  return out;
}
