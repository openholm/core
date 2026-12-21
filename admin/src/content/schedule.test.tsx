import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import { formatWall, wallOf } from "../forms/datetime";
import { quickPicks, scheduleLabel } from "./schedule";
import { PublishMenu } from "./PublishMenu";
import { ScheduleSheet } from "./ScheduleSheet";

const ONE = "/sites/1/collections/pages/entries/e1";
const KYIV = "Europe/Kyiv";

type Routes = Parameters<typeof mockApi>[0];

// The pages fixture on a site in Kyiv time.
function signedIn(extra: Routes) {
  const m = manifestOf(1);
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json({ ...m, site: { ...m.site, timeZone: KYIV } }),
    ...extra,
  });
}

const noSchedule = { publishAt: null, unpublishAt: null, failed: null };

async function titleField() {
  return (await screen.findByRole("textbox", { name: "Page title" })) as HTMLTextAreaElement;
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("schedule times", () => {
  it("quick picks: tomorrow 09:00 and the Monday after, in the site zone", () => {
    // Sunday 2026-12-06 23:30 in Kyiv (UTC+2): tomorrow is a Monday, so the Monday pick is a week later.
    const now = new Date("2026-12-06T21:30:00Z");
    expect(quickPicks(now, KYIV)).toEqual([
      { label: "Tomorrow · 2026-12-07 09:00", at: "2026-12-07T07:00:00Z" },
      { label: "Mon 2026-12-14 09:00", at: "2026-12-14T07:00:00Z" },
    ]);
    // A Monday: the next Monday is a week away (Tomorrow · 2026-11-03, Mon 2026-11-09).
    expect(quickPicks(new Date("2026-11-02T10:00:00Z"), KYIV).map((p) => p.label)).toEqual(["Tomorrow · 2026-11-03 09:00", "Mon 2026-11-09 09:00"]);
  });

  it("labels a time in the zone with its offset on that day", () => {
    expect(scheduleLabel("2026-11-03T07:00:00Z", KYIV)).toBe("2026-11-03 09:00 · Kyiv · UTC+2");
    // The clocks went forward that night: UTC+3.
    expect(scheduleLabel("2026-03-29T06:00:00Z", KYIV)).toBe("2026-03-29 09:00 · Kyiv · UTC+3");
  });
});

describe("schedule sheet", () => {
  const base = {
    title: "Black Friday",
    ready: 1,
    showPublish: true,
    languagesChoice: false,
    locale: "en",
    languageCount: 1,
    zone: KYIV,
    address: "site.test/black-friday",
    onClose: () => {},
  };

  it("while problems exist the primary is disabled: Fix 2 problems first", async () => {
    const onSubmit = vi.fn(async () => {});
    const onFix = vi.fn();
    const problems = [
      {
        id: "e1",
        title: "Black Friday",
        issues: [
          { pointer: "/blocks/1/data/items", message: "Cards is empty" },
          { pointer: "/blocks/2/data/stats", message: "Stats is empty" },
        ],
      },
    ];
    render(<ScheduleSheet {...base} problems={problems} ready={0} onSubmit={onSubmit} onFix={onFix} />);
    const sheet = screen.getByRole("dialog", { name: "Schedule “Black Friday”" });
    expect(within(sheet).getByText("Runs on the server — your browser can be closed.")).toBeTruthy();
    expect(within(sheet).getByText("2 problems")).toBeTruthy();
    expect(within(sheet).getByText("Fix 2 problems first")).toBeTruthy();
    const primary = within(sheet).getByRole("button", { name: /^Schedule for / }) as HTMLButtonElement;
    expect(primary.disabled).toBe(true);

    await userEvent.click(within(sheet).getAllByRole("button", { name: "Fix" })[1]!);
    expect(onFix).toHaveBeenCalledWith("e1", "/blocks/2/data/stats");
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("picks tomorrow by default and sends it; Unpublish at is optional", async () => {
    const onSubmit = vi.fn(async () => {});
    render(<ScheduleSheet {...base} problems={[]} onSubmit={onSubmit} />);
    const sheet = screen.getByRole("dialog", { name: "Schedule “Black Friday”" });
    const [tomorrow, monday] = quickPicks(new Date(), KYIV);
    const when = scheduleLabel(tomorrow!.at, KYIV);
    expect(within(sheet).getByRole("textbox", { name: "Publish at" })).toBeTruthy();
    expect(within(sheet).getByText(`Goes out on ${when}`)).toBeTruthy();
    expect(within(sheet).getByText("site.test/black-friday")).toBeTruthy();
    expect((within(sheet).getByRole("textbox", { name: "Unpublish at · optional" }) as HTMLInputElement).placeholder).toBe("Not set");

    await userEvent.click(within(sheet).getByRole("button", { name: monday!.label }));
    const later = scheduleLabel(monday!.at, KYIV);
    await userEvent.click(within(sheet).getByRole("button", { name: `Schedule for ${later}` }));
    expect(onSubmit).toHaveBeenCalledWith({ publishAt: monday!.at, languages: "this" });
  });

  it("holds a time past the server's 365 days", async () => {
    render(<ScheduleSheet {...base} problems={[]} onSubmit={vi.fn(async () => {})} />);
    const field = screen.getByRole("textbox", { name: "Publish at" });
    // Half a day past 365 days (schedule.MaxLead): a 366-day limit let it through to a 422.
    const far = formatWall(wallOf(new Date(Date.now() + 365.5 * 24 * 3600_000), KYIV));
    await userEvent.clear(field);
    await userEvent.type(field, far);
    expect(screen.getByText("Pick a time within a year from now.")).toBeTruthy();
    expect((screen.getByRole("button", { name: /^Schedule for / }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("offers the languages when the document has others", async () => {
    const onSubmit = vi.fn(async () => {});
    render(<ScheduleSheet {...base} problems={[]} languagesChoice locale="uk" languageCount={3} onSubmit={onSubmit} />);
    await userEvent.click(screen.getByRole("radio", { name: "All 3 languages" }));
    expect(screen.getByRole("radio", { name: "uk only" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: /^Schedule for / }));
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ languages: "all" }));
  });
});

describe("scheduling from the editor", () => {
  it("Schedule… in the Publish menu sends the time; the main part then reads Scheduled", async () => {
    const at = quickPicks(new Date(), KYIV)[0]!.at;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ schedule: noSchedule })),
      ["PUT " + ONE + "/schedule"]: () => json({ entries: [entryOf({ schedule: { ...noSchedule, publishAt: at } })], skipped: [] }),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    await user.click(screen.getByRole("button", { name: "More publish options" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Publish with a note…", "Schedule…"]);
    await user.click(screen.getByRole("menuitem", { name: "Schedule…" }));
    const sheet = await screen.findByRole("dialog", { name: "Schedule “About”" });
    const when = scheduleLabel(at, KYIV);
    await user.click(within(sheet).getByRole("button", { name: `Schedule for ${when}` }));
    await waitFor(() => expect(api.count("PUT " + ONE + "/schedule")).toBe(1));
    expect(api.bodies["PUT " + ONE + "/schedule"]).toEqual([{ publishAt: at, languages: "this" }]);
    expect(await screen.findByRole("button", { name: `Scheduled ${when}` })).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "Schedule “About”" })).toBeNull();
  });

  it("setting and cancelling a schedule read the manifest again (the menu's Scheduled item and badge)", async () => {
    const at = quickPicks(new Date(), KYIV)[0]!.at;
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ schedule: noSchedule })),
      ["PUT " + ONE + "/schedule"]: () => json({ entries: [entryOf({ schedule: { ...noSchedule, publishAt: at } })], skipped: [] }),
      ["DELETE " + ONE + "/schedule"]: () => json(entryOf({ schedule: noSchedule })),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    const manifest = "GET /sites/1/manifest";
    const before = api.count(manifest);
    await user.click(screen.getByRole("button", { name: "More publish options" }));
    await user.click(screen.getByRole("menuitem", { name: "Schedule…" }));
    const sheet = await screen.findByRole("dialog", { name: "Schedule “About”" });
    await user.click(within(sheet).getByRole("button", { name: `Schedule for ${scheduleLabel(at, KYIV)}` }));
    await waitFor(() => expect(api.count(manifest)).toBe(before + 1));

    await user.click(await screen.findByRole("button", { name: "More publish options" }));
    await user.click(screen.getByRole("menuitem", { name: "Cancel schedule" }));
    await waitFor(() => expect(api.count("DELETE " + ONE + "/schedule")).toBe(1));
    await waitFor(() => expect(api.count(manifest)).toBe(before + 2));
  });

  it("scheduled: pill, the note under the header, Publish now and Cancel schedule in the menu", async () => {
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ schedule: { ...noSchedule, publishAt: "2026-11-03T07:00:00Z" } })),
      ["DELETE " + ONE + "/schedule"]: (req) => {
        expect(new URL(req.url).searchParams.get("action")).toBe("publish");
        return json(entryOf({ schedule: noSchedule }));
      },
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    const main = screen.getByRole("button", { name: "Scheduled 2026-11-03 09:00 · Kyiv · UTC+2" });
    expect(screen.getAllByText("Scheduled").length).toBeGreaterThan(0);
    // The canvas's empty hint is a note too.
    const note = () => screen.queryAllByRole("note").find((n) => n.textContent?.startsWith("Goes out"));
    expect(note()?.textContent).toBe(
      "Goes out 2026-11-03 09:00 · Kyiv · UTC+2. Edits made before then go out too — the checklist runs again at 2026-11-03 09:00 · Kyiv · UTC+2. If it fails, nothing goes out and you get an e-mail.",
    );

    // The main part opens the sheet with the time set.
    await user.click(main);
    const sheet = await screen.findByRole("dialog", { name: "Schedule “About”" });
    expect((within(sheet).getByRole("textbox", { name: "Publish at" }) as HTMLInputElement).value).toBe("2026-11-03 09:00");
    await user.click(within(sheet).getByRole("button", { name: "Cancel" }));

    await user.click(screen.getByRole("button", { name: "More publish options" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Publish now", "Publish with a note…", "Cancel schedule"]);
    await user.click(screen.getByRole("menuitem", { name: "Cancel schedule" }));
    await waitFor(() => expect(api.count("DELETE " + ONE + "/schedule")).toBe(1));
    expect(await screen.findByRole("button", { name: "Publish" })).toBeTruthy();
    expect(note()).toBeUndefined();
  });

  it("a failed run: banner with Review and publish… and Dismiss", async () => {
    const failed = { action: "publish", at: "2026-11-03T07:00:00Z", error: "the website couldn’t publish this page" };
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ schedule: { ...noSchedule, failed } })),
      ["DELETE " + ONE + "/schedule"]: (req) => {
        expect(new URL(req.url).searchParams.get("action")).toBe("publish");
        return json(entryOf({ schedule: noSchedule }));
      },
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    const banner = screen.getByText(/^Scheduled publish failed/).closest("[role=alert]") as HTMLElement;
    expect(banner.textContent).toContain("Scheduled publish failed at 2026-11-03 09:00 · Kyiv · UTC+2: the website couldn’t publish this page. Nothing went out.");
    expect(within(banner).getByRole("button", { name: "Review and publish…" })).toBeTruthy();

    // Review and publish… opens the normal publish.
    await user.click(within(banner).getByRole("button", { name: "Review and publish…" }));
    expect(screen.getByRole("dialog", { name: "Publish this page" })).toBeTruthy();

    await user.click(within(banner).getByRole("button", { name: "Dismiss" }));
    await waitFor(() => expect(api.count("DELETE " + ONE + "/schedule")).toBe(1));
    await waitFor(() => expect(screen.queryByText(/^Scheduled publish failed/)).toBeNull());
  });

  it("a time the server refuses stays in the sheet, on its field", async () => {
    const [, monday] = quickPicks(new Date(), KYIV);
    const api = signedIn({
      ["GET " + ONE]: () => json(entryOf({ schedule: noSchedule })),
      ["PUT " + ONE + "/schedule"]: () => problem(422, "invalid", { errors: [{ location: "/publishAt", message: "must be at least a minute ahead" }] }),
    });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    await user.click(screen.getByRole("button", { name: "More publish options" }));
    await user.click(screen.getByRole("menuitem", { name: "Schedule…" }));
    const sheet = await screen.findByRole("dialog", { name: "Schedule “About”" });
    await user.click(within(sheet).getByRole("button", { name: monday!.label }));
    await user.click(within(sheet).getByRole("button", { name: `Schedule for ${scheduleLabel(monday!.at, KYIV)}` }));
    await waitFor(() => expect(api.count("PUT " + ONE + "/schedule")).toBe(1));

    // Still open, the message on Publish at, the picked time kept; nothing lands above the canvas.
    expect(await within(sheet).findByText("must be at least a minute ahead")).toBeTruthy();
    expect(screen.getByRole("dialog", { name: "Schedule “About”" })).toBe(sheet);
    const field = within(sheet).getByRole("textbox", { name: "Publish at" }) as HTMLInputElement;
    expect(field.getAttribute("aria-invalid")).toBe("true");
    expect(field.value).toBe(scheduleLabel(monday!.at, KYIV).split(" · ")[0]);
    expect(screen.getAllByText("must be at least a minute ahead")).toHaveLength(1);

    // Another pick drops the server's message.
    await user.click(within(sheet).getAllByRole("button", { name: /^Tomorrow · / })[0]!);
    expect(within(sheet).queryByText("must be at least a minute ahead")).toBeNull();
  });

  it("the Scheduled main part is disabled when the sheet cannot open (a conflict)", () => {
    render(<PublishMenu label="Publish" disabled={false} loading={false} onPublish={() => {}} scheduled="2026-11-03 09:00 · Kyiv · UTC+2" />);
    expect((screen.getByRole("button", { name: "Scheduled 2026-11-03 09:00 · Kyiv · UTC+2" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("a live unchanged page schedules only the unpublish", async () => {
    const live = { status: "published", live: { slug: "about" }, publishedVersion: 1, lastPublishedAt: "2026-11-01T10:00:00Z", schedule: noSchedule };
    signedIn({ ["GET " + ONE]: () => json(entryOf(live)) });
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await titleField();
    await user.click(screen.getByRole("button", { name: "More publish options" }));
    await user.click(screen.getByRole("menuitem", { name: "Schedule…" }));
    const sheet = await screen.findByRole("dialog", { name: "Schedule “About”" });
    expect(within(sheet).queryByRole("textbox", { name: "Publish at" })).toBeNull();
    expect(within(sheet).getByRole("textbox", { name: "Unpublish at · optional" })).toBeTruthy();
    // Nothing to send until a time is set.
    expect((within(sheet).getByRole("button", { name: /^Schedule/ }) as HTMLButtonElement).disabled).toBe(true);
  });
});
