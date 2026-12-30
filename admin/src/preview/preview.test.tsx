import { readFileSync } from "node:fs";
import type { Editor } from "@tiptap/core";
import { NodeSelection } from "@tiptap/pm/state";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { allPerms, entryOf, manifestOf, meOf } from "../test/fixtures";
import { paragraphSchema } from "../test/schemas";
import { json, mockApi, noContent } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import { listen } from "./bridge";

const SITE = "http://site.localhost:8080";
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

const paragraph = (text: string, id: string) => ({ id, type: "paragraph", data: { spans: [{ text }] } });
const hero = (title: string, id: string) => ({ id, type: "hero", data: { title } });

const inAnHour = () => new Date(Date.now() + 3600_000).toISOString().replace(/\.\d+Z$/, "Z");
const panel = (token = "tok1") => json({ url: `${SITE}/_preview/${token}`, expiresAt: inAnHour() }, 201);

function canvas() {
  return (screen.getByRole("textbox", { name: "Page content" }) as HTMLElement & { editor: Editor }).editor;
}

function frame() {
  return screen.getByTitle("Website preview") as HTMLIFrameElement;
}

// A message the preview page posts to the admin.
function fromSite(data: unknown, { origin = SITE, source }: { origin?: string; source?: Window | null } = {}) {
  act(() => {
    window.dispatchEvent(new MessageEvent("message", { data, origin, source: source === undefined ? frame().contentWindow : source }));
  });
}

// A click on a block in the page: the frame takes the focus, then the bridge reports the block.
function clickInPage(block: string) {
  act(() => frame().focus());
  fromSite({ kind: "openholm-select", block });
}

// The frame shows the panel link and its bridge listener is in place (effects flushed).
async function framed(token = "tok1") {
  await waitFor(() => expect(frame().getAttribute("src")).toBe(`${SITE}/_preview/${token}`));
  await act(async () => {});
}

async function openSplit() {
  await screen.findByRole("textbox", { name: "Page content" });
  fireEvent.click(screen.getByRole("radio", { name: "Split" }));
  await framed();
}

beforeEach(() => localStorage.clear());
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// The page's own script, run in this window with a stand-in for the admin around it.
describe("bridge.js", () => {
  const parent = Object.getOwnPropertyDescriptor(window, "parent")!;
  const posted = vi.fn();
  let listeners: [EventTarget, string, EventListener, unknown][] = [];

  beforeEach(() => {
    posted.mockReset();
    const script = document.createElement("script");
    script.setAttribute("data-admin-origin", "http://admin.localhost");
    Object.defineProperty(document, "currentScript", { configurable: true, value: script });
    Object.defineProperty(window, "parent", { configurable: true, value: { postMessage: posted } });
    for (const target of [document, window]) {
      const add = target.addEventListener.bind(target);
      vi.spyOn(target, "addEventListener").mockImplementation((type: string, fn: unknown, opts?: unknown) => {
        listeners.push([target, type, fn as EventListener, opts]);
        add(type, fn as EventListener, opts as boolean);
      });
    }
    new Function(readFileSync("../preview/bridge.js", "utf8"))();
    document.body.innerHTML = `<h1 data-openholm-field="/title"><a href="/x"><b id="entry">Page</b></a></h1>
      <div data-openholm-block="b1"><section><h2 data-openholm-field="/items/0/title"><i id="marked">Title</i></h2><p id="plain">Text</p>
      <div data-openholm-field="/form"><div data-openholm-block="b2"><p id="nested">Form</p></div></div></section></div><p id="none">-</p>
      <div data-openholm-block="r1-g1"><p id="inglobal">From a global block</p></div>`;
  });
  afterEach(() => {
    for (const [target, type, fn, opts] of listeners) target.removeEventListener(type, fn, opts as boolean);
    listeners = [];
    Reflect.deleteProperty(document, "currentScript");
    Object.defineProperty(window, "parent", parent);
    document.body.innerHTML = "";
  });

  it.each([
    ["marked", { kind: "openholm-select", block: "b1", field: "/items/0/title" }],
    ["plain", { kind: "openholm-select", block: "b1" }],
    ["nested", { kind: "openholm-select", block: "b2" }],
    // A block of a global block carries "<reference>-<its own id>": the click names the reference on the page.
    ["inglobal", { kind: "openholm-select", block: "r1" }],
    ["entry", { kind: "openholm-field", field: "/title" }],
  ])("a click on %s names what was clicked", (id, message) => {
    const followed = fireEvent.click(document.getElementById(id)!);
    expect(posted.mock.calls).toEqual([[message, "http://admin.localhost"]]);
    expect(followed).toBe(false);
  });

  it("a click outside every mark says nothing", () => {
    fireEvent.click(document.getElementById("none")!);
    expect(posted).not.toHaveBeenCalled();
  });
});

