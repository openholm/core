import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

type Mod = { name: string; version: string; description: string; enabled: boolean; lockedBy?: { kind: "theme" | "module"; name: string } };

// An admin whose manifest lists the Modules item, over a server that keeps the switches in memory.
function signedIn(start: Mod[]) {
  let mods = start;
  const m = manifestOf(1, true);
  sectionIn(m, "site.look").items.unshift({ id: "modules", label: "Modules", route: "/settings/modules" });
  const put = (name: string) => async (req: Request) => {
    const { enabled } = (await req.json()) as { enabled: boolean };
    const mod = mods.find((x) => x.name === name)!;
    if (!enabled && mod.lockedBy) return problem(409, "module_locked", { lockedBy: mod.lockedBy });
    mods = mods.map((x) => (x.name === name ? { ...x, enabled } : x));
    return json(mods.find((x) => x.name === name));
  };
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/modules": () => json(mods),
    "PUT /sites/1/modules/seo": put("seo"),
    "PUT /sites/1/modules/pages": put("pages"),
  });
}

const modules: Mod[] = [
  { name: "content", version: "0.2.0", description: "Documents, drafts, history and translations", enabled: true, lockedBy: { kind: "module", name: "pages" } },
  { name: "pages", version: "0.1.1", description: "Pages and the page builder", enabled: true, lockedBy: { kind: "theme", name: "Product" } },
  { name: "seo", version: "0.1.0", description: "Search engine tags, sitemap, robots and redirects", enabled: true },
];

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("modules", () => {
  test("switching a module off asks first", async () => {
    const api = signedIn(modules);
    renderApp("/settings/modules");
    expect(await screen.findByRole("heading", { level: 1, name: "Modules" })).toBeTruthy();
    const seo = await screen.findByRole("switch", { name: "seo on for this site" });
    expect(seo.getAttribute("aria-checked")).toBe("true");
    expect(screen.getByText("Search engine tags, sitemap, robots and redirects")).toBeTruthy();

    // Asked first; Cancel leaves it on.
    fireEvent.click(seo);
    let dialog = await screen.findByRole("dialog", { name: "Switch off seo?" });
    expect(
      within(dialog).getByText("Its sections and pages disappear from this site. The data stays and comes back if you switch it on again."),
    ).toBeTruthy();
    // Visible outside: focus starts on Cancel, so Enter never confirms.
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" })));
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.count("PUT /sites/1/modules/seo")).toBe(0);

    fireEvent.click(seo);
    dialog = await screen.findByRole("dialog", { name: "Switch off seo?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Switch off" }));
    await waitFor(() => expect(screen.getByRole("switch", { name: "seo on for this site" }).getAttribute("aria-checked")).toBe("false"));
    expect(api.bodies["PUT /sites/1/modules/seo"]).toEqual([{ enabled: false }]);
    // The menu follows: the manifest is read again.
    await waitFor(() => expect(api.count("GET /sites/1/manifest")).toBeGreaterThan(1));

    // Switching on takes effect at once.
    await waitFor(() => expect((screen.getByRole("switch", { name: "seo on for this site" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("switch", { name: "seo on for this site" }));
    await waitFor(() => expect(screen.getByRole("switch", { name: "seo on for this site" }).getAttribute("aria-checked")).toBe("true"));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.bodies["PUT /sites/1/modules/seo"]).toEqual([{ enabled: false }, { enabled: true }]);
  });

  test("locked module shows why", async () => {
    const api = signedIn(modules);
    renderApp("/settings/modules");
    const pages = await screen.findByRole("switch", { name: "pages on for this site" });
    expect((pages as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText("Needed by theme Product")).toBeTruthy();
    const content = screen.getByRole("switch", { name: "content on for this site" });
    expect((content as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText("Needed by pages")).toBeTruthy();
    // The reason is the switch's description, so a screen reader says why it is off-limits.
    const reason = (sw: HTMLElement) => document.getElementById(sw.getAttribute("aria-describedby") ?? "")?.textContent;
    expect(reason(pages)).toBe("Needed by theme Product");
    expect(reason(content)).toBe("Needed by pages");
    expect(screen.getByRole("switch", { name: "seo on for this site" }).getAttribute("aria-describedby")).toBeNull();
    expect((screen.getByRole("switch", { name: "seo on for this site" }) as HTMLButtonElement).disabled).toBe(false);
    fireEvent.click(pages);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.count("PUT /sites/1/modules/pages")).toBe(0);
  });

  test("is not found without the Modules item", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifestOf(1, true)),
    });
    renderApp("/settings/modules");
    await screen.findByText("Page not found");
  });
});
