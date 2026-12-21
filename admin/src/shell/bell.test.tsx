import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { createQueryClient } from "../app/queryClient";
import { App } from "../app/App";
import { renderApp, renderTree } from "../test/renderApp";

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});

function serve(counts: { inboxUnread: number; scheduledFailed: number }, noMessages = false) {
  const m = manifestOf(1);
  sectionIn(m, "messages").items.push({ id: "inbox", label: "Inbox", route: "/inbox" });
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/counts": () => json(counts),
    "GET /modules/forms/1/messages": () =>
      noMessages ? json({ messages: [], next: "" }) : json({
        messages: [{ id: 7, formId: 2, formName: "Contacts", sender: "Ann", email: "ann@example.com", snippet: "Hi", createdAt: "2026-11-02T09:14:00Z", read: false, spamReason: "" }],
        next: "",
      }),
    "GET /sites/1/schedules": () =>
      json([
        {
          id: 3, type: "pages", typeLabel: "Pages", entryId: "e1", docId: "e1", locale: "en", title: "Знижки", action: "publish",
          at: "2026-11-02T09:00:00Z", byId: 7, byName: "Alex", failed: true, error: "Theme returned an error", failedAt: "2026-11-02T09:01:00Z",
        },
      ]),
  });
}

describe("bell", () => {
  it("count is unread plus failed", async () => {
    serve({ inboxUnread: 3, scheduledFailed: 1 });
    renderApp("/c/pages");
    expect(await screen.findByRole("button", { name: "Notifications, 4 new" })).toBeTruthy();
    const rail = screen.getByRole("navigation", { name: "Sections" });
    await waitFor(() => expect(within(rail).getByText("3")).toBeTruthy());
  });

  it("no count at zero", async () => {
    serve({ inboxUnread: 0, scheduledFailed: 0 });
    renderApp("/c/pages");
    await screen.findByRole("heading", { name: "Pages" });
    expect(await screen.findByRole("button", { name: "Notifications" })).toBeTruthy();
  });

  it("rows open their objects", async () => {
    serve({ inboxUnread: 1, scheduledFailed: 1 });
    const { router } = renderApp("/c/pages");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Notifications, 2 new" }));
    const failed = await screen.findByRole("link", { name: /Scheduled publish failed · Знижки/ });
    expect(failed.textContent).toContain("Theme returned an error");
    const sub = await screen.findByRole("link", { name: /New submission · Contacts/ });
    expect(sub.textContent).toMatch(/Ann · 2026-11-02 \d\d:\d\d/);
    // Newest first: the submission (09:14) above the failed run (09:01).
    const links = screen.getAllByRole("link", { name: /New submission|Scheduled publish failed/ });
    expect(links[0]).toBe(sub);
    expect(sub.getAttribute("href")).toBe("/inbox?m=7");
    expect(failed.getAttribute("href")).toBe("/scheduled");
    await user.click(sub);
    // The Inbox screen takes over (it drops ?m= of a message this mock does not serve).
    await waitFor(() => expect(router.state.location.pathname).toBe("/inbox"));
    expect(screen.queryByRole("link", { name: /New submission/ })).toBeNull();
  });

  it("refreshes on focus", async () => {
    const api = serve({ inboxUnread: 0, scheduledFailed: 0 });
    renderApp("/c/pages");
    await waitFor(() => expect(api.count("GET /sites/1/counts")).toBe(1));
    await act(async () => {
      window.dispatchEvent(new Event("focus"));
    });
    await waitFor(() => expect(api.count("GET /sites/1/counts")).toBe(2));
  });
});

describe("bell freshness", () => {
  // Whatever reads the manifest again after an action (a schedule set in the editor, a bulk run, the trash) also
  // refreshes the bell.
  it("follows the manifest", async () => {
    const api = serve({ inboxUnread: 0, scheduledFailed: 0 });
    const client = createQueryClient();
    renderTree(<App />, "/c/pages", client);
    await waitFor(() => expect(api.count("GET /sites/1/counts")).toBe(1));
    await act(async () => {
      await client.invalidateQueries({ queryKey: ["manifest", 1] });
    });
    await waitFor(() => expect(api.count("GET /sites/1/counts")).toBe(2));
  });

  it("an emptied list says nothing new", async () => {
    serve({ inboxUnread: 1, scheduledFailed: 0 }, true);
    renderApp("/c/pages");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Notifications, 1 new" }));
    expect(await screen.findByText("Nothing new")).toBeTruthy();
  });
});
