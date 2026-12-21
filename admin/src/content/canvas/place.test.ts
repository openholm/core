import { describe, expect, it } from "vitest";
import { clampLeft, lineBox, toolbarTop } from "./place";

describe("floating bar placement", () => {
  it("anchors the toolbar 46 px above the line box, not the glyphs", () => {
    // 17 px text on a 28 px line: the caret covers 20 px, the line starts 4 px higher.
    const line = lineBox(104, 124, 28);
    expect(line).toEqual({ top: 100, bottom: 128 });
    expect(toolbarTop(line, 0)).toBe(54);
  });

  it("goes above the canvas top while the editor shows that part", () => {
    // The first line of the canvas: no clamp to 0 hides it over the line any more.
    expect(toolbarTop({ top: 10, bottom: 38 }, -200)).toBe(-36);
  });

  it("flips below the line only when above would leave the visible editor", () => {
    expect(toolbarTop({ top: 10, bottom: 38 }, 0)).toBe(46);
  });

  it("keeps the glyph box when the line height is not a number", () => {
    expect(lineBox(4, 24, Number.NaN)).toEqual({ top: 4, bottom: 24 });
  });

  it("keeps a bar inside the canvas width", () => {
    expect(clampLeft(500, 166, 600)).toBe(434);
    expect(clampLeft(120, 166, 600)).toBe(120);
    expect(clampLeft(20, 700, 600)).toBe(0);
  });
});
