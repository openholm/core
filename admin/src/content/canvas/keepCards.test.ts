import { Editor } from "@tiptap/core";
import { NodeSelection, TextSelection } from "@tiptap/pm/state";
import { afterEach, describe, expect, it } from "vitest";
import { headingSchema, heroSchema, paragraphSchema } from "../../test/schemas";
import type { BlockDef } from "../draft";
import { blocksToDoc, docToBlocks } from "./convert";
import { keepCards, REMOVE_CARD } from "./keepCards";
import { canvasExtensions } from "./schema";

const defs: Record<string, BlockDef> = {
  paragraph: { label: "Paragraph", schema: paragraphSchema },
  heading: { label: "Heading", schema: headingSchema },
  hero: { label: "Hero", schema: heroSchema },
};
const p = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const card = { id: "c000000001", type: "hero", data: { title: "Hi" } };
const START = [p("a000000001", "a"), card, p("b000000001", "b"), p("d000000001", "d")];

let editor: Editor;
function make(on = true) {
  editor = new Editor({ extensions: [...canvasExtensions({ defs, onOpenCard: () => {} }), keepCards(() => on)], content: blocksToDoc(START, defs) });
  return editor;
}
afterEach(() => editor.destroy());
const blocks = () => docToBlocks(editor.getJSON()) as { id: string; data: unknown }[];

// Where the card stands: after the paragraph "a" (3 positions).
const CARD = 3;

describe("keepCards", () => {
  it("refuses deleting a selected card, cutting everything and typing over it", () => {
    make();
    editor.view.dispatch(editor.state.tr.setSelection(NodeSelection.create(editor.state.doc, CARD)));
    editor.commands.deleteSelection();
    expect(blocks()).toEqual(START);
    editor.commands.selectAll();
    editor.commands.deleteSelection();
    expect(blocks()).toEqual(START);
    editor.commands.selectAll();
    editor.view.dispatch(editor.state.tr.insertText("x"));
    expect(blocks()).toEqual(START);
    editor.commands.selectAll();
    editor.commands.insertContent("pasted");
    expect(blocks()).toEqual(START);
  });

  it("refuses putting another card in its place", () => {
    make();
    const other = editor.schema.nodes["openholmBlock"]!.create({ id: "z000000001", type: "hero", data: { title: "Other" } });
    editor.view.dispatch(editor.state.tr.replaceWith(CARD, CARD + 1, other));
    expect(blocks()).toEqual(START);
  });

  it("allows joining paragraphs, typing and editing the card's data", () => {
    make();
    // The start of the last paragraph.
    const last = editor.state.doc.content.size - 2;
    editor.view.dispatch(editor.state.tr.setSelection(TextSelection.create(editor.state.doc, last)));
    editor.commands.joinBackward();
    expect(blocks().map((b) => b.id)).toEqual(["a000000001", "c000000001", "b000000001"]);
    editor.commands.insertContentAt(1, "x");
    editor.view.dispatch(editor.state.tr.setNodeAttribute(CARD + 1, "data", { title: "New" }));
    expect(blocks()[0]!.data).toEqual({ spans: [{ text: "xa" }] });
    expect(blocks()[1]!.data).toEqual({ title: "New" });
  });

  it("lets the server's ids replace the card's", () => {
    make();
    editor.view.dispatch(editor.state.tr.setNodeAttribute(CARD, "id", "srv0000001").setMeta("openholmAdoptIds", true));
    expect(blocks()[1]!.id).toBe("srv0000001");
  });

  it("lets a deliberate removal through, and undoing an added card", () => {
    make();
    editor.view.dispatch(editor.state.tr.delete(CARD, CARD + 1).setMeta(REMOVE_CARD, true));
    expect(blocks().map((b) => b.id)).toEqual(["a000000001", "b000000001", "d000000001"]);
    editor.commands.undo();
    expect(blocks()).toEqual(START);
    const added = editor.schema.nodes["openholmBlock"]!.create({ id: "z000000001", type: "hero", data: {} });
    editor.view.dispatch(editor.state.tr.insert(0, added));
    expect(blocks()).toHaveLength(5);
    editor.commands.undo();
    expect(blocks()).toEqual(START);
  });

  it("does nothing when off", () => {
    make(false);
    editor.commands.selectAll();
    editor.commands.deleteSelection();
    expect(blocks()).toEqual([]);
  });
});
