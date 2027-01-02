import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { allPerms, entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import { paragraphSchema, quoteSchema } from "../test/schemas";
import { compareEntries, wordParts } from "./diff";

const BASE = "/sites/1/collections/pages/entries/e1";
type Routes = Parameters<typeof mockApi>[0];

function signedIn(extra: Routes, perms: Partial<typeof allPerms> = {}) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifestOf(1, false, perms)),
    ...extra,
  });
}

const defs = { paragraph: { label: "Paragraph", schema: paragraphSchema }, quote: { label: "Quote", schema: quoteSchema } };
const para = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });

function revision(id: number, over: Record<string, unknown> = {}) {
  return {
    id,
    kind: "version",
    n: 0,
    createdAt: "2026-11-01T10:00:00Z",
    createdBy: 7,
    createdByName: "Alex Doe",
    note: "",
    restoredFrom: 0,
    slug: "about",
    ...over,
  };
}

const version = (id: number, n: number, over: Record<string, unknown> = {}) => revision(id, { kind: "version", n, ...over });
const checkpoint = (id: number, over: Record<string, unknown> = {}) => revision(id, { kind: "checkpoint", n: 0, ...over });

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("diff", () => {
  it("diff detects moved blocks by id", () => {
    const a = { slug: "x", fields: {}, blocks: [para("a", "one"), para("b", "two"), para("c", "three")] };
    const b = { slug: "x", fields: {}, blocks: [para("c", "three"), para("a", "one"), para("b", "two")] };
    const { blocks } = compareEntries(a, b, defs);
    const moved = blocks.filter((c) => c.kind === "moved");
    expect(moved).toHaveLength(1);
    expect(moved[0]).toMatchObject({ id: "c", from: 2, to: 0, label: "Paragraph" });
    expect(blocks.filter((c) => c.kind === "same")).toHaveLength(2);
  });

  it("keeps a moved block's edit and reports added and removed blocks", () => {
    const a = { slug: "x", fields: { title: "A", old: "gone" }, blocks: [para("a", "one"), para("b", "two"), para("d", "four")] };
    const b = { slug: "y", fields: { title: "B", fresh: "new" }, blocks: [para("d", "four!"), para("a", "one"), para("c", "three")] };
    const { fields, blocks } = compareEntries(a, b, defs);
    expect(fields.map((f) => [f.key, f.kind])).toEqual([
      ["slug", "edited"],
      ["title", "edited"],
      ["old", "removed"],
      ["fresh", "added"],
    ]);
    const kinds = Object.fromEntries(blocks.map((c) => [c.id, c.kind]));
    expect(kinds).toEqual({ d: "edited", a: "same", c: "added", b: "removed" });
    expect(blocks.find((c) => c.id === "d")).toMatchObject({ moved: true, from: 2, to: 0 });
  });

  it("word diff marks inserted and removed words", () => {
    expect(wordParts("Hello big world", "Hello small world")).toEqual([
      { text: "Hello ", kind: "same" },
      { text: "big", kind: "del" },
      { text: "small", kind: "ins" },
      { text: " world", kind: "same" },
    ]);
    // Cyrillic words stay whole.
    const parts = wordParts("Перший пост", "Перший новий пост");
    expect(parts.filter((p) => p.kind === "ins").map((p) => p.text.trim())).toEqual(["новий"]);
    expect(parts.some((p) => p.kind === "del")).toBe(false);
  });
});

