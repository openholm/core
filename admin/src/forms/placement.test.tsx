import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { entryOf } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderForm } from "../test/renderForm";

const related = {
  type: "array",
  title: "Related posts",
  maxItems: 6,
  uniqueItems: true,
  items: { type: "string", maxLength: 64 },
  "x-openholm-widget": "ref",
  "x-openholm-ref": { types: ["blog.post"], max: 6 },
};
const date = { type: "string", format: "date-time", "x-openholm-widget": "datetime", title: "Publish date" };

// jsdom has no layout: the popover (role dialog) is `pop` tall and its field spans `field` (top, bottom) in a window
// 768 px high.
function layout(pop: number, field: [number, number]) {
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    const [top, bottom] = this.getAttribute("role") === "dialog" ? [field[1] + 4, field[1] + 4 + pop] : field;
    return { top, bottom, height: bottom - top, left: 0, right: 300, width: 300, x: 0, y: top, toJSON: () => ({}) } as DOMRect;
  });
}

const opensUp = (el: HTMLElement) => /(^|[\s_])up(_|\s|$)/.test(el.className);

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("popover placement", () => {
  it("the reference picker opens above a field low in the window, under one with room", async () => {
    mockApi({ "GET /sites/1/collections/blog.post/entries": () => json([entryOf({ id: "e1", docId: "d1", locale: "uk", title: "Post", status: "published" })]) });
    layout(320, [600, 700]);
    renderForm({ schema: { type: "object", properties: { related } } });
    await userEvent.click(screen.getByRole("button", { name: "Add document" }));
    const up = await screen.findByRole("dialog", { name: "Related posts" });
    expect(opensUp(up)).toBe(true);
    await userEvent.keyboard("{Escape}");

    layout(320, [100, 200]);
    await userEvent.click(screen.getByRole("button", { name: "Add document" }));
    expect(opensUp(await screen.findByRole("dialog", { name: "Related posts" }))).toBe(false);
  });

  it("the date picker too, bound to the room above when even that is short", async () => {
    layout(420, [400, 440]);
    renderForm({ schema: { type: "object", properties: { date } } });
    await userEvent.click(screen.getByRole("button", { name: "Choose date and time" }));
    const pop = screen.getByRole("dialog", { name: "Choose date and time" });
    // Fixed on the screen: the room above the field (400 − 4 gap − 8 edge = 388), ending 4 px over the field.
    expect(pop.style.maxHeight).toBe("388px");
    expect(pop.style.top).toBe("8px");
  });

  it("the date picker opens under a field with room under it", async () => {
    layout(420, [100, 140]);
    renderForm({ schema: { type: "object", properties: { date } } });
    await userEvent.click(screen.getByRole("button", { name: "Choose date and time" }));
    const pop = screen.getByRole("dialog", { name: "Choose date and time" });
    expect(pop.style.top).toBe("144px");
    expect(pop.style.maxHeight).toBe("");
  });
});
