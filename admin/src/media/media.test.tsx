import { QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { createRef, useState } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createQueryClient } from "../app/queryClient";
import type { Editor } from "@tiptap/core";
import { Canvas } from "../content/canvas/Canvas";
import { useMediaDrop } from "../content/canvas/mediaDrop";
import type { CanvasHandle } from "../content/canvas/Canvas";
import type { BlockDef } from "../content/draft";
import { SchemaForm } from "../forms/SchemaForm";
import { json, mockApi, problem } from "../test/mockApi";
import { paragraphSchema } from "../test/schemas";
import type { MediaItem } from "./api";
import { MEDIA_DRAG } from "./drag";
import { MediaDrawer } from "./MediaDrawer";
import { Picker } from "./Picker";
import { MediaScopeContext } from "./scope";
import { UploadQueue } from "./UploadQueue";
import { resetUploads, uploadQueue } from "./useUpload";

// ---- Fakes ----

// XMLHttpRequest as the uploads use it: the test answers each request.
class FakeXHR {
  static all: FakeXHR[] = [];
  status = 0;
  response: unknown = null;
  responseType = "";
  withCredentials = false;
  url = "";
  headers: Record<string, string> = {};
  body: FormData | null = null;
  aborted = false;
  upload: { onprogress: ((e: { lengthComputable: boolean; loaded: number; total: number }) => void) | null } = { onprogress: null };
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onabort: (() => void) | null = null;
  open(_method: string, url: string) {
    this.url = url;
  }
  setRequestHeader(k: string, v: string) {
    this.headers[k] = v;
  }
  send(body: FormData) {
    this.body = body;
    FakeXHR.all.push(this);
  }
  abort() {
    this.aborted = true;
    this.onabort?.();
  }
  progress(loaded: number, total: number) {
    act(() => this.upload.onprogress?.({ lengthComputable: true, loaded, total }));
  }
  answer(status: number, body: unknown) {
    this.status = status;
    this.response = body;
    act(() => this.onload?.());
  }
  fail() {
    this.status = -1;
    act(() => this.onerror?.());
  }
}

const open = () => FakeXHR.all.filter((x) => x.status === 0 && !x.aborted);

function itemOf(pid: string, over: Partial<MediaItem> = {}): MediaItem {
  return {
    pid,
    kind: "image",
    mime: "image/png",
    name: `${pid}.png`,
    url: `/_media/${pid}/${pid}.png`,
    size: 412 * 1024,
    width: 1600,
    height: 900,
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
    createdBy: 0,
    createdByName: "",
    createdAt: "2026-11-18T10:00:00Z",
    updatedAt: "2026-11-18T10:00:00Z",
    version: "a1b2c3d4",
    ...over,
  };
}

const png = (name: string, size = 2048) => new File([new Uint8Array(size)], name, { type: "image/png" });

const scope = { site: 1, siteName: "site.test", locale: "uk", canUpload: true, doc: { title: "Домашня лабораторія", type: "Project" } };

