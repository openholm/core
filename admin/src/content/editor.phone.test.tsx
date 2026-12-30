import type { Editor } from "@tiptap/core";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { allPerms, entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp } from "../test/renderApp";

const LIST = "GET /sites/1/collections/pages/entries";
const ONE = "/sites/1/collections/pages/entries/e1";
type Routes = Parameters<typeof mockApi>[0];

const paragraph = (text: string, id = "p000000001") => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const lang = (locale: string, id: string) => ({ locale, id, status: "published", changed: false, outdated: false });
const live = { status: "published", changed: true, live: { slug: "about" }, publishedVersion: 1, lastPublishedAt: "2026-11-01T10:00:00Z", blocks: [paragraph("Hello")] };
const noSchedule = { publishAt: null, unpublishAt: null, failed: null };

function serve(entry: Record<string, unknown> = live, extra: Routes = {}, perms: Partial<typeof allPerms> = {}) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifestOf(1, false, perms)),
    [LIST]: () => json([entryOf(live)]),
    [`GET ${ONE}`]: () => json(entryOf(entry)),
    ...extra,
  });
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  setPhone(true);
});
afterEach(() => vi.unstubAllGlobals());

const text = () => screen.findByRole("textbox", { name: "Page content" });
const editor = () => (screen.getByRole("textbox", { name: "Page content" }) as HTMLElement & { editor: Editor }).editor;
async function menu(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "More actions" }));
  return screen.getAllByRole("menuitem").map((i) => i.textContent);
}
async function pick(user: ReturnType<typeof userEvent.setup>, name: string) {
  await menu(user);
  await user.click(screen.getByRole("menuitem", { name }));
}

