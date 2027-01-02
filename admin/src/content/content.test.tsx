import type { Editor } from "@tiptap/core";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from "vitest";
import { allPerms, entryOf, manifestOf, meOf, siteA, siteB } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { resetUploads } from "../media/useUpload";
import { renderApp } from "../test/renderApp";
import { formatDateTime, formatTime } from "./format";
import { SaveIndicator } from "./SaveIndicator";
import { docToBlocks } from "./canvas/convert";
import { slugify } from "./draft";

const LIST = "GET /sites/1/collections/pages/entries";
const ONE = "/sites/1/collections/pages/entries/e1";

type Routes = Parameters<typeof mockApi>[0];

function signedIn(extra: Routes, perms: Partial<typeof allPerms> = {}) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifestOf(1, false, perms)),
    ...extra,
  });
}

function editorOf(el: HTMLElement) {
  return (el as HTMLElement & { editor: Editor }).editor;
}

function canvas() {
  return editorOf(screen.getByRole("textbox", { name: "Page content" }));
}

const paragraph = (text: string, id = "p0000001") => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const heading = (text: string, id = "h0000001") => ({ id, type: "heading", data: { level: 2, spans: [{ text }] } });
const hero = (title: string, id = "e0000001") => ({ id, type: "hero", data: { title } });

// The page title: the heading of the canvas (a block card may have a Title too).
async function titleField() {
  return (await screen.findByRole("textbox", { name: "Page title" })) as HTMLTextAreaElement;
}

// The ⋯ menu's "Open history", which leaves the editor.
async function openHistory(user = userEvent.setup()) {
  await user.click(screen.getByRole("button", { name: "More actions" }));
  await user.click(screen.getByRole("menuitem", { name: "Open history" }));
}

// Publish with the note popover, from the chevron of the Publish button.
async function publishWithNote(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "More publish options" }));
  await user.click(screen.getByRole("menuitem", { name: "Publish with a note…" }));
  return screen.getByRole("dialog", { name: "Publish this page" });
}

// Ctrl+S: saves now instead of waiting for the autosave delay.
function saveNow() {
  fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
}

// Block types in the canvas, in order.
function blockTypes() {
  return docToBlocks(canvas().getJSON()).map((b) => (b as { type: string }).type);
}

