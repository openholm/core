import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { formatDateTime } from "../content/format";
import type { ShellValue } from "../shell/context";
import { ShellContext } from "../shell/context";
import { manifestOf, meOf, siteA } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderApp, renderTree } from "../test/renderApp";
import { ToastProvider } from "../ui";
import type { TrashItem, TrashResult } from "./api";
import { Trash } from "./Trash";

const DAY = 24 * 60 * 60 * 1000;
// API timestamps: UTC, no fraction.
const inDays = (n: number) => new Date(Date.now() + n * DAY).toISOString().replace(/\.\d+Z$/, "Z");

function rowOf(id: string, title: string, over: Partial<TrashItem> = {}): TrashItem {
  return {
    type: "pages",
    typeLabel: "Page",
    trashId: id,
    docId: `d-${id}`,
    trashedAt: inDays(-10),
    trashedBy: 7,
    trashedByName: "Alex Doe",
    purgeAt: inDays(20),
    entries: [{ id: `e-${id}`, locale: "en", slug: title.toLowerCase(), address: `/${title.toLowerCase()}`, title, before: "draft" }],
    ...over,
  };
}

function renderTrash() {
  const shell = { me: meOf(), site: siteA, manifest: manifestOf(1), setSite: () => {} } as unknown as ShellValue;
  return renderTree(
    <ShellContext value={shell}>
      <ToastProvider>
        <Trash />
      </ToastProvider>
    </ShellContext>,
    "/trash",
  );
}

interface Call {
  path: string;
  body: { items?: { type: string; trashId: string; slugs?: Record<string, string> }[] };
}

// The trash API; what a restore or purge answers is up to the test, what it does to the list follows from the answer.
function trashApi(first: TrashItem[], answer: (call: Call) => TrashResult[] = allOk) {
  let items = first;
  const calls: Call[] = [];
  const api = mockApi({
    "GET /sites/1/trash": () => json({ items }),
    "GET /sites/1/manifest": () => json(manifestOf(1)),
    "POST /sites/1/trash/restore": async (req) => {
      const call = { path: "restore", body: (await req.json()) as Call["body"] };
      calls.push(call);
      const results = answer(call);
      const gone = new Set(results.filter((r) => r.ok).map((r) => r.trashId));
      items = items.filter((i) => !gone.has(i.trashId));
      return json({ results });
    },
    "POST /sites/1/trash/purge": async (req) => {
      const call = { path: "purge", body: (await req.json()) as Call["body"] };
      calls.push(call);
      const results = answer(call);
      const gone = new Set(results.filter((r) => r.ok).map((r) => r.trashId));
      items = items.filter((i) => !gone.has(i.trashId));
      return json({ results });
    },
  });
  return { calls, api, add: (row: TrashItem) => (items = [...items, row]) };
}

