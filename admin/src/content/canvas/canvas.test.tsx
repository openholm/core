import { Editor } from "@tiptap/core";
import Document from "@tiptap/extension-document";
import Paragraph from "@tiptap/extension-paragraph";
import Text from "@tiptap/extension-text";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createRef } from "react";
import { describe, expect, it, vi } from "vitest";
import type { Span } from "../../forms/inline/spans";
import { docToSpans, spansToDoc } from "../../forms/inline/spans";
import { codeSchema, dividerSchema, headingSchema, heroSchema, listSchema, paragraphSchema, quoteSchema } from "../../test/schemas";
import type { BlockDef, StarterDef, UnavailableDef, UnsupportedDef } from "../draft";
import { pruneErrors, seedDraft, themeTextFields } from "../draft";
import { duplicateBlock } from "./blockMenu";
import { Canvas } from "./Canvas";
import type { CanvasHandle } from "./Canvas";
import { blocksToDoc, docToBlocks, headingLevels, isTextBlock, newBlockId } from "./convert";

const defs: Record<string, BlockDef> = {
  paragraph: { label: "Paragraph", schema: paragraphSchema },
  heading: { label: "Heading", schema: headingSchema },
  hero: { label: "Hero", schema: heroSchema, icon: "panel-top", group: "sections" },
  quote: { label: "Quote", schema: quoteSchema },
  code: { label: "Code", schema: codeSchema },
  list: { label: "List", schema: listSchema },
  divider: { label: "Divider", schema: dividerSchema },
};

const ID = /^[0-9a-f]{10}$/;

// One block of every built-in schema, in the shapes the canvas writes back, plus an unknown and an odd one.
const everyBlock: unknown[] = [
  {
    id: "p00000001",
    type: "paragraph",
    data: {
      spans: [
        { text: "Plain " },
        { text: "bold", marks: ["strong"] },
        { text: " and ", marks: ["em"] },
        { text: "all", marks: ["strong", "em", "code"], href: "https://example.com" },
        { text: " see " },
        { text: "About", docref: { type: "pages.page", doc: "d42" } },
        { text: "mail", href: "mailto:a@b.c" },
      ],
    },
    anchor: "intro",
  },
  { id: "h00000001", type: "heading", data: { level: 3, spans: [{ text: "Title " }, { text: "x", marks: ["code"] }] } },
  { id: "e00000001", type: "hero", data: { eyebrow: "Hi", title: "Hello", lead: "Long lead", action: { label: "Go", href: "/go" } } },
  { id: "q00000001", type: "quote", data: { spans: [{ text: "Be brief." }], attribution: "Someone" } },
  { id: "q00000002", type: "quote", data: { spans: [{ text: "No name", marks: ["em"] }] } },
  { id: "c00000001", type: "code", data: { text: "func main() {\n\tfmt.Println(1)\n}\n", language: "go" } },
  { id: "c00000002", type: "code", data: { text: "" } },
  {
    id: "l00000001",
    type: "list",
    data: { style: "bullet", items: [{ spans: [{ text: "One " }, { text: "two", marks: ["strong"] }] }, { spans: [{ text: "" }] }, { spans: [{ text: "See " }, { text: "us", href: "/us" }] }] },
    anchor: "points",
  },
  { id: "l00000002", type: "list", data: { style: "number", start: 3, items: [{ spans: [{ text: "Third" }] }] } },
  { id: "l00000003", type: "list", data: { style: "number", start: 1, items: [{ spans: [{ text: "Kept as one" }] }] } },
  { id: "l00000004", type: "list", data: { style: "number", items: [{ spans: [{ text: "From one" }] }] } },
  // An item with a property the canvas does not keep, a bullet list with a start, and no items: cards, unchanged.
  { id: "l00000005", type: "list", data: { style: "bullet", items: [{ spans: [{ text: "x" }], note: "y" }] } },
  { id: "l00000006", type: "list", data: { style: "bullet", start: 2, items: [{ spans: [{ text: "x" }] }] } },
  { id: "l00000007", type: "list", data: { style: "number", start: 0, items: [{ spans: [{ text: "x" }] }] } },
  { id: "l00000008", type: "list", data: { style: "bullet", items: [] } },
  { id: "d00000001", type: "divider", data: {} },
  { id: "g00000001", type: "gallery", data: { images: [1, 2], caption: { nested: true } }, anchor: "pics" },
  // Off the text shape (an unknown property): kept as a card, unchanged.
  { id: "p00000002", type: "paragraph", data: { spans: [{ text: "x" }], align: "center" } },
  // Not a block at all: kept whole.
  "stray",
  { id: "p00000003", type: "paragraph", data: { spans: [{ text: "" }] } },
  { id: "p00000004", type: "paragraph", data: { spans: [{ text: "last" }] } },
];

function editorOf(el: HTMLElement): Editor {
  return (el as HTMLElement & { editor: Editor }).editor;
}

function renderCanvas(
  initial: unknown[],
  onChange = vi.fn(),
  props: {
    readOnly?: boolean;
    errors?: Record<string, string>;
    starters?: StarterDef[];
    defs?: Record<string, BlockDef>;
    unavailable?: Record<string, UnavailableDef>;
    unsupported?: Record<string, UnsupportedDef>;
    site?: number;
    rows?: { limit: number };
    marked?: string;
  } = {},
) {
  const ref = createRef<CanvasHandle>();
  render(
    <Canvas
      ref={ref}
      initial={initial}
      defs={props.defs ?? defs}
      unavailable={props.unavailable}
      unsupported={props.unsupported}
      site={props.site}
      rows={props.rows}
      marked={props.marked}
      starters={props.starters}
      errors={props.errors ?? {}}
      readOnly={props.readOnly ?? false}
      onChange={onChange}
    />,
  );
  const box = screen.getByRole("textbox", { name: "Page content" });
  return { box, editor: editorOf(box), onChange, ref };
}

const blocksOf = (editor: Editor) => docToBlocks(editor.getJSON());

// jsdom has no ClipboardEvent; the paste logic only needs an event to pass along.
const paste = () => new Event("paste") as ClipboardEvent;

