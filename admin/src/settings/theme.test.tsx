import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { components } from "../api/schema";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

type ThemeRow = { id: string; name: string; version: string; description: string; missingModules: string[] };

type Impact = components["schemas"]["ThemeImpact"];
type ImpactPage = components["schemas"]["ImpactPage"];

const noImpact: Impact = {
  pagesWithUnavailableBlocks: 0,
  lostMenuSlots: [],
  pagesWithHiddenErrors: 0,
  blockPages: [],
  blockPagesRestricted: 0,
  hiddenErrorPages: [],
  hiddenErrorPagesRestricted: 0,
};

const accent = {
  id: "theme_default",
  label: "Default",
  scope: "site",
  schema: { type: "object", properties: { accent: { type: "string", title: "Accent colour" } } },
  value: { accent: "#0000ee" },
};

const defaultTheme: ThemeRow = { id: "default", name: "Default", version: "0.3.0", description: "Plain, fast theme every installation has", missingModules: [] };
const product: ThemeRow = { id: "product", name: "Product", version: "1.2.0", description: "A landing page theme", missingModules: [] };

// An admin whose manifest lists the Theme item, over a server that keeps the site's theme in memory.
function signedIn(themes: ThemeRow[], impact: Partial<Impact> = {}, canModules = true) {
  let current = "default";
  let list = themes;
  const m = manifestOf(1, true);
  m.permissions = canModules ? [...m.permissions, "themes.manage", "modules.manage"] : [...m.permissions, "themes.manage"];
  sectionIn(m, "site.look").items.unshift({ id: "theme", label: "Theme", route: "/settings/theme" });
  (m as Record<string, unknown>)["menuSlots"] = [
    { slot: "header", label: "Header" },
    { slot: "footer", label: "Footer" },
  ];
  const locales = [{ code: "en", hidden: false }];
  const state = () => ({ current: list.find((x) => x.id === current), themes: list, locales, ...(current === "default" ? { settings: accent } : {}) });
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/theme": () => json(state()),
    "GET /sites/1/theme/impact": () => json({ ...noImpact, ...impact }),
    "PUT /sites/1/theme": async (req) => {
      const body = (await req.json()) as { theme: string; enableModules?: string[] };
      const th = list.find((x) => x.id === body.theme)!;
      const off = th.missingModules.filter((x) => !(body.enableModules ?? []).includes(x));
      if (off.length > 0) return problem(422, "modules_off", { modules: off });
      list = list.map((x) => (x.id === th.id ? { ...x, missingModules: [] } : x));
      current = th.id;
      return json(state());
    },
    "PUT /sites/1/settings/theme_default": async (req) => json({ ...accent, value: await req.json() }),
  });
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("theme", () => {
  test("switch theme with confirm and impact", async () => {
    const api = signedIn([defaultTheme, product], { pagesWithUnavailableBlocks: 2, lostMenuSlots: ["footer"] });
    renderApp("/settings/theme");
    expect(await screen.findByRole("heading", { level: 1, name: "Theme" })).toBeTruthy();
    const current = await screen.findByRole("list", { name: "Current theme" });
    expect(within(current).getByText("Default")).toBeTruthy();
    expect(within(current).getByText("0.3.0")).toBeTruthy();
    expect(within(current).getByText("Plain, fast theme every installation has")).toBeTruthy();
    // The theme's settings below, from theme-get.
    expect(screen.getByRole("heading", { level: 2, name: "Theme settings" }).parentElement?.className).not.toContain("repeats");
    expect(screen.getByRole("heading", { level: 2, name: "Theme" }).parentElement?.className).toContain("repeats");
    expect((screen.getByLabelText(/Accent colour/) as HTMLInputElement).value).toBe("#0000ee");
    // The languages come with theme-get: locales-list needs site.settings, which a themes.manage role may lack.
    expect(api.count("GET /sites/1/locales")).toBe(0);

    fireEvent.click(screen.getByRole("button", { name: "Change theme…" }));
    const list = screen.getByRole("list", { name: "Themes in this build" });
    expect(within(list).getByText("Current")).toBeTruthy();
    expect(within(list).getByText("A landing page theme")).toBeTruthy();

    // Asked first, with what changes; Cancel keeps the theme.
    fireEvent.click(within(list).getByRole("button", { name: "Switch to Product…" }));
    let dialog = await screen.findByRole("dialog", { name: "Switch to Product?" });
    expect(within(dialog).getByText("The website takes the look of Product at once. Content stays as it is.")).toBeTruthy();
    expect(within(dialog).getByText("2 pages use blocks Product lacks: they stay in the content but are not shown.")).toBeTruthy();
    expect(within(dialog).getByText("Menus not shown any more: Footer. Their items are kept.")).toBeTruthy();
    // Visible outside: focus starts on Cancel, so Enter never confirms.
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" })));
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.count("PUT /sites/1/theme")).toBe(0);
    expect(api.calls).toContain("GET /sites/1/theme/impact");

    fireEvent.click(within(list).getByRole("button", { name: "Switch to Product…" }));
    dialog = await screen.findByRole("dialog", { name: "Switch to Product?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Switch theme" }));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Current theme" })).getByText("Product")).toBeTruthy());
    expect(api.bodies["PUT /sites/1/theme"]).toEqual([{ theme: "product" }]);
    expect(screen.getByText("Switched to Product — live on site.test.")).toBeTruthy();
    expect(screen.queryByRole("list", { name: "Themes in this build" })).toBeNull();
    expect(screen.getByText("Product has no settings.")).toBeTruthy();
    // Menu slots and block types follow the theme: the manifest is read again.
    await waitFor(() => expect(api.count("GET /sites/1/manifest")).toBeGreaterThan(1));
  });

  test("confirm names pages whose hidden values fail their checks", async () => {
    signedIn([defaultTheme, product], { pagesWithUnavailableBlocks: 0, lostMenuSlots: [], pagesWithHiddenErrors: 3 });
    renderApp("/settings/theme");
    fireEvent.click(await screen.findByRole("button", { name: "Change theme…" }));
    fireEvent.click(within(screen.getByRole("list", { name: "Themes in this build" })).getByRole("button", { name: "Switch to Product…" }));
    const dialog = await screen.findByRole("dialog", { name: "Switch to Product?" });
    expect(within(dialog).getByText("3 pages have hidden values Product will show that fail their checks: fix them first, or those pages may not show.")).toBeTruthy();
  });

  test("confirm names the pages and blocks, a long list in two steps", async () => {
    const page = (n: number, over: Partial<ImpactPage> = {}): ImpactPage => ({
      type: "pages.page", doc: `d${n}`, entry: `e${n}`, locale: "en", title: `Page ${n}`, items: ["Pricing"], liveOnly: false, ...over,
    });
    signedIn([defaultTheme, product], {
      pagesWithUnavailableBlocks: 8,
      blockPages: [page(1, { title: "Home", locale: "uk", items: ["Pricing", "Hero"] }), page(2, { liveOnly: true }), page(3, { title: "" }), page(4), page(5), page(6), page(7)],
      blockPagesRestricted: 1,
      pagesWithHiddenErrors: 1,
      hiddenErrorPages: [page(9, { title: "Contacts", items: ["Summary", "Text (block 3)"] })],
    });
    renderApp("/settings/theme");
    fireEvent.click(await screen.findByRole("button", { name: "Change theme…" }));
    fireEvent.click(within(screen.getByRole("list", { name: "Themes in this build" })).getByRole("button", { name: "Switch to Product…" }));
    const dialog = await screen.findByRole("dialog", { name: "Switch to Product?" });
    const line = (title: string) => within(dialog).getByRole("link", { name: title }).closest("li")!.textContent;

    expect(line("Home")).toBe("Home (uk): Pricing, Hero");
    expect(line("Page 2")).toBe("Page 2 (en, published version only): Pricing");
    expect(line("Untitled")).toBe("Untitled (en): Pricing");
    expect(line("Contacts")).toBe("Contacts (en): Summary, Text (block 3)");
    // The editor opens beside the question, on this site.
    const home = within(dialog).getByRole("link", { name: "Home" });
    expect(home.getAttribute("href")).toBe("/c/pages.page/e1?site=1");
    expect(home.getAttribute("target")).toBe("_blank");
    expect(within(dialog).getByText("+ 1 you cannot open")).toBeTruthy();

    expect(within(dialog).queryByRole("link", { name: "Page 6" })).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "+ 2 more" }));
    expect(line("Page 7")).toBe("Page 7 (en): Pricing");
    expect(document.activeElement).toBe(within(dialog).getByRole("link", { name: "Page 6" }));
    expect(within(dialog).queryByRole("button", { name: /more$/ })).toBeNull();
  });

  test("enable module and switch", async () => {
    const api = signedIn([defaultTheme, { ...product, missingModules: ["forms"] }]);
    renderApp("/settings/theme");
    fireEvent.click(await screen.findByRole("button", { name: "Change theme…" }));
    const list = screen.getByRole("list", { name: "Themes in this build" });
    expect(within(list).getByText("Product needs forms, which is off on this site.")).toBeTruthy();
    expect(within(list).queryByRole("button", { name: "Switch to Product…" })).toBeNull();

    fireEvent.click(within(list).getByRole("button", { name: "Enable forms and switch" }));
    const dialog = await screen.findByRole("dialog", { name: "Switch to Product?" });
    expect(within(dialog).getByText("forms is switched on for this site first.")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Switch theme" }));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Current theme" })).getByText("Product")).toBeTruthy());
    expect(api.bodies["PUT /sites/1/theme"]).toEqual([{ theme: "product", enableModules: ["forms"] }]);
    // The Modules screen and the menu follow.
    await waitFor(() => expect(api.count("GET /sites/1/manifest")).toBeGreaterThan(1));
  });

  test("without modules.manage a theme needing an off module only says why", async () => {
    signedIn([defaultTheme, { ...product, missingModules: ["forms"] }], undefined, false);
    renderApp("/settings/theme");
    fireEvent.click(await screen.findByRole("button", { name: "Change theme…" }));
    const list = screen.getByRole("list", { name: "Themes in this build" });
    expect(within(list).getByText("Product needs forms, which is off on this site.")).toBeTruthy();
    expect(within(list).queryByRole("button", { name: "Enable forms and switch" })).toBeNull();
  });

  test("saves the theme settings live", async () => {
    const api = signedIn([defaultTheme, product]);
    renderApp("/settings/theme");
    const field = (await screen.findByLabelText(/Accent colour/)) as HTMLInputElement;
    fireEvent.change(field, { target: { value: "#5e43b5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(api.bodies["PUT /sites/1/settings/theme_default"]).toEqual([{ accent: "#5e43b5" }]));
    await screen.findByText("Saved — live on site.test.");
  });

  test("switching with unsaved theme settings asks to discard them", async () => {
    const api = signedIn([defaultTheme, product]);
    renderApp("/settings/theme");
    const field = (await screen.findByLabelText(/Accent colour/)) as HTMLInputElement;
    fireEvent.change(field, { target: { value: "#5e43b5" } });
    fireEvent.click(screen.getByRole("button", { name: "Change theme…" }));
    const list = screen.getByRole("list", { name: "Themes in this build" });

    // Cancel keeps the edits and the theme.
    fireEvent.click(within(list).getByRole("button", { name: "Switch to Product…" }));
    let dialog = await screen.findByRole("dialog", { name: "Switch to Product?" });
    expect(within(dialog).getByText("Your unsaved changes to the theme settings are discarded.")).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" })));
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((screen.getByLabelText(/Accent colour/) as HTMLInputElement).value).toBe("#5e43b5");
    expect(api.count("PUT /sites/1/theme")).toBe(0);

    // Discard and switch: the theme changes, the edits are not saved.
    fireEvent.click(within(list).getByRole("button", { name: "Switch to Product…" }));
    dialog = await screen.findByRole("dialog", { name: "Switch to Product?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Discard changes and switch" }));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "Current theme" })).getByText("Product")).toBeTruthy());
    expect(api.count("PUT /sites/1/settings/theme_default")).toBe(0);
    expect(screen.queryByRole("region", { name: "Unsaved changes" })).toBeNull();
  });

  test("switching without edits does not mention them", async () => {
    signedIn([defaultTheme, product]);
    renderApp("/settings/theme");
    fireEvent.click(await screen.findByRole("button", { name: "Change theme…" }));
    fireEvent.click(within(screen.getByRole("list", { name: "Themes in this build" })).getByRole("button", { name: "Switch to Product…" }));
    const dialog = await screen.findByRole("dialog", { name: "Switch to Product?" });
    expect(within(dialog).queryByText("Your unsaved changes to the theme settings are discarded.")).toBeNull();
    expect(within(dialog).getByRole("button", { name: "Switch theme" })).toBeTruthy();
  });

  test("is not found without the Theme item", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifestOf(1, true)),
    });
    renderApp("/settings/theme");
    await screen.findByText("Page not found");
  });
});
