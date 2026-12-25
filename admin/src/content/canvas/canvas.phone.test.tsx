import type { Editor } from "@tiptap/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf, meOf } from "../../test/fixtures";
import { json, mockApi } from "../../test/mockApi";
import { setPhone } from "../../test/phone";
import { renderApp } from "../../test/renderApp";

const ONE = "/sites/1/collections/pages/entries/e1";
const p = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const hero = { id: "c000000001", type: "hero", data: { title: "Big sale" } };
const START = [p("a000000001", "Hello world"), hero, p("b000000001", "Bye")];

function serve(entry: Record<string, unknown> = {}, change: (m: ReturnType<typeof manifestOf>) => unknown = (m) => m) {
  let version = 1;
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(change(manifestOf(1))),
    [`GET ${ONE}`]: () => json(entryOf({ blocks: START, ...entry })),
    [`PATCH ${ONE}`]: async (req) => json(entryOf({ ...((await req.clone().json()) as object), version: `v${++version}` })),
    [`PUT ${ONE}`]: async (req) => json(entryOf({ ...((await req.clone().json()) as object), version: `v${++version}` })),
  });
}

beforeEach(() => {
  localStorage.clear();
  setPhone(true);
});
afterEach(() => vi.unstubAllGlobals());

const box = () => screen.getByRole("textbox", { name: "Page content" }) as HTMLElement & { editor: Editor };
const editor = () => box().editor;
async function open() {
  renderApp("/c/pages/e1");
  await screen.findByRole("textbox", { name: "Page content" });
}
const select = (from: number, to = from) => act(() => void editor().chain().focus().setTextSelection({ from, to }).run());
const card = () => within(box()).getByRole("region", { name: "Hero" });

