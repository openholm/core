import { describe, expect, it } from "vitest";
import { dividerSchema, headingSchema, heroSchema, paragraphSchema } from "../../test/schemas";
import type { BlockDef } from "../draft";
import type { CanvasGlobals } from "../globals";
import { blockRows } from "./blockRows";

const spans = { type: "array", items: { type: "object" } };
const defs: Record<string, BlockDef> = {
  paragraph: { label: "Paragraph", schema: paragraphSchema },
  heading: { label: "Heading", schema: headingSchema },
  hero: { label: "Hero", schema: heroSchema },
  divider: { label: "Divider", schema: dividerSchema },
  list: { label: "List", schema: { type: "object", properties: { style: { type: "string" }, start: { type: "integer" }, items: { type: "array", items: { type: "object", properties: { spans } } } } } },
  global: { label: "Global block", kind: "global", schema: { type: "object", properties: { doc: { type: "string" } } } } as BlockDef,
};
const locked = { pricing: { label: "Pricing" } };
const p = (text: string, id = "a000000001") => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const rows = (blocks: unknown[], globals?: CanvasGlobals) => blockRows(blocks, defs, locked, globals);
const globals = (items: { doc: string; title: string }[]) => ({ list: [], byDoc: new Map(items.map((g) => [g.doc, g])) }) as unknown as CanvasGlobals;

describe("blockRows", () => {
  it("names a card and its summary, a text block and its text, a list and its first item", () => {
    const list = { id: "l000000001", type: "list", data: { style: "bullet", items: [{ spans: [{ text: "First" }] }, { spans: [{ text: "Second" }] }] } };
    expect(rows([{ id: "c000000001", type: "hero", data: { title: "Big sale" } }, p("Hello world"), list, { id: "v000000001", type: "divider", data: {} }]).map((r) => [r.name, r.line])).toEqual([
      ["Hero", "Big sale"],
      ["Paragraph", "Hello world"],
      ["List", "First"],
      ["Divider", ""],
    ]);
  });

  it("a type only some tested themes show says which; others have none", () => {
    const some = { ...defs, hero: { ...defs["hero"]!, onlyIn: ["Vantage", "Console"] } };
    const made = blockRows([{ id: "c000000001", type: "hero", data: {} }, p("x")], some, locked);
    expect(made.map((r) => r.onlyIn)).toEqual(["Only in Vantage, Console", undefined]);
  });

  it("a global block shows its title; it cannot be duplicated", () => {
    const g = { id: "g000000001", type: "global", data: { doc: "g1" } };
    expect(rows([g], globals([{ doc: "g1", title: "Delivery" }]))[0]).toMatchObject({ name: "Global block", line: "Delivery", duplicate: false, movable: true });
    // Its document is gone: only Delete is left, as on its card.
    expect(rows([g], globals([]))[0]).toMatchObject({ line: "Global block not found", duplicate: false, movable: false });
  });

  it("an empty paragraph in the middle reads Empty", () => {
    expect(rows([p(""), p("x", "b000000001")])[0]!.line).toBe("Empty");
  });

  it("a block of another theme is not movable; an unknown one moves but has no Duplicate", () => {
    const [other, unknown, raw] = rows([{ id: "x000000001", type: "pricing", data: {} }, { id: "y000000001", type: "gone", data: {} }, { type: 5 }]);
    expect(other).toMatchObject({ name: "Pricing", movable: false, duplicate: false });
    expect(unknown).toMatchObject({ name: "gone", movable: true, duplicate: false });
    expect(raw).toMatchObject({ name: "Unknown block", movable: true, duplicate: false });
  });

  it("a block without an id has no Duplicate", () => {
    const data = { title: "Hi" };
    expect(rows([{ id: "c000000001", type: "hero", data }, { type: "hero", data }]).map((r) => r.duplicate)).toEqual([true, false]);
  });

  it("the first cannot go up, the last cannot go down", () => {
    expect(rows([p("a"), p("b", "b000000001"), p("c", "c000000001")]).map((r) => [r.up, r.down])).toEqual([[false, true], [true, true], [true, false]]);
  });
});
