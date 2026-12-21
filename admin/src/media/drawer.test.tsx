import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { QueryClient } from "@tanstack/react-query";
import { createQueryClient } from "../app/queryClient";
import type { ShellValue } from "../shell/context";
import { ShellContext } from "../shell/context";
import { manifestOf, meOf, siteA } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { renderTree } from "../test/renderApp";
import { ToastProvider } from "../ui";
import type { MediaItem } from "./api";
import type { MediaUse } from "./drawerApi";
import { Library } from "./Library";
import { capturePoster } from "./poster";

// jsdom draws no video frames: a captured frame is a small PNG.
vi.mock("./poster", () => ({ capturePoster: vi.fn(async () => new Blob(["frame"], { type: "image/png" })) }));

// ---- Fakes ----

class NoIO {
  observe() {}
  unobserve() {}
  disconnect() {}
  takeRecords() {
    return [];
  }
}

const PID = "kkkkkkkkkkk2";

function itemOf(pid: string, over: Partial<MediaItem> = {}): MediaItem {
  return {
    pid,
    kind: "image",
    mime: "image/png",
    name: `${pid}.png`,
    url: `/_media/${pid}/${pid}.png`,
    size: 245760,
    width: 1600,
    height: 900,
    pages: 0,
    color: "",
    focal: { x: 0.5, y: 0.5 },
    hidden: false,
    trashed: false,
    text: {},
    uses: 3,
    missingAlt: [],
    folder: 0,
    tags: [],
    createdBy: 7,
    createdByName: "Alex Doe",
    createdAt: "2026-10-28T12:32:00Z",
    updatedAt: "2026-10-28T12:32:00Z",
    version: "a1b2c3d4",
    ...over,
  };
}

const panel = itemOf(PID, { name: "openholm-editor-panel.png", url: `/_media/${PID}/openholm-editor-panel.png`, missingAlt: ["en-US"] });

function useOf(over: Partial<MediaUse>): MediaUse {
  return {
    owner: "entry",
    type: "pages",
    doc: "d1",
    entry: "e1",
    locale: "uk-UA",
    title: "",
    status: "published",
    changed: false,
    path: "/fields/cover",
    field: "Cover",
    alt: "",
    inDraft: true,
    inLive: true,
    version: "v1",
    restricted: false,
    trashed: false,
    ...over,
  };
}

// Three documents, one published page live in en-US without alt.
const USES: MediaUse[] = [
  useOf({ doc: "d1", entry: "e1u", locale: "uk-UA", title: "Привіт світ — тестовий пост", changed: true, path: "/blocks/0/data/image", field: "Body", alt: "Редактор Openholm" }),
  useOf({ doc: "d1", entry: "e1e", locale: "en-US", title: "Привіт світ — тестовий пост", changed: true, path: "/blocks/0/data/image", field: "Body", alt: "The Openholm editor" }),
  useOf({ doc: "d2", entry: "e2u", locale: "uk-UA", title: "Openholm: як я пишу адмінку", alt: "Перша версія панелі", version: "v2u" }),
  useOf({ doc: "d2", entry: "e2e", locale: "en-US", title: "Openholm: як я пишу адмінку", alt: "", version: "v2e" }),
  useOf({ doc: "d3", entry: "e3u", locale: "uk-UA", title: "Нотатки: перший місяць", status: "draft", inLive: false, path: "/blocks/1/data/image", field: "Gallery", alt: "Панель Openholm у темній темі" }),
];

const PRESETS = {
  origin: "https://site.test",
  locales: ["uk-UA", "en-US"],
  fill: [
    { name: "social", width: 1200, height: 630 },
    { name: "square", width: 600, height: 600 },
    { name: "thumb", width: 300, height: 300 },
  ],
};

const stats = { files: 248, bytes: 1503238554, unused: 3, missingAlt: 9, driver: "local" };
const MANAGE = ["media.upload", "media.manage"];

function shellOf(permissions: string[]): ShellValue {
  return { me: meOf(), site: siteA, manifest: { ...manifestOf(1), permissions }, setSite: () => {} } as unknown as ShellValue;
}

function renderLibrary(path: string, permissions = MANAGE, client: QueryClient = createQueryClient()) {
  return renderTree(
    <ShellContext value={shellOf(permissions)}>
      <ToastProvider>
        <Library />
      </ToastProvider>
    </ShellContext>,
    path,
    client,
  );
}

interface Setup {
  items?: MediaItem[];
  item?: MediaItem;
  uses?: MediaUse[] | (() => MediaUse[]);
  extra?: Parameters<typeof mockApi>[0];
}

// The library's and the drawer's routes; the item answers by pid from items.
function drawerApi({ items = [panel], uses = USES, extra = {} }: Setup = {}) {
  const byPid = Object.fromEntries(items.map((it) => [`GET /sites/1/media/${it.pid}`, () => json(it)]));
  const usesOf = typeof uses === "function" ? uses : () => uses;
  return mockApi({
    "GET /sites/1/media": () => json({ items, next: "" }),
    "GET /sites/1/media/stats": () => json(stats),
    "GET /sites/1/media/folders": () => json([]),
    "GET /sites/1/media/tags": () => json([]),
    "GET /sites/1/media/presets": () => json(PRESETS),
    ...Object.fromEntries(items.map((it) => [`GET /sites/1/media/${it.pid}/uses`, () => json(it.pid === items[0]!.pid ? usesOf() : [])])),
    ...byPid,
    ...extra,
  });
}

const search = (r: ReturnType<typeof renderTree>) => new URLSearchParams(r.router.state.location.search);
const drawer = (name: string) => screen.findByRole("dialog", { name: `File details: ${name}` });

