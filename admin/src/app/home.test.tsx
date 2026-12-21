import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

// extra: one more Content item after Pages (a module's item; "tasks" was the old start of a language-limited member).
function signedIn(editLocales: string[] | undefined, extra?: string) {
  const m = manifestOf(1);
  if (editLocales) (m.site as Record<string, unknown>).editLocales = editLocales;
  if (extra) sectionIn(m, "content").items.push({ id: extra, label: extra, route: `/${extra}` });
  mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/collections/pages/entries": () => json([]),
  });
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("Home", () => {
  it("opens the first screen for a language-limited member", async () => {
    signedIn(["en"], "tasks");
    const { router } = renderApp("/");
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
  });

  it("opens the first screen for an unlimited member", async () => {
    signedIn([]);
    const { router } = renderApp("/");
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/c/pages"));
  });
});