beforeEach(() => localStorage.clear());
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("pages list", () => {
  it("lists pages with status and address", async () => {
    const stamp = "2026-11-02T11:30:00Z";
    signedIn({
      [LIST]: () =>
        json([
          entryOf({ id: "h", slug: "home", title: "Home", status: "published", updatedAt: stamp, updatedBy: 7 }),
          entryOf({ id: "a", slug: "about", title: "About", status: "draft", updatedAt: stamp, updatedBy: 9, updatedByName: "Sam Rivera" }),
          entryOf({ id: "c", slug: "contact", title: "Contact", status: "published", changed: true, updatedAt: stamp }),
        ]),
    });
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "Home" });
    const table = screen.getByRole("table", { name: "Pages" });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(3);

    const d = new Date(stamp);
    const p = (n: number) => String(n).padStart(2, "0");
    const local = `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;

    const home = within(rows[0]!);
    expect(home.getByRole("link", { name: "Home" })).toBeTruthy();
    expect(home.getByText("/")).toBeTruthy();
    expect(home.getByText("Published")).toBeTruthy();
    expect(home.getByText(local)).toBeTruthy();
    // Who changed it is on hover of the date (List).
    expect(home.getByTitle("by you")).toBeTruthy();

    const about = within(rows[1]!);
    expect(about.getByText("/about")).toBeTruthy();
    expect(about.getByText("Draft")).toBeTruthy();
    expect(about.getByText(local)).toBeTruthy();
    expect(about.getByTitle("by Sam Rivera")).toBeTruthy();
    // Live with a newer draft.
    expect(within(rows[2]!).getByText("Changed")).toBeTruthy();
    expect(screen.getByRole("button", { name: "New page" })).toBeTruthy();
  });

  it("list columns share the width", async () => {
    const languages = [
      { locale: "en", id: "a", status: "published", changed: false, outdated: false },
      { locale: "uk", id: "a-uk", status: "draft", changed: false, outdated: false },
    ];
    let list = [entryOf({ id: "a", slug: "about", title: "About", status: "published", languages })];
    signedIn({ [LIST]: () => json(list) });
    const { unmount } = renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    const widths = () =>
      within(screen.getByRole("table", { name: "Pages" }))
        .getAllByRole("columnheader")
        .slice(1, -1) // the selection's and the row menu's columns keep their own widths
        .map((h) => [h.textContent, (h as HTMLElement).style.width]);
    // The list's grid: the title takes what is left.
    expect(widths()).toEqual([
      ["Title", ""],
      ["Status", "120px"],
      ["Languages", "96px"],
      ["Updated", "140px"],
      ["Author", "140px"],
    ]);
    unmount();
    vi.unstubAllGlobals();

    list = [entryOf({ id: "a", slug: "about", title: "About", status: "published" })];
    signedIn({ [LIST]: () => json(list) });
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    expect(widths()).toEqual([
      ["Title", ""],
      ["Status", "120px"],
      ["Updated", "140px"],
      ["Author", "140px"],
    ]);
  });

  it("updates the row from the answer after a publish, so the next call carries the new version", async () => {
    let deletedWith: string | null = null;
    const api = signedIn({
      [LIST]: () => json([entryOf({ id: "a", slug: "about", title: "About", status: "draft", version: "v1" })]),
      "POST /sites/1/collections/pages/entries/a/publish": () => json(entryOf({ id: "a", status: "published", version: "v2" })),
      "DELETE /sites/1/collections/pages/entries/a": (req) => {
        deletedWith = new URL(req.url).searchParams.get("version");
        return json({ trashId: "t1" });
      },
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "About" });

    await user.click(screen.getByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Publish" }));
    const row = screen.getByRole("link", { name: "About" }).closest("tr")!;
    await waitFor(() => expect(within(row).getByText("Published")).toBeTruthy());
    // Patched from the response: no second list request had to land first.
    expect(api.count(LIST)).toBe(1);

    await user.click(screen.getByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    // It is live now, so the move to the trash asks first.
    await user.click(within(await screen.findByRole("dialog", { name: "Move “About” to the trash?" })).getByRole("button", { name: "Move to trash" }));
    await waitFor(() => expect(api.count("DELETE /sites/1/collections/pages/entries/a")).toBe(1));
    expect(deletedWith).toBe("v2");
  });

  it("asks which languages to delete for a page in more than one language", async () => {
    const languages = [
      { locale: "en", id: "a", status: "published", changed: true, outdated: false },
      { locale: "uk", id: "a-uk", status: "draft", changed: false, outdated: false },
      { locale: "de", id: "", status: "missing", changed: false, outdated: false },
    ];
    const queries: string[] = [];
    const api = signedIn({
      [LIST]: () => json([entryOf({ id: "a", slug: "about", title: "About", status: "published", version: "v1", languages })]),
      "DELETE /sites/1/collections/pages/entries/a": (req) => {
        queries.push(new URL(req.url).search);
        return json({ trashId: `t${queries.length}` });
      },
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "About" });

    await user.click(screen.getByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    const dialog = await screen.findByRole("dialog", { name: "Move “About” to the trash?" });
    expect(within(dialog).getByText("You can restore it from the trash for 30 days — it comes back as a draft.")).toBeTruthy();
    expect(within(dialog).getByRole("radiogroup", { name: "What to move to the trash" })).toBeTruthy();
    // All languages is the default and names each existing language with its status; missing ones are left out.
    const all = within(dialog).getByRole("radio", { name: /All languages · 2/ });
    expect(all.getAttribute("aria-checked")).toBe("true");
    expect(within(all).getByText("en")).toBeTruthy();
    expect(within(all).getByText("uk")).toBeTruthy();
    expect(within(all).getByText("Changed")).toBeTruthy();
    expect(within(all).getByText("Draft")).toBeTruthy();
    expect(within(all).queryByText("de")).toBeNull();
    expect(within(dialog).getByRole("radio", { name: /Only en/ }).textContent).toContain("uk stay as they are");

    await user.click(within(dialog).getByRole("button", { name: "Move 2 languages to trash" }));
    await waitFor(() => expect(api.count("DELETE /sites/1/collections/pages/entries/a")).toBe(1));
    expect(queries[0]).toBe("?version=v1&all=true");
    expect(await screen.findByText("Moved to trash · About")).toBeTruthy();

    // One language only.
    await user.click(screen.getByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    const again = await screen.findByRole("dialog", { name: "Move “About” to the trash?" });
    await user.click(within(again).getByRole("radio", { name: /Only en/ }));
    await user.click(within(again).getByRole("button", { name: "Move en to trash" }));
    await waitFor(() => expect(api.count("DELETE /sites/1/collections/pages/entries/a")).toBe(2));
    expect(queries[1]).toBe("?version=v1");
  });

  it("shows the empty state and hides New page without permission", async () => {
    signedIn({ [LIST]: () => json([]) }, { create: false });
    renderApp("/c/pages");
    expect(await screen.findByRole("heading", { name: "No pages yet" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "New page" })).toBeNull();
  });

  it("publishes, unpublishes and deletes from the row menu", async () => {
    const api = signedIn({
      [LIST]: () => json([entryOf({ id: "a", slug: "about", title: "About", status: "draft", version: "v1" }), entryOf({ id: "h", slug: "home", title: "Home", status: "published", version: "v5" })]),
      "POST /sites/1/collections/pages/entries/a/publish": () => json(entryOf({ id: "a", title: "About", status: "published", version: "v2" })),
      "POST /sites/1/collections/pages/entries/h/unpublish": () => json(entryOf({ id: "h", slug: "home", title: "Home", status: "draft", version: "v6" })),
      "DELETE /sites/1/collections/pages/entries/a": () => json({ trashId: "t1" }),
    });
    const invalidate = vi.spyOn(QueryClient.prototype, "invalidateQueries");
    onTestFinished(() => invalidate.mockRestore());
    renderApp("/c/pages");
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "About" });

    // Home is fixed: the menu has no Delete.
    await user.click(screen.getByRole("button", { name: "Actions for Home" }));
    expect(screen.queryByRole("menuitem", { name: "Move to trash…" })).toBeNull();
    await user.click(screen.getByRole("menuitem", { name: "Unpublish" }));
    await waitFor(() => expect(api.bodies["POST /sites/1/collections/pages/entries/h/unpublish"]).toEqual([{ version: "v5" }]));

    await user.click(screen.getByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Publish" }));
    await waitFor(() => expect(api.bodies["POST /sites/1/collections/pages/entries/a/publish"]).toEqual([{ version: "v1" }]));

    await user.click(screen.getByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    const dialog = await screen.findByRole("dialog", { name: "Move “About” to the trash?" });
    await user.click(within(dialog).getByRole("button", { name: "Move to trash" }));
    await waitFor(() => expect(api.count("DELETE /sites/1/collections/pages/entries/a")).toBe(1));
    // Each one moves the library's uses and the menu's Missing alt badge.
    const refreshed = invalidate.mock.calls.filter(([f]) => JSON.stringify(f) === JSON.stringify({ queryKey: ["manifest", 1] }));
    expect(refreshed.length).toBeGreaterThanOrEqual(3);
  });
});

describe("page editor", () => {
  it("creates a page and opens it", async () => {
    const api = signedIn({
      "POST /sites/1/collections/pages/entries": () => json(entryOf({ id: "e9", slug: "about-me", title: "About me", fields: { title: "About me" } }), 201),
      "GET /sites/1/collections/pages/entries/e9": () => json(entryOf({ id: "e9", slug: "about-me", title: "About me", fields: { title: "About me" } })),
    });
    const { router } = renderApp("/c/pages/new");
    fireEvent.change(await titleField(), { target: { value: "About me" } });
    // The address follows the title until it is typed by hand.
    expect((screen.getByLabelText(/^URL/) as HTMLInputElement).value).toBe("about-me");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e9"));
    expect(api.bodies["POST /sites/1/collections/pages/entries"]).toEqual([{ slug: "about-me", fields: { title: "About me" }, blocks: [] }]);
    // The router state changes before the screen does, so the new editor is awaited: only it shows a status pill.
    expect(await screen.findByText("Draft")).toBeTruthy();
    expect((await titleField()).value).toBe("About me");
  });

  it("a new page on a prefixed site has an address that starts with the default language", async () => {
    const m = manifestOf(1, false);
    m.site.urlMode = "prefixed";
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
    });
    renderApp("/c/pages/new");
    fireEvent.change(await titleField(), { target: { value: "About me" } });
    expect((screen.getByLabelText(/^URL/) as HTMLInputElement).value).toBe("about-me");
    expect(screen.getByText("/en/")).toBeTruthy();
  });

  it("a new page starts from the theme's starter and saves its blocks", async () => {
    const m = manifestOf(1);
    (m.collections.pages as Record<string, unknown>)["starters"] = [
      { id: "landing", label: "Landing page", blocks: [{ type: "hero", data: { title: "A clear headline" } }, { type: "paragraph", data: { spans: [{ text: "Story" }] } }] },
    ];
    const api = mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
      "POST /sites/1/collections/pages/entries": () => json(entryOf({ id: "e9" }), 201),
      "GET /sites/1/collections/pages/entries/e9": () => json(entryOf({ id: "e9" })),
    });
    renderApp("/c/pages/new");
    await titleField();
    fireEvent.click(screen.getByRole("button", { name: "Start from a template" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Landing page" }));
    expect((docToBlocks(canvas().getJSON()) as { type: string }[]).map((b) => b.type)).toEqual(["hero", "paragraph"]);
    fireEvent.change(await titleField(), { target: { value: "About me" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.count("POST /sites/1/collections/pages/entries")).toBe(1));
    const sent = api.bodies["POST /sites/1/collections/pages/entries"]![0] as { blocks: { type: string }[] };
    expect(sent.blocks.map((b) => b.type)).toEqual(["hero", "paragraph"]);
  });

  it("keeps what is typed while a new page is being created", async () => {
    let answer: (r: Response) => void = () => {};
    const api = signedIn({
      "POST /sites/1/collections/pages/entries": () => new Promise<Response>((resolve) => (answer = resolve)),
      "PUT /sites/1/collections/pages/entries/e9": () => json(entryOf({ id: "e9", slug: "about-me", title: "About me!", fields: { title: "About me!" }, version: "v2" })),
      "GET /sites/1/collections/pages/entries/e9": () =>
        json(entryOf({ id: "e9", slug: "about-me", title: "About me!", fields: { title: "About me!" }, version: "v2" })),
    });
    const { router } = renderApp("/c/pages/new");
    fireEvent.change(await titleField(), { target: { value: "About me" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.count("POST /sites/1/collections/pages/entries")).toBe(1));
    // Typed while the request is out; Ctrl+S meanwhile must not create a second page.
    fireEvent.change(await titleField(), { target: { value: "About me!" } });
    saveNow();
    answer(json(entryOf({ id: "e9", slug: "about-me", title: "About me", fields: { title: "About me" }, version: "v1" }), 201));

    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e9"));
    expect(api.count("POST /sites/1/collections/pages/entries")).toBe(1);
    expect(api.bodies["PUT /sites/1/collections/pages/entries/e9"]).toEqual([
      { slug: "about-me", fields: { title: "About me!" }, blocks: [], version: "v1" },
    ]);
    expect((await titleField()).value).toBe("About me!");
  });

  it("edits title and a paragraph then saves with version", async () => {
    let version = "v1";
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("Hello")], version })),
      ["PUT " + ONE]: () => json(entryOf({ version: (version = "v2") })),
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    expect(screen.getByText("Saving…")).toBeTruthy();
    act(() => {
      canvas().chain().focus("end").insertContent("!").run();
    });
    saveNow();

    await screen.findByText(/^Saved \d\d:\d\d$/);
    expect(api.bodies["PUT " + ONE]).toEqual([
      { slug: "about", fields: { title: "About us" }, blocks: [paragraph("Hello!")], version: "v1" },
    ]);
    // The next save carries the version the server returned.
    fireEvent.change(await titleField(), { target: { value: "About them" } });
    saveNow();
    await waitFor(() => expect(api.bodies["PUT " + ONE]).toHaveLength(2));
    expect(api.bodies["PUT " + ONE]![1]).toMatchObject({ version: "v2" });
  });

  it("adds, moves and deletes blocks", async () => {
    let puts = 0;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One"), heading("Two")] })),
      ["PUT " + ONE]: () => {
        puts++;
        return json(entryOf({ version: `v${puts + 1}`, issues: puts === 1 ? [{ pointer: "/blocks/2/data/title", message: "This field is required." }] : [] }));
      },
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    expect(blockTypes()).toEqual(["paragraph", "heading"]);

    act(() => {
      canvas().commands.setTextSelection(canvas().state.doc.content.size - 1);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Heading" }));
    expect((screen.getByRole("menuitem", { name: "Move down" }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(screen.getByRole("menuitem", { name: "Move up" }));
    expect(blockTypes()).toEqual(["heading", "paragraph"]);

    // "/" at the start of a new paragraph opens the block menu.
    act(() => {
      canvas().chain().focus("end").splitBlock().insertContent("/").run();
    });
    fireEvent.click(within(screen.getByRole("listbox", { name: "Insert a block" })).getByRole("option", { name: "Hero" }));
    expect(blockTypes()).toEqual(["heading", "paragraph", "hero"]);

    act(() => {
      canvas().commands.setTextSelection(canvas().state.doc.child(0).nodeSize + 1);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Paragraph" }));
    await user.click(screen.getByRole("menuitem", { name: "Duplicate" }));
    expect(blockTypes()).toEqual(["heading", "paragraph", "paragraph", "hero"]);

    // Delete the copy: the original keeps its id.
    act(() => {
      const { doc } = canvas().state;
      canvas().commands.setTextSelection(doc.child(0).nodeSize + doc.child(1).nodeSize + 1);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Paragraph" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    expect(blockTypes()).toEqual(["heading", "paragraph", "hero"]);

    // The new hero has no title yet: the draft is still saved (autosave never loses text) and the server's issue marks it.
    saveNow();
    const heroCard = screen.getByRole("region", { name: "Hero" });
    await waitFor(() => expect(within(heroCard).getByLabelText(/^Title/).getAttribute("aria-invalid")).toBe("true"));
    expect(api.count("PUT " + ONE)).toBe(1);

    fireEvent.change(within(heroCard).getByLabelText(/^Title/), { target: { value: "Hi" } });
    saveNow();
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(2));
    expect(api.bodies["PUT " + ONE]![1]).toMatchObject({ version: "v2" });
    const sent = (api.bodies["PUT " + ONE]![1] as { blocks: { id: string }[] }).blocks;
    expect(sent.slice(0, 2)).toEqual([heading("Two"), paragraph("One")]);
    expect(sent[2]).toEqual({ id: expect.stringMatching(/^[0-9a-f]{10}$/), type: "hero", data: { title: "Hi" } });
  });

  it("keeps block ids across saves and adopts the ids the server gives", async () => {
    let version = 1;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [{ type: "paragraph", data: { spans: [{ text: "Old" }] } }] })),
      ["PUT " + ONE]: async (req) => {
        const body = (await req.json()) as { blocks: Record<string, unknown>[] };
        // The server gives a block without an id one of its own.
        const blocks = body.blocks.map((b, i) => ({ id: `srv000000${i}`, ...b }));
        return json(entryOf({ blocks, version: `v${++version}` }));
      },
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();
    await screen.findByText(/^Saved \d\d:\d\d$/);
    expect((api.bodies["PUT " + ONE]![0] as { blocks: unknown[] }).blocks).toEqual([{ type: "paragraph", data: { spans: [{ text: "Old" }] } }]);
    // Adopting the server's id is not an edit: no second save is scheduled.
    expect(screen.queryByText("Saving…")).toBeNull();

    act(() => {
      canvas().chain().focus("end").insertContent("!").splitBlock().insertContent("New").run();
    });
    saveNow();
    await waitFor(() => expect(api.bodies["PUT " + ONE]).toHaveLength(2));
    const second = (api.bodies["PUT " + ONE]![1] as { blocks: { id: string }[] }).blocks;
    expect(second[0]).toEqual({ id: "srv0000000", type: "paragraph", data: { spans: [{ text: "Old!" }] } });
    expect(second[1]!.id).toMatch(/^[0-9a-f]{10}$/);
  });

  it("keeps unknown block cards", async () => {
    const gallery = { id: "g0000001", type: "gallery", data: { images: [1, 2], caption: { nested: true } }, anchor: "pics" };
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [gallery, paragraph("After")] })),
      ["PUT " + ONE]: () => json(entryOf({ version: "v2" })),
    });
    renderApp("/c/pages/e1");
    await titleField();
    const card = screen.getByRole("region", { name: "gallery" });
    expect(within(card).getByText("Not available in this build")).toBeTruthy();
    // Locked: no form and no duplicate.
    expect(within(card).queryByRole("textbox")).toBeNull();

    fireEvent.change(await titleField(), { target: { value: "Changed title" } });
    saveNow();
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(1));
    const sent = api.bodies["PUT " + ONE]![0] as { blocks: unknown[] };
    expect(JSON.stringify(sent.blocks[0])).toBe(JSON.stringify(gallery));
    expect(sent.blocks[1]).toEqual(paragraph("After"));
  });

  it("unavailable block is locked and deletable", async () => {
    // The site switched away from the theme "shop": its pricing block stays in the page.
    const pricing = { id: "r0000001", type: "pricing", data: { plans: ["Free", "Pro"] } };
    const warning = "Block from theme Shop — not available with the current theme";
    const m = manifestOf(1);
    (m.collections.pages as Record<string, unknown>)["unavailableBlocks"] = { pricing: { theme: "shop", themeName: "Shop", label: "Pricing" } };
    const api = mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
      ["GET " + ONE]: () => json(entryOf({ blocks: [pricing, paragraph("After")], warnings: [{ pointer: "/blocks/0", message: warning }] })),
      ["PUT " + ONE]: async (req) => {
        const body = (await req.json()) as { blocks: unknown[] };
        return json(entryOf({ blocks: body.blocks, version: `v${api.count("PUT " + ONE) + 1}` }));
      },
    });
    renderApp("/c/pages/e1");
    await titleField();
    const card = screen.getByRole("region", { name: "Pricing" });
    expect(within(card).getByText(warning)).toBeTruthy();
    // Locked: no form, nothing to open.
    expect(within(card).queryByRole("textbox")).toBeNull();
    expect(within(card).queryByRole("button", { name: /Expand|Collapse/ })).toBeNull();
    // The block menu offers Delete only.
    const user = userEvent.setup();
    act(() => {
      canvas().commands.setNodeSelection(0);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Pricing" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Delete"]);
    await user.keyboard("{Escape}");

    // The checklist suggests, publishing stays possible.
    const panel = screen.getByRole("complementary", { name: "Page details" });
    fireEvent.click(within(panel).getByRole("button", { name: /^Publish checklist/ }));
    expect(within(panel).getByText("1 suggestion")).toBeTruthy();
    expect(within(panel).getByText("Ready · 1 suggestion")).toBeTruthy();
    expect(within(within(panel).getByRole("list", { name: "Publish checklist" })).getByText(`Pricing (block 1): ${warning}`)).toBeTruthy();
    expect((screen.getByRole("button", { name: "Publish" }) as HTMLButtonElement).disabled).toBe(false);

    // A save keeps the block as it is.
    fireEvent.change(await titleField(), { target: { value: "Changed title" } });
    saveNow();
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(1));
    expect(JSON.stringify((api.bodies["PUT " + ONE]![0] as { blocks: unknown[] }).blocks[0])).toBe(JSON.stringify(pricing));

    // Delete on the card removes it from the draft.
    fireEvent.click(within(screen.getByRole("region", { name: "Pricing" })).getByRole("button", { name: "Delete Pricing" }));
    expect(screen.queryByRole("region", { name: "Pricing" })).toBeNull();
    expect(blockTypes()).toEqual(["paragraph"]);
    saveNow();
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(2));
    expect((api.bodies["PUT " + ONE]![1] as { blocks: unknown[] }).blocks).toEqual([paragraph("After")]);
  });

  it("lets an editor without publish rights edit the draft of a live page", async () => {
    const api = signedIn(
      {
        ["GET " + ONE]: () => json(entryOf({ status: "published", live: { slug: "about" }, blocks: [paragraph("Live text")] })),
        ["PUT " + ONE]: () => json(entryOf({ status: "published", changed: true, version: "v2" })),
      },
      { publish: false },
    );
    renderApp("/c/pages/e1");
    expect((await titleField()).matches(":disabled")).toBe(false);
    expect(screen.getByRole("textbox", { name: "Page content" }).getAttribute("contenteditable")).toBe("true");
    expect(screen.queryByRole("button", { name: /^Publish/ })).toBeNull();
    // No Unpublish and no Delete of a live page: only the share link an editor may make.
    fireEvent.click(screen.getByRole("button", { name: "More actions" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Share preview", "Open history"]);
    fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });
    expect(screen.getByText("Published")).toBeTruthy();

    fireEvent.change(await titleField(), { target: { value: "About us" } });
    // Edited and not live yet.
    expect(screen.getByText("Changed")).toBeTruthy();
    saveNow();
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(1));
  });

  it("lets an author edit only their own page", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf({ createdBy: 99 })) }, { edit: false, publish: false });
    renderApp("/c/pages/e1");
    expect(await screen.findByText("You can only view this page.")).toBeTruthy();
    expect((await titleField()).matches(":disabled")).toBe(true);
  });

  it("saves, then publishes with a note, and unpublishes from the menu", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => json(entryOf({ version: "v2" })),
      ["POST " + ONE + "/publish"]: () => json(entryOf({ status: "published", live: { slug: "about" }, publishedVersion: 1, version: "v3" })),
      ["POST " + ONE + "/unpublish"]: () => json(entryOf({ status: "draft", version: "v4" })),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    expect(screen.getByText("Draft")).toBeTruthy();

    const popover = await publishWithNote(user);
    await user.type(within(popover).getByLabelText("Note (optional)"), "First version");
    await user.click(within(popover).getByRole("button", { name: "Publish now" }));

    await screen.findByText("Published");
    // The unsaved edit is saved first and the publish carries the version that save returned.
    expect(api.calls.filter((c) => c.startsWith("PUT") || c.startsWith("POST")).slice(0, 2)).toEqual(["PUT " + ONE, "POST " + ONE + "/publish"]);
    expect(api.bodies["POST " + ONE + "/publish"]).toEqual([{ version: "v2", note: "First version" }]);
    // Nothing differs from the live copy any more.
    const again = screen.getByRole("button", { name: "Publish changes" }) as HTMLButtonElement;
    expect(again.disabled).toBe(true);

    await user.click(screen.getByRole("button", { name: "More publish options" }));
    await user.click(screen.getByRole("menuitem", { name: "Unpublish" }));
    await screen.findByText("Draft");
    expect(api.bodies["POST " + ONE + "/unpublish"]).toEqual([{ version: "v3" }]);
  });

  it("says so when the save before a publish fails", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => problem(500, "internal"),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    const popover = await publishWithNote(user);
    await user.click(within(popover).getByRole("button", { name: "Publish now" }));
    expect(await screen.findByText("Your latest changes could not be saved, so this was not done.")).toBeTruthy();
    expect(api.count("POST " + ONE + "/publish")).toBe(0);
  });

  it("keeps a note of at most 200 characters", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf()) });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    const popover = await publishWithNote(user);
    fireEvent.change(within(popover).getByLabelText("Note (optional)"), { target: { value: "x".repeat(201) } });
    expect((within(popover).getByRole("button", { name: "Publish now" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(within(popover).getByLabelText("Note (optional)"), { target: { value: "x".repeat(200) } });
    expect((within(popover).getByRole("button", { name: "Publish now" }) as HTMLButtonElement).disabled).toBe(false);
      // Characters as the counter and the server count them: 200 emoji fit.
    fireEvent.change(within(popover).getByLabelText("Note (optional)"), { target: { value: "😀".repeat(200) } });
    expect(within(popover).getByText("200 / 200")).toBeTruthy();
    expect((within(popover).getByRole("button", { name: "Publish now" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("discards changes after a confirmation and shows the live copy", async () => {
    let discarded = false;
    const api = signedIn({
      ["GET " + ONE]: () =>
        json(discarded ? entryOf({ status: "published", live: { slug: "about" }, title: "Live title", fields: { title: "Live title" }, version: "v6" }) : entryOf({ status: "published", changed: true, live: { slug: "about" }, title: "Draft title", fields: { title: "Draft title" }, version: "v5" })),
      ["POST " + ONE + "/discard"]: () => {
        discarded = true;
        return json(entryOf({ status: "published", live: { slug: "about" }, title: "Live title", fields: { title: "Live title" }, version: "v6" }));
      },
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    expect(screen.getByText("Changed")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Discard changes" }));
    const dialog = await screen.findByRole("dialog", { name: "Discard changes?" });
    await user.click(within(dialog).getByRole("button", { name: "Discard changes" }));

    await waitFor(() => expect((screen.getByRole("textbox", { name: "Page title" }) as HTMLTextAreaElement).value).toBe("Live title"));
    expect(api.bodies["POST " + ONE + "/discard"]).toEqual([{ version: "v5" }]);
    expect(screen.queryByText("Changed")).toBeNull();
  });

  it("deletes a page from the menu and returns to the list", async () => {
    let version: string | null = null;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ version: "v4" })),
      ["DELETE " + ONE]: (req) => {
        version = new URL(req.url).searchParams.get("version");
        return json({ trashId: "t1" });
      },
      [LIST]: () => json([]),
    });
    const { router } = renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    await user.click(screen.getByRole("button", { name: "More actions" }));
    // A draft in one language goes at once: no dialog, a toast with Undo instead.
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.count("DELETE " + ONE)).toBe(1);
    expect(version).toBe("v4");
    expect(await screen.findByText("Moved to trash · About")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Undo" })).toBeTruthy();
  });

  it("offers no Undo when a live page went to the trash", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ status: "published", version: "v4" })),
      ["DELETE " + ONE]: () => json({ trashId: "t1" }),
      [LIST]: () => json([]),
    });
    const { router } = renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Move “About” to the trash?" })).getByRole("button", { name: "Move to trash" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
    expect(await screen.findByText("Moved to trash · About")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Undo" })).toBeNull();
  });

  it("undo after leaving the editor restores", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ version: "v4" })),
      ["DELETE " + ONE]: () => json({ trashId: "t9" }),
      "POST /sites/1/trash/restore": () => json({ results: [{ trashId: "t9", ok: true }] }),
      [LIST]: () => json([]),
    });
    const { router } = renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));

    await user.click(await screen.findByRole("button", { name: "Undo" }));
    await waitFor(() => expect(api.bodies["POST /sites/1/trash/restore"]).toEqual([{ items: [{ type: "pages", trashId: "t9" }] }]));
    expect(await screen.findByText("Restored “About” as a draft")).toBeTruthy();
  });

  it("deletes a draft in one language from the list at once and undoes it with the returned trash id", async () => {
    const api = signedIn({
      [LIST]: () => json([entryOf({ id: "a", slug: "about", title: "About", status: "draft", version: "v1" })]),
      "DELETE /sites/1/collections/pages/entries/a": () => json({ trashId: "t5" }),
      "POST /sites/1/trash/restore": () => json({ results: [{ trashId: "t5", ok: true }] }),
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "About" });
    await user.click(screen.getByRole("button", { name: "Actions for About" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    expect(await screen.findByText("Moved to trash · About")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.count("DELETE /sites/1/collections/pages/entries/a")).toBe(1);

    await user.click(screen.getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(api.bodies["POST /sites/1/trash/restore"]).toEqual([{ items: [{ type: "pages", trashId: "t5" }] }]));
  });

  it("says when an undo cannot restore and points to the trash", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ version: "v4" })),
      ["DELETE " + ONE]: () => json({ trashId: "t9" }),
      "POST /sites/1/trash/restore": () => json({ results: [{ trashId: "t9", ok: false, code: "conflict", taken: [] }] }),
      [LIST]: () => json([]),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    await user.click(await screen.findByRole("button", { name: "Undo" }));
    expect(await screen.findByText("“About” could not be restored. Open the trash to restore it.")).toBeTruthy();
  });

  it("deletes every language of the page from the editor", async () => {
    const languages = [
      { locale: "en", id: "e1", status: "draft", changed: false, outdated: false },
      { locale: "uk", id: "e1-uk", status: "draft", changed: false, outdated: false },
    ];
    let query = "";
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ version: "v4", languages })),
      ["DELETE " + ONE]: (req) => {
        query = new URL(req.url).search;
        return json({ trashId: "t1" });
      },
      [LIST]: () => json([]),
    });
    const { router } = renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    const dialog = await screen.findByRole("dialog", { name: "Move “About” to the trash?" });
    await user.click(within(dialog).getByRole("button", { name: "Move 2 languages to trash" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
    expect(api.count("DELETE " + ONE)).toBe(1);
    expect(query).toBe("?version=v4&all=true");
  });

  it("lists a 422 that points into a locked block", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [{ type: "mystery", data: { x: 1 } }, hero("Hi")] })),
      ["PUT " + ONE]: () => problem(422, "invalid_entry", { errors: [{ location: "/blocks/0/data/x", message: "x is not allowed" }] }),
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();

    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("x is not allowed")).toBeTruthy();
    expect(screen.queryByText(/The page was not saved/)).toBeNull();
  });

  it("lists a 422 on a property that no field renders", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [hero("Hi")] })),
      ["PUT " + ONE]: () => problem(422, "invalid_entry", { errors: [{ location: "/blocks/0/data/ghost", message: "ghost is not a property" }] }),
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();
    expect(within(await screen.findByRole("alert")).getByText("ghost is not a property")).toBeTruthy();
  });

  it("422 marks /blocks/1/data/title", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One"), hero("Taken")] })),
      ["PUT " + ONE]: () =>
        problem(422, "invalid_entry", { errors: [{ location: "/blocks/1/data/title", message: "Title is taken" }] }),
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();

    const card = await screen.findByRole("region", { name: "Hero" });
    await waitFor(() => expect(within(card).getByLabelText(/^Title/).getAttribute("aria-invalid")).toBe("true"));
    expect(within(card).getByText("Title is taken")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull(); // shown beside its field, not repeated in the alert
    // Fixing the field clears its mark.
    fireEvent.change(within(card).getByLabelText(/^Title/), { target: { value: "Free" } });
    expect(within(card).queryByText("Title is taken")).toBeNull();
  });

  it("home slug cannot be edited", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf({ slug: "home", title: "Home", fields: { title: "Home" } })) });
    renderApp("/c/pages/e1");
    await titleField();
    const slug = screen.getByLabelText(/^URL/) as HTMLInputElement;
    expect(slug.disabled).toBe(true);
    expect(slug.value).toBe("home");
    expect(screen.getByText("This address cannot be changed.")).toBeTruthy();
  });

  it("locks the address of a live page until Unlock and tells where the old one goes", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf({ status: "published", live: { slug: "about" }, publishedVersion: 7, lastPublishedAt: "2026-11-01T18:22:00Z" })) });
    renderApp("/c/pages/e1");
    await titleField();
    const address = screen.getByLabelText(/^URL/) as HTMLInputElement;
    expect(address.readOnly).toBe(true);
    expect(screen.queryByText("The old address will redirect here after you publish")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Unlock" }));
    expect(address.readOnly).toBe(false);
    fireEvent.change(address, { target: { value: "about-us" } });
    expect(screen.getByText("The old address will redirect here after you publish")).toBeTruthy();
    // The panel's history line and link.
    expect(screen.getByText(/^v7 · \d{4}-\d\d-\d\d \d\d:\d\d$/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /^History/ }));
    expect(screen.getByRole("link", { name: "Open history" }).getAttribute("href")).toBe("/c/pages/e1/history");
  });

  it("leaves the address of a draft open", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf()) });
    renderApp("/c/pages/e1");
    await titleField();
    const address = screen.getByLabelText(/^URL/) as HTMLInputElement;
    expect(address.readOnly).toBe(false);
    fireEvent.change(address, { target: { value: "about-us" } });
    expect(screen.queryByText("The old address will redirect here after you publish")).toBeNull();
    expect(screen.getByText("Not published yet")).toBeTruthy();
  });

  it("shows 422 errors without a field", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One"), hero("Hi")] })),
      ["PUT " + ONE]: () =>
        problem(422, "invalid_entry", {
          errors: [
            { location: "/fields/title", message: "Title is taken" },
            { location: "/blocks/0/data/spans/0/href", message: "Bad link" },
            { location: "/blocks/1/data/ghost", message: "ghost is not a property" },
            { location: "/blocks", message: "Too many blocks" },
          ],
        }),
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();

    // One field is marked, and the three messages no field shows are listed anyway.
    const alert = await screen.findByRole("alert");
    await waitFor(async () => expect((await titleField()).getAttribute("aria-invalid")).toBe("true"));
    expect(within(alert).getByText("Bad link")).toBeTruthy();
    expect(within(alert).getByText("Paragraph (block 1):")).toBeTruthy();
    expect(within(alert).getByText("ghost is not a property")).toBeTruthy();
    expect(within(alert).getByText("Too many blocks")).toBeTruthy();
    expect(within(alert).queryByText("Title is taken")).toBeNull();
  });

  it("names an unavailable block by its label in errors without a field", async () => {
    const pricing = { id: "r0000001", type: "pricing", data: { plans: ["Free"] } };
    const m = manifestOf(1);
    (m.collections.pages as Record<string, unknown>)["unavailableBlocks"] = { pricing: { theme: "shop", themeName: "Shop", label: "Pricing" } };
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
      ["GET " + ONE]: () => json(entryOf({ blocks: [pricing] })),
      ["PUT " + ONE]: () => problem(422, "invalid_entry", { errors: [{ location: "/blocks/0/data/plans", message: "Too few plans" }] }),
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("Pricing (block 1):")).toBeTruthy();
  });

  it("keeps the slug error after moving a block", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One"), heading("Two")] })),
      ["PUT " + ONE]: () => problem(422, "invalid_entry", { errors: [{ location: "/slug", message: "This address is taken" }] }),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();
    expect(await screen.findByText("This address is taken")).toBeTruthy();

    act(() => {
      canvas().commands.setTextSelection(canvas().state.doc.content.size - 1);
    });
    await user.click(screen.getByRole("button", { name: "Actions for Heading" }));
    await user.click(screen.getByRole("menuitem", { name: "Move up" }));
    expect(blockTypes()).toEqual(["heading", "paragraph"]);
    expect(screen.getByText("This address is taken")).toBeTruthy();
    expect((screen.getByLabelText(/^URL/) as HTMLInputElement).getAttribute("aria-invalid")).toBe("true");
  });

  const HOME_HINT = "Use “home” for the site's home page (/).";

  it("says which address is the home page, and shows it at the root", async () => {
    signedIn({});
    renderApp("/c/pages/new");
    await titleField();
    expect(screen.getByText(HOME_HINT)).toBeTruthy();
    fireEvent.change(screen.getByLabelText(/^URL/), { target: { value: "home" } });
    expect(screen.queryByText(/\/home$/)).toBeNull();
  });

  it("names home when the address of a new page is empty", async () => {
    signedIn({});
    renderApp("/c/pages/new");
    fireEvent.change(await titleField(), { target: { value: "Start" } });
    fireEvent.change(screen.getByLabelText(/^URL/), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Enter an address, or “home” for the site's home page.")).toBeTruthy();
    expect(screen.queryByText(HOME_HINT)).toBeNull();
  });

  it("says that the site has a home page when home is taken", async () => {
    signedIn({ "POST /sites/1/collections/pages/entries": () => problem(422, "invalid_entry", { errors: [{ location: "/slug", message: "address taken" }] }) });
    renderApp("/c/pages/new");
    fireEvent.change(await titleField(), { target: { value: "Start" } });
    fireEvent.change(screen.getByLabelText(/^URL/), { target: { value: "home" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("This site already has a home page in this language.")).toBeTruthy();
    expect(screen.queryByText("address taken")).toBeNull();
  });

  it("has no home hint on a live page or in a type without a home page", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf({ status: "published", live: { slug: "about" } })) });
    const first = renderApp("/c/pages/e1");
    await titleField();
    expect(screen.queryByText(HOME_HINT)).toBeNull();
    first.unmount();

    const m = manifestOf(1);
    m.collections.pages.fixedSlugs = [];
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
    });
    renderApp("/c/pages/new");
    await titleField();
    expect(screen.queryByText(HOME_HINT)).toBeNull();
  });

  it("asks before leaving with unsaved changes", async () => {
    // The save tried on leaving fails, so the edits would be lost.
    signedIn({ ["GET " + ONE]: () => json(entryOf()), [LIST]: () => json([entryOf()]), ["PUT " + ONE]: () => problem(500, "internal") });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    fireEvent.change(await titleField(), { target: { value: "About us" } });

    // The browser's own prompt for closing the tab.
    const unload = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(unload);
    expect(unload.defaultPrevented).toBe(true);

    await user.click(within(screen.getByRole("navigation", { name: "Sections" })).getByRole("link", { name: "Content" }));
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect((await titleField()).value).toBe("About us");

    await user.click(within(screen.getByRole("navigation", { name: "Sections" })).getByRole("link", { name: "Content" }));
    const again = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(again).getByRole("button", { name: "Leave" }));
    expect(await screen.findByRole("table", { name: "Pages" })).toBeTruthy();
  });

  it("leaves freely when nothing changed", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf()), [LIST]: () => json([entryOf()]) });
    renderApp("/c/pages/e1");
    await titleField();
    const unload = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(unload);
    expect(unload.defaultPrevented).toBe(false);
    await userEvent.setup().click(within(screen.getByRole("navigation", { name: "Sections" })).getByRole("link", { name: "Content" }));
    expect(await screen.findByRole("table", { name: "Pages" })).toBeTruthy();
  });
});

describe("autosave", () => {
  const putKey = "PUT " + ONE;

  // An alt filled in the editor moves the library's Missing alt numbers and the menu's badge.
  it("a saved alt text refreshes the library and the badge", async () => {
    const cover = {
      type: "object",
      title: "Cover",
      "x-openholm-widget": "media",
      "x-openholm-media": { types: ["image"] },
      properties: { id: { type: "string" }, alt: { type: "string" } },
    };
    const manifest = manifestOf(1);
    const fields = manifest.collections.pages.fields as { properties: Record<string, unknown> };
    manifest.collections.pages.fields = { ...fields, properties: { ...fields.properties, cover } } as never;
    const file = { pid: "aaaaaaaaaaa1", kind: "image", mime: "image/png", name: "rack.png", url: "/_media/aaaaaaaaaaa1/rack.png", size: 1024, width: 800,
      height: 600, pages: 0, color: "", focal: { x: 0.5, y: 0.5 }, hidden: false, trashed: false, text: {}, uses: 1, missingAlt: ["en"], folder: 0, tags: [],
      createdBy: 7, createdByName: "Alex Doe", createdAt: "2026-11-01T10:00:00Z", updatedAt: "2026-11-01T10:00:00Z" };
    const api = signedIn({
      "GET /sites/1/manifest": () => json(manifest),
      "GET /sites/1/media/aaaaaaaaaaa1": () => json(file),
      ["GET " + ONE]: () => json(entryOf({ fields: { title: "About", cover: { id: "aaaaaaaaaaa1", alt: "" } } })),
      [putKey]: () => json(entryOf({ version: "v2" })),
    });
    const invalidate = vi.spyOn(QueryClient.prototype, "invalidateQueries");
    onTestFinished(() => invalidate.mockRestore());
    renderApp("/c/pages/e1");
    // A save that leaves every alt as it was does not touch the library.
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();
    await waitFor(() => expect(api.count(putKey)).toBe(1));
    await screen.findByText(/^Saved \d\d:\d\d$/);
    expect(invalidate).not.toHaveBeenCalledWith({ queryKey: ["manifest", 1] });

    fireEvent.change(await screen.findByLabelText("Alt text · en"), { target: { value: "A server rack" } });
    saveNow();
    await waitFor(() => expect(api.count(putKey)).toBe(2));
    expect(api.bodies[putKey]![1]).toMatchObject({ fields: { cover: { id: "aaaaaaaaaaa1", alt: "A server rack" } } });
    await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: ["manifest", 1] }));
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["media", 1] });

    // Typing on in a filled alt moves no number: each autosave does not refetch every media query.
    invalidate.mockClear();
    fireEvent.change(await screen.findByLabelText("Alt text · en"), { target: { value: "A server rack, front" } });
    saveNow();
    await waitFor(() => expect(api.count(putKey)).toBe(3));
    await screen.findByText(/^Saved \d\d:\d\d$/);
    expect(invalidate).not.toHaveBeenCalledWith({ queryKey: ["media", 1] });
  });

  it("autosaves 1.5 s after typing stops", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      [putKey]: () => json(entryOf({ version: "v2" })),
    });
    renderApp("/c/pages/e1");
    const title = await titleField();
    vi.useFakeTimers({ shouldAdvanceTime: true });

    fireEvent.change(title, { target: { value: "A" } });
    expect(screen.getByText("Saving…")).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    // Typing on restarts the wait.
    fireEvent.change(title, { target: { value: "AB" } });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1400);
    });
    expect(api.count(putKey)).toBe(0);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    await waitFor(() => expect(api.count(putKey)).toBe(1));
    expect(api.bodies[putKey]![0]).toMatchObject({ fields: { title: "AB" }, version: "v1" });
    expect(await screen.findByText(/^Saved \d\d:\d\d$/)).toBeTruthy();
  });

  it("serializes saves and sends the newest version", async () => {
    let release: (r: Response) => void = () => {};
    let puts = 0;
    let inFlight = 0;
    let overlap = false;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      [putKey]: async () => {
        puts++;
        inFlight++;
        if (inFlight > 1) overlap = true;
        try {
          if (puts === 1) return await new Promise<Response>((resolve) => (release = resolve));
          return json(entryOf({ version: "v3" }));
        } finally {
          inFlight--;
        }
      },
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "A" } });
    saveNow();
    await waitFor(() => expect(api.count(putKey)).toBe(1));

    // Edits while the first request is out wait for it, even when saved on demand.
    fireEvent.change(await titleField(), { target: { value: "AB" } });
    saveNow();
    await act(async () => {});
    expect(api.count(putKey)).toBe(1);

    release(json(entryOf({ version: "v2" })));
    await waitFor(() => expect(api.count(putKey)).toBe(2));
    expect(api.bodies[putKey]![0]).toMatchObject({ fields: { title: "A" }, version: "v1" });
    expect(api.bodies[putKey]![1]).toMatchObject({ fields: { title: "AB" }, version: "v2" });
    expect(overlap).toBe(false);
    expect(await screen.findByText(/^Saved \d\d:\d\d$/)).toBeTruthy();
  });

  describe("conflicts", () => {
    const at = "2026-11-02T12:04:00Z";
    function conflictApi() {
      let version = "v1";
      let title = "About";
      let puts = 0;
      const api = signedIn({
        ["GET " + ONE]: () => json(entryOf({ version, title, fields: { title } })),
        [putKey]: () => {
          puts++;
          if (puts > 1) return json(entryOf({ version: "v6" }));
          title = "Their edit";
          version = "v4";
          return problem(409, "conflict", { updatedByName: "Sam Rivera", updatedAt: at });
        },
      });
      return {
        api,
        theirs(next: { version: string; title: string }) {
          version = next.version;
          title = next.title;
        },
      };
    }

    it("conflict banner reload drops my edits", async () => {
      const { api, theirs } = conflictApi();
      renderApp("/c/pages/e1");
      fireEvent.change(await titleField(), { target: { value: "My edit" } });
      saveNow();

      expect(await screen.findByText(`Sam Rivera changed this page at ${formatTime(new Date(at))}`)).toBeTruthy();
      // Autosave has stopped: more typing and Ctrl+S send nothing.
      fireEvent.change(await titleField(), { target: { value: "My edit 2" } });
      saveNow();
      await act(async () => {});
      expect(api.count("PUT " + ONE)).toBe(1);

      theirs({ version: "v5", title: "Their edit" });
      fireEvent.click(screen.getByRole("button", { name: "Reload" }));
      await waitFor(() => expect((screen.getByRole("textbox", { name: "Page title" }) as HTMLTextAreaElement).value).toBe("Their edit"));
      expect(api.count("GET " + ONE)).toBe(3);
      expect(screen.queryByText(/changed this page/)).toBeNull();
      expect(screen.queryByText("Saving…")).toBeNull();
    });

    it("conflict banner keep mine sends my draft with the fetched version", async () => {
      const { api, theirs } = conflictApi();
      renderApp("/c/pages/e1");
      fireEvent.change(await titleField(), { target: { value: "My edit" } });
      saveNow();
      await screen.findByText(/Sam Rivera changed this page at/);

      theirs({ version: "v5", title: "Their edit" });
      fireEvent.click(screen.getByRole("button", { name: "Keep mine" }));
      await waitFor(() => expect(api.count("PUT " + ONE)).toBe(2));
      expect(api.bodies["PUT " + ONE]![1]).toMatchObject({ fields: { title: "My edit" }, version: "v5" });
      await screen.findByText(/^Saved \d\d:\d\d$/);
      expect(screen.queryByText(/changed this page/)).toBeNull();
      // No remount: the editor still shows what I typed.
      expect((screen.getByRole("textbox", { name: "Page title" }) as HTMLTextAreaElement).value).toBe("My edit");
    });

    it("keeps the banner and the edits when the reload fails", async () => {
      let fail = false;
      const api = signedIn({
        ["GET " + ONE]: () => (fail ? problem(403, "forbidden") : json(entryOf())),
        ["PUT " + ONE]: () => problem(409, "conflict"),
      });
      renderApp("/c/pages/e1");
      fireEvent.change(await titleField(), { target: { value: "My edit" } });
      saveNow();
      // The server named nobody.
      await screen.findByText("Someone changed this page");
      fail = true;
      fireEvent.click(screen.getByRole("button", { name: "Reload" }));
      await screen.findByText("Could not reload the page. Check your connection and try again.");
      expect(api.count("GET " + ONE)).toBe(3);
      expect(screen.getByText("Someone changed this page")).toBeTruthy();
      expect((screen.getByRole("textbox", { name: "Page title" }) as HTMLTextAreaElement).value).toBe("My edit");
    });
  });

  describe("a publish elsewhere under an open editor", () => {
    // The server as the scheduler leaves it: the draft as it was, live, at the next version.
    function server(move: (e: Record<string, unknown>) => Record<string, unknown>) {
      let e: Record<string, unknown> = entryOf();
      let n = 1;
      const conflict = () => problem(409, "conflict", { updatedByName: "Alex Doe", updatedAt: "2026-11-02T12:04:00Z" });
      const write = (next: (body: Record<string, unknown>) => Record<string, unknown>) => async (req: Request) => {
        const body = (await req.json()) as Record<string, unknown>;
        if (body["version"] !== e["version"]) return conflict();
        e = { ...e, ...next(body), version: `v${++n}` };
        return json(e);
      };
      const api = signedIn({
        ["GET " + ONE]: () => json(e),
        ["PUT " + ONE]: write((b) => ({ fields: b["fields"], title: (b["fields"] as { title: string }).title, changed: true })),
        ["POST " + ONE + "/publish"]: write(() => ({ status: "published", changed: false, publishedVersion: 1 })),
        ["POST " + ONE + "/unpublish"]: write(() => ({ status: "draft", changed: false })),
        ["POST " + ONE + "/discard"]: write(() => ({})),
      });
      return { api, elsewhere: () => void (e = { ...e, ...move(e), version: `v${++n}` }) };
    }
    const published = () => ({ status: "published", changed: false, publishedVersion: 1, live: { slug: "about" } });

    it("is no conflict: the save goes out again with the new version", async () => {
      const { api, elsewhere } = server(published);
      renderApp("/c/pages/e1");
      await titleField();
      elsewhere();
      fireEvent.change(await titleField(), { target: { value: "About us" } });
      saveNow();
      await screen.findByText(/^Saved \d\d:\d\d$/);
      expect(api.bodies["PUT " + ONE]!.map((b) => (b as { version: string }).version)).toEqual(["v1", "v2"]);
      expect(api.bodies["PUT " + ONE]![1]).toMatchObject({ fields: { title: "About us" } });
      expect(screen.queryByText(/changed this page/)).toBeNull();
      expect((await titleField()).value).toBe("About us");
      expect(screen.getByText("Changed")).toBeTruthy();
    });

    it("is no conflict for Publish, which finds its work done", async () => {
      const { api, elsewhere } = server(published);
      renderApp("/c/pages/e1");
      await titleField();
      elsewhere();
      fireEvent.click(screen.getByRole("button", { name: "Publish" }));
      expect(await screen.findByText("Published")).toBeTruthy();
      expect(api.count("POST " + ONE + "/publish")).toBe(1);
      expect(screen.queryByText(/changed this page/)).toBeNull();
    });

    it("another draft is a conflict at once, and nothing is sent over it", async () => {
      const { api, elsewhere } = server(() => ({ title: "Theirs", fields: { title: "Theirs" } }));
      renderApp("/c/pages/e1");
      await titleField();
      elsewhere();
      fireEvent.change(await titleField(), { target: { value: "About us" } });
      saveNow();
      expect(await screen.findByText(/^Alex Doe changed this page at/)).toBeTruthy();
      expect(api.count("PUT " + ONE)).toBe(1);
      expect((await titleField()).value).toBe("About us");
    });
  });

  it("keep mine after a conflict on publish sends my draft over theirs", async () => {
    let theirs = false;
    const api = signedIn({
      ["GET " + ONE]: () => json(theirs ? entryOf({ version: "v5", title: "Their edit", fields: { title: "Their edit" } }) : entryOf()),
      ["PUT " + ONE]: () => json(entryOf({ version: "v6" })),
      ["POST " + ONE + "/publish"]: () => problem(409, "conflict", { updatedByName: "Sam Rivera", updatedAt: "2026-11-02T12:04:00Z" }),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    fireEvent.change(await titleField(), { target: { value: "My edit" } });
    saveNow();
    await screen.findByText(/^Saved \d\d:\d\d$/);
    expect(api.count("PUT " + ONE)).toBe(1);

    // Everything of mine is saved, so only the new server draft makes the editor send again.
    await user.click(within(await publishWithNote(user)).getByRole("button", { name: "Publish now" }));
    await screen.findByText(/Sam Rivera changed this page at/);

    theirs = true;
    fireEvent.click(screen.getByRole("button", { name: "Keep mine" }));
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(2));
    expect(api.bodies["PUT " + ONE]![1]).toMatchObject({ fields: { title: "My edit" }, version: "v5" });
    await waitFor(() => expect(screen.queryByText(/changed this page/)).toBeNull());
  });

  it("offline then online retries", async () => {
    let offline = true;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => {
        if (offline) throw new TypeError("Failed to fetch");
        return json(entryOf({ version: "v2" }));
      },
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();
    expect(await screen.findByText("Offline — changes kept")).toBeTruthy();
    expect(api.count("PUT " + ONE)).toBe(1);

    // Typing on while offline does not pretend to save.
    fireEvent.change(await titleField(), { target: { value: "About us!" } });
    expect(screen.getByText("Offline — changes kept")).toBeTruthy();
    expect(screen.queryByText("Saving…")).toBeNull();

    offline = false;
    window.dispatchEvent(new Event("online"));
    // The edit's own wait (1.5 s) is still running, so "Saved" shows once it ends with nothing left to send.
    await screen.findByText(/^Saved \d\d:\d\d$/, undefined, { timeout: 3000 });
    expect(api.count("PUT " + ONE)).toBe(2);
    expect(api.bodies["PUT " + ONE]![1]).toMatchObject({ fields: { title: "About us!" }, version: "v1" });
  });

  it("retries on its own after a network error while the browser says it is online", async () => {
    let failures = 1;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => {
        if (failures-- > 0) throw new TypeError("Failed to fetch");
        return json(entryOf({ version: "v2" }));
      },
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    vi.useFakeTimers({ shouldAdvanceTime: true });
    saveNow();
    await screen.findByText(/^Offline — changes kept/);
    // No "online" event will come, so Retry is offered and a backoff timer runs.
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
    expect(api.count("PUT " + ONE)).toBe(1);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });
    await screen.findByText(/^Saved \d\d:\d\d$/);
    expect(api.count("PUT " + ONE)).toBe(2);
  });

  it("retries with the Retry button when offline", async () => {
    let failures = 6;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => {
        if (failures-- > 0) throw new TypeError("Failed to fetch");
        return json(entryOf({ version: "v2" }));
      },
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();
    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(2));
  });

  it("schedules pending edits again when a discard fails", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ status: "published", changed: true, live: { slug: "about" } })),
      ["POST " + ONE + "/discard"]: () => problem(500, "internal"),
      ["PUT " + ONE]: () => json(entryOf({ status: "published", changed: true, version: "v2" })),
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    vi.useFakeTimers({ shouldAdvanceTime: true });
    fireEvent.click(screen.getByRole("button", { name: "More actions" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Discard changes" }));
    const dialog = await screen.findByRole("dialog", { name: "Discard changes?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Discard changes" }));
    await screen.findByText("The page was not saved. Check your connection and try again.");
    expect(api.count("PUT " + ONE)).toBe(0);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1600);
    });
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(1));
    expect(api.bodies["PUT " + ONE]![0]).toMatchObject({ fields: { title: "About us" } });
  });

  it("does not flash Saving or stamp a time when there is nothing to send", async () => {
    const api = signedIn({ ["GET " + ONE]: () => json(entryOf()) });
    renderApp("/c/pages/e1");
    await titleField();
    saveNow();
    await act(async () => {});
    expect(api.count("PUT " + ONE)).toBe(0);
    expect(screen.queryByText("Saving…")).toBeNull();
    expect(screen.queryByText(/Saved/)).toBeNull();
  });

  it("shows a retry button after a failed save", async () => {
    let broken = true;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => (broken ? problem(500, "internal") : json(entryOf({ version: "v2" }))),
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    saveNow();
    const retry = await screen.findByRole("button", { name: "Couldn't save · Retry" });
    broken = false;
    fireEvent.click(retry);
    await screen.findByText(/^Saved \d\d:\d\d$/);
    expect(api.count("PUT " + ONE)).toBe(2);
  });

  it("publish disabled while issues", async () => {
    const api = signedIn({
      ["GET " + ONE]: () =>
        json(
          entryOf({
            issues: [
              { pointer: "/fields/title", message: "Too short" },
              { pointer: "/blocks/0/data/title", message: "Required" },
            ],
          }),
        ),
      ["PUT " + ONE]: () => json(entryOf({ version: "v2", issues: [] })),
    });
    renderApp("/c/pages/e1");
    await titleField();
    expect((screen.getByRole("button", { name: "Publish" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText("2 problems")).toBeTruthy();

    fireEvent.change(await titleField(), { target: { value: "A proper title" } });
    saveNow();
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(1));
    await waitFor(() => expect((screen.getByRole("button", { name: "Publish" }) as HTMLButtonElement).disabled).toBe(false));
    expect(screen.queryByText("2 problems")).toBeNull();
  });

  it("leave guard only while unsaved", async () => {
    let broken = false;
    signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => (broken ? problem(500, "internal") : json(entryOf({ version: "v2" }))),
    });
    renderApp("/c/pages/e1");
    const prompted = () => {
      const unload = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(unload);
      return unload.defaultPrevented;
    };
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    // A save is pending.
    expect(prompted()).toBe(true);
    saveNow();
    await screen.findByText(/^Saved \d\d:\d\d$/);
    expect(prompted()).toBe(false);

    // A failed save keeps the guard.
    broken = true;
    fireEvent.change(await titleField(), { target: { value: "About them" } });
    saveNow();
    await screen.findByRole("button", { name: "Couldn't save · Retry" });
    expect(prompted()).toBe(true);
  });

  it("saves and leaves without asking when only a save is waiting", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      [putKey]: () => json(entryOf({ version: "v2" })),
      ["GET " + ONE + "/history"]: () => json([]),
    });
    const { router } = renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    expect(screen.getByText("Saving…")).toBeTruthy();

    await openHistory();
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e1/history"));
    expect(api.bodies[putKey]).toEqual([expect.objectContaining({ fields: { title: "About us" }, version: "v1" })]);
    expect(screen.queryByRole("dialog", { name: "Leave without saving?" })).toBeNull();
  });

  it("sends an edit typed while the save on leaving is out before it leaves", async () => {
    let release: () => void = () => {};
    let n = 0;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      [putKey]: () => {
        if (++n > 1) return json(entryOf({ version: "v3" }));
        return new Promise<Response>((resolve) => {
          release = () => resolve(json(entryOf({ version: "v2" })));
        });
      },
      ["GET " + ONE + "/history"]: () => json([]),
    });
    const { router } = renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    await openHistory();
    await waitFor(() => expect(api.count(putKey)).toBe(1));

    fireEvent.change(await titleField(), { target: { value: "About us too" } });
    await act(async () => release());
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e1/history"));
    expect(api.bodies[putKey]).toEqual([
      expect.objectContaining({ fields: { title: "About us" }, version: "v1" }),
      expect.objectContaining({ fields: { title: "About us too" }, version: "v2" }),
    ]);
  });

  it("still asks before leaving when the save cannot go out", async () => {
    let offline = true;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      [putKey]: () => {
        if (offline) throw new TypeError("Failed to fetch");
        return problem(500, "internal");
      },
    });
    const { router } = renderApp("/c/pages/e1");
    const user = userEvent.setup();
    fireEvent.change(await titleField(), { target: { value: "About us" } });

    // Offline: the save on leaving fails, so the editor asks.
    await openHistory(user);
    let dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    expect(api.count(putKey)).toBe(1);
    await user.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect(screen.getByText("Offline — changes kept")).toBeTruthy();
    expect(router.state.location.pathname).toBe("/c/pages/e1");

    // Failed: asks at once, without another save.
    offline = false;
    saveNow();
    await screen.findByRole("button", { name: "Couldn't save · Retry" });
    const sent = api.count(putKey);
    await openHistory(user);
    dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    expect(api.count(putKey)).toBe(sent);
    await user.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect((await titleField()).value).toBe("About us");
  });
});

describe("editor layout in Edit and Split", () => {
  it("title and description edit in the canvas", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ status: "published", live: { slug: "about" }, fields: { title: "About", description: "Old lead" } })),
      ["PUT " + ONE]: () => json(entryOf({ version: "v2" })),
    });
    renderApp("/c/pages/e1");
    const title = await titleField();
    // The title is the canvas heading, the description the lead under it; neither is in the panel.
    expect(screen.getByRole("heading", { level: 1 }).contains(title)).toBe(true);
    const lead = screen.getByRole("textbox", { name: "Page description" }) as HTMLTextAreaElement;
    expect(lead.value).toBe("Old lead");
    const panel = screen.getByRole("complementary", { name: "Page details" });
    expect(within(panel).queryByRole("textbox", { name: /title|description/i })).toBeNull();
    // The meta line: kind, host and address, locked while live.
    expect(screen.getByText("site.test/about")).toBeTruthy();
    expect(screen.getByRole("img", { name: "Locked after publishing." })).toBeTruthy();

    // One line: Enter does not break the title.
    fireEvent.keyDown(title, { key: "Enter" });
    fireEvent.change(title, { target: { value: "About us" } });
    fireEvent.change(lead, { target: { value: "New lead" } });
    saveNow();
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(1));
    expect(api.bodies["PUT " + ONE]![0]).toMatchObject({ fields: { title: "About us", description: "New lead" } });
  });

  it("panel collapses to the rail and remembers per mode", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf()), ["POST " + ONE + "/preview"]: () => json({ url: "http://site.localhost:8080/_preview/tok1", expiresAt: new Date(Date.now() + 3600_000).toISOString() }, 201) });
    const { unmount } = renderApp("/c/pages/e1");
    await titleField();
    // Edit opens with the panel.
    fireEvent.click(within(screen.getByRole("complementary", { name: "Page details" })).getByRole("button", { name: "Collapse panel" }));
    expect(screen.queryByRole("complementary", { name: "Page details" })).toBeNull();
    expect(screen.getByRole("complementary", { name: "Page details (collapsed)" })).toBeTruthy();
    expect(localStorage.getItem("openholm.panel.edit")).toBe("closed");

    // Split starts with the rail; an icon opens the panel there and Split remembers that.
    fireEvent.click(screen.getByRole("radio", { name: "Split" }));
    const rail = screen.getByRole("complementary", { name: "Page details (collapsed)" });
    fireEvent.click(within(rail).getByRole("button", { name: "Document properties" }));
    expect(screen.getByRole("complementary", { name: "Page details" })).toBeTruthy();
    expect(localStorage.getItem("openholm.panel.split")).toBe("open");

    // Back in Edit the panel stays collapsed, also after a reload.
    fireEvent.click(screen.getByRole("radio", { name: "Edit" }));
    expect(screen.getByRole("complementary", { name: "Page details (collapsed)" })).toBeTruthy();
    unmount();
    renderApp("/c/pages/e1");
    await titleField();
    expect(screen.getByRole("complementary", { name: "Page details (collapsed)" })).toBeTruthy();
  });

  it("checklist badge shows the issue count", async () => {
    localStorage.setItem("openholm.panel.edit", "closed");
    signedIn({
      ["GET " + ONE]: () =>
        json(
          entryOf({
            blocks: [paragraph("One"), hero("", "e0000001")],
            issues: [
              { pointer: "/fields/title", message: "Too short" },
              { pointer: "/blocks/1/data/title", message: "Required" },
            ],
          }),
        ),
    });
    renderApp("/c/pages/e1");
    await titleField();
    const badge = screen.getByRole("button", { name: "Publish checklist: 2 problems" });
    expect(within(badge).getByText("2")).toBeTruthy();

    // The icon opens the panel on the checklist; each problem jumps to its place.
    fireEvent.click(badge);
    const list = screen.getByRole("list", { name: "Publish checklist" });
    expect(screen.getByText("2 problems to fix")).toBeTruthy();
    const items = within(list).getAllByRole("listitem");
    expect(items.map((i) => i.textContent)).toEqual([expect.stringContaining("Too short"), expect.stringContaining("Hero (block 2): Required")]);
    fireEvent.click(within(items[1]!).getByRole("button", { name: "Go to" }));
    await waitFor(() => expect(canvas().state.selection.$from.index(0)).toBe(1));
    fireEvent.click(within(items[0]!).getByRole("button", { name: "Go to" }));
    expect(document.activeElement).toBe(await titleField());
  });

  it("publish menu has publish with a note, schedule and unpublish", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ status: "published", changed: true, live: { slug: "about" } })),
      ["POST " + ONE + "/publish"]: () => json(entryOf({ status: "published", live: { slug: "about" }, version: "v2" })),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    await user.click(screen.getByRole("button", { name: "More publish options" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Publish with a note…", "Schedule…", "Unpublish"]);
    await user.keyboard("{Escape}");

    // The main button publishes at once, without a note.
    await user.click(screen.getByRole("button", { name: "Publish changes" }));
    await waitFor(() => expect(api.count("POST " + ONE + "/publish")).toBe(1));
    expect(api.bodies["POST " + ONE + "/publish"]).toEqual([{ version: "v1" }]);
    await waitFor(() => expect((screen.getByRole("button", { name: "Publish changes" }) as HTMLButtonElement).disabled).toBe(true));
    // History and the rest live in the ⋯ menu.
    await user.click(screen.getByRole("button", { name: "More actions" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Share preview", "Open history", "Move to trash…"]);
  });
});

describe("leaving through the shell", () => {
  it("asks before a site switch and keeps the edits and the site on Stay", async () => {
    const api = signedIn({
      "GET /me": () => json(meOf([siteA, siteB])),
      "GET /sites/2/manifest": () => json(manifestOf(2)),
      ["GET " + ONE]: () => json(entryOf()),
      "GET /sites/2/collections/pages/entries": () => json([]),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    const pickSite = async (name: string) => {
      await user.click(screen.getByRole("button", { name: /^Site: / }));
      await user.click(screen.getByRole("option", { name }));
    };

    await pickSite("studio");
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect((await titleField()).value).toBe("About us");
    expect(screen.getByRole("button", { name: "Site: site.test" })).toBeTruthy();
    expect(api.count("GET /sites/2/manifest")).toBe(0);
    expect(localStorage.getItem("openholm.site")).toBe("1");

    await pickSite("studio");
    const again = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(again).getByRole("button", { name: "Leave" }));
    await waitFor(() => expect(api.count("GET /sites/2/manifest")).toBe(1));
    await screen.findByRole("button", { name: "Site: studio" });
    expect(localStorage.getItem("openholm.site")).toBe("2");
  });

  it("asks before signing out and sends nothing on Stay", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      "POST /auth/sign-out": () => noContent(),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    fireEvent.change(await titleField(), { target: { value: "About us" } });

    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect((await titleField()).value).toBe("About us");
    expect(api.count("POST /auth/sign-out")).toBe(0);

    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
    const again = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(again).getByRole("button", { name: "Leave" }));
    await waitFor(() => expect(api.count("POST /auth/sign-out")).toBe(1));
  });
});

describe("shortcuts and bylines", () => {
  it("saves with Ctrl+S on a non-Latin layout", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => json(entryOf({ version: "v2" })),
    });
    renderApp("/c/pages/e1");
    fireEvent.change(await titleField(), { target: { value: "About us" } });
    // Ukrainian layout: the S key types "ы" (ru) or "і" (uk), but the physical code stays KeyS.
    fireEvent.keyDown(document, { key: "ы", code: "KeyS", ctrlKey: true });
    await waitFor(() => expect(api.count("PUT " + ONE)).toBe(1));
  });

  it("says nothing about an author without a name, and never an email", async () => {
    signedIn({
      [LIST]: () => json([entryOf({ id: "n", title: "Nameless", updatedBy: 9, updatedByName: "" })]),
      ["GET " + ONE]: () => json(entryOf({ updatedBy: 9, updatedByName: "" })),
    });
    const { unmount } = renderApp("/c/pages");
    const row = (await screen.findByRole("link", { name: "Nameless" })).closest("tr")!;
    expect(within(row).queryByText(/by /)).toBeNull();
    unmount();
    renderApp("/c/pages/e1");
    fireEvent.click(await screen.findByRole("button", { name: /^History/ }));
    expect(screen.getByText(/^Last changed \d{4}-\d\d-\d\d \d\d:\d\d$/)).toBeTruthy();
  });

  it("names who changed the page last", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf({ updatedBy: 9, updatedByName: "Sam Rivera" })) });
    renderApp("/c/pages/e1");
    fireEvent.click(await screen.findByRole("button", { name: /^History/ }));
    expect(screen.getByText(/^Last changed \d{4}-\d\d-\d\d \d\d:\d\d by Sam Rivera$/)).toBeTruthy();
  });

  it("names the token an agent saved the draft through", async () => {
    const viaToken = { updatedByToken: 5, updatedByTokenName: "Claude" };
    signedIn({
      [LIST]: () => json([entryOf({ id: "s", title: "Sams", updatedBy: 9, updatedByName: "Sam Rivera", ...viaToken })]),
      ["GET " + ONE]: () => json(entryOf(viaToken)), // updatedBy 7 is the signed-in user
    });
    const { unmount } = renderApp("/c/pages");
    const row = (await screen.findByRole("link", { name: "Sams" })).closest("tr")!;
    expect(within(row).getByTitle(/by Sam Rivera via token Claude/)).toBeTruthy();
    unmount();
    renderApp("/c/pages/e1");
    fireEvent.click(await screen.findByRole("button", { name: /^History/ }));
    expect(screen.getByText(/^Last changed \d{4}-\d\d-\d\d \d\d:\d\d by you via token Claude$/)).toBeTruthy();
  });
});

describe("one-shot location state", () => {
  const signOutRoutes = (extra: Routes = {}): Routes => ({ "POST /auth/sign-out": () => problem(500, "internal"), ...extra });

  it("is dropped after a failed sign-out, so history never repeats it", async () => {
    const api = signedIn(signOutRoutes({ [LIST]: () => json([]) }));
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await screen.findByRole("heading", { name: "No pages yet" });

    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
    await screen.findByText("Could not sign out. Try again.");
    expect(api.count("POST /auth/sign-out")).toBe(1);
    expect(router.state.location.pathname).toBe("/c/pages");
    expect(router.state.location.state).toBeNull();

    // Back to where it started and forward again: no second request.
    await act(async () => {
      await router.navigate(-1);
    });
    await act(async () => {
      await router.navigate(1);
    });
    expect(api.count("POST /auth/sign-out")).toBe(1);
  });

  it("is dropped on the start page too when there is no screen to open", async () => {
    const api = signedIn(signOutRoutes({ "GET /sites/1/manifest": () => json({ ...manifestOf(), sections: [] }) }));
    const { router } = renderApp("/");
    const user = userEvent.setup();
    await screen.findByRole("heading", { name: "Nothing to open yet" });

    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
    await screen.findByText("Could not sign out. Try again.");
    await waitFor(() => expect(router.state.location.state).toBeNull());
    expect(router.state.location.pathname).toBe("/");
    expect(api.count("POST /auth/sign-out")).toBe(1);
  });

  it.each([
    ["the manifest cannot be loaded", { "GET /sites/1/manifest": () => problem(403, "forbidden") }, /^Could not load this page/],
    ["the user has no site", { "GET /me": () => json(meOf([])) }, /^Your account has no site yet/],
  ] as const)("is dropped when %s, so Back and Forward never sign out again", async (_name, routes, shown) => {
    const api = signedIn(signOutRoutes(routes as unknown as Routes));
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await screen.findByText(shown);

    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
    await screen.findByText("Could not sign out. Try again.");
    await waitFor(() => expect(router.state.location.state).toBeNull());
    expect(router.state.location.pathname).toBe("/");
    expect(api.count("POST /auth/sign-out")).toBe(1);

    await act(async () => {
      await router.navigate(-1);
    });
    await act(async () => {
      await router.navigate(1);
    });
    expect(router.state.location.state).toBeNull();
    expect(api.count("POST /auth/sign-out")).toBe(1);
  });

  it("applies a site switch once and leaves no state in history", async () => {
    const api = signedIn({
      "GET /me": () => json(meOf([siteA, siteB])),
      "GET /sites/2/manifest": () => json(manifestOf(2)),
      "GET /sites/2/collections/pages/entries": () => json([]),
      [LIST]: () => json([]),
    });
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Site: site.test" }));
    await user.click(screen.getByRole("option", { name: "studio" }));
    await waitFor(() => expect(api.count("GET /sites/2/manifest")).toBe(1));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
    expect(router.state.location.state).toBeNull();
    expect(await screen.findByRole("button", { name: "Site: studio" })).toBeTruthy();
    // Back to the first entry of the history: the site chosen since stays.
    await act(async () => {
      await router.navigate(-1);
    });
    expect(screen.getByRole("button", { name: "Site: studio" })).toBeTruthy();
    expect(localStorage.getItem("openholm.site")).toBe("2");
  });
});

// ---- M5 leftovers: leaving mid-upload, the cover in the rail ----

const mediaSlot = {
  type: "object",
  "x-openholm-widget": "media",
  "x-openholm-media": { types: ["image"] },
  additionalProperties: false,
  required: ["id"],
  properties: { id: { type: "string", pattern: "^[0-9a-f]{12}$" }, alt: { type: "string", maxLength: 300 } },
};

// A manifest that lets the editor upload, with an image block and a page cover.
function mediaManifest() {
  const manifest = manifestOf(1);
  manifest.permissions = ["pages.create", "media.upload"];
  const collection = manifest.collections.pages;
  (collection.blocks as Record<string, unknown>)["image"] = { label: "Image", schema: { type: "object", required: ["image"], properties: { image: mediaSlot } } };
  const fields = collection.fields as { properties: Record<string, unknown> };
  collection.fields = { ...fields, properties: { ...fields.properties, cover: { ...mediaSlot, title: "Cover image" } } } as never;
  return manifest;
}

// XMLHttpRequest that never answers: the upload stays in flight.
class HangingXHR {
  static all: HangingXHR[] = [];
  responseType = "";
  withCredentials = false;
  upload = { onprogress: null };
  onload = null;
  onerror = null;
  onabort = null;
  open() {}
  setRequestHeader() {}
  send() {
    HangingXHR.all.push(this);
  }
  abort() {}
}

const pngFile = (name: string) => new File([new Uint8Array(2048)], name, { type: "image/png" });
const filesDrag = (files: File[]) => ({ types: ["Files"], files, items: files.map(() => ({ kind: "file" })), getData: () => "", dropEffect: "none" });
const isEmptyImage = (b: unknown) => {
  const block = b as { type?: string; data?: Record<string, unknown> };
  return block.type === "image" && Object.keys(block.data ?? {}).length === 0;
};

describe("leaving mid-upload", () => {
  const putKey = "PUT " + ONE;

  beforeEach(() => {
    sessionStorage.clear();
    resetUploads();
    HangingXHR.all = [];
    vi.stubGlobal("XMLHttpRequest", HangingXHR);
    URL.createObjectURL = vi.fn(() => "blob:local");
    URL.revokeObjectURL = vi.fn();
  });

  it("leaving mid-upload removes empty image blocks", async () => {
    const api = signedIn({
      "GET /sites/1/manifest": () => json(mediaManifest()),
      ["GET " + ONE]: () => json(entryOf()),
      [putKey]: () => json(entryOf({ version: "v2" })),
    });
    const { unmount } = renderApp("/c/pages/e1");
    await titleField();
    const box = screen.getByRole("textbox", { name: "Page content" });
    fireEvent.drop(box.firstElementChild!, { dataTransfer: filesDrag([pngFile("rack.png")]) });
    expect(HangingXHR.all).toHaveLength(1);
    expect(blockTypes()).toContain("image");
    // The placeholder is saved like any edit.
    saveNow();
    await waitFor(() => expect(api.count(putKey)).toBe(1));
    expect((api.bodies[putKey]![0] as { blocks: unknown[] }).blocks.some(isEmptyImage)).toBe(true);

    // The editor goes away with the upload still running: the next save has no empty block.
    unmount();
    await waitFor(() => expect(api.count(putKey)).toBe(2), { timeout: 4000 });
    expect((api.bodies[putKey]![1] as { blocks: unknown[] }).blocks.some(isEmptyImage)).toBe(false);
  });

  it("drops the empty image blocks an upload left behind, once it is known they were its", async () => {
    sessionStorage.setItem("openholm.pendingUploads", JSON.stringify(["i0000001"]));
    const entry = entryOf({
      blocks: [paragraph("Intro"), { id: "i0000001", type: "image", data: {} }, { id: "i0000002", type: "image", data: {} }],
    });
    const api = signedIn({
      "GET /sites/1/manifest": () => json(mediaManifest()),
      ["GET " + ONE]: () => json(entry),
      [putKey]: () => json(entryOf({ version: "v2" })),
    });
    renderApp("/c/pages/e1");
    await titleField();
    // The block of the upload that was running is gone; an empty block nobody uploaded into stays.
    expect(canvas().getJSON().content?.filter((n) => n.attrs?.["id"] === "i0000001")).toHaveLength(0);
    expect(canvas().getJSON().content?.filter((n) => n.attrs?.["id"] === "i0000002")).toHaveLength(1);
    // And the saved page loses it with the next autosave.
    await waitFor(() => expect(api.count(putKey)).toBe(1), { timeout: 4000 });
    const sent = (api.bodies[putKey]![0] as { blocks: { id: string }[] }).blocks.map((b) => b.id);
    expect(sent).not.toContain("i0000001");
    expect(sent).toContain("i0000002");
  });
});

describe("the cover in the rail", () => {
  const cover = { id: "aaaaaaaaaaa1", alt: "A server rack" };

  it("collapsed panel shows the cover in the rail", async () => {
    localStorage.setItem("openholm.panel.edit", "closed");
    signedIn({ "GET /sites/1/manifest": () => json(mediaManifest()), ["GET " + ONE]: () => json(entryOf()) });
    renderApp("/c/pages/e1");
    await titleField();
    const rail = screen.getByRole("complementary", { name: "Page details (collapsed)" });
    fireEvent.click(within(rail).getByRole("button", { name: "Cover image" }));
    const panel = screen.getByRole("complementary", { name: "Page details" });
    // The panel is open and the cover field has the focus.
    await waitFor(() => expect(document.activeElement).toBe(panel.querySelector('[data-pointer="/fields/cover/id"]')));
  });

  it("shows the picture of a chosen cover in the rail", async () => {
    localStorage.setItem("openholm.panel.edit", "closed");
    const file = { pid: cover.id, kind: "image", mime: "image/png", name: "rack.png", url: "/_media/aaaaaaaaaaa1/rack.png", size: 1024, width: 800, height: 600, pages: 0, color: "",
      focal: { x: 0.5, y: 0.5 }, hidden: false, trashed: false, text: {}, uses: 1, missingAlt: [], folder: 0, tags: [], createdBy: 7, createdByName: "Alex Doe",
      createdAt: "2026-11-01T10:00:00Z", updatedAt: "2026-11-01T10:00:00Z", version: "a1b2c3d4" };
    signedIn({
      "GET /sites/1/manifest": () => json(mediaManifest()),
      "GET /sites/1/media/aaaaaaaaaaa1": () => json(file),
      ["GET " + ONE]: () => json(entryOf({ fields: { title: "About", cover } })),
    });
    renderApp("/c/pages/e1");
    await titleField();
    const button = within(screen.getByRole("complementary", { name: "Page details (collapsed)" })).getByRole("button", { name: "Cover image" });
    await waitFor(() => expect(button.querySelector("img")?.getAttribute("src")).toContain("aaaaaaaaaaa1"));
    fireEvent.click(button);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("complementary", { name: "Page details" }).querySelector('[data-pointer="/fields/cover/id"]')));
  });

  it("has no cover button for a type without a cover field", async () => {
    localStorage.setItem("openholm.panel.edit", "closed");
    signedIn({ ["GET " + ONE]: () => json(entryOf()) });
    renderApp("/c/pages/e1");
    await titleField();
    expect(within(screen.getByRole("complementary", { name: "Page details (collapsed)" })).queryByRole("button", { name: "Cover image" })).toBeNull();
  });
});

describe("draft helpers", () => {
  it("makes addresses from titles", () => {
    expect(slugify("About me!")).toBe("about-me");
    expect(slugify("  Café  &  Co ")).toBe("cafe-co");
    expect(slugify("Привіт")).toBe("pryvit");
  });

  it("formats dates as YYYY-MM-DD HH:mm", () => {
    expect(formatDateTime("2026-11-02T11:30:00Z")).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
    expect(formatDateTime("nope")).toBe("nope");
  });
});

describe("working content language", () => {
  const locales = () => json([{ id: 1, name: "site.test", host: "site.test", defaultLocale: "en", locales: [{ code: "en", hidden: false }, { code: "uk", hidden: false }] }]);

  it("list follows the working language", async () => {
    const asked: (string | null)[] = [];
    signedIn({
      "GET /sites": locales,
      [LIST]: (req) => {
        asked.push(new URL(req.url).searchParams.get("locale"));
        return json([entryOf()]);
      },
    });
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /Content language/ }));
    await user.click(screen.getByRole("menuitem", { name: /uk/ }));
    await waitFor(() => expect(asked.at(-1)).toBe("uk"));
    expect(localStorage.getItem("openholm.lang.1")).toBe("uk");
  });

  it("a stored language falls back to the default when the languages cannot be read", async () => {
    localStorage.setItem("openholm.lang.1", "uk");
    const asked: (string | null)[] = [];
    signedIn({
      "GET /sites": () => problem(500, "internal"),
      [LIST]: (req) => {
        asked.push(new URL(req.url).searchParams.get("locale"));
        return json([entryOf()]);
      },
    });
    renderApp("/c/pages");
    await waitFor(() => expect(asked.at(-1)).toBe("en"), { timeout: 4000 });
  });

  // A type with shared fields keeps them on the default-language row only (content module): its new documents start
  // in the default language, and the editor says so (owner, 2026-12-13: option A).
  it("a type with shared fields starts in the default language", async () => {
    localStorage.setItem("openholm.lang.1", "uk");
    const asked: (string | null)[] = [];
    const m = manifestOf(1);
    const fields = m.collections.pages.fields as { properties: Record<string, unknown> };
    m.collections.pages.fields = { ...fields, properties: { ...fields.properties, kind: { type: "string", title: "Kind", "x-openholm-shared": true } } } as never;
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
      "GET /sites": locales,
      "POST /sites/1/collections/pages/entries": (req) => {
        asked.push(new URL(req.url).searchParams.get("locale"));
        return json(entryOf({ id: "e9" }), 201);
      },
      "GET /sites/1/collections/pages/entries/e9": () => json(entryOf({ id: "e9" })),
    });
    renderApp("/c/pages/new");
    expect(await screen.findByText(/starts in en/)).toBeTruthy();
    fireEvent.change(await titleField(), { target: { value: "About" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(asked).toEqual(["en"]));
  });

  it("a new page starts in the default language, whatever language is picked, and says so", async () => {
    localStorage.setItem("openholm.lang.1", "uk");
    const asked: (string | null)[] = [];
    signedIn({
      "GET /sites": locales,
      "POST /sites/1/collections/pages/entries": (req) => {
        asked.push(new URL(req.url).searchParams.get("locale"));
        return json(entryOf({ id: "e9" }), 201);
      },
      "GET /sites/1/collections/pages/entries/e9": () => json(entryOf({ id: "e9" })),
    });
    renderApp("/c/pages/new");
    expect(await screen.findByText(/starts in en/)).toBeTruthy();
    fireEvent.change(await titleField(), { target: { value: "About" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(asked).toEqual(["en"]));
  });

  // The server takes a new document in the default language only.
  it("a role for other languages only is offered no New", async () => {
    const m = manifestOf(1);
    const routes: Routes = {
      "GET /sites": locales,
      "GET /sites/1/manifest": () => json({ ...m, site: { ...m.site, editLocales: ["uk"] } }),
      [LIST]: () => json([entryOf()]),
    };
    signedIn(routes);
    const list = renderApp("/c/pages");
    expect(await screen.findByRole("link", { name: "About" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "New page" })).toBeNull();
    list.unmount();
    signedIn(routes);
    renderApp("/c/pages/new");
    expect((await screen.findByRole("alert")).textContent).toContain("You cannot create pages here.");
  });
});

describe("save indicator", () => {
  it("save indicator shows Saved with an icon", () => {
    render(<SaveIndicator state="saved" savedAt={new Date(2026, 11, 16, 12, 4)} onRetry={() => {}} />);
    const status = screen.getByRole("status");
    expect(status.textContent).toBe("Saved 12:04");
    expect(status.querySelector("svg[aria-hidden='true']")).not.toBeNull();
  });
});

describe("ready to publish notice", () => {
  function editorManifest(readyNotice: boolean, perms: Partial<typeof allPerms> = { publish: false }) {
    const m = manifestOf(1, false, perms);
    return { ...m, site: { ...m.site, readyNotice } };
  }

  it("is hidden for publishers and when no channel is configured", async () => {
    signedIn({
      "GET /sites/1/manifest": () => json(editorManifest(true, { publish: true })),
      [`GET ${ONE}`]: () => json(entryOf()),
    });
    const pub = renderApp("/c/pages/e1");
    await screen.findByRole("button", { name: "Publish" });
    expect(screen.queryByRole("button", { name: "Ready to publish" })).toBeNull();
    pub.unmount();

    signedIn({
      "GET /sites/1/manifest": () => json(editorManifest(false, { publish: false })),
      [`GET ${ONE}`]: () => json(entryOf()),
    });
    renderApp("/c/pages/e1");
    await titleField();
    expect(screen.queryByRole("button", { name: "Publish" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Ready to publish" })).toBeNull();
  });

  it("sends the notice and disables repeated clicks", async () => {
    let calls = 0;
    signedIn({
      "GET /sites/1/manifest": () => json(editorManifest(true, { publish: false })),
      [`GET ${ONE}`]: () => json(entryOf()),
      [`POST ${ONE}/ready-to-publish`]: () => {
        calls++;
        return json({ email: 2, telegram: false });
      },
    });
    const user = userEvent.setup();
    renderApp("/c/pages/e1");
    const btn = await screen.findByRole("button", { name: "Ready to publish" });
    await user.click(btn);

    expect(await screen.findByText("Publishers notified.")).toBeTruthy();
    expect(calls).toBe(1);
    const sent = screen.getByRole("button", { name: "Notice sent" }) as HTMLButtonElement;
    expect(sent.disabled).toBe(true);
  });

  it("is disabled on a published page without changes", async () => {
    signedIn({
      "GET /sites/1/manifest": () => json(editorManifest(true, { publish: false })),
      [`GET ${ONE}`]: () => json(entryOf({ status: "published", changed: false, live: { slug: "about", fields: { title: "About" }, blocks: [] } })),
    });
    renderApp("/c/pages/e1");
    const btn = (await screen.findByRole("button", { name: "Ready to publish" })) as HTMLButtonElement;
    expect(btn.disabled).toBe(true);
  });

  it("handles 429 cooldown from the server", async () => {
    signedIn({
      "GET /sites/1/manifest": () => json(editorManifest(true, { publish: false })),
      [`GET ${ONE}`]: () => json(entryOf()),
      [`POST ${ONE}/ready-to-publish`]: () =>
        new Response(JSON.stringify({ status: 429, code: "throttled", detail: "wait" }), {
          status: 429,
          headers: { "Content-Type": "application/problem+json", "Retry-After": "180" },
        }),
    });
    const user = userEvent.setup();
    renderApp("/c/pages/e1");
    await user.click(await screen.findByRole("button", { name: "Ready to publish" }));

    expect(await screen.findByText("A notice was just sent. Try again in 3 min.")).toBeTruthy();
    const sent = screen.getByRole("button", { name: "Notice sent" }) as HTMLButtonElement;
    expect(sent.disabled).toBe(true);
  });
});
