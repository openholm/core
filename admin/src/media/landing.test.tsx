import type { Editor } from "@tiptap/core";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { docToBlocks } from "../content/canvas/convert";
import { FakeXHR, mediaItem, photo } from "../test/fakeXhr";
import { entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp } from "../test/renderApp";
import { resetUploads } from "./useUpload";

const ONE = "/sites/1/collections/pages/entries/e1";
const media = { type: "object", title: "Photo", "x-openholm-widget": "media", "x-openholm-media": { types: ["image"], pair: false }, required: ["id"], properties: { id: { type: "string" }, alt: { type: "string" } } };
const pictureSchema = { type: "object", required: ["photo"], properties: { photo: media, caption: { type: "string", title: "Caption" } } };
const listSchema = { type: "object", properties: { rows: { type: "array", title: "Rows", items: { type: "object", properties: { name: { type: "string", title: "Name" }, photo: media } } } } };
const albumsSchema = { type: "object", properties: { rows: { type: "array", title: "Albums", items: { type: "object", properties: { name: { type: "string", title: "Name" }, images: { type: "array", title: "Images", "x-openholm-widget": "mediaList", items: media } } } } } };
const gallerySchema = { type: "object", properties: { images: { type: "array", title: "Images", "x-openholm-widget": "mediaList", items: media } } };

const p = { id: "a000000001", type: "paragraph", data: { spans: [{ text: "Hello" }] } };
const picture = { id: "b000000001", type: "picture", data: { photo: { id: "old", alt: "Old alt" } } };
const team = { id: "c000000001", type: "team", data: { rows: [{ name: "Ann", photo: { id: "ann", alt: "Ann" } }, { name: "Bob", photo: { id: "bob", alt: "Bob" } }] } };
const gallery = { id: "d000000001", type: "gallery", data: { images: [{ id: "one", alt: "One" }, { id: "two", alt: "Two" }] } };

function serve(blocks: unknown[], entry: Record<string, unknown> = {}) {
  let version = 1;
  const m = manifestOf(1);
  Object.assign(m.collections.pages.blocks, {
    picture: { label: "Picture", schema: pictureSchema, group: "media" },
    team: { label: "Team", schema: listSchema },
    albums: { label: "Albums", schema: albumsSchema },
    gallery: { label: "Gallery", schema: gallerySchema, group: "media" },
  });
  m.permissions.push("media.upload");
  const saved = async (req: Request) => json(entryOf({ ...entry, ...((await req.clone().json()) as object), version: `v${++version}` }));
  const files = Object.fromEntries(["old", "ann", "bob", "one", "two", "new", "lib"].map((id) => [`GET /sites/1/media/${id}`, () => json(mediaItem(id))]));
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(m),
    "GET /sites/1/collections/pages/entries": () => json([entryOf(entry)]),
    "GET /sites/1/media": () => json({ items: [mediaItem("lib")], next: "" }),
    [`GET ${ONE}`]: () => json(entryOf({ blocks, ...entry })),
    [`PATCH ${ONE}`]: saved,
    [`PUT ${ONE}`]: saved,
    [`POST ${ONE}/publish`]: () => json(entryOf({ blocks, status: "published" })),
    ...files,
  });
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  resetUploads();
  FakeXHR.all = [];
  vi.stubGlobal("XMLHttpRequest", FakeXHR);
  URL.createObjectURL = vi.fn(() => "blob:local");
  URL.revokeObjectURL = vi.fn();
  setPhone(true);
});
afterEach(() => vi.unstubAllGlobals());

const text = () => screen.getByRole("textbox", { name: "Page content" }) as HTMLElement & { editor: Editor };
const dataOf = (id: string) => (docToBlocks(text().editor.getJSON()) as { id: string; data: Record<string, unknown> }[]).find((b) => b.id === id)!.data;
const user = userEvent.setup();
const xhr = () => FakeXHR.all.at(-1)!;

