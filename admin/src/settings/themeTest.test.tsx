import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { components } from "../api/schema";
import { formatDateTime } from "../content/format";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

type ThemeTest = NonNullable<components["schemas"]["ThemeTestOut"]>;
type Impact = components["schemas"]["ThemeImpact"];

const noImpact: Impact = {
  pagesWithUnavailableBlocks: 0,
  lostMenuSlots: [],
  pagesWithHiddenErrors: 0,
  blockPages: [],
  blockPagesRestricted: 0,
  hiddenErrorPages: [],
  hiddenErrorPagesRestricted: 0,
};

const group = (id: string, title: string) => ({
  id,
  label: id,
  scope: "site",
  schema: { type: "object", properties: { accent: { type: "string", title } } },
  value: { accent: "#0000ee" },
});

const themeRow = (id: string, name: string, missingModules: string[] = []) =>
  ({ id, name, version: "1.0.0", description: "", missingModules });

const draftOf = (over: Partial<ThemeTest> = {}): ThemeTest => ({
  name: "vantage-2027-01",
  arms: [{ theme: "b", name: "Vantage", share: 50 }],
  running: false,
  startedAt: "",
  notInBuild: [],
  ...over,
});

interface Setup {
  test?: ThemeTest | null;
  missing?: string[];
  impact?: Partial<Impact>;
  routes?: Parameters<typeof mockApi>[0];
}

// A server that keeps the site's theme and test in memory: "default" is current; "b" (Vantage) and "c" (Other) are
// compiled too.
function signedIn({ test: initial = null, missing = [], impact = {}, routes = {} }: Setup = {}) {
  let current = "default";
  let now = initial;
  const themes = [themeRow("default", "Console"), themeRow("b", "Vantage", missing), themeRow("c", "Other")];
  const m = manifestOf(1, true);
  m.permissions = [...m.permissions, "themes.manage", "modules.manage"];
  sectionIn(m, "site.look").items.unshift({ id: "theme", label: "Theme", route: "/settings/theme" });
  const state = () => ({
    current: themes.find((x) => x.id === current),
    themes,
    locales: [{ code: "en", hidden: false }],
    settings: group(`theme_${current}`, current === "default" ? "Accent colour" : "Vantage colour"),
    test: now,
    testSettings: now ? [group("theme_b", "Vantage colour")] : [],
  });
  const api = mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/theme": () => json(state()),
    "GET /sites/1/theme/impact": () => json({ ...noImpact, ...impact }),
    "PUT /sites/1/theme/test": async (req) => {
      const body = (await req.json()) as { name: string; arms: { theme: string; share: number }[] };
      const named = body.arms.map((a) => ({ ...a, name: themes.find((t) => t.id === a.theme)!.name }));
      now = draftOf({ name: body.name, arms: named });
      return json(state());
    },
    "POST /sites/1/theme/test/start": () => {
      now = { ...now!, running: true, startedAt: new Date(2027, 0, 4, 10, 20).toISOString() };
      return json(state());
    },
    "POST /sites/1/theme/test/stop": async (req) => {
      current = ((await req.json()) as { theme: string }).theme;
      now = null;
      return json(state());
    },
    "DELETE /sites/1/theme/test": () => {
      now = null;
      return noContent();
    },
    "PUT /sites/1/settings/theme_default": async (req) =>
      json({ ...group("theme_default", "Accent colour"), value: await req.json() }),
    "PUT /sites/1/settings/theme_b": async (req) =>
      json({ ...group("theme_b", "Vantage colour"), value: await req.json() }),
    ...routes,
  });
  return {
    ...api,
    api,
    // Someone else stops the test.
    halt: () => {
      now = null;
    },
    run: () => {
      now = draftOf({ running: true, startedAt: new Date(2027, 0, 4, 10, 20).toISOString() });
    },
  };
}