function wrap(ui: ReactNode, own: Partial<typeof scope> = {}) {
  const client = createQueryClient();
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <MediaScopeContext value={{ ...scope, ...own }}>{ui}</MediaScopeContext>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  resetUploads();
  FakeXHR.all = [];
  vi.stubGlobal("XMLHttpRequest", FakeXHR);
  URL.createObjectURL = vi.fn(() => "blob:local");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// ---- The upload queue ----

describe("upload queue", () => {
  it("upload queue runs three at a time", async () => {
    wrap(<UploadQueue />);
    act(() => {
      const mb = 1887437;
      uploadQueue().add(1, [png("a.png", mb), png("b.png", mb), png("c.png", mb), png("d.png", mb), png("e.png", mb)]);
    });
    expect(open()).toHaveLength(3);
    expect(FakeXHR.all.map((x) => x.url)).toEqual(["/api/v1/sites/1/media", "/api/v1/sites/1/media", "/api/v1/sites/1/media"]);
    expect(FakeXHR.all[0]!.headers["X-Openholm"]).toBe("1");
    const dock = screen.getByRole("region", { name: "Uploads" });
    expect(within(dock).getByText("Uploading 5 files · 0 done")).toBeTruthy();
    expect(within(dock).getAllByText("Waiting · 1.8 MB")).toHaveLength(2);

    FakeXHR.all[0]!.progress(1153434, 1887437);
    expect(within(dock).getByText("61% · 1.1 of 1.8 MB")).toBeTruthy();
    FakeXHR.all[0]!.answer(201, itemOf("aaaaaaaaaaa1"));
    await waitFor(() => expect(open()).toHaveLength(3));
    expect(FakeXHR.all).toHaveLength(4);
    expect(within(dock).getByText("Uploading 5 files · 1 done")).toBeTruthy();

    // A lost connection says where it stopped and offers Retry, which queues it again.
    FakeXHR.all[1]!.progress(40, 100);
    FakeXHR.all[1]!.fail();
    expect(await within(dock).findByText("Connection lost at 40%")).toBeTruthy();
    await waitFor(() => expect(open()).toHaveLength(3));
    expect(FakeXHR.all).toHaveLength(5);
    // Retry queues it again: it starts when a place is free.
    await userEvent.click(within(dock).getByRole("button", { name: "Retry" }));
    expect(FakeXHR.all).toHaveLength(5);
    FakeXHR.all[2]!.answer(201, itemOf("aaaaaaaaaaa3"));
    await waitFor(() => expect(FakeXHR.all).toHaveLength(6));
    expect(FakeXHR.all[5]!.body?.get("file")).toHaveProperty("name", "b.png");
    expect(open()).toHaveLength(3);
  });

  it("duplicate offers use existing", async () => {
    wrap(<UploadQueue />);
    const done = vi.fn();
    act(() => {
      uploadQueue().add(1, [png("IMG_4512.jpg")], { onDone: done });
    });
    const existing = itemOf("aaaaaaaaaaa1", { name: "homelab-rack.jpg", createdAt: "2026-10-30T18:12:00Z" });
    FakeXHR.all[0]!.answer(409, { status: 409, code: "duplicate", existing });
    const dock = screen.getByRole("region", { name: "Uploads" });
    expect(await within(dock).findByText("Already in the library")).toBeTruthy();
    expect(within(dock).getByText(/as homelab-rack\.jpg, uploaded 2026-10-30/)).toBeTruthy();
    expect(done).not.toHaveBeenCalled();

    await userEvent.click(within(dock).getByRole("button", { name: "Use existing" }));
    expect(done).toHaveBeenCalledWith(existing);
    expect(FakeXHR.all).toHaveLength(1);
  });

  it("upload copy sends the file again as a copy", async () => {
    wrap(<UploadQueue />);
    const done = vi.fn();
    act(() => {
      uploadQueue().add(1, [png("again.png")], { onDone: done });
    });
    FakeXHR.all[0]!.answer(409, { status: 409, code: "duplicate", existing: itemOf("aaaaaaaaaaa1") });
    await userEvent.click(await screen.findByRole("button", { name: "Upload copy" }));
    expect(FakeXHR.all).toHaveLength(2);
    expect(FakeXHR.all[0]!.body?.get("copy")).toBeNull();
    expect(FakeXHR.all[1]!.body?.get("copy")).toBe("true");
    FakeXHR.all[1]!.answer(201, itemOf("bbbbbbbbbbb2"));
    await waitFor(() => expect(done).toHaveBeenCalledWith(expect.objectContaining({ pid: "bbbbbbbbbbb2" })));
  });

  it("a refusal of the core says why, without Retry", async () => {
    wrap(<UploadQueue />);
    act(() => {
      uploadQueue().add(1, [png("brief.png")]);
    });
    FakeXHR.all[0]!.answer(422, { status: 422, code: "unsupported" });
    expect(await screen.findByText("Use JPG, PNG, WebP, GIF, SVG, PDF and MP4")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("a turned WebP over the re-encode cap says its own limit", async () => {
    wrap(<UploadQueue />);
    act(() => {
      uploadQueue().add(1, [png("tall.webp")]);
    });
    FakeXHR.all[0]!.answer(422, { status: 422, code: "turn_too_large" });
    expect(await screen.findByText("A WebP image that needs turning upright can be at most 3 megapixels")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("a storage that does not answer says so, with Retry", async () => {
    wrap(<UploadQueue />);
    act(() => {
      uploadQueue().add(1, [png("brief.png")]);
    });
    FakeXHR.all[0]!.answer(503, { status: 503, code: "storage_unavailable" });
    expect(await screen.findByText("The media storage does not answer. Nothing was changed; try again.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("a 413 of the core shows in its row", async () => {
    wrap(<UploadQueue />);
    act(() => {
      uploadQueue().add(1, [png("huge.png")]);
    });
    FakeXHR.all[0]!.answer(413, { status: 413, code: "too_large" });
    const dock = screen.getByRole("region", { name: "Uploads" });
    const row = (await within(dock).findByText("The limit is 32 MB per file")).closest("li")!;
    expect(within(row).getByText("huge.png")).toBeTruthy();
    expect(within(row).queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("Cancel stops an upload and frees its place", async () => {
    wrap(<UploadQueue />);
    act(() => {
      uploadQueue().add(1, [png("a.png"), png("b.png"), png("c.png"), png("d.png")]);
    });
    const dock = screen.getByRole("region", { name: "Uploads" });
    // The waiting one goes without a request; a running one is aborted and the waiting next starts.
    await userEvent.click(within(within(dock).getByText("d.png").closest("li")!).getByRole("button", { name: "Cancel upload" }));
    expect(within(dock).queryByText("d.png")).toBeNull();
    expect(FakeXHR.all).toHaveLength(3);
    act(() => {
      uploadQueue().add(1, [png("e.png")]);
    });
    await userEvent.click(within(within(dock).getByText("a.png").closest("li")!).getByRole("button", { name: "Cancel upload" }));
    expect(FakeXHR.all[0]!.aborted).toBe(true);
    expect(within(dock).queryByText("a.png")).toBeNull();
    await waitFor(() => expect(FakeXHR.all).toHaveLength(4));
    expect(FakeXHR.all[3]!.body?.get("file")).toHaveProperty("name", "e.png");
  });

  it("poster captured from a local video", async () => {
    // jsdom has no media pipeline: the video reports its size and seeks at once; the canvas draws nothing.
    const seeks: number[] = [];
    const proto = HTMLVideoElement.prototype as unknown as Record<string, unknown>;
    Object.defineProperty(proto, "src", {
      configurable: true,
      set(this: HTMLVideoElement, v: string) {
        this.setAttribute("src", v);
        setTimeout(() => this.onloadedmetadata?.(new Event("loadedmetadata")));
      },
      get(this: HTMLVideoElement) {
        return this.getAttribute("src") ?? "";
      },
    });
    Object.defineProperty(proto, "duration", { configurable: true, get: () => 42 });
    Object.defineProperty(proto, "videoWidth", { configurable: true, get: () => 320 });
    Object.defineProperty(proto, "videoHeight", { configurable: true, get: () => 180 });
    Object.defineProperty(proto, "currentTime", {
      configurable: true,
      set(this: HTMLVideoElement, v: number) {
        seeks.push(v);
        setTimeout(() => this.onseeked?.(new Event("seeked")));
      },
      get: () => 0,
    });
    const drawImage = vi.fn();
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({ drawImage } as unknown as RenderingContext);
    vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(function (cb: BlobCallback) {
      cb(new Blob(["frame"], { type: "image/png" }));
    });
    const posted: { url: string; body: unknown }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init: RequestInit) => {
        posted.push({ url, body: init.body });
        return json(itemOf("vvvvvvvvvvv1", { kind: "video", poster: "ppppppppppp1" }));
      }),
    );
    try {
      wrap(<UploadQueue />);
      const clip = new File([new Uint8Array(64)], "demo.mp4", { type: "video/mp4" });
      act(() => {
        uploadQueue().add(1, [clip]);
      });
      FakeXHR.all[0]!.answer(201, itemOf("vvvvvvvvvvv1", { kind: "video", mime: "video/mp4", name: "demo.mp4" }));

      await waitFor(() => expect(posted).toHaveLength(1));
      expect(posted[0]!.url).toBe("/api/v1/sites/1/media/vvvvvvvvvvv1/poster");
      const form = posted[0]!.body as FormData;
      expect((form.get("file") as File).type).toBe("image/png");
      // The local file, one second in.
      expect(URL.createObjectURL).toHaveBeenCalledWith(clip);
      expect(seeks).toEqual([1]);
      expect(drawImage).toHaveBeenCalledWith(expect.any(HTMLVideoElement), 0, 0, 320, 180);
    } finally {
      for (const k of ["src", "duration", "videoWidth", "videoHeight", "currentTime"]) delete proto[k];
    }
  });
});

// ---- The media field ----

const mediaField = {
  type: "object",
  "x-openholm-widget": "media",
  "x-openholm-media": { types: ["image"], pair: true },
  additionalProperties: false,
  required: ["id"],
  properties: {
    id: { type: "string", pattern: "^[0-9a-f]{12}$" },
    alt: { type: "string", maxLength: 300 },
    dark: { type: "object", required: ["id"], properties: { id: { type: "string" } } },
  },
};
const coverForm = { type: "object", properties: { cover: { ...mediaField, title: "Cover image" } } };

function Form({ initial, onChange = () => {}, readOnly }: { initial: unknown; onChange?: (v: unknown) => void; readOnly?: boolean }) {
  const [value, setValue] = useState(initial);
  return (
    <SchemaForm
      schema={coverForm}
      value={value}
      readOnly={readOnly}
      onChange={(v) => {
        setValue(v);
        onChange(v);
      }}
    />
  );
}

describe("media field", () => {
  it("media field shows missing alt for the entry language", async () => {
    mockApi({ "GET /sites/1/media/aaaaaaaaaaa1": () => json(itemOf("aaaaaaaaaaa1", { name: "quick-cart-hero.png", text: { en: { alt: "Hero", caption: "", credit: "" } } })) });
    const onChange = vi.fn();
    wrap(<Form initial={{ cover: { id: "aaaaaaaaaaa1", alt: "" } }} onChange={onChange} />);
    expect(await screen.findByText("quick-cart-hero.png")).toBeTruthy();
    expect(screen.getByText("1600 × 900 · 412 KB")).toBeTruthy();
    expect(screen.getByText("Alt: uk —")).toBeTruthy();
    expect(screen.getByText("Alt missing in uk")).toBeTruthy();

    const alt = screen.getByLabelText("Alt text · uk");
    expect(alt.getAttribute("data-pointer")).toBe("/cover/alt");
    await userEvent.type(alt, "Кошик");
    expect(onChange).toHaveBeenLastCalledWith({ cover: { id: "aaaaaaaaaaa1", alt: "Кошик" } });
    expect(screen.queryByText("Alt missing in uk")).toBeNull();
    expect(screen.getByText("Alt: uk ✓")).toBeTruthy();
    // The pair's second slot.
    expect(screen.getByText("Dark version")).toBeTruthy();
  });

  it("picking a file fills its default alt in the entry's language", async () => {
    const hero = itemOf("aaaaaaaaaaa1", { name: "hero.png", text: { uk: { alt: "Вітрина", caption: "", credit: "" }, en: { alt: "Shop", caption: "", credit: "" } } });
    mockApi({
      "GET /sites/1/media": () => json({ items: [hero], next: "" }),
      "GET /sites/1/media/aaaaaaaaaaa1": () => json(hero),
    });
    const onChange = vi.fn();
    wrap(<Form initial={{}} onChange={onChange} />);
    await userEvent.click(screen.getByRole("button", { name: "Drop an image or choose from Media" }));
    const dialog = await screen.findByRole("dialog", { name: "Choose an image" });
    await userEvent.click(await within(dialog).findByRole("button", { name: /hero\.png/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Add image" }));
    expect(onChange).toHaveBeenLastCalledWith({ cover: { id: "aaaaaaaaaaa1", alt: "Вітрина" } });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(await screen.findByText("hero.png")).toBeTruthy();
  });

  it("is read-only without the right to upload", async () => {
    mockApi({ "GET /sites/1/media/aaaaaaaaaaa1": () => json(itemOf("aaaaaaaaaaa1", { name: "cover-hello.jpg" })) });
    wrap(<Form initial={{ cover: { id: "aaaaaaaaaaa1", alt: "Hi" } }} />, { canUpload: false });
    expect(await screen.findByText("cover-hello.jpg")).toBeTruthy();
    // The file's card and the empty dark slot.
    expect(screen.getAllByText("You can view, not change")).toHaveLength(2);
    expect(screen.queryByRole("button", { name: /file actions/ })).toBeNull();
    expect((screen.getByLabelText("Alt text · uk") as HTMLInputElement).disabled).toBe(true);
  });

  it("shows a deleted file with Replace and Remove", async () => {
    mockApi({ "GET /sites/1/media/aaaaaaaaaaa1": () => json(itemOf("aaaaaaaaaaa1", { trashed: true })) });
    const onChange = vi.fn();
    wrap(<Form initial={{ cover: { id: "aaaaaaaaaaa1", alt: "x" } }} onChange={onChange} />);
    expect(await screen.findByText("File deleted")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Cover image: file actions" }));
    expect(screen.getByRole("menuitem", { name: "Replace…" })).toBeTruthy();
    await userEvent.click(screen.getByRole("menuitem", { name: "Remove from field" }));
    expect(onChange).toHaveBeenLastCalledWith({});
  });

  it("opens its file in Media in a new tab, from both menu items", async () => {
    mockApi({ "GET /sites/1/media/aaaaaaaaaaa1": () => json(itemOf("aaaaaaaaaaa1", { name: "hero.png" })) });
    const opened = vi.spyOn(window, "open").mockImplementation(() => null);
    wrap(<Form initial={{ cover: { id: "aaaaaaaaaaa1", alt: "Hi" } }} />);
    expect(await screen.findByText("hero.png")).toBeTruthy();
    for (const name of ["Crop and focal point", "Open in Media"]) {
      await userEvent.click(screen.getByRole("button", { name: "Cover image: file actions" }));
      const entry = screen.getByRole("menuitem", { name });
      expect(entry.getAttribute("aria-disabled")).not.toBe("true");
      expect((entry as HTMLButtonElement).disabled).toBeFalsy();
      await userEvent.click(entry);
      expect(opened).toHaveBeenLastCalledWith("/media?site=1&file=aaaaaaaaaaa1", "_blank", "noopener");
    }
    expect(opened).toHaveBeenCalledTimes(2);
  });

  it("an upload outlives the field that started it", async () => {
    const onChange = vi.fn();
    const { unmount } = wrap(
      <>
        <Form initial={{}} onChange={onChange} />
        <UploadQueue />
      </>,
    );
    const target = screen.getByRole("button", { name: "Drop an image or choose from Media" });
    const file = png("new-cover.jpg", 4096);
    fireEvent.dragOver(target, { dataTransfer: { types: ["Files"], files: [file], dropEffect: "none" } });
    fireEvent.drop(target, { dataTransfer: { types: ["Files"], files: [file], getData: () => "" } });
    expect(FakeXHR.all).toHaveLength(1);
    FakeXHR.all[0]!.progress(38, 100);
    expect(screen.getByText("38% · you can keep editing")).toBeTruthy();
    unmount();
    FakeXHR.all[0]!.answer(201, itemOf("aaaaaaaaaaa1"));
    await waitFor(() => expect(uploadQueue().snapshot()[0]?.state).toBe("done"));
    expect(onChange).not.toHaveBeenCalled();
  });

  it("refuses a file of a kind the field does not take, before sending it", async () => {
    wrap(<Form initial={{}} />);
    const target = screen.getByRole("button", { name: "Drop an image or choose from Media" });
    const pdf = new File([new Uint8Array(8)], "brief.pdf", { type: "application/pdf" });
    fireEvent.drop(target, { dataTransfer: filesDrag([pdf]) });
    const alert = screen.getByRole("alert");
    expect(within(alert).getByText("brief.pdf can’t be uploaded")).toBeTruthy();
    expect(within(alert).getByText("Use JPG, PNG, WebP")).toBeTruthy();
    expect(FakeXHR.all).toHaveLength(0);
  });

  it("takes a file dragged from the media drawer", async () => {
    mockApi({ "GET /sites/1/media/aaaaaaaaaaa7": () => json(itemOf("aaaaaaaaaaa7", { name: "minipc-trio.jpg" })) });
    const onChange = vi.fn();
    wrap(<Form initial={{}} onChange={onChange} />);
    const target = screen.getByRole("button", { name: "Drop an image or choose from Media" });
    const drag = dragOf([{ pid: "aaaaaaaaaaa7", kind: "image", name: "minipc-trio.jpg", alt: "Три міні-ПК" }]);
    fireEvent.dragOver(target, { dataTransfer: drag });
    fireEvent.drop(target, { dataTransfer: drag });
    expect(onChange).toHaveBeenLastCalledWith({ cover: { id: "aaaaaaaaaaa7", alt: "Три міні-ПК" } });
    expect(await screen.findByText("minipc-trio.jpg")).toBeTruthy();
    // The menu sets "Remove from field" apart.
    await userEvent.click(screen.getByRole("button", { name: "Cover image: file actions" }));
    const menu = screen.getByRole("menu");
    expect(within(menu).getByRole("separator").nextElementSibling?.textContent).toBe("Remove from field");
  });

  it("asks for alt text in the entry's language before publishing does", async () => {
    mockApi({ "GET /sites/1/media/aaaaaaaaaaa1": () => json(itemOf("aaaaaaaaaaa1")) });
    wrap(<Form initial={{ cover: { id: "aaaaaaaaaaa1", alt: "" } }} />);
    expect(await screen.findByText("Alt text uk needed to publish")).toBeTruthy();
  });

  it("refuses a file over 32 MB before sending it", async () => {
    wrap(<Form initial={{}} />);
    const target = screen.getByRole("button", { name: "Drop an image or choose from Media" });
    const big = png("demo-full.png", 1);
    Object.defineProperty(big, "size", { value: 214 * 1024 * 1024 });
    fireEvent.drop(target, { dataTransfer: { types: ["Files"], files: [big], getData: () => "" } });
    const alert = screen.getByRole("alert");
    expect(within(alert).getByText("demo-full.png is 214 MB")).toBeTruthy();
    expect(within(alert).getByText("The limit is 32 MB per file")).toBeTruthy();
    expect(FakeXHR.all).toHaveLength(0);
  });
});

// ---- The picker ----

describe("picker", () => {
  const files = [
    itemOf("aaaaaaaaaaa1", { name: "homelab-rack.jpg", text: { uk: { alt: "Стійка", caption: "", credit: "" }, en: { alt: "Rack", caption: "", credit: "" } } }),
    itemOf("aaaaaaaaaaa2", { name: "openholm-editor-panel.png", uses: 0 }),
    itemOf("aaaaaaaaaaa3", { name: "nats-cluster.png" }),
  ];

  it("picker keeps click order", async () => {
    mockApi({ "GET /sites/1/media": () => json({ items: files, next: "" }) });
    const onPick = vi.fn();
    wrap(<Picker open multiple types={["image"]} title="Choose images for Gallery" inGallery={["aaaaaaaaaaa1"]} onClose={() => {}} onPick={onPick} />);
    const dialog = screen.getByRole("dialog", { name: "Choose images for Gallery" });
    expect(within(dialog).getByText("Домашня лабораторія · Project · pick several, they’re added in this order")).toBeTruthy();
    expect(within(dialog).getAllByRole("tab").map((tab) => tab.textContent)).toEqual(["Library", "Upload", "Recent", "From URL"]);
    const tile = async (name: RegExp) => within(dialog).findByRole("button", { name });
    expect(within(await tile(/homelab-rack/)).getByText("In this gallery")).toBeTruthy();
    expect(within(await tile(/homelab-rack/)).getByText("Alt · uk, en")).toBeTruthy();
    expect(within(await tile(/openholm-editor-panel/)).getByText("No alt · uk")).toBeTruthy();
    expect(within(await tile(/openholm-editor-panel/)).getByText("Not used")).toBeTruthy();

    await userEvent.click(await tile(/nats-cluster/));
    await userEvent.click(await tile(/homelab-rack/));
    await userEvent.click(await tile(/openholm-editor-panel/));
    expect((await tile(/nats-cluster/)).getAttribute("aria-pressed")).toBe("true");
    expect(within(dialog).getByText("3 selected · 1 already in the gallery")).toBeTruthy();
    expect(within(await tile(/nats-cluster/)).getByText("Selected · 3 of 3")).toBeTruthy();
    // Unpicking renumbers the rest.
    await userEvent.click(await tile(/homelab-rack/));
    expect(within(await tile(/openholm-editor-panel/)).getByText("2")).toBeTruthy();
    // Space picks (keyboard), and the order follows.
    (await tile(/homelab-rack/)).focus();
    await userEvent.keyboard(" ");
    expect(within(await tile(/homelab-rack/)).getByText("3")).toBeTruthy();

    await userEvent.click(within(dialog).getByRole("button", { name: "Add 3 images" }));
    expect(onPick).toHaveBeenCalledWith([files[2], files[1], files[0]]);
  });

  it("Enter on a tile adds it with what is picked", async () => {
    mockApi({ "GET /sites/1/media": () => json({ items: files, next: "" }) });
    const onPick = vi.fn();
    wrap(<Picker open multiple types={["image"]} title="Choose images for Gallery" onClose={() => {}} onPick={onPick} />);
    const dialog = screen.getByRole("dialog");
    await userEvent.click(await within(dialog).findByRole("button", { name: /nats-cluster/ }));
    within(dialog).getByRole("button", { name: /homelab-rack/ }).focus();
    await userEvent.keyboard("{Enter}");
    expect(onPick).toHaveBeenCalledWith([files[2], files[0]]);
  });

  it("from url shows server refusal at the field", async () => {
    const api = mockApi({ "POST /sites/1/media/from-url": () => problem(422, "url_refused", { errors: [{ location: "/url", message: "no" }] }) });
    const onPick = vi.fn();
    wrap(<Picker open multiple types={["image"]} title="Choose images for Gallery" onClose={() => {}} onPick={onPick} />);
    const dialog = screen.getByRole("dialog");
    await userEvent.click(within(dialog).getByRole("tab", { name: "From URL" }));
    const input = within(dialog).getByLabelText("Image address");
    await userEvent.type(input, "https://10.0.0.1/x.png");
    expect(within(dialog).getByText("Check you may use it — the credit is filled with 10.0.0.1")).toBeTruthy();
    expect(within(dialog).getByText("1 file from the web")).toBeTruthy();
    await userEvent.click(within(dialog).getByRole("button", { name: "Copy into library and add" }));
    expect(await within(dialog).findByRole("alert")).toHaveProperty("textContent", "Use an https address of a file on the public internet");
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(api.bodies["POST /sites/1/media/from-url"]).toEqual([{ url: "https://10.0.0.1/x.png" }]);
    expect(onPick).not.toHaveBeenCalled();
  });

  it("from url adds the copied file", async () => {
    const copied = itemOf("ccccccccccc1", { name: "jetstream-overview.png" });
    mockApi({ "POST /sites/1/media/from-url": () => json(copied, 201) });
    const onPick = vi.fn();
    wrap(<Picker open multiple={false} types={["image"]} title="Choose an image" onClose={() => {}} onPick={onPick} />);
    await userEvent.click(screen.getByRole("tab", { name: "From URL" }));
    await userEvent.type(screen.getByLabelText("Image address"), "https://nats.io/img/jetstream-overview.png{Enter}");
    await waitFor(() => expect(onPick).toHaveBeenCalledWith([copied]));
  });

  it("the upload tab says where dragged files go", async () => {
    mockApi({ "GET /sites/1/media": () => json({ items: [], next: "" }) });
    wrap(<Picker open multiple types={["image"]} title="Choose images for Gallery" onClose={() => {}} onPick={() => {}} />);
    await userEvent.click(screen.getByRole("tab", { name: "Upload" }));
    const area = screen.getByText("Drop images here").parentElement!;
    fireEvent.dragOver(area, { dataTransfer: filesDrag([png("a.png"), png("b.png"), png("c.png")]) });
    expect(screen.getByText("Release to upload 3 files")).toBeTruthy();
    expect(screen.getByText("They go to Media · site.test")).toBeTruthy();
    // Onto a child of the area: still over it (jsdom has no DragEvent; a mouse event carries relatedTarget).
    const leave = (to: Element | null) => act(() => void area.dispatchEvent(new MouseEvent("dragleave", { bubbles: true, relatedTarget: to })));
    leave(area.querySelector("button"));
    expect(screen.getByText("Release to upload 3 files")).toBeTruthy();
    leave(document.body);
    expect(screen.getByText("Drop images here")).toBeTruthy();
  });

  it("the upload dock steps aside while a dialog is open", async () => {
    mockApi({ "GET /sites/1/media": () => json({ items: [], next: "" }) });
    function Both() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>
            reopen
          </button>
          <Picker open={open} multiple types={["image"]} title="Choose images for Gallery" onClose={() => setOpen(false)} onPick={() => {}} />
          <UploadQueue />
        </>
      );
    }
    wrap(<Both />);
    const dialog = screen.getByRole("dialog");
    await userEvent.click(within(dialog).getByRole("tab", { name: "Upload" }));
    const input = dialog.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, [png("rack-front.jpg")]);
    expect(within(dialog).getByText("rack-front.jpg")).toBeTruthy();
    // The picker's Upload tab shows the row: the dock would only cover its footer (final review admin I1).
    expect(screen.queryByRole("region", { name: "Uploads" })).toBeNull();
    await userEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("region", { name: "Uploads" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "reopen" }));
    expect(screen.queryByRole("region", { name: "Uploads" })).toBeNull();
  });

  it("an upload in the picker is picked when it is in", async () => {
    mockApi({ "GET /sites/1/media": () => json({ items: [], next: "" }) });
    const onPick = vi.fn();
    wrap(<Picker open multiple types={["image"]} title="Choose images for Gallery" onClose={() => {}} onPick={onPick} />);
    const dialog = screen.getByRole("dialog");
    await userEvent.click(within(dialog).getByRole("tab", { name: "Upload" }));
    expect(within(dialog).getByText("Drop images here")).toBeTruthy();
    const input = dialog.querySelector('input[type="file"]') as HTMLInputElement;
    await userEvent.upload(input, [png("rack-front.jpg"), png("ups-build-03.jpg")]);
    expect(within(dialog).getByText("0 selected, 2 still uploading")).toBeTruthy();
    FakeXHR.all[1]!.answer(201, itemOf("ddddddddddd2", { name: "ups-build-03.jpg" }));
    expect(await within(dialog).findByText("Uploaded · selected as 1")).toBeTruthy();
    expect(within(dialog).getByText("1 selected, 1 still uploading")).toBeTruthy();
    await userEvent.click(within(dialog).getByRole("button", { name: "Add 1 image" }));
    expect(onPick).toHaveBeenCalledWith([expect.objectContaining({ pid: "ddddddddddd2" })]);
  });
});

// ---- The canvas and the drawer ----

const imageField = { ...mediaField, "x-openholm-media": { types: ["image", "svg", "gif"], pair: true } };
const galleryItem = { ...mediaField, "x-openholm-media": { types: ["image"], pair: false } };
const defs: Record<string, BlockDef> = {
  paragraph: { label: "Paragraph", schema: paragraphSchema },
  image: { label: "Image", schema: { type: "object", required: ["image"], properties: { image: imageField, caption: { type: "string" } } } },
  gallery: { label: "Gallery", schema: { type: "object", required: ["items"], properties: { items: { type: "array", minItems: 1, maxItems: 50, items: galleryItem } } } },
};

const dragOf = (files: { pid: string; kind: string; name: string; alt: string }[]) => ({
  types: [MEDIA_DRAG, "text/plain", ...new Set(files.map((f) => `application/x-openholm-kind-${f.kind}`))],
  files: [],
  getData: (k: string) => (k === MEDIA_DRAG ? JSON.stringify(files) : ""),
  dropEffect: "none",
});
const filesDrag = (files: File[]) => ({ types: ["Files"], files, items: files.map(() => ({ kind: "file" })), getData: () => "", dropEffect: "none" });

describe("canvas drops", () => {
  const two = [
    { pid: "aaaaaaaaaaa1", kind: "image", name: "minipc-trio.jpg", alt: "Три міні-ПК" },
    { pid: "aaaaaaaaaaa2", kind: "image", name: "ups-build.jpg", alt: "" },
  ];

  function renderCanvas() {
    mockApi({
      "GET /sites/1/media/aaaaaaaaaaa1": () => json(itemOf("aaaaaaaaaaa1", { name: "minipc-trio.jpg" })),
      "GET /sites/1/media/aaaaaaaaaaa2": () => json(itemOf("aaaaaaaaaaa2", { name: "ups-build.jpg" })),
    });
    const onChange = vi.fn();
    const ref = createRef<CanvasHandle>();
    wrap(<Canvas ref={ref} initial={[{ id: "p00000001", type: "paragraph", data: { spans: [{ text: "Перший вузол" }] } }]} defs={defs} errors={{}} readOnly={false} onChange={onChange} />);
    const box = screen.getByRole("textbox", { name: "Page content" });
    return { box, onChange, ref };
  }

  it("drop two images asks for a gallery", async () => {
    const { box, onChange } = renderCanvas();
    fireEvent.dragOver(box.firstElementChild!, { dataTransfer: dragOf(two) });
    expect(screen.getByText("Drop to add an image block here")).toBeTruthy();
    fireEvent.drop(box.firstElementChild!, { dataTransfer: dragOf(two) });
    expect(screen.queryByText("Drop to add an image block here")).toBeNull();
    const blocks = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(blocks.map((b) => b.type)).toEqual(["paragraph", "image", "image"]);
    expect(blocks[1]!.data).toEqual({ image: { id: "aaaaaaaaaaa1", alt: "Три міні-ПК" } });

    const ask = screen.getByRole("group", { name: "2 images dropped next to each other. Make them one gallery?" });
    await userEvent.click(within(ask).getByRole("button", { name: "Make a gallery" }));
    const merged = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(merged.map((b) => b.type)).toEqual(["paragraph", "gallery"]);
    expect(merged[1]!.data).toEqual({ items: [{ id: "aaaaaaaaaaa1", alt: "Три міні-ПК" }, { id: "aaaaaaaaaaa2", alt: "" }] });
    expect(screen.queryByRole("group", { name: /Make them one gallery/ })).toBeNull();
  });

  it("keeps the images separate when asked", async () => {
    const { box, onChange } = renderCanvas();
    fireEvent.drop(box.firstElementChild!, { dataTransfer: dragOf(two) });
    await userEvent.click(screen.getByRole("button", { name: "Keep separate" }));
    expect((onChange.mock.lastCall![0] as { type: string }[]).map((b) => b.type)).toEqual(["paragraph", "image", "image"]);
    expect(screen.queryByRole("group", { name: /Make them one gallery/ })).toBeNull();
  });

  it("one image asks nothing; a closed card names its file", async () => {
    const { box, onChange } = renderCanvas();
    fireEvent.drop(box.firstElementChild!, { dataTransfer: dragOf(two.slice(0, 1)) });
    expect((onChange.mock.lastCall![0] as { type: string }[]).map((b) => b.type)).toEqual(["paragraph", "image"]);
    expect(screen.queryByRole("group", { name: /Make them one gallery/ })).toBeNull();
    expect(await screen.findByText("minipc-trio.jpg · alt ✓")).toBeTruthy();
  });

  it("files from the computer get their blocks at once, refusals are named, the prompt waits for every upload", async () => {
    const { box, onChange } = renderCanvas();
    const big = png("huge.png", 1);
    Object.defineProperty(big, "size", { value: 40 * 1024 * 1024 });
    const pdf = new File([new Uint8Array(8)], "brief.pdf", { type: "application/pdf" });
    const files = [png("rack-front.png", 1992294), png("ups.png", 2048), png("door.png", 2048), big, pdf];
    fireEvent.dragOver(box.firstElementChild!, { dataTransfer: filesDrag(files) });
    expect(screen.getByText("Drop to add an image block here")).toBeTruthy();
    fireEvent.drop(box.firstElementChild!, { dataTransfer: filesDrag(files) });

    // Three blocks now, three uploads; the two refused files are named.
    expect((onChange.mock.lastCall![0] as { type: string }[]).map((b) => b.type)).toEqual(["paragraph", "image", "image", "image"]);
    expect(FakeXHR.all).toHaveLength(3);
    const alert = screen.getByRole("alert");
    expect(within(alert).getByText("huge.png is 40 MB")).toBeTruthy();
    expect(within(alert).getByText("brief.pdf can’t be uploaded")).toBeTruthy();
    FakeXHR.all[0]!.progress(1468006, 1992294);
    expect(await screen.findByText("74% · 1.4 of 1.9 MB")).toBeTruthy();

    // One in, one lost, one still going: no prompt yet.
    FakeXHR.all[0]!.answer(201, itemOf("aaaaaaaaaaa1", { name: "rack-front.png" }));
    FakeXHR.all[1]!.fail();
    expect(await screen.findByText("Connection lost at 0%")).toBeTruthy();
    expect(screen.queryByRole("group", { name: /Make them one gallery/ })).toBeNull();
    expect(await screen.findByText("Alt text uk needed to publish")).toBeTruthy();
    FakeXHR.all[2]!.answer(201, itemOf("aaaaaaaaaaa2", { name: "door.png" }));
    // Settled: the two that got their file are offered as a gallery, the failed one waits with Retry / Remove.
    const ask = await screen.findByRole("group", { name: "2 images dropped next to each other. Make them one gallery?" });
    const failed = screen.getByText("Connection lost at 0%").closest("div")!.parentElement!;
    expect(within(failed).getByRole("button", { name: "Retry" })).toBeTruthy();
    await userEvent.click(within(failed).getByRole("button", { name: "Remove" }));
    expect((onChange.mock.lastCall![0] as { type: string }[]).map((b) => b.type)).toEqual(["paragraph", "image", "image"]);
    await userEvent.click(within(ask).getByRole("button", { name: "Make a gallery" }));
    const merged = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(merged.map((b) => b.type)).toEqual(["paragraph", "gallery"]);
    expect(merged[1]!.data).toEqual({ items: [{ id: "aaaaaaaaaaa1", alt: "" }, { id: "aaaaaaaaaaa2", alt: "" }] });
  });

  it("an upload landing is no undo step, and a file of another kind than announced leaves no block", async () => {
    const { box, onChange } = renderCanvas();
    const editor = (box as HTMLElement & { editor: Editor }).editor;
    fireEvent.drop(box.firstElementChild!, { dataTransfer: filesDrag([png("rack.png"), png("clip.png")]) });
    FakeXHR.all[0]!.answer(201, itemOf("aaaaaaaaaaa1", { name: "rack.png" }));
    // The core found a video in the second: refused at the drop point, its empty block gone.
    FakeXHR.all[1]!.answer(201, itemOf("vvvvvvvvvvv1", { name: "clip.png", kind: "video" }));
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("clip.png can’t be uploaded")).toBeTruthy();
    expect(within(alert).getByText("Use JPG, PNG, WebP, SVG, GIF")).toBeTruthy();
    const blocks = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(blocks.map((b) => b.type)).toEqual(["paragraph", "image"]);
    expect(blocks[1]!.data).toEqual({ image: { id: "aaaaaaaaaaa1", alt: "" } });
    // Undo takes back the drop, never the file that came in.
    act(() => {
      editor.commands.undo();
    });
    expect((onChange.mock.lastCall![0] as { type: string }[]).map((b) => b.type)).toEqual(["paragraph"]);
  });

  it("a drawer PDF over the text gets no drop line", () => {
    const { box } = renderCanvas();
    fireEvent.dragOver(box.firstElementChild!, { dataTransfer: dragOf([{ pid: "aaaaaaaaaaa9", kind: "pdf", name: "cv.pdf", alt: "" }]) });
    expect(screen.queryByText("Drop to add an image block here")).toBeNull();
  });

  it("the drawer lists files and Enter puts them in at the caret", async () => {
    const listed = [itemOf("aaaaaaaaaaa1", { name: "minipc-trio.jpg", text: { uk: { alt: "Три міні-ПК", caption: "", credit: "" } } })];
    const { onChange, ref } = renderCanvas();
    mockApi({
      "GET /sites/1/media": () => json({ items: listed, next: "" }),
      "GET /sites/1/media/aaaaaaaaaaa1": () => json(listed[0]),
    });
    wrap(<MediaDrawer onClose={() => {}} onInsert={(f) => ref.current?.insertMedia(f)} />);
    const drawer = screen.getByRole("complementary", { name: "Media" });
    expect(within(drawer).getByText("Drag into the text or onto an image field.")).toBeTruthy();
    expect(within(drawer).getByRole("button", { name: "Images" }).getAttribute("aria-pressed")).toBe("true");
    const tile = await within(drawer).findByRole("button", { name: /minipc-trio/ });
    tile.focus();
    await userEvent.keyboard("{Enter}");
    const blocks = onChange.mock.lastCall![0] as { type: string; data: unknown }[];
    expect(blocks.map((b) => b.type)).toEqual(["paragraph", "image"]);
    expect(blocks[1]!.data).toEqual({ image: { id: "aaaaaaaaaaa1", alt: "Три міні-ПК" } });
  });
});

describe("canvas context stays put", () => {
  it("pendingOf keeps its identity, and other uploads do not render the canvas", () => {
    let renders = 0;
    const client = createQueryClient();
    const { result, rerender } = renderHook(
      () => {
        renders++;
        return useMediaDrop(null, defs, false, () => {});
      },
      {
        wrapper: ({ children }) => (
          <QueryClientProvider client={client}>
            <MediaScopeContext value={scope}>{children}</MediaScopeContext>
          </QueryClientProvider>
        ),
      },
    );
    const first = result.current.pendingOf;
    // A render for another reason (typing) keeps it.
    rerender();
    expect(result.current.pendingOf).toBe(first);
    // A cover's upload and its progress are none of the canvas's business.
    const before = renders;
    act(() => {
      uploadQueue().add(1, [png("cover.png")]);
    });
    FakeXHR.all[0]!.progress(10, 100);
    FakeXHR.all[0]!.progress(60, 100);
    expect(renders).toBe(before);
    expect(result.current.pendingOf).toBe(first);
  });
});

// ---- The gallery field ----

describe("gallery field", () => {
  const galleryForm = defs["gallery"]!.schema as Record<string, unknown>;

  it("lists the errors of the images whose alt text is not shown", () => {
    mockApi({});
    const value = { items: [{ id: "aaaaaaaaaaa1", alt: "" }, { id: "aaaaaaaaaaa2", alt: "" }, { id: "aaaaaaaaaaa3", alt: "x" }] };
    const errors = { "/items/0/alt": "Alt text uk needed to publish", "/items/1/alt": "Alt text uk needed to publish", "/items/2/id": "File deleted" };
    wrap(<SchemaForm schema={galleryForm} value={value} errors={errors} onChange={() => {}} />);
    // The first is picked: its alt row shows its error; the others are listed.
    expect(screen.getByLabelText("Alt text · image 1 · uk").getAttribute("aria-invalid")).toBe("true");
    expect(screen.getByText("Image 2: Alt text uk needed to publish")).toBeTruthy();
    expect(screen.getByText("Image 3: File deleted")).toBeTruthy();
    expect(screen.queryByText("Image 1: Alt text uk needed to publish")).toBeNull();
    // Focusing another image shows its alt text instead.
    act(() => screen.getByRole("button", { name: /^Image 2:/ }).focus());
    expect(screen.getByLabelText("Alt text · image 2 · uk").getAttribute("aria-invalid")).toBe("true");
    expect(screen.getByText("Image 1: Alt text uk needed to publish")).toBeTruthy();
  });

  it("counts images without alt and adds from the picker in order", async () => {
    const files = [itemOf("aaaaaaaaaaa3", { name: "c.png" }), itemOf("aaaaaaaaaaa4", { name: "d.png", text: { uk: { alt: "Д", caption: "", credit: "" } } })];
    mockApi({
      "GET /sites/1/media": () => json({ items: files, next: "" }),
      "GET /sites/1/media/aaaaaaaaaaa1": () => json(itemOf("aaaaaaaaaaa1")),
      "GET /sites/1/media/aaaaaaaaaaa2": () => json(itemOf("aaaaaaaaaaa2")),
      "GET /sites/1/media/aaaaaaaaaaa3": () => json(files[0]),
      "GET /sites/1/media/aaaaaaaaaaa4": () => json(files[1]),
    });
    const onChange = vi.fn();
    function G() {
      const [v, setV] = useState<unknown>({ items: [{ id: "aaaaaaaaaaa1", alt: "Раз" }, { id: "aaaaaaaaaaa2", alt: "" }] });
      return (
        <SchemaForm
          schema={galleryForm}
          value={v}
          onChange={(n) => {
            setV(n);
            onChange(n);
          }}
        />
      );
    }
    wrap(<G />);
    expect(screen.getByText("2 images · drag to reorder")).toBeTruthy();
    expect(screen.getByText("1 without alt")).toBeTruthy();
    expect(screen.getByText("Alt ✓ uk")).toBeTruthy();
    expect(screen.getByText("▲ No alt in uk")).toBeTruthy();
    // "Go to" the second image's alt: its thumbnail carries the pointer while the first is picked.
    expect(screen.getByRole("button", { name: /^Image 2:/ }).getAttribute("data-pointer")).toBe("/items/1/alt");
    expect(screen.getByRole("button", { name: /^Image 1:/ }).getAttribute("data-pointer")).toBeNull();

    // Alt+Right moves the first image after the second.
    screen.getByRole("button", { name: /^Image 1:/ }).focus();
    await userEvent.keyboard("{Alt>}{ArrowRight}{/Alt}");
    expect(onChange).toHaveBeenLastCalledWith({ items: [{ id: "aaaaaaaaaaa2", alt: "" }, { id: "aaaaaaaaaaa1", alt: "Раз" }] });

    await userEvent.click(screen.getByRole("button", { name: "Drop more or choose" }));
    const dialog = await screen.findByRole("dialog", { name: "Choose images for Items" });
    expect(within(dialog).getByText("0 selected · 2 already in the gallery")).toBeTruthy();
    await userEvent.click(await within(dialog).findByRole("button", { name: /d\.png/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: /c\.png/ }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Add 2 images" }));
    expect(onChange).toHaveBeenLastCalledWith({
      items: [
        { id: "aaaaaaaaaaa2", alt: "" },
        { id: "aaaaaaaaaaa1", alt: "Раз" },
        { id: "aaaaaaaaaaa4", alt: "Д" },
        { id: "aaaaaaaaaaa3", alt: "" },
      ],
    });
  });
});

// ---- Links to files (L4) ----

describe("file links", () => {
  it("link popover picks a file", async () => {
    const files = [
      itemOf("aaaaaaaaaaa1", { name: "rack.jpg" }),
      itemOf("bbbbbbbbbbb1", { kind: "pdf", mime: "application/pdf", name: "cv-2026.pdf", width: 0, height: 0 }),
    ];
    const asked: string[] = [];
    mockApi({
      "GET /sites/1/media": (req) => {
        asked.push(new URL(req.url).searchParams.getAll("kind").join(","));
        return json({ items: files, next: "" });
      },
    });
    const onChange = vi.fn();
    wrap(<Canvas initial={[{ id: "p00000001", type: "paragraph", data: { spans: [{ text: "My CV here" }] } }]} defs={defs} errors={{}} readOnly={false} onChange={onChange} />);
    const box = screen.getByRole("textbox", { name: "Page content" });
    const editor = (box as HTMLElement & { editor: Editor }).editor;
    act(() => {
      editor.commands.setTextSelection({ from: 4, to: 6 });
    });
    // Next to the link and the link to a page.
    const bar = screen.getByRole("toolbar", { name: "Text formatting" });
    expect(within(bar).getAllByRole("button").map((b) => b.getAttribute("aria-label"))).toEqual(["Bold", "Italic", "Code", "Link", "Link to a page", "Link to a file"]);
    await userEvent.click(within(bar).getByRole("button", { name: "Link to a file" }));

    // The picker offers files of every kind, not only images.
    const dialog = screen.getByRole("dialog", { name: "Link to a file" });
    await userEvent.click(await within(dialog).findByRole("button", { name: /cv-2026\.pdf/ }));
    expect(asked.at(-1)).toBe("image,gif,svg,pdf,video");
    expect(within(dialog).queryByRole("button", { name: "Remove link" })).toBeNull();
    await userEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(screen.queryByRole("dialog", { name: "Link to a file" })).toBeNull();
    const spans = () => ((onChange.mock.lastCall![0] as { data: { spans: unknown } }[])[0]!.data.spans);
    expect(spans()).toEqual([{ text: "My " }, { text: "CV", mediaref: { id: "bbbbbbbbbbb1" } }, { text: " here" }]);
    expect(box.querySelector('[data-mediaref-id="bbbbbbbbbbb1"]')?.textContent).toBe("CV");

    // Reopened on the link: Remove link takes it away.
    act(() => {
      editor.commands.setTextSelection({ from: 4, to: 6 });
    });
    await userEvent.click(within(screen.getByRole("toolbar", { name: "Text formatting" })).getByRole("button", { name: "Link to a file", pressed: true }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "Link to a file" })).getByRole("button", { name: "Remove link" }));
    expect(spans()).toEqual([{ text: "My CV here" }]);
  });
});

// ---- The light/dark pair ----

describe("dark version slot", () => {
  it("shows on hero and image blocks, whose media field is a pair", async () => {
    mockApi({
      "GET /sites/1/media/aaaaaaaaaaa1": () => json(itemOf("aaaaaaaaaaa1", { name: "chart-light.png" })),
      "GET /sites/1/media/aaaaaaaaaaa2": () => json(itemOf("aaaaaaaaaaa2", { name: "chart-dark.png" })),
    });
    // The hero's image field as the blocks module declares it (media.Field with Pair).
    const heroDefs: Record<string, BlockDef> = {
      ...defs,
      hero: { label: "Hero", schema: { type: "object", required: ["title"], properties: { title: { type: "string" }, image: { ...mediaField, title: "Image" } } } },
    };
    const ref = createRef<CanvasHandle>();
    const pair = { id: "aaaaaaaaaaa1", alt: "Chart", dark: { id: "aaaaaaaaaaa2" } };
    wrap(
      <Canvas
        ref={ref}
        initial={[
          { id: "e00000001", type: "hero", data: { title: "Hi", image: pair } },
          { id: "i00000001", type: "image", data: { image: pair } },
        ]}
        defs={heroDefs}
        errors={{}}
        readOnly={false}
        onChange={() => {}}
      />,
    );
    act(() => {
      ref.current!.select("e00000001");
    });
    expect(await screen.findAllByText("Dark version")).toHaveLength(1);
    act(() => {
      ref.current!.select("i00000001");
    });
    expect(await screen.findAllByText("Dark version")).toHaveLength(2);
    expect(await screen.findAllByText("chart-dark.png")).toHaveLength(2);
  });
});
