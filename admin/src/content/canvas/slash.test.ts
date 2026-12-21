import { beforeEach, describe, expect, it } from "vitest";
import { recentBlocks, rememberBlock } from "./recentBlocks";
import type { SlashItem } from "./SlashMenu";
import { matchParts, slashKey, slashSections } from "./SlashMenu";

const items: SlashItem[] = [
  { type: "paragraph", label: "Paragraph", group: "text", icon: "pilcrow" },
  { type: "image", label: "Image", group: "media", icon: "image" },
  { type: "hero", label: "Hero", group: "sections", icon: "panel-top" },
  { type: "cards", label: "Cards", group: "sections", icon: "layout-grid" },
  { type: "facts", label: "Facts", group: "sections" },
];

const captions = (s: ReturnType<typeof slashSections>) => s.map((x) => x.caption);
const types = (s: ReturnType<typeof slashSections>) => s.map((x) => x.items.map((i) => i.type));

describe("slashSections", () => {
  it("groups an empty query under Recent, Text, Media, Sections", () => {
    const s = slashSections(items, "", ["image:"]);
    expect(captions(s)).toEqual(["recent", "text", "media", "sections"]);
    expect(types(s)).toEqual([["image"], ["paragraph"], ["image"], ["hero", "cards", "facts"]]);
  });

  it("drops empty groups and has no Recent without history", () => {
    const s = slashSections(items.filter((i) => i.group === "sections"), "", []);
    expect(captions(s)).toEqual(["sections"]);
  });

  it("recent skips unknown types", () => {
    expect(captions(slashSections(items, "", ["gone:"]))).toEqual(["text", "media", "sections"]);
  });

  it("a query gives one list, label starts first", () => {
    const s = slashSections(items, "c", ["cards:"]);
    expect(captions(s)).toEqual([undefined]);
    expect(types(s)).toEqual([["cards", "facts"]]);
  });

  it("keys a list entry by its style", () => {
    expect(slashKey({ type: "list", style: "bullet", label: "Bulleted list", group: "text" })).toBe("list:bullet");
    expect(slashKey(items[0]!)).toBe("paragraph:");
  });
});

describe("matchParts", () => {
  it("marks the first match, case ignored", () => {
    expect(matchParts("Gallery", "gal")).toEqual([
      { text: "Gal", hit: true },
      { text: "lery", hit: false },
    ]);
    expect(matchParts("Hero", "")).toEqual([{ text: "Hero", hit: false }]);
    expect(matchParts("Hero", "zz")).toEqual([{ text: "Hero", hit: false }]);
  });
});

describe("recent blocks", () => {
  beforeEach(() => localStorage.clear());

  it("keeps the three newest, newest first, once each, per site", () => {
    for (const k of ["a:", "b:", "c:", "a:", "d:"]) rememberBlock(1, k);
    expect(recentBlocks(1)).toEqual(["d:", "a:", "c:"]);
    expect(recentBlocks(2)).toEqual([]);
  });

  it("reads nothing from a broken entry", () => {
    localStorage.setItem("openholm.slash.recent.1", "{bad");
    expect(recentBlocks(1)).toEqual([]);
  });
});