describe("bridge", () => {
  afterEach(() => document.querySelectorAll("body > iframe").forEach((f) => f.remove()));

  function setup() {
    const own = document.createElement("iframe");
    const other = document.createElement("iframe");
    document.body.append(own, other);
    const handlers = { onReady: vi.fn(), onSelect: vi.fn(), onScroll: vi.fn(), onAction: vi.fn(), onField: vi.fn() };
    const stop = listen(own, SITE, handlers);
    const post = (data: unknown, origin: string, source: Window | null) => window.dispatchEvent(new MessageEvent("message", { data, origin, source }));
    return { own, other, handlers, stop, post };
  }

  it("bridge ignores other origins and sources", () => {
    const { own, other, handlers, stop, post } = setup();
    const msg = { kind: "openholm-select", block: "p1" };
    const action = { kind: "openholm-action", action: "delete", block: "p1" };
    post(action, "http://evil.localhost:8080", own.contentWindow);
    post(action, SITE, other.contentWindow);
    expect(handlers.onAction).not.toHaveBeenCalled();
    post(msg, "http://evil.localhost:8080", own.contentWindow);
    post(msg, "http://admin.localhost:5173", own.contentWindow);
    post(msg, SITE, other.contentWindow);
    post(msg, SITE, window);
    post(msg, SITE, null);
    expect(handlers.onSelect).not.toHaveBeenCalled();
    expect(handlers.onField).not.toHaveBeenCalled();

    post(msg, SITE, own.contentWindow);
    expect(handlers.onSelect).toHaveBeenCalledExactlyOnceWith("p1", undefined);

    stop();
    post(msg, SITE, own.contentWindow);
    expect(handlers.onSelect).toHaveBeenCalledOnce();
  });

  it("passes a field with its block, and a field of the entry", () => {
    const { own, handlers, post } = setup();
    post({ kind: "openholm-select", block: "p1", field: "/items/0/title" }, SITE, own.contentWindow);
    expect(handlers.onSelect).toHaveBeenCalledExactlyOnceWith("p1", "/items/0/title");
    post({ kind: "openholm-field", field: "/title" }, "http://evil.localhost:8080", own.contentWindow);
    expect(handlers.onField).not.toHaveBeenCalled();
    post({ kind: "openholm-field", field: "/title" }, SITE, own.contentWindow);
    expect(handlers.onField).toHaveBeenCalledExactlyOnceWith("/title");
  });

  it("bridge ignores unknown shapes", () => {
    const { own, handlers, post } = setup();
    const send = (data: unknown) => post(data, SITE, own.contentWindow);
    for (const bad of [
      null,
      "openholm-select",
      ["openholm-select", "p1"],
      { kind: "openholm-select" },
      { kind: "openholm-select", block: 7 },
      { kind: "openholm-select", block: "" },
      { kind: "openholm-select", block: "p1", html: "<b>x</b>" },
      { kind: "openholm-highlight", block: "p1" },
      { kind: "openholm-action", action: "delete" },
      { kind: "openholm-action", action: "explode", block: "p1" },
      { kind: "openholm-action", action: "delete", block: "p1", extra: 1 },
      { kind: "openholm-select", block: "p1", action: "delete" },
      { kind: "openholm-select", block: "p1", field: "" },
      { kind: "openholm-select", block: "p1", field: "title" },
      { kind: "openholm-select", block: "p1", field: 1 },
      { kind: "openholm-select", block: "p1", field: undefined },
      { kind: "openholm-select", block: "p1", field: "/" + "x".repeat(512) },
      { kind: "openholm-select", block: "p1", field: "/title", extra: 1 },
      { kind: "openholm-field" },
      { kind: "openholm-field", field: "title" },
      { kind: "openholm-field", field: "/title", block: "p1" },
      { kind: "openholm-ready", marks: -1 },
      { kind: "openholm-ready", marks: 1.5 },
      { kind: "openholm-ready", marks: "3" },
      { kind: "openholm-scroll", y: Number.NaN },
      { kind: "openholm-scroll", y: "10" },
      { kind: "openholm-navigate", url: "https://example.com" },
    ]) {
      send(bad);
    }
    expect(handlers.onSelect).not.toHaveBeenCalled();
    expect(handlers.onField).not.toHaveBeenCalled();
    expect(handlers.onReady).not.toHaveBeenCalled();
    expect(handlers.onScroll).not.toHaveBeenCalled();

    expect(handlers.onAction).not.toHaveBeenCalled();

    send({ kind: "openholm-ready", marks: 3 });
    send({ kind: "openholm-scroll", y: 120 });
    send({ kind: "openholm-action", action: "move", block: "p1" });
    expect(handlers.onAction).toHaveBeenCalledExactlyOnceWith("move", "p1");
    expect(handlers.onReady).toHaveBeenCalledExactlyOnceWith(3);
    expect(handlers.onScroll).toHaveBeenCalledExactlyOnceWith(120);
  });
});