function allOk(call: Call): TrashResult[] {
  return (call.body.items ?? []).map((i) => ({ trashId: i.trashId, ok: true }));
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("documents trash", () => {
  it("shows each language's address as the server gives it (a post under /blog)", async () => {
    trashApi([
      rowOf("t1", "Hello", { type: "blog.post", entries: [{ id: "e1", locale: "uk", slug: "hello", address: "/uk/blog/hello", title: "Hello", before: "draft" }] }),
    ]);
    renderTrash();
    const table = await screen.findByRole("table", { name: "Documents in the trash" });
    expect(within(table).getByText("Page · /uk/blog/hello")).toBeTruthy();
  });

  it("lists the rows with type, address, before, who and when, and marks what goes soon", async () => {
    trashApi([
      rowOf("t1", "About", {
        trashedAt: "2026-12-01T10:00:00Z",
        purgeAt: inDays(2),
        entries: [{ id: "e1", locale: "uk", slug: "about", address: "/uk/about", title: "About", before: "published" }],
      }),
      rowOf("t2", "Contact", { purgeAt: inDays(20) }),
    ]);
    renderTrash();
    const table = await screen.findByRole("table", { name: "Documents in the trash" });
    const first = within(table).getByText("About").closest("[role=row]") as HTMLElement;
    // The site's default language has no prefix in the address; another language has its own.
    expect(within(first).getByText("Page · /uk/about")).toBeTruthy();
    expect(within(first).getByText("Was published")).toBeTruthy();
    expect(within(first).getByText("Alex Doe")).toBeTruthy();
    expect(within(first).getByText(formatDateTime("2026-12-01T10:00:00Z"))).toBeTruthy();
    expect(within(first).getByText(formatDateTime(inDays(2)))).toBeTruthy();
    expect(within(first).getByText("Deleted next")).toBeTruthy();

    const second = within(table).getByText("Contact").closest("[role=row]") as HTMLElement;
    expect(within(second).getByText("Page · /contact")).toBeTruthy();
    expect(within(second).getByText("Was a draft")).toBeTruthy();
    expect(within(second).queryByText("Deleted next")).toBeNull();
    expect(screen.getByText("2 items · the oldest is deleted forever first")).toBeTruthy();
    expect(screen.getByText(/Items here are deleted forever 30 days after they were moved to the trash/)).toBeTruthy();
    // The keys that work in the table; no extra hint in the tools row.
    expect(screen.getByText("Space").parentElement!.textContent).toBe("↑↓ move · Space select · ⇧↓ extend");
    expect(screen.queryByText(/Select items to restore/)).toBeNull();
  });

  it("clears the selection on Esc", async () => {
    trashApi([rowOf("t1", "About"), rowOf("t2", "Contact")]);
    renderTrash();
    const user = userEvent.setup();
    const box = await screen.findByRole("checkbox", { name: "Select About" });
    box.focus();
    await user.keyboard(" ");
    expect(screen.getByText("1 selected")).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByText("1 selected")).toBeNull();
    expect((screen.getByRole("checkbox", { name: "Select About" }) as HTMLInputElement).checked).toBe(false);
  });

  it("keeps the focus in the conflict dialog after the list is read again", async () => {
    const taken = [{ entryId: "e-t1", locale: "en", slug: "about", proposed: "about-2" }];
    let answers = 0;
    const { api } = trashApi([rowOf("t1", "About")], (call) => {
      if (!call.body.items![0]!.slugs) return [{ trashId: "t1", ok: false, code: "conflict", taken }];
      answers++;
      return [{ trashId: "t1", ok: false, code: "invalid", errors: [{ pointer: "/slugs/e-t1", message: "Use letters, digits and dashes" }] }];
    });
    renderTrash();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Restore About" }));
    const dialog = await screen.findByRole("dialog", { name: "Restore “About”" });
    // The list is read again after the answer; focus must not leave for the table behind the scrim.
    await waitFor(() => expect(api.count("GET /sites/1/trash")).toBeGreaterThanOrEqual(2));
    await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));
    expect(document.activeElement).toBe(within(dialog).getByRole("textbox", { name: "New URL · en" }));

    await user.click(within(dialog).getByRole("button", { name: "Restore as draft" }));
    await within(dialog).findByText("Use letters, digits and dashes");
    await waitFor(() => expect(api.count("GET /sites/1/trash")).toBeGreaterThanOrEqual(3));
    expect(answers).toBe(1);
    expect(dialog.contains(document.activeElement)).toBe(true);
  });

  it("puts the focus on Cancel when only a language is taken", async () => {
    const { api } = trashApi([rowOf("t1", "About")], () => [{ trashId: "t1", ok: false, code: "conflict", localesTaken: ["uk"] }]);
    renderTrash();
    await userEvent.click(await screen.findByRole("button", { name: "Restore About" }));
    const dialog = await screen.findByRole("dialog", { name: "Restore “About”" });
    await waitFor(() => expect(api.count("GET /sites/1/trash")).toBeGreaterThanOrEqual(2));
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" })));
  });

  it("says when emptying failed, not that the trash could not be loaded", async () => {
    mockApi({
      "GET /sites/1/trash": () => json({ items: [rowOf("t1", "About")] }),
      "GET /sites/1/manifest": () => json(manifestOf(1)),
      "POST /sites/1/trash/purge": () => new Response("{}", { status: 500 }),
    });
    renderTrash();
    const user = userEvent.setup();
    await screen.findByRole("table", { name: "Documents in the trash" });
    await user.click(screen.getByRole("button", { name: "Empty the trash…" }));
    await user.click(await screen.findByRole("button", { name: "Delete 1 forever" }));
    expect(await screen.findByText("Couldn’t empty the trash. Check your connection and try again.")).toBeTruthy();
    expect(screen.queryByText("Couldn’t load the trash")).toBeNull();
  });

  it("restores a row with its button: the row leaves and a toast says so", async () => {
    const { calls } = trashApi([rowOf("t1", "About"), rowOf("t2", "Contact")]);
    renderTrash();
    const table = await screen.findByRole("table", { name: "Documents in the trash" });
    await userEvent.click(within(table).getByRole("button", { name: "Restore About" }));
    expect(await screen.findByText("Restored “About” as a draft")).toBeTruthy();
    expect(calls).toEqual([{ path: "restore", body: { items: [{ type: "pages", trashId: "t1" }] } }]);
    await waitFor(() => expect(screen.queryByRole("button", { name: "Restore About" })).toBeNull());
    expect(screen.getByRole("button", { name: "Restore Contact" })).toBeTruthy();
  });

  it("selects with Space and Shift+arrows, and a conflicting row stays selected with its reason", async () => {
    const { calls } = trashApi([rowOf("t1", "About"), rowOf("t2", "Contact"), rowOf("t3", "Team")], (call) =>
      (call.body.items ?? []).map((i) =>
        i.trashId === "t2"
          ? { trashId: i.trashId, ok: false, code: "conflict", taken: [{ entryId: "e-t2", locale: "en", slug: "contact", proposed: "contact-2" }] }
          : { trashId: i.trashId, ok: true },
      ),
    );
    renderTrash();
    const user = userEvent.setup();
    const first = await screen.findByRole("checkbox", { name: "Select About" });
    first.focus();
    await user.keyboard(" ");
    expect(screen.getByText("1 selected")).toBeTruthy();
    await user.keyboard("{Shift>}{ArrowDown}{/Shift}");
    expect(screen.getByText("2 selected")).toBeTruthy();
    expect((screen.getByRole("checkbox", { name: "Select Contact" }) as HTMLInputElement).checked).toBe(true);
    expect(document.activeElement).toBe(screen.getByRole("checkbox", { name: "Select Contact" }));

    await user.click(screen.getByRole("button", { name: "Restore as drafts" }));
    expect(await screen.findByText("Restored “About” as a draft")).toBeTruthy();
    expect(calls[0]?.body.items).toEqual([
      { type: "pages", trashId: "t1" },
      { type: "pages", trashId: "t2" },
    ]);
    // The refused row is still there, still selected, and says why.
    expect(await screen.findByText("1 selected")).toBeTruthy();
    expect((screen.getByRole("checkbox", { name: "Select Contact" }) as HTMLInputElement).checked).toBe(true);
    const report = screen.getByRole("list", { name: "Not restored" });
    expect(within(report).getByText("Contact")).toBeTruthy();
    expect(within(report).getByText(/address is used by another page/)).toBeTruthy();
    expect(screen.queryByRole("checkbox", { name: "Select About" })).toBeNull();
    // Third row untouched.
    expect((screen.getByRole("checkbox", { name: "Select Team" }) as HTMLInputElement).checked).toBe(false);
  });

  it("asks for new addresses of two languages and sends the edited one", async () => {
    const taken = [
      { entryId: "e1", locale: "en", slug: "about", proposed: "about-2" },
      { entryId: "e2", locale: "uk", slug: "pro-nas", proposed: "pro-nas-2" },
    ];
    const { calls } = trashApi(
      [
        rowOf("t1", "About", {
          entries: [
            { id: "e1", locale: "en", slug: "about", address: "/about", title: "About", before: "published" },
            { id: "e2", locale: "uk", slug: "pro-nas", address: "/uk/pro-nas", title: "Про нас", before: "draft" },
          ],
        }),
      ],
      (call) => [call.body.items![0]!.slugs ? { trashId: "t1", ok: true } : { trashId: "t1", ok: false, code: "conflict", taken }],
    );
    renderTrash();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Restore About" }));
    const dialog = await screen.findByRole("dialog", { name: "Restore “About”" });
    expect(within(dialog).getByText("Its URL is now used by another page, so it comes back with a new one.")).toBeTruthy();
    expect(within(dialog).getByText("Restored as a draft. The URL is checked again when you publish.")).toBeTruthy();
    const en = within(dialog).getByRole("textbox", { name: "New URL · en" }) as HTMLInputElement;
    const uk = within(dialog).getByRole("textbox", { name: "New URL · uk" }) as HTMLInputElement;
    expect(en.value).toBe("about-2");
    expect(uk.value).toBe("pro-nas-2");

    await user.clear(uk);
    await user.type(uk, "pro-nas-new");
    await user.click(within(dialog).getByRole("button", { name: "Restore as draft" }));
    await waitFor(() => expect(calls).toHaveLength(2));
    expect(calls[1]).toEqual({
      path: "restore",
      body: { items: [{ type: "pages", trashId: "t1", slugs: { e1: "about-2", e2: "pro-nas-new" } }] },
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("Restored “About” as a draft")).toBeTruthy();
  });

  it("shows a refused slug at its language and any other pointer on the dialog", async () => {
    const taken = [
      { entryId: "e1", locale: "en", slug: "about", proposed: "about-2" },
      { entryId: "e2", locale: "uk", slug: "pro-nas", proposed: "pro-nas-2" },
    ];
    let answers = 0;
    trashApi(
      [
        rowOf("t1", "About", {
          entries: [
            { id: "e1", locale: "en", slug: "about", address: "/about", title: "About", before: "draft" },
            { id: "e2", locale: "uk", slug: "pro-nas", address: "/uk/pro-nas", title: "Про нас", before: "draft" },
          ],
        }),
      ],
      (call) => {
        if (!call.body.items![0]!.slugs) return [{ trashId: "t1", ok: false, code: "conflict", taken }];
        answers++;
        return [
          answers === 1
            ? { trashId: "t1", ok: false, code: "invalid", errors: [{ pointer: "/slugs/e2", message: "Use letters, digits and dashes" }] }
            : { trashId: "t1", ok: false, code: "invalid", errors: [{ pointer: "/locale", message: "The language is gone" }] },
        ];
      },
    );
    renderTrash();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Restore About" }));
    const dialog = await screen.findByRole("dialog", { name: "Restore “About”" });
    await user.click(within(dialog).getByRole("button", { name: "Restore as draft" }));
    const uk = await within(dialog).findByRole("textbox", { name: "New URL · uk" });
    await waitFor(() => expect(uk.getAttribute("aria-invalid")).toBe("true"));
    expect(within(dialog).getByText("Use letters, digits and dashes")).toBeTruthy();
    expect(within(dialog).getByRole("textbox", { name: "New URL · en" }).getAttribute("aria-invalid")).not.toBe("true");

    await user.click(within(dialog).getByRole("button", { name: "Restore as draft" }));
    expect(await within(dialog).findByText("The language is gone")).toBeTruthy();
    expect(within(dialog).getByRole("textbox", { name: "New URL · uk" }).getAttribute("aria-invalid")).not.toBe("true");
  });

  it("refuses a row whose language is taken again, with no restore button", async () => {
    trashApi([rowOf("t1", "About")], () => [{ trashId: "t1", ok: false, code: "conflict", localesTaken: ["uk"] }]);
    renderTrash();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Restore About" }));
    const dialog = await screen.findByRole("dialog", { name: "Restore “About”" });
    expect(within(dialog).getByText("uk was translated again meanwhile. Delete that translation first, then restore.")).toBeTruthy();
    expect(within(dialog).queryByRole("button", { name: "Restore as draft" })).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("names a row-level failure and keeps the row", async () => {
    trashApi([rowOf("t1", "About")], () => [{ trashId: "t1", ok: false, code: "failed" }]);
    renderTrash();
    await userEvent.click(await screen.findByRole("button", { name: "Restore About" }));
    const report = await screen.findByRole("list", { name: "Not restored" });
    expect(within(report).getByText("Something went wrong. Try again.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Restore About" })).toBeTruthy();
  });

  it("asks before deleting forever, with Cancel focused", async () => {
    const { calls } = trashApi([rowOf("t1", "About", { entries: [{ id: "e1", locale: "en", slug: "about", address: "/about", title: "About", before: "published" }] }), rowOf("t2", "Contact")]);
    renderTrash();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("checkbox", { name: "Select all shown" }));
    await user.click(screen.getByRole("button", { name: "Delete forever…" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete 2 items forever?" });
    expect(within(dialog).getByText("This can’t be undone. Their versions and history are deleted too.")).toBeTruthy();
    expect(within(dialog).getByText("Nothing on the website changes — items in the trash are already off it.")).toBeTruthy();
    expect(within(dialog).getByText("About")).toBeTruthy();
    expect(within(dialog).getByText("Contact")).toBeTruthy();
    await waitFor(() => expect(document.activeElement?.textContent).toBe("Cancel"));
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(calls).toEqual([]);

    await user.click(screen.getByRole("button", { name: "Delete forever…" }));
    await user.click(await screen.findByRole("button", { name: "Delete 2 forever" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0]).toEqual({
      path: "purge",
      body: {
        items: [
          { type: "pages", trashId: "t1" },
          { type: "pages", trashId: "t2" },
        ],
      },
    });
    expect(await screen.findByText("The trash is empty")).toBeTruthy();
  });

  it("asks on the Delete key too", async () => {
    const { calls } = trashApi([rowOf("t1", "About")]);
    renderTrash();
    const user = userEvent.setup();
    const box = await screen.findByRole("checkbox", { name: "Select About" });
    box.focus();
    await user.keyboard(" ");
    await user.keyboard("{Delete}");
    const dialog = await screen.findByRole("dialog", { name: "Delete “About” forever?" });
    await waitFor(() => expect(document.activeElement?.textContent).toBe("Cancel"));
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(calls).toEqual([]);
  });

  it("empties the trash after a confirm that names the count", async () => {
    const { calls } = trashApi([rowOf("t1", "About"), rowOf("t2", "Contact")]);
    renderTrash();
    const user = userEvent.setup();
    await screen.findByRole("table", { name: "Documents in the trash" });
    await user.click(screen.getByRole("button", { name: "Empty the trash…" }));
    const dialog = await screen.findByRole("dialog", { name: "Empty the trash?" });
    expect(within(dialog).getByText("All 2 items are deleted forever, with their history. This can’t be undone.")).toBeTruthy();
    await waitFor(() => expect(document.activeElement?.textContent).toBe("Cancel"));
    await user.click(within(dialog).getByRole("button", { name: "Delete 2 forever" }));
    expect(await screen.findByText("The trash is empty")).toBeTruthy();
    expect(calls).toEqual([
      {
        path: "purge",
        body: {
          items: [
            { type: "pages", trashId: "t1" },
            { type: "pages", trashId: "t2" },
          ],
        },
      },
    ]);
  });

  it("empties only the rows the confirm counted: one moved to the trash meanwhile stays", async () => {
    const { calls, add } = trashApi([rowOf("t1", "About")]);
    renderTrash();
    const user = userEvent.setup();
    await screen.findByRole("table", { name: "Documents in the trash" });
    await user.click(screen.getByRole("button", { name: "Empty the trash…" }));
    const dialog = await screen.findByRole("dialog", { name: "Empty the trash?" });
    expect(within(dialog).getByText("The 1 item is deleted forever, with its history. This can’t be undone.")).toBeTruthy();
    // Someone deletes another page while the confirm is open.
    add(rowOf("t2", "Contact"));
    await user.click(within(dialog).getByRole("button", { name: "Delete 1 forever" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0]).toEqual({ path: "purge", body: { items: [{ type: "pages", trashId: "t1" }] } });
    expect(await screen.findByRole("button", { name: "Restore Contact" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Restore About" })).toBeNull();
  });

  it("counts a live row the person may not delete as skipped when emptying", async () => {
    trashApi([rowOf("t1", "About"), rowOf("t2", "Contact")], (call) =>
      (call.body.items ?? []).map((i) => (i.trashId === "t2" ? { trashId: i.trashId, ok: false, code: "forbidden" as const } : { trashId: i.trashId, ok: true })),
    );
    renderTrash();
    const user = userEvent.setup();
    await screen.findByRole("table", { name: "Documents in the trash" });
    await user.click(screen.getByRole("button", { name: "Empty the trash…" }));
    await user.click(await screen.findByRole("button", { name: "Delete 2 forever" }));
    expect(await screen.findByText("1 of 2 weren’t deleted: they were live, and only people who can publish may delete them forever.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Restore Contact" })).toBeTruthy();
  });

  it("names a document by its entry in the site's default language", async () => {
    trashApi([
      rowOf("t1", "Über uns", {
        entries: [
          { id: "e1", locale: "de", slug: "uber-uns", address: "/de/uber-uns", title: "Über uns", before: "draft" },
          { id: "e2", locale: "en", slug: "about", address: "/about", title: "About", before: "draft" },
        ],
      }),
    ]);
    renderTrash();
    expect(await screen.findByRole("button", { name: "Restore About" })).toBeTruthy();
    expect(screen.queryByText("Über uns")).toBeNull();
  });

  it("says the trash is empty", async () => {
    trashApi([]);
    renderTrash();
    expect(await screen.findByText("The trash is empty")).toBeTruthy();
    expect(screen.getByText("Documents you move to the trash stay here for 30 days, then they’re deleted forever.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Empty the trash…" })).toHaveProperty("disabled", true);
  });

  it("is a route of the app that the manifest's trash item opens, and stays after the last row leaves", async () => {
    let items = [rowOf("t1", "About")];
    const manifest = () => {
      const m = manifestOf(1);
      if (items.length > 0) m.sections[0]!.items.push({ id: "trash", label: "Trash", route: "/trash", badge: { count: items.length, label: "trash.count", route: "/trash" } } as never);
      return m;
    };
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifest()),
      "GET /sites/1/trash": () => json({ items }),
      "POST /sites/1/trash/restore": () => {
        items = [];
        return json({ results: [{ trashId: "t1", ok: true }] });
      },
    });
    renderApp("/trash");
    await userEvent.click(await screen.findByRole("button", { name: "Restore About" }));
    expect(await screen.findByText("The trash is empty")).toBeTruthy();
    // The menu item left with the last row; the screen stays on the empty state instead of turning into "not found".
    await waitFor(() => expect(screen.queryByRole("link", { name: /^Trash/ })).toBeNull());
    expect(screen.getByText("The trash is empty")).toBeTruthy();
  });

  it("is not found when the manifest has no trash item", async () => {
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifestOf(1)),
      "GET /sites/1/trash": () => json({ items: [] }),
    });
    renderApp("/trash");
    expect(await screen.findByText("Page not found")).toBeTruthy();
    expect(screen.queryByText("The trash is empty")).toBeNull();
  });
});
