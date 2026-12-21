import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf, meOf, siteA, siteB } from "../../test/fixtures";
import { json, mockApi, problem } from "../../test/mockApi";
import { renderApp } from "../../test/renderApp";

type Routes = Parameters<typeof mockApi>[0];

const lang = (id: string, locale: string) => ({ id, locale, status: "draft", changed: false, outdated: false });
const d1 = [lang("e1", "uk"), lang("e2", "en")];

const entries: Record<string, ReturnType<typeof entryOf>> = {
  e1: entryOf({ id: "e1", locale: "uk", docId: "d1", title: "Привіт", fields: { title: "Привіт" }, languages: d1 }),
  e2: entryOf({ id: "e2", locale: "en", docId: "d1", title: "Hello", fields: { title: "Hello" }, languages: d1 }),
  e3: entryOf({ id: "e3", docId: "d3", title: "Contacts", fields: { title: "Contacts" }, languages: [lang("e3", "en")] }),
  e4: entryOf({ id: "e4", docId: "d4", title: "Four", fields: { title: "Four" }, languages: [lang("e4", "en")] }),
};

function signedIn(extra: Routes = {}, sites = [siteA]) {
  const routes: Routes = {
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf(sites)),
    "GET /sites/1/manifest": () => json(manifestOf(1)),
    "GET /sites/2/manifest": () => json(manifestOf(2)),
    "GET /sites/1/collections/pages/entries": () => json([]),
  };
  for (const [id, e] of Object.entries(entries)) routes[`GET /sites/1/collections/pages/entries/${id}`] = () => json(e);
  return mockApi({ ...routes, ...extra });
}

const bar = () => screen.getByRole("tablist", { name: "Open documents" });
const docTabs = () =>
  within(bar())
    .getAllByRole("tab")
    .slice(1)
    .map((el) => el.textContent ?? "");
const tabOf = (title: string) => within(bar()).getByRole("tab", { name: new RegExp(title) });

async function go(router: ReturnType<typeof renderApp>["router"], to: string | number) {
  await act(async () => {
    await (typeof to === "number" ? router.navigate(to) : router.navigate(to));
  });
}

// The page title field of the editor.
async function titleField() {
  return (await screen.findByRole("textbox", { name: "Page title" })) as HTMLTextAreaElement;
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});
afterEach(() => vi.unstubAllGlobals());

