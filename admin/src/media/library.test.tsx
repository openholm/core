import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { QueryClient } from "@tanstack/react-query";
import { createQueryClient } from "../app/queryClient";
import type { ShellValue } from "../shell/context";
import { ShellContext } from "../shell/context";
import { manifestOf, meOf, siteA } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp, renderTree } from "../test/renderApp";
import { ToastProvider } from "../ui";
import type { MediaItem } from "./api";
import { Library } from "./Library";
import { UploadQueue } from "./UploadQueue";
import { resetUploads, uploadQueue } from "./useUpload";

// ---- Fakes ----

// The scroll sentinel's observer: the test says when the end of the grid comes into view.
class FakeIO {
  static all: FakeIO[] = [];
  observed = 0;
  constructor(private cb: IntersectionObserverCallback) {
    FakeIO.all.push(this);
  }
  observe() {
    this.observed++;
  }
  unobserve() {}
  disconnect() {
    this.observed = 0;
  }
  takeRecords() {
    return [];
  }
  static scrollToEnd() {
    act(() => {
      for (const io of FakeIO.all) if (io.observed > 0) io.cb([{ isIntersecting: true } as IntersectionObserverEntry], io as unknown as IntersectionObserver);
    });
  }
}

// Uploads as the queue sends them.
class FakeXHR {
  static all: FakeXHR[] = [];
  status = 0;
  response: unknown = null;
  responseType = "";
  withCredentials = false;
  upload = { onprogress: null };
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onabort: (() => void) | null = null;
  body: FormData | null = null;
  open() {}
  setRequestHeader() {}
  send(body: FormData) {
    this.body = body;
    FakeXHR.all.push(this);
  }
  abort() {}
  answer(status: number, body: unknown) {
    this.status = status;
    this.response = body;
    act(() => this.onload?.());
  }
}