const section = async () => (await screen.findByRole("heading", { level: 2, name: "Theme test" })).closest("section")!;
const type = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } });
const button = (el: HTMLElement, name: string) => within(el).getByRole("button", { name }) as HTMLButtonElement;

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("theme test", () => {
  test("sets up a draft and sends it; the current share follows the typed one", async () => {
    const { api } = signedIn();
    renderApp("/settings/theme");
    const sec = await section();
    expect(within(sec).getByText(/Part of the visitors see another theme\./)).toBeTruthy();
    fireEvent.click(button(sec, "Set up a test"));
    type(within(sec).getByLabelText("Test name"), "vantage-2027-01");
    const hint = "Sent to your analytics with the theme. Lowercase letters, digits and hyphens.";
    expect(within(sec).getByText(hint)).toBeTruthy();
    expect((within(sec).getByLabelText(/^Theme/) as HTMLSelectElement).value).toBe("b");
    const current = within(sec).getByText("Console").closest("li")!;
    expect(within(current).getByText("50 %")).toBeTruthy();
    type(within(sec).getByLabelText("Share, %"), "30");
    expect(within(current).getByText("70 %")).toBeTruthy();
    type(within(sec).getByLabelText("Share, %"), "50");
    expect(button(sec, "Start test…").disabled).toBe(true);
    fireEvent.click(button(sec, "Save"));
    await waitFor(() => expect(button(sec, "Start test…").disabled).toBe(false));
    const sent = { name: "vantage-2027-01", arms: [{ theme: "b", share: 50 }] };
    expect(api.bodies["PUT /sites/1/theme/test"]).toEqual([sent]);
    await waitFor(() => expect(api.count("GET /sites/1/manifest")).toBeGreaterThan(1));
  });

  test("shows a server error at its input", async () => {
    signedIn({
      routes: {
        "PUT /sites/1/theme/test": () =>
          problem(422, "invalid_test", {
            errors: [{ location: "/arms/0/share", message: "a share is 1 to 99 percent" }],
          }),
      },
    });
    renderApp("/settings/theme");
    const sec = await section();
    fireEvent.click(button(sec, "Set up a test"));
    type(within(sec).getByLabelText("Share, %"), "200");
    fireEvent.click(button(sec, "Save"));
    await within(sec).findByText("a share is 1 to 99 percent");
    expect(within(sec).getByLabelText("Share, %").getAttribute("aria-invalid")).toBe("true");
    type(within(sec).getByLabelText("Share, %"), "20");
    expect(within(sec).queryByText("a share is 1 to 99 percent")).toBeNull();
  });

  test("adds up to the themes there are and removes a row", async () => {
    signedIn();
    renderApp("/settings/theme");
    const sec = await section();
    fireEvent.click(button(sec, "Set up a test"));
    expect(button(sec, "Remove Vantage").disabled).toBe(true);
    fireEvent.click(button(sec, "Add a theme"));
    expect(within(sec).getAllByLabelText(/^Theme/)).toHaveLength(2);
    expect(within(sec).queryByRole("button", { name: "Add a theme" })).toBeNull();
    fireEvent.click(button(sec, "Remove Other"));
    expect(within(sec).getAllByLabelText(/^Theme/)).toHaveLength(1);
    // Nothing saved: removing the draft needs no request.
    fireEvent.click(button(sec, "Remove"));
    expect(button(sec, "Set up a test")).toBeTruthy();
  });

  test("removes a saved draft", async () => {
    const { api } = signedIn({ test: draftOf() });
    renderApp("/settings/theme");
    const sec = await section();
    fireEvent.click(button(sec, "Remove"));
    await within(sec).findByRole("button", { name: "Set up a test" });
    expect(api.count("DELETE /sites/1/theme/test")).toBe(1);
  });

  test("start waits for a save, lists the pages, switches modules on and ignores Enter", async () => {
    const where = { type: "pages.page", doc: "d1", entry: "e1", locale: "en" };
    const page = { ...where, title: "Services", items: ["Table"], liveOnly: false };
    const impact = { pagesWithUnavailableBlocks: 1, blockPages: [page] };
    const { api } = signedIn({ test: draftOf(), missing: ["forms"], impact });
    renderApp("/settings/theme");
    const sec = await section();
    expect(within(sec).getByText("Vantage needs forms, which is off on this site.")).toBeTruthy();
    await within(sec).findByRole("link", { name: "Services" });

    type(within(sec).getByLabelText("Test name"), "other");
    expect(button(sec, "Start test…").disabled).toBe(true);
    fireEvent.click(button(sec, "Save"));
    await waitFor(() => expect(button(sec, "Start test…").disabled).toBe(false));

    fireEvent.click(button(sec, "Start test…"));
    const dialog = await screen.findByRole("dialog", { name: "Start the test?" });
    expect(within(dialog).getByText("forms is switched on for this site first.")).toBeTruthy();
    const lacks = "1 page uses blocks Vantage lacks: they stay in the content but are not shown.";
    expect(within(dialog).getByText(lacks)).toBeTruthy();
    expect(within(dialog).getByRole("link", { name: "Services" })).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(button(dialog, "Cancel")));
    fireEvent.keyDown(dialog, { key: "Enter" });
    expect(api.count("POST /sites/1/theme/test/start")).toBe(0);
    fireEvent.click(button(dialog, "Start test"));
    await within(sec).findByText("Running");
    expect(api.bodies["POST /sites/1/theme/test/start"]).toEqual([{ enableModules: ["forms"] }]);
  });

  test("running: nothing to edit, and stop keeps the chosen theme", async () => {
    const startedAt = new Date(2027, 0, 4, 10, 20).toISOString();
    const { api } = signedIn({ test: draftOf({ running: true, startedAt }) });
    renderApp("/settings/theme");
    const sec = await section();
    expect(formatDateTime(startedAt)).toBe("2027-01-04 10:20");
    expect(within(sec).getByText("since 2027-01-04 10:20")).toBeTruthy();
    expect(within(sec).getByText("vantage-2027-01")).toBeTruthy();
    expect(within(sec).queryByRole("textbox")).toBeNull();
    expect(within(sec).queryByRole("combobox")).toBeNull();
    expect(screen.queryByRole("button", { name: "Change theme…" })).toBeNull();
    expect(screen.getByText("To change the theme, stop the test first.")).toBeTruthy();

    fireEvent.click(button(sec, "Stop test…"));
    const dialog = await screen.findByRole("dialog", { name: "Stop the test?" });
    const stays = within(dialog).getByRole("group", { name: "Which theme stays?" });
    expect((within(stays).getByLabelText("Console") as HTMLInputElement).checked).toBe(true);
    await waitFor(() => expect(document.activeElement).toBe(button(dialog, "Cancel")));
    fireEvent.keyDown(within(stays).getByLabelText("Vantage"), { key: "Enter" });
    expect(api.count("POST /sites/1/theme/test/stop")).toBe(0);
    fireEvent.click(within(stays).getByLabelText("Vantage"));
    await waitFor(() => expect(button(dialog, "Stop test").disabled).toBe(false));
    fireEvent.click(button(dialog, "Stop test"));
    await within(sec).findByRole("button", { name: "Set up a test" });
    expect(api.bodies["POST /sites/1/theme/test/stop"]).toEqual([{ theme: "b" }]);
  });

  test("theme-put refused while a test runs says so and reloads", async () => {
    const server = signedIn({ routes: { "PUT /sites/1/theme": () => (server.run(), problem(409, "test_running")) } });
    renderApp("/settings/theme");
    fireEvent.click(await screen.findByRole("button", { name: "Change theme…" }));
    fireEvent.click(screen.getByRole("button", { name: "Switch to Vantage…" }));
    fireEvent.click(button(await screen.findByRole("dialog"), "Switch theme"));
    await screen.findByText("A theme test is running. Stop it first.");
    await screen.findByText("To change the theme, stop the test first.");
  });

  test("theme settings: a switch between the tested themes, each saving its own group", async () => {
    const { api } = signedIn({ test: draftOf() });
    renderApp("/settings/theme");
    const tabs = await screen.findByRole("radiogroup", { name: "Theme settings" });
    type(screen.getByLabelText(/Accent colour/), "#111111");

    // Unsaved edits ask before the switch.
    fireEvent.click(within(tabs).getByRole("radio", { name: "Vantage" }));
    let dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    fireEvent.click(button(dialog, "Stay"));
    expect((screen.getByLabelText(/Accent colour/) as HTMLInputElement).value).toBe("#111111");
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(api.bodies["PUT /sites/1/settings/theme_default"]).toEqual([{ accent: "#111111" }]));
    await screen.findByText("Saved — live on site.test.");

    const vantageTab = within(screen.getByRole("radiogroup", { name: "Theme settings" }));
    fireEvent.click(vantageTab.getByRole("radio", { name: "Vantage" }));
    type(await screen.findByLabelText(/Vantage colour/), "#222222");
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(api.bodies["PUT /sites/1/settings/theme_b"]).toEqual([{ accent: "#222222" }]));
    await waitFor(() => expect(screen.queryByRole("region", { name: "Unsaved changes" })).toBeNull());

    type(screen.getByLabelText(/Vantage colour/), "#333333");
    const consoleTab = within(screen.getByRole("radiogroup", { name: "Theme settings" }));
    fireEvent.click(consoleTab.getByRole("radio", { name: "Console" }));
    dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
    fireEvent.click(button(dialog, "Leave"));
    expect((await screen.findByLabelText(/Accent colour/) as HTMLInputElement).value).toBe("#111111");
    expect(api.count("PUT /sites/1/settings/theme_b")).toBe(1);
  });

  test("warns about a theme this build lacks", async () => {
    signedIn({ test: draftOf({ arms: [{ theme: "gone", name: "gone", share: 50 }], notInBuild: ["gone"] }) });
    renderApp("/settings/theme");
    const sec = await section();
    expect(within(sec).getByText("gone is not in this build: all visitors see the current theme.")).toBeTruthy();
    expect(button(sec, "Start test…").disabled).toBe(true);
  });

  const settingsTab = (name: string) =>
    fireEvent.click(within(screen.getByRole("radiogroup", { name: "Theme settings" })).getByRole("radio", { name }));
  const accentValue = (label: RegExp) => (screen.getByLabelText(label) as HTMLInputElement).value;
  const discarded = "Your unsaved changes to the theme settings are discarded.";

  test("a theme that left the test is not the open settings tab when it comes back", async () => {
    signedIn({ test: draftOf() });
    renderApp("/settings/theme");
    await screen.findByRole("radiogroup", { name: "Theme settings" });
    settingsTab("Vantage");
    const sec = await section();
    fireEvent.click(button(sec, "Remove"));
    await within(sec).findByRole("button", { name: "Set up a test" });
    type(screen.getByLabelText(/Accent colour/), "#111111");
    fireEvent.click(button(sec, "Set up a test"));
    type(within(sec).getByLabelText("Test name"), "again");
    fireEvent.click(button(sec, "Save"));
    await screen.findByRole("radiogroup", { name: "Theme settings" });
    expect(accentValue(/Accent colour/)).toBe("#111111");
  });

  test("a draft edit does not come back after the test ran elsewhere", async () => {
    const server = signedIn({
      test: draftOf(),
      routes: {
        "PUT /sites/1/theme/test": () => (server.run(), problem(409, "test_running")),
        "POST /sites/1/theme/test/stop": () => (server.halt(), problem(409, "no_test")),
      },
    });
    renderApp("/settings/theme");
    const sec = await section();
    type(within(sec).getByLabelText("Test name"), "stale-edit");
    fireEvent.click(button(sec, "Save"));
    await within(sec).findByText("Running");
    fireEvent.click(button(sec, "Stop test…"));
    const dialog = await screen.findByRole("dialog");
    await waitFor(() => expect(button(dialog, "Stop test").disabled).toBe(false));
    fireEvent.click(button(dialog, "Stop test"));
    await within(sec).findByRole("button", { name: "Set up a test" });
    expect(within(sec).queryByLabelText("Test name")).toBeNull();
  });

  test("a share takes digits only, and is sent as typed", async () => {
    const { api } = signedIn();
    renderApp("/settings/theme");
    const sec = await section();
    fireEvent.click(button(sec, "Set up a test"));
    const share = within(sec).getByLabelText("Share, %") as HTMLInputElement;
    type(share, "30.5");
    type(share, "abc");
    expect(share.value).toBe("50");
    type(share, "200");
    fireEvent.click(button(sec, "Save"));
    await waitFor(() => expect(api.count("PUT /sites/1/theme/test")).toBe(1));
    expect(api.bodies["PUT /sites/1/theme/test"]).toEqual([{ name: "", arms: [{ theme: "b", share: 200 }] }]);
  });

  test("a start refused for a module names only the themes that need it", async () => {
    const two = [
      { theme: "b", name: "Vantage", share: 30 },
      { theme: "c", name: "Other", share: 30 },
    ];
    signedIn({
      test: draftOf({ arms: two }),
      missing: ["forms"],
      routes: { "POST /sites/1/theme/test/start": () => problem(422, "modules_off", { modules: ["forms"] }) },
    });
    renderApp("/settings/theme");
    const sec = await section();
    fireEvent.click(button(sec, "Start test…"));
    fireEvent.click(button(await screen.findByRole("dialog"), "Start test"));
    const needs = "Vantage needs forms, which is off on this site.";
    await waitFor(() => expect(within(sec).getAllByText(needs)).toHaveLength(2));
  });

  test("stop waits for the picked theme's pages, but not for a check that failed", async () => {
    const asked: string[] = [];
    let answer: (r: Response) => void = () => {};
    signedIn({
      test: draftOf({ running: true, startedAt: new Date(2027, 0, 4, 10, 20).toISOString() }),
      routes: {
        "GET /sites/1/theme/impact": (req) =>
          new Promise<Response>((done) => {
            asked.push(new URL(req.url).searchParams.get("to")!);
            answer = done;
          }),
      },
    });
    renderApp("/settings/theme");
    const sec = await section();
    fireEvent.click(button(sec, "Stop test…"));
    const dialog = await screen.findByRole("dialog", { name: "Stop the test?" });
    expect(button(dialog, "Stop test").disabled).toBe(true);
    await waitFor(() => expect(asked).toEqual(["default"]));
    answer(problem(404, "not_found"));
    await within(dialog).findByRole("alert");
    expect(button(dialog, "Stop test").disabled).toBe(false);
    fireEvent.click(within(dialog).getByLabelText("Vantage"));
    expect(button(dialog, "Stop test").disabled).toBe(true);
    await waitFor(() => expect(asked).toEqual(["default", "b"]));
    answer(problem(404, "not_found"));
    await within(dialog).findByRole("alert");
    expect(button(dialog, "Stop test").disabled).toBe(false);
  });

  test("the stop dialog lists what the current theme does not show", async () => {
    signedIn({
      test: draftOf({ running: true, startedAt: new Date(2027, 0, 4, 10, 20).toISOString() }),
      impact: { pagesWithUnavailableBlocks: 2 },
    });
    renderApp("/settings/theme");
    fireEvent.click(button(await section(), "Stop test…"));
    const dialog = await screen.findByRole("dialog", { name: "Stop the test?" });
    const line = "2 pages use blocks Console lacks: they stay in the content but are not shown.";
    expect(await within(dialog).findByText(line)).toBeTruthy();
  });

  test("saving or removing a draft asks before it takes unsaved settings away", async () => {
    const { api } = signedIn({ test: draftOf() });
    renderApp("/settings/theme");
    await screen.findByRole("radiogroup", { name: "Theme settings" });
    settingsTab("Vantage");
    type(screen.getByLabelText(/Vantage colour/), "#222222");
    const sec = await section();
    const answer = async (name: string) => {
      const dialog = await screen.findByRole("dialog", { name: "Leave without saving?" });
      fireEvent.click(button(dialog, name));
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    };

    fireEvent.click(button(sec, "Remove"));
    await answer("Stay");
    type(within(sec).getByLabelText(/^Theme/), "c");
    fireEvent.click(button(sec, "Save"));
    await answer("Stay");
    expect(api.count("DELETE /sites/1/theme/test")).toBe(0);
    expect(api.count("PUT /sites/1/theme/test")).toBe(0);
    expect(accentValue(/Vantage colour/)).toBe("#222222");

    fireEvent.click(button(sec, "Save"));
    await answer("Leave");
    await waitFor(() => expect(api.count("PUT /sites/1/theme/test")).toBe(1));
  });

  test("the stop dialog says which pick discards unsaved settings", async () => {
    signedIn({ test: draftOf({ running: true, startedAt: new Date(2027, 0, 4, 10, 20).toISOString() }) });
    renderApp("/settings/theme");
    await screen.findByRole("radiogroup", { name: "Theme settings" });
    settingsTab("Vantage");
    type(screen.getByLabelText(/Vantage colour/), "#222222");
    fireEvent.click(button(await section(), "Stop test…"));
    const dialog = await screen.findByRole("dialog", { name: "Stop the test?" });
    expect(within(dialog).getByText(discarded)).toBeTruthy();
    fireEvent.click(within(dialog).getByLabelText("Vantage"));
    expect(within(dialog).queryByText(discarded)).toBeNull();
  });
});