describe("document tabs", () => {
  it("bar only on document screens", async () => {
    signedIn();
    const { router } = renderApp("/c/pages");
    await screen.findByRole("link", { name: "Pages" });
    expect(screen.queryByRole("tablist", { name: "Open documents" })).toBeNull();

    await go(router, "/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    const tabs = within(bar()).getAllByRole("tab");
    expect(tabs[0]!.textContent).toBe("Pages");
    await waitFor(() => expect(tabOf("Привіт").getAttribute("aria-selected")).toBe("true"));
    expect(within(tabs[0]!).queryByRole("button")).toBeNull();
  });

  it("the screen tab returns to the last list with its address", async () => {
    signedIn();
    const { router } = renderApp("/c/pages?status=draft");
    await screen.findByRole("link", { name: "Pages" });
    await go(router, "/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    fireEvent.click(within(bar()).getAllByRole("tab")[0]!);
    await waitFor(() => expect(router.state.location.pathname + router.state.location.search).toBe("/c/pages?status=draft"));
  });

  it("opening another document adds a tab after the active", async () => {
    signedIn();
    const { router } = renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    await go(router, "/c/pages/e3");
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("Привіт"), expect.stringContaining("Contacts")]));
    fireEvent.click(tabOf("Привіт"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e1"));
    await go(router, "/c/pages/e4");
    await waitFor(() => expect(docTabs().map((s) => s.replace(/Close.*/, ""))).toEqual(["Привіт", "Four", "Contacts"]));
    expect(tabOf("Four").getAttribute("aria-selected")).toBe("true");
  });

  it("back across two documents focuses the existing tab", async () => {
    signedIn();
    const { router } = renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    await go(router, "/c/pages/e3");
    await waitFor(() => expect(docTabs()).toHaveLength(2));
    await go(router, -1);
    await waitFor(() => expect(tabOf("Привіт").getAttribute("aria-selected")).toBe("true"));
    expect(docTabs()).toHaveLength(2);
    await go(router, 1);
    await waitFor(() => expect(tabOf("Contacts").getAttribute("aria-selected")).toBe("true"));
    expect(docTabs()).toHaveLength(2);
  });

  it("language switch keeps one tab", async () => {
    signedIn();
    const { router } = renderApp("/c/pages/e1");
    await titleField();
    await go(router, "/c/pages/e2");
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("Hello")]));
    await go(router, -1);
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("Привіт")]));
  });

  it("a tab keeps its sub-screen", async () => {
    signedIn();
    const { router } = renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    await go(router, "/c/pages/e1/history");
    await go(router, "/c/pages/e3");
    await waitFor(() => expect(docTabs()).toHaveLength(2));
    fireEvent.click(tabOf("Привіт"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e1/history"));
  });

  it("middle click closes a background tab", async () => {
    signedIn();
    const { router } = renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    await go(router, "/c/pages/e3");
    await waitFor(() => expect(docTabs()).toHaveLength(2));
    const first = tabOf("Привіт");
    fireEvent.mouseDown(first, { button: 1 });
    fireEvent(first, new MouseEvent("auxclick", { bubbles: true, button: 1 }));
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("Contacts")]));
    expect(router.state.location.pathname).toBe("/c/pages/e3");
  });

  it("× on the active tab opens the right neighbour, else the left, else the screen", async () => {
    signedIn();
    const { router } = renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    await go(router, "/c/pages/e3");
    await go(router, "/c/pages/e4");
    await waitFor(() => expect(docTabs()).toHaveLength(3));
    fireEvent.click(tabOf("Contacts"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e3"));

    fireEvent.click(within(bar()).getByRole("button", { name: "Close Contacts" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e4"));
    await waitFor(() => expect(docTabs()).toHaveLength(2));

    fireEvent.click(within(bar()).getByRole("button", { name: "Close Four" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e1"));

    fireEvent.click(within(bar()).getByRole("button", { name: "Close Привіт" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
    expect(screen.queryByRole("tablist", { name: "Open documents" })).toBeNull();
  });

  it("closing the active tab goes through the leave guard", async () => {
    const put = "PUT /sites/1/collections/pages/entries/e3";
    signedIn({ [put]: () => problem(500, "internal") });
    const { router } = renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    await go(router, "/c/pages/e3");
    const user = userEvent.setup();
    fireEvent.change(await titleField(), { target: { value: "Contacts!" } });
    fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
    await screen.findByRole("button", { name: "Couldn't save · Retry" });

    await user.click(within(bar()).getByRole("button", { name: "Close Contacts" }));
    let dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect(router.state.location.pathname).toBe("/c/pages/e3");
    expect(docTabs()).toHaveLength(2);

    await user.click(within(bar()).getByRole("button", { name: "Close Contacts" }));
    dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(dialog).getByRole("button", { name: "Leave" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e1"));
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("Привіт")]));
  });

  it("new entry tab becomes the created document", async () => {
    signedIn({
      "POST /sites/1/collections/pages/entries": () => json(entryOf({ id: "e9", slug: "about-me", title: "About me", fields: { title: "About me" } }), 201),
      "GET /sites/1/collections/pages/entries/e9": () => json(entryOf({ id: "e9", slug: "about-me", title: "About me", fields: { title: "About me" } })),
    });
    const { router } = renderApp("/c/pages/new");
    await screen.findByRole("tablist", { name: "Open documents" });
    expect(docTabs()).toEqual([expect.stringContaining("New page")]);
    fireEvent.change(await titleField(), { target: { value: "About me" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e9"));
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("About me")]));
  });

  it("a tab whose entry is gone is removed", async () => {
    localStorage.setItem(
      "openholm.tabs.7.1",
      JSON.stringify({
        screen: "/c/pages",
        active: "pages:e9",
        tabs: [
          { type: "pages", id: "e1", docId: "d1", path: "/c/pages/e1", title: "Привіт", locale: "uk", icon: "", at: 1 },
          { type: "pages", id: "e9", docId: "d9", path: "/c/pages/e9", title: "Gone", locale: "en", icon: "", at: 2 },
        ],
      }),
    );
    signedIn({ "GET /sites/1/collections/pages/entries/e9": () => problem(404, "not_found") });
    const { router } = renderApp("/c/pages/e9");
    await screen.findByText("Page not found");
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("Привіт")]));
    await go(router, "/c/pages/e1");
    await waitFor(() => expect(tabOf("Привіт").getAttribute("aria-selected")).toBe("true"));
    expect(docTabs()).toEqual([expect.stringContaining("Привіт")]);
  });

  it("tabs are restored per account and site", async () => {
    const stored = (id: string, title: string) => ({ type: "pages", id, docId: `d-${id}`, path: `/c/pages/${id}`, title, locale: "en", icon: "", at: 1 });
    localStorage.setItem("openholm.tabs.7.1", JSON.stringify({ screen: null, active: null, tabs: [stored("e3", "Contacts")] }));
    localStorage.setItem("openholm.tabs.7.2", JSON.stringify({ screen: null, active: null, tabs: [stored("e6", "Six")] }));
    signedIn({ "GET /sites/2/collections/pages/entries/e5": () => json(entryOf({ id: "e5", docId: "d5", title: "Five", fields: { title: "Five" } })) }, [siteA, siteB]);
    renderApp("/c/pages/e5?site=2");
    await screen.findByRole("tablist", { name: "Open documents" });
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("Six"), expect.stringContaining("Five")]));
    expect(screen.queryByText("Contacts")).toBeNull();
    const kept = JSON.parse(localStorage.getItem("openholm.tabs.7.2")!) as { tabs: { id: string }[] };
    await waitFor(() => expect(kept.tabs.map((t) => t.id)).toBeDefined());
    await waitFor(() => expect((JSON.parse(localStorage.getItem("openholm.tabs.7.2")!) as { tabs: { id: string }[] }).tabs.map((t) => t.id)).toEqual(["e6", "e5"]));
  });
});

const stored = (id: string, title: string, locale = "en") => ({ type: "pages", id, docId: `d-${id}`, path: `/c/pages/${id}`, title, locale, icon: "", at: 1 });
const locales = () => json([{ id: 1, name: "site.test", host: "site.test", defaultLocale: "en", locales: [{ code: "en", hidden: false }, { code: "uk", hidden: false }] }]);

describe("document tabs: dot, overflow, menu, keys", () => {
  it("dot shows while a save is failing", async () => {
    let fail = true;
    signedIn({
      "PUT /sites/1/collections/pages/entries/e3": () => (fail ? problem(500, "internal") : json(entryOf({ id: "e3", docId: "d3", title: "Contacts!", fields: { title: "Contacts!" }, version: "v2" }))),
    });
    renderApp("/c/pages/e3");
    await screen.findByRole("tablist", { name: "Open documents" });
    expect(within(tabOf("Contacts")).queryByRole("img", { name: "Unsaved changes" })).toBeNull();
    fireEvent.change(await titleField(), { target: { value: "Contacts!" } });
    fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
    const retry = await screen.findByRole("button", { name: "Couldn't save · Retry" });
    expect(within(tabOf("Contacts")).getByRole("img", { name: "Unsaved changes" })).toBeTruthy();
    fail = false;
    fireEvent.click(retry);
    await waitFor(() => expect(within(bar()).queryByRole("img", { name: "Unsaved changes" })).toBeNull());
  });

  it("hidden tabs fold into +N", async () => {
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(private cb: (entries: { contentRect: { width: number } }[]) => void) {}
        observe() {
          this.cb([{ contentRect: { width: 400 } }]);
        }
        unobserve() {}
        disconnect() {}
      },
    );
    localStorage.setItem(
      "openholm.tabs.7.1",
      JSON.stringify({ screen: null, active: null, tabs: [stored("e1", "Привіт", "uk"), stored("e3", "Contacts"), stored("e4", "Four"), stored("e5", "Five"), stored("e2", "Hello")] }),
    );
    signedIn({ "GET /sites": locales, "GET /sites/1/collections/pages/entries/e5": () => json(entryOf({ id: "e5", docId: "d5", title: "Five", fields: { title: "Five" } })) });
    const { router } = renderApp("/c/pages/e2");
    await screen.findByRole("tablist", { name: "Open documents" });
    const more = await screen.findByRole("button", { name: "3 more tabs" });
    expect(more.textContent).toContain("+3");
    expect(docTabs()).toEqual([expect.stringContaining("Привіт"), expect.stringContaining("Hello")]);
    const user = userEvent.setup();
    await user.click(more);
    const items = screen.getAllByRole("menuitem");
    expect(items.map((i) => i.textContent)).toEqual(["Contactsen", "Fouren", "Fiveen"]);
    await user.click(screen.getByRole("menuitem", { name: /Four/ }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e4"));
    await waitFor(() => expect(tabOf("Four").getAttribute("aria-selected")).toBe("true"));
  });

  it("context menu Close others", async () => {
    localStorage.setItem("openholm.tabs.7.1", JSON.stringify({ screen: null, active: null, tabs: [stored("e1", "Привіт", "uk"), stored("e3", "Contacts"), stored("e4", "Four")] }));
    signedIn();
    const { router } = renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    fireEvent.contextMenu(tabOf("Contacts"), { clientX: 50, clientY: 20 });
    const menu = screen.getByRole("menu", { name: "Tab actions" });
    expect(within(menu).getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Close", "Close others", "Copy link"]);
    fireEvent.click(within(menu).getByRole("menuitem", { name: "Close others" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e3"));
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("Contacts")]));
  });

  it("copy link", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    localStorage.setItem("openholm.tabs.7.1", JSON.stringify({ screen: null, active: null, tabs: [stored("e1", "Привіт", "uk"), stored("e3", "Contacts")] }));
    signedIn();
    renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    fireEvent.contextMenu(tabOf("Contacts"), { clientX: 50, clientY: 20 });
    fireEvent.click(screen.getByRole("menuitem", { name: "Copy link" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(location.origin + "/c/pages/e3?site=1"));
    expect(await screen.findByText("Link copied.")).toBeTruthy();
  });

  it("no context menu on the screen tab", async () => {
    signedIn();
    renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    fireEvent.contextMenu(within(bar()).getAllByRole("tab")[0]!);
    expect(screen.queryByRole("menu", { name: "Tab actions" })).toBeNull();
  });

  it("keyboard walks the tabs", async () => {
    localStorage.setItem("openholm.tabs.7.1", JSON.stringify({ screen: null, active: null, tabs: [stored("e1", "Привіт", "uk"), stored("e3", "Contacts"), stored("e4", "Four")] }));
    signedIn();
    const { router } = renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    const user = userEvent.setup();
    // One Tab stop: only the active tab is in the Tab order.
    expect(within(bar()).getAllByRole("tab").filter((el) => el.tabIndex === 0)).toEqual([tabOf("Привіт")]);
    act(() => tabOf("Привіт").focus());
    await user.keyboard("{ArrowRight}");
    expect(document.activeElement).toBe(tabOf("Contacts"));
    await user.keyboard("{ArrowRight}{ArrowRight}");
    // Wraps to the screen tab.
    expect(document.activeElement).toBe(within(bar()).getAllByRole("tab")[0]);
    await user.keyboard("{ArrowLeft}");
    expect(document.activeElement).toBe(tabOf("Four"));
    await user.keyboard("{Delete}");
    await waitFor(() => expect(docTabs()).toHaveLength(2));
    expect(document.activeElement?.getAttribute("role")).toBe("tab");
    act(() => tabOf("Contacts").focus());
    await user.keyboard("{Shift>}{F10}{/Shift}");
    expect(screen.getByRole("menu", { name: "Tab actions" })).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu", { name: "Tab actions" })).toBeNull();
    expect(document.activeElement).toBe(tabOf("Contacts"));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e3"));
  });

  it("Backspace closes the focused tab (a Mac's delete key)", async () => {
    localStorage.setItem("openholm.tabs.7.1", JSON.stringify({ screen: null, active: null, tabs: [stored("e1", "Привіт", "uk"), stored("e3", "Contacts"), stored("e4", "Four")] }));
    signedIn();
    renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    const user = userEvent.setup();
    act(() => tabOf("Four").focus());
    await user.keyboard("{Backspace}");
    await waitFor(() => expect(docTabs()).toHaveLength(2));
  });

  it("focus stays in the bar after the active tab is closed by keyboard", async () => {
    localStorage.setItem("openholm.tabs.7.1", JSON.stringify({ screen: null, active: null, tabs: [stored("e1", "Привіт", "uk"), stored("e3", "Contacts")] }));
    signedIn();
    const { router } = renderApp("/c/pages/e1");
    await titleField();
    const user = userEvent.setup();
    act(() => tabOf("Привіт").focus());
    await user.keyboard("{Delete}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e3"));
    await waitFor(() => expect(docTabs()).toHaveLength(1));
    await waitFor(() => expect(document.activeElement).toBe(tabOf("Contacts")));
  });

  it("deleting the open document closes its tab", async () => {
    signedIn({ "DELETE /sites/1/collections/pages/entries/e3": () => json({ trashId: "t1" }) });
    const { router } = renderApp("/c/pages/e1");
    await screen.findByRole("tablist", { name: "Open documents" });
    await go(router, "/c/pages/e3");
    await titleField();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
    await go(router, "/c/pages/e1");
    await waitFor(() => expect(tabOf("Привіт").getAttribute("aria-selected")).toBe("true"));
    expect(docTabs()).toEqual([expect.stringContaining("Привіт")]);
  });

  it("adding a language switches the tab", async () => {
    const both = [lang("e3", "en"), { id: "", locale: "uk", status: "missing", changed: false, outdated: false }];
    const created = entryOf({ id: "e7", locale: "uk", docId: "d3", title: "Контакти", fields: { title: "Контакти" }, languages: [lang("e3", "en"), lang("e7", "uk")] });
    signedIn({
      "GET /sites/1/collections/pages/entries/e3": () => json(entryOf({ id: "e3", docId: "d3", title: "Contacts", fields: { title: "Contacts" }, languages: both })),
      "POST /sites/1/collections/pages/entries/e3/translations": () => json(created, 201),
      "GET /sites/1/collections/pages/entries/e7": () => json(created),
    });
    const { router } = renderApp("/c/pages/e3");
    const chips = await screen.findByRole("group", { name: "Translations" });
    await userEvent.click(within(chips).getByRole("button", { name: "uk · Missing" }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "Add uk to “Contacts”" })).getByRole("button", { name: "Create uk draft" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e7"));
    await waitFor(() => expect(docTabs()).toEqual([expect.stringContaining("Контакти")]));
  });

  it("a save that changes nothing on the tab does not rewrite the stored tabs", async () => {
    signedIn({ "PUT /sites/1/collections/pages/entries/e3": () => json({ ...entries.e3, version: "v2" }) });
    renderApp("/c/pages/e3");
    await screen.findByRole("tablist", { name: "Open documents" });
    await titleField();
    await waitFor(() => expect(localStorage.getItem("openholm.tabs.7.1")).toContain('"docId":"d3"'));
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    fireEvent.change(await titleField(), { target: { value: "Contacts!" } });
    fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
    await screen.findByText(/^Saved/);
    // Let the bar's effects settle after the saved entry reached the cache.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    expect(setItem.mock.calls.filter(([k]) => k === "openholm.tabs.7.1")).toHaveLength(0);
  });
});