beforeEach(() => {
  vi.stubGlobal("IntersectionObserver", NoIO);
  URL.createObjectURL = vi.fn(() => "blob:local");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("file drawer", () => {
  it("focal point click saves and moves previews", async () => {
    let current = panel;
    const api = drawerApi({
      extra: {
        [`GET /sites/1/media/${PID}`]: () => json(current),
        [`PATCH /sites/1/media/${PID}`]: async (req) => {
          const b = (await req.clone().json()) as { focal: { x: number; y: number } };
          current = { ...current, focal: b.focal, updatedAt: "2026-11-02T10:00:00Z" };
          return json({ item: current, unfilled: [] });
        },
      },
    });
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    expect(within(d).getByText("1 of 248")).toBeTruthy();
    const crops = await within(d).findByRole("list", { name: "Crop previews" });
    const crop = (label: string) => within(crops).getByText(label).closest("li")!.querySelector("img")!;
    expect(within(crops).getAllByRole("listitem")).toHaveLength(3);
    expect(crop("Social · 1200 × 630").style.objectPosition).toBe("50% 50%");
    expect(crop("Square · 600 × 600").style.objectPosition).toBe("50% 50%");
    expect(within(d).getByText("Click the image to move the point. Crops keep it in view.")).toBeTruthy();

    const image = within(d).getByRole("img", { name: "Focal point: click the image to move it" });
    vi.spyOn(image, "getBoundingClientRect").mockReturnValue({ left: 0, top: 0, width: 400, height: 225, right: 400, bottom: 225, x: 0, y: 0, toJSON: () => ({}) });
    fireEvent.click(image, { clientX: 300, clientY: 45 });
    await waitFor(() => expect(api.bodies[`PATCH /sites/1/media/${PID}`]).toHaveLength(1));
    expect(api.bodies[`PATCH /sites/1/media/${PID}`]![0]).toEqual({ updatedAt: "2026-10-28T12:32:00Z", focal: { x: 0.75, y: 0.2 } });
    // The point is near the top: the wide crop keeps the top, the square one the right edge.
    expect(crop("Social · 1200 × 630").style.objectPosition).toBe("50% 0%");
    expect(crop("Square · 600 × 600").style.objectPosition).toBe("100% 50%");
    expect(await within(d).findByText(/^Saved \d\d:\d\d$/)).toBeTruthy();

    // The point moves by keyboard too and saves with the file's new updatedAt.
    const point = within(d).getByRole("button", { name: /^Focal point · 75% across, 20% down/ });
    act(() => point.focus());
    await userEvent.keyboard("{ArrowUp}");
    expect(within(d).getByRole("button", { name: /^Focal point · 75% across, 15% down/ })).toBeTruthy();
    await waitFor(() => expect(api.bodies[`PATCH /sites/1/media/${PID}`]).toHaveLength(2));
    expect(api.bodies[`PATCH /sites/1/media/${PID}`]![1]).toEqual({ updatedAt: "2026-11-02T10:00:00Z", focal: { x: 0.75, y: 0.15 } });
  });

  it("where used alt edit saves to draft", async () => {
    let uses = USES;
    const client = createQueryClient();
    const invalidate = vi.spyOn(client, "invalidateQueries");
    const api = drawerApi({
      uses: () => uses,
      extra: {
        [`PUT /sites/1/media/${PID}/uses/alt`]: async (req) => {
          const b = (await req.clone().json()) as { entry: string; alt: string };
          const saved = { ...USES[3]!, alt: b.alt, changed: true, version: "v3e" };
          uses = USES.map((u) => (u.entry === b.entry ? saved : u));
          return json(saved);
        },
      },
    });
    renderLibrary(`/media?file=${PID}`, MANAGE, client);
    const d = await drawer("openholm-editor-panel.png");
    const where = await within(d).findByRole("region", { name: "Where used · alt text in each document" });
    expect(await within(where).findByText("Missing in 1 use · en-US")).toBeTruthy();
    expect(
      within(where).getByText("Each document keeps its own alt text — it’s part of that document. Edits are saved to its draft and reach a published page at its next publish."),
    ).toBeTruthy();
    const doc = within(where).getByRole("group", { name: "Openholm: як я пишу адмінку" });
    expect(within(doc).getByText("Published")).toBeTruthy();
    expect(within(doc).getByText("uk-UA, en-US · Cover")).toBeTruthy();
    expect(within(doc).getByText("en-US is live without alt; its next publish needs it")).toBeTruthy();
    expect(within(within(where).getByRole("group", { name: "Привіт світ — тестовий пост" })).getByText("Changed")).toBeTruthy();
    expect(within(within(where).getByRole("group", { name: "Нотатки: перший місяць" })).getByText("Draft")).toBeTruthy();

    const en = within(doc).getByRole("textbox", { name: "Alt text · en-US" });
    expect(en.getAttribute("placeholder")).toBe("Describe the image in English");
    const statsBefore = api.count("GET /sites/1/media/stats");
    await userEvent.type(en, "The first version of the Openholm properties panel");
    await userEvent.tab();

    await waitFor(() => expect(api.bodies[`PUT /sites/1/media/${PID}/uses/alt`]).toHaveLength(1));
    expect(api.bodies[`PUT /sites/1/media/${PID}/uses/alt`]![0]).toEqual({
      type: "pages",
      entry: "e2e",
      path: "/fields/cover",
      alt: "The first version of the Openholm properties panel",
      version: "v2e",
    });
    expect(await within(doc).findByText(/^Saved \d\d:\d\d to the draft · goes live at the page’s next publish$/)).toBeTruthy();
    expect(within(doc).getByText("Changed")).toBeTruthy();
    expect(within(doc).queryByText("en-US is live without alt; its next publish needs it")).toBeNull();
    expect(await within(where).findByText("Filled in every use")).toBeTruthy();
    expect(within(d).getByText(/^Saved \d\d:\d\d$/)).toBeTruthy();
    // The library's numbers and the menu's badge follow.
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["manifest", 1] });
    await waitFor(() => expect(api.count("GET /sites/1/media/stats")).toBeGreaterThan(statsBefore));
  });

  it("where used shows a page in the trash with its title, no text to edit, and leads to the trash", async () => {
    const gone = useOf({ doc: "d4", entry: "e4u", locale: "uk-UA", title: "Старий пост", status: "", trashed: true, path: "/blocks/0/data/image", field: "", alt: "", version: "" });
    drawerApi({ uses: [...USES, gone] });
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    const doc = await within(d).findByRole("group", { name: "Старий пост" });
    expect(within(doc).getByText("In the trash")).toBeTruthy();
    expect(within(doc).getByText("uk-UA")).toBeTruthy();
    expect(within(doc).getByRole("link", { name: /Open/ }).getAttribute("href")).toBe("/trash");
    expect(within(doc).queryByRole("textbox")).toBeNull();
    // Its empty text is no missing text: the three live documents decide.
    expect(within(d).getByText("Missing in 1 use · en-US")).toBeTruthy();
  });

  it("alt conflict shows reload", async () => {
    const api = drawerApi({ extra: { [`PUT /sites/1/media/${PID}/uses/alt`]: () => problem(409, "changed") } });
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    const doc = await within(d).findByRole("group", { name: "Openholm: як я пишу адмінку" });
    await userEvent.type(within(doc).getByRole("textbox", { name: "Alt text · en-US" }), "Panel");
    await userEvent.tab();
    expect(await within(doc).findByText("This page changed —")).toBeTruthy();
    const usesBefore = api.count(`GET /sites/1/media/${PID}/uses`);
    await userEvent.click(within(doc).getByRole("button", { name: "reload" }));
    await waitFor(() => expect(api.count(`GET /sites/1/media/${PID}/uses`)).toBe(usesBefore + 1));
    expect(within(doc).queryByText("This page changed —")).toBeNull();
    // The page's own alt is shown again, not the one that was refused.
    expect((within(doc).getByRole("textbox", { name: "Alt text · en-US" }) as HTMLInputElement).value).toBe("");
  });

  it("replace sheet lists published pages", async () => {
    const api = drawerApi();
    const sent: { url: string; init: RequestInit }[] = [];
    const inner = globalThis.fetch;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: Request | string, init?: RequestInit) => {
        if (typeof input === "string") {
          sent.push({ url: input, init: init! });
          return json({ ...panel, name: "openholm-editor-panel-v2.png", height: 1000, size: 266240 });
        }
        return inner(input);
      }),
    );
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    await within(d).findByRole("group", { name: "Openholm: як я пишу адмінку" });
    const file = new File([new Uint8Array(16)], "openholm-editor-panel-v2.png", { type: "image/png" });
    fireEvent.change(within(d).getByLabelText("Replace file"), { target: { files: [file] } });

    const sheet = await screen.findByRole("dialog", { name: "Replace openholm-editor-panel.png in 3 documents?" });
    expect(within(sheet).getByText("Every document that uses this file shows the new one. The alt text in each document, the caption and the focal point stay.")).toBeTruthy();
    expect(within(sheet).getByText("Now · openholm-editor-panel.png")).toBeTruthy();
    expect(within(sheet).getByText("1600 × 900 · 240 KB")).toBeTruthy();
    expect(within(sheet).getByText("New · openholm-editor-panel-v2.png")).toBeTruthy();
    const outside = within(sheet).getByRole("list", { name: "Visible outside" });
    const lines = within(outside).getAllByRole("listitem").map((li) => li.textContent);
    expect(lines).toEqual([
      "Привіт світ — тестовий пост · published in uk-UA and en-US — changes on the website right away",
      "Openholm: як я пишу адмінку · published in uk-UA and en-US — changes on the website right away",
      "Нотатки: перший місяць · draft — changes in the draft only",
      "The website is rebuilt",
    ]);

    await userEvent.click(within(sheet).getByRole("button", { name: "Replace in 3 documents" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.url).toBe(`/api/v1/sites/1/media/${PID}/file`);
    expect(sent[0]!.init.method).toBe("PUT");
    expect(((sent[0]!.init.body as FormData).get("file") as File).name).toBe("openholm-editor-panel-v2.png");
    expect(await screen.findByText("Replaced in 3 documents · the website is rebuilt")).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: /^Replace/ })).toBeNull();
    // No Undo: it went out. The toast leads to Where used.
    expect(screen.queryByRole("button", { name: "Undo" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Where used" }));
    expect(document.activeElement?.textContent).toBe("Where used · alt text in each document");
    expect(api.count(`GET /sites/1/media/${PID}`)).toBeGreaterThan(0);
  });

  it("replace brings the new picture into the grid and the drawer without a reload", async () => {
    let current = panel;
    const replaced = { ...panel, name: "openholm-editor-panel-v2.png", height: 1000, updatedAt: "2026-11-03T09:00:00Z", version: "e5f6a7b8" };
    drawerApi({
      extra: {
        "GET /sites/1/media": () => json({ items: [current], next: "" }),
        [`GET /sites/1/media/${PID}`]: () => json(current),
      },
    });
    const inner = globalThis.fetch;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: Request | string) => {
        if (typeof input === "string") {
          current = replaced;
          return json(replaced);
        }
        return inner(input);
      }),
    );
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    await within(d).findByRole("group", { name: "Openholm: як я пишу адмінку" });
    // Every picture of the file, in the grid and in the drawer (preview and crops), carries the file's content version.
    const pictures = () => Array.from(document.querySelectorAll("img")).filter((i) => i.getAttribute("src")!.startsWith(`/api/v1/sites/1/media/${PID}/`));
    const versions = () => new Set(pictures().map((i) => i.getAttribute("src")!.split("?v=")[1]));
    expect(pictures().length).toBeGreaterThan(3);
    expect(versions()).toEqual(new Set(["a1b2c3d4"]));

    const file = new File([new Uint8Array(16)], "openholm-editor-panel-v2.png", { type: "image/png" });
    fireEvent.change(within(d).getByLabelText("Replace file"), { target: { files: [file] } });
    const sheet = await screen.findByRole("dialog", { name: "Replace openholm-editor-panel.png in 3 documents?" });
    await userEvent.click(within(sheet).getByRole("button", { name: "Replace in 3 documents" }));
    expect(await screen.findByText("Replaced in 3 documents · the website is rebuilt")).toBeTruthy();
    await waitFor(() => expect(versions()).toEqual(new Set(["e5f6a7b8"])));
    // The grid's tile and the drawer's preview both moved on.
    expect(document.querySelectorAll(`[src="/api/v1/sites/1/media/${PID}/thumb?v=e5f6a7b8"]`).length).toBeGreaterThan(3);
  });

  it("delete blocked offers hide", async () => {
    const api = drawerApi({
      extra: {
        [`DELETE /sites/1/media/${PID}`]: () => problem(409, "in_use", { uses: USES }),
        [`PATCH /sites/1/media/${PID}`]: () => json({ item: { ...panel, hidden: true }, unfilled: [] }),
      },
    });
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    await userEvent.click(within(d).getByRole("button", { name: "More actions" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Delete…" }));

    const sheet = await screen.findByRole("dialog", { name: "openholm-editor-panel.png is used in 3 documents" });
    expect(within(sheet).getByText("Deleting it would leave a broken image in each of them, so it can’t be deleted yet.")).toBeTruthy();
    const docs = within(sheet).getByRole("list", { name: "Documents" });
    expect(within(docs).getAllByRole("listitem")).toHaveLength(3);
    expect(within(docs).getByText("uk-UA, en-US · Body")).toBeTruthy();
    expect(within(docs).getByText("uk-UA · Gallery")).toBeTruthy();
    expect(within(sheet).getByText("keeps it in these 3 documents but stops anyone choosing it again.", { exact: false })).toBeTruthy();

    await userEvent.click(within(sheet).getByRole("button", { name: "Hide from pickers" }));
    await waitFor(() => expect(api.bodies[`PATCH /sites/1/media/${PID}`]).toEqual([{ updatedAt: panel.updatedAt, hidden: true }]));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: /is used in/ })).toBeNull());
    expect(await screen.findByText("Hidden from pickers · its address keeps working")).toBeTruthy();
  });

  it("delete unused undo restores", async () => {
    const unused = itemOf("jjjjjjjjjjj5", { name: "jetstream-grafana.png", uses: 0 });
    const api = drawerApi({
      items: [unused],
      uses: [],
      extra: {
        [`DELETE /sites/1/media/${unused.pid}`]: () => noContent(),
        [`POST /sites/1/media/${unused.pid}/restore`]: () => json(unused),
      },
    });
    const r = renderLibrary(`/media?file=${unused.pid}`);
    const d = await drawer("jetstream-grafana.png");
    expect(await within(d).findByText("Not used yet. When a document uses this file, its alt text appears here.")).toBeTruthy();
    await userEvent.click(within(d).getByRole("button", { name: "More actions" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Delete…" }));

    expect(await screen.findByText("Moved jetstream-grafana.png to the trash · its address stops working")).toBeTruthy();
    expect(api.count(`DELETE /sites/1/media/${unused.pid}`)).toBe(1);
    await waitFor(() => expect(search(r).get("file")).toBeNull());
    expect(screen.queryByRole("dialog", { name: /File details/ })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(api.count(`POST /sites/1/media/${unused.pid}/restore`)).toBe(1));
  });

  it("delete and replace say when the storage does not answer", async () => {
    const unused = itemOf("jjjjjjjjjjj5", { name: "jetstream-grafana.png", uses: 0 });
    drawerApi({
      items: [unused],
      uses: [],
      extra: { [`DELETE /sites/1/media/${unused.pid}`]: () => problem(503, "storage_unavailable") },
    });
    // Replace sends a multipart body by plain fetch: answered here.
    const inner = globalThis.fetch;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: Request | URL | string) => (typeof input === "string" ? problem(503, "storage_unavailable") : inner(input))),
    );
    renderLibrary(`/media?file=${unused.pid}`);
    const d = await drawer("jetstream-grafana.png");
    await userEvent.click(within(d).getByRole("button", { name: "More actions" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Delete…" }));
    const text = "The media storage does not answer. Nothing was changed; try again.";
    expect(await screen.findAllByText(text)).toHaveLength(1);
    // The file is still there.
    expect(screen.getByRole("dialog", { name: /File details/ })).toBeTruthy();

    const file = new File([new Uint8Array(16)], "v2.png", { type: "image/png" });
    fireEvent.change(within(d).getByLabelText("Replace file"), { target: { files: [file] } });
    const sheet = await screen.findByRole("dialog", { name: /Replace jetstream-grafana\.png/ });
    await userEvent.click(within(sheet).getByRole("button", { name: /^Replace/ }));
    await waitFor(() => expect(screen.getAllByText(text)).toHaveLength(2));
  });

  it("pdf drawer shows page count", async () => {
    const pdf = itemOf("ppppppppppp9", { kind: "pdf", mime: "application/pdf", name: "cv-alex-doe-2026.pdf", width: 0, height: 0, pages: 4, uses: 0 });
    drawerApi({ items: [pdf], uses: [] });
    renderLibrary(`/media?file=${pdf.pid}`);
    const d = await drawer("cv-alex-doe-2026.pdf");
    expect(within(d).getByText("Page 1 of 4")).toBeTruthy();
    const frame = () => d.querySelector("iframe")!;
    expect(frame().getAttribute("title")).toBe("cv-alex-doe-2026.pdf");
    expect(frame().getAttribute("src")).toBe(`/api/v1/sites/1/media/${pdf.pid}/raw?v=a1b2c3d4#page=1`);
    expect(within(d).getByRole("button", { name: "Previous page" }).hasAttribute("disabled")).toBe(true);
    await userEvent.click(within(d).getByRole("button", { name: "Next page" }));
    expect(within(d).getByText("Page 2 of 4")).toBeTruthy();
    expect(frame().getAttribute("src")).toBe(`/api/v1/sites/1/media/${pdf.pid}/raw?v=a1b2c3d4#page=2`);
    expect(within(d).getByText("PDFs have no crops. Readers download the file or open it in the browser.")).toBeTruthy();
    expect(within(d).getByText("PDF document")).toBeTruthy();
    expect(within(d).queryByText("Focal point")).toBeNull();
    expect(await within(d).findByRole("region", { name: "Where used · link text in each document" })).toBeTruthy();
    expect(within(d).getByText("Default link text")).toBeTruthy();
  });

  it("svg drawer shows the sanitising note", async () => {
    const svg = itemOf("sssssssssss3", { kind: "svg", mime: "image/svg+xml", name: "logo-site.svg", width: 0, height: 0, size: 6144, uses: 0 });
    drawerApi({ items: [svg], uses: [] });
    renderLibrary(`/media?file=${svg.pid}`);
    const d = await drawer("logo-site.svg");
    expect(within(d).getByText("Vector — it scales to any size, so there are no crops. Scripts inside SVG files are removed on upload.")).toBeTruthy();
    expect(within(d).getByText("SVG vector")).toBeTruthy();
    expect(within(d).getByText("Scales to any size")).toBeTruthy();
    expect(within(d).queryByText("Focal point")).toBeNull();
  });

  it("arrows move between files, Esc closes and focus goes back to the tile", async () => {
    const a = itemOf("aaaaaaaaaaa1", { name: "homelab-rack.jpg" });
    const c = itemOf("ccccccccccc3", { name: "nats-cluster.png" });
    drawerApi({ items: [a, panel, c] });
    const r = renderLibrary("/media");
    const tile = await screen.findByRole("option", { name: "openholm-editor-panel.png" });
    await userEvent.click(tile);
    const d = await drawer("openholm-editor-panel.png");
    expect(within(d).getByText("2 of 248")).toBeTruthy();
    await waitFor(() => expect(d.contains(document.activeElement)).toBe(true));
    await userEvent.keyboard("{ArrowRight}");
    expect(await drawer("nats-cluster.png")).toBeTruthy();
    expect(search(r).get("file")).toBe("ccccccccccc3");
    expect(screen.getByText("3 of 248")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Next file" }).hasAttribute("disabled")).toBe(true);
    await userEvent.keyboard("{ArrowLeft}{ArrowLeft}");
    expect(await drawer("homelab-rack.jpg")).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: /File details/ })).toBeNull());
    expect(search(r).get("file")).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("option", { name: "openholm-editor-panel.png" }));
  });

  it("read-only role copies, downloads and opens, nothing more", async () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    drawerApi();
    renderLibrary(`/media?file=${PID}`, []);
    const d = await drawer("openholm-editor-panel.png");
    // Nothing here is the viewer's to change: the file's texts and the uses' alt both say so.
    expect(within(d).getAllByText("You can view, not change")).toHaveLength(2);
    expect(within(d).queryByRole("button", { name: "Replace…" })).toBeNull();
    const download = within(d).getByRole("link", { name: "Download" });
    expect(download.getAttribute("href")).toBe(`/api/v1/sites/1/media/${PID}/raw`);
    expect(download.getAttribute("download")).toBe("openholm-editor-panel.png");

    await userEvent.click(within(d).getByRole("button", { name: "Copy URL" }));
    expect(writeText).toHaveBeenCalledWith(`https://site.test/_media/${PID}/openholm-editor-panel.png`);
    expect(await screen.findByText("Link copied")).toBeTruthy();

    await userEvent.click(within(d).getByRole("button", { name: "More actions" }));
    expect(screen.getAllByRole("menuitem").map((m) => m.textContent)).toEqual(["Open in a new tab"]);
    await userEvent.click(screen.getByRole("menuitem", { name: "Open in a new tab" }));
    expect(open).toHaveBeenCalledWith(`https://site.test/_media/${PID}/openholm-editor-panel.png`, "_blank", "noopener");

    // No focal point to move, the texts are read-only, and Where used shows the alt without inputs to change.
    expect(within(d).queryByRole("button", { name: /^Focal point/ })).toBeNull();
    const doc = await within(d).findByRole("group", { name: "Openholm: як я пишу адмінку" });
    expect((within(doc).getByRole("textbox", { name: "Alt text · en-US" }) as HTMLInputElement).readOnly).toBe(true);
    expect((within(d).getByRole("textbox", { name: "Default alt text · uk-UA" }) as HTMLInputElement).readOnly).toBe(true);
    delete (navigator as unknown as Record<string, unknown>).clipboard;
  });

  it("default alt fills empty uses and names the ones it could not reach", async () => {
    const api = drawerApi({
      extra: {
        [`PATCH /sites/1/media/${PID}`]: () =>
          json({
            item: { ...panel, text: { "en-US": { alt: "The Openholm editor panel", caption: "", credit: "" } } },
            unfilled: [{ type: "pages", entry: "e9", locale: "en-US", title: "Домашня лабораторія", reason: "changed" }],
          }),
      },
    });
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    expect(within(d).getByText("Filled into new uses and into uses that have none yet. A published page gets it at its next publish.")).toBeTruthy();
    const en = within(d).getByRole("textbox", { name: "Default alt text · en-US" });
    expect(en.getAttribute("placeholder")).toBe("Not set");
    await userEvent.type(en, "The Openholm editor panel");
    await userEvent.tab();
    await waitFor(() => expect(api.bodies[`PATCH /sites/1/media/${PID}`]).toHaveLength(1));
    expect(api.bodies[`PATCH /sites/1/media/${PID}`]![0]).toEqual({ updatedAt: panel.updatedAt, text: { "en-US": { alt: "The Openholm editor panel" } } });
    expect(await within(d).findByText("Not filled in 1 use:")).toBeTruthy();
    expect(within(d).getByText("Домашня лабораторія · en-US — the page changed meanwhile")).toBeTruthy();
    // Uses were filled: Where used is read again.
    await waitFor(() => expect(api.count(`GET /sites/1/media/${PID}/uses`)).toBeGreaterThan(1));
  });
  it("one document missing alt in both languages is one use", async () => {
    const rack = [
      useOf({ doc: "d9", entry: "r1", locale: "uk-UA", title: "Домашня лабораторія", field: "Gallery", path: "/blocks/0/data/image" }),
      useOf({ doc: "d9", entry: "r2", locale: "en-US", title: "Домашня лабораторія", field: "Gallery", path: "/blocks/2/data/image" }),
    ];
    drawerApi({ uses: rack });
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    const where = await within(d).findByRole("region", { name: "Where used · alt text in each document" });
    expect(await within(where).findByText("Missing in 1 use · uk-UA, en-US")).toBeTruthy();
  });

  it("two focal clicks within one round trip go out one after another", async () => {
    let current = panel;
    let n = 0;
    let release: () => void = () => {};
    const api = drawerApi({
      extra: {
        [`GET /sites/1/media/${PID}`]: () => json(current),
        [`PATCH /sites/1/media/${PID}`]: async (req) => {
          const b = (await req.clone().json()) as { updatedAt: string; focal: { x: number; y: number } };
          n++;
          if (n === 1) await new Promise<void>((r) => (release = r));
          if (b.updatedAt !== current.updatedAt) return problem(409, "conflict");
          current = { ...current, focal: b.focal, updatedAt: `2026-11-02T10:0${n}:00Z` };
          return json({ item: current, unfilled: [] });
        },
      },
    });
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    const image = await within(d).findByRole("img", { name: "Focal point: click the image to move it" });
    vi.spyOn(image, "getBoundingClientRect").mockReturnValue({ left: 0, top: 0, width: 400, height: 225, right: 400, bottom: 225, x: 0, y: 0, toJSON: () => ({}) });
    fireEvent.click(image, { clientX: 100, clientY: 45 });
    fireEvent.click(image, { clientX: 300, clientY: 180 });
    await waitFor(() => expect(api.bodies[`PATCH /sites/1/media/${PID}`]).toHaveLength(1));
    // The second waits for the first answer.
    await new Promise((r) => setTimeout(r, 20));
    expect(api.bodies[`PATCH /sites/1/media/${PID}`]).toHaveLength(1);
    act(() => release());
    await waitFor(() => expect(api.bodies[`PATCH /sites/1/media/${PID}`]).toHaveLength(2));
    expect(api.bodies[`PATCH /sites/1/media/${PID}`]![1]).toEqual({ updatedAt: "2026-11-02T10:01:00Z", focal: { x: 0.75, y: 0.8 } });
    await waitFor(() => expect(current.focal).toEqual({ x: 0.75, y: 0.8 }));
    expect(screen.queryByText("This file changed meanwhile — its newest version is shown")).toBeNull();
    expect(within(d).getByRole("button", { name: /^Focal point · 75% across, 80% down/ })).toBeTruthy();
  });

  it("a change of the point or the texts leaves the pictures, the video and the PDF as they are", async () => {
    const clip = itemOf("vvvvvvvvvvv1", { kind: "video", mime: "video/mp4", name: "openholm-demo.mp4", width: 0, height: 0, uses: 0, poster: "ppppppppppp1", posterVersion: "99aa88bb", version: "c0ffee01" });
    const pdf = itemOf("ppppppppppp9", { kind: "pdf", mime: "application/pdf", name: "cv.pdf", width: 0, height: 0, pages: 4, uses: 0 });
    let current = panel;
    drawerApi({
      items: [panel, clip, pdf],
      extra: {
        [`GET /sites/1/media/${PID}`]: () => json(current),
        [`PATCH /sites/1/media/${PID}`]: async (req) => {
          const b = (await req.clone().json()) as { focal: { x: number; y: number } };
          current = { ...current, focal: b.focal, updatedAt: "2026-11-02T10:00:00Z" };
          return json({ item: current, unfilled: [] });
        },
        [`PATCH /sites/1/media/${clip.pid}`]: () => json({ item: { ...clip, hidden: true, updatedAt: "2026-11-02T10:00:00Z" }, unfilled: [] }),
        [`PATCH /sites/1/media/${pdf.pid}`]: () => json({ item: { ...pdf, hidden: true, updatedAt: "2026-11-02T10:00:00Z" }, unfilled: [] }),
      },
    });
    const srcs = (d: HTMLElement) => Array.from(d.querySelectorAll("img, video, iframe")).map((e) => e.getAttribute("src")).filter((x) => x?.includes("/media/"));
    const hide = async (d: HTMLElement) => {
      await userEvent.click(within(d).getByRole("button", { name: "More actions" }));
      await userEvent.click(screen.getByRole("menuitem", { name: "Hide from pickers" }));
      await within(d).findByText(/^Saved \d\d:\d\d$/);
    };

    // The image: moving the point saves, updatedAt moves, the addresses do not.
    const r = renderLibrary(`/media?file=${PID}`);
    let d = await drawer("openholm-editor-panel.png");
    const image = await within(d).findByRole("img", { name: "Focal point: click the image to move it" });
    vi.spyOn(image, "getBoundingClientRect").mockReturnValue({ left: 0, top: 0, width: 400, height: 225, right: 400, bottom: 225, x: 0, y: 0, toJSON: () => ({}) });
    const before = srcs(d);
    expect(before.length).toBeGreaterThan(3);
    fireEvent.click(image, { clientX: 300, clientY: 45 });
    await within(d).findByText(/^Saved \d\d:\d\d$/);
    expect(current.updatedAt).toBe("2026-11-02T10:00:00Z");
    expect(srcs(d)).toEqual(before);
    expect(before.every((x) => x!.endsWith("?v=a1b2c3d4"))).toBe(true);

    // The video: the player and its poster (the poster's own version).
    await r.router.navigate(`/media?file=${clip.pid}`);
    d = await drawer("openholm-demo.mp4");
    const video = srcs(d);
    expect(video).toContain(`/api/v1/sites/1/media/${clip.pid}/raw?v=c0ffee01`);
    expect(d.querySelector("video")!.getAttribute("poster")).toBe(`/api/v1/sites/1/media/ppppppppppp1/thumb?v=99aa88bb`);
    await hide(d);
    expect(srcs(d)).toEqual(video);
    expect(d.querySelector("video")!.getAttribute("poster")).toBe(`/api/v1/sites/1/media/ppppppppppp1/thumb?v=99aa88bb`);

    // The PDF viewer.
    await r.router.navigate(`/media?file=${pdf.pid}`);
    d = await drawer("cv.pdf");
    const frame = d.querySelector("iframe")!.getAttribute("src");
    expect(frame).toBe(`/api/v1/sites/1/media/${pdf.pid}/raw?v=a1b2c3d4#page=1`);
    await hide(d);
    expect(d.querySelector("iframe")!.getAttribute("src")).toBe(frame);
  });

  it("dragging the focal point moves it live and saves once on release", async () => {
    let current = panel;
    const api = drawerApi({
      extra: {
        [`GET /sites/1/media/${PID}`]: () => json(current),
        [`PATCH /sites/1/media/${PID}`]: async (req) => {
          const b = (await req.clone().json()) as { focal: { x: number; y: number } };
          current = { ...current, focal: b.focal, updatedAt: "2026-11-02T10:00:00Z" };
          return json({ item: current, unfilled: [] });
        },
      },
    });
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    const crops = await within(d).findByRole("list", { name: "Crop previews" });
    const image = within(d).getByRole("img", { name: "Focal point: click the image to move it" });
    vi.spyOn(image, "getBoundingClientRect").mockReturnValue({ left: 0, top: 0, width: 400, height: 225, right: 400, bottom: 225, x: 0, y: 0, toJSON: () => ({}) });
    const marker = () => within(d).getByRole("button", { name: /^Focal point/ });

    // Start on the point, pull it over the image and past its edge.
    fireEvent.pointerDown(marker(), { pointerId: 1, pointerType: "mouse", button: 0, clientX: 200, clientY: 112 });
    fireEvent.pointerMove(image, { pointerId: 1, pointerType: "mouse", clientX: 100, clientY: 45 });
    expect(marker().getAttribute("aria-label")).toMatch(/^Focal point · 25% across, 20% down/);
    expect(marker().style.left).toBe("25%");
    expect(within(crops).getAllByRole("listitem")[0]!.querySelector("img")!.style.objectPosition).toBe("50% 0%");
    fireEvent.pointerMove(image, { pointerId: 1, pointerType: "mouse", clientX: 300, clientY: 90 });
    fireEvent.pointerMove(image, { pointerId: 1, pointerType: "mouse", clientX: 900, clientY: -50 });
    expect(marker().getAttribute("aria-label")).toMatch(/^Focal point · 100% across, 0% down/);
    // Nothing is saved while the point is held.
    await new Promise((r) => setTimeout(r, 20));
    expect(api.bodies[`PATCH /sites/1/media/${PID}`] ?? []).toHaveLength(0);

    fireEvent.pointerUp(image, { pointerId: 1, pointerType: "mouse", clientX: 380, clientY: 180 });
    // The click that follows a release is the same gesture: still one save.
    fireEvent.click(image, { clientX: 380, clientY: 180 });
    await waitFor(() => expect(api.bodies[`PATCH /sites/1/media/${PID}`]).toHaveLength(1));
    expect(api.bodies[`PATCH /sites/1/media/${PID}`]![0]).toEqual({ updatedAt: "2026-10-28T12:32:00Z", focal: { x: 0.95, y: 0.8 } });
    await new Promise((r) => setTimeout(r, 20));
    expect(api.bodies[`PATCH /sites/1/media/${PID}`]).toHaveLength(1);
    expect(await within(d).findByText(/^Saved \d\d:\d\d$/)).toBeTruthy();
  });

  it("a cancelled drag puts the point back without saving", async () => {
    const api = drawerApi();
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    const image = await within(d).findByRole("img", { name: "Focal point: click the image to move it" });
    vi.spyOn(image, "getBoundingClientRect").mockReturnValue({ left: 0, top: 0, width: 400, height: 225, right: 400, bottom: 225, x: 0, y: 0, toJSON: () => ({}) });
    fireEvent.pointerDown(image, { pointerId: 2, pointerType: "touch", button: 0, clientX: 40, clientY: 45 });
    fireEvent.pointerMove(image, { pointerId: 2, pointerType: "touch", clientX: 100, clientY: 45 });
    fireEvent.pointerCancel(image, { pointerId: 2, pointerType: "touch" });
    expect(within(d).getByRole("button", { name: /^Focal point · 50% across, 50% down/ })).toBeTruthy();
    await new Promise((r) => setTimeout(r, 20));
    expect(api.bodies[`PATCH /sites/1/media/${PID}`] ?? []).toHaveLength(0);
  });

  it("Escape in an alt field waits for its save and stays open when it fails", async () => {
    let answer = () => problem(409, "changed");
    drawerApi({ extra: { [`PUT /sites/1/media/${PID}/uses/alt`]: () => answer() } });
    const r = renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    const doc = await within(d).findByRole("group", { name: "Openholm: як я пишу адмінку" });
    const en = within(doc).getByRole("textbox", { name: "Alt text · en-US" });
    await userEvent.type(en, "Panel");
    await userEvent.keyboard("{Escape}");
    expect(await within(doc).findByText("This page changed —")).toBeTruthy();
    expect(search(r).get("file")).toBe(PID);
    expect(screen.getByRole("dialog", { name: "File details: openholm-editor-panel.png" })).toBeTruthy();

    // A save that lands closes the drawer once it is in.
    answer = () => json({ ...USES[3]!, alt: "Panel 2", changed: true, version: "v3e" });
    await userEvent.clear(en);
    await userEvent.type(en, "Panel 2");
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(search(r).get("file")).toBeNull());
  });

  it("an author edits the uses' alt but not the file's own texts", async () => {
    drawerApi();
    renderLibrary(`/media?file=${PID}`, ["media.upload"]);
    const d = await drawer("openholm-editor-panel.png");
    const doc = await within(d).findByRole("group", { name: "Openholm: як я пишу адмінку" });
    expect((within(doc).getByRole("textbox", { name: "Alt text · en-US" }) as HTMLInputElement).readOnly).toBe(false);
    expect((within(d).getByRole("textbox", { name: "Default alt text · uk-UA" }) as HTMLInputElement).readOnly).toBe(true);
    expect(within(d).getAllByText("You can view, not change")).toHaveLength(1);
    expect(within(d).getByRole("region", { name: "Default alt text" }).textContent).toContain("You can view, not change");
  });

  it("poster frame: frames on demand, a pick sends that frame", async () => {
    vi.mocked(capturePoster).mockClear();
    const clip = itemOf("vvvvvvvvvvv1", { kind: "video", mime: "video/mp4", name: "openholm-demo.mp4", width: 0, height: 0, uses: 0, createdBy: 7 });
    drawerApi({ items: [clip], uses: [] });
    const posted: { url: string; body: unknown }[] = [];
    const inner = globalThis.fetch;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: Request | string, init?: RequestInit) => {
        if (typeof input !== "string") return inner(input);
        posted.push({ url: input, body: init!.body });
        return json({ ...clip, poster: "ppppppppppp1" });
      }),
    );
    renderLibrary(`/media?file=${clip.pid}`);
    const d = await drawer("openholm-demo.mp4");
    const video = d.querySelector("video")!;
    for (const [k, v] of Object.entries({ duration: 120, videoWidth: 1920, videoHeight: 1080 })) Object.defineProperty(video, k, { configurable: true, value: v });
    fireEvent.loadedMetadata(video);
    expect(within(d).getByText("1920 × 1080 · 02:00")).toBeTruthy();
    // Nothing is captured until asked.
    expect(capturePoster).not.toHaveBeenCalled();
    await userEvent.click(within(d).getByRole("button", { name: "Choose a poster frame" }));
    const frames = await within(d).findByRole("list", { name: "Frames to use as the poster" });
    await waitFor(() => expect(within(frames).getAllByRole("button")).toHaveLength(5));
    expect(vi.mocked(capturePoster).mock.calls.map((c) => c[1])).toEqual([12, 36, 60, 84, 108]);
    expect(vi.mocked(capturePoster).mock.calls[0]![0]).toBe(`/api/v1/sites/1/media/${clip.pid}/raw?v=a1b2c3d4`);

    await userEvent.click(within(frames).getByRole("button", { name: "Use the frame at 00:12 as the poster" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.url).toBe(`/api/v1/sites/1/media/${clip.pid}/poster`);
    expect(((posted[0]!.body as FormData).get("file") as File).type).toBe("image/png");
    expect(await within(d).findByText("00:12")).toBeTruthy();
    expect(within(frames).getByRole("button", { name: "Use the frame at 00:12 as the poster" }).getAttribute("aria-pressed")).toBe("true");
    expect(within(d).getByText(/^Saved \d\d:\d\d$/)).toBeTruthy();
  });

  it("replace names a taller image and shows a refused kind", async () => {
    // The browser reads the new picture's size.
    class TallImage {
      onload: (() => void) | null = null;
      naturalWidth = 1600;
      naturalHeight = 1000;
      set src(_: string) {
        setTimeout(() => this.onload?.());
      }
    }
    vi.stubGlobal("Image", TallImage);
    drawerApi();
    const inner = globalThis.fetch;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: Request | string) => (typeof input === "string" ? problem(422, "kind_mismatch") : inner(input))),
    );
    renderLibrary(`/media?file=${PID}`);
    const d = await drawer("openholm-editor-panel.png");
    await within(d).findByRole("group", { name: "Openholm: як я пишу адмінку" });
    const file = new File([new Uint8Array(16)], "openholm-editor-panel-v2.png", { type: "image/png" });
    fireEvent.change(within(d).getByLabelText("Replace file"), { target: { files: [file] } });
    const sheet = await screen.findByRole("dialog", { name: "Replace openholm-editor-panel.png in 3 documents?" });
    expect(await within(sheet).findByText("taller")).toBeTruthy();
    expect(within(sheet).getByText("1600 × 1000 · 16 B", { exact: false })).toBeTruthy();
    expect(within(sheet).getByText("The new image is taller, so crops follow the focal point. Check the alt text still describes it.")).toBeTruthy();

    await userEvent.click(within(sheet).getByRole("button", { name: "Replace in 3 documents" }));
    expect(await within(d).findByText("openholm-editor-panel-v2.png can’t be uploaded")).toBeTruthy();
    expect(within(d).getByText("Use JPG, PNG, WebP")).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: /^Replace/ })).toBeNull();
  });
});
