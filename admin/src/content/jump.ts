import type { RefObject } from "react";
import type { CanvasHandle } from "./canvas/Canvas";
import { blockId, blockIndexOf } from "./draft";

// The pointer inside a block's data ("/title" of "/blocks/2/data/title"); undefined for the block itself.
const fieldIn = (pointer: string) => /^\/blocks\/\d+\/data(\/.+)$/.exec(pointer)?.[1];
// The part after the block of a text for a theme ("/themes/console/title"), which the card resolves beside the data.
const themeFieldIn = (pointer: string) => /^\/blocks\/\d+(\/themes\/.+)$/.exec(pointer)?.[1];

// The control of the field at pointer inside root: the one marked with it (data-pointer), else the first one below it
// (a picture's, an object's), else the one of the list it is an item of (tags have one control for all).
export function fieldAt(root: HTMLElement | null, pointer: string): HTMLElement | undefined {
  const marked = [...(root?.querySelectorAll<HTMLElement>("[data-pointer]") ?? [])];
  const at = (p: string) => marked.find((el) => el.dataset["pointer"] === p);
  const list = /^(.+)\/\d+$/.exec(pointer)?.[1];
  return at(pointer) ?? marked.find((el) => el.dataset["pointer"]?.startsWith(`${pointer}/`)) ?? (list === undefined ? undefined : at(list));
}

// "Go to" of the publish checklist: the block in the canvas, else the field carrying that pointer (data-pointer),
// else the first marked field on the screen. On a phone a block opens on its screen, at the field; a text for a theme
// is focused on a desktop too.
export function jumpTo(pointer: string, blocks: unknown[], root: HTMLElement | null, canvas: RefObject<CanvasHandle | null>, phone = false) {
  const at = blockIndexOf(pointer);
  const id = at >= 0 ? blockId(blocks[at]) : undefined;
  if (id !== undefined) {
    canvas.current?.select(id, themeFieldIn(pointer) ?? (phone ? fieldIn(pointer) : undefined));
    return;
  }
  const fields = [...(root?.querySelectorAll<HTMLElement>("[data-pointer]") ?? [])];
  const field = fields.find((el) => el.dataset["pointer"] === pointer) ?? root?.querySelector<HTMLElement>('[aria-invalid="true"]');
  field?.focus();
  field?.scrollIntoView?.({ block: "center", behavior: "smooth" });
}
