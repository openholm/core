import type { Schema } from "./resolve";
import { resolveSchema } from "./resolve";

const VISIBLE_WHEN = "x-openholm-visible-when";

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

// Whether v holds something: not null, false, 0, "", an empty list, or an object of only such values.
function isSet(v: unknown): boolean {
  if (Array.isArray(v)) return v.length > 0;
  if (isObject(v)) return Object.values(v).some(isSet);
  return Boolean(v);
}

// An absent value equals null, as in Go.
const same = (a: unknown, b: unknown): boolean => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);

// The properties of one object that their "x-openholm-visible-when" hides: {field, equals}, {field, in: [...]} or
// {field} (the sibling is set). An absent sibling counts as its "default"; a hidden one hides what depends on it.
// Mirrors core/formschema/visible.go, which also refuses a broken condition at start; here one hides nothing. A part
// of a schema (the side panel's) may lack the sibling: its value alone decides.
export function hiddenNames(root: Schema, schema: Schema, value: unknown): Set<string> {
  const props = isObject(schema["properties"]) ? schema["properties"] : {};
  const obj = isObject(value) ? value : {};
  const decided = new Map<string, boolean>();
  const isHidden = (name: string): boolean => {
    const known = decided.get(name);
    if (known !== undefined) return known;
    decided.set(name, false); // ends a cycle
    const when = resolveSchema(root, props[name])?.[VISIBLE_WHEN];
    if (!isObject(when) || typeof when["field"] !== "string") return false;
    const field = when["field"];
    const v = Object.hasOwn(obj, field) ? obj[field] : resolveSchema(root, props[field])?.["default"];
    let holds: boolean;
    if ("equals" in when) holds = same(v, when["equals"]);
    else if ("in" in when) holds = !Array.isArray(when["in"]) || when["in"].some((want) => same(v, want));
    else holds = isSet(v);
    const hidden = !holds || isHidden(field);
    decided.set(name, hidden);
    return hidden;
  };
  return new Set(Object.keys(props).filter(isHidden));
}