describe("preview in the editor", () => {
  it("frames the draft in a sandbox that cannot navigate the admin", async () => {
    const api = signedIn({ ["GET " + ONE]: () => json(entryOf()), ["POST " + ONE + "/preview"]: () => panel() });
    renderApp("/c/pages/e1");
    await openSplit();
    expect(api.bodies["POST " + ONE + "/preview"]).toEqual([{ kind: "panel", ttl: "1h" }]);
    expect(frame().getAttribute("sandbox")).toBe("allow-scripts allow-same-origin");
    expect(screen.getByText("Loading the website…")).toBeTruthy();
    fromSite({ kind: "openholm-ready", marks: 0 });
    expect(screen.queryByText("Loading the website…")).toBeNull();
    // A theme without block marks: clicks there cannot select anything.
    expect(screen.getByText("Clicking here doesn't select blocks — edit from the form")).toBeTruthy();
  });

  it("select from preview selects the canvas block", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One", "p1"), hero("Big", "h1"), paragraph("Two", "p2")] })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    fromSite({ kind: "openholm-ready", marks: 3 });
    expect(screen.queryByText(/doesn't select blocks/)).toBeNull();
    const posted = vi.spyOn(frame().contentWindow!, "postMessage");

    clickInPage("p2");
    await waitFor(() => expect(canvas().state.selection.$from.index(0)).toBe(2));
    // The block picked in the canvas is outlined in the preview.
    await waitFor(() => expect(posted).toHaveBeenCalledWith({ kind: "openholm-highlight", block: "p2", label: "Paragraph", actions: true }, SITE));
    // The block picked in the preview carries the ring and says so.
    expect(screen.getByText("Selected in preview")).toBeTruthy();

    // A card is selected and opened.
    clickInPage("h1");
    await waitFor(() => expect(canvas().state.selection).toBeInstanceOf(NodeSelection));
    expect((canvas().state.selection as NodeSelection).node.attrs["id"]).toBe("h1");
    expect(await screen.findByRole("button", { name: "Collapse Hero" })).toBeTruthy();

    // An id the page does not have changes nothing.
    clickInPage("[data-x]");
    expect((canvas().state.selection as NodeSelection).node.attrs["id"]).toBe("h1");
  });

  it("a click in full preview opens the block in split", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One", "p1"), paragraph("Two", "p2")] })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
    await screen.findByRole("textbox", { name: "Page content" });
    fireEvent.click(screen.getByRole("radio", { name: "Preview" }));
    await framed();
    expect(screen.queryByRole("textbox", { name: "Page content" })).toBeNull();
    fromSite({ kind: "openholm-ready", marks: 2 });
    clickInPage("p2");
    await waitFor(() => expect((screen.getByRole("radio", { name: "Split" }) as HTMLElement).getAttribute("aria-checked")).toBe("true"));
    await waitFor(() => expect(canvas().state.selection.$from.index(0)).toBe(1));

    // Esc in full preview goes back to editing.
    fireEvent.click(screen.getByRole("radio", { name: "Preview" }));
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.getByRole("radio", { name: "Edit" }).getAttribute("aria-checked")).toBe("true");
  });

  it("reloads after autosave", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => json(entryOf({ version: "v2" })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    fromSite({ kind: "openholm-ready", marks: 1 });
    fromSite({ kind: "openholm-scroll", y: 240 });
    const loads = vi.spyOn(frame(), "setAttribute");

    const title = screen.getByRole("textbox", { name: "Page title" });
    fireEvent.change(title, { target: { value: "About us" } });
    fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
    await screen.findByText(/^Saved \d\d:\d\d$/);

    expect(await screen.findByText("Updating…")).toBeTruthy();
    expect(loads).toHaveBeenCalledWith("src", `${SITE}/_preview/tok1`);
    // The same token: a reload asks the server for nothing new.
    expect(api.count("POST " + ONE + "/preview")).toBe(1);

    // jsdom gives the reloaded frame a new window object (a browser keeps the same one).
    const posted = vi.spyOn(frame().contentWindow!, "postMessage");
    fromSite({ kind: "openholm-ready", marks: 1 });
    expect(screen.queryByText("Updating…")).toBeNull();
    expect(posted).toHaveBeenCalledWith({ kind: "openholm-scroll-to", y: 240 }, SITE);
  });

  it("renews the panel token before it expires", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let n = 0;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["POST " + ONE + "/preview"]: () => panel(`tok${++n}`),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(54 * 60_000);
    });
    expect(api.count("POST " + ONE + "/preview")).toBe(1);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2 * 60_000);
    });
    await waitFor(() => expect(frame().getAttribute("src")).toBe(`${SITE}/_preview/tok2`));
  });

  it("remembers the split width per content type", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf()), ["POST " + ONE + "/preview"]: () => panel() });
    renderApp("/c/pages/e1");
    await openSplit();
    const divider = screen.getByRole("separator", { name: "Resize preview" });
    expect(divider.getAttribute("aria-valuenow")).toBe("45");
    fireEvent.keyDown(divider, { key: "ArrowLeft" });
    expect(divider.getAttribute("aria-valuenow")).toBe("40");
    expect(localStorage.getItem("openholm.split.pages")).toBe("40");
  });

  it("switches device widths", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf()), ["POST " + ONE + "/preview"]: () => panel() });
    renderApp("/c/pages/e1");
    await openSplit();
    expect(frame().style.width).toBe("1280px");
    fireEvent.click(screen.getByRole("radio", { name: "Mobile" }));
    expect(frame().style.width).toBe("390px");
    fireEvent.click(screen.getByRole("radio", { name: "Tablet" }));
    expect(frame().style.width).toBe("768px");
  });
});