function itemOf(pid: string, over: Partial<MediaItem> = {}): MediaItem {
  return {
    pid,
    kind: "image",
    mime: "image/jpeg",
    name: `${pid}.jpg`,
    url: `/_media/${pid}/${pid}.jpg`,
    size: 1258291,
    width: 2400,
    height: 1600,
    pages: 0,
    color: "",
    focal: { x: 0.5, y: 0.5 },
    hidden: false,
    trashed: false,
    text: {},
    uses: 1,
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

const stats = (over = {}) => ({ files: 248, bytes: 1503238554, unused: 3, missingAlt: 9, driver: "local", ...over });

const MANAGE = ["media.upload", "media.manage"];

// The shell of site 1; badge: the Media item's "Missing alt" count, none when undefined.
function shellOf(permissions: string[], badge?: number): ShellValue {
  const manifest = manifestOf(1);
  if (badge !== undefined) {
    manifest.sections[0]!.items.push({ id: "media", label: "Media", route: "/media", badge: { count: badge, label: "media.lib.missingAlt", route: "/media?missingAlt=1" } } as never);
  }
  return { me: meOf(), site: siteA, manifest: { ...manifest, permissions }, setSite: () => {} } as unknown as ShellValue;
}

function renderLibrary(path = "/media", permissions = MANAGE, client: QueryClient = createQueryClient(), badge?: number) {
  return renderTree(
    <ShellContext value={shellOf(permissions, badge)}>
      <ToastProvider>
        <Library />
        <UploadQueue />
      </ToastProvider>
    </ShellContext>,
    path,
    client,
  );
}

// The library's routes; list answers what the test gives for each request.
function libraryApi(list: (q: URLSearchParams) => { items: MediaItem[]; next?: string }, extra: Parameters<typeof mockApi>[0] = {}) {
  const queries: URLSearchParams[] = [];
  const api = mockApi({
    "GET /sites/1/media": (req) => {
      const q = new URL(req.url).searchParams;
      queries.push(q);
      const page = list(q);
      return json({ items: page.items, next: page.next ?? "" });
    },
    "GET /sites/1/media/stats": () => json(stats()),
    "GET /sites/1/media/folders": () => json([]),
    "GET /sites/1/media/tags": () => json([]),
    ...extra,
  });
  return { api, queries };
}

const search = (r: ReturnType<typeof renderTree>) => new URLSearchParams(r.router.state.location.search);

beforeEach(() => {
  resetUploads();
  FakeIO.all = [];
  FakeXHR.all = [];
  vi.stubGlobal("IntersectionObserver", FakeIO);
  vi.stubGlobal("XMLHttpRequest", FakeXHR);
  URL.createObjectURL = vi.fn(() => "blob:local");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("media library", () => {
  it("library loads more on scroll and groups by month", async () => {
    const { queries } = libraryApi((q) =>
      q.get("cursor") === "c1"
        ? { items: [itemOf("ccccccccccc3", { createdAt: "2026-10-30T12:00:00Z" })] }
        : { items: [itemOf("aaaaaaaaaaa1"), itemOf("bbbbbbbbbbb2", { createdAt: "2026-11-02T12:00:00Z" })], next: "c1" },
    );
    renderLibrary();
    expect(await screen.findByText("248 files · 1.4 GB · stored locally")).toBeTruthy();
    const files = await screen.findByRole("listbox", { name: "Files" });
    const nov = within(files).getByRole("group", { name: "2026-11" });
    expect(within(nov).getAllByRole("option")).toEqual([
      within(nov).getByRole("option", { name: "aaaaaaaaaaa1.jpg" }),
      within(nov).getByRole("option", { name: "bbbbbbbbbbb2.jpg" }),
    ]);
    expect(within(nov).getByText("2 files")).toBeTruthy();
    expect(screen.getByText("Showing 2 of 248 · more load as you scroll")).toBeTruthy();
    // The library asks for hidden files too and the default order.
    expect(queries[0]!.get("library")).toBe("true");
    expect(queries[0]!.get("cursor")).toBeNull();

    FakeIO.scrollToEnd();
    const oct = await within(files).findByRole("group", { name: "2026-10" });
    expect(queries.at(-1)!.get("cursor")).toBe("c1");
    expect(within(oct).getByText("1 file")).toBeTruthy();
    expect(within(oct).getByRole("option", { name: "ccccccccccc3.jpg" })).toBeTruthy();
    expect(screen.queryByText(/more load as you scroll/)).toBeNull();
  });

  it("missing alt filter and banner count", async () => {
    const { queries } = libraryApi((q) => ({
      items: q.get("missingAlt") === "true" ? [itemOf("aaaaaaaaaaa1", { name: "homelab-rack.jpg", missingAlt: ["uk", "en"] })] : [itemOf("bbbbbbbbbbb2", { uses: 0 })],
    }));
    const r = renderLibrary();
    // The badges are read with the name.
    const tile = await screen.findByRole("option", { name: "bbbbbbbbbbb2.jpg", description: /Unused/ });
    expect(within(tile).getByText("Unused")).toBeTruthy();
    expect(screen.queryByText(/files are used without alt text/)).toBeNull();

    await userEvent.click(screen.getByRole("button", { name: "Missing alt 9" }));
    const rack = await screen.findByRole("option", { name: "homelab-rack.jpg", description: /No alt · uk, en/ });
    expect(within(rack).getByText("No alt · uk, en")).toBeTruthy();
    expect(queries.at(-1)!.get("missingAlt")).toBe("true");
    expect(search(r).get("missingAlt")).toBe("1");
    expect(screen.getByRole("button", { name: "Missing alt 9" }).getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByText("9 files are used without alt text in at least one language.")).toBeTruthy();
    expect(screen.getByText(/Pages already live stay live; their next publish in that language needs the alt\./)).toBeTruthy();
    expect(screen.getByText("9 of 248 files")).toBeTruthy();

    // Off again: the address forgets it.
    await userEvent.click(screen.getByRole("button", { name: "Missing alt 9" }));
    await screen.findByRole("option", { name: "bbbbbbbbbbb2.jpg" });
    expect(search(r).has("missingAlt")).toBe(false);
  });

  it("filters come from the address", async () => {
    const { queries } = libraryApi(() => ({ items: [] }));
    renderLibrary("/media?q=grafana&kind=video&sort=size&view=list");
    expect(await screen.findByText("No files match “grafana” among videos")).toBeTruthy();
    expect(screen.getByText("The search looks at file names and alt text in every language. Try another word, or clear the Type filter.")).toBeTruthy();
    const q = queries.at(-1)!;
    expect([q.get("q"), q.get("kind"), q.get("sort")]).toEqual(["grafana", "video", "size"]);
    expect(screen.getByText("0 of 248 files")).toBeTruthy();
    expect((screen.getByRole("searchbox", { name: "Search files" }) as HTMLInputElement).value).toBe("grafana");
    expect(screen.getByRole("button", { name: "Largest first" })).toBeTruthy();

    await userEvent.click(screen.getByRole("button", { name: "Search all types" }));
    await waitFor(() => expect(queries.at(-1)!.get("kind")).toBeNull());
    expect(queries.at(-1)!.get("q")).toBe("grafana");
    expect(await screen.findByText("No files match “grafana”")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Clear filters" }));
    await waitFor(() => expect(queries.at(-1)!.get("q")).toBeNull());
    expect(await screen.findByText("No files on site.test yet")).toBeTruthy();
  });

  it("search hits alt text", async () => {
    const { queries } = libraryApi((q) =>
      q.get("q") === "стійка" ? { items: [itemOf("aaaaaaaaaaa1", { name: "homelab-rack.jpg" })] } : { items: [itemOf("bbbbbbbbbbb2")] },
    );
    const r = renderLibrary();
    await screen.findByRole("option", { name: "bbbbbbbbbbb2.jpg" });
    await userEvent.type(screen.getByRole("searchbox", { name: "Search files" }), "стійка");
    // The core searches names and alt text: what it answers is shown as is, though the name has no such word.
    expect(await screen.findByRole("option", { name: "homelab-rack.jpg" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: "bbbbbbbbbbb2.jpg" })).toBeNull();
    expect(queries.at(-1)!.get("q")).toBe("стійка");
    expect(search(r).get("q")).toBe("стійка");
  });

  it("bulk delete reports used files", async () => {
    const names = { aaaaaaaaaaa1: "a.jpg", bbbbbbbbbbb2: "b.jpg", ccccccccccc3: "c.jpg" };
    const items = Object.entries(names).map(([pid, name]) => itemOf(pid, { name }));
    const { api } = libraryApi(() => ({ items }), {
      "POST /sites/1/media/bulk": () =>
        json({
          done: 1,
          refused: 2,
          results: [
            { pid: "aaaaaaaaaaa1", ok: true },
            { pid: "bbbbbbbbbbb2", ok: false, code: "in_use", uses: [{ owner: "entry", type: "pages", locale: "en", inDraft: true, inLive: true, restricted: false }] },
            { pid: "ccccccccccc3", ok: false, code: "in_use", uses: [] },
          ],
        }),
      "POST /sites/1/media/aaaaaaaaaaa1/restore": () => json(items[0]),
    });
    renderLibrary();
    const a = await screen.findByRole("option", { name: "a.jpg" });
    // Space selects the focused tile; ⇧-click selects the range up to another.
    act(() => a.focus());
    await userEvent.keyboard(" ");
    expect(a.getAttribute("aria-selected")).toBe("true");
    const bar = screen.getByRole("toolbar", { name: "Selected files" });
    expect(within(bar).getByText("1 selected")).toBeTruthy();
    fireEvent.click(screen.getByRole("option", { name: "c.jpg" }), { shiftKey: true });
    expect(within(bar).getByText("3 selected")).toBeTruthy();
    expect(within(bar).getByRole("button", { name: "Select all 248" })).toBeTruthy();

    await userEvent.click(within(bar).getByRole("button", { name: "Delete…" }));
    await waitFor(() => expect(api.bodies["POST /sites/1/media/bulk"]).toEqual([{ action: "delete", pids: ["aaaaaaaaaaa1", "bbbbbbbbbbb2", "ccccccccccc3"] }]));
    expect(await within(bar).findByText("2 of 3 are used in documents")).toBeTruthy();
    // Each refused file is named; the used ones stay selected.
    const why = screen.getByRole("list", { name: "Not deleted" });
    expect(within(why).getByText("b.jpg")).toBeTruthy();
    expect(within(why).getByText("c.jpg")).toBeTruthy();
    expect(within(bar).getByText("2 selected")).toBeTruthy();
    expect(screen.getByText("Moved a.jpg to the trash · its address stops working")).toBeTruthy();

    await userEvent.click(screen.getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(api.count("POST /sites/1/media/aaaaaaaaaaa1/restore")).toBe(1));
  });

  it("bulk delete says when the storage does not answer", async () => {
    const items = [itemOf("aaaaaaaaaaa1", { name: "a.jpg" })];
    libraryApi(() => ({ items }), {
      "POST /sites/1/media/bulk": () => json({ done: 0, refused: 1, results: [{ pid: "aaaaaaaaaaa1", ok: false, code: "storage_unavailable" }] }),
    });
    renderLibrary();
    const a = await screen.findByRole("option", { name: "a.jpg" });
    act(() => a.focus());
    await userEvent.keyboard(" ");
    await userEvent.click(within(screen.getByRole("toolbar", { name: "Selected files" })).getByRole("button", { name: "Delete…" }));
    const why = await screen.findByRole("list", { name: "Not deleted" });
    expect(within(why).getByText("The media storage does not answer — try again")).toBeTruthy();
  });

  it("a failed Undo of several files says some may be back, and shows the list as it is", async () => {
    const items = [itemOf("aaaaaaaaaaa1", { name: "a.jpg" }), itemOf("bbbbbbbbbbb2", { name: "b.jpg" })];
    let code = "storage_unavailable";
    const { queries } = libraryApi(() => ({ items }), {
      "POST /sites/1/media/bulk": () => json({ done: 2, refused: 0, results: items.map((i) => ({ pid: i.pid, ok: true })) }),
      "POST /sites/1/media/aaaaaaaaaaa1/restore": () => json(items[0]),
      "POST /sites/1/media/bbbbbbbbbbb2/restore": () => problem(503, code),
    });
    renderLibrary();
    const deleteBoth = async () => {
      const a = await screen.findByRole("option", { name: "a.jpg" });
      act(() => a.focus());
      await userEvent.keyboard(" {ArrowRight} ");
      await userEvent.click(within(screen.getByRole("toolbar", { name: "Selected files" })).getByRole("button", { name: "Delete…" }));
      return screen.findByRole("button", { name: "Undo" });
    };
    const undo = await deleteBoth();
    await waitFor(() => expect(queries.length).toBeGreaterThan(1));
    const before = queries.length;
    await userEvent.click(undo);
    expect(await screen.findByText("The media storage does not answer. Some files may have been restored; check the library.")).toBeTruthy();
    await waitFor(() => expect(queries.length).toBeGreaterThan(before));
    code = "internal";
    await userEvent.click(await deleteBoth());
    expect(await screen.findByText("Not every file could be restored. Some may have been; check the library.")).toBeTruthy();
  });

  it("bulk tag and move make the tag and the folder inline", async () => {
    const items = [itemOf("aaaaaaaaaaa1", { name: "a.jpg" }), itemOf("bbbbbbbbbbb2", { name: "b.jpg" })];
    const { api } = libraryApi(() => ({ items }), {
      "GET /sites/1/media/folders": () => json([{ id: 4, name: "Homelab", files: 2 }]),
      "POST /sites/1/media/folders": () => json({ id: 5, name: "Covers", files: 0 }),
      "POST /sites/1/media/bulk": (req) =>
        req
          .clone()
          .json()
          .then((b: { pids: string[] }) => json({ done: b.pids.length, refused: 0, results: b.pids.map((pid) => ({ pid, ok: true })) })),
    });
    renderLibrary();
    const a = await screen.findByRole("option", { name: "a.jpg" });
    act(() => a.focus());
    await userEvent.keyboard(" {ArrowRight} ");
    const bar = screen.getByRole("toolbar", { name: "Selected files" });
    expect(within(bar).getByText("2 selected")).toBeTruthy();

    await userEvent.click(within(bar).getByRole("button", { name: "Add tag" }));
    await userEvent.type(screen.getByRole("textbox", { name: "New tag" }), "homelab{Enter}");
    await waitFor(() => expect(api.bodies["POST /sites/1/media/bulk"]).toEqual([{ action: "tag", pids: ["aaaaaaaaaaa1", "bbbbbbbbbbb2"], value: "homelab" }]));

    await userEvent.click(within(bar).getByRole("button", { name: "Move to folder" }));
    await userEvent.type(screen.getByRole("textbox", { name: "New folder" }), "Covers{Enter}");
    await waitFor(() => expect(api.bodies["POST /sites/1/media/folders"]).toEqual([{ name: "Covers" }]));
    await waitFor(() => expect(api.bodies["POST /sites/1/media/bulk"]?.[1]).toEqual({ action: "move", pids: ["aaaaaaaaaaa1", "bbbbbbbbbbb2"], value: "5" }));

    // An existing folder is one click.
    await userEvent.click(within(bar).getByRole("button", { name: "Move to folder" }));
    await userEvent.click(screen.getByRole("button", { name: "Homelab 2" }));
    await waitFor(() => expect(api.bodies["POST /sites/1/media/bulk"]?.[2]).toEqual({ action: "move", pids: ["aaaaaaaaaaa1", "bbbbbbbbbbb2"], value: "4" }));
  });

  it("an empty folder is renamed and removed from the filter menu", async () => {
    let folders = [
      { id: 4, name: "Homelab", files: 2 },
      { id: 6, name: "Old", files: 0 },
    ];
    const { api, queries } = libraryApi(() => ({ items: [itemOf("aaaaaaaaaaa1")] }), {
      "GET /sites/1/media/folders": () => json(folders),
      "PATCH /sites/1/media/folders/6": () => {
        folders = [folders[0]!, { id: 6, name: "Archive", files: 0 }];
        return json(folders[1]);
      },
      "DELETE /sites/1/media/folders/6": () => {
        folders = [folders[0]!];
        return noContent();
      },
    });
    const r = renderLibrary();
    await screen.findByRole("option", { name: "aaaaaaaaaaa1.jpg" });
    await userEvent.click(screen.getByRole("button", { name: "Folder" }));
    const menu = screen.getByRole("dialog", { name: "Folder" });
    // Only an empty folder can be renamed or removed.
    expect(within(menu).queryByRole("button", { name: "Rename Homelab" })).toBeNull();
    await userEvent.click(within(menu).getByRole("button", { name: "Rename Old" }));
    const name = within(menu).getByRole("textbox", { name: "Folder name" });
    await userEvent.clear(name);
    await userEvent.type(name, "Archive{Enter}");
    await waitFor(() => expect(api.bodies["PATCH /sites/1/media/folders/6"]).toEqual([{ name: "Archive" }]));
    await userEvent.click(await within(menu).findByRole("button", { name: "Remove Archive" }));
    await waitFor(() => expect(api.count("DELETE /sites/1/media/folders/6")).toBe(1));
    await waitFor(() => expect(within(menu).queryByText("Archive")).toBeNull());

    await userEvent.click(within(menu).getByRole("button", { name: "Homelab 2" }));
    await waitFor(() => expect(queries.at(-1)!.get("folder")).toBe("4"));
    expect(search(r).get("folder")).toBe("4");
    expect(screen.getByRole("button", { name: "Folder Homelab" })).toBeTruthy();
  });

  it("grid keys: arrows move, Enter opens the file", async () => {
    libraryApi(() => ({ items: [itemOf("aaaaaaaaaaa1"), itemOf("bbbbbbbbbbb2")] }));
    const r = renderLibrary();
    const a = await screen.findByRole("option", { name: "aaaaaaaaaaa1.jpg" });
    expect(a.tabIndex).toBe(0);
    expect(screen.getByRole("option", { name: "bbbbbbbbbbb2.jpg" }).tabIndex).toBe(-1);
    act(() => a.focus());
    await userEvent.keyboard("{ArrowRight}");
    expect(document.activeElement).toBe(screen.getByRole("option", { name: "bbbbbbbbbbb2.jpg" }));
    await userEvent.keyboard(" {Enter}");
    expect(search(r).get("file")).toBe("bbbbbbbbbbb2");
    // Opening a file keeps the selection.
    expect(within(screen.getByRole("toolbar", { name: "Selected files" })).getByText("1 selected")).toBeTruthy();
    // Escape closes the file's drawer first, focus back on its tile; then it clears the selection and the filters
    // come back.
    expect(await screen.findByRole("dialog", { name: "File details: bbbbbbbbbbb2.jpg" })).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(search(r).get("file")).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole("option", { name: "bbbbbbbbbbb2.jpg" }));
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("toolbar", { name: "Selected files" })).toBeNull();
    expect(screen.getByRole("searchbox", { name: "Search files" })).toBeTruthy();
    // A click opens too.
    await userEvent.click(a);
    expect(search(r).get("file")).toBe("aaaaaaaaaaa1");
  });

  it("list view shows name, type, sizes, uses, alt text and upload time", async () => {
    libraryApi(() => ({
      items: [
        itemOf("aaaaaaaaaaa1", { name: "homelab-rack.jpg", uses: 2, missingAlt: ["uk", "en"] }),
        itemOf("bbbbbbbbbbb2", { name: "nats-cluster.png", mime: "image/png", size: 317440, width: 1920, height: 1080, text: { uk: { alt: "Кластер", caption: "", credit: "" }, en: { alt: "Cluster", caption: "", credit: "" } } }),
        itemOf("ccccccccccc3", { name: "cv.pdf", kind: "pdf", mime: "application/pdf", pages: 4, width: 0, height: 0, uses: 0, createdAt: "2026-10-15T10:12:00Z" }),
      ],
    }));
    renderLibrary("/media?view=list");
    const table = await screen.findByRole("table", { name: "Files" });
    const header = within(table).getAllByRole("columnheader").map((c) => c.textContent);
    expect(header.filter(Boolean)).toEqual(["Name", "Type", "Size", "File size", "Used in", "Alt text", "Uploaded"]);
    const rows = within(table).getAllByRole("row").slice(1);
    const cells = (i: number) => within(rows[i]!).getAllByRole("cell").map((c) => c.textContent);
    expect(cells(0)).toEqual(expect.arrayContaining(["homelab-rack.jpg", "JPG", "2400 × 1600", "1.2 MB", "2 documents", "No alt · uk, en"]));
    expect(cells(1)).toEqual(expect.arrayContaining(["PNG", "1920 × 1080", "310 KB", "1 document", "Alt · en, uk"]));
    expect(cells(2)).toEqual(expect.arrayContaining(["PDF", "4 pages", "Not used", "—"]));
    // Uploaded in the browser's zone, YYYY-MM-DD HH:mm.
    expect(cells(2).some((c) => /^2026-10-15 \d\d:\d\d$/.test(c ?? ""))).toBe(true);

    await userEvent.click(within(rows[0]!).getByRole("checkbox", { name: "Select homelab-rack.jpg" }));
    expect(within(screen.getByRole("toolbar", { name: "Selected files" })).getByText("1 selected")).toBeTruthy();
  });

  it("read-only role sees banner and no upload", async () => {
    libraryApi(() => ({ items: [itemOf("aaaaaaaaaaa1")] }));
    renderLibrary("/media", []);
    expect(
      await screen.findByText("You can view files, copy links and download. Uploading and editing files need the Editor role on site.test."),
    ).toBeTruthy();
    const a = await screen.findByRole("option", { name: "aaaaaaaaaaa1.jpg" });
    expect(screen.queryByRole("button", { name: "Upload" })).toBeNull();
    expect(screen.queryByText("Drop files anywhere to upload")).toBeNull();
    expect(screen.getByRole("listbox", { name: "Files" }).getAttribute("aria-multiselectable")).toBeNull();
    act(() => a.focus());
    await userEvent.keyboard(" ");
    expect(screen.queryByRole("toolbar", { name: "Selected files" })).toBeNull();
    // A drop is no upload.
    const file = new File([new Uint8Array(10)], "x.png", { type: "image/png" });
    fireEvent.drop(screen.getByRole("region", { name: "Media library" }), { dataTransfer: { files: [file], types: ["Files"], items: [] } });
    expect(FakeXHR.all).toHaveLength(0);
  });

  it("drop anywhere uploads and the dock opens the new file", async () => {
    libraryApi(() => ({ items: [itemOf("aaaaaaaaaaa1")] }));
    const r = renderLibrary("/media?sort=name");
    await screen.findByRole("option", { name: "aaaaaaaaaaa1.jpg" });
    const main = screen.getByRole("region", { name: "Media library" });
    const png = new File([new Uint8Array(10)], "nats-cluster-v2.png", { type: "image/png" });
    const doc = new File([new Uint8Array(10)], "brief.docx", { type: "application/msword" });
    const dt = { files: [png, doc], types: ["Files"], items: [{ kind: "file" }, { kind: "file" }] };
    fireEvent.dragEnter(main, { dataTransfer: dt });
    expect(screen.getByText("Drop 2 files to upload to site.test")).toBeTruthy();
    expect(screen.getByText("They upload in the background; you can keep working.")).toBeTruthy();
    expect(screen.getByText("JPG, PNG, WebP, GIF, SVG, PDF and MP4")).toBeTruthy();
    fireEvent.drop(main, { dataTransfer: dt });
    expect(screen.queryByText("Drop 2 files to upload to site.test")).toBeNull();
    expect(FakeXHR.all).toHaveLength(1);
    expect(screen.getByText("brief.docx can’t be uploaded")).toBeTruthy();

    FakeXHR.all[0]!.answer(201, itemOf("ddddddddddd4", { name: "nats-cluster-v2.png" }));
    const dock = screen.getByRole("region", { name: "Uploads" });
    // In the library of its site the file opens in place; the filters stay.
    await userEvent.click(await within(dock).findByRole("button", { name: "Open" }));
    expect(search(r).get("file")).toBe("ddddddddddd4");
    expect(search(r).get("sort")).toBe("name");
  });

  it("select all loads every page first", async () => {
    libraryApi((q) =>
      q.get("cursor") === "c1" ? { items: [itemOf("ccccccccccc3")] } : { items: [itemOf("aaaaaaaaaaa1"), itemOf("bbbbbbbbbbb2")], next: "c1" },
    );
    renderLibrary();
    const a = await screen.findByRole("option", { name: "aaaaaaaaaaa1.jpg" });
    act(() => a.focus());
    await userEvent.keyboard(" ");
    const bar = screen.getByRole("toolbar", { name: "Selected files" });
    await userEvent.click(within(bar).getByRole("button", { name: "Select all 248" }));
    expect(await within(bar).findByText("3 selected")).toBeTruthy();
    expect(screen.getByRole("option", { name: "ccccccccccc3.jpg" }).getAttribute("aria-selected")).toBe("true");
  });

  it("select all stops at a page that fails and says so", async () => {
    libraryApi(() => ({ items: [] }), {
      "GET /sites/1/media": (req) =>
        new URL(req.url).searchParams.get("cursor") === "c1" ? problem(403, "forbidden") : json({ items: [itemOf("aaaaaaaaaaa1"), itemOf("bbbbbbbbbbb2")], next: "c1" }),
    });
    renderLibrary();
    const a = await screen.findByRole("option", { name: "aaaaaaaaaaa1.jpg" });
    act(() => a.focus());
    await userEvent.keyboard(" ");
    const bar = screen.getByRole("toolbar", { name: "Selected files" });
    await userEvent.click(within(bar).getByRole("button", { name: "Select all 248" }));
    expect(await screen.findByText("Couldn’t load the library")).toBeTruthy();
    // Nothing more is selected: not a part passed off as all.
    expect(within(bar).getByText("1 selected")).toBeTruthy();
    expect(within(bar).getByRole("button", { name: "Select all 248" }).hasAttribute("disabled")).toBe(false);
  });

  it("bulk delete across calls keeps what went when a later call fails", async () => {
    const pid = (i: number) => `f${String(i).padStart(11, "0")}`;
    const items = Array.from({ length: 201 }, (_, i) => itemOf(pid(i), { name: `f${i}.jpg` }));
    let calls = 0;
    const { api } = libraryApi(() => ({ items }), {
      "POST /sites/1/media/bulk": async (req) => {
        calls++;
        if (calls === 2) return json({ status: 500, code: "internal", title: "boom" }, 500);
        const b = (await req.clone().json()) as { pids: string[] };
        // An answer the admin does not know reads as a failure.
        const results = b.pids.map((p) => (p === pid(5) ? { pid: p, ok: false, code: "weird" } : { pid: p, ok: true }));
        return json({ done: 199, refused: 1, results });
      },
      ...Object.fromEntries(items.map((it) => [`POST /sites/1/media/${it.pid}/restore`, () => json(it)])),
    });
    renderLibrary();
    const first = await screen.findByRole("option", { name: "f0.jpg" });
    act(() => first.focus());
    await userEvent.keyboard(" ");
    const bar = screen.getByRole("toolbar", { name: "Selected files" });
    await userEvent.click(within(bar).getByRole("button", { name: "Select all 248" }));
    expect(await within(bar).findByText("201 selected")).toBeTruthy();

    await userEvent.click(within(bar).getByRole("button", { name: "Delete…" }));
    expect(await within(bar).findByText("2 of 201 weren’t changed")).toBeTruthy();
    const bodies = api.bodies["POST /sites/1/media/bulk"] as { pids: string[] }[];
    expect(bodies.map((b) => b.pids.length)).toEqual([200, 1]);
    // The 199 trashed files are not lost: Undo brings them back, and the two left stay selected and listed.
    expect(screen.getByText("Moved 199 files to the trash · their addresses stop working")).toBeTruthy();
    const why = screen.getByRole("list", { name: "Not deleted" });
    expect(within(why).getByText("f5.jpg")).toBeTruthy();
    expect(within(why).getByText("f200.jpg")).toBeTruthy();
    expect(within(why).getAllByText("Something went wrong — try again")).toHaveLength(2);
    expect(within(bar).getByText("2 selected")).toBeTruthy();
    expect(screen.queryByText("That didn’t work — try again")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(api.calls.filter((c) => c.endsWith("/restore"))).toHaveLength(199));
  });

  it("badge follows the library's numbers", async () => {
    libraryApi(() => ({ items: [itemOf("aaaaaaaaaaa1")] }));
    const stale = createQueryClient();
    const spy = vi.spyOn(stale, "invalidateQueries");
    const first = renderLibrary("/media", MANAGE, stale, 5);
    await screen.findByRole("option", { name: "aaaaaaaaaaa1.jpg" });
    await waitFor(() => expect(spy).toHaveBeenCalledWith({ queryKey: ["manifest", 1] }));
    first.unmount();

    const same = createQueryClient();
    const quiet = vi.spyOn(same, "invalidateQueries");
    renderLibrary("/media", MANAGE, same, 9);
    await screen.findByRole("option", { name: "aaaaaaaaaaa1.jpg" });
    await screen.findByText("248 files · 1.4 GB · stored locally");
    expect(quiet).not.toHaveBeenCalledWith({ queryKey: ["manifest", 1] });
  });

  it("dock opens a file outside the library in a new tab of its site", async () => {
    libraryApi(() => ({ items: [] }));
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    renderTree(
      <ShellContext value={shellOf(MANAGE)}>
        <UploadQueue />
      </ShellContext>,
      "/c/pages/e1",
    );
    act(() => {
      uploadQueue().add(2, [new File([new Uint8Array(10)], "x.png", { type: "image/png" })]);
    });
    FakeXHR.all[0]!.answer(201, itemOf("ddddddddddd4"));
    await userEvent.click(await screen.findByRole("button", { name: "Open" }));
    expect(open).toHaveBeenCalledWith("/media?site=2&file=ddddddddddd4", "_blank", "noopener");
  });

  it("empty, slow and error states", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let fail = true;
    let hold: (() => void) | undefined;
    mockApi({
      "GET /sites/1/media": () => {
        if (fail) return json({ status: 500, code: "internal", title: "boom" }, 500);
        return new Promise<Response>((done) => {
          hold = () => done(json({ items: [], next: "" }));
        });
      },
      "GET /sites/1/media/stats": () => json(stats({ files: 0, bytes: 0, unused: 0, missingAlt: 0 })),
      "GET /sites/1/media/folders": () => json([]),
      "GET /sites/1/media/tags": () => json([]),
    });
    renderLibrary();
    // The core is asked again twice (network and 5xx failures), then the screen gives up.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3500);
    });
    expect(await screen.findByText("Couldn’t load the library")).toBeTruthy();
    expect(screen.getByText(/The server didn’t answer\. Nothing is lost/)).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(screen.getByText(/500/)).toBeTruthy();

    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("status", { name: "Loading files" })).toBeTruthy();
    expect(screen.queryByText("Still loading — large libraries take a few seconds.")).toBeNull();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(screen.getByText("Still loading — large libraries take a few seconds.")).toBeTruthy();
    act(() => hold?.());
    expect(await screen.findByText("No files on site.test yet")).toBeTruthy();
    expect(screen.getByText("0 files")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Upload files" })).toBeTruthy();
  });
});

