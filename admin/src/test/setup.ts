import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

afterEach(() => {
  cleanup();
});

// jsdom has no layout; ProseMirror asks for rects when it scrolls the selection into view.
const emptyRects = Object.assign([], { item: () => null }) as unknown as DOMRectList;
const zeroRect = { x: 0, y: 0, top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, toJSON: () => ({}) } as DOMRect;
Range.prototype.getClientRects ??= () => emptyRects;
Range.prototype.getBoundingClientRect ??= () => zeroRect;
document.elementFromPoint ??= () => null;
