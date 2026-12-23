import type { Editor } from "@tiptap/core";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { headingSchema, heroSchema, paragraphSchema } from "../../test/schemas";
import type { BlockDef, PatternDef } from "../draft";
import type { CanvasGlobals, GlobalItem } from "../globals";
import { patternSummary } from "../globals";
import { Canvas } from "./Canvas";

const refSchema = { type: "object", required: ["doc"], properties: { doc: { type: "string" } } };

const defs: Record<string, BlockDef> = {
  paragraph: { label: "Paragraph", schema: paragraphSchema },
  heading: { label: "Heading", schema: headingSchema },
  hero: { label: "Hero", schema: heroSchema, icon: "panel-top", group: "sections" },
  global: { label: "Global block", schema: refSchema, icon: "box", kind: "global" },
};

const ID = /^[0-9a-f]{10}$/;

const faq: PatternDef = {
  id: "faq",
  label: "FAQ",
  description: "",
  blocks: [
    { type: "heading", data: { level: 2, spans: [{ text: "Questions" }] } },
    { type: "paragraph", data: { spans: [{ text: "One" }] } },
    { type: "paragraph", data: { spans: [{ text: "Two" }] } },
  ],
};

const strip: GlobalItem = {
  doc: "gdoc000001",
  id: "gent000001",
  locale: "en",
  title: "Contact strip",
  live: true,
  draftChanged: true,
  uses: 4,
  blocks: [
    { id: "gb00000001", type: "paragraph", data: { spans: [{ text: "Call us" }] } },
    { id: "gb00000002", type: "hero", data: { title: "Hi" } },
  ],
};

function globalsOf(list: GlobalItem[], more: Partial<CanvasGlobals> = {}): CanvasGlobals {
  return { list, byDoc: new Map(list.map((g) => [g.doc, g])), ...more };
}

// Position of the top-level block at index.
function posOfIndex(editor: Editor, index: number): number {
  let pos = 0;
  for (let i = 0; i < index; i++) pos += editor.state.doc.child(i).nodeSize;
  return pos;
}

function editorOf(el: HTMLElement): Editor {
  return (el as HTMLElement & { editor: Editor }).editor;
}

function renderCanvas(initial: unknown[], props: { patterns?: PatternDef[]; globals?: CanvasGlobals; readOnly?: boolean } = {}) {
  const onChange = vi.fn();
  render(<Canvas initial={initial} defs={defs} patterns={props.patterns} globals={props.globals} errors={{}} readOnly={props.readOnly ?? false} onChange={onChange} />);
  const box = screen.getByRole("textbox", { name: "Page content" });
  return { editor: editorOf(box), onChange };
}

const para = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });

function openSlash(editor: Editor, query = "") {
  act(() => {
    editor.chain().focus("end").splitBlock().insertContent(`/${query}`).run();
  });
  return screen.getByRole("listbox", { name: "Insert a block" });
}

describe("patternSummary", () => {
  it("joins block labels and counts a run of one type", () => {
    expect(patternSummary([{ type: "heading" }, { type: "hero" }, { type: "hero" }, { type: "hero" }], defs)).toBe("Heading + Hero (3)");
    expect(patternSummary([{ type: "nope" }], defs)).toBe("nope");
    expect(patternSummary([], defs)).toBe("");
  });
});