describe("canvas conversion", () => {
  it("round trips every built-in block schema", () => {
    // As JSON, and through the editor's schema.
    expect(docToBlocks(blocksToDoc(everyBlock, defs))).toEqual(everyBlock);
    const { editor } = renderCanvas(everyBlock);
    expect(blocksOf(editor)).toEqual(everyBlock);
    // Text blocks are text nodes; the others are cards.
    expect(editor.getJSON().content?.map((n) => n.type)).toEqual([
      "paragraph",
      "heading",
      "openholmBlock",
      "quote",
      "quote",
      "codeBlock",
      "codeBlock",
      "bulletList",
      "orderedList",
      "orderedList",
      "orderedList",
      "openholmBlock",
      "openholmBlock",
      "openholmBlock",
      "openholmBlock",
      "openholmBlock",
      "openholmBlock",
      "openholmBlock",
      "openholmBlock",
      "paragraph",
      "paragraph",
    ]);
  });

  it("a list block round trips with its ids, anchor and numbering", () => {
    const numbered = { id: "l00000001", type: "list", data: { style: "number", start: 3, items: [{ spans: [{ text: "a", marks: ["em"] }] }, { spans: [{ text: "b" }] }] }, anchor: "steps" };
    const doc = blocksToDoc([numbered], defs);
    expect(doc.content).toEqual([
      {
        type: "orderedList",
        attrs: { id: "l00000001", anchor: "steps", start: 3 },
        content: [
          { type: "listItem", content: [{ type: "text", text: "a", marks: [{ type: "italic" }] }] },
          { type: "listItem", content: [{ type: "text", text: "b" }] },
        ],
      },
    ]);
    expect(docToBlocks(doc)).toEqual([numbered]);
    // A list of the canvas shape, through the editor.
    expect(blocksOf(renderCanvas([numbered]).editor)).toEqual([numbered]);
  });

  it("a list with a property the canvas does not keep stays a card", () => {
    const odd = { id: "l00000001", type: "list", data: { style: "bullet", items: [{ spans: [{ text: "a" }] }], extra: true } };
    expect(isTextBlock(odd, defs)).toBe(false);
    expect(blocksToDoc([odd], defs).content?.[0]?.type).toBe("openholmBlock");
    expect(docToBlocks(blocksToDoc([odd], defs))).toEqual([odd]);
    // The same when the block's schema, not the data, has a property the canvas does not know.
    const wider: Record<string, BlockDef> = { ...defs, list: { label: "List", schema: { properties: { style: {}, items: {}, ordered: {} } } } };
    const plain = { id: "l00000002", type: "list", data: { style: "bullet", items: [{ spans: [{ text: "a" }] }] } };
    expect(isTextBlock(plain, wider)).toBe(false);
    expect(isTextBlock(plain, defs)).toBe(true);
  });

  it("keeps an empty list empty", () => {
    expect(docToBlocks(blocksToDoc([], defs))).toEqual([]);
    const { editor } = renderCanvas([]);
    expect(blocksOf(editor)).toEqual([]);
  });

  it("reads heading levels from the schema", () => {
    expect(headingLevels(defs["heading"])).toEqual([2, 3, 4]);
    expect(headingLevels({ label: "H", schema: { properties: { level: { type: "integer", enum: [4, 2] } } } })).toEqual([2, 4]);
  });

  it("docref mark round trips", () => {
    const spans: Span[] = [{ text: "see " }, { text: "About", marks: ["strong"], docref: { type: "pages.page", doc: "d1" } }, { text: " now", marks: ["em"] }];
    expect(docToSpans(spansToDoc(spans))).toEqual(spans);
    const block = { id: "a00000001", type: "paragraph", data: { spans } };
    const { box, editor } = renderCanvas([block]);
    expect(blocksOf(editor)).toEqual([block]);
    const link = box.querySelector('[data-docref-doc="d1"]');
    expect(link?.textContent).toBe("About");
    expect(link?.getAttribute("data-docref-type")).toBe("pages.page");
  });

  it("mediaref mark round trips", () => {
    const spans: Span[] = [{ text: "my " }, { text: "CV", marks: ["em"], mediaref: { id: "0a0a0a0a0a0a" } }, { text: " here" }];
    expect(docToSpans(spansToDoc(spans))).toEqual(spans);
    const { box, editor } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans } }]);
    expect(box.querySelector('[data-mediaref-id="0a0a0a0a0a0a"]')?.textContent).toBe("CV");
    expect(blocksOf(editor)).toEqual([{ id: "a00000001", type: "paragraph", data: { spans } }]);
  });

  it("a span with two link targets is not text", () => {
    const file = { id: "0a0a0a0a0a0a" };
    for (const span of [
      { text: "a", href: "/x", mediaref: file },
      { text: "a", docref: { type: "pages.page", doc: "d1" }, mediaref: file },
      { text: "a", mediaref: { id: "0a0a0a0a0a0a", alt: "x" } },
      { text: "a", mediaref: "0a0a0a0a0a0a" },
    ]) {
      expect(isTextBlock({ type: "paragraph", data: { spans: [span] } }, defs)).toBe(false);
    }
    expect(isTextBlock({ type: "paragraph", data: { spans: [{ text: "a", mediaref: file }] } }, defs)).toBe(true);
  });

});

