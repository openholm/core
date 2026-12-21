import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ShellValue } from "../shell/context";
import { ShellContext } from "../shell/context";
import { manifestOf, meOf, siteA } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderTree } from "../test/renderApp";
import { ToastProvider } from "../ui";
import type { MediaItem } from "./api";
import { Trash } from "./Trash";

function itemOf(pid: string, over: Partial<MediaItem> = {}): MediaItem {
  return {
    pid,
    kind: "pdf",
    mime: "application/pdf",
    name: `${pid}.pdf`,
    url: `/_media/${pid}/${pid}.pdf`,
    size: 2048,
    width: 0,
    height: 0,
    pages: 2,
    color: "",
    focal: { x: 0.5, y: 0.5 },
    hidden: false,
    trashed: true,
    trashedAt: "2026-12-01T10:00:00Z",
    purgeAt: "2026-12-31T10:00:00Z",
    text: {},
    uses: 0,
    missingAlt: [],
    folder: 0,
    tags: [],
    createdBy: 7,
    createdByName: "Alex Doe",
    createdAt: "2026-11-12T12:00:00Z",
    updatedAt: "2026-11-12T12:00:00Z",
    version: "a1b2c3d4",
    ...over,
  };
}

const A = "aaaaaaaaaaa1";
const B = "bbbbbbbbbbb2";

function renderTrash(permissions = ["media.manage"]) {
  const shell = { me: meOf(), site: siteA, manifest: { ...manifestOf(1), permissions }, setSite: () => {} } as unknown as ShellValue;
  return renderTree(
    <ShellContext value={shell}>
      <ToastProvider>
        <Trash />
      </ToastProvider>
    </ShellContext>,
    "/media/trash",
  );
}

// The trash and the bulk calls; what is left after a call is what the test answers next.
function trashApi(first: MediaItem[], results: (action: string, pids: string[]) => { pid: string; ok: boolean; code?: string }[]) {
  let items = first;
  const bodies: { action: string; pids: string[] }[] = [];
  mockApi({
    "GET /sites/1/media/trash": () => json({ items, next: "" }),
    "GET /sites/1/manifest": () => json(manifestOf(1)),
    "POST /sites/1/media/bulk": async (req) => {
      const body = (await req.json()) as { action: string; pids: string[] };
      bodies.push(body);
      const out = results(body.action, body.pids);
      const gone = new Set(out.filter((r) => r.ok).map((r) => r.pid));
      items = items.filter((i) => !gone.has(i.pid));
      return json({ results: out, done: gone.size, refused: out.length - gone.size });
    },
  });
  return { bodies };
}

const allOk = (_: string, pids: string[]) => pids.map((pid) => ({ pid, ok: true }));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("media trash", () => {
  it("lists the files with both dates and restores one", async () => {
    const { bodies } = trashApi([itemOf(A), itemOf(B)], allOk);
    renderTrash();
    const table = await screen.findByRole("table", { name: "Files in the trash" });
    expect(within(table).getByText(`${A}.pdf`)).toBeTruthy();
    expect(within(table).getAllByText("Deleted next")).toHaveLength(1);
    expect(screen.getByText("2 files · the oldest is deleted forever first")).toBeTruthy();

    await userEvent.click(within(table).getByRole("button", { name: `Restore ${A}.pdf` }));
    expect(await screen.findByText(`Restored ${A}.pdf`)).toBeTruthy();
    expect(bodies).toEqual([{ action: "restore", pids: [A] }]);
    await waitFor(() => expect(screen.queryByRole("button", { name: `Restore ${A}.pdf` })).toBeNull());
  });

  it("says which file goes next only when there are several", async () => {
    trashApi([itemOf(A)], allOk);
    renderTrash();
    await screen.findByRole("table", { name: "Files in the trash" });
    expect(screen.getByText("1 file")).toBeTruthy();
    expect(screen.queryByText("Deleted next")).toBeNull();
    expect(screen.getByRole("link", { name: "Media" }).getAttribute("href")).toBe("/media");
  });

  it("asks before deleting the selected files forever", async () => {
    const { bodies } = trashApi([itemOf(A), itemOf(B)], allOk);
    renderTrash();
    await userEvent.click(await screen.findByRole("checkbox", { name: `Select ${A}.pdf` }));
    await userEvent.click(screen.getByRole("button", { name: "Delete forever…" }));
    const dialog = await screen.findByRole("dialog", { name: `Delete ${A}.pdf forever?` });
    expect(within(dialog).getByText("This can’t be undone.")).toBeTruthy();
    // Cancel has the focus, and it changes nothing.
    await waitFor(() => expect(document.activeElement?.textContent).toBe("Cancel"));
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(bodies).toEqual([]);

    await userEvent.click(screen.getByRole("button", { name: "Delete forever…" }));
    await userEvent.click(await screen.findByRole("button", { name: "Delete 1 forever" }));
    expect(await screen.findByText(`Deleted ${A}.pdf forever`)).toBeTruthy();
    expect(bodies).toEqual([{ action: "purge", pids: [A] }]);
  });

  it("empties the trash with exactly the files it counted", async () => {
    const { bodies } = trashApi([itemOf(A), itemOf(B)], allOk);
    renderTrash();
    await screen.findByRole("table", { name: "Files in the trash" });
    await userEvent.click(screen.getByRole("button", { name: "Empty the trash…" }));
    const dialog = await screen.findByRole("dialog", { name: "Empty the trash?" });
    expect(within(dialog).getByText("All 2 files are deleted forever. This can’t be undone.")).toBeTruthy();
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete 2 forever" }));
    expect(await screen.findByText("The trash is empty")).toBeTruthy();
    expect(bodies).toEqual([{ action: "purge", pids: [A, B] }]);
  });

  it("names what was refused and why", async () => {
    trashApi([itemOf(A), itemOf(B)], (_, pids) => pids.map((pid) => (pid === A ? { pid, ok: false, code: "lost" } : { pid, ok: true })));
    renderTrash();
    await userEvent.click(await screen.findByRole("checkbox", { name: "Select all shown" }));
    await userEvent.click(screen.getByRole("button", { name: "Restore" }));
    expect(await screen.findByText("1 of 2 weren’t restored")).toBeTruthy();
    expect(screen.getByText("The file itself is missing, so it can’t be restored")).toBeTruthy();
  });

  it("says the trash is empty", async () => {
    trashApi([], allOk);
    renderTrash();
    expect(await screen.findByText("The trash is empty")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Empty the trash…" })).toHaveProperty("disabled", true);
  });

  it("is not for people who cannot manage media", async () => {
    trashApi([itemOf(A)], allOk);
    const r = renderTrash([]);
    await waitFor(() => expect(r.router.state.location.pathname).toBe("/media"));
  });
});
