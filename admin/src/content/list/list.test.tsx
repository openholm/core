import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf } from "../../test/fixtures";
import { json } from "../../test/mockApi";
import { renderApp } from "../../test/renderApp";
import { pageRows, rowTitles, signedIn } from "./listFixtures";

beforeEach(() => vi.setSystemTime(new Date("2026-12-14T12:00:00Z")));
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("list header and filters (List)", () => {
  it("counts the rows in the working language", async () => {
    signedIn();
    renderApp("/c/pages");
    expect(await screen.findByRole("heading", { name: "Pages" })).toBeTruthy();
    expect(await screen.findByText("4 in en")).toBeTruthy();
  });

  it("search narrows by title and address", async () => {
    signedIn();
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.type(screen.getByRole("searchbox", { name: "Search pages" }), "ABO");
    await waitFor(() => expect(screen.queryByRole("link", { name: "Services" })).toBeNull());
    expect(screen.getByRole("link", { name: "About" })).toBeTruthy();
    expect(screen.getByText("1 in en")).toBeTruthy();
  });

  it("the Status chip picks several statuses, with counts, and clears with ×", async () => {
    signedIn();
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(screen.getByRole("button", { name: "Status: all" }));
    const panel = screen.getByRole("dialog", { name: "Status" });
    expect(within(panel).getByText("2", { selector: "[data-count='published']" })).toBeTruthy();
    await userEvent.click(within(panel).getByRole("checkbox", { name: "Draft" }));
    await userEvent.click(within(panel).getByRole("checkbox", { name: "Unpublished" }));
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("button", { name: "Status: Draft, Unpublished" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "About" })).toBeNull();
    expect(screen.getByRole("link", { name: "Services" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Old news" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Clear the Status filter" }));
    expect(await screen.findByRole("link", { name: "About" })).toBeTruthy();
  });

  it("the Language coverage chip filters by a language's state", async () => {
    signedIn();
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(screen.getByRole("button", { name: "Language coverage" }));
    const panel = screen.getByRole("dialog", { name: "Language coverage" });
    await userEvent.click(within(panel).getByRole("radio", { name: "uk" }));
    await userEvent.click(within(panel).getByRole("checkbox", { name: "Missing" }));
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("button", { name: "uk: Missing" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Services" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "About" })).toBeNull();
  });

  it("no Language coverage chip on a one-language site", async () => {
    const one = pageRows()
      .slice(0, 3)
      .map((r) => ({ ...r, languages: [] }));
    signedIn({}, one);
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    expect(screen.queryByRole("button", { name: "Language coverage" })).toBeNull();
  });

  it("the Updated quick pick is kept relative in the address", async () => {
    signedIn();
    const { router } = renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(within(screen.getByRole("group", { name: "Filters" })).getByRole("button", { name: "Updated" }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "Updated" })).getByRole("button", { name: "Last 30 days" }));
    await waitFor(() => expect(router.state.location.search).toContain("upd=after%3A30d"));
    expect(screen.queryByRole("link", { name: "Old news" })).toBeNull();
    expect(screen.getByRole("link", { name: "About" })).toBeTruthy();
  });

  it("Clear all clears every filter; no match says so and offers Clear filters", async () => {
    signedIn();
    renderApp("/c/pages?status=published&q=zzz");
    expect(await screen.findByText("No pages match “zzz” + Published")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(await screen.findByRole("link", { name: "About" })).toBeTruthy();
    expect((screen.getByRole("searchbox", { name: "Search pages" }) as HTMLInputElement).value).toBe("");
  });

  it("Back brings the previous filters back", async () => {
    signedIn();
    const { router } = renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(screen.getByRole("button", { name: "Status: all" }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "Status" })).getByRole("checkbox", { name: "Draft" }));
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("link", { name: "About" })).toBeNull());
    await act(() => router.navigate(-1));
    expect(await screen.findByRole("link", { name: "About" })).toBeTruthy();
  });
});

const manyRows = (n: number) =>
  Array.from({ length: n }, (_, i) =>
    entryOf({ id: `p${i}`, docId: `dp${i}`, title: `Page ${String(i).padStart(2, "0")}`, slug: `page-${i}`, address: `/page-${i}`, updatedAt: `2026-11-${String((i % 28) + 1).padStart(2, "0")}T10:00:00Z` }),
  );
const rowOf = (title: string) => screen.getByRole("link", { name: title }).closest("tr")!;