describe("canvas", () => {
  it("keeps block ids", () => {
    const one = { id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } };
    const two = { id: "a00000002", type: "heading", data: { level: 2, spans: [{ text: "Two" }] } };
    const { editor, onChange } = renderCanvas([one, two]);
    act(() => {
      editor.chain().focus("end").insertContent("!").run();
    });
    expect(onChange).toHaveBeenLastCalledWith([one, { ...two, data: { level: 2, spans: [{ text: "Two!" }] } }]);

    // Enter at the end makes a new block with a fresh id; the old ones keep theirs.
    act(() => {
      editor.chain().focus("end").splitBlock().insertContent("Three").run();
    });
    const blocks = onChange.mock.lastCall![0] as { id: string }[];
    expect(blocks.map((b) => b.id).slice(0, 2)).toEqual(["a00000001", "a00000002"]);
    expect(blocks[2]!.id).toMatch(ID);
    expect(newBlockId()).toMatch(ID);
  });

  it("splitBlock copies every attribute unless the caret is at the end (TipTap 3.33)", () => {
    // The assumption the id plugin relies on, checked on a bare editor without it.
    const P = Paragraph.extend({ addAttributes: () => ({ id: { default: null, keepOnSplit: false } }) });
    const bare = new Editor({ extensions: [Document, P, Text], content: { type: "doc", content: [{ type: "paragraph", attrs: { id: "x" }, content: [{ type: "text", text: "abcd" }] }] } });
    bare.chain().setTextSelection(3).splitBlock().run();
    expect(bare.getJSON().content?.map((n) => n.attrs?.["id"])).toEqual(["x", "x"]);
    bare.chain().focus("end").splitBlock().run();
    expect(bare.getJSON().content?.map((n) => n.attrs?.["id"])).toEqual(["x", "x", null]);
    bare.destroy();
  });

  it("Enter at the start keeps the id on the text", () => {
    const text = { id: "a00000001", type: "paragraph", data: { spans: [{ text: "Hello" }] }, anchor: "hi" };
    const head = { id: "a00000002", type: "heading", data: { level: 2, spans: [{ text: "Title" }] }, anchor: "top" };
    const { editor, onChange } = renderCanvas([text, head]);
    act(() => {
      editor.chain().setTextSelection(1).splitBlock().run();
    });
    let blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks[1]).toEqual(text);
    expect(blocks[0]).toEqual({ id: expect.stringMatching(ID), type: "paragraph", data: { spans: [{ text: "" }] } });
    act(() => {
      editor.chain().setTextSelection(editor.state.doc.content.size - 6).splitBlock().run();
    });
    blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks[3]).toEqual(head);
    expect(blocks[2]).toEqual({ id: expect.stringMatching(ID), type: "paragraph", data: { spans: [{ text: "" }] } });
  });

  it("splitting an anchored block leaves one anchor", () => {
    const text = { id: "a00000001", type: "paragraph", data: { spans: [{ text: "Hello world" }] }, anchor: "intro" };
    const { editor, onChange } = renderCanvas([text]);
    act(() => {
      editor.chain().setTextSelection(6).splitBlock().run();
    });
    const blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks).toEqual([
      { id: "a00000001", type: "paragraph", data: { spans: [{ text: "Hello" }] }, anchor: "intro" },
      { id: expect.stringMatching(ID), type: "paragraph", data: { spans: [{ text: " world" }] } },
    ]);
  });

  it("duplicates a block under a new id and moves blocks from the block menu", async () => {
    const user = userEvent.setup();
    const one = { id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] }, anchor: "one" };
    const hero = { id: "a00000002", type: "hero", data: { title: "Hi" } };
    const { editor, onChange } = renderCanvas([one, hero]);
    act(() => {
      editor.commands.setTextSelection(2);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Paragraph" }));
    await user.click(screen.getByRole("menuitem", { name: "Duplicate" }));
    let blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks).toHaveLength(3);
    // The copy has its own id and no anchor.
    expect(blocks[1]).toEqual({ id: expect.stringMatching(ID), type: "paragraph", data: one.data });
    expect(blocks[1]!["id"]).not.toBe(one.id);

    act(() => {
      editor.commands.setNodeSelection(editor.state.doc.content.size - editor.state.doc.lastChild!.nodeSize);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Hero" }));
    await user.click(screen.getByRole("menuitem", { name: "Move up" }));
    blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks.map((b) => b["id"])).toEqual([one.id, hero.id, blocks[2]!["id"]]);

    await user.click(screen.getByRole("button", { name: "Actions for Hero" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    expect((onChange.mock.lastCall![0] as unknown[]).length).toBe(2);
  });

  it("adopts the server's ids without an undo step", () => {
    const { editor, onChange, ref } = renderCanvas([{ type: "paragraph", data: { spans: [{ text: "One" }] } }]);
    act(() => {
      ref.current!.adoptIds([{ id: "srv0000001", type: "paragraph", data: { spans: [{ text: "One" }] } }]);
    });
    expect(onChange).toHaveBeenLastCalledWith([{ id: "srv0000001", type: "paragraph", data: { spans: [{ text: "One" }] } }]);
    expect(editor.can().undo()).toBe(false);
  });

  it("slash menu inserts a hero card", async () => {
    const { editor, onChange } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } }]);
    act(() => {
      editor.chain().focus("end").splitBlock().insertContent("/he").run();
    });
    const list = screen.getByRole("listbox", { name: "Insert a block" });
    // "he" matches Heading and Hero (by label or type).
    expect(within(list).getAllByRole("option").map((o) => o.textContent)).toEqual(["Heading#", "Hero"]);
    fireEvent.click(within(list).getByRole("option", { name: "Hero" }));

    // The new card opens on its form.
    const card = await screen.findByRole("region", { name: "Hero" });
    expect(await within(card).findByLabelText(/^Title/)).toBeTruthy();
    const blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks).toEqual([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } }, { id: expect.stringMatching(ID), type: "hero", data: { title: "" } }]);
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  it("slash menu turns the paragraph into a heading and says when nothing matches", () => {
    const { editor, onChange } = renderCanvas([]);
    act(() => {
      editor.chain().focus("end").insertContent("/xyz").run();
    });
    expect(screen.getByText("No block called “xyz”.")).toBeTruthy();
    act(() => {
      editor.chain().focus("end").deleteRange({ from: 2, to: 5 }).insertContent("head").run();
    });
    fireEvent.keyDown(editorOf(screen.getByRole("textbox", { name: "Page content" })).view.dom, { key: "Enter" });
    act(() => {
      editor.chain().insertContent("Title").run();
    });
    expect(onChange).toHaveBeenLastCalledWith([{ id: expect.stringMatching(ID), type: "heading", data: { level: 2, spans: [{ text: "Title" }] } }]);
  });

  it("Escape takes away the untouched paragraph + added, and keeps a typed one", () => {
    const one = { id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } };
    const { editor, onChange } = renderCanvas([one]);
    fireEvent.click(screen.getByRole("button", { name: "Insert block" }));
    expect(screen.getByRole("listbox", { name: "Insert a block" })).toBeTruthy();
    fireEvent.keyDown(editor.view.dom, { key: "Escape" });
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(onChange).toHaveBeenLastCalledWith([one]);

    // With a query typed, Escape only closes the menu.
    fireEvent.click(screen.getByRole("button", { name: "Insert block" }));
    act(() => {
      editor.chain().insertContent("he").run();
    });
    fireEvent.keyDown(editor.view.dom, { key: "Escape" });
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(onChange).toHaveBeenLastCalledWith([one, { id: expect.stringMatching(ID), type: "paragraph", data: { spans: [{ text: "/he" }] } }]);
  });

  // Types text the way a keyboard does, so input rules see it (insertContent skips them).
  function typeText(editor: Editor, text: string) {
    for (const ch of text) {
      const { from, to } = editor.state.selection;
      const insert = () => editor.state.tr.insertText(ch, from, to);
      const handled = editor.view.someProp("handleTextInput", (f) => f(editor.view, from, to, ch, insert));
      if (!handled) act(() => editor.view.dispatch(insert()));
    }
  }
  const press = (editor: Editor, key: string) => fireEvent.keyDown(editor.view.dom, { key });

  it("- at the start of an empty paragraph makes a bullet list, 1. a numbered one", () => {
    const { editor, onChange } = renderCanvas([]);
    act(() => {
      editor.commands.focus("end");
    });
    typeText(editor, "- one");
    expect(editor.getJSON().content?.map((n) => n.type)).toEqual(["bulletList"]);
    expect(onChange).toHaveBeenLastCalledWith([{ id: expect.stringMatching(ID), type: "list", data: { style: "bullet", items: [{ spans: [{ text: "one" }] }] } }]);

    // A new numbered list from "1. " has no start; "3. " starts at three. Two Enters leave a list.
    press(editor, "Enter");
    press(editor, "Enter");
    typeText(editor, "1. two");
    press(editor, "Enter");
    press(editor, "Enter");
    typeText(editor, "3. three");
    const blocks = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(blocks.map((b) => b.data)).toEqual([
      { style: "bullet", items: [{ spans: [{ text: "one" }] }] },
      { style: "number", items: [{ spans: [{ text: "two" }] }] },
      { style: "number", start: 3, items: [{ spans: [{ text: "three" }] }] },
    ]);
  });

  it("the Markdown marker keeps the paragraph's id and anchor and turns only the start of a paragraph into a list", () => {
    const { editor, onChange } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "mid" }] }, anchor: "here" }]);
    act(() => {
      editor.commands.setTextSelection(1);
    });
    typeText(editor, "* ");
    expect(onChange).toHaveBeenLastCalledWith([{ id: "a00000001", type: "list", data: { style: "bullet", items: [{ spans: [{ text: "mid" }] }] }, anchor: "here" }]);
    // Not at the start of a text: plain characters.
    act(() => {
      editor.commands.setTextSelection(editor.state.doc.content.size - 2);
    });
    typeText(editor, " - ");
    expect(editor.getJSON().content?.map((n) => n.type)).toEqual(["bulletList"]);
    expect(editor.state.doc.textContent).toBe("mid - ");
  });

  it("Enter makes the next item, and on an empty last item leaves the list into a new paragraph", () => {
    const list = { id: "l00000001", type: "list", data: { style: "number", start: 4, items: [{ spans: [{ text: "one" }] }] }, anchor: "steps" };
    const { editor, onChange } = renderCanvas([list]);
    act(() => {
      editor.commands.focus("end");
    });
    press(editor, "Enter");
    expect(onChange).toHaveBeenLastCalledWith([{ ...list, data: { ...list.data, items: [{ spans: [{ text: "one" }] }, { spans: [{ text: "" }] }] } }]);
    press(editor, "Enter");
    expect(editor.getJSON().content?.map((n) => n.type)).toEqual(["orderedList", "paragraph"]);
    expect(editor.state.selection.$from.parent.type.name).toBe("paragraph");
    // The list keeps its place, ids and numbering without the empty item.
    expect(blocksOf(editor)).toEqual([list]);
    typeText(editor, "after");
    expect(onChange).toHaveBeenLastCalledWith([list, { id: expect.stringMatching(ID), type: "paragraph", data: { spans: [{ text: "after" }] } }]);
  });

  it("Enter on an empty item in the middle splits the list and the numbers go on", () => {
    const item = (text: string) => ({ spans: [{ text }] });
    const list = { id: "l00000001", type: "list", data: { style: "number", items: [item("a"), item(""), item("c")] }, anchor: "x" };
    const { editor } = renderCanvas([list]);
    act(() => {
      editor.commands.setTextSelection(5);
    });
    expect(editor.state.selection.$from.parent.textContent).toBe("");
    press(editor, "Enter");
    expect(editor.getJSON().content?.map((n) => [n.type, n.attrs?.["start"]])).toEqual([
      ["orderedList", null],
      ["paragraph", undefined],
      ["orderedList", 3],
    ]);
    const blocks = blocksOf(editor) as { id: string; type: string; data: unknown }[];
    expect(blocks.map((b) => b.data)).toEqual([
      { style: "number", items: [item("a")] },
      { spans: [{ text: "" }] },
      { style: "number", start: 3, items: [item("c")] },
    ]);
    expect(blocks[0]).toMatchObject({ id: "l00000001", anchor: "x" });
    expect(new Set(blocks.map((b) => b.id)).size).toBe(3);

  });

  it("Backspace at the start of the first item lifts it out of a one-item list: the same block, now a paragraph", () => {
    const solo = { id: "l00000002", type: "list", data: { style: "bullet", items: [{ spans: [{ text: "solo" }] }] } };
    const { editor } = renderCanvas([solo]);
    act(() => {
      editor.commands.setTextSelection(2);
    });
    press(editor, "Backspace");
    expect(blocksOf(editor)).toEqual([{ id: "l00000002", type: "paragraph", data: { spans: [{ text: "solo" }] } }]);
  });

  it("Backspace at the start of a later item joins it to the one above", () => {
    const item = (text: string) => ({ spans: [{ text }] });
    const { editor } = renderCanvas([{ id: "l00000001", type: "list", data: { style: "bullet", items: [item("a"), item("b")] } }]);
    act(() => {
      editor.commands.setTextSelection(5);
    });
    press(editor, "Backspace");
    expect(blocksOf(editor)).toEqual([{ id: "l00000001", type: "list", data: { style: "bullet", items: [item("ab")] } }]);
  });

  it("a list takes no nesting: Tab leaves the item as it is", () => {
    const list = { id: "l00000001", type: "list", data: { style: "bullet", items: [{ spans: [{ text: "a" }] }, { spans: [{ text: "b" }] }] } };
    const { editor } = renderCanvas([list]);
    act(() => {
      editor.commands.setTextSelection(6);
    });
    press(editor, "Tab");
    expect(blocksOf(editor)).toEqual([list]);
  });

  it("slash menu shows groups with icons", () => {
    const { editor } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } }]);
    act(() => {
      editor.chain().focus("end").splitBlock().insertContent("/").run();
    });
    const menu = screen.getByRole("listbox", { name: "Insert a block" });
    expect(within(menu).getAllByRole("group").map((g) => g.getAttribute("aria-label"))).toEqual(["Text", "Sections"]);
    expect(within(menu).getByRole("option", { name: "Hero" }).querySelector("svg.lucide-panel-top")).toBeTruthy();
    expect(screen.getByText("Type to filter blocks")).toBeTruthy();
  });

  it("numbered list has its own icon", () => {
    const { editor } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } }], vi.fn(), {
      defs: { ...defs, list: { ...defs["list"]!, icon: "list", group: "text" } },
    });
    act(() => {
      editor.chain().focus("end").splitBlock().insertContent("/list").run();
    });
    const menu = screen.getByRole("listbox", { name: "Insert a block" });
    expect(within(menu).getByRole("option", { name: /Bulleted list/ }).querySelector("svg.lucide-list")).toBeTruthy();
    expect(within(menu).getByRole("option", { name: /Numbered list/ }).querySelector("svg.lucide-list-ordered")).toBeTruthy();
  });

  it("arrows keep the active row in view", () => {
    const seen: string[] = [];
    // jsdom has no scrollIntoView.
    const had = Object.hasOwn(Element.prototype, "scrollIntoView");
    const before = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element) {
      seen.push(this.textContent ?? "");
    };
    try {
      const { editor } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } }]);
      act(() => {
        editor.chain().focus("end").splitBlock().insertContent("/he").run();
      });
      seen.length = 0;
      press(editor, "ArrowDown");
      // The active row ends with its hidden ↵.
      expect(seen.at(-1)).toBe("Hero↵");
    } finally {
      if (had) Element.prototype.scrollIntoView = before;
      else delete (Element.prototype as Partial<Element>).scrollIntoView;
    }
  });

  it("picked block appears under Recent next time", async () => {
    localStorage.clear();
    const { editor } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } }], vi.fn(), { site: 7 });
    act(() => {
      editor.chain().focus("end").splitBlock().insertContent("/hero").run();
    });
    fireEvent.click(within(screen.getByRole("listbox", { name: "Insert a block" })).getByRole("option", { name: "Hero" }));
    await screen.findByRole("region", { name: "Hero" });
    act(() => {
      editor.chain().focus("end").insertContent({ type: "paragraph" }).insertContent("/").run();
    });
    const recent = within(screen.getByRole("listbox", { name: "Insert a block" })).getByRole("group", { name: "Recent" });
    expect(within(recent).getAllByRole("option")).toHaveLength(1);
    expect(within(recent).getByRole("option", { name: "Hero" })).toBeTruthy();
  });

  it("idle line opens the slash menu at the end", async () => {
    const { onChange } = renderCanvas([{ id: "a00000001", type: "hero", data: { title: "Hi" } }]);
    await userEvent.setup().click(screen.getByRole("button", { name: "/ Type / to add a block" }));
    expect(screen.getByRole("listbox", { name: "Insert a block" })).toBeTruthy();
    const blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks.map((b) => b["type"])).toEqual(["hero", "paragraph"]);
  });

  it("the slash menu has Bulleted list and Numbered list", () => {
    const { editor, onChange } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } }]);
    act(() => {
      editor.chain().focus("end").splitBlock().insertContent("/list").run();
    });
    const menu = screen.getByRole("listbox", { name: "Insert a block" });
    expect(within(menu).getAllByRole("option").map((o) => o.textContent)).toEqual(["Bulleted list-", "Numbered list1."]);
    fireEvent.click(within(menu).getByRole("option", { name: /Numbered list/ }));
    const blocks = onChange.mock.lastCall![0] as unknown[];
    expect(blocks[1]).toEqual({ id: expect.stringMatching(ID), type: "list", data: { style: "number", items: [{ spans: [{ text: "" }] }] } });
    expect(screen.queryByRole("listbox")).toBeNull();
    // The caret is in the first item.
    expect(editor.state.selection.$from.parent.type.name).toBe("listItem");
  });

  it("a list is one block: the block menu moves it and Duplicate copies it under a new id", async () => {
    const user = userEvent.setup();
    const item = (text: string) => ({ spans: [{ text }] });
    const one = { id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } };
    const list = { id: "l00000001", type: "list", data: { style: "number", start: 2, items: [item("a"), item("b")] }, anchor: "x" };
    const { editor, onChange } = renderCanvas([one, list]);
    act(() => {
      editor.commands.setTextSelection(editor.state.doc.content.size - 3);
    });
    await user.click(screen.getByRole("button", { name: "Actions for List" }));
    await user.click(screen.getByRole("menuitem", { name: "Move up" }));
    expect((onChange.mock.lastCall![0] as { id: string }[]).map((b) => b.id)).toEqual(["l00000001", "a00000001"]);
    await user.click(screen.getByRole("button", { name: "Actions for List" }));
    await user.click(screen.getByRole("menuitem", { name: "Duplicate" }));
    const blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks[1]).toEqual({ id: expect.stringMatching(ID), type: "list", data: list.data });
    expect(blocks[1]!["id"]).not.toBe(list.id);
  });

  it("the toolbar switches a selected list between bullets and numbers", () => {
    const item = (text: string) => ({ spans: [{ text }] });
    const bullets = { id: "l00000001", type: "list", data: { style: "bullet", items: [item("abc")] }, anchor: "x" };
    const { editor } = renderCanvas([bullets]);
    act(() => {
      editor.commands.setTextSelection({ from: 3, to: 5 });
    });
    const bar = screen.getByRole("toolbar", { name: "Text formatting" });
    expect(within(bar).getByRole("button", { name: "Bulleted list" }).getAttribute("aria-pressed")).toBe("true");
    expect(within(bar).getByRole("button", { name: "Numbered list" }).getAttribute("aria-pressed")).toBe("false");
    fireEvent.click(within(bar).getByRole("button", { name: "Numbered list" }));
    expect(blocksOf(editor)).toEqual([{ ...bullets, data: { style: "number", items: [item("abc")] } }]);
    expect(within(screen.getByRole("toolbar")).getByRole("button", { name: "Numbered list" }).getAttribute("aria-pressed")).toBe("true");
    // A start is the numbered list's own: switching to bullets drops it.
    act(() => {
      editor.commands.setTextSelection({ from: 3, to: 5 });
      editor.commands.updateAttributes("orderedList", { start: 5 });
    });
    expect(blocksOf(editor)).toEqual([{ ...bullets, data: { style: "number", start: 5, items: [item("abc")] } }]);
    fireEvent.click(within(screen.getByRole("toolbar")).getByRole("button", { name: "Bulleted list" }));
    expect(blocksOf(editor)).toEqual([bullets]);
  });

  it("the toolbar has no list buttons on other text", () => {
    const { editor } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "ab" }] } }]);
    act(() => {
      editor.commands.setTextSelection({ from: 1, to: 3 });
    });
    expect(within(screen.getByRole("toolbar")).queryByRole("button", { name: /list/i })).toBeNull();
  });

  it("paste keeps only the block model", () => {
    const { editor, onChange } = renderCanvas([]);
    act(() => {
      editor.commands.focus("end");
      editor.view.pasteHTML(
        '<ul><li>a</li><li>b</li></ul><table><tr><td>c</td></tr></table><p><b>d</b><span style="color:red">e</span><img src="x.png"><a href="javascript:alert(1)">f</a></p>',
        paste(),
      );
    });
    const blocks = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(blocks.map((b) => b.type)).toEqual(["list", "paragraph", "paragraph"]);
    expect(blocks.map((b) => b.data)).toEqual([
      { style: "bullet", items: [{ spans: [{ text: "a" }] }, { spans: [{ text: "b" }] }] },
      { spans: [{ text: "c" }] },
      { spans: [{ text: "d", marks: ["strong"] }, { text: "ef" }] },
    ]);
  });

  it("paste makes lists of items that hold text alone: <p> in an item unwraps, nested lists flatten", () => {
    const { editor, onChange } = renderCanvas([]);
    act(() => {
      editor.commands.focus("end");
      editor.view.pasteHTML(
        "<ul><li><p>a</p><p>b</p></li><li>c<ul><li>nested</li></ul></li></ul><ol start='4'><li>d</li></ol><ol start='0'><li>e</li></ol>",
        paste(),
      );
    });
    const blocks = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(blocks.map((b) => [b.type, b.data])).toEqual([
      ["list", { style: "bullet", items: [{ spans: [{ text: "a b" }] }, { spans: [{ text: "c" }] }, { spans: [{ text: "nested" }] }] }],
      ["list", { style: "number", start: 4, items: [{ spans: [{ text: "d" }] }] }],
      ["list", { style: "number", items: [{ spans: [{ text: "e" }] }] }],
    ]);
  });

  it("paste takes cards of known types only, never raw, and no half page links", () => {
    const { editor, onChange } = renderCanvas([]);
    const card = (v: unknown) => `<div data-openholm-block='${JSON.stringify(v)}'></div>`;
    act(() => {
      editor.commands.focus("end");
      editor.view.pasteHTML(
        card({ type: "gallery", data: { images: [1] }, raw: null }) +
          card({ type: "hero", data: { title: "Hi" }, raw: { id: "x", type: "hero", data: { title: "Hi" }, evil: true } }) +
          '<p><span data-docref-doc="" data-docref-type="pages.page">half</span> <span data-docref-doc="d1" data-docref-type="pages.page">whole</span></p>' +
          '<p><span data-mediaref-id="0a0a0a0a0a0a">file</span> <span data-mediaref-id="../x">bad</span></p>',
        paste(),
      );
    });
    const blocks = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(blocks.map((b) => [b.type, b.data])).toEqual([
      ["hero", { title: "Hi" }],
      ["paragraph", { spans: [{ text: "half " }, { text: "whole", docref: { type: "pages.page", doc: "d1" } }] }],
      ["paragraph", { spans: [{ text: "file", mediaref: { id: "0a0a0a0a0a0a" } }, { text: " bad" }] }],
    ]);
  });

  it("paste maps headings and quotes", () => {
    const { editor, onChange } = renderCanvas([]);
    act(() => {
      editor.commands.focus("end");
      editor.view.pasteHTML("<h1>Big</h1><blockquote><p>Said</p></blockquote><pre><code>x = 1</code></pre>", paste());
    });
    const blocks = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(blocks.map((b) => [b.type, b.data])).toEqual([
      ["heading", { level: 2, spans: [{ text: "Big" }] }],
      ["quote", { spans: [{ text: "Said" }] }],
      ["code", { text: "x = 1" }],
    ]);
  });

  it("links a selection to a page from the toolbar", () => {
    const { editor } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "ab" }] } }]);
    act(() => {
      editor.commands.setTextSelection({ from: 1, to: 3 });
    });
    const bar = screen.getByRole("toolbar", { name: "Text formatting" });
    fireEvent.click(within(bar).getByRole("button", { name: "Bold" }));
    expect(blocksOf(editor)).toEqual([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "ab", marks: ["strong"] }] } }]);
    // A docref replaces a link on the same text (they are exclusive).
    act(() => {
      editor.chain().setTextSelection({ from: 1, to: 3 }).setLink({ href: "/x" }).setMark("docref", { type: "pages.page", doc: "d1" }).run();
    });
    expect(blocksOf(editor)).toEqual([
      { id: "a00000001", type: "paragraph", data: { spans: [{ text: "ab", marks: ["strong"], docref: { type: "pages.page", doc: "d1" } }] } },
    ]);
    // So are a link to a file and the other two.
    act(() => {
      editor.chain().setTextSelection({ from: 1, to: 3 }).setMark("mediaref", { id: "0a0a0a0a0a0a" }).run();
    });
    expect(blocksOf(editor)).toEqual([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "ab", marks: ["strong"], mediaref: { id: "0a0a0a0a0a0a" } }] } }]);
    act(() => {
      editor.chain().setTextSelection({ from: 1, to: 3 }).setLink({ href: "/y" }).run();
    });
    expect(blocksOf(editor)).toEqual([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "ab", marks: ["strong"], href: "/y" }] } }]);
  });

  it("deleting the only block leaves an empty page", async () => {
    const { onChange } = renderCanvas([{ id: "a00000001", type: "hero", data: { title: "Hi" } }]);
    await userEvent.setup().click(screen.getByRole("button", { name: "Actions for Hero" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Delete" }));
    expect(onChange).toHaveBeenLastCalledWith([]);
  });

  it("gutter controls sit outside the text", async () => {
    const { box } = renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "ab" }] } }]);
    const handle = screen.getByRole("button", { name: "Actions for Paragraph" });
    const gutter = handle.closest("[data-gutter]") as HTMLElement;
    // Two controls in the gutter beside the block, never inside the text: Insert block and the handle.
    expect(gutter).toBeTruthy();
    expect(box.contains(gutter)).toBe(false);
    expect(within(gutter).getAllByRole("button").map((b) => b.getAttribute("aria-label"))).toEqual(["Insert block", "Actions for Paragraph"]);
    expect(handle.getAttribute("title")).toBe("Drag to move, click for block menu");
    expect(handle.getAttribute("draggable")).toBe("true");
    // No separate ⋯ button: the handle opens the block menu.
    expect(screen.queryByRole("button", { name: /^More/ })).toBeNull();
    await userEvent.setup().click(handle);
    expect(within(screen.getByRole("menu", { name: "Actions for Paragraph" })).getAllByRole("menuitem").map((i) => i.textContent)).toEqual([
      "Move up",
      "Move down",
      "Duplicate",
      "Delete",
    ]);
  });

  it("is read-only without the handle", () => {
    renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "ab" }] } }], vi.fn(), { readOnly: true });
    expect(screen.getByRole("textbox", { name: "Page content" }).getAttribute("contenteditable")).toBe("false");
    expect(screen.queryByRole("button", { name: /^Actions for/ })).toBeNull();
  });
});

