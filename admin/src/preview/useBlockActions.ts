import type { RefObject } from "react";
import type { CanvasHandle } from "../content/canvas/Canvas";
import { t } from "../i18n/t";
import type { useConfirm } from "../ui";
import type { BlockAction } from "./bridge";

// What the buttons of the preview's block tag do in the editor: insert above opens the "/" menu above the block,
// move opens its block menu, delete removes it after the admin's own confirmation.
// `inCanvas` runs the work once the canvas is on screen (the full preview switches to Split first).
export function useBlockActions(canvas: RefObject<CanvasHandle | null>, inCanvas: (run: () => void) => void, confirm: ReturnType<typeof useConfirm>) {
  async function remove(block: string) {
    const label = canvas.current?.labelOf(block);
    if (!label) return;
    const ok = await confirm.confirm({
      title: t("editor.block.deleteTitle"),
      message: t("editor.block.deleteBody", { block: label }),
      confirmLabel: t("editor.block.delete"),
      destructive: true,
    });
    if (ok) canvas.current?.remove(block);
  }

  return (action: BlockAction, block: string) =>
    inCanvas(() => {
      if (action === "insert-above") canvas.current?.insertAbove(block);
      else if (action === "move") canvas.current?.openMenu(block);
      else void remove(block);
    });
}
