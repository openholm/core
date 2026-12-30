import { describe, expect, it } from "vitest";
import { compareEntries } from "../../history/diff";
import { heroSchema, paragraphSchema } from "../../test/schemas";
import type { Row } from "./rows";
import { buildRows, changedKeys, getAt, isChanged, setAt } from "./rows";

const fields = {
  type: "object",
  required: ["title"],
  properties: {
    title: { type: "string", title: "Title", maxLength: 200 },
    summary: { type: "string", title: "Summary", maxLength: 500 },
    cover: { type: "object", title: "Cover", "x-openholm-widget": "media", properties: { pid: { type: "string" }, alt: { type: "string" } } },
    author: { type: "string", title: "Author", "x-openholm-shared": true, "x-openholm-widget": "ref" },
    seo: { type: "object", title: "SEO", properties: { title: { type: "string", title: "SEO title", maxLength: 200 }, noindex: { type: "boolean", title: "Hide" } } },
  },
};

const coll = {
  fields,
  blocks: { hero: { label: "Hero", schema: heroSchema }, paragraph: { label: "Paragraph", schema: paragraphSchema } },
};

const hero = (id: string, title: string, lead: string) => ({ id, type: "hero", data: { title, lead } });
const para = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });

const source = {
  fields: { title: "Привіт", summary: "Коротко", author: "d-author", seo: { title: "SEO uk" } },
  blocks: [hero("b1", "Герой", "Лід"), para("b2", "Текст")],
};
const target = {
  fields: { title: "Hello", summary: "Short", author: "d-author", seo: { title: "SEO en" } },
  blocks: [hero("b1", "Hero", "Lead"), para("b2", "Text")],
};

function rowsOf(out: ReturnType<typeof buildRows>): Row[] {
  if ("mismatch" in out) throw new Error("unexpected mismatch");
  return out;
}

describe("buildRows", () => {
  it("leaves out the fields the site's theme does not use", () => {
    const hidden = { ...fields, properties: { ...fields.properties, summary: { ...fields.properties.summary, "x-openholm-unused": true } } };
    const heroHidden = { ...heroSchema, properties: { ...(heroSchema.properties as Record<string, object>), lead: { type: "string", "x-openholm-unused": true } } };
    const c = { fields: hidden, blocks: { ...coll.blocks, hero: { label: "Hero", schema: heroHidden } } };
    const rows = buildRows(source, source, c) as Row[];
    expect(rows.some((r) => r.key === "/fields/summary")).toBe(false);
    expect(rows.some((r) => r.key === "/blocks/0/data/lead")).toBe(false);
    expect(rows.some((r) => r.key === "/blocks/0/data/title")).toBe(true);
  });

  it("leaves out a field its condition hides on both sides", () => {
    const lead = { type: "string", "x-openholm-visible-when": { field: "title", equals: "Show" } };
    const c = {
      fields: { type: "object", properties: { title: { type: "string" }, summary: lead, seo: { type: "object", properties: { title: { type: "string" }, lead } } } },
      blocks: { hero: { label: "Hero", schema: { type: "object", properties: { title: { type: "string" }, lead } } } },
    };
    const side = (title: string) => ({ fields: { title, summary: "s", seo: { title, lead: "l" } }, blocks: [hero("b1", title, "l")] });
    const conditional = (a: string, b: string) => rowsOf(buildRows(side(a), side(b), c)).map((r) => r.key).filter((k) => !k.endsWith("title"));
    expect(conditional("Hide", "Hide")).toEqual([]);
    expect(conditional("Hide", "Show")).toEqual(["/fields/summary", "/fields/seo/lead", "/blocks/0/data/lead"]);
  });

  it("lists the top fields in schema order, then each block's fields, then the shared ones", () => {
    const rows = rowsOf(buildRows(source, target, coll));
    expect(rows.map((r) => r.key)).toEqual([
      "/fields/title",
      "/fields/summary",
      "/fields/seo/title",
      "/blocks/0/data/title",
      "/blocks/0/data/lead",
      "/blocks/1/data/spans",
      "/fields/author",
    ]);
    expect(rows.map((r) => r.label)).toEqual(["Title", "Summary", "SEO · SEO title", "Title", "Lead", "Text", "Author"]);
    expect(rows.map((r) => r.kind)).toEqual(["text", "text", "text", "text", "text", "rich", "other"]);
    expect(rows[0]).toMatchObject({ source: "Привіт", target: "Hello", shared: false, required: true });
    expect(rows[5]).toMatchObject({ source: [{ text: "Текст" }], target: [{ text: "Text" }] });
  });

  it("names block groups by position and label", () => {
    const rows = rowsOf(buildRows(source, target, coll));
    expect([...new Set(rows.filter((r) => !r.shared).map((r) => r.group))]).toEqual(["Fields", "Block 1 · Hero", "Block 2 · Paragraph"]);
  });

  it("marks shared fields and leaves out values empty on both sides", () => {
    const rows = rowsOf(buildRows(source, target, coll));
    const shared = rows.filter((r) => r.shared);
    expect(shared.map((r) => r.key)).toEqual(["/fields/author"]);
    expect(shared[0]).toMatchObject({ source: "d-author", group: "Not translated here" });
    // No cover and no noindex on either side: no rows.
    expect(rows.some((r) => r.key.startsWith("/fields/cover") || r.key === "/fields/seo/noindex")).toBe(false);
    // A media value is shown read-only.
    const withCover = rowsOf(buildRows({ ...source, fields: { ...source.fields, cover: { pid: "abc", alt: "Кіт" } } }, target, coll));
    expect(withCover.find((r) => r.key === "/fields/cover")?.kind).toBe("other");
  });

  it("reports a mismatch when block count or types differ, keeping the field rows", () => {
    const fewer = buildRows(source, { ...target, blocks: [hero("b1", "Hero", "Lead")] }, coll);
    expect("mismatch" in fewer).toBe(true);
    const swapped = buildRows(source, { ...target, blocks: [para("b2", "Text"), hero("b1", "Hero", "Lead")] }, coll);
    expect("mismatch" in swapped).toBe(true);
    if (!("mismatch" in swapped)) return;
    expect(swapped.rows.map((r) => r.key)).toEqual(["/fields/title", "/fields/summary", "/fields/seo/title", "/fields/author"]);
  });
});

