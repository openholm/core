import type { Editor } from "@tiptap/core";
import { NodeSelection } from "@tiptap/pm/state";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp } from "../test/renderApp";
import { docToBlocks } from "./canvas/convert";

const ONE = "/sites/1/collections/pages/entries/e1";
const p = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const hero = { id: "c000000001", type: "hero", data: { title: "Big sale" } };
const START = [p("a000000001", "Hello world"), hero, p("b000000001", "Bye")];

type Manifest = ReturnType<typeof manifestOf>;
function serve(entry: Record<string, unknown> = {}, change: (m: Manifest) => unknown = (m) => m) {
  let version = 1;
  const saved = async (req: Request) => json(entryOf({ ...((await req.clone().json()) as object), version: `v${++version}` }));
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(change(manifestOf(1))),
    "GET /sites/1/collections/pages/entries": () => json([entryOf()]),
    [`GET ${ONE}`]: () => json(entryOf({ blocks: START, ...entry })),
    [`PATCH ${ONE}`]: saved,
    [`PUT ${ONE}`]: saved,
  });
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  setPhone(true);
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const user = userEvent.setup();
const box = () => screen.getByRole("textbox", { name: "Page content" }) as HTMLElement & { editor: Editor };
const blocks = () => docToBlocks(box().editor.getJSON()) as { id: string; type: string; data: unknown }[];
const ids = () => blocks().map((b) => b.id[0]).join("");
async function open(path = "/c/pages/e1") {
  const app = renderApp(path);
  await screen.findByRole("textbox", { name: "Page content" });
  return app;
}
const button = (name: string) => screen.getByRole("button", { name });
async function openBlocks() {
  await user.click(button("Blocks"));
  return screen.findByRole("dialog", { name: "Blocks" });
}
const names = (dialog: HTMLElement) => within(dialog).getAllByRole("listitem").map((li) => li.textContent);
async function choose(dialog: HTMLElement, block: string, action: string) {
  await user.click(within(dialog).getByRole("button", { name: `Actions for ${block}` }));
  await user.click(await screen.findByRole("menuitem", { name: action }));
}

