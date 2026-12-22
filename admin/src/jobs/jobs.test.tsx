import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { formatDateTime } from "../content/format";
import { addMessages } from "../i18n/t";
import { manifestOf, meOf, sectionIn } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import { ageText, jobLabel, scheduleLocal } from "./api";

type Run = {
  id: number;
  site: number;
  status: string;
  runAt: string;
  startedAt?: string;
  finishedAt?: string;
  error?: string;
  attempts: number;
};

const longError = "trash: remove media/1/ab/cd.webp: permission denied\nvariants: remove cache/ab: permission denied";

const jobs = [
  {
    name: "core.backup",
    module: "core",
    schedule: "daily 03:30",
    lastRun: "2026-11-20T03:30:00Z",
    lastStatus: "done",
    lastDuration: 2000,
    waiting: 1,
    failed: 0,
  },
  {
    name: "core.variants",
    module: "core",
    schedule: "",
    lastRun: "2026-11-20T14:12:00Z",
    lastStatus: "failed",
    lastDuration: 800,
    lastError: "decode: bad header",
    waiting: 3,
    failed: 1,
  },
  {
    name: "core.media_purge",
    module: "core",
    schedule: "daily 04:00",
    lastRun: "2026-11-20T04:00:00Z",
    lastStatus: "failed",
    lastDuration: 1200,
    lastError: longError,
    waiting: 1,
    failed: 1,
  },
];

// An owner whose manifest lists Background jobs, over a server whose failed variants run can be retried once.
function signedIn() {
  const m = manifestOf(1, true);
  sectionIn(m, "workspace").items.push({ id: "jobs", label: "Background jobs", route: "/settings/jobs" });
  let runs: Run[] = [
    {
      id: 41,
      site: 1,
      status: "failed",
      runAt: "2026-11-20T14:12:00Z",
      startedAt: "2026-11-20T14:12:00Z",
      finishedAt: "2026-11-20T14:12:01Z",
      error: "decode: bad header",
      attempts: 6,
    },
    { id: 40, site: 0, status: "skipped", runAt: "2026-11-20T13:00:00Z", startedAt: "2026-11-20T13:00:00Z", finishedAt: "2026-11-20T13:00:00Z", error: "superseded by a newer run", attempts: 1 },
    { id: 39, site: 1, status: "done", runAt: "2026-11-20T12:00:00Z", startedAt: "2026-11-20T12:00:00Z", finishedAt: "2026-11-20T12:00:03Z", attempts: 1 },
  ];
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    "GET /jobs": () => json(jobs),
    "GET /release": () => json({ release: "abc1234", version: "0.1.1", startedAt: "2026-11-20T10:00:00Z" }),
    "POST /jobs/core.backup/run": () => noContent(),
    "POST /jobs/core.variants/run": () => problem(409, "not_scheduled"),
    "GET /jobs/core.variants/runs": () => json(runs),
    "GET /jobs/core.media_purge/runs": () =>
      json([{ id: 50, site: 0, status: "failed", runAt: "2026-11-20T04:00:00Z", startedAt: "2026-11-20T04:00:00Z", finishedAt: "2026-11-20T04:00:01Z", error: longError, attempts: 6 }]),
    "POST /jobs/items/41/retry": () => {
      runs = runs.map((r) => (r.id === 41 ? { ...r, status: "queued", attempts: 0, startedAt: undefined, finishedAt: undefined } : r));
      return noContent();
    },
  });
}

beforeEach(() => localStorage.clear());
afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  vi.useRealTimers();
});

