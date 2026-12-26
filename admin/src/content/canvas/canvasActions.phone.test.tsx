import type { Editor } from "@tiptap/core";
import { act, render, screen } from "@testing-library/react";
import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router";
import { heroSchema, dividerSchema, headingSchema, paragraphSchema } from "../../test/schemas";
import { setPhone } from "../../test/phone";
import { ToastProvider } from "../../ui";
import type { BlockDef } from "../draft";
import type { CanvasHandle } from "./Canvas";
import { Canvas } from "./Canvas";
import { recentBlocks } from "./recentBlocks";

const defs: Record<string, BlockDef> = {
  paragraph: { label: "Paragraph", schema: paragraphSchema },
  heading: { label: "Heading", schema: headingSchema },
  hero: { label: "Hero", schema: heroSchema },
  divider: { label: "Divider", schema: dividerSchema },
};
const p = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const item = (type: string) => ({ kind: "block" as const, item: { type, label: type, group: "sections" as const } });

beforeEach(() => {
  localStorage.clear();
  setPhone(true);
});
afterEach(() => vi.unstubAllGlobals());

function mount() {
  const ref = createRef<CanvasHandle>();
  const onChange = vi.fn();
  const onUndoable = vi.fn();
  render(
    <MemoryRouter>
      <ToastProvider>
        <Canvas ref={ref} initial={[p("a000000001", "Hello")]} defs={defs} errors={{}} readOnly={false} onChange={onChange} site={1} phone={{ openBlock: null, onOpen: () => {}, host: null, onUndoable }} />
      </ToastProvider>
    </MemoryRouter>,
  );
  const box = screen.getByRole("textbox", { name: "Page content" }) as HTMLElement & { editor: Editor };
  return { canvas: ref.current!, box, onUndoable, last: () => (onChange.mock.lastCall?.[0] ?? []) as { id: string; type: string }[] };
}

describe("canvas actions for a phone's screens", () => {
  it("insert says what comes next, remembers the block, keeps the focus away and is one undo step", () => {
    const { canvas, box, last, onUndoable } = mount();
    let made: ReturnType<CanvasHandle["insert"]> = null;
    act(() => void (made = canvas.insert(item("hero"), { at: "end" })));
    expect(made).toMatchObject({ index: 1, kind: "form" });
    expect(last().map((b) => b.type)).toEqual(["paragraph", "hero"]);
    expect(last()[1]!.id).toBe(made!.id);
    // Text can go on after a card at the end.
    expect(box.editor.state.doc.lastChild!.type.name).toBe("paragraph");
    expect(document.activeElement).toBe(document.body);
    expect(recentBlocks(1)).toEqual(["hero:"]);
    expect(onUndoable).toHaveBeenLastCalledWith(true);
    act(() => canvas.undo({ focus: false }));
    expect(last().map((b) => b.type)).toEqual(["paragraph"]);
    expect(document.activeElement).toBe(document.body);
    expect(onUndoable).toHaveBeenLastCalledWith(false);
  });

  it("a text block is text, a card without fields is only shown, an unknown one is not added", () => {
    const { canvas, box } = mount();
    act(() => void expect(canvas.insert(item("divider"), { at: "before", index: 0 })).toMatchObject({ index: 0, kind: "shown" }));
    let made: ReturnType<CanvasHandle["insert"]> = null;
    act(() => void (made = canvas.insert(item("heading"), { at: "after", index: 0 })));
    expect(made).toMatchObject({ index: 1, kind: "text" });
    expect(canvas.insert(item("gone"), { at: "end" })).toBeNull();
    act(() => canvas.focusBlock(1));
    expect(document.activeElement).toBe(box);
    expect(box.editor.state.selection.$from.index(0)).toBe(1);
  });
});