describe("preview hardening", () => {
  it("ignores openholm-select from a frame the user did not click into", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One", "p1"), hero("Big", "h1")] })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    fromSite({ kind: "openholm-ready", marks: 2 });
    const title = screen.getByRole("textbox", { name: "Page title" }) as HTMLTextAreaElement;
    title.focus();

    // A page script posting on its own: the focus stays in the title, no card is selected or opened.
    fromSite({ kind: "openholm-select", block: "h1" });
    fromSite({ kind: "openholm-select", block: "h1" });
    expect(document.activeElement).toBe(title);
    expect(canvas().state.selection).not.toBeInstanceOf(NodeSelection);
    expect(screen.queryByRole("button", { name: "Collapse Hero" })).toBeNull();

    // After one real click the canvas has the focus, so the frame must be clicked again for the next one.
    clickInPage("h1");
    await waitFor(() => expect(canvas().state.selection).toBeInstanceOf(NodeSelection));
    expect(document.activeElement).not.toBe(frame());
  });

  it("renews a due token before reloading, and when the tab comes back", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let n = 0;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => json(entryOf({ version: "v2" })),
      ["POST " + ONE + "/preview"]: () => panel(`tok${++n}`),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    fromSite({ kind: "openholm-ready", marks: 1 });
    const loads = vi.spyOn(frame(), "setAttribute");
    // The computer sleeps: the clock jumps and no timer runs.
    vi.setSystemTime(Date.now() + 56 * 60_000);

    const title = screen.getByRole("textbox", { name: "Page title" });
    fireEvent.change(title, { target: { value: "About us" } });
    fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
    await screen.findByText(/^Saved \d\d:\d\d$/);
    await framed("tok2");
    expect(loads).not.toHaveBeenCalledWith("src", `${SITE}/_preview/tok1`);

    vi.setSystemTime(Date.now() + 56 * 60_000);
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    await framed("tok3");
    expect(api.count("POST " + ONE + "/preview")).toBe(3);
  });

  it("stops showing Updating when a page without the bridge loads", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["PUT " + ONE]: () => json(entryOf({ version: "v2" })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    fireEvent.load(frame());
    expect(screen.queryByText("Loading the website…")).toBeNull();

    const title = screen.getByRole("textbox", { name: "Page title" });
    fireEvent.change(title, { target: { value: "About us" } });
    fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
    expect(await screen.findByText("Updating…")).toBeTruthy();
    // "This preview link has expired" or an error page: no openholm-ready, only the load event.
    fireEvent.load(frame());
    expect(screen.queryByText("Updating…")).toBeNull();
  });

  it("keeps the panel link when leaving Split and coming back", async () => {
    const api = signedIn({ ["GET " + ONE]: () => json(entryOf()), ["POST " + ONE + "/preview"]: () => panel() });
    renderApp("/c/pages/e1");
    await openSplit();
    fireEvent.click(screen.getByRole("radio", { name: "Edit" }));
    expect(screen.queryByTitle("Website preview")).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: "Split" }));
    await framed();
    expect(api.count("POST " + ONE + "/preview")).toBe(1);
  });

  it("does not renew every 30 s when the expiry cannot be read", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["POST " + ONE + "/preview"]: () => json({ url: `${SITE}/_preview/tok1`, expiresAt: "soon" }, 201),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10 * 60_000);
    });
    expect(api.count("POST " + ONE + "/preview")).toBe(1);
  });

  it("says to reload the admin when its policy refuses the site's frame", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf()), ["POST " + ONE + "/preview"]: () => panel() });
    renderApp("/c/pages/e1");
    await openSplit();
    const violation = (uri: string) =>
      act(() => {
        document.dispatchEvent(Object.assign(new Event("securitypolicyviolation"), { effectiveDirective: "frame-src", violatedDirective: "frame-src", blockedURI: uri }));
      });
    // Another origin's refusal is not this preview's.
    violation("https://elsewhere.example/x");
    expect(screen.queryByText("Reload the admin to preview this site.")).toBeNull();
    violation(`${SITE}/_preview/tok1`);
    expect(await screen.findByText("Reload the admin to preview this site.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Reload" })).toBeTruthy();
  });

  it("refuses to frame a page at the admin's own origin", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["POST " + ONE + "/preview"]: () => json({ url: `${window.location.origin}/_preview/tok1`, expiresAt: inAnHour() }, 201),
    });
    renderApp("/c/pages/e1");
    await screen.findByRole("textbox", { name: "Page content" });
    fireEvent.click(screen.getByRole("radio", { name: "Split" }));
    expect(await screen.findByText(/This preview would run at the admin's own address/)).toBeTruthy();
    expect(screen.queryByTitle("Website preview")).toBeNull();
  });
});