describe("document on a phone: header and menu", () => {
  it("shows back, save state, Publish and ⋯, and no modes, tabs, details or media drawer button", async () => {
    serve();
    renderApp("/c/pages/e1");
    await text();
    expect(screen.getByRole("link", { name: "Back" })).toBeTruthy();
    // "Publish changes" is shortened.
    expect((screen.getByRole("button", { name: "Publish" }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.queryByRole("radio", { name: "Split" })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Media/ })).toBeNull();
    expect(screen.queryByRole("complementary")).toBeNull();
    expect(screen.queryByRole("tablist")).toBeNull();
    act(() => void editor().commands.insertContent("x"));
    expect(await screen.findByText("Saving…")).toBeTruthy();
  });

  it("⋯ lists the items in order, with the languages on top", async () => {
    serve({ ...live, languages: [lang("en", "e1"), lang("uk", "e2")] });
    renderApp("/c/pages/e1");
    await text();
    const user = userEvent.setup();
    expect(await menu(user)).toEqual(["Preview", "Page details and SEO", "Share preview", "Schedule…", "Publish with a note…", "History", "Discard changes", "Unpublish", "Move to trash…"]);
    const chips = within(document.querySelector<HTMLElement>("[data-sheet]")!).getByRole("group", { name: "Translations" });
    expect(within(chips).getAllByRole("button").map((b) => b.textContent)).toEqual(["en", "uk"]);
  });

  it("a scheduled document offers Publish now and Cancel schedule; the main button names its time", async () => {
    serve({ ...live, schedule: { ...noSchedule, publishAt: "2030-01-02T09:00:00Z" } });
    renderApp("/c/pages/e1");
    await text();
    const user = userEvent.setup();
    expect(screen.getByRole("button", { name: /^Scheduled 2030-01-02/ })).toBeTruthy();
    expect(await menu(user)).toEqual(["Preview", "Page details and SEO", "Share preview", "Publish now", "Cancel schedule", "Publish with a note…", "History", "Discard changes", "Unpublish", "Move to trash…"]);
  });

  it("offers only what the role may do", async () => {
    serve({ ...live, changed: false }, {}, { publish: false, delete: false });
    renderApp("/c/pages/e1");
    await text();
    const user = userEvent.setup();
    expect(screen.queryByRole("button", { name: "Publish" })).toBeNull();
    expect(await menu(user)).toEqual(["Preview", "Page details and SEO", "Share preview", "History"]);
  });

  it("Publish with a note asks for it on a screen and sends it", async () => {
    const api = serve(live, { [`POST ${ONE}/publish`]: () => json(entryOf({ ...live, changed: false })) });
    renderApp("/c/pages/e1");
    await text();
    const user = userEvent.setup();
    await pick(user, "Publish with a note…");
    const dialog = screen.getByRole("dialog", { name: "Publish this page" });
    await user.type(within(dialog).getByRole("textbox"), "New price");
    await user.click(within(dialog).getByRole("button", { name: "Publish now" }));
    await waitFor(() => expect(api.count(`POST ${ONE}/publish`)).toBe(1));
    expect(JSON.stringify(api.bodies[`POST ${ONE}/publish`])).toContain("New price");
  });

  it("the arrow goes to the document list, also when the editor was opened by its address", async () => {
    serve();
    const { router } = renderApp("/c/pages/e1");
    await text();
    await userEvent.setup().click(screen.getByRole("link", { name: "Back" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
  });

  it("a document that is not there still has a way back", async () => {
    serve(live, { [`GET ${ONE}`]: () => problem(404, "not_found") });
    renderApp("/c/pages/e1");
    expect((await screen.findByRole("link", { name: "Back" })).getAttribute("href")).toBe("/c/pages");
  });
});

describe("document on a phone: details", () => {
  const broken = { ...live, issues: [{ pointer: "/fields/title", message: "Title is too long" }, { pointer: "/fields/seo/title", message: "SEO title is odd" }] };

  it("Publish with known problems opens the checklist and sends no publish request", async () => {
    const api = serve(broken);
    renderApp("/c/pages/e1");
    await text();
    await userEvent.setup().click(screen.getByRole("button", { name: "Publish" }));
    const details = await screen.findByRole("dialog", { name: "Page details" });
    expect(within(details).getByRole("list", { name: "Publish checklist" }).textContent).toContain("Title is too long");
    expect(api.count(`POST ${ONE}/publish`)).toBe(0);
  });

  it("Publish right after the problem was fixed saves first, then publishes", async () => {
    let saved = 0;
    const api = serve(broken, {
      [`PATCH ${ONE}`]: () => json(entryOf({ ...live, version: `s${++saved}` })),
      [`PUT ${ONE}`]: () => json(entryOf({ ...live, version: `s${++saved}` })),
      [`POST ${ONE}/publish`]: () => json(entryOf({ ...live, changed: false })),
    });
    renderApp("/c/pages/e1");
    await text();
    act(() => void editor().commands.insertContent("Better. "));
    await userEvent.setup().click(screen.getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(api.count(`POST ${ONE}/publish`)).toBe(1));
    expect(saved).toBe(1);
    expect(screen.queryByRole("dialog", { name: "Page details" })).toBeNull();
  });

  it("a publish the server refuses opens the checklist with its problems", async () => {
    serve(live, { [`POST ${ONE}/publish`]: () => problem(422, "invalid", { errors: [{ location: "/fields/title", message: "Title is taken" }] }) });
    renderApp("/c/pages/e1");
    await text();
    await userEvent.setup().click(screen.getByRole("button", { name: "Publish" }));
    const details = await screen.findByRole("dialog", { name: "Page details" });
    expect(within(details).getByRole("list", { name: "Publish checklist" }).textContent).toContain("Title is taken");
  });

  it("Go to a field of the document closes the details and focuses the field", async () => {
    serve(broken);
    renderApp("/c/pages/e1");
    await text();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Publish" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Page details" })).getAllByRole("button", { name: "Go to" })[0]!);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "Page title" })));
  });

  it("Go to a field of the details stays there and focuses it", async () => {
    serve(broken);
    renderApp("/c/pages/e1");
    await text();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Publish" }));
    const details = await screen.findByRole("dialog", { name: "Page details" });
    await user.click(within(details).getAllByRole("button", { name: "Go to" })[1]!);
    await waitFor(() => expect((document.activeElement as HTMLElement).dataset["pointer"]).toBe("/fields/seo/title"));
    expect(screen.getByRole("dialog", { name: "Page details" })).toBeTruthy();
  });

  it("Back closes the details, a second Back leaves the document once", async () => {
    serve();
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: /About/ }));
    await text();
    await pick(user, "Page details and SEO");
    await screen.findByRole("dialog", { name: "Page details" });
    // Pressed twice in a row.
    await act(async () => {
      await router.navigate(-1);
      await router.navigate(-1);
    });
    expect(router.state.location.pathname).toBe("/c/pages");
    expect(router.state.historyAction).toBe("POP");
  });

  it("the arrow of the details closes them once, however often it is tapped", async () => {
    serve();
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: /About/ }));
    await text();
    await pick(user, "Page details and SEO");
    const back = within(await screen.findByRole("dialog", { name: "Page details" })).getByRole("button", { name: "Back" });
    act(() => {
      back.click();
      back.click();
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(router.state.location.pathname).toBe("/c/pages/e1");
  });
});