describe("background jobs", () => {
  test("a module names its jobs with <module>.job.<job>", () => {
    addMessages({ "forms.job.notify": "Form notifications" });
    expect(jobLabel("forms.notify")).toBe("Form notifications");
    expect(jobLabel("forms.other")).toBe("forms.other");
    expect(jobLabel("nodot")).toBe("nodot");
  });

  test("a daily schedule is said in the browser's time zone, with its summer time", () => {
    vi.stubEnv("TZ", "Europe/Kyiv");
    expect(scheduleLocal("daily 03:30", new Date("2026-12-22T12:00:00Z"))).toBe("daily 05:30");
    expect(scheduleLocal("daily 03:30", new Date("2026-07-01T12:00:00Z"))).toBe("daily 06:30");
    expect(scheduleLocal("daily 23:15", new Date("2026-12-22T12:00:00Z"))).toBe("daily 01:15");
    // The next run is the one that counts: the clocks change between now and then.
    expect(scheduleLocal("daily 03:30", new Date("2026-10-24T12:00:00Z"))).toBe("daily 05:30");
    expect(scheduleLocal("every 15m", new Date("2026-12-22T12:00:00Z"))).toBe("every 15m");
  });

  test("the age of a run", () => {
    const now = Date.parse("2026-12-22T12:00:00Z");
    expect(ageText("2026-12-22T11:59:30Z", now)).toBe("just now");
    expect(ageText("2026-12-22T12:00:05Z", now)).toBe("just now"); // a server clock ahead of the browser's
    expect(ageText("2026-12-22T11:48:00Z", now)).toBe("12 min ago");
    expect(ageText("2026-12-22T09:01:00Z", now)).toBe("2 h ago");
    expect(ageText("2026-12-19T11:00:00Z", now)).toBe("3 d ago");
  });

  test("times in one zone, ages and runs before the restart", async () => {
    vi.stubEnv("TZ", "Europe/Kyiv");
    vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-11-20T14:24:00Z") });
    signedIn();
    renderApp("/settings/jobs");
    const table = await screen.findByRole("table", { name: "Background jobs" });
    expect(await screen.findByText("Running since 2026-11-20 12:00 · release abc1234 · core 0.1.1")).toBeTruthy();
    // Backup ran at 03:30 UTC, before the start at 10:00 UTC; the variants run came after it.
    const backup = within(table).getByRole("button", { name: "Daily backup" }).closest("tr")!;
    expect(within(backup).getByText("daily 05:30").getAttribute("title")).toBe("daily 03:30 UTC");
    expect(within(backup).getByText("2026-11-20 05:30")).toBeTruthy();
    expect(within(backup).getByText("10 h ago · before restart")).toBeTruthy();
    const variants = within(table).getByRole("button", { name: "Image variants" }).closest("tr")!;
    expect(within(variants).getByText("12 min ago")).toBeTruthy();

    fireEvent.click(within(table).getByRole("button", { name: "Media clean-up" }));
    const drawer = await screen.findByRole("dialog", { name: "Media clean-up" });
    expect(await within(drawer).findByText("before restart")).toBeTruthy();
    expect(within(drawer).getByText("daily 06:00").getAttribute("title")).toBe("daily 04:00 UTC");
  });

  test("jobs table, run now and retry from the drawer", async () => {
    const api = signedIn();
    renderApp("/settings/jobs");
    expect(await screen.findByRole("heading", { level: 1, name: "Background jobs" })).toBeTruthy();
    const table = await screen.findByRole("table", { name: "Background jobs" });
    const headers = within(table).getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers.slice(0, 5)).toEqual(["Name", "Module", "Schedule", "Last run", "Status"]);

    // A scheduled job: its schedule, last run in YYYY-MM-DD HH:mm, status with the time it took.
    const backup = within(table).getByRole("button", { name: "Daily backup" }).closest("tr")!;
    expect(within(backup).getByText(scheduleLocal("daily 03:30", new Date()))).toBeTruthy();
    expect(within(backup).getByText(formatDateTime("2026-11-20T03:30:00Z"))).toBeTruthy();
    expect(formatDateTime("2026-11-20T03:30:00Z")).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
    expect(within(backup).getByText("Done")).toBeTruthy();
    expect(within(backup).getByText("2 s")).toBeTruthy();
    // A queued job: its queue instead of a schedule, and no Run now.
    const variants = within(table).getByRole("button", { name: "Image variants" }).closest("tr")!;
    expect(within(variants).getByText("queue · 3 wait")).toBeTruthy();
    expect(within(variants).getByText("Failed")).toBeTruthy();
    expect(within(variants).queryByRole("button", { name: "Actions for Image variants" })).toBeNull();
    // A failed last run says why beside the badge ("✕ timeout"): short, the full text in the tooltip.
    expect(within(variants).getByText("decode: bad header").getAttribute("title")).toBe("decode: bad header");
    const purge = within(table).getByRole("button", { name: "Media clean-up" }).closest("tr")!;
    expect(within(purge).getByText("trash: remove media/1/ab/cd.webp: permis…").getAttribute("title")).toBe(longError);

    // Run now from the row's menu.
    fireEvent.click(within(backup).getByRole("button", { name: "Actions for Daily backup" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Run now" }));
    expect(await screen.findByText("Daily backup will run in a moment")).toBeTruthy();
    expect(api.count("POST /jobs/core.backup/run")).toBe(1);
    await waitFor(() => expect(api.count("GET /jobs")).toBeGreaterThan(1));

    // The drawer: recent runs, Retry only on the failed one (never on skipped).
    fireEvent.click(within(variants).getByRole("button", { name: "Image variants" }));
    const drawer = await screen.findByRole("dialog", { name: "Image variants" });
    const list = await within(drawer).findByRole("list", { name: "Recent runs" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(3);
    expect(within(items[0]!).getByText("decode: bad header")).toBeTruthy();
    expect(within(items[0]!).getByText(formatDateTime("2026-11-20T14:12:00Z"))).toBeTruthy();
    expect(within(items[0]!).getByText("site.test")).toBeTruthy();
    expect(within(items[1]!).getByText("Skipped")).toBeTruthy();
    expect(within(items[1]!).queryByRole("button", { name: "Retry" })).toBeNull();
    expect(within(items[2]!).getByText("3 s")).toBeTruthy();
    expect(within(drawer).getAllByRole("button", { name: "Retry" })).toHaveLength(1);
    // A queued job has no Run now in the drawer either.
    expect(within(drawer).queryByRole("button", { name: "Run now" })).toBeNull();

    fireEvent.click(within(items[0]!).getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(api.count("POST /jobs/items/41/retry")).toBe(1));
    await waitFor(() => expect(within(within(drawer).getByRole("list", { name: "Recent runs" })).getAllByRole("listitem")[0]!.textContent).toMatch(/Queued/));
    expect(within(drawer).queryByRole("button", { name: "Retry" })).toBeNull();

    fireEvent.keyDown(drawer, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    // A scheduled job's failed run has no Retry: Run now covers it.
    fireEvent.click(within(purge).getByRole("button", { name: "Media clean-up" }));
    const purgeDrawer = await screen.findByRole("dialog", { name: "Media clean-up" });
    const purgeRuns = await within(purgeDrawer).findByRole("list", { name: "Recent runs" });
    expect(within(purgeRuns).getByText("Failed")).toBeTruthy();
    expect(within(purgeDrawer).queryByRole("button", { name: "Retry" })).toBeNull();
    expect(within(purgeDrawer).getByRole("button", { name: "Run now" })).toBeTruthy();
  });

  test("is not found without the Background jobs item", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifestOf(1, true)),
    });
    renderApp("/settings/jobs");
    await screen.findByText("Page not found");
  });
});
