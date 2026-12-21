import { t, tOr } from "../i18n/t";
import type { Kind } from "./fields";
import type { Schema } from "./resolve";

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

// Splits "createdAt" / "created_at" into "Created at"; a few names read better by hand.
export function humanize(name: string): string {
  if (name === "href") return "Link";
  const words = name
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .replace(/[_-]+/g, " ")
    .trim()
    .toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

// A property the site's theme does not use (the manifest marks it "x-openholm-unused"): no field, no row, no
// summary; its value stays in the data.
export function isUnused(prop: unknown): boolean {
  return isObject(prop) && prop["x-openholm-unused"] === true;
}

// The property names of an object schema as the form lists them: "x-openholm-order" first, then schema order; without
// those the theme does not use.
export function orderedNames(schema: Schema): string[] {
  const props = isObject(schema["properties"]) ? schema["properties"] : {};
  const names = Object.keys(props).filter((n) => !isUnused(props[n]));
  const order = Array.isArray(schema["x-openholm-order"]) ? schema["x-openholm-order"].filter((n): n is string => typeof n === "string") : [];
  const first = order.filter((n) => names.includes(n));
  return [...first, ...names.filter((n) => !first.includes(n))];
}

// The label the form gives a field: "x-openholm-label" names a module string; the schema's title, else the name, is the
// fallback ("Text" for inline text).
export function fieldLabel(schema: Schema, name: string, kind: Kind): string {
  const title = typeof schema["title"] === "string" ? schema["title"] : kind === "spans" ? t("forms.spans.label") : humanize(name);
  return tOr(schema["x-openholm-label"], title);
}
