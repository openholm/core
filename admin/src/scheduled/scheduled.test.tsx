import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ShellValue } from "../shell/context";
import { ShellContext } from "../shell/context";
import { manifestOf, meOf, sectionIn, siteA } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderApp, renderTree } from "../test/renderApp";
import { ToastProvider } from "../ui";
import type { ScheduleRow } from "./api";
import { groupRows } from "./group";
import { Scheduled } from "./Scheduled";

const ZONE = "Europe/Kyiv";
// 2026-11-02 08:00 in Kyiv (UTC+2 in November): a Monday.
const NOW = new Date("2026-11-02T06:00:00Z");
const LOCALES = ["uk-UA", "en-US", "de-DE", "pl-PL"];

function rowOf(id: number, over: Partial<ScheduleRow> = {}): ScheduleRow {
  return {
    id,
    type: "pages",
    typeLabel: "Page",
    entryId: `e${id}`,
    docId: `d${id}`,
    locale: "uk-UA",
    title: `Doc ${id}`,
    action: "publish",
    at: "2026-11-03T07:00:00Z",
    byId: 7,
    byName: "Olena Moroz",
    failed: false,
    error: "",
    failedAt: null,
    ...over,
  };
}

// A sample list: a failed publish today, a publish tomorrow, one document in two languages on Thursday and an
// unpublish of all four languages on Friday.
const failed = rowOf(1, { title: "Новорічна колекція", at: "2026-11-02T07:00:00Z", failed: true, error: "Stats is empty", failedAt: "2026-11-02T07:00:05Z" });
const tomorrow = rowOf(2, { title: "Чорна п’ятниця 2026", at: "2026-11-03T07:00:00Z" });
const atlasEn = rowOf(3, { docId: "d-atlas", entryId: "e-atlas-en", locale: "en-US", title: "Atlas template", type: "shop.product", typeLabel: "Product", at: "2026-11-05T08:00:00Z" });
const atlasUk = rowOf(4, { docId: "d-atlas", entryId: "e-atlas-uk", locale: "uk-UA", title: "Шаблон «Atlas» для Shopify", type: "shop.product", typeLabel: "Product", at: "2026-11-05T08:00:00Z" });
const autumn = LOCALES.map((locale, i) =>
  rowOf(10 + i, { docId: "d-autumn", entryId: `e-autumn-${locale}`, locale, title: "Осінній розпродаж", action: "unpublish", at: "2026-11-06T16:00:00Z" }),
);
const boardRows = [failed, tomorrow, atlasEn, atlasUk, ...autumn];

function shellOf(): ShellValue {
  const m = manifestOf(1);
  return { me: meOf(), site: siteA, manifest: { ...m, site: { ...m.site, defaultLocale: "uk-UA", timeZone: ZONE } }, setSite: () => {} } as unknown as ShellValue;
}

const siteRow = { id: 1, name: "site.test", host: "site.test", defaultLocale: "uk-UA", lastPublishedAt: null, theme: "t", locales: LOCALES.map((code) => ({ code, hidden: false })) };

// The schedules API: a DELETE takes the entry's rows of that action out of the list.
function schedulesApi(first: ScheduleRow[]) {
  let rows = first;
  const deleted: string[] = [];
  // One DELETE route per entry listed; the action is in the query.
  const unschedule = Object.fromEntries(
    first.map((r) => [
      `DELETE /sites/1/collections/${r.type}/entries/${r.entryId}/schedule`,
      (req: Request) => {
        const action = new URL(req.url).searchParams.get("action");
        deleted.push(`${r.type}/${r.entryId}?${action}`);
        rows = rows.filter((x) => !(x.entryId === r.entryId && x.action === action));
        return json({});
      },
    ]),
  );
  const api = mockApi({
    "GET /sites/1/schedules": () => json(rows),
    "GET /sites": () => json([siteRow]),
    "GET /sites/1/manifest": () => json(manifestOf(1)),
    ...unschedule,
  });
  return { api, deleted };
}