describe("Patterns in the / menu", () => {
  it("the Blocks tab leaves the reference out; the Patterns tab lists global blocks, then theme patterns", () => {
    const { editor } = renderCanvas([para("a00000001", "One")], { patterns: [faq], globals: globalsOf([strip]) });
    const list = openSlash(editor);
    expect(within(list).queryByRole("option", { name: /Global block/ })).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: "Patterns" }));
    const rows = within(screen.getByRole("listbox", { name: "Insert a pattern" })).getAllByRole("option");
    expect(rows.map((r) => r.textContent)).toEqual([
      expect.stringContaining("Contact strip"),
      expect.stringContaining("FAQ"),
    ]);
    expect(rows[0]!.textContent).toContain("Global");
    expect(rows[0]!.textContent).toContain("Paragraph + Hero · used on 4 pages");
    expect(rows[1]!.textContent).toContain("Heading + Paragraph (2)");
  });

  it("typing filters the Patterns tab", () => {
    const { editor } = renderCanvas([para("a00000001", "One")], { patterns: [faq], globals: globalsOf([strip]) });
    openSlash(editor);
    fireEvent.click(screen.getByRole("radio", { name: "Patterns" }));
    act(() => {
      editor.commands.insertContent("fa");
    });
    const rows = within(screen.getByRole("listbox", { name: "Insert a pattern" })).getAllByRole("option");
    expect(rows.map((r) => r.textContent)).toEqual([expect.stringContaining("FAQ")]);
  });

  it("no patterns and no global blocks: no tabs", () => {
    const { editor } = renderCanvas([para("a00000001", "One")]);
    openSlash(editor);
    expect(screen.queryByRole("radio", { name: "Patterns" })).toBeNull();
  });

  it("a theme pattern goes in as copies with fresh ids, one undo step", () => {
    const { editor, onChange } = renderCanvas([para("a00000001", "One")], { patterns: [faq] });
    openSlash(editor);
    fireEvent.click(screen.getByRole("radio", { name: "Patterns" }));
    fireEvent.click(within(screen.getByRole("listbox", { name: "Insert a pattern" })).getByRole("option", { name: /FAQ/ }));
    const blocks = onChange.mock.lastCall![0] as { id: string; type: string; data: unknown }[];
    expect(blocks.map((b) => b.type)).toEqual(["paragraph", "heading", "paragraph", "paragraph"]);
    expect(blocks.slice(1).map((b) => b.data)).toEqual(faq.blocks.map((b) => (b as { data: unknown }).data));
    for (const b of blocks.slice(1)) expect(b.id).toMatch(ID);
    expect(screen.queryByRole("listbox")).toBeNull();
    act(() => {
      editor.commands.undo();
    });
    // One undo takes the pattern's blocks away.
    expect((onChange.mock.lastCall![0] as { type: string }[]).map((b) => b.type)).not.toContain("heading");
  });

  it("a global block goes in as one reference", () => {
    const { editor, onChange } = renderCanvas([para("a00000001", "One")], { globals: globalsOf([strip]) });
    openSlash(editor);
    fireEvent.click(screen.getByRole("radio", { name: "Patterns" }));
    fireEvent.click(within(screen.getByRole("listbox", { name: "Insert a pattern" })).getByRole("option", { name: /Contact strip/ }));
    const blocks = onChange.mock.lastCall![0] as { id: string; type: string; data: unknown }[];
    expect(blocks).toEqual([para("a00000001", "One"), { id: expect.stringMatching(ID), type: "global", data: { doc: strip.doc } }]);
  });
});

describe("the reference card", async () => {
  const page = [para("a00000001", "One"), { id: "r00000001", type: "global", data: { doc: strip.doc } }];

  it("shows the global block's name, blocks, uses and unpublished changes", async () => {
    renderCanvas(page, { globals: globalsOf([strip], { edit: vi.fn() }) });
    const card = await screen.findByRole("region", { name: "Contact strip" });
    expect(card.textContent).toContain("Global · used on 4 pages");
    expect(card.textContent).toContain("Unpublished changes");
    expect(card.textContent).toContain("Paragraph");
    expect(card.textContent).toContain("Call us");
    expect(within(card).getByRole("button", { name: "Edit global block" })).toBeTruthy();
  });

  it("Edit opens the global block", async () => {
    const edit = vi.fn();
    renderCanvas(page, { globals: globalsOf([strip], { edit }) });
    fireEvent.click(await screen.findByRole("button", { name: "Edit global block" }));
    expect(edit).toHaveBeenCalledWith(strip);
  });

  it("Detach puts the global block's blocks in its place with fresh ids, one undo step", async () => {
    const { editor, onChange } = renderCanvas(page, { globals: globalsOf([strip]) });
    fireEvent.click(await screen.findByRole("button", { name: "Detach" }));
    const blocks = onChange.mock.lastCall![0] as { id: string; type: string; data: unknown }[];
    expect(blocks.map((b) => b.type)).toEqual(["paragraph", "paragraph", "hero"]);
    expect(blocks.slice(1).map((b) => b.data)).toEqual(strip.blocks.map((b) => (b as { data: unknown }).data));
    for (const b of blocks.slice(1)) {
      expect(b.id).toMatch(ID);
      expect(b.id.startsWith("gb")).toBe(false);
    }
    act(() => {
      editor.commands.undo();
    });
    expect(onChange.mock.lastCall![0]).toEqual(page);
  });

  it("a missing global block is a locked card with Delete only", async () => {
    renderCanvas([para("a00000001", "One"), { id: "r00000001", type: "global", data: { doc: "gone" } }], { globals: globalsOf([strip]) });
    const card = await screen.findByRole("region", { name: "Global block" });
    expect(card.textContent).toContain("Global block not found");
    expect(within(card).queryByRole("button", { name: "Detach" })).toBeNull();
    expect(within(card).getByRole("button", { name: /Delete/ })).toBeTruthy();
  });

  it("while the list is not known the card names the type only", async () => {
    renderCanvas(page, { globals: { list: [] } });
    const card = await screen.findByRole("region", { name: "Global block" });
    expect(card.textContent).not.toContain("not found");
    expect(within(card).queryByRole("button", { name: "Detach" })).toBeNull();
  });
});

