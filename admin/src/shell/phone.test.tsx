import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf, sectionIn, siteA, siteB } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp, renderTree } from "../test/renderApp";
import { PanelContent } from "./panelSlot";
import { PhoneTitle, useHidePhoneFrame } from "./phoneFrame";
import { Shell } from "./Shell";

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  setPhone(true);
});
afterEach(() => vi.unstubAllGlobals());

function full(withSettings = true) {
  const m = manifestOf(1, withSettings);
  sectionIn(m, "messages").items.push({ id: "messages", label: "Inbox", route: "/inbox" });
  sectionIn(m, "media").items.push({ id: "media", label: "Media", route: "/media" });
  return m;
}

function serve(m = full(), { sites = [siteA], locales = ["en"], unread = 0 } = {}) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true, mail: false }),
    "GET /me": () => json(meOf(sites)),
    "GET /sites": () => json([{ id: 1, name: "site.test", locales: locales.map((code) => ({ code })) }]),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/counts": () => json({ inboxUnread: unread, scheduledFailed: 0 }),
    "GET /sites/1/collections/pages/entries": () => json([]),
  });
}

// The bar with its entries (the frame shows an empty one while the person's data loads).
async function bar() {
  await screen.findByRole("link", { name: /^(\d unread)?Content$/ });
  return screen.getByRole("navigation", { name: "Sections" });
}

// The top bar: the header outside the screen (a list has a header of its own).
const top = () => screen.queryAllByRole("banner").find((el) => !el.closest("main")) ?? null;

