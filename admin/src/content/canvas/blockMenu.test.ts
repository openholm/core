import { Editor } from "@tiptap/core";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { heroSchema, paragraphSchema } from "../../test/schemas";
import type { BlockDef } from "../draft";
import { deleteBlock, moveBlock, putBackBlock, takeBlock } from "./blockMenu";
import { blocksToDoc, docToBlocks } from "./convert";
import { canvasExtensions } from "./schema";

const defs: Record<string, BlockDef> = { paragraph: { label: "Paragraph", schema: paragraphSchema }, hero: { label: "Hero", schema: heroSchema } };
const p = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const hero = { id: "c000000001", type: "hero", data: { title: "Hi" } };

let editor: Editor;
let host: HTMLElement;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
});
afterEach(() => {
  editor.destroy();
  host.remove();
});
// As on a phone: the card guard is on.
function make(blocks: unknown[] = [p("a000000001", "a"), hero, p("b000000001", "b")]) {
  editor = new Editor({ element: host, extensions: canvasExtensions({ defs, onOpenCard: () => {}, keepCards: () => true }), content: blocksToDoc(blocks, defs) });
}
const ids = () => (docToBlocks(editor.getJSON()) as { id: string }[]).map((b) => b.id[0]).join("");

describe("block actions on a phone", () => {
  it("a move and a deletion without focus leave the text unfocused; with it they focus the text", () => {
    make();
    moveBlock(editor, 1, 2, false);
    expect(ids()).toBe("abc");
    takeBlock(editor, 2);
    expect(ids()).toBe("ab");
    expect(document.activeElement).toBe(document.body);
    deleteBlock(editor, 1);
    expect(document.activeElement).toBe(editor.view.dom);
  });

  it("putBack returns the block with its id behind the block it followed, after that one moved", () => {
    make();
    const taken = takeBlock(editor, 1)!;
    moveBlock(editor, 0, 1, false);
    expect(ids()).toBe("ba");
    putBackBlock(editor, taken);
    expect(ids()).toBe("bac");
    expect(docToBlocks(editor.getJSON())[2]).toEqual(hero);
  });

  it("putBack goes to the end when that block is gone, and to the top when it was the first", () => {
    make();
    const second = takeBlock(editor, 1)!;
    const first = takeBlock(editor, 0)!;
    putBackBlock(editor, second);
    expect(ids()).toBe("bc");
    putBackBlock(editor, first);
    expect(ids()).toBe("abc");
  });

  it("putBack to the end stays before the empty paragraph kept for the caret", () => {
    make([p("b000000001", "b"), p("a000000001", "a"), hero, p("e000000001", "")]);
    const card = takeBlock(editor, 2)!;
    takeBlock(editor, 1);
    putBackBlock(editor, card);
    expect(ids()).toBe("bc");
    expect(editor.state.doc.lastChild!.textContent).toBe("");
  });

  it("putBack does nothing when a block with that id is there again", () => {
    make();
    const taken = takeBlock(editor, 1)!;
    editor.commands.undo();
    expect(ids()).toBe("acb");
    putBackBlock(editor, taken);
    expect(ids()).toBe("acb");
  });

  it("deleting the only block leaves an empty paragraph, and putBack takes its place", () => {
    make([hero]);
    const taken = takeBlock(editor, 0)!;
    expect(ids()).toBe("");
    expect(editor.state.doc.childCount).toBe(1);
    putBackBlock(editor, taken);
    expect(editor.state.doc.childCount).toBe(1);
    expect(ids()).toBe("c");
  });

  // Stored without an id: in the stored shape, and off it (kept whole, never given an id).
  describe.each([
    ["in the stored shape", { type: "hero", data: { title: "Hi" } }],
    ["off the stored shape", { type: "hero", data: {}, extra: 1 }],
  ])("a block without an id, %s", (_, block) => {
    const types = () => (docToBlocks(editor.getJSON()) as { type: string }[]).map((b) => b.type).join(" ");

    it("comes back behind the block it followed", () => {
      make([p("a000000001", "a"), block, p("b000000001", "b")]);
      putBackBlock(editor, takeBlock(editor, 1)!);
      expect(types()).toBe("paragraph hero paragraph");
    });

    it("comes back once when Undo brought it back already", () => {
      make([p("a000000001", "a"), block, p("b000000001", "b")]);
      const taken = takeBlock(editor, 1)!;
      editor.commands.undo();
      expect(types()).toBe("paragraph hero paragraph");
      putBackBlock(editor, taken);
      expect(types()).toBe("paragraph hero paragraph");
    });

    it("comes back beside its twin", () => {
      make([p("a000000001", "a"), block, block]);
      putBackBlock(editor, takeBlock(editor, 2)!);
      expect(types()).toBe("paragraph hero hero");
    });
  });

  it("an index that is gone takes nothing", () => {
    make();
    expect(takeBlock(editor, 9)).toBeNull();
    expect(ids()).toBe("acb");
  });
});
