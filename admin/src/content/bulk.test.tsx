import { QueryClient } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import type { BulkItemOut } from "./bulk";
import { afterBulk, bulkToast } from "./bulk";

const LIST = "GET /sites/1/collections/pages/entries";
const BULK = "POST /sites/1/collections/pages/entries/bulk";

type Routes = Parameters<typeof mockApi>[0];
type Body = { action: string; check?: boolean; languages?: string; items: { id: string; version: string }[] };

// A page of the list: ids e<n>, documents d<n>, versions v<n>, in the site's only language (en).
const page = (n: number, title: string, over: Record<string, unknown> = {}) =>
  entryOf({ id: `e${n}`, docId: `d${n}`, slug: `p${n}`, title, fields: { title }, version: `v${n}`, ...over });

const live = { status: "published" };
const five = [page(1, "Alpha"), page(2, "Bravo"), page(3, "Charlie"), page(4, "Delta", { ...live, changed: true }), page(5, "Echo", { ...live, changed: true })];

// One answer item of the bulk call.
const out = (n: number, title: string, outcome: BulkItemOut["outcome"], over: Partial<BulkItemOut> = {}): BulkItemOut => ({
  id: `e${n}`,
  docId: `d${n}`,
  locale: "en",
  title,
  live: false,
  outcome,
  reason: "",
  issues: [],
  ...over,
});

function signedIn(rows: unknown[], extra: Routes = {}, perms = {}) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifestOf(1, false, perms)),
    [LIST]: () => json(rows),
    ...extra,
  });
}

// The bulk route: a check answers check(body), a run answers run(body); every body is kept.
function bulkRoute(check: (b: Body) => unknown, run: (b: Body) => unknown = () => ({ items: [], trashIds: [] })) {
  const bodies: Body[] = [];
  const route = async (req: Request) => {
    const body = (await req.json()) as Body;
    bodies.push(body);
    return json(body.check ? check(body) : run(body));
  };
  return { bodies, route };
}

const rowOf = (title: string) => screen.getByRole("link", { name: title }).closest("tr")!;
const boxOf = (title: string) => within(rowOf(title)).getByRole("checkbox", { name: `Select ${title}` }) as HTMLInputElement;
const bar = () => screen.getByRole("toolbar", { name: "Selected entries" });

async function selectAll() {
  await screen.findByRole("link", { name: "Alpha" });
  await userEvent.click(screen.getByRole("checkbox", { name: "Select all shown" }));
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("list selection", () => {
  it("the header box selects every row with this language; some selected leave it indeterminate", async () => {
    const lang = (locale: string, id: string, status: string) => ({ locale, id, status, changed: false, outdated: false });
    const missing = entryOf({ id: "", docId: "d9", slug: "", title: "Foxtrot", status: "missing", languages: [lang("en", "", "missing"), lang("uk", "e9", "draft")] });
    signedIn([...five, missing]);
    renderApp("/c/pages");
    await selectAll();
    for (const r of five) expect(boxOf(r.title).checked).toBe(true);
    // A document not in this language has no box.
    expect(within(rowOf("Foxtrot")).queryByRole("checkbox")).toBeNull();
    expect(within(bar()).getByText("5 selected")).toBeTruthy();

    await userEvent.click(boxOf("Alpha"));
    const all = screen.getByRole("checkbox", { name: "Select all shown" }) as HTMLInputElement;
    expect(all.indeterminate).toBe(true);
    expect(within(bar()).getByText("4 selected")).toBeTruthy();
  });

  it("shift-click selects the rows between", async () => {
    signedIn(five);
    const user = userEvent.setup();
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "Alpha" });
    await user.click(boxOf("Bravo"));
    await user.keyboard("{Shift>}");
    await user.click(boxOf("Delta"));
    await user.keyboard("{/Shift}");
    expect(["Alpha", "Bravo", "Charlie", "Delta", "Echo"].map((t) => boxOf(t).checked)).toEqual([false, true, true, true, false]);
    expect(within(bar()).getByText("3 selected")).toBeTruthy();
  });

  it("Esc clears the selection", async () => {
    signedIn(five);
    renderApp("/c/pages");
    await selectAll();
    expect(bar()).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("toolbar", { name: "Selected entries" })).toBeNull();
    expect(boxOf("Alpha").checked).toBe(false);
  });

  it("the bar offers Publish… Unpublish… Schedule… Move to trash…; without publish only the trash", async () => {
    signedIn(five);
    const { unmount } = renderApp("/c/pages");
    await selectAll();
    expect(within(bar()).getAllByRole("button").map((b) => b.textContent)).toEqual(["Publish…", "Unpublish…", "Schedule…", "Move to trash…", "ClearEsc"]);
    unmount();
    vi.unstubAllGlobals();

    signedIn(five, {}, { publish: false });
    renderApp("/c/pages");
    await selectAll();
    expect(within(bar()).queryByRole("button", { name: "Publish…" })).toBeNull();
    expect(within(bar()).queryByRole("button", { name: "Unpublish…" })).toBeNull();
    expect(within(bar()).queryByRole("button", { name: "Schedule…" })).toBeNull();
    expect(within(bar()).getByRole("button", { name: "Move to trash…" })).toBeTruthy();
  });
});

