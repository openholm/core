import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { useLayoutEffect, useState } from "react";
import { Route, Routes, useLocation } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { UNAUTHORIZED_EVENT } from "../api/client";
import { manifestOf, meOf, siteA, siteB } from "../test/fixtures";
import { json, mockApi, noContent } from "../test/mockApi";
import { renderApp, renderTree } from "../test/renderApp";
import { App } from "../app/App";
import { Shell } from "./Shell";

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  document.documentElement.removeAttribute("data-theme");
});
afterEach(() => vi.unstubAllGlobals());

// Notes whether the site's <style> is in <head> at every commit of its subtree, keyed by the path.
function Probe({ seen, children }: { seen: { path: string; style: boolean }[]; children: ReactNode }) {
  const { pathname } = useLocation();
  useLayoutEffect(() => {
    seen.push({ path: pathname, style: document.getElementById("openholm-site-brand") !== null });
  });
  return children;
}

function signedIn(sites = [siteA], withSettings = false, mail = false) {
  let session = true;
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: session, mail }),
    "GET /me": () => json(meOf(sites)),
    "GET /sites/1/manifest": () => json(manifestOf(1, withSettings)),
    "GET /sites/2/manifest": () => json(manifestOf(2)),
    "POST /auth/sign-in": () => noContent(),
    "POST /auth/sign-out": () => {
      session = false;
      return noContent();
    },
  });
}