describe("block cards", () => {
  const cardsSchema = {
    type: "object",
    properties: { items: { type: "array", items: { type: "object", properties: { title: { type: "string" } } } } },
  };
  const withCards = { ...defs, cards: { label: "Cards", schema: cardsSchema } };
  const hero = { id: "a00000001", type: "hero", data: { title: "Шаблони", action: { label: "Go", href: "/go" } } };
  const cards = { id: "a00000002", type: "cards", data: { items: [{ title: "Shopify" }, { title: "Magento" }] } };
  // Node views after the first render a tick later.
  const card = (name: string) => screen.findByRole("region", { name });

  it("card shows icon, name and summary", async () => {
    renderCanvas([hero]);
    const el = await card("Hero");
    expect(el.querySelector("svg.lucide-panel-top")).toBeTruthy();
    expect(within(el).getByText("Hero")).toBeTruthy();
    expect(within(el).getByText("Шаблони · «Go»")).toBeTruthy();
  });

  it("unknown or missing icon falls back to box", async () => {
    renderCanvas([hero, cards], vi.fn(), { defs: { ...withCards, hero: { ...defs["hero"]!, icon: "nope" } } });
    expect((await card("Hero")).querySelector("svg.lucide-box")).toBeTruthy();
    expect((await card("Cards")).querySelector("svg.lucide-box")).toBeTruthy();
    expect(within(await card("Cards")).getByText("2 items: Shopify, Magento")).toBeTruthy();
  });

  it("⋯ menu duplicates and deletes", async () => {
    const user = userEvent.setup();
    const { onChange } = renderCanvas([hero, cards], vi.fn(), { defs: withCards });
    await user.click(within(await card("Cards")).getByRole("button", { name: "Block menu" }));
    await user.click(screen.getByRole("menuitem", { name: "Duplicate" }));
    let blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks.map((b) => b["type"])).toEqual(["hero", "cards", "cards"]);
    expect(blocks[2]!["id"]).toMatch(ID);
    await screen.findAllByRole("region", { name: "Cards" }).then((all) => expect(all).toHaveLength(2));
    await user.click(within(screen.getAllByRole("region", { name: "Cards" })[1]!).getByRole("button", { name: "Block menu" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks.map((b) => b["id"])).toEqual([hero.id, cards.id]);
  });

  it("click opens fields, Collapse closes, no chevron", async () => {
    const user = userEvent.setup();
    renderCanvas([hero]);
    const el = await card("Hero");
    expect(within(el).queryByRole("button", { name: /^Open Hero/ })).toBeNull();
    expect(within(el).queryByRole("button", { name: "Collapse Hero" })).toBeNull();
    await user.click(within(el).getByText("Hero"));
    const collapse = within(el).getByRole("button", { name: "Collapse Hero" });
    expect(collapse.textContent).toBe("Collapse");
    expect(within(el).getAllByRole("textbox").length).toBeGreaterThan(0);
    await user.click(collapse);
    expect(within(el).queryByRole("button", { name: "Collapse Hero" })).toBeNull();
    expect(within(el).queryAllByRole("textbox")).toHaveLength(0);
  });

  it("a section block with a picture keeps its title summary", async () => {
    const withImage = {
      ...heroSchema,
      properties: { ...(heroSchema["properties"] as object), image: { type: "object", "x-openholm-widget": "media", properties: { id: { type: "string" } } } },
    };
    const d = { ...defs, hero: { label: "Hero", schema: withImage, icon: "panel-top", group: "sections" as const } };
    renderCanvas([{ id: "a00000001", type: "hero", data: { title: "T", action: { label: "Go", href: "/go" }, image: { id: "0a0a0a0a0a0a" } } }], vi.fn(), { defs: d });
    expect(within(await card("Hero")).getByText("T · «Go»")).toBeTruthy();
  });

  it("⋯ Move down follows blocks added after the card", async () => {
    const user = userEvent.setup();
    const { editor } = renderCanvas([hero, cards], vi.fn(), { defs: withCards });
    await card("Cards");
    act(() => {
      editor.chain().insertContentAt(editor.state.doc.content.size, { type: "paragraph", content: [{ type: "text", text: "end" }] }).run();
    });
    await user.click(within(await card("Cards")).getByRole("button", { name: "Block menu" }));
    expect(screen.getByRole("menuitem", { name: "Move down" }).hasAttribute("disabled") || screen.getByRole("menuitem", { name: "Move down" }).getAttribute("aria-disabled") === "true").toBe(false);
  });

  it("a block the theme does not render is a locked card with Delete", async () => {
    const onChange = vi.fn();
    renderCanvas([{ id: "a00000009", type: "promo", data: { title: "x" } }, { id: "a00000003", type: "pricing", data: {} }], onChange, {
      unsupported: { promo: { label: "Promo" } },
      unavailable: { pricing: { theme: "x", themeName: "X", label: "Pricing" } },
    });
    const promo = await card("Promo");
    expect(within(promo).getByText("Not shown by the current theme")).toBeTruthy();
    expect(within(await card("Pricing")).getByText("Block from theme X — not available with the current theme")).toBeTruthy();
    await userEvent.setup().click(within(promo).getByRole("button", { name: "Delete Promo" }));
    expect(blocksOf(editorOf(screen.getByRole("textbox", { name: "Page content" })))).toEqual([{ id: "a00000003", type: "pricing", data: {} }]);
  });

  it("locked and read-only cards have no ⋯", async () => {
    renderCanvas([hero], vi.fn(), { readOnly: true });
    expect(within(await card("Hero")).queryByRole("button", { name: "Block menu" })).toBeNull();
    expect(within(await card("Hero")).getByText(/view only/)).toBeTruthy();
    cleanup();
    renderCanvas([{ id: "a00000003", type: "pricing", data: {} }], vi.fn(), { unavailable: { pricing: { theme: "x", themeName: "X", label: "Pricing" } } });
    await card("Pricing");
    expect(screen.queryByRole("button", { name: "Block menu" })).toBeNull();
  });
});

describe("a block only some tested themes show", () => {
  const onlyIn = { ...defs, hero: { ...defs["hero"]!, onlyIn: ["Vantage", "Console"] } };
  const hero = { id: "a00000001", type: "hero", data: { title: "Hi" } };
  const card = (name: string) => screen.findByRole("region", { name });

  it("its card says so after the name, beside Selected in preview", async () => {
    renderCanvas([hero], vi.fn(), { defs: onlyIn, marked: hero.id });
    const el = await card("Hero");
    const name = within(el).getByText("Hero");
    expect(name.nextElementSibling?.textContent).toBe("Only in Vantage, Console");
    expect(within(el).getByText("Selected in preview")).toBeTruthy();
  });

  it("a global block's card says so too", async () => {
    const global = { label: "Global block", kind: "global" as const, onlyIn: ["Vantage"], schema: { type: "object" } };
    renderCanvas([{ id: "a00000002", type: "global", data: { doc: "g1" } }], vi.fn(), { defs: { ...defs, global } });
    expect(within(await card("Global block")).getByText("Only in Vantage")).toBeTruthy();
  });

  it("the / menu says so", () => {
    const { editor } = renderCanvas([], vi.fn(), { defs: onlyIn });
    act(() => {
      editor.chain().focus("end").insertContent("/he").run();
    });
    const list = screen.getByRole("listbox", { name: "Insert a block" });
    const options = within(list).getAllByRole("option").map((o) => o.textContent);
    expect(options).toEqual(["Heading#", "HeroOnly in Vantage, Console"]);
  });

  it("a type every theme shows has no such text", async () => {
    renderCanvas([hero]);
    await card("Hero");
    expect(screen.queryByText(/^Only in/)).toBeNull();
  });
});

describe("field rows in Edit mode", () => {
  const listSchema7 = {
    type: "object",
    properties: { items: { type: "array", title: "Questions", items: { type: "object", properties: { question: { type: "string" }, answer: { type: "string" } } } } },
  };
  const withFaq = { ...defs, faq: { label: "FAQ", schema: listSchema7 } };
  const hero = { id: "a00000001", type: "hero", data: { title: "Шаблони", action: { label: "Go", href: "/go" } } };
  const faq = { id: "a00000002", type: "faq", data: { items: Array.from({ length: 7 }, (_, i) => ({ question: `Q${i + 1}`, answer: `A${i + 1}` })) } };
  const card = (name: string) => screen.findByRole("region", { name });
  const rowsOf = (el: HTMLElement) => within(el).queryAllByRole("button", { name: /^Edit / });

  it("rows only in edit mode", async () => {
    renderCanvas([hero], vi.fn(), { rows: { limit: 5 } });
    const el = await card("Hero");
    expect(rowsOf(el).map((b) => b.getAttribute("aria-label"))).toEqual(["Edit Eyebrow in Hero", "Edit Title in Hero", "Edit Lead in Hero", "Edit Action in Hero"]);
    expect(within(el).getByText("Go · /go")).toBeTruthy();
    cleanup();
    renderCanvas([hero]);
    expect(rowsOf(await card("Hero"))).toHaveLength(0);
  });

  it("rows show the empty and default lines", async () => {
    renderCanvas([{ id: "a00000003", type: "hero", data: {} }], vi.fn(), { rows: { limit: 5 } });
    const el = await card("Hero");
    expect(within(el).getAllByText("Empty · optional, not shown on the site")).toHaveLength(3);
    expect(within(el).getByText("Empty · required")).toBeTruthy();
  });

  it("a click on a row opens the card on that field", async () => {
    const user = userEvent.setup();
    renderCanvas([hero], vi.fn(), { rows: { limit: 5 } });
    const el = await card("Hero");
    await user.click(within(el).getByRole("button", { name: "Edit Lead in Hero" }));
    expect(within(el).getByRole("button", { name: "Collapse Hero" })).toBeTruthy();
    expect(rowsOf(el)).toHaveLength(0);
    expect((document.activeElement as HTMLElement).dataset["pointer"]).toBe("/blocks/0/data/lead");
  });

  it("collapse brings rows back", async () => {
    const user = userEvent.setup();
    renderCanvas([hero], vi.fn(), { rows: { limit: 5 } });
    const el = await card("Hero");
    await user.click(within(el).getByRole("button", { name: "Edit Title in Hero" }));
    await user.click(within(el).getByRole("button", { name: "Collapse Hero" }));
    expect(rowsOf(el)).toHaveLength(4);
  });

  it("more row", async () => {
    const user = userEvent.setup();
    renderCanvas([faq], vi.fn(), { rows: { limit: 5 }, defs: withFaq });
    const el = await card("FAQ");
    expect(within(el).getByText("Questions · 5")).toBeTruthy();
    expect(within(el).queryByText("Questions · 6")).toBeNull();
    await user.click(within(el).getByText("+ 2 more"));
    expect(within(el).getByRole("button", { name: "Collapse FAQ" })).toBeTruthy();
    expect((document.activeElement as HTMLElement).dataset["pointer"]).toMatch(/^\/blocks\/0\/data\/items\/5\//);
  });

  it("read-only rows open read-only card", async () => {
    const user = userEvent.setup();
    renderCanvas([hero], vi.fn(), { rows: { limit: 5 }, readOnly: true });
    const el = await card("Hero");
    await user.click(within(el).getByRole("button", { name: "Edit Lead in Hero" }));
    const boxes = within(el).getAllByRole("textbox");
    expect(boxes.length).toBeGreaterThan(0);
    expect(boxes.every((b) => b.matches(":disabled"))).toBe(true);
  });

  it("default suffix is its own muted part; the value describes the row", async () => {
    const withLayout = { ...defs, band: { label: "Band", schema: { type: "object", properties: { layout: { type: "string", enum: ["wide", "half"], default: "wide", "x-openholm-enum-labels": { wide: "Wide" } }, title: { type: "string" } } } } };
    renderCanvas([{ id: "a00000005", type: "band", data: { title: "Hello" } }], vi.fn(), { rows: { limit: 5 }, defs: withLayout });
    const el = await card("Band");
    const layout = within(el).getByRole("button", { name: "Edit Layout in Band" });
    expect(within(layout).getByText("· default")).toBeTruthy();
    expect(within(layout).getByText("Wide")).toBeTruthy();
    const title = within(el).getByRole("button", { name: "Edit Title in Band" });
    expect(document.getElementById(title.getAttribute("aria-describedby") ?? "")?.textContent).toBe("Hello");
  });

  it("locked and text blocks have no rows", async () => {
    renderCanvas(
      [
        { id: "p00000001", type: "paragraph", data: { spans: [{ text: "x" }] } },
        { id: "a00000004", type: "pricing", data: {} },
      ],
      vi.fn(),
      { rows: { limit: 5 }, unavailable: { pricing: { theme: "x", themeName: "X", label: "Pricing" } } },
    );
    await card("Pricing");
    expect(screen.queryAllByRole("button", { name: /^Edit / })).toHaveLength(0);
  });
});

describe("page starters", () => {
  const landingBlocks: { type: string; data: unknown }[] = [
    { type: "hero", data: { title: "A clear headline" } },
    { type: "heading", data: { level: 2, spans: [{ text: "Why" }] } },
    { type: "paragraph", data: { spans: [{ text: "Tell the story." }] } },
    { type: "divider", data: {} },
  ];
  const landing: StarterDef = { id: "landing", label: "Landing page", blocks: landingBlocks };

  it("empty page offers starters and inserts them as one undo step", async () => {
    const user = userEvent.setup();
    const { editor, onChange } = renderCanvas([], vi.fn(), { starters: [landing, { id: "about", label: "About", blocks: [] }] });
    expect(screen.getByRole("note").textContent).toBe("Type / to add a block — or start from a template");

    await user.click(screen.getByRole("button", { name: "Start from a template" }));
    const menu = screen.getByRole("menu", { name: "Page templates" });
    expect(within(menu).getAllByRole("menuitem").map((o) => o.textContent)).toEqual(["Landing page", "About"]);
    await user.click(within(menu).getByRole("menuitem", { name: "Landing page" }));

    const blocks = onChange.mock.lastCall![0] as { id: string; type: string; data: unknown }[];
    expect(blocks.map((b) => b.type)).toEqual(["hero", "heading", "paragraph", "divider"]);
    expect(blocks.map((b) => b.data)).toEqual(landingBlocks.map((b) => b.data));
    // Fresh ids, all different, and none left in the starter.
    for (const b of blocks) expect(b.id).toMatch(ID);
    expect(new Set(blocks.map((b) => b.id)).size).toBe(4);
    expect(landingBlocks.some((b) => "id" in b)).toBe(false);
    // The hint is gone once the page has blocks.
    expect(screen.queryByRole("note")).toBeNull();

    // One undo takes all four away.
    expect(editor.can().undo()).toBe(true);
    act(() => {
      editor.commands.undo();
    });
    expect(onChange).toHaveBeenLastCalledWith([]);
    expect(editor.can().undo()).toBe(false);
    expect(screen.getByRole("note")).toBeTruthy();
  });

  it("no starters → plain hint", () => {
    renderCanvas([]);
    expect(screen.getByRole("note").textContent).toBe("Type / to add a block");
    expect(screen.queryByRole("button", { name: /template/i })).toBeNull();
  });

  it("shows no hint on a page with blocks or for a viewer, and skips types the theme lacks", async () => {
    const user = userEvent.setup();
    renderCanvas([{ id: "a00000001", type: "paragraph", data: { spans: [{ text: "One" }] } }], vi.fn(), { starters: [landing] });
    expect(screen.queryByRole("note")).toBeNull();
    cleanup();

    renderCanvas([], vi.fn(), { starters: [landing], readOnly: true });
    expect(screen.queryByRole("note")).toBeNull();
    cleanup();

    const odd: StarterDef = { id: "odd", label: "Odd", blocks: [{ type: "nope", data: {} }, { type: "paragraph", data: { spans: [{ text: "Kept" }] } }] };
    const { onChange } = renderCanvas([], vi.fn(), { starters: [odd] });
    await user.click(screen.getByRole("button", { name: "Start from a template" }));
    await user.click(screen.getByRole("menuitem", { name: "Odd" }));
    expect((onChange.mock.lastCall![0] as { type: string }[]).map((b) => b.type)).toEqual(["paragraph"]);
  });
});

describe("draft helpers", () => {
  const hero = (id: string, title: string) => ({ id, type: "hero", data: { title } });
  const draft = (blocks: unknown[]) => ({ slug: "a", fields: {}, blocks });

  it("drops only the errors whose value changed", () => {
    const before = draft([hero("aaaaaa1", "x"), hero("aaaaaa2", "y")]);
    const after = draft([hero("aaaaaa1", "x"), hero("aaaaaa2", "z")]);
    const kept = pruneErrors({ "/blocks/0/data/title": "bad", "/blocks/1/data/title": "bad too", "/slug": "taken" }, before, after);
    expect(kept).toEqual({ "/blocks/0/data/title": "bad", "/slug": "taken" });
  });

  it("moves block errors with their block and keeps the others", () => {
    const before = draft([hero("aaaaaa1", "x"), hero("aaaaaa2", "y")]);
    const after = draft([hero("aaaaaa2", "y"), hero("aaaaaa1", "x")]);
    const kept = pruneErrors({ "/blocks/0/data/title": "bad", "/slug": "taken", "/blocks/9": "gone" }, before, after);
    expect(kept).toEqual({ "/blocks/1/data/title": "bad", "/slug": "taken", "/blocks/9": "gone" });
  });

  it("seeds blocks in the canvas shape", () => {
    const d = seedDraft({ slug: "a", fields: {}, blocks: [{ data: { spans: [{ text: "x" }] }, type: "paragraph", id: "aaaaaa1" }] } as never, defs);
    expect(JSON.stringify(d.blocks)).toBe('[{"id":"aaaaaa1","type":"paragraph","data":{"spans":[{"text":"x"}]}}]');
  });
});

describe("texts for a theme", () => {
  const themes = { console: { eyebrow: "$ whoami" } };
  const themed: unknown[] = [
    { id: "e00000001", type: "hero", data: { title: "Hello" }, themes, anchor: "top" },
    { id: "p00000001", type: "paragraph", data: { spans: [{ text: "Hello world" }] }, themes },
    { id: "l00000001", type: "list", data: { style: "bullet", items: [{ spans: [{ text: "One" }] }] }, themes },
  ];

  it("come back from the canvas as they went in", () => {
    expect(docToBlocks(blocksToDoc(themed, defs))).toEqual(themed);
    const { editor } = renderCanvas(themed);
    expect(blocksOf(editor)).toEqual(themed);
    expect(editor.getJSON().content?.map((n) => n.type)).toEqual(["openholmBlock", "paragraph", "bulletList"]);
    const plain = [{ id: "e00000001", type: "hero", data: { title: "Hello" } }];
    expect(Object.keys(docToBlocks(blocksToDoc(plain, defs))[0] as object)).toEqual(["id", "type", "data"]);
  });

  it("of a wrong shape keep the block whole", () => {
    for (const bad of [5, [], { console: "x" }, { console: { eyebrow: 1 } }, null]) {
      const blocks = [{ id: "e00000001", type: "hero", data: { title: "Hello" }, themes: bad }];
      expect(blocksToDoc(blocks, defs).content?.[0]?.attrs?.["raw"]).toEqual(blocks[0]);
      expect(docToBlocks(blocksToDoc(blocks, defs))).toEqual(blocks);
    }
  });

  it("go with a duplicate, as a copy of their own", () => {
    const { editor } = renderCanvas([themed[0]]);
    act(() => duplicateBlock(editor, 0));
    const [one, copy] = blocksOf(editor) as { id: string; themes: unknown }[];
    expect(copy!.id).not.toBe(one!.id);
    expect(copy!.themes).toEqual(themes);
    expect(copy!.themes).not.toBe(one!.themes);
  });

  it("go with a card copied to another page", () => {
    const from = renderCanvas([themed[0]]).editor;
    const html = from.view.serializeForClipboard(from.state.doc.slice(0, from.state.doc.content.size)).dom.innerHTML;
    cleanup();
    const to = renderCanvas([]).editor;
    act(() => {
      to.commands.setContent(html);
    });
    const [pasted] = blocksOf(to) as Record<string, unknown>[];
    expect(pasted).toEqual({ id: expect.any(String), type: "hero", data: { title: "Hello" }, themes });
  });

  it("stay with the part of a split paragraph that keeps the id", () => {
    const { editor, onChange } = renderCanvas([themed[1]]);
    act(() => {
      editor.chain().setTextSelection(6).splitBlock().run();
    });
    const blocks = onChange.mock.lastCall![0] as Record<string, unknown>[];
    expect(blocks).toEqual([
      { id: "p00000001", type: "paragraph", data: { spans: [{ text: "Hello" }] }, themes },
      { id: expect.stringMatching(ID), type: "paragraph", data: { spans: [{ text: " world" }] } },
    ]);
  });

  it("are offered for the marked top-level strings, in form order", () => {
    const text = { type: "string", "x-openholm-text": true };
    expect(themeTextFields({
      type: "object",
      "x-openholm-order": ["title"],
      properties: {
        eyebrow: { type: "string", "x-openholm-theme-text": true },
        title: text,
        note: { type: "string" },
        items: { type: "array", "x-openholm-text": true },
      },
    })).toEqual(["title", "eyebrow"]);
    expect(themeTextFields({ type: "object", properties: { note: { type: "string" } } })).toEqual([]);
    expect(themeTextFields({})).toEqual([]);
  });
});
