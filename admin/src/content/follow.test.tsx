import type { Editor } from "@tiptap/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FakeEventSource, setVisible, stubEventSource } from "../test/fakeEventSource";
import { entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

const BASE = "/sites/1/collections/pages/entries";
const GET1 = `GET ${BASE}/e1`;
const PUT1 = `PUT ${BASE}/e1`;
const noSchedule = { publishAt: null, unpublishAt: null, failed: null };
const lang = (locale: string, id: string, status = "draft", over = {}) => ({ locale, id, status, changed: false, outdated: false, ...over });
const para = (text: string) => ({ id: "p0000001", type: "paragraph", data: { spans: [{ text }] } });

type E = Record<string, unknown>;
type Handler = (req: Request) => Response | Promise<Response>;

// A server of two entries, e1 (en, the default) and e2 (uk), whose writes check the version as the real one does.
function server(first: E = {}, second: E = {}, routes: Record<string, Handler> = {}) {
  const languages = [lang("en", "e1"), lang("uk", "e2")];
  const db: Record<string, E | null> = {
    e1: entryOf({ schedule: noSchedule, languages, ...first }),
    e2: entryOf({ id: "e2", locale: "uk", title: "Про нас", fields: { title: "Про нас" }, sourceLocale: "en", sourceVersion: 1, schedule: noSchedule, languages, ...second }),
  };
  let n = 1;
  const m = manifestOf(1);
  const fields = m.collections.pages.fields as { properties: Record<string, unknown> };
  m.collections.pages.fields = { ...fields, properties: { ...fields.properties, category: { type: "string", title: "Category", "x-openholm-shared": true } } } as never;
  const get = (id: string) => () => (db[id] ? json(db[id]) : problem(404, "not_found"));
  const put = (id: string) => async (req: Request) => {
    const b = (await req.json()) as E;
    if (b["version"] !== db[id]!["version"]) return problem(409, "conflict", { updatedByName: "Sam Rivera" });
    db[id] = { ...db[id]!, fields: { ...(db[id]!["fields"] as E), ...(b["fields"] as E) }, blocks: b["blocks"], version: `v${++n}` };
    return json(db[id]);
  };
  const api = mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    [GET1]: get("e1"),
    [PUT1]: put("e1"),
    [`GET ${BASE}/e2`]: get("e2"),
    [`PUT ${BASE}/e2`]: put("e2"),
    // Like the real one it takes no version and answers with the entry as it is now, whoever wrote it.
    [`DELETE ${BASE}/e1/schedule`]: () => {
      db["e1"] = { ...db["e1"]!, schedule: noSchedule };
      return json(db["e1"]);
    },
    [`POST ${BASE}/e1/unpublish`]: () => problem(409, "conflict", { updatedByName: "Sam Rivera" }),
    ...routes,
  });
  return {
    api,
    db,
    // Someone else changes an entry, and the stream says so.
    change(id: string, name: string, over: E) {
      db[id] = { ...db[id]!, updatedByName: "Sam Rivera", updatedAt: "2026-11-02T12:04:00Z", ...over, version: `v${++n}` };
      FakeEventSource.last.send({ name, type: "pages", doc: "d1", entry: id, version: `v${n}` });
    },
    restore(id: string, e: E) {
      db[id] = { ...e, version: `v${++n}` };
      FakeEventSource.last.send({ name: "content.saved", type: "pages", doc: "d1", entry: id, version: `v${n}` });
    },
    trash(id: string) {
      FakeEventSource.last.send({ name: "content.trashed", type: "pages", doc: "d1", entry: id, version: db[id]!["version"] });
      db[id] = null;
    },
  };
}

const live = { status: "published", publishedVersion: 1, live: { slug: "about" }, lastPublishedAt: "2026-11-02T12:04:00Z" };
const title = async () => (await screen.findByRole("textbox", { name: "Page title" })) as HTMLTextAreaElement;
const canvas = () => (screen.getByRole("textbox", { name: "Page content" }) as HTMLElement & { editor: Editor }).editor;
const saveNow = () => fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
// Longer than the grouping of signals and the read after it.
const settle = () => act(() => new Promise((r) => setTimeout(r, 700)));

async function open(path = "/c/pages/e1") {
  const app = renderApp(path);
  await screen.findByRole("textbox", { name: "Page title" });
  FakeEventSource.last.open();
  return app;
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  stubEventSource();
  setVisible(true);
});
afterEach(() => vi.unstubAllGlobals());

