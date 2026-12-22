import { describe, expect, it } from "vitest";
import { heroSchema, paragraphSchema } from "../../test/schemas";
import { cardSummary } from "./cardSummary";

const productHero = {
  type: "object",
  properties: { eyebrow: { type: "string" }, title: { type: "string" }, lead: { type: "string" } },
};

const cards = {
  type: "object",
  properties: {
    heading: { type: "string" },
    items: { type: "array", items: { type: "object", properties: { eyebrow: { type: "string" }, title: { type: "string" }, text: { type: "string" } } } },
  },
};

const names = (...titles: string[]) => titles.map((title) => ({ title }));

describe("cardSummary", () => {
  it("skips fields the theme does not use", () => {
    const schema = {
      type: "object",
      properties: {
        title: { type: "string", "x-openholm-unused": true },
        lead: { type: "string" },
        link: { type: "object", "x-openholm-unused": true },
      },
    };
    expect(cardSummary(schema, { title: "Hidden", lead: "Shown", link: { label: "Go" } })).toBe("Shown");
  });

  it("leaves out what a condition hides", () => {
    const lead = { type: "string", "x-openholm-visible-when": { field: "on" } };
    const schema = { type: "object", properties: { on: { type: "boolean" }, lead, items: { type: "array", items: { type: "object", properties: { on: { type: "boolean" }, lead } } } } };
    expect(cardSummary(schema, { on: false, lead: "Hidden", items: [{ lead: "no" }, { on: true, lead: "yes" }] })).toBe("2 items: yes");
    expect(cardSummary(schema, { on: true, lead: "Shown" })).toBe("Shown");
  });

  it("eyebrow never leads", () => {
    expect(cardSummary(productHero, { eyebrow: "$ ./audit", title: "", lead: "Шаблони" })).toBe("Шаблони");
    expect(cardSummary(productHero, { eyebrow: "$ ./audit", title: "Audit" })).toBe("Audit");
  });

  it("title, then the button's label", () => {
    expect(cardSummary(heroSchema, { title: "Шаблони та плагіни", action: { label: "Переглянути каталог", href: "/c" } })).toBe(
      "Шаблони та плагіни · «Переглянути каталог»",
    );
  });

  it("counts and names the items of the first list", () => {
    expect(cardSummary(cards, { items: names("Shopify", "WooCommerce", "Magento") })).toBe("3 items: Shopify, WooCommerce, Magento");
    expect(cardSummary(cards, { heading: "Платформи", items: names("Shopify", "WooCommerce", "Magento") })).toBe(
      "Платформи · 3 items: Shopify, WooCommerce, Magento",
    );
    expect(cardSummary(cards, { items: names("a", "b", "c", "d", "e") })).toBe("5 items: a, b, c, …");
    expect(cardSummary(cards, { items: names("Shopify") })).toBe("1 item: Shopify");
    expect(cardSummary(cards, { items: [] })).toBe("");
  });

  it("spans flatten to plain text", () => {
    expect(cardSummary(paragraphSchema, { spans: [{ text: "Hello " }, { text: "world", marks: ["strong"] }] })).toBe("Hello world");
  });

  it("says nothing without content", () => {
    expect(cardSummary(heroSchema, {})).toBe("");
    expect(cardSummary(heroSchema, null)).toBe("");
  });

  it("cuts a long line at 120 characters", () => {
    const line = cardSummary(heroSchema, { title: "a".repeat(300) });
    expect(line).toHaveLength(120);
    expect(line.endsWith("…")).toBe(true);
  });
});