describe("bulk sheets", () => {
  it("publish: the check names 3 ready and 2 with problems; the run sends the ready ones", async () => {
    const problems = { reason: "has problems" };
    const { bodies, route } = bulkRoute(
      () => ({
        items: [
          out(1, "Alpha", "failed", {
            ...problems,
            issues: [
              { pointer: "/fields/price", message: "No price" },
              { pointer: "/fields/description", message: "Description is empty" },
            ],
          }),
          out(2, "Bravo", "failed", {
            ...problems,
            issues: [{ pointer: "/blocks/3/data/items", message: "Images: add at least one", where: "Gallery (block 4)" }],
          }),
          out(3, "Charlie", "ready"),
          out(4, "Delta", "ready", { live: true }),
          out(5, "Echo", "ready", { live: true }),
        ],
        trashIds: [],
      }),
      () => ({ items: [out(3, "Charlie", "done"), out(4, "Delta", "done", { live: true }), out(5, "Echo", "done", { live: true })], trashIds: [] }),
    );
    signedIn(five, { [BULK]: route });
    renderApp("/c/pages");
    await selectAll();
    await userEvent.click(within(bar()).getByRole("button", { name: "Publish…" }));

    const sheet = await screen.findByRole("dialog", { name: "Publish 5 pages in en" });
    await within(sheet).findByText("3 ready");
    expect(bodies[0]).toMatchObject({ action: "publish", check: true, languages: "this" });
    expect(bodies[0]!.items).toEqual(five.map((r) => ({ id: r.id, version: r.version })));
    expect(within(sheet).getByText("2 have problems")).toBeTruthy();
    expect(within(sheet).getByText("No price · Description is empty")).toBeTruthy();
    // A problem in a block names the block first, as the editor's checklist does.
    expect(within(sheet).getByText("Gallery (block 4): Images: add at least one")).toBeTruthy();
    expect(within(sheet).getAllByRole("button", { name: "Open" })).toHaveLength(2);
    expect(within(sheet).getByText("Draft → live")).toBeTruthy();
    expect(within(sheet).getAllByText("Changes go live")).toHaveLength(2);
    expect(within(sheet).getByText("Goes out now · 3 ready")).toBeTruthy();
    expect(within(sheet).getByText(/1 new page and 2 updated ones at/)).toBeTruthy();
    expect(within(sheet).getByText("The 2 with problems stay as they are until fixed")).toBeTruthy();

    await userEvent.click(within(sheet).getByRole("button", { name: "Publish 3 pages" }));
    expect(await screen.findByText("3 pages published")).toBeTruthy();
    expect(bodies[1]).toMatchObject({ action: "publish", languages: "this" });
    expect(bodies[1]!.check).toBeFalsy();
    expect(bodies[1]!.items.map((i) => i.id)).toEqual(["e3", "e4", "e5"]);
    // The published leave the selection; the two with problems stay.
    expect(within(bar()).getByText("2 selected")).toBeTruthy();
    expect(boxOf("Alpha").checked).toBe(true);
    expect(boxOf("Charlie").checked).toBe(false);
  });

  it("trash with live and drafts: Move only the 3 drafts to trash; Undo restores every trash id", async () => {
    const rows = [page(1, "Alpha"), page(2, "Bravo", live), page(3, "Charlie"), page(4, "Delta", { ...live, changed: true }), page(5, "Echo")];
    const { bodies, route } = bulkRoute(
      () => ({
        items: [
          out(1, "Alpha", "ready"),
          out(2, "Bravo", "ready", { live: true }),
          out(3, "Charlie", "ready"),
          out(4, "Delta", "ready", { live: true }),
          out(5, "Echo", "ready"),
        ],
        trashIds: [],
      }),
      () => ({ items: [out(1, "Alpha", "done"), out(3, "Charlie", "done"), out(5, "Echo", "done")], trashIds: ["t1", "t3", "t5"] }),
    );
    const restored: unknown[] = [];
    signedIn(rows, {
      [BULK]: route,
      "POST /sites/1/trash/restore": async (req) => {
        const body = (await req.json()) as { items: { trashId: string }[] };
        restored.push(body);
        return json({ results: body.items.map((i) => ({ trashId: i.trashId, ok: true })) });
      },
    });
    renderApp("/c/pages");
    await selectAll();
    await userEvent.click(within(bar()).getByRole("button", { name: "Move to trash…" }));

    const sheet = await screen.findByRole("dialog", { name: "Move 5 pages to the trash?" });
    await within(sheet).findByText("2 of 5 are live and leave site.test.");
    expect(within(sheet).getByText("The other 3 are drafts — nothing changes outside for them.")).toBeTruthy();
    expect(within(sheet).getByText("3 drafts")).toBeTruthy();
    expect(within(sheet).getByText("not on the website")).toBeTruthy();
    expect(within(sheet).getByText("You can restore them from the trash for 30 days — they come back as drafts.")).toBeTruthy();
    expect(within(sheet).getByRole("button", { name: "Move 5 to trash" })).toBeTruthy();

    await userEvent.click(within(sheet).getByRole("button", { name: "Move only the 3 drafts to trash" }));
    const toast = (await screen.findByText("3 pages moved to the trash")).closest("[role=status]") as HTMLElement;
    expect(bodies[1]).toMatchObject({ action: "trash" });
    expect(bodies[1]!.items.map((i) => i.id)).toEqual(["e1", "e3", "e5"]);

    await userEvent.click(within(toast).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(restored).toHaveLength(1));
    expect(restored[0]).toEqual({
      items: [
        { type: "pages", trashId: "t1" },
        { type: "pages", trashId: "t3" },
        { type: "pages", trashId: "t5" },
      ],
    });
    expect(await screen.findByText("Restored 3 items as drafts")).toBeTruthy();
  });

  it("a partial unpublish: 2 pages unpublished · 1 not; Details names it and why; it stays selected", async () => {
    const rows = [page(2, "Bravo", live), page(4, "Delta", live), page(5, "Echo", live)];
    const { bodies, route } = bulkRoute(
      () => ({ items: [out(2, "Bravo", "ready", { live: true }), out(4, "Delta", "ready", { live: true }), out(5, "Echo", "ready", { live: true })], trashIds: [] }),
      () => ({
        items: [out(2, "Bravo", "done", { live: true }), out(4, "Delta", "done", { live: true }), out(5, "Echo", "failed", { live: true, reason: "changed meanwhile" })],
        trashIds: [],
      }),
    );
    signedIn(rows, { [BULK]: route });
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "Bravo" });
    await userEvent.click(screen.getByRole("checkbox", { name: "Select all shown" }));
    await userEvent.click(within(bar()).getByRole("button", { name: "Unpublish…" }));

    const sheet = await screen.findByRole("dialog", { name: "Unpublish 3 pages?" });
    expect(within(sheet).getByText("They stay in Openholm as unpublished. You can publish them again later.")).toBeTruthy();
    await userEvent.click(await within(sheet).findByRole("button", { name: "Unpublish 3 pages in en" }));
    expect(bodies[1]).toMatchObject({ action: "unpublish", languages: "this" });

    const toast = (await screen.findByText("2 pages unpublished · 1 not")).closest("[role=status]") as HTMLElement;
    await userEvent.click(within(toast).getByRole("button", { name: "Details" }));
    const details = await screen.findByRole("dialog", { name: "2 pages unpublished · 1 not" });
    expect(within(details).getByText("Echo")).toBeTruthy();
    expect(within(details).getByText("changed meanwhile")).toBeTruthy();
    await userEvent.click(within(details).getByRole("button", { name: "Close" }));

    expect(within(bar()).getByText("1 selected")).toBeTruthy();
    expect(boxOf("Echo").checked).toBe(true);
    expect(boxOf("Bravo").checked).toBe(false);
  });
});

