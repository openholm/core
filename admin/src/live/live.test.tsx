import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FakeEventSource, setVisible, stubEventSource } from "../test/fakeEventSource";
import { entryOf, manifestOf, meOf, sectionIn, siteA, siteB } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

const LIST = "GET /sites/1/collections/pages/entries";
const COUNTS = "GET /sites/1/counts";
let title = "About";
let gone = false;

function serve() {
  const m = manifestOf(1);
  sectionIn(m, "messages").items.push({ id: "inbox", label: "Inbox", route: "/inbox" });
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf([siteA, siteB])),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/2/manifest": () => json(manifestOf(2)),
    [COUNTS]: () => (gone ? problem(401, "unauthenticated") : json({ inboxUnread: 0, scheduledFailed: 0 })),
    [LIST]: () => (gone ? problem(401, "unauthenticated") : json([entryOf({ title })])),
    "GET /sites/2/collections/pages/entries": () => json([]),
  });
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  title = "About";
  gone = false;
  stubEventSource();
  setVisible(true);
  vi.useFakeTimers({ shouldAdvanceTime: true });
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function openList() {
  const api = serve();
  const app = renderApp("/c/pages");
  await screen.findByText("About");
  return { api, ...app };
}

const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

describe("live refresh of the admin", () => {
  it("a list follows a change elsewhere", async () => {
    await openList();
    FakeEventSource.last.open();
    title = "About us";
    FakeEventSource.last.send({ name: "content.saved", type: "pages", doc: "d1", entry: "e1", version: "v2" });
    await pass(300);
    expect(await screen.findByText("About us")).toBeTruthy();
  });

  it("signals close together make one read", async () => {
    const { api } = await openList();
    FakeEventSource.last.open();
    const before = api.count(LIST);
    for (let i = 0; i < 5; i++) FakeEventSource.last.send({ name: "content.saved", type: "pages", entry: "e1", version: `v${i}` });
    await pass(1000);
    expect(api.count(LIST)).toBe(before + 1);
  });

  it("connected: nothing is read by the clock; not connected: every minute", async () => {
    const { api } = await openList();
    FakeEventSource.last.open();
    const [list, counts] = [api.count(LIST), api.count(COUNTS)];
    for (let i = 0; i < 7; i++) {
      await pass(25_000);
      FakeEventSource.last.beat();
    }
    expect([api.count(LIST), api.count(COUNTS)]).toEqual([list, counts]);
    FakeEventSource.last.fail();
    await pass(61_000);
    expect(api.count(LIST)).toBe(list + 1);
    expect(api.count(COUNTS)).toBeGreaterThan(counts);
  });

  it("the session ended while there was no stream: sign in again", async () => {
    await openList();
    FakeEventSource.last.fail();
    gone = true;
    await pass(61_000);
    expect(await screen.findByRole("dialog")).toBeTruthy();
  });

  it("another site: its own stream", async () => {
    await openList();
    const first = FakeEventSource.last;
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    await user.click(screen.getByRole("button", { name: /site\.test/ }));
    await user.click(await screen.findByText("studio"));
    await waitFor(() => expect(FakeEventSource.last.url).toBe("/api/v1/sites/2/events"));
    expect(first.closed).toBe(true);
    expect(FakeEventSource.live()).toHaveLength(1);
  });

  it("the stream goes with the admin", async () => {
    const { unmount } = await openList();
    unmount();
    expect(FakeEventSource.live()).toHaveLength(0);
  });
});
