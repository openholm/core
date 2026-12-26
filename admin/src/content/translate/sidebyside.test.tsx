import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf, meOf, sectionIn } from "../../test/fixtures";
import { json, mockApi, problem } from "../../test/mockApi";
import { renderApp } from "../../test/renderApp";

type Routes = Parameters<typeof mockApi>[0];

const BASE = "/sites/1/collections/pages/entries";
const ME = 7;

const lang = (locale: string, id: string, status: string) => ({ locale, id, status, changed: false, outdated: false });
const para = (id: string, text: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const languages = [lang("uk", "e1", "published"), lang("en", "e2", "draft")];

// uk is the source, live at v2; the en draft was made from uk v1, so its description changed since.
function source(over: Record<string, unknown> = {}) {
  return entryOf({
    id: "e1",
    locale: "uk",
    title: "Привіт",
    fields: { title: "Привіт", description: "Коротко" },
    blocks: [para("p1", "Текст")],
    status: "published",
    publishedVersion: 2,
    lastPublishedAt: "2026-11-02T11:40:00Z",
    live: { slug: "about" },
    languages,
    ...over,
  });
}

function target(over: Record<string, unknown> = {}) {
  return entryOf({
    id: "e2",
    locale: "en",
    title: "Hello",
    fields: { title: "Hello", description: "Short" },
    blocks: [para("p1", "Text")],
    sourceLocale: "uk",
    sourceVersion: 1,
    outdated: true,
    version: "v5",
    languages,
    ...over,
  });
}

const revision = (id: number, n: number, fields: unknown, blocks: unknown) => ({
  id,
  kind: "version",
  n,
  createdAt: "2026-11-01T10:00:00Z",
  createdBy: 7,
  createdByName: "Olena Moroz",
  createdByToken: null,
  createdByTokenName: "",
  note: "",
  restoredFrom: 0,
  slug: "about",
  fields,
  blocks,
});

interface Opts {
  routes?: Routes;
  editLocales?: string[];
  // A module item with id "tasks" and the tasks.work permission in the manifest (what the removed tasks module sent).
  tasksItem?: boolean;
}

function signedIn(o: Opts = {}) {
  const m = manifestOf(1);
  m.permissions = o.tasksItem ? ["pages.create", "tasks.work"] : ["pages.create"];
  if (o.tasksItem) sectionIn(m, "content").items.push({ id: "tasks", label: "Tasks", route: "/tasks" });
  const site = { ...m.site, defaultLocale: "uk", timeZone: "Europe/Kyiv", editLocales: o.editLocales ?? [] };
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json({ ...m, site }),
    [`GET ${BASE}/e2`]: () => json(target()),
    [`GET ${BASE}/e1`]: () => json(source()),
    [`GET ${BASE}/e1/history`]: () => json([revision(12, 2, undefined, undefined), revision(11, 1, undefined, undefined)]),
    [`GET ${BASE}/e1/revisions/11`]: () => json(revision(11, 1, { title: "Привіт", description: "Старе" }, [para("p1", "Текст")])),
    [`GET ${BASE}/e1/revisions/12`]: () => json(revision(12, 2, { title: "Привіт", description: "Коротко" }, [para("p1", "Текст")])),
    ...o.routes,
  });
}

