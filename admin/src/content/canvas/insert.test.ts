import { Editor } from "@tiptap/core";
import { afterEach, describe, expect, it } from "vitest";
import { headingSchema, heroSchema, paragraphSchema } from "../../test/schemas";
import type { BlockDef, PatternDef } from "../draft";
import { blocksToDoc, docToBlocks } from "./convert";
import type { Pick, Place } from "./insert";
import { nodesOf, rangeOf } from "./insert";
import { canvasExtensions } from "./schema";

const defs: Record<string, BlockDef> = {
  paragraph: { label: "Paragraph", schema: paragraphSchema },
  heading: { label: "Heading", schema: headingSchema },
  hero: { label: "Hero", schema: heroSchema },
};
const p = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const hero = { id: "c000000001", type: "hero", data: { title: "Hi" } };
const patterns: PatternDef[] = [{ id: "offer", label: "Offer", description: "", blocks: [{ id: "same000001", type: "heading", data: { level: 2, spans: [{ text: "Offer" }] } }, { type: "pricing", data: {} }, { type: "hero", data: { title: "Now" } }] }];

let editor: Editor;
afterEach(() => editor.destroy());
function make(blocks: unknown[]) {
  // A test may build several, one after another.
  editor?.destroy();
  editor = new Editor({ extensions: canvasExtensions({ defs, onOpenCard: () => {} }), content: blocksToDoc(blocks, defs) });
}
// What the document reads after a paragraph "new" was put at the place.
function put(place: Place) {
  const { state } = editor;
  const { from, to } = rangeOf(state.doc, place);
  const node = state.schema.nodes["paragraph"]!.create(null, state.schema.text("new"));
  editor.view.dispatch(state.tr.replaceWith(from, to, node));
  const out: string[] = [];
  editor.state.doc.forEach((n) => void out.push(n.type.name === "openholmBlock" ? "[card]" : n.textContent));
  return out;
}

describe("rangeOf", () => {
  it("end: in place of the empty last paragraph, else after the last block", () => {
    make([p("a000000001", "a"), hero, p("b000000001", "")]);
    expect(put({ at: "end" })).toEqual(["a", "[card]", "new"]);
    make([p("a000000001", "a"), hero]);
    expect(put({ at: "end" })).toEqual(["a", "[card]", "new"]);
    make([]);
    expect(put({ at: "end" })).toEqual(["new"]);
  });

  it("caret: in place of an empty paragraph, else after that block", () => {
    make([p("a000000001", "a"), p("b000000001", ""), hero]);
    expect(put({ at: "caret", index: 1 })).toEqual(["a", "new", "[card]"]);
    make([p("a000000001", "a"), hero]);
    expect(put({ at: "caret", index: 0 })).toEqual(["a", "new", "[card]"]);
  });

  it("before and after never replace, also beside an empty paragraph", () => {
    make([p("a000000001", ""), hero]);
    expect(put({ at: "before", index: 0 })).toEqual(["new", "", "[card]"]);
    make([p("a000000001", ""), hero]);
    expect(put({ at: "after", index: 0 })).toEqual(["", "new", "[card]"]);
  });

  it("an index that is gone means the end", () => {
    make([p("a000000001", "a"), hero]);
    expect(put({ at: "before", index: 7 })).toEqual(["a", "[card]", "new"]);
    make([p("a000000001", "a"), hero]);
    expect(put({ at: "caret", index: -1 })).toEqual(["a", "[card]", "new"]);
  });

  it("with an id the place is where that block stands now; the block is gone: the end", () => {
    const blocks = [p("a000000001", "a"), hero, p("b000000001", "b")];
    make(blocks);
    expect(put({ at: "after", index: 0, id: "b000000001" })).toEqual(["a", "[card]", "b", "new"]);
    make(blocks);
    expect(put({ at: "before", index: 0, id: "b000000001" })).toEqual(["a", "[card]", "new", "b"]);
    make(blocks);
    expect(put({ at: "after", index: 0, id: "gone000001" })).toEqual(["a", "[card]", "b", "new"]);
    // A block off the stored shape is kept whole, its id in it.
    make([p("a000000001", "a"), { ...hero, extra: 1 }, p("b000000001", "b")]);
    expect(put({ at: "after", index: 0, id: "c000000001" })).toEqual(["a", "[card]", "new", "b"]);
  });
});

describe("nodesOf", () => {
  const read = (pick: Pick, globalType?: string) =>
    docToBlocks({ type: "doc", content: nodesOf(pick, editor.schema, defs, patterns, globalType).map((n) => n.toJSON()) }) as { id: string; type: string; data: unknown }[];

  it("a pattern gives every block a fresh id; a type the theme lost is left out", () => {
    make([]);
    const one = read({ kind: "pattern", id: "offer" });
    const two = read({ kind: "pattern", id: "offer" });
    expect(one.map((b) => b.type)).toEqual(["heading", "hero"]);
    const ids = [...one, ...two].map((b) => b.id);
    expect(new Set(ids).size).toBe(4);
    expect(ids).not.toContain("same000001");
  });

  it("a card starts with its schema's new value, a heading at the first level, a global block as a reference", () => {
    make([]);
    expect(read({ kind: "block", item: { type: "hero", label: "Hero", group: "sections" } })[0]).toMatchObject({ type: "hero", data: expect.any(Object) });
    const { doc } = editor.state;
    expect(doc.childCount).toBe(1);
    expect(nodesOf({ kind: "block", item: { type: "heading", label: "Heading", group: "text" } }, editor.schema, defs, patterns)[0]!.attrs["level"]).toBe(2);
    expect(read({ kind: "global", doc: "g1" }, "global")[0]).toMatchObject({ type: "global", data: { doc: "g1" } });
  });

  it("what the site no longer offers gives nothing", () => {
    make([]);
    expect(nodesOf({ kind: "pattern", id: "gone" }, editor.schema, defs, patterns)).toEqual([]);
    expect(nodesOf({ kind: "global", doc: "g1" }, editor.schema, defs, patterns)).toEqual([]);
    expect(nodesOf({ kind: "block", item: { type: "gone", label: "Gone", group: "text" } }, editor.schema, defs, patterns)).toEqual([]);
  });
});