describe("document on a phone: preview", () => {
  const SITE = "http://site.localhost:8080";
  const expiresAt = () => new Date(Date.now() + 3600_000).toISOString().replace(/\.\d+Z$/, "Z");

  it("a tap on a block returns to the editor at that block; the page is told to show no block buttons", async () => {
    serve(live, { [`POST ${ONE}/preview`]: () => json({ url: `${SITE}/_preview/tok1`, expiresAt: expiresAt() }, 201) });
    renderApp("/c/pages/e1");
    await text();
    const user = userEvent.setup();
    act(() => void editor().commands.setTextSelection(2));
    await pick(user, "Preview");
    const layer = await screen.findByRole("dialog", { name: "Preview" });
    const frame = (await within(layer).findByTitle("Website preview")) as HTMLIFrameElement;
    expect(within(layer).queryByRole("radio")).toBeNull();
    const posted = vi.spyOn(frame.contentWindow!, "postMessage");
    const from = (data: unknown) => act(() => void window.dispatchEvent(new MessageEvent("message", { data, origin: SITE, source: frame.contentWindow })));
    from({ kind: "openholm-ready", marks: 1 });
    expect(posted.mock.calls.map(([m]) => m as { kind: string; actions?: boolean }).filter((m) => m.kind === "openholm-highlight").every((m) => m.actions === false)).toBe(true);
    act(() => frame.focus());
    from({ kind: "openholm-select", block: "p000000001" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(editor().state.selection.$from.node(1).attrs["id"]).toBe("p000000001");
  });

  it("has the theme of a theme test at the top of the preview, and keeps it over closing it", async () => {
    const themes = [{ id: "docs", name: "Docs" }, { id: "kit", name: "Console kit" }];
    const manifest = manifestOf(1);
    serve(live, {
      "GET /sites/1/manifest": () => json({ ...manifest, site: { ...manifest.site, themes } }),
      [`POST ${ONE}/preview`]: () => json({ url: `${SITE}/_preview/tok1`, expiresAt: expiresAt() }, 201),
    });
    renderApp("/c/pages/e1");
    await text();
    const user = userEvent.setup();
    await pick(user, "Preview");
    let layer = await screen.findByRole("dialog", { name: "Preview" });
    const frame = await within(layer).findByTitle("Website preview");
    const select = within(layer).getByRole("combobox", { name: "Theme" });
    expect(select.compareDocumentPosition(frame) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.selectOptions(select, "kit");
    expect(frame.getAttribute("src")).toBe(`${SITE}/_preview/tok1?theme=kit`);
    await user.click(within(layer).getByRole("button", { name: "Back" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await pick(user, "Preview");
    layer = await screen.findByRole("dialog", { name: "Preview" });
    const again = await within(layer).findByTitle("Website preview");
    expect(again.getAttribute("src")).toBe(`${SITE}/_preview/tok1?theme=kit`);
  });
});
