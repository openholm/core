import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf, sectionIn, siteA, siteB } from "../../test/fixtures";
import { json, mockApi } from "../../test/mockApi";
import { renderApp } from "../../test/renderApp";
import { recentItems, rememberRecent } from "./recent";

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});
afterEach(() => vi.unstubAllGlobals());

const row = (id: string, title: string, status = "draft") => ({ id, docId: id, locale: "en", slug: title.toLowerCase(), address: "/" + title.toLowerCase(), status, title, languages: [] });

function serve(asked: string[] = []) {
  const m = manifestOf(1);
  sectionIn(m, "media").items.push({ id: "media", label: "Media", route: "/media" });
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf([siteA, siteB])),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/collections/pages/entries": (req) => {
      const q = new URL(req.url).searchParams;
      asked.push(`${q.get("locale")}:${q.get("q")}`);
      return json(q.get("q") ? [row("e1", "About"), row("", "Abroad", "missing")] : [row("e1", "About")]);
    },
  });
}

const palette = () => screen.getByRole("dialog", { name: "Search or jump to" });
const input = () => within(palette()).getByRole("combobox");

describe("command palette", () => {
  it("⌘K opens, Esc closes", async () => {
    serve();
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const user = userEvent.setup();
    await user.keyboard("{Control>}k{/Control}");
    expect(document.activeElement).toBe(input());
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Search or jump to" })).toBeNull();
    // The top bar's button opens it too, and gets the focus back.
    const trigger = screen.getByRole("button", { name: /Search or jump to/ });
    await user.click(trigger);
    await user.keyboard("{Escape}");
    expect(document.activeElement).toBe(trigger);
  });

  it("a Cyrillic layout opens it with Ctrl+K", async () => {
    serve();
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    fireEvent.keyDown(window, { key: "л", code: "KeyK", ctrlKey: true });
    expect(await screen.findByRole("dialog", { name: "Search or jump to" })).toBeTruthy();
  });

  it("empty query shows recent", async () => {
    rememberRecent(7, 1, { kind: "doc", label: "Contacts", route: "/c/pages/e7", sub: "Pages" });
    serve();
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    await userEvent.setup().keyboard("{Control>}k{/Control}");
    expect(within(palette()).getByText("Recent")).toBeTruthy();
    expect(within(palette()).getByRole("option", { name: /Contacts/ })).toBeTruthy();
  });

  it("query finds screens and documents", async () => {
    const asked: string[] = [];
    serve(asked);
    const { router } = renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const user = userEvent.setup();
    await user.keyboard("{Control>}k{/Control}");
    await user.type(input(), "Med");
    expect(await within(palette()).findByRole("option", { name: /Media/ })).toBeTruthy();
    await user.clear(input());
    await user.type(input(), "abo");
    const doc = await within(palette()).findByRole("option", { name: /About/ });
    expect(asked).toContain("en:abo");
    expect(within(palette()).queryByRole("option", { name: /Abroad/ })).toBeNull();
    await user.click(doc);
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/e1"));
  });

  it("> shows only commands", async () => {
    serve();
    const { router } = renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const user = userEvent.setup();
    await user.keyboard("{Control>}k{/Control}");
    await user.type(input(), ">new");
    expect(within(palette()).queryByRole("option", { name: /Media/ })).toBeNull();
    expect(within(palette()).getByRole("option", { name: /New page/ })).toBeTruthy();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/new"));
  });

  it("commands switch the site", async () => {
    serve();
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const user = userEvent.setup();
    await user.keyboard("{Control>}k{/Control}");
    await user.type(input(), ">stud");
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("button", { name: "Site: studio" })).toBeTruthy();
  });

  it("⌘↵ opens in a new tab", async () => {
    serve();
    const open = vi.fn();
    vi.stubGlobal("open", open);
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    const user = userEvent.setup();
    await user.keyboard("{Control>}k{/Control}");
    await user.type(input(), "abo");
    await within(palette()).findByRole("option", { name: /About/ });
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(open).toHaveBeenCalledWith("/c/pages/e1", "_blank", "noopener");
  });
});

// Another person signing in on the same browser never sees what this one opened.
describe("recent items", () => {
  it("are kept per person", async () => {
    rememberRecent(8, 1, { kind: "doc", label: "Salaries", route: "/c/pages/e8" });
    serve();
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    await userEvent.setup().keyboard("{Control>}k{/Control}");
    expect(within(palette()).queryByRole("option", { name: /Salaries/ })).toBeNull();
    expect(localStorage.getItem("openholm.recent.8.1")).toContain("Salaries");
  });

  it("only in-app paths are read back", () => {
    localStorage.setItem("openholm.recent.7.1", JSON.stringify([{ kind: "doc", label: "A", route: "//evil.com/x" }, { kind: "doc", label: "B", route: "/c/pages/e1" }]));
    expect(recentItems(7, 1).map((i) => i.label)).toEqual(["B"]);
  });
});