describe("split layout and preview block actions", () => {
  // An action from the tag the bridge draws on the selected block, right after a click into the page.
  function actInPage(action: string, block: string) {
    act(() => frame().focus());
    fromSite({ kind: "openholm-action", action, block });
  }

  it("split uses two columns and the rail", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One", "p1")] })), ["POST " + ONE + "/preview"]: () => panel() });
    renderApp("/c/pages/e1");
    await openSplit();
    // Split's editor shows only the heading above the blocks; the meta line and the lead belong to Edit.
    expect(screen.getByRole("textbox", { name: "Page title" })).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "Page description" })).toBeNull();
    expect(screen.getAllByText("site.test/about")).toHaveLength(1);
    // Editor | separator | preview | rail: the full document panel is not a third column.
    expect(screen.getByRole("textbox", { name: "Page content" })).toBeTruthy();
    expect(screen.getByRole("separator", { name: "Resize preview" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "Website preview" })).toBeTruthy();
    expect(screen.queryByRole("complementary", { name: "Page details" })).toBeNull();
    const rail = screen.getByRole("complementary", { name: "Page details (collapsed)" });
    // The Split rail; Translations only on a site with more than one language (this entry has none).
    expect(within(rail).getAllByRole("button").map((b) => b.getAttribute("aria-label"))).toEqual(["Document properties", "SEO", "History", "Publish checklist"]);
    // The header's own "open in new window" belongs to Edit; Split has it in the preview toolbar.
    expect(screen.queryByRole("button", { name: "Open preview in new window" })).toBeNull();
    expect(screen.getByRole("button", { name: "Open in new window" })).toBeTruthy();
  });

  it("preview toolbar shows the URL without the token", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf()), ["POST " + ONE + "/preview"]: () => panel("secret-token") });
    renderApp("/c/pages/e1");
    await screen.findByRole("textbox", { name: "Page content" });
    fireEvent.click(screen.getByRole("radio", { name: "Split" }));
    await framed("secret-token");
    const region = screen.getByRole("region", { name: "Website preview" });
    // The site's host, as in the canvas meta line (Edit).
    expect(within(region).getByText("site.test/about")).toBeTruthy();
    expect(within(region).getByText("Draft preview")).toBeTruthy();
    expect(within(region).getByRole("button", { name: "Share" })).toBeTruthy();
    // The token is only in the frame's address, never on screen.
    expect(region.textContent).not.toContain("secret-token");
    expect(within(region).getByRole("radio", { name: "Desktop" }).textContent).toBe("");
  });

  it("openholm-action delete asks before deleting", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One", "p1"), hero("Big", "h1"), paragraph("Two", "p2")] })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    fromSite({ kind: "openholm-ready", marks: 3 });
    const user = userEvent.setup();
    // The tag is on the block clicked in the page.
    clickInPage("h1");
    await waitFor(() => expect(canvas().state.selection).toBeInstanceOf(NodeSelection));

    actInPage("delete", "h1");
    let dialog = await screen.findByRole("dialog", { name: "Delete this block?" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(canvas().state.doc.childCount).toBe(3);

    actInPage("delete", "h1");
    dialog = await screen.findByRole("dialog", { name: "Delete this block?" });
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(canvas().state.doc.childCount).toBe(2));
    expect(canvas().state.doc.child(1).attrs["id"]).toBe("p2");
  });

  it("openholm-action insert-above opens the slash menu and move opens the block menu", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One", "p1"), paragraph("Two", "p2")] })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    fromSite({ kind: "openholm-ready", marks: 2 });

    clickInPage("p2");
    await waitFor(() => expect(canvas().state.selection.$from.index(0)).toBe(1));
    actInPage("insert-above", "p2");
    expect(await screen.findByRole("listbox", { name: "Insert a block" })).toBeTruthy();
    expect(canvas().state.doc.child(1).textContent).toBe("/");
    expect(canvas().state.doc.child(2).attrs["id"]).toBe("p2");

    clickInPage("p1");
    await waitFor(() => expect(canvas().state.selection.$from.index(0)).toBe(0));
    actInPage("move", "p1");
    expect(await screen.findByRole("menu", { name: "Actions for Paragraph" })).toBeTruthy();
    expect(canvas().state.selection.$from.index(0)).toBe(0);
  });

  it("openholm-action acts only on the block the tag is on", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One", "p1"), hero("Big", "h1")] })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    fromSite({ kind: "openholm-ready", marks: 2 });
    clickInPage("p1");
    await waitFor(() => expect(canvas().state.selection.$from.index(0)).toBe(0));
    // A page script naming another block: nothing to confirm.
    actInPage("delete", "h1");
    await act(async () => {});
    expect(screen.queryByRole("dialog")).toBeNull();
    actInPage("delete", "p1");
    expect(await screen.findByRole("dialog", { name: "Delete this block?" })).toBeTruthy();
  });

  it("read-only users get a tag with the label only, and their actions are ignored", async () => {
    signedIn(
      {
        ["GET " + ONE]: () => json(entryOf({ createdBy: 99, blocks: [paragraph("One", "p1"), hero("Big", "h1")] })),
        ["POST " + ONE + "/preview"]: () => panel(),
      },
      { edit: false, editOwn: true, delete: false, publish: false },
    );
    renderApp("/c/pages/e1");
    await openSplit();
    fromSite({ kind: "openholm-ready", marks: 2 });
    const posted = vi.spyOn(frame().contentWindow!, "postMessage");
    clickInPage("h1");
    await waitFor(() => expect(posted).toHaveBeenCalledWith({ kind: "openholm-highlight", block: "h1", label: "Hero", actions: false }, SITE));
    for (const action of ["delete", "insert-above", "move"]) actInPage(action, "h1");
    await act(async () => {});
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("listbox", { name: "Insert a block" })).toBeNull();
    expect(screen.queryByRole("menu")).toBeNull();
    expect(canvas().state.doc.childCount).toBe(2);
  });

  it("openholm-action ignored without a click into the frame", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("One", "p1"), hero("Big", "h1")] })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
    await openSplit();
    fromSite({ kind: "openholm-ready", marks: 2 });
    for (const action of ["delete", "insert-above", "move"]) fromSite({ kind: "openholm-action", action, block: "h1" });
    await act(async () => {});
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("listbox", { name: "Insert a block" })).toBeNull();
    expect(screen.queryByRole("menu")).toBeNull();
    expect(canvas().state.doc.childCount).toBe(2);
  });
});