// Ctrl+S: saves now instead of waiting for the autosave delay.
function saveNow() {
  fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("side by side", () => {
  it("shows the source read-only beside the target and saves an edit with the version", async () => {
    const api = signedIn({ routes: { [`PUT ${BASE}/e2`]: () => json(target({ fields: { title: "Hello", description: "Short text" }, version: "v6" })) } });
    renderApp("/c/pages/e2/translate");
    expect(await screen.findByText("Translate")).toBeTruthy();
    expect(screen.getByText("uk v1 → en")).toBeTruthy();
    const row = await screen.findByRole("group", { name: "Description" });
    expect(within(row).getByText("Коротко")).toBeTruthy();
    expect(screen.getByText("Source · uk v2")).toBeTruthy();
    expect(screen.getByText("· read-only")).toBeTruthy();
    expect(screen.getByText("Block 1 · Paragraph")).toBeTruthy();
    const bar = screen.getByText("Translate").closest("header")!;
    expect(within(bar).getByRole("link", { name: "Pages" }).getAttribute("href")).toBe("/c/pages");
    expect(screen.getByRole("button", { name: "Publish" })).toBeTruthy();

    const box = within(row).getByRole("textbox", { name: "Description" });
    await userEvent.type(box, " text");
    saveNow();
    await waitFor(() =>
      expect(api.bodies[`PUT ${BASE}/e2`]).toEqual([
        { slug: "about", fields: { title: "Hello", description: "Short text" }, blocks: [para("p1", "Text")], version: "v5" },
      ]),
    );
    expect(await screen.findByText(/^Saved/)).toBeTruthy();
  });

  it("the tab shows ● while a side-by-side save is failing", async () => {
    signedIn({ routes: { [`PUT ${BASE}/e2`]: () => problem(500, "internal") } });
    renderApp("/c/pages/e2/translate");
    const row = await screen.findByRole("group", { name: "Description" });
    const bar = screen.getByRole("tablist", { name: "Open documents" });
    expect(within(bar).queryByRole("img", { name: "Unsaved changes" })).toBeNull();
    await userEvent.type(within(row).getByRole("textbox", { name: "Description" }), " text");
    saveNow();
    await waitFor(() => expect(within(bar).getByRole("img", { name: "Unsaved changes" })).toBeTruthy());
  });

  it("shows the conflict banner on a 409", async () => {
    signedIn({ routes: { [`PUT ${BASE}/e2`]: () => problem(409, "conflict", { updatedByName: "Olena Moroz", updatedAt: "2026-11-02T12:00:00Z" }) } });
    renderApp("/c/pages/e2/translate");
    const row = await screen.findByRole("group", { name: "Title" });
    await userEvent.type(within(row).getByRole("textbox", { name: "Title" }), "!");
    saveNow();
    expect(await screen.findByText(/^Olena Moroz changed this page at/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "Keep mine" })).toBeTruthy();
  });

  it("takes a publish elsewhere for what it is: no conflict", async () => {
    let version = "v5";
    const seen: string[] = [];
    signedIn({
      routes: {
        [`GET ${BASE}/e2`]: () => json(target(version === "v5" ? {} : { version, status: "published", publishedVersion: 1 })),
        [`PUT ${BASE}/e2`]: async (req) => {
          const body = (await req.json()) as { version: string; fields: Record<string, unknown> };
          seen.push(body.version);
          return body.version === version ? json(target({ version: "v7", status: "published", changed: true, fields: body.fields })) : problem(409, "conflict");
        },
      },
    });
    renderApp("/c/pages/e2/translate");
    const row = await screen.findByRole("group", { name: "Title" });
    version = "v6";
    await userEvent.type(within(row).getByRole("textbox", { name: "Title" }), "!");
    saveNow();
    await screen.findByText(/^Saved \d\d:\d\d$/);
    expect(seen).toEqual(["v5", "v6"]);
    expect(screen.queryByText(/changed this page/)).toBeNull();
    expect((within(row).getByRole("textbox", { name: "Title" }) as HTMLInputElement).value).toBe("Hello!");
  });

  it("marks the rows whose source changed since the translation's source version", async () => {
    signedIn();
    renderApp("/c/pages/e2/translate");
    const changed = await screen.findByRole("group", { name: "Description" });
    expect(await within(changed).findByText("Changed in uk")).toBeTruthy();
    expect(within(screen.getByRole("group", { name: "Title" })).queryByText("Changed in uk")).toBeNull();
    expect(screen.getAllByText("Changed in uk")).toHaveLength(1);
  });

  it("shows the Body notice instead of block rows when the blocks do not match", async () => {
    signedIn({ routes: { [`GET ${BASE}/e2`]: () => json(target({ blocks: [para("p1", "Text"), para("p2", "More")] })) } });
    renderApp("/c/pages/e2/translate");
    expect(await screen.findByText("Blocks don't match uk")).toBeTruthy();
    expect(screen.getByText("The en page has a different set of blocks. Check them in the editor.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Open in the editor" }).getAttribute("href")).toBe("/c/pages/e2");
    expect(screen.getByRole("group", { name: "Title" })).toBeTruthy();
    expect(screen.queryByText("Block 1 · Paragraph")).toBeNull();
  });

  it("is linked from the editor of a translation only", async () => {
    signedIn();
    const first = renderApp("/c/pages/e2");
    expect((await screen.findByRole("link", { name: "Side by side" })).getAttribute("href")).toBe("/c/pages/e2/translate");
    first.unmount();
    renderApp("/c/pages/e1");
    await screen.findByRole("textbox", { name: "Page title" });
    expect(screen.queryByRole("link", { name: "Side by side" })).toBeNull();
  });

  it("is read-only for a language outside the member's scope", async () => {
    const api = signedIn({ editLocales: ["de"] });
    renderApp("/c/pages/e2/translate");
    expect(await screen.findByText("You can read this language but not change it.")).toBeTruthy();
    const row = await screen.findByRole("group", { name: "Title" });
    expect(within(row).getByRole("textbox", { name: "Title" }).matches(":disabled")).toBe(true);
    // No Publish for a language the member may not change.
    expect(screen.queryByRole("button", { name: "Publish" })).toBeNull();
    // Nothing is ever saved: Ctrl+S sends no PUT.
    saveNow();
    await new Promise((r) => setTimeout(r, 50));
    expect(api.calls).not.toContain(`PUT ${BASE}/e2`);
  });

  it("makes no tasks request and offers no Approve, even with a Tasks item in the manifest", async () => {
    const api = signedIn({ tasksItem: true });
    renderApp("/c/pages/e2/translate");
    expect(await screen.findByText("Translate")).toBeTruthy();
    await waitFor(() => expect(api.calls).toContain(`GET ${BASE}/e1`));
    expect(api.calls.filter((c) => c.startsWith("GET /modules/tasks"))).toHaveLength(0);
    expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
  });

  it("goes back to the list even when opened with ?from=tasks", async () => {
    signedIn({ tasksItem: true });
    renderApp("/c/pages/e2/translate?from=tasks");
    const header = (await screen.findByText("Translate")).closest("header")!;
    expect(within(header).getByRole("link").getAttribute("href")).toBe("/c/pages");
  });
});