describe("scheduled rows", () => {
  it("a pending publish reads Scheduled; the row menu offers Schedule… and Cancel schedule", async () => {
    const schedule = { publishAt: "2026-12-20T07:00:00Z", unpublishAt: null, failed: null };
    const cancelled: string[] = [];
    const api = signedIn([page(1, "Alpha", { schedule }), page(2, "Bravo")], {
      "DELETE /sites/1/collections/pages/entries/e1/schedule": (req) => {
        cancelled.push(new URL(req.url).searchParams.get("action") ?? "");
        return json(page(1, "Alpha", { schedule: { publishAt: null, unpublishAt: null, failed: null } }));
      },
    });
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "Alpha" });
    expect(within(rowOf("Alpha")).getByText("Scheduled")).toBeTruthy();
    expect(within(rowOf("Alpha")).queryByText("Draft")).toBeNull();
    expect(within(rowOf("Bravo")).getByText("Draft")).toBeTruthy();

    await userEvent.click(screen.getByRole("button", { name: "Actions for Alpha" }));
    expect(screen.getByRole("menuitem", { name: "Schedule…" })).toBeTruthy();
    await userEvent.click(screen.getByRole("menuitem", { name: "Cancel schedule" }));
    expect(await screen.findByText("Schedule cancelled.")).toBeTruthy();
    expect(cancelled).toEqual(["publish"]);
    // The menu's Scheduled item and badge follow (the manifest is read again).
    await waitFor(() => expect(api.count("GET /sites/1/manifest")).toBe(2));

    // Bravo has nothing pending: no Cancel schedule.
    await userEvent.click(screen.getByRole("button", { name: "Actions for Bravo" }));
    expect(screen.getByRole("menuitem", { name: "Schedule…" })).toBeTruthy();
    expect(screen.queryByRole("menuitem", { name: "Cancel schedule" })).toBeNull();
  });
});