describe("share links", () => {
  const PREVIEWS = "GET " + ONE + "/previews";
  const share = (id: string, over: Record<string, unknown> = {}) => ({
    id,
    createdAt: "2026-11-15T10:00:00Z",
    createdBy: 7,
    createdByName: "Alex Doe",
    expiresAt: "2026-11-18T10:00:00Z",
    ...over,
  });

  it("share dialog creates and revokes", async () => {
    let links = [share("s1")];
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      [PREVIEWS]: () => json(links),
      ["POST " + ONE + "/preview"]: () => {
        links = [share("s2", { expiresAt: "2026-11-19T10:00:00Z" }), ...links];
        return json({ url: `${SITE}/_preview/share2`, expiresAt: "2026-11-19T10:00:00Z" }, 201);
      },
      ["DELETE " + ONE + "/previews/s1"]: () => {
        links = links.filter((l) => l.id !== "s1");
        return noContent();
      },
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await screen.findByRole("textbox", { name: "Page content" });
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Share preview" }));

    const dialog = await screen.findByRole("dialog", { name: "Share a preview of “About”" });
    expect(await within(dialog).findByText("Active links · 1")).toBeTruthy();
    await user.click(within(dialog).getByRole("radio", { name: "72 h" }));
    await user.click(within(dialog).getByRole("button", { name: "Create link" }));

    // The contact checkbox is on by default and is sent.
    expect(within(dialog).getByRole("checkbox", { name: "Show my contact" })).toHaveProperty("checked", true);
    expect(api.bodies["POST " + ONE + "/preview"]).toEqual([{ kind: "share", ttl: "72h", showContact: true }]);
    const link = (await within(dialog).findByLabelText("Link")) as HTMLInputElement;
    expect(link.value).toBe(`${SITE}/_preview/share2`);
    await user.click(within(dialog).getByRole("button", { name: "Copy" }));
    expect(await within(dialog).findByRole("button", { name: "Copied" })).toBeTruthy();
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("denied"));
    await user.click(within(dialog).getByRole("button", { name: "Copied" }));
    expect(await within(dialog).findByText("Could not copy. Select the link and copy it by hand.")).toBeTruthy();
    expect(await within(dialog).findByText("Active links · 2")).toBeTruthy();

    const rows = within(dialog).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    await user.click(within(rows[1]!).getByRole("button", { name: "Revoke" }));
    await waitFor(() => expect(api.count("DELETE " + ONE + "/previews/s1")).toBe(1));
    expect(await within(dialog).findByText("Active links · 1")).toBeTruthy();
  });

  it("active links show the contact mark, Copy and Open", async () => {
    signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      [PREVIEWS]: () =>
        json([
          share("s1", { url: `${SITE}/_preview/one`, showContact: true }),
          share("s2", { showContact: false }),
        ]),
    });
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    const write = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await screen.findByRole("textbox", { name: "Page content" });
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Share preview" }));
    const dialog = await screen.findByRole("dialog", { name: "Share a preview of “About”" });
    expect(await within(dialog).findByText("Active links · 2")).toBeTruthy();

    const [withUrl, without] = within(dialog).getAllByRole("listitem");
    expect(within(withUrl!).getByText("Contact shown")).toBeTruthy();
    expect(within(without!).getByText("Contact hidden")).toBeTruthy();
    expect(within(without!).queryByRole("button", { name: "Copy" })).toBeNull();
    expect(within(without!).queryByRole("button", { name: "Open" })).toBeNull();
    expect(within(without!).getByRole("button", { name: "Revoke" })).toBeTruthy();

    await user.click(within(withUrl!).getByRole("button", { name: "Copy" }));
    expect(write).toHaveBeenCalledWith(`${SITE}/_preview/one`);
    expect(await within(withUrl!).findByRole("button", { name: "Copied" })).toBeTruthy();
    await user.click(within(withUrl!).getByRole("button", { name: "Open" }));
    expect(open).toHaveBeenCalledWith(`${SITE}/_preview/one`, "_blank", "noopener");
  });

  it("Copied turns back into Copy after 2 s", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      signedIn({
        ["GET " + ONE]: () => json(entryOf()),
        [PREVIEWS]: () => json([share("s1", { url: `${SITE}/_preview/one`, showContact: true })]),
        ["POST " + ONE + "/preview"]: () => json({ url: `${SITE}/_preview/share2`, expiresAt: "2026-11-19T10:00:00Z" }, 201),
      });
      vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
      renderApp("/c/pages/e1");
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      await screen.findByRole("textbox", { name: "Page content" });
      await user.click(screen.getByRole("button", { name: "More actions" }));
      await user.click(screen.getByRole("menuitem", { name: "Share preview" }));
      const dialog = await screen.findByRole("dialog", { name: "Share a preview of “About”" });
      await user.click(within(dialog).getByRole("button", { name: "Create link" }));
      await within(dialog).findByLabelText("Link");

      // The new link's Copy.
      const created = within(dialog).getAllByRole("button", { name: "Copy" })[0]!;
      await user.click(created);
      expect(await within(dialog).findByRole("button", { name: "Copied" })).toBeTruthy();
      act(() => vi.advanceTimersByTime(2000));
      expect(within(dialog).queryByRole("button", { name: "Copied" })).toBeNull();

      // A row's Copy.
      const row = within(dialog).getAllByRole("listitem")[0]!;
      await user.click(within(row).getByRole("button", { name: "Copy" }));
      expect(await within(row).findByRole("button", { name: "Copied" })).toBeTruthy();
      act(() => vi.advanceTimersByTime(2000));
      expect(within(row).getByRole("button", { name: "Copy" })).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it("unchecking the contact hides it on the link", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      [PREVIEWS]: () => json([]),
      ["POST " + ONE + "/preview"]: () => json({ url: `${SITE}/_preview/share2`, expiresAt: "2026-11-19T10:00:00Z" }, 201),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await screen.findByRole("textbox", { name: "Page content" });
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Share preview" }));
    const dialog = await screen.findByRole("dialog", { name: "Share a preview of “About”" });
    expect(within(dialog).getByText("Your name and email appear on the page.")).toBeTruthy();
    await user.click(within(dialog).getByRole("checkbox", { name: "Show my contact" }));
    await user.click(within(dialog).getByRole("button", { name: "Create link" }));
    await waitFor(() => expect(api.bodies["POST " + ONE + "/preview"]).toEqual([{ kind: "share", ttl: "24h", showContact: false }]));
  });

  it("open in new window makes a link that shows the contact", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf()),
      ["POST " + ONE + "/preview"]: () => json({ url: `${SITE}/_preview/share2`, expiresAt: "2026-11-19T10:00:00Z" }, 201),
    });
    const tab = { opener: {}, location: { href: "" }, close: vi.fn() };
    vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
    renderApp("/c/pages/e1");
    await screen.findByRole("textbox", { name: "Page content" });
    fireEvent.click(screen.getByRole("button", { name: "Open preview in new window" }));
    await waitFor(() => expect(tab.location.href).toBe(`${SITE}/_preview/share2`));
    expect(api.bodies["POST " + ONE + "/preview"]).toEqual([{ kind: "share", ttl: "24h", showContact: true }]);
  });

  it("offers no share links without edit rights", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf({ createdBy: 99 })) }, { edit: false, editOwn: true, delete: false, publish: false });
    renderApp("/c/pages/e1");
    await screen.findByRole("textbox", { name: "Page content" });
    // The ⋯ menu only opens the history; no share link, and no "open in new window" (it makes one).
    fireEvent.click(screen.getByRole("button", { name: "More actions" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Open history"]);
    expect(screen.queryByRole("button", { name: "Open preview in new window" })).toBeNull();
  });
});

