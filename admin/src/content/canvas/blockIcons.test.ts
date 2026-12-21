import { expect, it } from "vitest";
import { BLOCK_ICON_NAMES } from "./blockIcons";

// The same names, in the same order, as module.BlockIcons in the core (openholm.com/core/module/collection.go).
it("block icon names match the core's list", () => {
  expect(BLOCK_ICON_NAMES).toEqual([
    "pilcrow", "heading", "list", "quote", "code", "minus", "image", "images", "video", "panel-top", "square",
    "layout-grid", "chart-column", "clock", "info", "mouse-pointer-click", "list-ordered", "text-cursor-input",
    "download", "puzzle", "key-round", "newspaper", "star", "link", "list-checks", "terminal", "table", "circle-help",
    "rows-3", "building", "monitor", "tag", "footprints", "sparkles", "briefcase", "box",
  ]);
});
