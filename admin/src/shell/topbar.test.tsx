import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf, siteA, siteB } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderApp, renderTree } from "../test/renderApp";
import { Shell } from "./Shell";
import { useLeaveGuard } from "./useLeaveGuard";

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});
afterEach(() => vi.unstubAllGlobals());

function serve(sites = [siteA]) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf(sites)),
    "GET /sites/1/manifest": () => json(manifestOf(1)),
    "GET /sites/2/manifest": () => json(manifestOf(2)),
    "GET /sites": () => json(sites.map((s) => ({ ...s, defaultLocale: "en", locales: [{ code: "en", hidden: false }] }))),
  });
}

function Dirty() {
  const { dialog } = useLeaveGuard(true);
  return <p>Unsaved{dialog}</p>;
}

describe("top bar", () => {
  it("single site and language", async () => {
    serve();
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    // The top bar is the page's first header; a screen may have its own.
    const bar = screen.getAllByRole("banner")[0]!;
    expect(within(bar).getByText("site.test")).toBeTruthy();
    expect(within(bar).queryByRole("button", { name: /site\.test/ })).toBeNull();
    expect(within(bar).queryByRole("button", { name: /Content language/ })).toBeNull();
    expect(within(bar).getByText("OPENHOLM")).toBeTruthy();
    expect(within(bar).getByText("OPENHOLM").textContent).toBe("OOPENHOLM");
  });

  it("site menu finds and switches the site", async () => {
    const api = serve([siteA, siteB]);
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Site: site.test" }));
    await user.type(screen.getByRole("combobox", { name: "Find a site…" }), "stud");
    expect(screen.queryByRole("option", { name: "site.test" })).toBeNull();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(api.count("GET /sites/2/manifest")).toBe(1));
    expect(await screen.findByRole("button", { name: "Site: studio" })).toBeTruthy();
  });

  it("site switch goes through the leave guard", async () => {
    const api = serve([siteA, siteB]);
    renderTree(
      <Routes>
        <Route element={<Shell />}>
          <Route path="/c/:type/:id" element={<Dirty />} />
        </Route>
      </Routes>,
      "/c/pages/1",
    );
    await screen.findByText("Unsaved");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Site: site.test" }));
    await user.click(screen.getByRole("option", { name: "studio" }));
    const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect(screen.getByText("Unsaved")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Site: site.test" })).toBeTruthy();
    expect(api.count("GET /sites/2/manifest")).toBe(0);
  });

  it("search is off while there is nothing to search", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf([])),
    });
    renderApp("/");
    expect(await screen.findByText("No site access")).toBeTruthy();
    expect((screen.getByRole("button", { name: /Search or jump to/ }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("avatar menu", async () => {
    serve();
    renderApp("/c/pages");
    const user = userEvent.setup();
    const account = await screen.findByRole("button", { name: "Account" });
    expect(account.textContent).toBe("AD");
    await user.click(account);
    const names = screen.getAllByRole("menuitem").map((i) => i.textContent);
    expect(names).toEqual(["My account", "Light theme", "Dark theme", "System theme", "Sign out"]);
  });

  it("? lists shortcuts", async () => {
    serve();
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Keyboard shortcuts" }));
    const dialog = screen.getByRole("dialog", { name: "Keyboard shortcuts" });
    expect(within(dialog).getByText("Search or jump to")).toBeTruthy();
    expect(within(dialog).getByText("Fold the side panel")).toBeTruthy();
    expect(within(dialog).getByText("Ctrl+K")).toBeTruthy();
  });
});