describe("list table (List)", () => {
  beforeEach(() => localStorage.clear());

  it("columns in the design's order, with address, home icon, Unpublished and Author", async () => {
    signedIn();
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    const heads = screen.getAllByRole("columnheader").map((h) => h.textContent?.trim());
    expect(heads.slice(1, 6)).toEqual(["Title", "Status", "Languages", "Updated", "Author"]);
    expect(within(rowOf("About")).getByText("/about")).toBeTruthy();
    expect(within(rowOf("Home")).getByRole("img", { name: "Home page" })).toBeTruthy();
    expect(within(rowOf("Old news")).getByText("Unpublished")).toBeTruthy();
    expect(within(rowOf("About")).getByText("Olena Melnyk")).toBeTruthy();
    expect(within(rowOf("About")).getByTitle("by you")).toBeTruthy();
  });

  it("a header click sorts ascending, then descending, then back to the default", async () => {
    signedIn();
    const { router } = renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    expect(rowTitles()).toEqual(["Home", "Services", "About", "Old news", "Контакти"]);
    const sortBy = (name: string) => userEvent.click(within(screen.getByRole("columnheader", { name })).getByRole("button"));
    await sortBy("Updated");
    await waitFor(() => expect(router.state.location.search).toContain("sort=updated.asc"));
    expect(rowTitles()).toEqual(["Home", "Old news", "About", "Services", "Контакти"]);
    await sortBy("Updated");
    await waitFor(() => expect(router.state.location.search).toContain("sort=updated.desc"));
    await sortBy("Updated");
    await waitFor(() => expect(router.state.location.search).not.toContain("sort="));
    await sortBy("Title");
    await waitFor(() => expect(rowTitles()).toEqual(["Home", "About", "Old news", "Services", "Контакти"]));
  });

  it("a language badge opens that language; a missing one offers to add it", async () => {
    signedIn();
    const { router } = renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(within(rowOf("About")).getByRole("button", { name: "uk · Draft" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/uk-id"));
  });

  it("a missing language badge opens Add translation", async () => {
    signedIn();
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "Services" });
    await userEvent.click(within(rowOf("Services")).getByRole("button", { name: "uk · Missing" }));
    expect(await screen.findByRole("dialog")).toBeTruthy();
  });

  it("row menu: Edit, Open live page, Duplicate, then the rest", async () => {
    signedIn();
    const open = vi.fn();
    vi.stubGlobal("open", open);
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(within(rowOf("About")).getByRole("button", { name: /Actions/ }));
    const items = screen.getAllByRole("menuitem").map((m) => m.textContent);
    expect(items.slice(0, 3)).toEqual(["Edit", "Open live page ↗", "Duplicate"]);
    await userEvent.click(screen.getByRole("menuitem", { name: "Open live page ↗" }));
    expect(open).toHaveBeenCalledWith(expect.stringMatching(/\/about$/), "_blank", "noopener");
    await userEvent.keyboard("{Escape}");
    await userEvent.click(within(rowOf("Services")).getByRole("button", { name: /Actions/ }));
    expect(screen.queryByRole("menuitem", { name: "Open live page ↗" })).toBeNull();
  });

  it("Duplicate is not offered to a person limited to some of the row's languages", async () => {
    const m = manifestOf(1);
    signedIn({ "GET /sites/1/manifest": () => json({ ...m, site: { ...m.site, editLocales: ["uk"] } }) });
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(within(rowOf("About")).getByRole("button", { name: /Actions/ }));
    expect(screen.queryByRole("menuitem", { name: "Duplicate" })).toBeNull();
  });

  it("Duplicate makes the copy and offers to open it", async () => {
    const api = signedIn({
      "POST /sites/1/collections/pages/entries/a/duplicate": () => json(entryOf({ id: "copy", docId: "dcopy", title: "Copy of About", slug: "about-copy" }), 201),
    });
    const { router } = renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(within(rowOf("About")).getByRole("button", { name: /Actions/ }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Duplicate" }));
    expect(await screen.findByText("Created “Copy of About”")).toBeTruthy();
    expect(api.count("POST /sites/1/collections/pages/entries/a/duplicate")).toBe(1);
    await userEvent.click(screen.getByRole("button", { name: "Open" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/pages/copy"));
  });

  it("pages of 25, size 50 shows all and is kept", async () => {
    signedIn({}, manyRows(30));
    renderApp("/c/pages");
    expect(await screen.findByText("Showing 1–25 of 30")).toBeTruthy();
    expect(rowTitles()).toHaveLength(25);
    await userEvent.click(screen.getByRole("button", { name: "Next page" }));
    expect(await screen.findByText("Showing 26–30 of 30")).toBeTruthy();
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Rows per page" }), "50");
    expect(await screen.findByText("Showing 1–30 of 30")).toBeTruthy();
    expect(localStorage.getItem("openholm.list.size")).toBe("50");
  });

  it("page beyond the end falls back to the last page", async () => {
    signedIn({}, manyRows(30));
    renderApp("/c/pages?page=9");
    expect(await screen.findByText("Showing 26–30 of 30")).toBeTruthy();
  });

  it("no pager under 25 rows", async () => {
    signedIn();
    renderApp("/c/pages");
    expect(await screen.findByText("Showing 1–5 of 5")).toBeTruthy();
    expect(screen.queryByRole("combobox", { name: "Rows per page" })).toBeNull();
  });

  it("select all picks the page, then the banner picks every row", async () => {
    signedIn({}, manyRows(30));
    renderApp("/c/pages");
    await screen.findByText("Showing 1–25 of 30");
    await userEvent.click(screen.getByRole("checkbox", { name: "Select all shown" }));
    expect(screen.getByText("25 selected")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Select all 30 in Pages" }));
    expect(screen.getByText("30 selected")).toBeTruthy();
  });

  it("select all skips missing rows", async () => {
    signedIn();
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(screen.getByRole("checkbox", { name: "Select all shown" }));
    expect(screen.getByText("4 selected")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /^Select all \d+ in Pages/ })).toBeNull();
  });
});

// Pages with a cover image field (openholm.com/modules/pages: "cover", an image of the library).
function withCover() {
  const m = manifestOf(1);
  const fields = m.collections.pages.fields as { properties: Record<string, unknown> };
  const cover = { type: "object", "x-openholm-widget": "media", "x-openholm-media": { types: ["image"] } };
  return { ...m, collections: { ...m.collections, pages: { ...m.collections.pages, fields: { ...fields, properties: { ...fields.properties, cover } } } } };
}

describe("cards view", () => {
  beforeEach(() => localStorage.clear());

  it("Table is the default; Cards shows a card per row with cover, status and languages", async () => {
    const rows = pageRows();
    rows[1] = { ...rows[1]!, fields: { title: "About", cover: { id: "m-about", alt: "" } } as { title: string } };
    signedIn({ "GET /sites/1/manifest": () => json(withCover()) }, rows);
    const { router } = renderApp("/c/pages");
    await screen.findByRole("table", { name: "Pages" });
    expect(screen.getByRole("button", { name: "Table" }).getAttribute("aria-pressed")).toBe("true");
    await userEvent.click(screen.getByRole("button", { name: "Cards" }));
    const cards = await screen.findByRole("list", { name: "Pages" });
    expect(screen.queryByRole("table", { name: "Pages" })).toBeNull();
    const about = within(cards).getByRole("link", { name: "About" }).closest("li")!;
    expect(about.querySelector("img")?.getAttribute("src")).toContain("/media/m-about/raw");
    expect(within(about).getByText("Published")).toBeTruthy();
    expect(within(about).getByRole("button", { name: "uk · Draft" })).toBeTruthy();
    const services = within(cards).getByRole("link", { name: "Services" }).closest("li")!;
    expect(within(services).getByText("No cover")).toBeTruthy();
    expect(router.state.location.search).toContain("mode=cards");
    expect(localStorage.getItem("openholm.list.mode.pages")).toBe("cards");
  });

  it("a cover id that is not a file id never becomes an address", async () => {
    const rows = pageRows();
    rows[1] = { ...rows[1]!, fields: { title: "About", cover: { id: "../../auth/state", alt: "" } } as { title: string } };
    signedIn({ "GET /sites/1/manifest": () => json(withCover()) }, rows);
    renderApp("/c/pages?mode=cards");
    const cards = await screen.findByRole("list", { name: "Pages" });
    const about = within(cards).getByRole("link", { name: "About" }).closest("li")!;
    expect(about.querySelector("img")).toBeNull();
    expect(within(about).getByText("No cover")).toBeTruthy();
  });

  it("cards keep selection and the bulk bar", async () => {
    signedIn({ "GET /sites/1/manifest": () => json(withCover()) });
    renderApp("/c/pages?mode=cards");
    const cards = await screen.findByRole("list", { name: "Pages" });
    await userEvent.click(within(cards).getByRole("checkbox", { name: "Select About" }));
    expect(screen.getByRole("toolbar", { name: "Selected entries" })).toBeTruthy();
    expect(screen.getByText("1 selected")).toBeTruthy();
  });

  it("Back after Table → Cards shows the table again", async () => {
    signedIn({ "GET /sites/1/manifest": () => json(withCover()) });
    const { router } = renderApp("/c/pages");
    await screen.findByRole("table", { name: "Pages" });
    await userEvent.click(screen.getByRole("button", { name: "Cards" }));
    await screen.findByRole("list", { name: "Pages" });
    await act(() => router.navigate(-1));
    expect(await screen.findByRole("table", { name: "Pages" })).toBeTruthy();
  });

  it("the choice is kept for the next visit", async () => {
    localStorage.setItem("openholm.list.mode.pages", "cards");
    signedIn({ "GET /sites/1/manifest": () => json(withCover()) });
    renderApp("/c/pages");
    expect(await screen.findByRole("list", { name: "Pages" })).toBeTruthy();
  });
});