describe("history", () => {
  it("history groups checkpoints", async () => {
    signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ status: "published", changed: true, publishedVersion: 2, lastPublishedAt: "2026-11-01T10:00:00Z", updatedAt: "2026-11-02T12:04:00Z" })),
      [`GET ${BASE}/history`]: () =>
        json([
          checkpoint(14, { createdAt: "2026-11-02T11:00:00Z" }),
          checkpoint(13, { createdAt: "2026-11-02T10:00:00Z" }),
          version(12, 2, { createdAt: "2026-11-01T10:00:00Z", note: "Fixed links", restoredFrom: 0 }),
          checkpoint(11, { createdAt: "2026-10-29T10:00:00Z" }),
          version(10, 1, { createdAt: "2026-10-28T10:00:00Z", createdByName: "" }),
        ]),
    });
    renderApp("/c/pages/e1/history");
    const user = userEvent.setup();

    expect(await screen.findByText("Current draft")).toBeTruthy();
    expect(screen.getByText("not a version")).toBeTruthy();
    expect(screen.getByRole("button", { name: "v2" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "v1" })).toBeTruthy();
    expect(screen.getByText("Live")).toBeTruthy();
    expect(screen.getByText(/Fixed links/)).toBeTruthy();
    // Checkpoints are collapsed per gap between versions.
    const newest = screen.getByText("2 autosave checkpoints since v2");
    const older = screen.getByText("1 autosave checkpoint before v2");
    expect(screen.queryByText("Autosave checkpoint")).toBeNull();

    await user.click(within(older.closest("li")!).getByRole("button", { name: "Show" }));
    expect(screen.getAllByText("Autosave checkpoint")).toHaveLength(1);
    await user.click(within(newest.closest("li")!).getByRole("button", { name: "Show" }));
    expect(screen.getAllByText("Autosave checkpoint")).toHaveLength(3);
    await user.click(within(older.closest("li")!).getByRole("button", { name: "Hide" }));
    expect(screen.getAllByText("Autosave checkpoint")).toHaveLength(2);
  });

  it("names the token a revision came through", async () => {
    signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ status: "published", publishedVersion: 2 })),
      [`GET ${BASE}/history`]: () =>
        json([
          version(12, 2, { createdByName: "Ann", createdByToken: 5, createdByTokenName: "Claude" }),
          version(10, 1, { createdByName: "Bob", createdByToken: null, createdByTokenName: "" }),
        ]),
    });
    renderApp("/c/pages/e1/history");
    expect(await screen.findByText("Ann via token Claude")).toBeTruthy();
    expect(screen.getByText("Bob")).toBeTruthy();
    expect(screen.queryByText("Bob via token")).toBeNull();
  });

  it("names the token of a revision whose author has no name", async () => {
    signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ status: "published", publishedVersion: 1 })),
      [`GET ${BASE}/history`]: () => json([version(12, 1, { createdByName: "", createdByToken: 5, createdByTokenName: "Claude" })]),
    });
    renderApp("/c/pages/e1/history");
    expect(await screen.findByText("via token Claude")).toBeTruthy();
  });

  it("names the token behind the draft", async () => {
    signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ updatedBy: 9, updatedByName: "Sam Rivera", updatedByToken: 5, updatedByTokenName: "Claude" })),
      [`GET ${BASE}/history`]: () => json([]),
    });
    renderApp("/c/pages/e1/history");
    const row = (await screen.findByText("Current draft")).parentElement!;
    expect(within(row).getByText("Sam Rivera via token Claude")).toBeTruthy();
  });

  it("names no one on a draft saved without a token", async () => {
    signedIn({ [`GET ${BASE}`]: () => json(entryOf({ updatedBy: 9, updatedByName: "Sam Rivera" })), [`GET ${BASE}/history`]: () => json([]) });
    renderApp("/c/pages/e1/history");
    const row = (await screen.findByText("Current draft")).parentElement!;
    expect(within(row).queryByText(/Sam Rivera/)).toBeNull();
  });

  it("explains an entry without versions", async () => {
    signedIn({ [`GET ${BASE}`]: () => json(entryOf()), [`GET ${BASE}/history`]: () => json(null) });
    renderApp("/c/pages/e1/history");
    expect(await screen.findByText("No versions yet")).toBeTruthy();
    expect(screen.getByText(/Publishing makes v1/)).toBeTruthy();
    expect(screen.getByText("Not published yet")).toBeTruthy();
  });

  it("restore calls the API and opens the editor", async () => {
    const api = signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ status: "published", changed: true, publishedVersion: 2, version: "v9" })),
      [`GET ${BASE}/history`]: () => json([version(12, 2), version(10, 1, { note: "First" })]),
      [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { slug: "about", fields: { title: "Old title" }, blocks: [para("a", "Old text")] })),
      [`POST ${BASE}/restore`]: () => json(entryOf({ status: "published", changed: true, publishedVersion: 2, version: "v10", fields: { title: "Old title" } })),
    });
    renderApp("/c/pages/e1/history");
    const user = userEvent.setup();

    await user.click(await screen.findByRole("button", { name: "v1" }));
    expect(await screen.findByText("Old text")).toBeTruthy();
    expect(screen.getByText(/read-only/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Restore v1…" }));

    const dialog = await screen.findByRole("dialog", { name: "Restore v1?" });
    expect(within(dialog).getByText("Your draft becomes a copy of v1. The website keeps showing v2 until you publish; publishing makes v3.")).toBeTruthy();
    expect(within(dialog).getByText(/Your unpublished changes from/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Restore as draft" }));

    // The editor of the entry opens with the restored draft.
    expect(await screen.findByRole("complementary", { name: "Page details" })).toBeTruthy();
    expect(api.bodies[`POST ${BASE}/restore`]).toEqual([{ revision: 10, version: "v9" }]);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("shows the conflict copy when the entry changed under the restore", async () => {
    const api = signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ publishedVersion: 0, version: "v9" })),
      [`GET ${BASE}/history`]: () => json([version(10, 1)]),
      [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { fields: { title: "Old" }, blocks: [] })),
      [`POST ${BASE}/restore`]: () => problem(409, "conflict", { updatedByName: "Sam Rivera", updatedAt: "2026-11-02T11:30:00Z" }),
    });
    renderApp("/c/pages/e1/history");
    const user = userEvent.setup();

    await user.click(await screen.findByRole("button", { name: "v1" }));
    await user.click(await screen.findByRole("button", { name: "Restore v1…" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Restore v1?" })).getByRole("button", { name: "Restore as draft" }));

    expect(await screen.findByText(/Sam Rivera changed this page at/)).toBeTruthy();
    const before = api.count(`GET ${BASE}/history`);
    await user.click(screen.getByRole("button", { name: "Reload history" }));
    await waitFor(() => expect(api.count(`GET ${BASE}/history`)).toBe(before + 1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("hides restore without the right to edit", async () => {
    signedIn(
      {
        [`GET ${BASE}`]: () => json(entryOf({ createdBy: 9 })),
        [`GET ${BASE}/history`]: () => json([version(10, 1)]),
        [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { fields: {}, blocks: [] })),
      },
      { edit: false, editOwn: true },
    );
    renderApp("/c/pages/e1/history");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "v1" }));
    await screen.findByText(/read-only/);
    expect(screen.queryByRole("button", { name: "Restore v1…" })).toBeNull();
  });

  it("compares two versions word by word and hides what is unchanged", async () => {
    signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ fields: { title: "About", description: "Same" }, blocks: [para("a", "Hello big world")], status: "published", publishedVersion: 2 })),
      [`GET ${BASE}/history`]: () => json([version(12, 2), version(10, 1)]),
      [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { fields: { title: "About", description: "Same" }, blocks: [para("a", "Hello world"), para("z", "Gone")] })),
      [`GET ${BASE}/revisions/12`]: () => json(version(12, 2, { fields: { title: "About us", description: "Same" }, blocks: [para("a", "Hello small world")] })),
    });
    renderApp("/c/pages/e1/history?a=10&b=12");
    const user = userEvent.setup();

    expect(await screen.findByText("Fields · 1 changed")).toBeTruthy();
    expect(screen.getByText("Blocks · 2 changed")).toBeTruthy();
    // Word diff in the title; the description is unchanged and folded away.
    const ins = document.querySelectorAll("ins");
    expect(Array.from(ins).map((n) => n.textContent?.trim())).toContain("us");
    expect(screen.getByText(/2 fields unchanged: URL, Description/)).toBeTruthy();
    expect(screen.getByText("Removed")).toBeTruthy();

    await user.click(screen.getByRole("checkbox", { name: "Hide unchanged" }));
    expect(screen.queryByText(/fields unchanged/)).toBeNull();
    expect(screen.getAllByText("Unchanged").length).toBeGreaterThan(0);

    await user.click(screen.getByRole("radio", { name: "Inline" }));
    expect(screen.getByRole("radio", { name: "Inline" }).getAttribute("aria-checked")).toBe("true");
  });

  it("names a text for one theme in the comparison and in a version", async () => {
    const hero = (eyebrow: string) => ({ id: "h", type: "hero", data: { eyebrow: "Common" }, themes: { default: { eyebrow } } });
    signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ blocks: [hero("new words")], status: "published", publishedVersion: 2 })),
      [`GET ${BASE}/history`]: () => json([version(12, 2), version(10, 1)]),
      [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { blocks: [hero("old words")] })),
      [`GET ${BASE}/revisions/12`]: () => json(version(12, 2, { blocks: [hero("new words")] })),
    });
    renderApp("/c/pages/e1/history?a=10&b=12");
    expect(await screen.findByText("Eyebrow · only in Default")).toBeTruthy();
    expect(screen.getByText("Blocks · 1 changed")).toBeTruthy();
  });

  it("shows a version's texts for a theme", async () => {
    signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ publishedVersion: 0 })),
      [`GET ${BASE}/history`]: () => json([version(10, 1)]),
      [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { slug: "about", blocks: [{ id: "h", type: "hero", data: { title: "T" }, themes: { gone: { title: "Own title" } } }] })),
    });
    renderApp("/c/pages/e1/history");
    await userEvent.setup().click(await screen.findByRole("button", { name: "v1" }));
    expect(await screen.findByText("Own title")).toBeTruthy();
    expect(screen.getByText("Title · only in gone")).toBeTruthy();
  });

  it("restores one block from version view, stays in history, and offers Open editor", async () => {
    const api = signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ version: "v9", blocks: [para("a", "New text"), para("b", "Keep me")] })),
      [`GET ${BASE}/history`]: () => json([version(10, 1)]),
      [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { slug: "about", blocks: [para("a", "Old text")] })),
      [`POST ${BASE}/restore-block`]: () => json(entryOf({ version: "v10", blocks: [para("a", "Old text"), para("b", "Keep me")] })),
    });
    renderApp("/c/pages/e1/history");
    const user = userEvent.setup();

    await user.click(await screen.findByRole("button", { name: "v1" }));
    expect(await screen.findByText("Old text")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Restore block" }));

    expect(api.bodies[`POST ${BASE}/restore-block`]).toEqual([{ revision: 10, blockId: "a", blockIndex: 0, version: "v9" }]);
    // Stays on History with a toast offering Open editor.
    expect(await screen.findByText("Paragraph restored to your draft.")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "History" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Open editor" }));
    expect(await screen.findByRole("complementary", { name: "Page details" })).toBeTruthy();
  });

  it("restores one block from side A in Compare and hides the button on Added blocks", async () => {
    const api = signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ version: "v4", blocks: [para("a", "Current"), para("added1", "New block")] })),
      [`GET ${BASE}/history`]: () => json([version(10, 1)]),
      [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { blocks: [para("a", "Old"), para("gone", "Deleted")] })),
      [`POST ${BASE}/restore-block`]: () => json(entryOf({ version: "v5", blocks: [para("a", "Current"), para("gone", "Deleted"), para("added1", "New block")] })),
    });
    renderApp("/c/pages/e1/history?a=10&b=draft");
    const user = userEvent.setup();

    // Edited and Removed exist in v1; Added does not.
    const buttons = await screen.findAllByRole("button", { name: "Restore from v1" });
    expect(buttons).toHaveLength(2);

    await user.click(buttons[1]!);
    expect(api.bodies[`POST ${BASE}/restore-block`]).toEqual([{ revision: 10, blockId: "gone", blockIndex: 1, version: "v4" }]);
    expect(await screen.findByText("Paragraph restored to your draft.")).toBeTruthy();
  });

  it("disables restore and explains blocks unsupported by the current theme", async () => {
    const m = manifestOf(1);
    (m.collections.pages as Record<string, unknown>)["unavailableBlocks"] = { pricing: { theme: "shop", themeName: "Shop", label: "Pricing" } };
    (m.collections.pages as Record<string, unknown>)["unsupportedBlocks"] = { promo: { label: "Promo" } };
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
      [`GET ${BASE}`]: () => json(entryOf({ version: "v1" })),
      [`GET ${BASE}/history`]: () => json([version(10, 1)]),
      [`GET ${BASE}/revisions/10`]: () =>
        json(
          version(10, 1, {
            blocks: [
              { id: "p1", type: "pricing", data: { plan: "Pro" } },
              { id: "p2", type: "promo", data: { text: "Sale" } },
            ],
          }),
        ),
    });
    renderApp("/c/pages/e1/history");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "v1" }));

    expect(await screen.findByText("Block from theme Shop — not available with the current theme")).toBeTruthy();
    expect(screen.getByText("Not shown by the current theme")).toBeTruthy();
    const buttons = screen.getAllByRole("button", { name: "Restore block" });
    expect(buttons).toHaveLength(2);
    for (const btn of buttons) expect((btn as HTMLButtonElement).disabled).toBe(true);
  });

  it("shows a reload banner on 409 conflict during single-block restore", async () => {
    const api = signedIn({
      [`GET ${BASE}`]: () => json(entryOf({ version: "v9" })),
      [`GET ${BASE}/history`]: () => json([version(10, 1)]),
      [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { blocks: [para("a", "Old")] })),
      [`POST ${BASE}/restore-block`]: () => problem(409, "conflict", { updatedByName: "Sam Rivera", updatedAt: "2026-11-02T11:30:00Z" }),
    });
    renderApp("/c/pages/e1/history");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "v1" }));
    await user.click(await screen.findByRole("button", { name: "Restore block" }));

    expect(await screen.findByText(/Sam Rivera changed this page at/)).toBeTruthy();
    const before = api.count(`GET ${BASE}/history`);
    await user.click(screen.getByRole("button", { name: "Reload history" }));
    await waitFor(() => expect(api.count(`GET ${BASE}/history`)).toBe(before + 1));
  });

  it("hides single-block restore without edit rights", async () => {
    signedIn(
      {
        [`GET ${BASE}`]: () => json(entryOf({ createdBy: 9 })),
        [`GET ${BASE}/history`]: () => json([version(10, 1)]),
        [`GET ${BASE}/revisions/10`]: () => json(version(10, 1, { blocks: [para("a", "Old")] })),
      },
      { edit: false, editOwn: true },
    );
    renderApp("/c/pages/e1/history");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "v1" }));
    expect(await screen.findByText("Old")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Restore block" })).toBeNull();
  });
});
