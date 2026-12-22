import { describe, expect, it } from "vitest";
import { paragraphSchema, heroSchema } from "../../test/schemas";
import { t } from "../../i18n/t";
import { fieldRows } from "./fieldRows";

const str = { type: "string" };
const obj = (properties: Record<string, unknown>, extra: Record<string, unknown> = {}) => ({ type: "object", properties, ...extra });

const faq = obj(
  {
    title: str,
    items: { type: "array", title: "Questions", items: obj({ question: str, answer: str }) },
    facts: { type: "array", title: "Facts", items: obj({ value: str, label: str }) },
  },
  { required: ["items"] },
);
const qs = (n: number) => Array.from({ length: n }, (_, i) => ({ question: `Q${i + 1}`, answer: `A${i + 1}` }));

const labels = (rows: ReturnType<typeof fieldRows>) => rows.map((r) => r.label);

describe("fieldRows", () => {
  it("skips fields the theme does not use", () => {
    const schema = obj({ title: str, caption: { type: "string", "x-openholm-unused": true } });
    expect(labels(fieldRows(schema, { title: "T", caption: "C" }, 5))).toEqual(["Title"]);
  });

  it("skips fields their condition hides, in the block and in a list item", () => {
    const caption = { type: "string", "x-openholm-visible-when": { field: "title", equals: "T" } };
    const schema = obj({ title: str, caption, items: { type: "array", title: "Items", items: obj({ title: str, caption }) } });
    const rows = fieldRows(schema, { title: "X", caption: "C", items: [{ title: "T", caption: "one" }, { title: "Y", caption: "two" }] }, 5);
    expect(rows.map((r) => r.pointer)).toEqual(["/title", "/items/0", "/items/1"]);
    expect(rows.slice(1).map((r) => r.value)).toEqual([{ kind: "text", text: "T · one" }, { kind: "text", text: "Y" }]);
  });

  it("fields in form order with form labels", () => {
    const schema = obj({ title: { type: "string", title: "Headline" }, lead: { type: "string", "x-openholm-label": "forms.spans.label" }, buttonLabel: str }, { "x-openholm-order": ["lead", "title"] });
    expect(labels(fieldRows(schema, { title: "T", lead: "L", buttonLabel: "B" }, 5))).toEqual(["Text", "Headline", "Button label"]);
  });

  it("strings and spans are text, whitespace collapsed", () => {
    const rows = fieldRows(heroSchema, { title: "  A \n B " }, 5);
    expect(rows.find((r) => r.pointer === "/title")?.value).toEqual({ kind: "text", text: "A B" });
    const p = fieldRows(paragraphSchema, { spans: [{ text: "Hi " }, { text: "there" }] }, 5);
    expect(p).toEqual([{ key: "/spans", label: t("forms.spans.label"), pointer: "/spans", value: { kind: "text", text: "Hi there" } }]);
  });

  it("object is one row of its parts", () => {
    const rows = fieldRows(heroSchema, { title: "T", action: { label: "Download", href: "/download" } }, 5);
    expect(rows.find((r) => r.pointer === "/action")).toEqual({ key: "/action", label: "Action", pointer: "/action", value: { kind: "text", text: "Download · /download" } });
  });

  it("media", () => {
    const schema = obj({ image: { type: "object", "x-openholm-widget": "media", properties: { id: str, alt: str } } });
    expect(fieldRows(schema, { image: { id: "abc123abc123", alt: "x" } }, 5)[0]!.value).toEqual({ kind: "media", pid: "abc123abc123", alt: "x" });
  });

  it("enum label, boolean, number", () => {
    const schema = obj({
      layout: { type: "string", enum: ["wide", "panels"], "x-openholm-enum-labels": { wide: "Wide" } },
      open: { type: "boolean" },
      shut: { type: "boolean" },
      limit: { type: "integer" },
    });
    const rows = fieldRows(schema, { layout: "wide", open: true, limit: 12 }, 5);
    expect(rows.map((r) => r.value)).toEqual([
      { kind: "text", text: "Wide" },
      { kind: "text", text: t("editor.rows.yes") },
      { kind: "text", text: t("editor.rows.no") },
      { kind: "text", text: "12" },
    ]);
  });

  it("form widget", () => {
    const schema = obj({ form: { type: "integer", "x-openholm-widget": "form" } });
    expect(fieldRows(schema, { form: 7 }, 5)[0]!.value).toEqual({ kind: "form", id: 7 });
  });

  it("list items are '<list> · n', N per list, then more", () => {
    const facts = [{ value: "1", label: "a" }, { value: "2", label: "b" }];
    const rows = fieldRows(faq, { title: "FAQ", items: qs(7), facts }, 5);
    expect(labels(rows)).toEqual(["Title", "Questions · 1", "Questions · 2", "Questions · 3", "Questions · 4", "Questions · 5", "", "Facts · 1", "Facts · 2"]);
    expect(rows[6]).toEqual({ key: "more:/items", label: "", pointer: "/items/5", value: { kind: "more", count: 2, list: "Questions" } });
    expect(rows[1]!.pointer).toBe("/items/0");
    const all = fieldRows(faq, { items: qs(7) }, 0);
    expect(all.filter((r) => r.label.startsWith("Questions"))).toHaveLength(7);
    expect(all.some((r) => r.value.kind === "more")).toBe(false);
  });

  it("item value joins its texts", () => {
    const schema = obj({
      items: { type: "array", title: "Cards", items: obj({ title: str, text: str, tags: { type: "array", items: obj({ name: str }) } }) },
      shots: { type: "array", title: "Shots", items: obj({ image: { type: "object", "x-openholm-widget": "media", properties: { id: str, alt: str } } }) },
    });
    const rows = fieldRows(schema, { items: [{ title: "Shopify", text: "Themes", tags: [{ name: "a" }, { name: "b" }] }], shots: [{ image: { id: "abc123abc123", alt: "" } }] }, 5);
    expect(rows[0]!.value).toEqual({ kind: "text", text: `Shopify · Themes · ${t("editor.card.items", { n: 2 })}` });
    expect(rows[1]!.value).toEqual({ kind: "media", pid: "abc123abc123", alt: "" });
  });

  it("item texts first, enum keys without labels left out", () => {
    const schema = obj({
      items: {
        type: "array",
        title: "Features",
        items: obj({
          anchor: str,
          title: { type: "string", "x-openholm-text": true },
          text: { type: "string", "x-openholm-text": true },
          icon: { type: "string", enum: ["wifi-off", "bolt"] },
          layout: { type: "string", enum: ["half", "wide"], "x-openholm-enum-labels": { half: "Half" } },
        }),
      },
    });
    const rows = fieldRows(schema, { items: [{ anchor: "offline", title: "Works offline", text: "No network", icon: "wifi-off", layout: "half" }] }, 5);
    expect(rows[0]!.value).toEqual({ kind: "text", text: "Works offline · No network · offline · Half" });
  });

  it("string lists and id lists", () => {
    const schema = obj({
      highlights: { type: "array", items: str },
      docs: { type: "array", "x-openholm-widget": "ref", items: str },
      cats: { type: "array", "x-openholm-widget": "terms", items: str },
    });
    const rows = fieldRows(schema, { highlights: ["Fast", "Small"], docs: ["a", "b", "c"], cats: ["x"] }, 5);
    expect(rows.map((r) => r.value)).toEqual([
      { kind: "text", text: "Fast, Small" },
      { kind: "text", text: t("editor.card.items", { n: 3 }) },
      { kind: "text", text: t("editor.card.itemsOne") },
    ]);
  });

  it("empty values", () => {
    const rows = fieldRows(faq, { title: "", items: [], facts: [] }, 5);
    expect(rows).toEqual([
      { key: "/title", label: "Title", pointer: "/title", value: { kind: "empty", required: false } },
      { key: "/items", label: "Questions", pointer: "/items", value: { kind: "empty", required: true } },
      { key: "/facts", label: "Facts", pointer: "/facts", value: { kind: "empty", required: false } },
    ]);
    const hero = fieldRows(heroSchema, { action: { label: "", href: "" } }, 5);
    expect(hero.find((r) => r.pointer === "/title")!.value).toEqual({ kind: "empty", required: true });
    expect(hero.find((r) => r.pointer === "/action")!.value).toEqual({ kind: "empty", required: false });
  });

  it("default", () => {
    const schema = obj({
      layout: { type: "string", enum: ["wide", "panels"], default: "wide", "x-openholm-enum-labels": { wide: "Wide" } },
      limit: { type: "integer", default: 12 },
    });
    expect(fieldRows(schema, {}, 5).map((r) => r.value)).toEqual([
      { kind: "default", text: "Wide" },
      { kind: "default", text: "12" },
    ]);
  });

  it("new block with empty data", () => {
    expect(labels(fieldRows(heroSchema, {}, 5))).toEqual(["Eyebrow", "Title", "Lead", "Action"]);
    expect(fieldRows(heroSchema, null, 5)).toEqual([]);
  });

  it("resolves $ref properties", () => {
    const schema = { type: "object", properties: { body: { $ref: "#/$defs/text" } }, $defs: { text: { type: "string", title: "Body" } } };
    expect(fieldRows(schema, { body: "B" }, 5)).toEqual([{ key: "/body", label: "Body", pointer: "/body", value: { kind: "text", text: "B" } }]);
  });

  it("no properties, no rows", () => {
    expect(fieldRows({ type: "object", additionalProperties: false }, {}, 5)).toEqual([]);
  });
});
