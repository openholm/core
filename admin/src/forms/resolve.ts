import { tokens } from "./pointer";

export type Schema = Record<string, unknown>;

const MAX_HOPS = 16;

function isSchema(v: unknown): v is Schema {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

// Follows local "$ref"s ("#/$defs/x") against the root schema. Sibling keywords of the $ref
// win over the target. Returns null for external, missing or cyclic references.
export function resolveSchema(root: Schema, schema: unknown): Schema | null {
  let current = schema;
  const siblings: Schema[] = [];
  for (let hop = 0; hop < MAX_HOPS; hop++) {
    if (!isSchema(current)) return null;
    const ref = current["$ref"];
    // siblings run outermost first; reversed, the outermost is assigned last and wins.
    if (ref === undefined) return Object.assign({}, current, ...siblings.reverse()) as Schema;
    if (typeof ref !== "string" || !ref.startsWith("#")) return null;
    const { $ref: _ref, ...rest } = current;
    siblings.push(rest);
    const path = tokens(ref);
    if (!path) return null;
    let target: unknown = root;
    for (const token of path) {
      if (!isSchema(target) && !Array.isArray(target)) return null;
      target = (target as Record<string, unknown>)[token];
    }
    current = target;
  }
  return null;
}