describe("shell", () => {
  it("sidebar shows only manifest items", async () => {
    signedIn();
    renderApp("/");
    await screen.findByRole("link", { name: "Pages" });
    expect(within(screen.getByRole("navigation", { name: "Sections" })).queryByText("Settings")).toBeNull();
    expect(within(screen.getByRole("navigation", { name: "Content" })).queryByRole("link", { name: "People" })).toBeNull();
  });

  it("main mode shows Pages and a Settings link to the first settings item, not the settings items", async () => {
    signedIn([siteA], true);
    renderApp("/");
    await screen.findByRole("link", { name: "Pages" });
    expect(within(screen.getByRole("navigation", { name: "Sections" })).getByRole("link", { name: "Settings" }).getAttribute("href")).toBe("/settings/people");
    const nav = screen.getByRole("navigation", { name: "Content" });
    expect(within(nav).queryByRole("link", { name: "People" })).toBeNull();
    expect(within(nav).queryByRole("link", { name: "Roles" })).toBeNull();
    expect(within(nav).queryByRole("link", { name: "Back" })).toBeNull();
  });

  it("no Settings link when the manifest grants no settings item", async () => {
    signedIn();
    renderApp("/");
    await screen.findByRole("link", { name: "Pages" });
    expect(within(screen.getByRole("navigation", { name: "Sections" })).queryByRole("link", { name: "Settings" })).toBeNull();
  });

  it("settings mode shows Back, the site block and the workspace block, not the main items", async () => {
    signedIn([siteA], true);
    renderApp("/settings/people");
    await screen.findByRole("link", { name: "People" });
    const nav = screen.getByRole("navigation", { name: "Settings" });
    expect(within(nav).getByRole("link", { name: "Back" })).toBeTruthy();
    expect(within(nav).getByText("Site · site.test")).toBeTruthy();
    expect(within(nav).getByRole("heading", { name: "Access" })).toBeTruthy();
    expect(within(nav).getByText("Workspace · all sites")).toBeTruthy();
    expect(within(nav).getByRole("link", { name: "Roles" })).toBeTruthy();
    expect(within(nav).queryByRole("link", { name: "Pages" })).toBeNull();
    expect(within(nav).queryByRole("link", { name: "Settings" })).toBeNull();
  });

  it("back returns to the last main path", async () => {
    signedIn([siteA], true);
    renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Settings" }));
    const back = await screen.findByRole("link", { name: "Back" });
    expect(back.getAttribute("href")).toBe("/c/pages");
  });

  it("back never targets a settings path", async () => {
    signedIn([siteA], true);
    renderApp("/settings/people");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Roles" }));
    expect((await screen.findByRole("link", { name: "Back" })).getAttribute("href")).toBe("/");
    expect(sessionStorage.getItem("openholm.sidebar.back")).toBeNull();
  });

  it("back does not remember an address that leaves the admin", async () => {
    signedIn([siteA], true);
    renderApp("//evil.com/x");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Settings" }));
    expect((await screen.findByRole("link", { name: "Back" })).getAttribute("href")).toBe("/");
    expect(sessionStorage.getItem("openholm.sidebar.back")).toBeNull();
  });

  it.each(["//evil.com", "/\\evil.com", "https://evil.com"])("back ignores a stored %s", async (stored) => {
    sessionStorage.setItem("openholm.sidebar.back", stored);
    signedIn([siteA], true);
    renderApp("/settings/people");
    expect((await screen.findByRole("link", { name: "Back" })).getAttribute("href")).toBe("/");
  });

  it("back hidden without main items", async () => {
    const m = manifestOf(1, true);
    m.sections = m.sections.filter((s) => s.area !== "main");
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
    });
    renderApp("/settings/people");
    await screen.findByRole("link", { name: "People" });
    const nav = screen.getByRole("navigation", { name: "Settings" });
    expect(within(nav).queryByRole("link", { name: "Back" })).toBeNull();
  });

  it("empty site block hidden", async () => {
    const m = manifestOf(1, true);
    m.sections = m.sections.filter((s) => s.area !== "site");
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
    });
    renderApp("/settings/roles");
    await screen.findByRole("link", { name: "Roles" });
    const nav = screen.getByRole("navigation", { name: "Settings" });
    expect(within(nav).queryByText(/^Site ·/)).toBeNull();
    expect(within(nav).getByText("Workspace · all sites")).toBeTruthy();
  });

  it("settings mode labels the navigation Settings", async () => {
    signedIn([siteA], true);
    renderApp("/settings/people");
    await screen.findByRole("link", { name: "People" });
    expect(screen.getByRole("navigation", { name: "Settings" })).toBeTruthy();
    expect(screen.queryByRole("navigation", { name: "Content" })).toBeNull();
  });

  it("focus follows a mode switch: Settings then Back", async () => {
    signedIn([siteA], true);
    renderApp("/c/pages");
    const user = userEvent.setup();
    // The rail's Settings entry stays in place, so it keeps the focus.
    const entry = await screen.findByRole("link", { name: "Settings" });
    entry.focus();
    await user.keyboard("{Enter}");
    const back = await screen.findByRole("link", { name: "Back" });
    expect(document.activeElement).toBe(entry);
    back.focus();
    // Back leaves settings mode and unmounts itself: focus moves to the active item of the panel.
    await user.keyboard("{Enter}");
    const pages = await screen.findByRole("link", { name: "Pages" });
    await waitFor(() => expect(document.activeElement).toBe(pages));
  });

  it("focus is left alone on the first render", async () => {
    const m = manifestOf(1, true);
    m.sections = m.sections.filter((s) => s.area !== "main");
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
    });
    renderApp("/settings/people");
    await screen.findByRole("link", { name: "People" });
    expect(document.activeElement).toBe(document.body);
  });

  it("a file dropped beside a drop target does not leave the admin", async () => {
    signedIn();
    renderApp("/");
    await screen.findByRole("navigation", { name: "Sections" });
    const files = { types: ["Files"], files: [], dropEffect: "copy" };
    // fireEvent answers false when the event's default was prevented (the browser would open the file).
    expect(fireEvent.dragOver(document.body, { dataTransfer: files })).toBe(false);
    expect(files.dropEffect).toBe("none");
    expect(fireEvent.drop(document.body, { dataTransfer: { types: ["Files"], files: [] } })).toBe(false);
    // Text dragged around is the browser's business.
    expect(fireEvent.dragOver(document.body, { dataTransfer: { types: ["text/plain"], files: [] } })).toBe(true);
  });

  it("site switcher hidden for one site", async () => {
    signedIn();
    renderApp("/");
    await screen.findByRole("navigation", { name: "Sections" });
    expect(screen.queryByRole("button", { name: /^Site:/ })).toBeNull();
  });

  it("switching site refetches the manifest", async () => {
    const api = signedIn([siteA, siteB]);
    renderApp("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Site: site.test" }));
    await waitFor(() => expect(api.count("GET /sites/1/manifest")).toBe(1));
    await user.click(screen.getByRole("option", { name: "studio" }));
    await waitFor(() => expect(api.count("GET /sites/2/manifest")).toBe(1));
    expect(localStorage.getItem("openholm.site")).toBe("2");
  });

  it("opens on the site from ?site= and remembers it", async () => {
    const api = signedIn([siteA, siteB]);
    renderApp("/?site=2");
    await screen.findByRole("button", { name: "Site: studio" });
    await waitFor(() => expect(api.count("GET /sites/2/manifest")).toBe(1));
    expect(api.count("GET /sites/1/manifest")).toBe(0);
    expect(localStorage.getItem("openholm.site")).toBe("2");
  });

  it("an admin link with ?site= and ?m= opens that site and keeps the message", async () => {
    localStorage.setItem("openholm.site", "1");
    const api = signedIn([siteA, siteB]);
    // Any screen: the shell reads ?site= wherever the link lands (the Inbox is a module's screen).
    const { router } = renderApp("/somewhere?site=2&m=7");
    await waitFor(() => expect(api.count("GET /sites/2/manifest")).toBe(1));
    await waitFor(() => expect(router.state.location.search).toBe("?m=7"));
    expect(router.state.location.pathname).toBe("/somewhere");
    expect(api.count("GET /sites/1/manifest")).toBe(0);
  });

  it("falls back to the stored site, then to the first", async () => {
    localStorage.setItem("openholm.site", "2");
    const api = signedIn([siteA, siteB]);
    renderApp("/");
    await waitFor(() => expect(api.count("GET /sites/2/manifest")).toBe(1));
    expect(api.count("GET /sites/1/manifest")).toBe(0);
  });

  it("shows not-found inside the shell for an unknown path", async () => {
    signedIn();
    renderApp("/nowhere/at/all");
    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeTruthy();
    expect(screen.getByRole("navigation", { name: "Sections" })).toBeTruthy();
  });

  it("session expiry opens the dialog and keeps the page mounted", async () => {
    const api = signedIn();
    function Draft() {
      const [text, setText] = useState("");
      return <textarea aria-label="Draft" value={text} onChange={(e) => setText(e.target.value)} />;
    }
    renderTree(
      <Routes>
        <Route element={<Shell />}>
          <Route path="/c/:type/new" element={<Draft />} />
        </Route>
      </Routes>,
      "/c/pages/new",
    );
    const user = userEvent.setup();
    // fireEvent, not user.type: user-event's patched focus() fires the textarea's blur "change" through a nested act()
    // when the modal moves focus inside its mount effect, which makes React warn about a suspended act scope.
    fireEvent.change(await screen.findByLabelText("Draft"), { target: { value: "half-written" } });

    await act(async () => {
      window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
    });
    const dialog = await screen.findByRole("dialog", { name: "Session expired" });
    expect((screen.getByLabelText("Draft") as HTMLTextAreaElement).value).toBe("half-written");

    // Same account only: the email is prefilled and cannot be edited.
    const email = within(dialog).getByLabelText("Email") as HTMLInputElement;
    expect(email.value).toBe("alex@site.test");
    expect(email.readOnly).toBe(true);

    const meBefore = api.count("GET /me");
    await user.type(within(dialog).getByLabelText("Password"), "correct horse battery");
    await user.click(within(dialog).getByRole("button", { name: "Sign in" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.bodies["POST /auth/sign-in"]).toEqual([{ email: "alex@site.test", password: "correct horse battery" }]);
    expect(api.count("GET /me")).toBeGreaterThan(meBefore);
    expect((screen.getByLabelText("Draft") as HTMLTextAreaElement).value).toBe("half-written");
  });

  it("session dialog can switch to another account through a full reload", async () => {
    signedIn();
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, assign });
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    await act(async () => {
      window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
    });
    const dialog = await screen.findByRole("dialog", { name: "Session expired" });
    await userEvent.setup().click(within(dialog).getByRole("button", { name: "Sign in as someone else" }));
    expect(assign).toHaveBeenCalledWith("/sign-in");
  });

  it("applies and stores the theme from the account menu", async () => {
    signedIn();
    renderApp("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Account" }));
    await user.click(screen.getByRole("menuitem", { name: /Dark/ }));
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(localStorage.getItem("openholm.theme")).toBe("dark");
  });

  it("signs out from the account menu and returns to sign-in", async () => {
    const api = signedIn();
    renderApp("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Account" }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
    await waitFor(() => expect(api.count("POST /auth/sign-out")).toBe(1));
    expect(await screen.findByRole("button", { name: "Sign in" })).toBeTruthy();
  });

  it("keeps the mail flag across sign-out, so Forgot password? opens the email form", async () => {
    signedIn([siteA], false, true);
    renderApp("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Account" }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
    await user.click(await screen.findByRole("button", { name: "Forgot password?" }));
    expect(screen.getByRole("button", { name: "Send reset link" })).toBeTruthy();
  });

  describe("site brand", () => {
    const tokens = { light: { accent: "#b3261e" }, dark: { accent: "#ff8a80" } };
    const branded = (withSettings = false) => ({ ...manifestOf(1, withSettings), brand: { logoHasName: false, tokens } });
    const style = () => document.getElementById("openholm-site-brand");
    const record = () => JSON.parse(localStorage.getItem("openholm.siteBrand") ?? "null");
    afterEach(() => style()?.remove());

    function serveBranded(withSettings = true) {
      let session = true;
      return mockApi({
        "GET /auth/state": () => json({ hasUsers: true, signedIn: session }),
        "GET /me": () => json(meOf([siteA, siteB])),
        "GET /sites/1/manifest": () => json(branded(withSettings)),
        "GET /sites/2/manifest": () => json(manifestOf(2)),
        "GET /sites": () => json([siteA, siteB].map((s) => ({ ...s, defaultLocale: "en", locales: [{ code: "en", hidden: false }] }))),
        "POST /auth/sign-out": () => {
          session = false;
          return noContent();
        },
      });
    }

    it("site brand follows site and area", async () => {
      serveBranded();
      // Records what <head> holds in the very commit the shell changes in: a parent's layout effect runs after the
      // shell's own, before any passive effect, so a style left for a passive effect would show here.
      const seen: { path: string; style: boolean }[] = [];
      const { router } = renderTree(
        <Probe seen={seen}>
          <App />
        </Probe>,
        "/c/pages",
      );
      await screen.findByRole("heading", { name: "Pages" });
      await waitFor(() => expect(style()).not.toBeNull());
      expect(style()!.textContent).toContain("--openholm-color-accent: #b3261e;");
      expect(record()).toMatchObject({ site: 1, workspace: ["/settings/roles"] });
      expect(record().css).toContain("#ff8a80");

      // A Workspace screen shows the installation's brand; the record stays for the next load.
      await act(() => router.navigate("/settings/roles"));
      expect(style()).toBeNull();
      expect(record()).not.toBeNull();
      expect(seen.filter((s) => s.path === "/settings/roles").every((s) => !s.style)).toBe(true);

      await act(() => router.navigate("/c/pages"));
      expect(style()).not.toBeNull();
      expect(seen.filter((s) => s.path === "/c/pages").at(-1)?.style).toBe(true);

      // A site with no brand clears the style and the record.
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "Site: site.test" }));
      await user.click(screen.getByRole("option", { name: "studio" }));
      await screen.findByRole("button", { name: "Site: studio" });
      await waitFor(() => expect(style()).toBeNull());
      expect(localStorage.getItem("openholm.siteBrand")).toBeNull();
    });

    it("keeps the record of a site that only changes the logo, without a style", async () => {
      mockApi({
        "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
        "GET /me": () => json(meOf()),
        "GET /sites/1/manifest": () => json({ ...manifestOf(1), brand: { logoHasName: true, logo: { id: "ab", version: "v9" } } }),
        "GET /sites": () => json([{ ...siteA, defaultLocale: "en", locales: [{ code: "en", hidden: false }] }]),
      });
      renderApp("/c/pages");
      await screen.findByRole("heading", { name: "Pages" });
      await waitFor(() => expect(record()).not.toBeNull());
      expect(style()).toBeNull();
      expect(record()).toMatchObject({ site: 1, logo: "/api/v1/sites/1/media/ab/thumb?v=v9", logoHasName: true, css: "" });
    });

    it("applies the stored record before the manifest arrives", async () => {
      localStorage.setItem("openholm.site", "1");
      localStorage.setItem(
        "openholm.siteBrand",
        JSON.stringify({ site: 1, css: "html { --x: 1; }", logo: "/stored-logo.png", logoHasName: false, workspace: [] }),
      );
      mockApi({
        "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
        "GET /me": () => json(meOf()),
        "GET /sites/1/manifest": () => new Promise<Response>(() => {}),
        "GET /sites": () => json([]),
      });
      renderApp("/c/pages");
      // The top bar already carries the stored logo while the manifest is out.
      await screen.findByText("OPENHOLM");
      expect(screen.getAllByRole("banner")[0]!.querySelector("img")?.getAttribute("src")).toBe("/stored-logo.png");
    });

    it("sign-out clears the record and the style", async () => {
      serveBranded();
      renderApp("/c/pages");
      await screen.findByRole("heading", { name: "Pages" });
      await waitFor(() => expect(style()).not.toBeNull());
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Account" }));
      await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
      expect(await screen.findByRole("button", { name: "Sign in" })).toBeTruthy();
      expect(localStorage.getItem("openholm.siteBrand")).toBeNull();
      expect(style()).toBeNull();
    });
  });
});