describe("the buttons under a document on a phone", () => {
  it("stand under the document, and go away while the keyboard is open", async () => {
    const vv = Object.assign(new EventTarget(), { height: 761, offsetTop: 0, scale: 1 });
    vi.stubGlobal("visualViewport", vv);
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(761);
    serve();
    await open();
    expect(button("Add block")).toBeTruthy();
    expect(button("Blocks")).toBeTruthy();
    act(() => {
      vv.height = 355;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(screen.queryByRole("button", { name: "Blocks" })).toBeNull();
  });

  it("are not there for a document that is read-only or a type without blocks", async () => {
    serve({}, (m) => {
      m.collections.pages.perms = { ...m.collections.pages.perms, edit: false, editOwn: false };
      return m;
    });
    const app = await open();
    expect(screen.queryByRole("button", { name: "Blocks" })).toBeNull();
    app.unmount();
    serve({}, (m) => {
      Object.assign(m.collections.pages, { hasBlocks: false });
      return m;
    });
    renderApp("/c/pages/e1");
    await screen.findByRole("textbox", { name: "Page title" });
    expect(screen.queryByRole("button", { name: "Blocks" })).toBeNull();
  });
});

describe("the Blocks screen", () => {
  it("lists the blocks in order", async () => {
    serve();
    await open();
    expect(names(await openBlocks())).toEqual(["ParagraphHello world", "HeroBig sale", "ParagraphBye"]);
    expect(box().closest("[inert]")).toBeTruthy();
  });

  it("Move down carries the block on, keeps the arrow focused and saves the order", async () => {
    const api = serve({ blocks: [hero, START[0], START[2]] });
    await open();
    const dialog = await openBlocks();
    await user.click(within(dialog).getByRole("button", { name: "Move Hero down" }));
    expect(names(dialog)[1]).toContain("Hero");
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Move Hero down" }));
    await user.keyboard("{Enter}");
    expect(ids()).toBe("abc");
    // It cannot go on: the other arrow takes the focus.
    expect((within(dialog).getByRole("button", { name: "Move Hero down" }) as HTMLButtonElement).disabled).toBe(true);
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Move Hero up" }));
    await waitFor(() => expect(JSON.stringify(Object.values(api.bodies).at(-1))).toMatch(/a000000001.*b000000001.*c000000001/), { timeout: 4000 });
  });

  it("Delete removes the card at once; Undo in the toast brings it back after another move", async () => {
    serve();
    await open();
    const dialog = await openBlocks();
    await choose(dialog, "Hero", "Delete");
    expect(ids()).toBe("ab");
    const toast = screen.getByText("Hero deleted").parentElement!;
    await user.click(within(dialog).getAllByRole("button", { name: "Move Paragraph down" })[0]!);
    expect(ids()).toBe("ba");
    await user.click(within(toast).getByRole("button", { name: "Undo" }));
    expect(ids()).toBe("bac");
    expect(blocks()[2]).toEqual(hero);
    expect(screen.queryByText("Hero deleted")).toBeNull();
    expect(box().contains(document.activeElement)).toBe(false);
  });

  it("Undo in the header takes back the last change only", async () => {
    serve();
    await open();
    const dialog = await openBlocks();
    const undo = within(dialog).getByRole("button", { name: "Undo" }) as HTMLButtonElement;
    expect(undo.disabled).toBe(true);
    await user.click(within(dialog).getByRole("button", { name: "Move Hero down" }));
    await choose(dialog, "Hero", "Delete");
    expect(ids()).toBe("ab");
    await user.click(undo);
    expect(ids()).toBe("abc");
    await user.click(undo);
    expect(ids()).toBe("acb");
    expect(box().contains(document.activeElement)).toBe(false);
  });

  it("Duplicate adds a copy with an id of its own below", async () => {
    serve();
    await open();
    const dialog = await openBlocks();
    await choose(dialog, "Hero", "Duplicate");
    expect(blocks().map((b) => b.type)).toEqual(["paragraph", "hero", "hero", "paragraph"]);
    expect(blocks()[2]!.data).toEqual(hero.data);
    expect(new Set(blocks().map((b) => b.id)).size).toBe(4);
  });

  it("a block of another theme offers only Delete, a placed global block no Duplicate", async () => {
    serve({ blocks: [{ id: "x000000001", type: "pricing", data: {} }, { id: "g000000001", type: "global", data: { doc: "g1" } }] }, (m) => {
      Object.assign(m.collections.pages.blocks, { global: { label: "Global block", kind: "global", schema: { type: "object", properties: { doc: { type: "string" } } } } });
      Object.assign(m.collections.pages, { unavailableBlocks: { pricing: { label: "Pricing", theme: "product", themeName: "Product" } } });
      return m;
    });
    await open();
    const dialog = await openBlocks();
    expect(within(dialog).queryByRole("button", { name: /Move Pricing/ })).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "Actions for Pricing" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Delete"]);
    await user.keyboard("{Escape}");
    await user.click(within(dialog).getByRole("button", { name: "Actions for Global block" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Add above", "Add below", "Delete"]);
  });

  it("a tap on a row returns to the document at that block and opens no fields", async () => {
    serve();
    await open();
    const dialog = await openBlocks();
    await user.click(within(dialog).getByRole("button", { name: /^Hero/ }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(box().editor.state.selection).toBeInstanceOf(NodeSelection));
    expect(box().editor.state.selection.$from.index(0)).toBe(1);
    expect(box().contains(document.activeElement)).toBe(false);
  });

  it("Backspace on a selected card still removes nothing", async () => {
    serve();
    await open();
    act(() => void box().editor.chain().focus().setNodeSelection(13).run());
    expect(box().editor.state.selection).toBeInstanceOf(NodeSelection);
    fireEvent.keyDown(box(), { key: "Backspace", code: "Backspace", keyCode: 8 });
    expect(ids()).toBe("acb");
  });

  it("a document without blocks says so and offers Add block", async () => {
    serve({ blocks: [] });
    await open();
    const dialog = await openBlocks();
    expect(within(dialog).getByText("No blocks yet")).toBeTruthy();
    expect(within(dialog).queryByRole("listitem")).toBeNull();
    expect(within(dialog).getAllByRole("button", { name: "Add block" }).length).toBeGreaterThan(0);
  });

  it("Back closes Blocks, a second Back leaves the document once", async () => {
    serve();
    const { router } = renderApp("/c/pages");
    await user.click(await screen.findByRole("link", { name: /About/ }));
    await screen.findByRole("textbox", { name: "Page content" });
    await openBlocks();
    await act(() => router.navigate(-1));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(router.state.location.pathname).toBe("/c/pages/e1");
    await act(() => router.navigate(-1));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
  });

  it("the toast of a deletion goes away with the document", async () => {
    serve();
    const { router } = await open();
    const dialog = await openBlocks();
    await choose(dialog, "Hero", "Delete");
    expect(screen.getByText("Hero deleted")).toBeTruthy();
    await act(() => router.navigate(-1));
    await user.click(await screen.findByRole("link", { name: "Back" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
    await waitFor(() => expect(screen.queryByText("Hero deleted")).toBeNull());
  });

  it("turned to a desktop width and back, the document is whole and no screen is stuck", async () => {
    serve();
    await open();
    const dialog = await openBlocks();
    await user.click(within(dialog).getByRole("button", { name: "Move Hero down" }));
    setPhone(false);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(box().closest("[inert]")).toBeNull();
    expect(screen.queryByRole("button", { name: "Blocks" })).toBeNull();
    expect(ids()).toBe("abc");
    setPhone(true);
    await user.click(within(await screen.findByRole("dialog", { name: "Blocks" })).getByRole("button", { name: "Back" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});