describe("preview in a tested theme", () => {
  const THEMES = [
    { id: "docs", name: "Docs" },
    { id: "kit", name: "Console kit" },
  ];
  const testing: Routes = {
    "GET /sites/1/manifest": () => {
      const m = manifestOf(1);
      return json({ ...m, site: { ...m.site, themes: THEMES } });
    },
    ["GET " + ONE]: () => json(entryOf()),
    ["GET " + ONE + "/previews"]: () => json([]),
    ["POST " + ONE + "/preview"]: () => panel(),
  };
  const select = () => screen.getByRole("combobox", { name: "Theme" }) as HTMLSelectElement;
  const src = () => frame().getAttribute("src");

  it("reloads the frame in the chosen theme and keeps the choice", async () => {
    const api = signedIn(testing);
    renderApp("/c/pages/e1");
    await openSplit();
    expect(Array.from(select().options, (o) => o.textContent)).toEqual(["Docs", "Console kit"]);
    expect(select().value).toBe("docs");
    fireEvent.change(select(), { target: { value: "kit" } });
    await framed("tok1?theme=kit");
    fireEvent.click(screen.getByRole("radio", { name: "Edit" }));
    fireEvent.click(screen.getByRole("radio", { name: "Split" }));
    await framed("tok1?theme=kit");
    expect(select().value).toBe("kit");
    // The same token: a theme is only a parameter of the address.
    expect(api.count("POST " + ONE + "/preview")).toBe(1);
  });

  it("has no select with one theme", async () => {
    signedIn({ ["GET " + ONE]: () => json(entryOf()), ["POST " + ONE + "/preview"]: () => panel() });
    renderApp("/c/pages/e1");
    await openSplit();
    expect(screen.queryByRole("combobox", { name: "Theme" })).toBeNull();
    expect(src()).toBe(`${SITE}/_preview/tok1`);
  });

  it("carries the theme into the share link and the new window", async () => {
    const shared = { url: `${SITE}/_preview/share2`, expiresAt: "2026-11-19T10:00:00Z" };
    const row = { id: "s1", expiresAt: shared.expiresAt, showContact: true, url: `${SITE}/_preview/one` };
    signedIn({
      ...testing,
      ["GET " + ONE + "/previews"]: () => json([row]),
      ["POST " + ONE + "/preview"]: async (req) =>
        ((await req.clone().json()) as { kind: string }).kind === "panel" ? panel() : json(shared, 201),
    });
    const tab = { opener: {}, location: { href: "" }, close: vi.fn() };
    vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await openSplit();
    fireEvent.change(select(), { target: { value: "kit" } });

    await user.click(screen.getByRole("button", { name: "Open in new window" }));
    await waitFor(() => expect(tab.location.href).toBe(`${SITE}/_preview/share2?theme=kit`));

    await user.click(screen.getByRole("button", { name: "Share" }));
    const dialog = await screen.findByRole("dialog", { name: "Share a preview of “About”" });
    await user.click(within(dialog).getByRole("button", { name: "Create link" }));
    const link = (await within(dialog).findByLabelText("Link")) as HTMLInputElement;
    expect(link.value).toBe(`${SITE}/_preview/share2?theme=kit`);
    const write = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    // The new link's Copy comes before those of the active links.
    await user.click(within(dialog).getAllByRole("button", { name: "Copy" })[0]!);
    expect(write).toHaveBeenCalledWith(`${SITE}/_preview/share2?theme=kit`);
    // An active link takes it too: its token holds no theme.
    const active = within(dialog).getByRole("listitem");
    await user.click(within(active).getByRole("button", { name: "Copy" }));
    expect(write).toHaveBeenLastCalledWith(`${SITE}/_preview/one?theme=kit`);
    await user.click(within(active).getByRole("button", { name: "Open" }));
    expect(window.open).toHaveBeenLastCalledWith(`${SITE}/_preview/one?theme=kit`, "_blank", "noopener");
    await user.click(within(dialog).getByRole("button", { name: "Close" }));

    // The header's own "open in new window" of Edit takes it too.
    fireEvent.click(screen.getByRole("radio", { name: "Edit" }));
    tab.location.href = "";
    await user.click(screen.getByRole("button", { name: "Open preview in new window" }));
    await waitFor(() => expect(tab.location.href).toBe(`${SITE}/_preview/share2?theme=kit`));
  });
});

