import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyInstallationBrand } from "../brand/apply";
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

  describe("brand", () => {
    const none = { name: "", logoHasName: false, signInNote: "", logo: null, logoDark: null, favicon: null };
    const serveBrand = (brand: object, manifestBrand?: object) =>
      mockApi({
        "GET /auth/state": () => json({ hasUsers: true, signedIn: true, brand }),
        "GET /me": () => json(meOf()),
        "GET /sites/1/manifest": () => json({ ...manifestOf(1), ...(manifestBrand ? { brand: manifestBrand } : {}) }),
        "GET /sites": () => json([{ ...siteA, defaultLocale: "en", locales: [{ code: "en", hidden: false }] }]),
      });
    afterEach(() => {
      applyInstallationBrand(none);
      localStorage.clear();
    });

    it("shows the installation's logo and name in the bar", async () => {
      serveBrand({ ...none, name: "Acme", logo: "/api/brand/logo?v=1" });
      renderApp("/c/pages");
      await screen.findByRole("heading", { name: "Pages" });
      const bar = screen.getAllByRole("banner")[0]!;
      const logo = bar.querySelector("img")!;
      expect(logo.getAttribute("src")).toBe("/api/brand/logo?v=1");
      // The name text beside the logo names it.
      expect(logo.getAttribute("alt")).toBe("");
      expect(within(bar).getByText("ACME")).toBeTruthy();
    });

    it("a name alone puts its first letter in the square", async () => {
      serveBrand({ ...none, name: "Acme" });
      renderApp("/c/pages");
      await screen.findByRole("heading", { name: "Pages" });
      expect(within(screen.getAllByRole("banner")[0]!).getByText("ACME").parentElement?.textContent).toBe("AACME");
    });

    it("the site's logo replaces the installation's, the name stays", async () => {
      serveBrand({ ...none, name: "Acme", logo: "/api/brand/logo?v=1" }, { logoHasName: false, logo: { id: "ab", version: "v2" } });
      renderApp("/c/pages");
      await screen.findByRole("heading", { name: "Pages" });
      const bar = screen.getAllByRole("banner")[0]!;
      await waitFor(() => expect(bar.querySelector("img")?.getAttribute("src")).toBe("/api/v1/sites/1/media/ab/thumb?v=v2"));
      expect(bar.querySelectorAll("img")).toHaveLength(1);
      expect(within(bar).getByText("ACME")).toBeTruthy();
    });

    it("a site that only has an accent leaves the installation's logo", async () => {
      serveBrand({ ...none, logo: "/api/brand/logo?v=1" }, { logoHasName: false, tokens: { light: { accent: "#b3261e" }, dark: { accent: "#ff8a80" } } });
      renderApp("/c/pages");
      await screen.findByRole("heading", { name: "Pages" });
      await waitFor(() => expect(document.getElementById("openholm-site-brand")).not.toBeNull());
      expect(screen.getAllByRole("banner")[0]!.querySelector("img")?.getAttribute("src")).toBe("/api/brand/logo?v=1");
    });
  });
});