describe("nav badge", () => {
  // The rail draws a count only for Inbox; the missing-alt count stays on the Media screen.
  it("missing alt count stays on the Media screen, not on the rail", async () => {
    const manifest = manifestOf(1);
    manifest.sections.push({ id: "media", label: "Media", area: "main", items: [{ id: "media", label: "Media", route: "/media", badge: { count: 9, label: "media.lib.missingAlt", route: "/media?missingAlt=1" } }] });
    const queries: URLSearchParams[] = [];
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json(manifest),
      "GET /sites/1/media": (req) => {
        queries.push(new URL(req.url).searchParams);
        return json({ items: [], next: "" });
      },
      "GET /sites/1/media/stats": () => json(stats()),
      "GET /sites/1/media/folders": () => json([]),
      "GET /sites/1/media/tags": () => json([]),
    });
    renderApp("/");
    const media = await screen.findByRole("link", { name: "Media" });
    const rail = screen.getByRole("navigation", { name: "Sections" });
    expect(rail.contains(media)).toBe(true);
    await userEvent.click(media);
    expect(await screen.findByRole("heading", { name: "Media" })).toBeTruthy();
    expect(within(rail).queryByText("9")).toBeNull();
    expect(screen.queryByRole("link", { name: "Media · Missing alt 9" })).toBeNull();
    expect(await screen.findByRole("button", { name: "Missing alt 9" })).toBeTruthy();
  });
});