// A click on a marked field of the page puts the focus in that field of the editor.
describe("field clicks", () => {
  const spansSchema = (paragraphSchema["properties"] as Record<string, unknown>)["spans"];
  const cardsSchema = {
    type: "object",
    $defs: paragraphSchema["$defs"],
    properties: {
      items: { type: "array", items: { type: "object", properties: { title: { type: "string" }, text: { type: "string" } } } },
      picture: { type: "object", properties: { id: { type: "string" } } },
      points: { type: "array", "x-openholm-widget": "tags", items: { type: "string" } },
      body: { type: "array", items: { type: "object", properties: { spans: spansSchema } } },
    },
  };
  const cards = { id: "c1", type: "cards", data: { items: [{ title: "A", text: "a" }, { title: "B", text: "b" }], picture: { id: "x" }, points: ["one", "two"], body: [{ spans: [{ text: "Rich" }] }] } };

  function open() {
    const m = manifestOf(1, false);
    const pages = m.collections.pages as unknown as { blocks: Record<string, unknown>; fields: { properties: Record<string, unknown> } };
    pages.blocks = { ...pages.blocks, cards: { label: "Cards", schema: cardsSchema } };
    pages.fields = { ...pages.fields, properties: { ...pages.fields.properties, cover: { type: "object", title: "Cover", properties: { id: { type: "string" } } } } };
    signedIn({
      "GET /sites/1/manifest": () => json(m),
      ["GET " + ONE]: () => json(entryOf({ blocks: [paragraph("Intro", "p1"), cards], fields: { title: "About", cover: { id: "x" } } })),
      ["POST " + ONE + "/preview"]: () => panel(),
    });
    renderApp("/c/pages/e1");
  }
  function clickField(message: Record<string, string>) {
    act(() => frame().focus());
    fromSite(message);
  }
  const focused = () => (document.activeElement as HTMLElement | null)?.dataset["pointer"];
  const select = (field: string) => clickField({ kind: "openholm-select", block: "c1", field });

  it("opens the card and focuses the field, then another field of the open card, then the same again", async () => {
    open();
    await openSplit();
    select("/items/1/title");
    await waitFor(() => expect(focused()).toBe("/blocks/1/data/items/1/title"));
    select("/items/0/text");
    await waitFor(() => expect(focused()).toBe("/blocks/1/data/items/0/text"));
    select("/items/0/text");
    await waitFor(() => expect(focused()).toBe("/blocks/1/data/items/0/text"));
  });

  it("focuses the control of a field that holds an object", async () => {
    open();
    await openSplit();
    select("/picture");
    await waitFor(() => expect(focused()).toBe("/blocks/1/data/picture/id"));
  });

  it("focuses the list that holds an item with no control of its own", async () => {
    open();
    await openSplit();
    select("/points/1");
    await waitFor(() => expect(focused()).toBe("/blocks/1/data/points"));
  });

  it("focuses a formatted text", async () => {
    open();
    await openSplit();
    select("/body/0/spans");
    await waitFor(() => expect(focused()).toBe("/blocks/1/data/body/0/spans"));
    expect(document.activeElement?.textContent).toBe("Rich");
  });

  it("only selects the block when the form has no such field", async () => {
    open();
    await openSplit();
    select("/items/7/title");
    await waitFor(() => expect((canvas().state.selection as NodeSelection).node?.attrs["id"]).toBe("c1"));
    await act(async () => {});
    expect(focused()).toBeUndefined();
    // Typing in the opened form later is not interrupted by the old click.
    const field = document.querySelector<HTMLElement>('[data-pointer="/blocks/1/data/items/0/title"]')!;
    act(() => field.focus());
    fireEvent.change(field, { target: { value: "New" } });
    expect(focused()).toBe("/blocks/1/data/items/0/title");
  });

  it("focuses a field of the entry, opening the panel when it is there", async () => {
    open();
    await openSplit();
    clickField({ kind: "openholm-field", field: "/title" });
    await waitFor(() => expect(focused()).toBe("/fields/title"));
    expect(document.querySelector('[data-pointer="/fields/cover/id"]')).toBeNull(); // collapsed in Split
    clickField({ kind: "openholm-field", field: "/cover" });
    await waitFor(() => expect(focused()).toBe("/fields/cover/id"));
  });

  // Split leaves the lead (a summary, a description) out of the head until it is asked for.
  it("shows the lead in Split when it is clicked, and keeps it there", async () => {
    open();
    await openSplit();
    expect(document.querySelector('[data-pointer="/fields/description"]')).toBeNull();
    clickField({ kind: "openholm-field", field: "/description" });
    await waitFor(() => expect(focused()).toBe("/fields/description"));
    expect(document.querySelector('[data-pointer="/fields/cover/id"]')).toBeNull(); // the panel stays collapsed
    clickField({ kind: "openholm-field", field: "/title" });
    await waitFor(() => expect(focused()).toBe("/fields/title"));
    expect(document.querySelector('[data-pointer="/fields/description"]')).not.toBeNull();
  });

  it("leaves the panel alone for a field the entry does not have", async () => {
    open();
    await openSplit();
    clickField({ kind: "openholm-field", field: "/sumary" });
    await act(async () => {});
    expect(document.querySelector('[data-pointer="/fields/cover/id"]')).toBeNull();
  });

  it("from the full preview goes to Split first", async () => {
    open();
    await openSplit();
    fireEvent.click(screen.getByRole("radio", { name: "Preview" }));
    clickField({ kind: "openholm-field", field: "/cover" });
    await waitFor(() => expect(focused()).toBe("/fields/cover/id"));
    expect(screen.getByRole("radio", { name: "Split" }).getAttribute("aria-checked")).toBe("true");
    fireEvent.click(screen.getByRole("radio", { name: "Preview" }));
    select("/items/1/text");
    await waitFor(() => expect(focused()).toBe("/blocks/1/data/items/1/text"));
  });

  it("ignores a field message while the frame has no focus", async () => {
    open();
    await openSplit();
    const before = document.activeElement;
    fromSite({ kind: "openholm-field", field: "/title" });
    expect(document.activeElement).toBe(before);
  });
});