async function openBlock(label: string) {
  renderApp("/c/pages/e1");
  await screen.findByRole("textbox", { name: "Page content" });
  await user.click(within(text()).getByText(label, { selector: "span" }));
  return screen.findByRole("dialog", { name: label });
}
async function choose(file = photo()) {
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')!;
  await user.upload(input, file);
}
async function replacePhoto(scope: HTMLElement, n = 0) {
  await user.click((await within(scope).findAllByRole("button", { name: "Replace…" }))[n]!);
  await screen.findByRole("button", { name: "Upload from phone" });
  await choose();
}
const back = async () => {
  await user.click(screen.getByRole("button", { name: "Back" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
};

describe("a photo from the phone", () => {
  it("closes the picker, shows its progress, and lands in the field by itself", async () => {
    serve([p, picture]);
    const block = await openBlock("Picture");
    await replacePhoto(block);
    expect(screen.queryByRole("button", { name: "Upload from phone" })).toBeNull();
    await xhr().progress(38, 100);
    expect(within(block).getByText(/38%/)).toBeTruthy();
    expect(dataOf(picture.id)["photo"]).toEqual({ id: "old", alt: "Old alt" });
    await xhr().answer(201, mediaItem("new"));
    expect(dataOf(picture.id)["photo"]).toEqual({ id: "new", alt: "Alt of new" });
  });

  it("lands after the block was left; the card tells the progress meanwhile", async () => {
    const api = serve([p, picture]);
    await replacePhoto(await openBlock("Picture"));
    await back();
    await xhr().progress(50, 100);
    expect(text().textContent).toContain("50%");
    await xhr().answer(201, mediaItem("new"));
    expect(dataOf(picture.id)["photo"]).toEqual({ id: "new", alt: "Alt of new" });
    await waitFor(() => expect(JSON.stringify(api.bodies)).toContain('"new"'), { timeout: 3000 });
  });

  it("lands in a card that was moved in Blocks meanwhile, and stays in Media when the card was deleted", async () => {
    serve([p, picture]);
    await replacePhoto(await openBlock("Picture"));
    await back();
    await user.click(screen.getByRole("button", { name: "Blocks" }));
    const list = await screen.findByRole("dialog", { name: "Blocks" });
    await user.click(within(list).getByRole("button", { name: "Move Picture up" }));
    await xhr().answer(201, mediaItem("new"));
    expect(dataOf(picture.id)["photo"]).toEqual({ id: "new", alt: "Alt of new" });
    await back();
    await user.click(within(text()).getByText("Picture", { selector: "span" }));
    await replacePhoto(await screen.findByRole("dialog", { name: "Picture" }));
    await back();
    await user.click(screen.getByRole("button", { name: "Blocks" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Blocks" })).getByRole("button", { name: "Actions for Picture" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    await xhr().answer(201, mediaItem("two"));
    expect(text().textContent).toBe("Hello");
    expect(await screen.findByText(/is in Media/)).toBeTruthy();
  });

  it("a duplicate uses the file already there, without a question", async () => {
    serve([p, picture]);
    await replacePhoto(await openBlock("Picture"));
    await xhr().answer(409, { status: 409, code: "duplicate", existing: mediaItem("lib") });
    await waitFor(() => expect(dataOf(picture.id)["photo"]).toEqual({ id: "lib", alt: "Alt of lib" }));
  });

  it("a list item moved while uploading takes its photo along", async () => {
    serve([p, team]);
    const block = await openBlock("Team");
    await replacePhoto(block, 0);
    await user.click(within(block).getByRole("button", { name: "Move Rows, item 1 down" }));
    await xhr().answer(201, mediaItem("new"));
    expect(dataOf(team.id)["rows"]).toEqual([
      { name: "Bob", photo: { id: "bob", alt: "Bob" } },
      { name: "Ann", photo: { id: "new", alt: "Alt of new" } },
    ]);
  });

  it("an item moved after its screen was left and opened again takes its photo along", async () => {
    serve([p, { ...team, data: { rows: [{ name: "Ann" }, { name: "Bob" }] } }]);
    const block = await openBlock("Team");
    await user.click(within(block).getAllByRole("button", { name: "Choose an image" })[0]!);
    await screen.findByRole("button", { name: "Upload from phone" });
    await choose();
    await back();
    await user.click(within(text()).getByText("Team", { selector: "span" }));
    const again = await screen.findByRole("dialog", { name: "Team" });
    await user.click(await within(again).findByRole("button", { name: "Move Rows, item 1 down" }));
    await xhr().answer(201, mediaItem("new"));
    expect(dataOf(team.id)["rows"]).toEqual([{ name: "Bob" }, { name: "Ann", photo: { id: "new", alt: "Alt of new" } }]);
  });

  it("landing in a list item leaves the person in the field they type in", async () => {
    serve([p, team]);
    const block = await openBlock("Team");
    await replacePhoto(block, 0);
    const name = within(block).getAllByDisplayValue("Ann")[0]!;
    await user.type(name, "x");
    await xhr().answer(201, mediaItem("new"));
    expect(document.activeElement).toBe(within(block).getByDisplayValue("Annx"));
    await user.keyboard("y");
    expect(dataOf(team.id)["rows"]).toEqual([{ name: "Annxy", photo: { id: "new", alt: "Alt of new" } }, { name: "Bob", photo: { id: "bob", alt: "Bob" } }]);
  });

  it("the item was deleted, and another added: nothing else changes, the toast says it is in Media", async () => {
    serve([p, { ...team, data: { rows: [{ name: "Ann" }, { name: "Bob" }] } }]);
    const block = await openBlock("Team");
    await user.click(within(block).getAllByRole("button", { name: "Choose an image" })[0]!);
    await screen.findByRole("button", { name: "Upload from phone" });
    await choose();
    await user.click(within(block).getByRole("button", { name: "Delete Rows, item 1" }));
    await user.click(within(screen.getByRole("dialog", { name: "Delete Rows, item 1?" })).getByRole("button", { name: "Delete" }));
    await user.click(within(block).getByRole("button", { name: "Add item" }));
    await xhr().answer(201, mediaItem("new"));
    expect(JSON.stringify(dataOf(team.id))).not.toContain("new");
    expect(await screen.findByText(/new\.jpg is in Media, the field was changed meanwhile/)).toBeTruthy();
  });

  it("another item added meanwhile does not hold the photo back", async () => {
    serve([p, team]);
    const block = await openBlock("Team");
    await replacePhoto(block, 1);
    await user.click(within(block).getByRole("button", { name: "Add item" }));
    await xhr().answer(201, mediaItem("new"));
    expect((dataOf(team.id)["rows"] as { photo?: unknown }[]).map((r) => r.photo)).toEqual([{ id: "ann", alt: "Ann" }, { id: "new", alt: "Alt of new" }, undefined]);
  });

  it("the field got another photo meanwhile: that one stays", async () => {
    serve([p, picture]);
    const block = await openBlock("Picture");
    await replacePhoto(block);
    const first = xhr();
    await user.click(within(block).getAllByRole("button", { name: "Replace…" })[0]!);
    await user.click(await screen.findByRole("button", { name: /lib\.jpg/ }));
    expect(dataOf(picture.id)["photo"]).toEqual({ id: "lib", alt: "Alt of lib" });
    await first.answer(201, mediaItem("new"));
    expect(dataOf(picture.id)["photo"]).toEqual({ id: "lib", alt: "Alt of lib" });
    expect(await screen.findByText(/new\.jpg is in Media/)).toBeTruthy();
  });

  it("the document was left: the toast says it is in Media", async () => {
    serve([p, picture]);
    await replacePhoto(await openBlock("Picture"));
    await back();
    await user.click(screen.getByRole("link", { name: "Back" }));
    await screen.findByRole("list", { name: "Pages" });
    await xhr().answer(201, mediaItem("new"));
    expect(await screen.findByText(/new\.jpg is in Media/)).toBeTruthy();
  });

  it("a failed upload keeps the old photo and offers Retry; Publish waits only while it uploads", async () => {
    const api = serve([p, picture]);
    const block = await openBlock("Picture");
    await replacePhoto(block);
    await back();
    await user.click(screen.getByRole("button", { name: "Publish" }));
    expect(await screen.findByText("A photo is still uploading. Publish when it is in.")).toBeTruthy();
    expect(api.count(`POST ${ONE}/publish`)).toBe(0);
    await xhr().fail();
    expect(dataOf(picture.id)["photo"]).toEqual({ id: "old", alt: "Old alt" });
    await user.click(within(text()).getByText("Picture", { selector: "span" }));
    const again = await screen.findByRole("dialog", { name: "Picture" });
    await user.click(await within(again).findByRole("button", { name: "Retry" }));
    expect(FakeXHR.all).toHaveLength(2);
    await xhr().answer(201, mediaItem("new"));
    expect(dataOf(picture.id)["photo"]).toEqual({ id: "new", alt: "Alt of new" });
    await back();
    await user.click(screen.getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(api.count(`POST ${ONE}/publish`)).toBe(1));
  });

  it("lands as one undo step", async () => {
    serve([p, picture]);
    await replacePhoto(await openBlock("Picture"));
    await xhr().answer(201, mediaItem("new"));
    act(() => void text().editor.commands.undo());
    expect(dataOf(picture.id)["photo"]).toEqual({ id: "old", alt: "Old alt" });
  });
});

describe("a photo of a live document", () => {
  const live = { status: "published", changed: false, live: { slug: "about" }, publishedVersion: 1, lastPublishedAt: "2026-11-01T10:00:00Z" };

  it("with nothing else to publish, a tap on Publish says the photo is on its way", async () => {
    const api = serve([p, picture], live);
    await replacePhoto(await openBlock("Picture"));
    await back();
    const publish = screen.getByRole("button", { name: "Publish" }) as HTMLButtonElement;
    expect(publish.disabled).toBe(false);
    await user.click(publish);
    expect(await screen.findByText("A photo is still uploading. Publish when it is in.")).toBeTruthy();
    expect(api.count(`POST ${ONE}/publish`)).toBe(0);
  });

  it("the note asked for by a failed schedule waits for the photo too", async () => {
    const failed = { action: "publish", at: "2026-11-02T09:00:00Z", error: "Gone", errors: [] };
    const api = serve([p, picture], { ...live, schedule: { publishAt: null, unpublishAt: null, failed } });
    await replacePhoto(await openBlock("Picture"));
    await back();
    await user.click(await screen.findByRole("button", { name: "Review and publish…" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Publish this page" })).getByRole("button", { name: "Publish now" }));
    expect(await screen.findByText("A photo is still uploading. Publish when it is in.")).toBeTruthy();
    expect(api.count(`POST ${ONE}/publish`)).toBe(0);
  });

  it("a photo of the page details that did not upload is told, though they are closed", async () => {
    serve([p], live);
    renderApp("/c/pages/e1");
    await screen.findByRole("textbox", { name: "Page content" });
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Page details and SEO" }));
    const details = await screen.findByRole("dialog", { name: "Page details" });
    await user.click(within(details).getByText("SEO"));
    await user.click(await within(details).findByText("More: social text and image, canonical"));
    await user.click((await within(details).findAllByRole("button", { name: "Choose an image" })).at(-1)!);
    await screen.findByRole("button", { name: "Upload from phone" });
    await choose();
    await back();
    await xhr().fail();
    expect(await screen.findByText("IMG_1.jpg did not upload. Open Page details to try again.")).toBeTruthy();
  });
});

describe("a gallery on a phone", () => {
  it("one inside a list item keeps its new images when the item is moved, and loses them when it is deleted", async () => {
    const albums = { id: "f000000001", type: "albums", data: { rows: [{ name: "Ann", images: [] }, { name: "Bob", images: [] }] } };
    serve([p, albums]);
    const block = await openBlock("Albums");
    const add = async (n: number) => {
      await user.click(within(block).getAllByRole("button", { name: "Add images" })[n]!);
      await screen.findByRole("button", { name: "Upload from phone" });
      await choose(photo(`IMG_${n}.jpg`));
    };
    await add(0);
    await user.click(within(block).getByRole("button", { name: "Move Albums, item 1 down" }));
    await xhr().answer(201, mediaItem("new"));
    expect(dataOf(albums.id)["rows"]).toEqual([{ name: "Bob", images: [] }, { name: "Ann", images: [{ id: "new", alt: "Alt of new" }] }]);
    await add(0);
    await user.click(within(block).getByRole("button", { name: "Delete Albums, item 1" }));
    await user.click(within(screen.getByRole("dialog", { name: "Delete Albums, item 1?" })).getByRole("button", { name: "Delete" }));
    await user.click(within(block).getByRole("button", { name: "Add item" }));
    await xhr().answer(201, mediaItem("lib"));
    expect(JSON.stringify(dataOf(albums.id))).not.toContain("lib");
    expect(await screen.findByText(/lib\.jpg is in Media, the field was changed meanwhile/)).toBeTruthy();
  });

  it("does not speak of dragging", async () => {
    serve([p, gallery]);
    const block = await openBlock("Gallery");
    expect(within(block).getByText("2 images")).toBeTruthy();
    expect(text().textContent).toContain("2 images");
    expect(document.body.textContent).not.toContain("drag to reorder");
  });

  it("an image is replaced in its place; a new one joins the end", async () => {
    serve([p, gallery]);
    const block = await openBlock("Gallery");
    await user.click(within(block).getByRole("button", { name: /^Image 1/ }));
    await user.click(await within(block).findByRole("button", { name: "Replace one.jpg" }));
    await screen.findByRole("button", { name: "Upload from phone" });
    await choose();
    await xhr().answer(201, mediaItem("new"));
    expect(dataOf(gallery.id)["images"]).toEqual([{ id: "new", alt: "Alt of new" }, { id: "two", alt: "Two" }]);
    await user.click(within(block).getByRole("button", { name: "Add images" }));
    await screen.findByRole("button", { name: "Upload from phone" });
    await choose(photo("IMG_2.jpg"));
    await xhr().answer(201, mediaItem("lib"));
    expect((dataOf(gallery.id)["images"] as { id: string }[]).map((i) => i.id)).toEqual(["new", "two", "lib"]);
  });

  it("removing an image asks first; the buttons move it", async () => {
    serve([p, gallery]);
    const block = await openBlock("Gallery");
    await user.click(await within(block).findByRole("button", { name: "Move one.jpg right" }));
    expect((dataOf(gallery.id)["images"] as { id: string }[]).map((i) => i.id)).toEqual(["two", "one"]);
    await user.click(await within(block).findByRole("button", { name: "Remove one.jpg from the gallery" }));
    const ask = screen.getByRole("dialog", { name: "Remove one.jpg from the gallery?" });
    expect((dataOf(gallery.id)["images"] as unknown[]).length).toBe(2);
    await user.click(within(ask).getByRole("button", { name: "Remove" }));
    expect((dataOf(gallery.id)["images"] as { id: string }[]).map((i) => i.id)).toEqual(["two"]);
  });
});