describe("the frame on a phone", () => {
  it("shows the manifest's sections in the bottom bar with the unread count, and no section panel", async () => {
    serve(full(), { unread: 2 });
    renderApp("/c/pages");
    const nav = await bar();
    expect(await within(nav).findByLabelText("2 unread")).toBeTruthy();
    expect(within(nav).getByRole("link", { name: /Content/ }).getAttribute("aria-current")).toBe("page");
    expect(within(nav).getByRole("link", { name: /Inbox/ }).getAttribute("href")).toBe("/inbox");
    expect(within(nav).getByRole("link", { name: /Media/ })).toBeTruthy();
    expect(within(nav).getByRole("button", { name: "Settings" })).toBeTruthy();
    expect(screen.queryByRole("complementary")).toBeNull();
  });

  it("a person without settings items sees no Settings entry", async () => {
    serve(full(false));
    renderApp("/c/pages");
    const nav = await bar();
    expect(await within(nav).findByRole("link", { name: /Media/ })).toBeTruthy();
    expect(within(nav).queryByText("Settings")).toBeNull();
  });

  it("the title opens the section sheet; picking an item closes it and navigates", async () => {
    const m = full();
    sectionIn(m, "content").items.push({ id: "trash", label: "Trash", route: "/somewhere", group: "footer" });
    serve(m);
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Pages" }));
    const sheet = screen.getByRole("dialog", { name: "Content navigation" });
    // Making a document is not offered on a phone.
    expect(within(sheet).queryByRole("button", { name: "New document" })).toBeNull();
    await user.click(within(sheet).getByRole("link", { name: "Trash" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/somewhere"));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("picking the item already open closes the sheet too", async () => {
    serve();
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Pages" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("link", { name: "Pages" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("a second tap on the active entry opens the sheet on any screen", async () => {
    serve();
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(within(await bar()).getByRole("link", { name: /Content/ }));
    expect(screen.getByRole("dialog", { name: "Content navigation" })).toBeTruthy();
  });

  it("Settings opens the sheet without navigating, and it has no Back link", async () => {
    serve();
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(within(await bar()).getByRole("button", { name: "Settings" }));
    const sheet = screen.getByRole("dialog", { name: "Settings navigation" });
    expect(router.state.location.pathname).toBe("/c/pages");
    expect(within(sheet).getByRole("link", { name: "People" })).toBeTruthy();
    expect(within(sheet).queryByRole("link", { name: "Back" })).toBeNull();
  });

  it("the language sits beside the list title, not in the top bar, and only with several languages", async () => {
    serve(full(), { locales: ["en", "uk"] });
    const { unmount } = renderApp("/c/pages");
    const lang = await screen.findByRole("button", { name: /Content language/ });
    expect(top()!.contains(lang)).toBe(false);
    expect(lang.closest("header")!.contains(screen.getByRole("heading", { name: "Pages" }))).toBe(true);
    unmount();
    serve();
    renderApp("/c/pages");
    await screen.findByRole("button", { name: "Pages" });
    expect(screen.queryByRole("button", { name: /Content language/ })).toBeNull();
  });

  it("the site name is a menu only with more than one site; Help is not shown", async () => {
    serve();
    const { unmount } = renderApp("/c/pages");
    await screen.findByRole("button", { name: "Pages" });
    expect(within(top()!).getByText("site.test")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /site\.test/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Keyboard shortcuts" })).toBeNull();
    unmount();
    serve(full(), { sites: [siteA, siteB] });
    renderApp("/c/pages");
    expect(await screen.findByRole("button", { name: /site\.test/ })).toBeTruthy();
  });

  it("the search opens the palette, which has a Close button", async () => {
    serve();
    renderApp("/c/pages");
    const user = userEvent.setup();
    await screen.findByRole("button", { name: "Pages" });
    await user.click(screen.getByRole("button", { name: "Search or jump to…" }));
    const palette = screen.getByRole("dialog");
    await user.click(within(palette).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("the page reaches under the notch in phone mode only", async () => {
    document.head.insertAdjacentHTML("beforeend", '<meta name="viewport" content="width=device-width, initial-scale=1">');
    const meta = document.querySelector<HTMLMetaElement>('meta[name="viewport"]')!;
    try {
      serve();
      renderApp("/c/pages");
      await bar();
      expect(meta.content).toContain("viewport-fit=cover");
      setPhone(false);
      expect(meta.content).toBe("width=device-width, initial-scale=1");
    } finally {
      meta.remove();
    }
  });

  it("a document has neither bar", async () => {
    serve();
    renderApp("/c/pages/x1/history");
    // The frame of the loading screen goes with it.
    await waitFor(() => expect(screen.queryByRole("navigation", { name: "Sections" })).toBeNull());
    expect(document.querySelector("main")).toBeTruthy();
    expect(top()).toBeNull();
  });
});

describe("what screens say to the frame", () => {
  function Hiding() {
    useHidePhoneFrame(true);
    return <Link to="/x">Leave</Link>;
  }
  const tree = (
    <Routes>
      <Route element={<Shell />}>
        <Route
          path="/x"
          element={
            <>
              <h1>
                <PhoneTitle>Folder</PhoneTitle>
              </h1>
              <PanelContent>Folders here</PanelContent>
            </>
          }
        />
        <Route path="/y" element={<Hiding />} />
      </Route>
    </Routes>
  );
  const manifest = () => {
    const m = full();
    sectionIn(m, "messages").items[0]!.route = "/x";
    return m;
  };

  it("the Inbox folders show in its sheet, and not in the one of Settings", async () => {
    serve(manifest());
    renderTree(tree, "/x");
    const user = userEvent.setup();
    expect(screen.queryByText("Folders here")).toBeNull();
    await user.click(await screen.findByRole("button", { name: "Folder" }));
    expect(within(screen.getByRole("dialog", { name: "Inbox navigation" })).getByText("Folders here")).toBeTruthy();
    await user.keyboard("{Escape}");
    await user.click(within(await bar()).getByRole("button", { name: "Settings" }));
    expect(screen.queryByText("Folders here")).toBeNull();
  });

  it("a screen can hide both bars, and they return after it", async () => {
    serve(manifest());
    renderTree(tree, "/y");
    const leave = await screen.findByRole("link", { name: "Leave" });
    expect(top()).toBeNull();
    expect(screen.queryByRole("navigation", { name: "Sections" })).toBeNull();
    await userEvent.setup().click(leave);
    expect(await bar()).toBeTruthy();
    expect(top()).toBeTruthy();
  });

  it("above 720 px a title is plain text and nothing hides", async () => {
    setPhone(false);
    serve(manifest());
    renderTree(tree, "/x");
    expect((await screen.findByRole("heading", { name: "Folder" })).querySelector("button")).toBeNull();
    expect(await screen.findByRole("complementary", { name: "Inbox navigation" })).toBeTruthy();
  });
});
