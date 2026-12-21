// Where the floating bars over the canvas go: the formatting toolbar's top sits 46 px above the top of the selected
// line, below the line only when above would leave the visible part of the editor; menus stay inside the canvas's
// width. All values are in canvas coordinates.

export const TOOLBAR_LIFT = 46;
export const TOOLBAR_DROP = 8;

export interface Line {
  top: number;
  bottom: number;
}

// The line box around a caret: the caret rect covers the glyphs only, the line box adds the half-leading on each side.
// A line height that is not a number (`normal`) leaves the glyph box.
export function lineBox(glyphTop: number, glyphBottom: number, lineHeight: number): Line {
  if (!Number.isFinite(lineHeight)) return { top: glyphTop, bottom: glyphBottom };
  const top = glyphTop - (lineHeight - (glyphBottom - glyphTop)) / 2;
  return { top, bottom: top + lineHeight };
}

// Above the line; below it when that top would be above `visibleTop`, the top of the editor's visible part.
export function toolbarTop(line: Line, visibleTop: number): number {
  const above = line.top - TOOLBAR_LIFT;
  return above >= visibleTop ? above : line.bottom + TOOLBAR_DROP;
}

// The left edge that keeps a box `width` wide inside 0…bound (from 0 when it is wider).
export function clampLeft(left: number, width: number, bound: number): number {
  return Math.max(0, Math.min(left, bound - width));
}
