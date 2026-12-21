import { describe, expect, it } from "vitest";
import type { BlockDef } from "./draft";
import fixture from "./summary.fixture.json";
import { summaryOf } from "./summary";

// The same cases as openholm.com/modules/blocks/text_test.go (TestSummaryFixture): the SEO panel shows what the site generates.
// A schema holding the text properties: "title" a marked property, "items[].title" a marked one inside an array of objects.
function schemaOf(paths: string[]) {
  const properties: Record<string, unknown> = {};
  const arrays: Record<string, Record<string, unknown>> = {};
  for (const p of paths) {
    const [arr, sub] = p.split("[].");
    if (sub === undefined) properties[p] = { "x-openholm-text": true };
    else {
      arrays[arr!] ??= {};
      arrays[arr!]![sub] = { "x-openholm-text": true };
      properties[arr!] = { type: "array", items: { type: "object", properties: arrays[arr!] } };
    }
  }
  return { properties };
}

const defs: Record<string, BlockDef> = Object.fromEntries(
  Object.entries(fixture.textProps).map(([type, props]) => [
    type,
    { label: type, schema: schemaOf(props) },
  ]),
);

describe("summaryOf", () => {
  it.each(fixture.cases)("$name", ({ blocks, n, want }) => {
    expect(summaryOf(blocks, defs, n)).toBe(want);
  });

  it("reads the spans inside the items of a list, in order", () => {
    // A list's schema marks nothing: its text is the "spans" of every item, as in the Go textProps.
    const list: Record<string, BlockDef> = {
      list: {
        label: "List",
        schema: {
          properties: {
            style: { type: "string" },
            items: { type: "array", items: { type: "object", properties: { spans: { type: "array" } } } },
          },
        },
      },
      paragraph: defs["paragraph"]!,
    };
    const blocks = [
      { type: "list", data: { style: "bullet", items: [{ spans: [{ text: "One " }, { text: "fish", marks: ["em"] }] }, { spans: [{ text: "Two" }] }, { spans: [{ text: "" }] }] } },
      { type: "paragraph", data: { spans: [{ text: "After" }] } },
    ];
    expect(summaryOf(blocks, list)).toBe("One fish. Two. After");
  });

  it("is empty for no blocks", () => {
    expect(summaryOf([], defs)).toBe("");
  });
});