describe("an open page follows what happens elsewhere", () => {
  it("a scheduled page that went out reads Published without a reload", async () => {
    const s = server({ schedule: { ...noSchedule, publishAt: "2026-11-02T12:00:00Z" } });
    await open();
    expect(screen.getByText("Scheduled")).toBeTruthy();
    s.change("e1", "content.published", live);
    s.db["e1"] = { ...s.db["e1"]!, schedule: noSchedule };
    FakeEventSource.last.send({ name: "schedules.changed", type: "pages", entry: "e1" });
    expect(await screen.findByText("Published")).toBeTruthy();
    expect(screen.queryByText("Scheduled")).toBeNull();
    expect(screen.queryByText(/changed this page/)).toBeNull();
  });

  it("text, blocks and undo stay as they are while it is published", async () => {
    const s = server({ blocks: [para("One")] });
    await open();
    fireEvent.change(await title(), { target: { value: "About us" } });
    act(() => void canvas().commands.insertContentAt(1, "Zero "));
    s.change("e1", "content.published", live);
    expect(await screen.findByText("Changed")).toBeTruthy();
    expect((await title()).value).toBe("About us");
    expect(canvas().getText()).toBe("Zero One");
    saveNow();
    await screen.findByText(/^Saved/);
    expect(s.api.count(PUT1)).toBe(1); // with the new version at once
    act(() => void canvas().commands.undo());
    expect(canvas().getText()).toBe("One");
  });

  it("another draft and nothing typed: a notice, and Reload shows it", async () => {
    const s = server();
    await open();
    s.change("e1", "content.saved", { title: "Theirs", fields: { title: "Theirs" } });
    expect(await screen.findByText(/^Sam Rivera changed this page at/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Keep mine" })).toBeNull();
    expect((await title()).value).toBe("About");
    fireEvent.click(screen.getByRole("button", { name: "Reload" }));
    await waitFor(async () => expect((await title()).value).toBe("Theirs"));
    expect(screen.queryByText(/changed this page/)).toBeNull();
  });

  it("typing under the notice is a conflict, and nothing is sent", async () => {
    const s = server();
    await open();
    s.change("e1", "content.saved", { title: "Theirs", fields: { title: "Theirs" } });
    await screen.findByText(/changed this page/);
    fireEvent.change(await title(), { target: { value: "Mine" } });
    expect(await screen.findByRole("button", { name: "Keep mine" })).toBeTruthy();
    saveNow();
    await settle();
    expect(s.api.count(PUT1)).toBe(0);
  });

  it("the notice goes when the text is back to what is open", async () => {
    const s = server();
    await open();
    s.change("e1", "content.saved", { fields: { title: "Theirs" } });
    await screen.findByText(/changed this page/);
    s.change("e1", "content.saved", { fields: { title: "About" } });
    await waitFor(() => expect(screen.queryByText(/changed this page/)).toBeNull());
    fireEvent.change(await title(), { target: { value: "Mine" } });
    saveNow();
    await screen.findByText(/^Saved/);
  });

  it("another draft under my edits: the conflict banner at once", async () => {
    const s = server();
    await open();
    fireEvent.change(await title(), { target: { value: "Mine" } });
    s.change("e1", "content.saved", { fields: { title: "Theirs" } });
    expect(await screen.findByRole("button", { name: "Keep mine" })).toBeTruthy();
    expect((await title()).value).toBe("Mine");
    await settle();
    expect(s.api.count(PUT1)).toBe(0);
  });

  it("a page moved to the trash says so, though its version is the one open", async () => {
    const s = server();
    const { router } = await open();
    s.trash("e1");
    expect(await screen.findByText("This page was moved to the trash. Its text stays here until you leave.")).toBeTruthy();
    expect((await title()).value).toBe("About");
    expect(screen.queryByRole("button", { name: "Publish" })).toBeNull();
    // Nothing was typed, so nothing is asked on leaving.
    await act(() => router.navigate("/c/pages"));
    expect(router.state.location.pathname).toBe("/c/pages");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("my own save is not read again", async () => {
    const s = server();
    await open();
    const before = s.api.count(GET1);
    fireEvent.change(await title(), { target: { value: "Mine" } });
    saveNow();
    await screen.findByText(/^Saved/);
    FakeEventSource.last.send({ name: "content.saved", type: "pages", doc: "d1", entry: "e1", version: s.db["e1"]!["version"] });
    await settle();
    expect(s.api.count(GET1)).toBe(before);
  });

  it("an answer that a save overtook is dropped and asked again", async () => {
    let release: (() => void) | null = null;
    let hold = false;
    const s = server({}, {}, {});
    const plain = globalThis.fetch;
    vi.stubGlobal("fetch", async (input: Request) => {
      const res = await plain(input);
      if (hold && input.method === "GET" && input.url.endsWith("/entries/e1")) {
        hold = false;
        await new Promise<void>((r) => (release = r));
      }
      return res;
    });
    await open();
    hold = true;
    s.change("e1", "content.published", live);
    await waitFor(() => expect(release).not.toBeNull());
    fireEvent.change(await title(), { target: { value: "Mine" } });
    saveNow();
    await screen.findByText(/^Saved/);
    await act(async () => release!());
    await settle();
    expect(screen.queryByText(/changed this page/)).toBeNull();
    expect((await title()).value).toBe("Mine");
    fireEvent.change(await title(), { target: { value: "Mine 2" } });
    saveNow();
    await waitFor(() => expect((s.db["e1"]!["fields"] as E)["title"]).toBe("Mine 2"));
  });

  it("a read that fails changes nothing", async () => {
    const s = server();
    await open();
    s.db["e1"] = null;
    vi.stubGlobal("fetch", async () => problem(403, "forbidden"));
    FakeEventSource.last.send({ name: "content.published", type: "pages", doc: "d1", entry: "e1", version: "v9" });
    await settle();
    expect((await title()).value).toBe("About");
    expect(screen.queryByText(/trash/)).toBeNull();
  });

  it("a shared field changed in the default language shows in the translation, with no notice", async () => {
    const s = server({ fields: { title: "About", category: "Old" } }, { fields: { title: "Про нас", category: "Old" } });
    await open("/c/pages/e2");
    fireEvent.change(await title(), { target: { value: "Про нас!" } });
    s.db["e2"] = { ...s.db["e2"]!, fields: { title: "Про нас", category: "New" } }; // read from e1's row; e2's version stays
    s.change("e1", "content.saved", { fields: { title: "About", category: "New" } });
    expect(await screen.findByDisplayValue("New")).toBeTruthy();
    expect(screen.queryByText(/changed this page/)).toBeNull();
    expect((await title()).value).toBe("Про нас!");
    saveNow();
    await screen.findByText(/^Saved/);
    expect(s.api.bodies[`PUT ${BASE}/e2`]).toHaveLength(1);
    expect(s.api.bodies[`PUT ${BASE}/e2`]![0]).toMatchObject({ fields: { title: "Про нас!" } });
  });

  it("a source published again marks the open translation outdated", async () => {
    const s = server();
    await open("/c/pages/e2");
    expect(screen.queryByText("uk is outdated")).toBeNull();
    const languages = [lang("en", "e1", "published"), lang("uk", "e2", "draft", { outdated: true })];
    s.db["e2"] = { ...s.db["e2"]!, outdated: true, languages };
    s.change("e1", "content.published", { ...live, publishedVersion: 2, languages });
    expect(await screen.findByText("uk is outdated")).toBeTruthy();
  });

  const scheduled = { schedule: { ...noSchedule, publishAt: "2026-11-02T12:00:00Z" } };
  async function cancelSchedule() {
    fireEvent.click(screen.getByRole("button", { name: "More publish options" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Cancel schedule" }));
    await waitFor(() => expect(screen.queryByText("Scheduled")).toBeNull());
  }

  it("cancelling a schedule under the notice does not take their draft for mine", async () => {
    const s = server(scheduled);
    await open();
    s.change("e1", "content.saved", { fields: { title: "Theirs" } });
    await screen.findByText(/changed this page/);
    await cancelSchedule();
    FakeEventSource.last.send({ name: "schedules.changed", type: "pages", entry: "e1" });
    await settle();
    expect(screen.getByText(/changed this page/)).toBeTruthy();
    fireEvent.change(await title(), { target: { value: "Mine" } });
    saveNow();
    await settle();
    expect(screen.getByRole("button", { name: "Keep mine" })).toBeTruthy();
    expect(s.api.count(PUT1)).toBe(0);
  });

  it("cancelling a schedule before the signal of their save came tells of it", async () => {
    const s = server(scheduled);
    await open();
    s.db["e1"] = { ...s.db["e1"]!, fields: { title: "Theirs" }, version: "v77", updatedByName: "Sam Rivera" };
    await cancelSchedule();
    expect(await screen.findByText(/^Sam Rivera changed this page at/)).toBeTruthy();
    fireEvent.change(await title(), { target: { value: "Mine" } });
    saveNow();
    await settle();
    expect(s.api.count(PUT1)).toBe(0);
  });

  it("back from the trash: what was typed is saved", async () => {
    const s = server();
    await open();
    const was = s.db["e1"]!;
    fireEvent.change(await title(), { target: { value: "Mine" } });
    s.trash("e1");
    await screen.findByText(/moved to the trash/);
    s.restore("e1", was);
    await waitFor(() => expect(screen.queryByText(/moved to the trash/)).toBeNull());
    await waitFor(() => expect((s.db["e1"]!["fields"] as E)["title"]).toBe("Mine"));
    expect((await title()).value).toBe("Mine");
  });

  it("back from the trash with another text: a conflict, not a quiet Reload", async () => {
    const s = server();
    await open();
    const was = s.db["e1"]!;
    fireEvent.change(await title(), { target: { value: "Mine" } });
    s.trash("e1");
    await screen.findByText(/moved to the trash/);
    s.restore("e1", { ...was, fields: { title: "Theirs" } });
    expect(await screen.findByRole("button", { name: "Keep mine" })).toBeTruthy();
    await settle();
    expect(s.api.count(PUT1)).toBe(0);
  });

  it("back from the trash under a conflict: Keep mine still saves", async () => {
    const s = server();
    await open();
    fireEvent.change(await title(), { target: { value: "Mine" } });
    s.change("e1", "content.saved", { fields: { title: "Theirs" } });
    await screen.findByRole("button", { name: "Keep mine" });
    const was = s.db["e1"]!;
    s.trash("e1");
    await screen.findByText(/moved to the trash/);
    expect(screen.queryByRole("button", { name: "Keep mine" })).toBeNull();
    s.restore("e1", was);
    fireEvent.click(await screen.findByRole("button", { name: "Keep mine" }));
    await waitFor(() => expect((s.db["e1"]!["fields"] as E)["title"]).toBe("Mine"));
  });

  it("a refused Unpublish under the notice leaves one banner, and Keep mine settles it", async () => {
    const s = server(live);
    await open();
    s.change("e1", "content.saved", { fields: { title: "Theirs" }, changed: true });
    await screen.findByText(/changed this page/);
    fireEvent.click(screen.getByRole("button", { name: "More publish options" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: /^Unpublish/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Keep mine" }));
    await waitFor(() => expect(screen.queryByText(/changed this page/)).toBeNull());
    fireEvent.change(await title(), { target: { value: "Mine" } });
    saveNow();
    await settle();
    expect(screen.queryByText(/changed this page/)).toBeNull();
    expect((s.db["e1"]!["fields"] as E)["title"]).toBe("Mine");
  });

  it("a read that failed on the way is tried again", async () => {
    let broken = 0;
    const s = server();
    await open();
    const plain = globalThis.fetch;
    vi.stubGlobal("fetch", async (input: Request) => (input.url.endsWith("/entries/e1") && broken++ < 2 ? problem(502, "bad_gateway") : plain(input)));
    s.change("e1", "content.published", live);
    await waitFor(() => expect(screen.getByText("Published")).toBeTruthy(), { timeout: 6000 });
    expect(broken).toBe(3);
  }, 10_000);

  it("a page not created yet reads nothing", async () => {
    const s = server();
    await open("/c/pages/new");
    FakeEventSource.last.send({ name: "content.published", type: "pages", doc: "d1", entry: "e1", version: "v9" });
    await settle();
    expect(s.api.count(GET1)).toBe(0);
  });
});

describe("side by side follows too", () => {
  async function openSide() {
    renderApp("/c/pages/e2/translate");
    const row = await screen.findByRole("group", { name: "Title" });
    FakeEventSource.last.open();
    return within(row).getByRole("textbox", { name: "Title" }) as HTMLInputElement;
  }

  it("the source shows its new text; what is typed stays", async () => {
    const s = server();
    const field = await openSide();
    fireEvent.change(field, { target: { value: "Нове" } });
    s.change("e1", "content.saved", { title: "About us", fields: { title: "About us" } });
    expect(await screen.findByText("About us")).toBeTruthy();
    expect(field.value).toBe("Нове");
    expect(screen.queryByText(/changed this page/)).toBeNull();
  });

  it("another draft of the translation: the notice, or the conflict under edits", async () => {
    const s = server();
    const field = await openSide();
    s.change("e2", "content.saved", { fields: { title: "Чуже" } });
    expect(await screen.findByText(/^Sam Rivera changed this page at/)).toBeTruthy();
    expect(field.value).toBe("Про нас");
    fireEvent.change(field, { target: { value: "Моє" } });
    expect(await screen.findByRole("button", { name: "Keep mine" })).toBeTruthy();
  });

  it("back from the trash: what was typed is saved", async () => {
    const s = server();
    const field = await openSide();
    const was = s.db["e2"]!;
    fireEvent.change(field, { target: { value: "Моє" } });
    s.trash("e2");
    await screen.findByText(/moved to the trash/);
    s.restore("e2", was);
    await waitFor(() => expect((s.db["e2"]!["fields"] as E)["title"]).toBe("Моє"));
  });

  it("the translation went to the trash", async () => {
    const s = server();
    await openSide();
    s.trash("e2");
    expect(await screen.findByText(/^This page was moved to the trash/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Publish" })).toBeNull();
  });
});