describe("text on a phone", () => {
  it("shows no gutter, idle line, block menus, field rows or desktop toolbar", async () => {
    serve();
    await open();
    select(1, 6);
    expect(document.querySelector("[data-gutter]")).toBeNull();
    expect(screen.queryByText("Type / to add a block")).toBeNull();
    expect(within(card()).queryByRole("button")).toBeNull();
    expect(card().textContent).toContain("Big sale");
    expect(screen.queryByRole("button", { name: "Link to a page" })).toBeNull();
  });

  it("typing / at the start of a paragraph keeps the slash and opens no menu", async () => {
    serve({ blocks: [p("a000000001", "")] });
    await open();
    select(1);
    act(() => void editor().commands.insertContent("/"));
    expect(editor().getText()).toBe("/");
    expect(screen.queryByRole("listbox")).toBeNull();
    fireEvent.keyDown(box(), { key: "Escape" });
    expect(editor().getText()).toBe("/");
  });

  it("the header offers Bold, Italic and Link while text is selected, in place of the save state", async () => {
    serve();
    await open();
    select(3);
    expect(screen.queryByRole("toolbar", { name: "Text formatting" })).toBeNull();
    select(1, 6);
    const bar = await screen.findByRole("toolbar", { name: "Text formatting" });
    // Beside Publish, not over the text, where the phone draws its own menu.
    const header = screen.getByRole("link", { name: "Back" }).closest("header")!;
    expect(header.contains(bar)).toBe(true);
    expect(within(header).queryByRole("status")).toBeNull();
    expect(within(header).getByRole("button", { name: "Undo" })).toBeTruthy();
    expect(within(bar).getAllByRole("button").map((b) => b.getAttribute("aria-label"))).toEqual(["Bold", "Italic", "Link"]);
    await userEvent.setup().click(within(bar).getByRole("button", { name: "Bold" }));
    expect(editor().getHTML()).toContain("<strong>Hello</strong>");
    // The selection stays, and with it the buttons.
    await waitFor(() => expect(within(screen.getByRole("toolbar", { name: "Text formatting" })).getByRole("button", { name: "Bold" }).getAttribute("aria-pressed")).toBe("true"));
    select(3);
    await waitFor(() => expect(screen.queryByRole("toolbar", { name: "Text formatting" })).toBeNull());
    expect(within(header).getByRole("status")).toBeTruthy();
  });

  it("Link in the header asks for the address and links the selected text", async () => {
    serve();
    await open();
    select(1, 6);
    const user = userEvent.setup();
    await user.click(within(await screen.findByRole("toolbar", { name: "Text formatting" })).getByRole("button", { name: "Link" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByRole("textbox"), "https://example.com{Enter}");
    await waitFor(() => expect(editor().getHTML()).toMatch(/<a [^>]*href="https:\/\/example\.com"[^>]*>Hello<\/a>/));
  });

  it("the format buttons go away when the title is edited, and the selection it was for stays", async () => {
    serve();
    await open();
    select(1, 6);
    await screen.findByRole("toolbar", { name: "Text formatting" });
    act(() => screen.getByRole("textbox", { name: "Page title" }).focus());
    await waitFor(() => expect(screen.queryByRole("toolbar", { name: "Text formatting" })).toBeNull());
    expect(editor().state.selection.to).toBe(6);
  });

  it("Undo in the header shows while the text has focus and takes back the last typing", async () => {
    serve();
    await open();
    expect(screen.queryByRole("button", { name: "Undo" })).toBeNull();
    select(1);
    const undo = await screen.findByRole("button", { name: "Undo" });
    expect((undo as HTMLButtonElement).disabled).toBe(true);
    act(() => void editor().commands.insertContent("Oh, "));
    await waitFor(() => expect((undo as HTMLButtonElement).disabled).toBe(false));
    await userEvent.setup().click(undo);
    expect(editor().getText()).toContain("Hello world");
    expect(editor().getText()).not.toContain("Oh");
    act(() => editor().view.dom.blur());
    await waitFor(() => expect(screen.queryByRole("button", { name: "Undo" })).toBeNull());
  });

  it("everything selected and deleted: the cards stay", async () => {
    serve();
    await open();
    act(() => void editor().chain().selectAll().deleteSelection().run());
    expect(card()).toBeTruthy();
    expect(editor().state.doc.childCount).toBe(3);
  });

  it("rotation while typing keeps the text, the undo history and the document", async () => {
    serve();
    await open();
    const dom = box();
    select(1);
    act(() => void editor().commands.insertContent("Oh, "));
    setPhone(false);
    expect(box()).toBe(dom);
    expect(editor().getText()).toContain("Oh, Hello world");
    expect(document.querySelector("[data-gutter]")).toBeTruthy();
    setPhone(true);
    expect(box()).toBe(dom);
    act(() => void editor().commands.undo());
    expect(editor().getText()).not.toContain("Oh");
  });
});

describe("blocks on a phone", () => {
  it("tapping a card opens its fields as a screen; Back returns to the document", async () => {
    serve();
    await open();
    const user = userEvent.setup();
    await user.click(within(card()).getByText("Big sale"));
    const screenOf = await screen.findByRole("dialog", { name: "Hero" });
    expect((await within(screenOf).findByDisplayValue("Big sale")).tagName).toMatch(/INPUT|TEXTAREA/);
    await user.click(within(screenOf).getByRole("button", { name: "Back" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(box()).toBeTruthy();
  });

  it("what lies under a block's screen is out of reach until it closes", async () => {
    serve();
    await open();
    const user = userEvent.setup();
    await user.click(within(card()).getByText("Big sale"));
    const dialog = await screen.findByRole("dialog", { name: "Hero" });
    expect(box().closest("[inert]")).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "Page title" }).closest("[inert]")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Publish" }).closest("[inert]")).toBeTruthy();
    expect(dialog.closest("[inert]")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "Back" }));
    await waitFor(() => expect(box().closest("[inert]")).toBeNull());
  });

  it("an edit in a block's form reaches the saved draft", async () => {
    const api = serve();
    await open();
    const user = userEvent.setup();
    await user.click(within(card()).getByText("Big sale"));
    const input = await within(await screen.findByRole("dialog", { name: "Hero" })).findByDisplayValue("Big sale");
    fireEvent.change(input, { target: { value: "Small sale" } });
    fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
    await waitFor(() => expect(JSON.stringify(api.bodies)).toContain("Small sale"));
    await user.click(screen.getByRole("button", { name: "Back" }));
    await waitFor(() => expect(card().textContent).toContain("Small sale"));
  });

  it("Go to a field in a block opens that block on the field; errors open no card by themselves", async () => {
    serve({ issues: [{ pointer: "/blocks/1/data/title", message: "Too loud" }] });
    await open();
    expect(screen.queryByRole("dialog")).toBeNull();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Publish" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Page details" })).getByRole("button", { name: "Go to" }));
    const block = await screen.findByRole("dialog", { name: "Hero" });
    await waitFor(() => expect(document.activeElement).toBe(within(block).getByDisplayValue("Big sale")));
    expect(screen.queryByRole("dialog", { name: "Page details" })).toBeNull();
  });

  it("a global block and a locked one show no menu, Detach or Delete, and open nothing", async () => {
    serve({ blocks: [p("a000000001", "Hi"), { id: "x000000001", type: "pricing", data: {} }, { id: "g000000001", type: "global", data: { doc: "g1" } }] }, (m) => {
      const pages = m.collections.pages as unknown as Record<string, unknown> & { blocks: Record<string, unknown> };
      pages.blocks["global"] = { label: "Global block", kind: "global", schema: { type: "object", properties: { doc: { type: "string" } } } };
      pages["unavailableBlocks"] = { pricing: { label: "Pricing", theme: "product", themeName: "Product" } };
      return m;
    });
    await open();
    expect(within(box()).queryByRole("button", { name: /Delete|Detach|Block actions|More/ })).toBeNull();
    await userEvent.setup().click(within(box()).getByText("Pricing"));
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