describe("after a bulk run", () => {
  it("every action reads the Scheduled list and the manifest again; the trash its list too", async () => {
    for (const action of ["publish", "unpublish", "schedule", "trash"] as const) {
      const client = new QueryClient();
      const spy = vi.spyOn(client, "invalidateQueries");
      await afterBulk(client, 1, action);
      const keys = spy.mock.calls.map(([f]) => JSON.stringify(f?.queryKey));
      for (const key of ["entries", "entry", "schedules", "manifest"]) expect(keys, action).toContain(JSON.stringify([key, 1]));
      expect(keys.includes(JSON.stringify(["trash", 1])), action).toBe(action === "trash");
    }
  });

  it("publish: one new and one updated read 1 updated one", async () => {
    const { route } = bulkRoute(() => ({ items: [out(1, "Alpha", "ready"), out(4, "Delta", "ready", { live: true })], trashIds: [] }));
    signedIn([page(1, "Alpha"), page(4, "Delta", { ...live, changed: true })], { [BULK]: route });
    renderApp("/c/pages");
    await selectAll();
    await userEvent.click(within(bar()).getByRole("button", { name: "Publish…" }));
    const sheet = await screen.findByRole("dialog", { name: "Publish 2 pages in en" });
    await within(sheet).findByText("2 ready");
    expect(within(sheet).getByText(/1 new page and 1 updated one at/)).toBeTruthy();
  });
});

describe("bulk result toast", () => {
  const labels = { one: "product", many: "products" };
  it("counts documents: all done, some not, none", () => {
    expect(bulkToast("publish", [1, 2, 3, 4, 5].map((n) => out(n, "x", "done")), labels)).toEqual({ message: "5 products published", tone: "success" });
    expect(bulkToast("unpublish", [out(1, "x", "done"), out(2, "x", "done"), out(3, "x", "failed", { reason: "changed meanwhile" })], labels)).toEqual({
      message: "2 products unpublished · 1 not",
      tone: "error",
    });
    // Every language of a document is one product.
    expect(bulkToast("trash", [out(1, "x", "done"), out(1, "x", "done", { id: "e1-uk", locale: "uk" })], labels)).toEqual({ message: "1 product moved to the trash", tone: "success" });
    expect(bulkToast("schedule", [out(1, "x", "failed", { reason: "has problems" })], labels)).toEqual({ message: "1 product not scheduled", tone: "error" });
  });
});
