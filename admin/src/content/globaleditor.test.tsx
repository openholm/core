import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { allPerms, entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import { paragraphSchema } from "../test/schemas";

type Routes = Parameters<typeof mockApi>[0];

const BASE = "/sites/1/collections/globals.block/entries";
const USES = "/modules/globals/1/blocks/gd1/uses";

function manifest() {
  const m = manifestOf();
  return {
    ...m,
    collections: {
      ...m.collections,
      "globals.block": {
        label: "Global blocks",
        kind: "global",
        blocks: { paragraph: { label: "Paragraph", schema: paragraphSchema } },
        fields: { type: "object", required: ["title"], properties: { title: { type: "string", title: "Name" } } },
        fixedSlugs: [],
        titleField: "title",
        perms: allPerms,
        labels: { singular: "globals.singular", plural: "globals.plural", new: "globals.new", empty: "globals.empty", emptyBody: "globals.empty.body" },
        hasBlocks: true,
        preview: false,
      },
    },
    strings: { ...m.strings, "globals.singular": "Global block", "globals.plural": "Global blocks", "globals.new": "New global block" },
  };
}

const uses = [
  { type: "pages", doc: "p1", id: "pe1", locale: "en", title: "Home", draft: true, live: true },
  { type: "pages", doc: "p2", id: "pe2", locale: "uk", title: "Про нас", draft: true, live: false },
  { type: "secret.note", doc: "", id: "", locale: "en", title: "", draft: false, live: true, restricted: true },
];

const strip = entryOf({ id: "g1", docId: "gd1", slug: "strip", title: "Contact strip", fields: { title: "Contact strip" }, status: "published", publishedVersion: 1, changed: true, live: { slug: "strip", fields: { title: "Contact strip" }, blocks: [] } });

function signedIn(extra: Routes = {}) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifest()),
    [`GET ${BASE}`]: () => json([strip]),
    [`GET ${BASE}/g1`]: () => json(strip),
    [`GET ${USES}`]: () => json(uses),
    "GET /modules/globals/1/blocks": () => json([{ doc: "gd1", id: "g1", locale: "en", title: "Contact strip", live: true, draftChanged: true, blocks: [], uses: 3 }]),
    ...extra,
  });
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("the global block's editor", () => {
  it("lists the pages that show it in Used on", async () => {
    signedIn();
    renderApp("/c/globals.block/g1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /Used on/ }));
    const home = await screen.findByRole("link", { name: /Home/ });
    expect(home.getAttribute("href")).toBe("/c/pages/pe1");
    expect(screen.getByRole("link", { name: /Про нас/ }).textContent).toContain("Draft");
    expect(screen.getByText(/An entry you cannot open/)).toBeTruthy();
  });

  it("publish asks first when pages show it", async () => {
    const api = signedIn({ [`POST ${BASE}/g1/publish`]: () => json({ ...strip, changed: false }) });
    renderApp("/c/globals.block/g1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Publish changes" }));
    const dialog = await screen.findByRole("dialog", { name: "Publish changes to “Contact strip”?" });
    expect(dialog.textContent).toContain("Changes show on 3 pages");
    expect(api.count(`POST ${BASE}/g1/publish`)).toBe(0);
    await user.click(within(dialog).getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(api.count(`POST ${BASE}/g1/publish`)).toBe(1));
  });

  it("unpublish asks first when pages show it", async () => {
    const api = signedIn({ [`POST ${BASE}/g1/unpublish`]: () => json({ ...strip, status: "draft", live: null }) });
    renderApp("/c/globals.block/g1");
    const user = userEvent.setup();
    await screen.findByRole("button", { name: "Publish changes" });
    await user.click(screen.getByRole("button", { name: "More publish options" }));
    await user.click(screen.getByRole("menuitem", { name: "Unpublish" }));
    const dialog = await screen.findByRole("dialog", { name: "Unpublish “Contact strip”?" });
    expect(dialog.textContent).toContain("It disappears from 3 pages");
    await user.click(within(dialog).getByRole("button", { name: "Unpublish" }));
    await waitFor(() => expect(api.count(`POST ${BASE}/g1/unpublish`)).toBe(1));
  });
});

describe("the global blocks list", () => {
  it("shows on how many pages each is used", async () => {
    signedIn();
    renderApp("/c/globals.block");
    const table = await screen.findByRole("table", { name: "Global blocks" });
    expect(await within(table).findByText("used on 3 pages")).toBeTruthy();
  });

  it("a trash refused because pages use it lists them", async () => {
    signedIn({ [`DELETE ${BASE}/g1`]: () => problem(409, "in_use", { pages: uses }) });
    renderApp("/c/globals.block");
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "Contact strip" });
    await user.click(screen.getByRole("button", { name: "Actions for Contact strip" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Move “Contact strip” to the trash?" })).getByRole("button", { name: "Move to trash" }));
    const dialog = await screen.findByRole("dialog", { name: "This global block is in use" });
    expect(within(dialog).getByRole("link", { name: /Home/ })).toBeTruthy();
    expect(dialog.textContent).toContain("Про нас");
  });
});