describe("Save as global block", () => {
  it("saves the block, then puts one reference in its place", async () => {
    const user = userEvent.setup();
    const save = vi.fn(async () => "newdoc0001");
    const { editor, onChange } = renderCanvas([para("a00000001", "One"), { id: "h00000001", type: "hero", data: { title: "Big offer" } }], {
      globals: globalsOf([], { save }),
    });
    act(() => {
      editor.commands.setNodeSelection(editor.state.doc.content.size - editor.state.doc.lastChild!.nodeSize);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Hero" }));
    await user.click(screen.getByRole("menuitem", { name: "Save as global block" }));
    const dialog = screen.getByRole("dialog", { name: "Save as global block" });
    const name = within(dialog).getByLabelText(/Name/) as HTMLInputElement;
    expect(name.value).toBe("Big offer");
    await user.clear(name);
    await user.type(name, "Offer");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(save).toHaveBeenCalledWith("Offer", [{ id: "h00000001", type: "hero", data: { title: "Big offer" } }]);
    const blocks = onChange.mock.lastCall![0] as { id: string; type: string; data: unknown }[];
    expect(blocks).toEqual([para("a00000001", "One"), { id: expect.stringMatching(ID), type: "global", data: { doc: "newdoc0001" } }]);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("a second Enter while saving saves nothing more", async () => {
    const user = userEvent.setup();
    let resolve: (doc: string) => void = () => {};
    const save = vi.fn(() => new Promise<string>((r) => (resolve = r)));
    const { editor, onChange } = renderCanvas([para("a00000001", "One"), { id: "h00000001", type: "hero", data: { title: "Big offer" } }, para("a00000002", "Two")], {
      globals: globalsOf([], { save }),
    });
    act(() => {
      editor.commands.setNodeSelection(posOfIndex(editor, 1));
    });
    await user.click(screen.getByRole("button", { name: "Actions for Hero" }));
    await user.click(screen.getByRole("menuitem", { name: "Save as global block" }));
    const name = within(screen.getByRole("dialog", { name: "Save as global block" })).getByLabelText(/Name/);
    await user.type(name, "{Enter}{Enter}");
    expect(save).toHaveBeenCalledTimes(1);
    await act(async () => resolve("newdoc0001"));
    const blocks = onChange.mock.lastCall![0] as { id: string; type: string }[];
    expect(blocks.map((b) => b.type)).toEqual(["paragraph", "global", "paragraph"]);
    expect(blocks[2]!.id).toBe("a00000002");
  });

  it("is offered on an ordinary block when save is given, never on a reference", async () => {
    const user = userEvent.setup();
    const page = [{ id: "h00000001", type: "hero", data: { title: "X" } }, { id: "r00000001", type: "global", data: { doc: strip.doc } }];
    const { editor } = renderCanvas(page, { globals: globalsOf([strip], { save: vi.fn() }) });
    act(() => {
      editor.commands.setNodeSelection(0);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Hero" }));
    expect(screen.getByRole("menuitem", { name: "Save as global block" })).toBeTruthy();
    await user.keyboard("{Escape}");
    act(() => {
      editor.commands.setNodeSelection(editor.state.doc.content.size - editor.state.doc.lastChild!.nodeSize);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Global block" }));
    expect(screen.queryByRole("menuitem", { name: "Save as global block" })).toBeNull();
  });

  it("is not offered without save", async () => {
    const user = userEvent.setup();
    const { editor } = renderCanvas([{ id: "h00000001", type: "hero", data: { title: "X" } }], { globals: globalsOf([strip]) });
    act(() => {
      editor.commands.setNodeSelection(0);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Hero" }));
    expect(screen.queryByRole("menuitem", { name: "Save as global block" })).toBeNull();
  });
});