function renderScheduled() {
  return renderTree(
    <ShellContext value={shellOf()}>
      <ToastProvider>
        <Scheduled />
      </ToastProvider>
    </ShellContext>,
    "/scheduled",
  );
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(NOW);
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("groupRows", () => {
  it("groups by day in the site zone, with Today and Tomorrow, and merges a document's languages", () => {
    const groups = groupRows(boardRows, ZONE, NOW, LOCALES);
    expect(groups.map((g) => g.day)).toEqual(["Today · Mon 2026-11-02", "Tomorrow · Tue 2026-11-03", "Thu 2026-11-05", "Fri 2026-11-06"]);
    expect(groups.map((g) => g.rows.length)).toEqual([1, 1, 1, 1]);
    const atlas = groups[2]!.rows[0]!;
    // Site order: the default language first; the title and the entry opened are the first language's.
    expect(atlas.languages).toBe("uk-UA · en-US");
    expect(atlas.title).toBe("Шаблон «Atlas» для Shopify");
    expect(atlas.entryId).toBe("e-atlas-uk");
    expect(atlas.rows).toHaveLength(2);
    expect(groups[3]!.rows[0]!.languages).toBe("All 4 languages");
    expect(groups[0]!.rows[0]!.failed).toBe(true);
  });

  it("keeps one row per document, time and action", () => {
    const later = rowOf(20, { docId: "d-atlas", entryId: "e-atlas-uk", locale: "uk-UA", at: "2026-11-05T09:00:00Z" });
    const unpub = rowOf(21, { docId: "d-atlas", entryId: "e-atlas-uk", locale: "uk-UA", at: "2026-11-05T08:00:00Z", action: "unpublish" });
    const groups = groupRows([atlasEn, atlasUk, unpub, later], ZONE, NOW, LOCALES);
    expect(groups).toHaveLength(1);
    expect(groups[0]!.day).toBe("Thu 2026-11-05");
    expect(groups[0]!.rows.map((r) => `${r.action} ${r.languages}`)).toEqual(["publish uk-UA · en-US", "unpublish uk-UA", "publish uk-UA"]);
  });

  it("counts days by the site zone, not UTC", () => {
    // 2026-11-02 23:30 UTC is already Tuesday 01:30 in Kyiv.
    const groups = groupRows([rowOf(1, { at: "2026-11-02T23:30:00Z" })], ZONE, NOW, LOCALES);
    expect(groups[0]!.day).toBe("Tomorrow · Tue 2026-11-03");
  });
});

describe("Scheduled screen", () => {
  it("lists the rows by day with when, action, document, languages and who", async () => {
    schedulesApi(boardRows);
    renderScheduled();
    expect(await screen.findByRole("heading", { name: "Scheduled" })).toBeTruthy();
    expect(screen.getByText("All times Kyiv · UTC+2")).toBeTruthy();
    const table = await screen.findByRole("table", { name: "Scheduled" });
    const head = within(table).getAllByRole("columnheader").map((c) => c.textContent);
    expect(head.slice(0, 5)).toEqual(["When", "Action", "Document", "Languages", "Scheduled by"]);
    expect(within(table).getByText("Today · Mon 2026-11-02")).toBeTruthy();
    expect(within(table).getByText("Tomorrow · Tue 2026-11-03")).toBeTruthy();
    expect(within(table).getByText("Thu 2026-11-05")).toBeTruthy();

    const row = within(table).getByText("Чорна п’ятниця 2026").closest("[role=row]") as HTMLElement;
    expect(within(row).getByText("2026-11-03 09:00")).toBeTruthy();
    expect(within(row).getByText("Publish")).toBeTruthy();
    expect(within(row).getByText("Page")).toBeTruthy();
    expect(within(row).getByText("uk-UA")).toBeTruthy();
    expect(within(row).getByText("Olena Moroz")).toBeTruthy();
    expect(within(row).getByRole("img", { name: "Olena Moroz" }).textContent).toBe("OM");

    const atlas = within(table).getByText("Шаблон «Atlas» для Shopify").closest("[role=row]") as HTMLElement;
    expect(within(atlas).getByText("uk-UA · en-US")).toBeTruthy();
    expect(within(atlas).getByText("Product")).toBeTruthy();
    const autumnRow = within(table).getByText("Осінній розпродаж").closest("[role=row]") as HTMLElement;
    expect(within(autumnRow).getByText("Unpublish")).toBeTruthy();
    expect(within(autumnRow).getByText("All 4 languages")).toBeTruthy();

    const fail = within(table).getByText("Новорічна колекція").closest("[role=row]") as HTMLElement;
    expect(within(fail).getByText("Publish failed")).toBeTruthy();
    expect(within(fail).getByRole("button", { name: "Review…" })).toBeTruthy();
    expect(screen.getByText("open the document", { exact: false })).toBeTruthy();
  });

  it("shows the failed banner, and Review and publish opens the entry", async () => {
    schedulesApi(boardRows);
    const { router } = renderScheduled();
    const banner = await screen.findByRole("alert");
    expect(banner.textContent).toContain("1 scheduled publish failed.");
    expect(banner.textContent).toContain("“Новорічна колекція” (uk-UA), today 09:00 · Kyiv · UTC+2 — Stats is empty. Nothing went out.");
    await userEvent.click(within(banner).getByRole("button", { name: "Review and publish…" }));
    expect(router.state.location.pathname).toBe("/c/pages/e1");
  });

  it("counts the failures in the banner when there are more than one", async () => {
    schedulesApi([failed, rowOf(5, { title: "Other", at: "2026-11-02T06:30:00Z", failed: true, error: "Gone" })]);
    renderScheduled();
    const banner = await screen.findByRole("alert");
    expect(banner.textContent).toContain("2 scheduled publishes failed.");
    expect(banner.textContent).toContain("Nothing went out.");
  });

  it("a failed unpublish says the page is still live", async () => {
    const unpub = { ...failed, action: "unpublish" as const, error: "the person who scheduled it can no longer publish" };
    schedulesApi([unpub, tomorrow]);
    renderScheduled();
    const banner = await screen.findByRole("alert");
    expect(banner.textContent).toContain("1 scheduled unpublish failed.");
    expect(banner.textContent).toContain("— the person who scheduled it can no longer publish. The page is still live.");
    expect(banner.textContent).not.toContain("Nothing went out.");
  });

  it("counts failed unpublishes, and mixed failures, by what they were", async () => {
    const other = rowOf(5, { title: "Other", at: "2026-11-02T06:30:00Z", failed: true, error: "Gone", action: "unpublish" });
    schedulesApi([{ ...failed, action: "unpublish" }, other]);
    const { unmount } = renderScheduled();
    let banner = await screen.findByRole("alert");
    expect(banner.textContent).toContain("2 scheduled unpublishes failed.");
    expect(banner.textContent).toContain("The pages are still live.");
    unmount();

    schedulesApi([failed, other]);
    renderScheduled();
    banner = await screen.findByRole("alert");
    expect(banner.textContent).toContain("2 scheduled runs failed.");
    expect(banner.textContent).not.toContain("Nothing went out.");
  });

  it("has no banner when nothing failed", async () => {
    schedulesApi([tomorrow]);
    renderScheduled();
    await screen.findByRole("table", { name: "Scheduled" });
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("opens the document on a row click, and Review… on a failed row", async () => {
    schedulesApi(boardRows);
    const { router } = renderScheduled();
    await userEvent.click(await screen.findByText("Шаблон «Atlas» для Shopify"));
    expect(router.state.location.pathname).toBe("/c/shop.product/e-atlas-uk");
  });

  it("opens the failed entry from Review…", async () => {
    schedulesApi(boardRows);
    const { router } = renderScheduled();
    await userEvent.click(await screen.findByRole("button", { name: "Review…" }));
    expect(router.state.location.pathname).toBe("/c/pages/e1");
  });

  it("moves between rows with the arrows and opens one with Enter", async () => {
    schedulesApi(boardRows);
    const { router } = renderScheduled();
    const first = (await screen.findByText("Новорічна колекція")).closest("[role=row]") as HTMLElement;
    first.focus();
    const user = userEvent.setup();
    await user.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(screen.getByText("Чорна п’ятниця 2026").closest("[role=row]"));
    await user.keyboard("{Enter}");
    expect(router.state.location.pathname).toBe("/c/pages/e2");
  });

  it("dismisses a failed row by unscheduling it", async () => {
    const { deleted } = schedulesApi(boardRows);
    const { router } = renderScheduled();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Options for Новорічна колекція" }));
    await user.click(await screen.findByRole("menuitem", { name: "Dismiss" }));
    await waitFor(() => expect(deleted).toEqual(["pages/e1?publish"]));
    await waitFor(() => expect(screen.queryByText("Новорічна колекція")).toBeNull());
    expect(screen.queryByRole("alert")).toBeNull();
    expect(router.state.location.pathname).toBe("/scheduled");
  });

  it("cancels every language of a merged row", async () => {
    const { deleted } = schedulesApi(boardRows);
    renderScheduled();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Options for Осінній розпродаж" }));
    await user.click(await screen.findByRole("menuitem", { name: "Cancel schedule" }));
    await waitFor(() => expect(deleted).toHaveLength(4));
    expect(deleted).toContain("pages/e-autumn-de-DE?unpublish");
  });

  it("shows the empty state", async () => {
    schedulesApi([]);
    renderScheduled();
    expect(await screen.findByText("No scheduled publishes yet")).toBeTruthy();
    expect(screen.getByText("Pick Schedule… in the Publish menu of any document.")).toBeTruthy();
    expect(screen.getByText("Scheduled items run on the server, even when nobody is signed in.")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("is a route of the app while the manifest lists it", async () => {
    const m = manifestOf(1);
    sectionIn(m, "content").items.push({ id: "scheduled", label: "Scheduled", route: "/scheduled" });
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(m),
      "GET /sites": () => json([siteRow]),
      "GET /sites/1/schedules": () => json([tomorrow]),
    });
    renderApp("/scheduled");
    expect(await screen.findByText("Чорна п’ятниця 2026")).toBeTruthy();
  });

  it("is not found when the manifest has no Scheduled item", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifestOf(1)),
      "GET /sites/1/schedules": () => json([]),
    });
    renderApp("/scheduled");
    expect(await screen.findByText("Page not found")).toBeTruthy();
  });
});