describe("pointers and changes", () => {
  it("reads and sets a value by pointer without touching the rest", () => {
    const doc = { slug: "x", fields: { title: "A", seo: { title: "S" } }, blocks: [hero("b1", "H", "L")] };
    const next = setAt(doc, "/blocks/0/data/lead", "L2");
    expect(getAt(next, "/blocks/0/data/lead")).toBe("L2");
    expect(next.fields).toBe(doc.fields);
    expect(getAt(doc, "/blocks/0/data/lead")).toBe("L");
    expect(getAt(setAt(doc, "/fields/seo/title", "S2"), "/fields/seo")).toEqual({ title: "S2" });
  });

  it("turns a source comparison into row keys", () => {
    const a = { slug: "x", fields: { title: "Привіт", summary: "Старе" }, blocks: [hero("b1", "Герой", "Лід"), para("b2", "Текст")] };
    const b = { slug: "x", fields: { title: "Привіт", summary: "Нове" }, blocks: [hero("b1", "Герой", "Новий лід"), para("b2", "Текст"), para("b3", "Ще")] };
    const keys = changedKeys(compareEntries(a, b, coll.blocks));
    expect(keys).toEqual(["/fields/summary", "/blocks/0/data/lead", "/blocks/2"]);
    expect(isChanged("/fields/summary", keys)).toBe(true);
    expect(isChanged("/blocks/2/data/spans", keys)).toBe(true);
    expect(isChanged("/blocks/0/data/title", keys)).toBe(false);
  });
});

describe("texts for a theme", () => {
  const text = { type: "string", maxLength: 80, "x-openholm-text": true };
  const def = { label: "Hero", schema: { type: "object", properties: { eyebrow: text, title: text, count: { type: "integer" } } } };
  const c = { fields: { type: "object", properties: {} }, blocks: { hero: def } };
  const names = [{ id: "console", name: "Console" }, { id: "vantage", name: "Vantage" }];
  const block = (themes?: Record<string, Record<string, string>>, data: Record<string, unknown> = { eyebrow: "E", title: "T" }) => ({ id: "b1", type: "hero", data, ...(themes ? { themes } : {}) });
  const side = (b: unknown) => ({ fields: {}, blocks: [b] });

  it("has a row below its field for a text on either side", () => {
    const rows = rowsOf(buildRows(side(block({ console: { eyebrow: "src" } })), side(block({ vantage: { title: "tgt" } })), c, names));
    expect(rows.map((r) => [r.key, r.label])).toEqual([
      ["/blocks/0/data/eyebrow", "Eyebrow"],
      ["/blocks/0/themes/console/eyebrow", "Eyebrow · only in Console"],
      ["/blocks/0/data/title", "Title"],
      ["/blocks/0/themes/vantage/title", "Title · only in Vantage"],
    ]);
    expect(rows[1]).toMatchObject({ kind: "text", source: "src", target: undefined, group: "Block 1 · Hero" });
    expect(rows[3]).toMatchObject({ source: undefined, target: "tgt" });
  });

  it("has the row without a common value, names an unknown theme by its id and none for a theme's own block", () => {
    const only = side(block({ gone: { eyebrow: "x" } }, { title: "T" }));
    expect(rowsOf(buildRows(only, only, c, names)).map((r) => r.label)).toEqual(["Eyebrow · only in gone", "Title"]);
    const own = { fields: c.fields, blocks: { hero: { ...def, themeOwn: true } } };
    expect(rowsOf(buildRows(only, only, own, names)).map((r) => r.key)).toEqual(["/blocks/0/data/title"]);
  });

  it("is written into the target's themes", () => {
    const next = setAt(side(block()), "/blocks/0/themes/console/eyebrow", "$");
    expect((next.blocks[0] as Record<string, unknown>)["themes"]).toEqual({ console: { eyebrow: "$" } });
  });

  it("is marked as changed alone, shown word by word, and makes the block edited", () => {
    const a = { slug: "a", fields: {}, blocks: [block({ console: { eyebrow: "old words" } })] };
    const b = { slug: "a", fields: {}, blocks: [block({ console: { eyebrow: "new words" } })] };
    const cmp = compareEntries(a, b, c.blocks);
    expect(cmp.blocks[0]!.kind).toBe("edited");
    const prop = cmp.blocks[0]!.props.find((p) => p.theme === "console")!;
    expect(prop).toMatchObject({ key: "eyebrow", kind: "edited" });
    expect(prop.parts.map((p) => p.kind)).toContain("ins");
    const keys = changedKeys(cmp);
    expect(keys).toEqual(["/blocks/0/themes/console/eyebrow"]);
    expect(isChanged("/blocks/0/data/eyebrow", keys)).toBe(false);
  });
});