describe("media filters on a phone", () => {
  function onPhone(path = "/media") {
    libraryApi(() => ({ items: [itemOf("a")] }));
    setPhone(true);
    return renderLibrary(path);
  }
  const openSheet = async (name = "Filters") => {
    await userEvent.click(await screen.findByRole("button", { name }));
    return screen.getByRole("dialog", { name: "Filters" });
  };

  it("keeps only the search and the filter button in the toolbar", async () => {
    onPhone();
    expect(await screen.findByRole("button", { name: "Filters" })).toBeTruthy();
    expect(screen.getByRole("searchbox", { name: "Search files" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Type" })).toBeNull();
    expect(screen.queryByRole("radiogroup", { name: "View" })).toBeNull();
  });

  it("the sheet holds filters, order and view", async () => {
    onPhone();
    const sheet = within(await openSheet());
    for (const name of ["Type", "Date", "Uploaded by", "Folder", "Tag", /Unused/, /Missing alt/, "Newest first", "Show results"]) {
      expect(sheet.getByRole("button", { name })).toBeTruthy();
    }
    expect(sheet.getByRole("radiogroup", { name: "View" })).toBeTruthy();
  });

  it("counts filters, not the search or the order; a date range is one", async () => {
    onPhone("/media?q=a&sort=name&from=2026-12-01&to=2026-12-02&unused=1");
    expect(await screen.findByRole("button", { name: "Filters, 2 on" })).toBeTruthy();
  });

  it("clears the filters from the sheet and keeps the view", async () => {
    const r = onPhone("/media?view=list");
    const sheet = within(await openSheet());
    expect(sheet.queryByRole("button", { name: "Clear filters" })).toBeNull();
    await userEvent.click(sheet.getByRole("button", { name: /Unused/ }));
    await userEvent.click(sheet.getByRole("button", { name: "Clear filters" }));
    expect(search(r).get("unused")).toBeNull();
    expect(search(r).get("view")).toBe("list");
    expect(screen.getByRole("button", { name: "Filters", hidden: true })).toBeTruthy();
  });

  it("picking an order keeps the sheet", async () => {
    const r = onPhone();
    const sheet = await openSheet();
    await userEvent.click(within(sheet).getByRole("button", { name: "Newest first" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Oldest first" }));
    expect(search(r).get("sort")).toBe("oldest");
    expect(screen.getByRole("dialog", { name: "Filters" })).toBeTruthy();
  });

  it("widening with the sheet open brings the toolbar back", async () => {
    onPhone();
    await openSheet();
    setPhone(false);
    expect(screen.queryByRole("dialog", { name: "Filters" })).toBeNull();
    expect(screen.getByRole("radiogroup", { name: "View" })).toBeTruthy();
    expect(document.body.style.overflow).toBe("");
  });

  it("widening with the order menu open leaves the page scrollable", async () => {
    onPhone();
    const sheet = await openSheet();
    await userEvent.click(within(sheet).getByRole("button", { name: "Newest first" }));
    setPhone(false);
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.body.style.overflow).toBe("");
  });

  // The panel stands in the flow: closing it on press would move the column away from under the finger.
  it("an open filter panel closes on the tap, not on the press", async () => {
    onPhone();
    const sheet = within(await openSheet());
    await userEvent.click(sheet.getByRole("button", { name: "Type" }));
    fireEvent.mouseDown(sheet.getByRole("button", { name: "Date" }));
    expect(screen.getByRole("dialog", { name: "Type" })).toBeTruthy();
    await userEvent.click(sheet.getByRole("button", { name: "Date" }));
    expect(screen.queryByRole("dialog", { name: "Type" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "Date" })).toBeTruthy();
  });
});

describe("selected files on a phone", () => {
  async function selected() {
    const items = [itemOf("aaaaaaaaaaa1", { name: "a.jpg" }), itemOf("bbbbbbbbbbb2", { name: "b.jpg" })];
    const { api } = libraryApi(() => ({ items }), {
      "GET /sites/1/media/folders": () => json([{ id: 4, name: "Homelab", files: 2 }]),
      "POST /sites/1/media/bulk": () => json({ done: 1, refused: 0, results: [{ pid: "aaaaaaaaaaa1", ok: true }] }),
    });
    setPhone(true);
    renderLibrary();
    const a = await screen.findByRole("option", { name: "a.jpg" });
    act(() => a.focus());
    await userEvent.keyboard(" ");
    return { api, bar: within(screen.getByRole("toolbar", { name: "Selected files" })) };
  }

  it("starts with the close button, then count, Select all and the four actions", async () => {
    const { bar } = await selected();
    expect(bar.getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent)).toEqual([
      "Clear selection", "Select all 248", "Add tag", "Move to folder", "Download", "Delete…",
    ]);
    expect(bar.getByText("1 selected")).toBeTruthy();
  });

  it("opens the tags in a sheet and closes it on a new tag", async () => {
    const { api, bar } = await selected();
    await userEvent.click(bar.getByRole("button", { name: "Add tag" }));
    const sheet = screen.getByRole("dialog", { name: "Add tag" });
    expect(sheet.getAttribute("aria-modal")).toBe("true");
    await userEvent.type(within(sheet).getByRole("textbox", { name: "New tag" }), "homelab{Enter}");
    await waitFor(() => expect(api.bodies["POST /sites/1/media/bulk"]).toEqual([{ action: "tag", pids: ["aaaaaaaaaaa1"], value: "homelab" }]));
    expect(screen.queryByRole("dialog", { name: "Add tag" })).toBeNull();
  });

  it("opens the folders in a sheet; Escape closes it and keeps the selection", async () => {
    const { bar } = await selected();
    await userEvent.click(bar.getByRole("button", { name: "Move to folder" }));
    const sheet = screen.getByRole("dialog", { name: "Move to folder" });
    expect(sheet.getAttribute("aria-modal")).toBe("true");
    expect(await within(sheet).findByRole("button", { name: /Homelab/ })).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Move to folder" })).toBeNull();
    expect(screen.getByText("1 selected")).toBeTruthy();
  });
});
