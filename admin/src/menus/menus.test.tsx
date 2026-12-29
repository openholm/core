import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { renderApp } from "../test/renderApp";

type Routes = Parameters<typeof mockApi>[0];

interface Row {
  id: number;
  parent: number;
  weight: number;
  kind: "page" | "link";
  type: string;
  doc: string;
  url: string;
  labels: Record<string, string>;
  hidden: boolean;
  href: string;
  title: string;
  live: boolean;
}

function page(id: number, parent: number, weight: number, title: string, href: string): Row {
  return { id, parent, weight, kind: "page", type: "pages", doc: `d${id}`, url: "", labels: {}, hidden: false, href, title, live: true };
}

function link(id: number, parent: number, weight: number, label: string, url: string): Row {
  return { id, parent, weight, kind: "link", type: "", doc: "", url, labels: { en: label }, hidden: false, href: url, title: "", live: true };
}

function menuOf(items: Row[], version = "v1") {
  return { slot: "header", label: "Header", declared: true, version, items, orphaned: [] };
}

const sitesList = [
  { id: 1, name: "site.test", host: "site.test", defaultLocale: "en", theme: "default", locales: [{ code: "en", hidden: false }, { code: "uk", hidden: false }], lastPublishedAt: null },
];

function signedIn(items: Row[], extra: Routes = {}) {
  const m = manifestOf(1, false);
  m.sections[0]!.items.push({ id: "menus", label: "Menus", route: "/menus" });
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json({ ...m, menuSlots: [{ slot: "header", label: "Header" }, { slot: "footer", label: "Footer" }] }),
    "GET /sites": () => json(sitesList),
    "GET /sites/1/menus/header": () => json(menuOf(items)),
    "GET /sites/1/collections/pages/entries": () => json([entryOf({ id: "e9", docId: "d9", title: "Contact", slug: "contact" })]),
    ...extra,
  });
}

// The row of the item labelled `label`.
const row = (label: string) => screen.getByText(label, { selector: "[data-label]" }).closest("li")!;

// jsdom has no DragEvent; a MouseEvent carries the pointer position the drop zones are read from.
beforeAll(() => {
  if (!("DragEvent" in window)) Object.defineProperty(window, "DragEvent", { value: class extends MouseEvent {}, configurable: true });
});

beforeEach(() => {
  localStorage.clear();
  // Every row is 40px high: the top third drops before it, the middle inside it, the bottom third after it.
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ x: 0, y: 0, top: 0, left: 0, right: 600, bottom: 40, width: 600, height: 40, toJSON: () => ({}) } as DOMRect);
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function drag(from: string, onto: string, y: number) {
  fireEvent.dragStart(row(from));
  fireEvent.dragOver(row(onto), { clientY: y });
  fireEvent.drop(row(onto), { clientY: y });
  fireEvent.dragEnd(row(from));
}

// "label:depth" of every row, top to bottom.
function outline() {
  return within(screen.getByRole("list", { name: "Header" }))
    .getAllByRole("listitem")
    .map((li) => `${li.querySelector("[data-label]")?.textContent}:${li.getAttribute("aria-level")}`);
}

describe("menus", () => {
  it("lists the items in site order: weight, then label as the site compares them", async () => {
    signedIn([link(3, 0, 1, "about", "https://github.com/x"), page(2, 0, 1, "GitHub", "/about"), page(1, 0, 0, "Home", "/")]);
    renderApp("/menus");
    await screen.findByText("GitHub", { selector: "[data-label]" });
    // Go's strings.Compare: byte order, so "GitHub" before "about".
    expect(outline()).toEqual(["Home:1", "GitHub:1", "about:1"]);
    expect(screen.getByText("https://github.com/x")).toBeTruthy();
  });

  it.each([true, false])("a phone has no dragging, only the menu of a row (phone: %s)", async (phone) => {
    setPhone(phone);
    signedIn([page(1, 0, 0, "About", "/about"), link(2, 0, 1, "Blog", "https://blog.example")]);
    renderApp("/menus");
    await screen.findByText("About", { selector: "[data-label]" });
    expect(row("About").getAttribute("draggable")).toBe(phone ? "false" : "true");
    expect(row("About").querySelectorAll("[class*=handle]")).toHaveLength(phone ? 0 : 1);
    expect(screen.queryByText(/^Drag to order and nest/) === null).toBe(phone);
    fireEvent.click(screen.getByRole("button", { name: "Actions for About" }));
    expect(await screen.findByRole("menuitem", { name: "Move down" })).toBeTruthy();
  });

  it("menus drag reorders and nests", async () => {
    const api = signedIn([page(1, 0, 0, "Home", "/"), page(2, 0, 1, "Projects", "/projects"), link(3, 0, 2, "GitHub", "https://github.com/x")], {
      "PUT /sites/1/menus/header": async (req) => json(menuOf([], "v2")),
    });
    renderApp("/menus");
    await screen.findByText("GitHub", { selector: "[data-label]" });

    drag("GitHub", "Home", 5); // before Home
    expect(outline()).toEqual(["GitHub:1", "Home:1", "Projects:1"]);
    drag("Projects", "Home", 20); // inside Home
    expect(outline()).toEqual(["GitHub:1", "Home:1", "Projects:2"]);
    // Three items changed place.
    expect(await screen.findByText("3 changes")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(api.count("PUT /sites/1/menus/header")).toBe(1));
    const sent = api.bodies["PUT /sites/1/menus/header"]![0] as { version: string; items: { id: number; parent?: number; weight?: number }[] };
    expect(sent.version).toBe("v1");
    expect(sent.items.map((i) => [i.id, i.parent ?? 0, i.weight ?? 0])).toEqual([
      [3, 0, 0],
      [1, 0, 1],
      [2, 1, 0],
    ]);
  });

  it("menu tree refuses a fourth level", async () => {
    signedIn([page(1, 0, 0, "A", "/a"), page(2, 1, 0, "B", "/b"), page(3, 2, 0, "C", "/c"), page(5, 2, 1, "C2", "/c2"), page(4, 0, 1, "D", "/d")]);
    renderApp("/menus");
    await screen.findByText("D", { selector: "[data-label]" });
    expect(outline()).toEqual(["A:1", "B:2", "C:3", "C2:3", "D:1"]);

    drag("D", "C", 20); // inside C: a fourth level
    expect(await screen.findByText("Menus go at most 3 levels deep.")).toBeTruthy();
    expect(outline()).toEqual(["A:1", "B:2", "C:3", "C2:3", "D:1"]);
    expect(screen.queryByRole("button", { name: "Save — goes live" })).toBeNull();

    // The keyboard way offers no move that would make a fourth level either.
    fireEvent.click(within(row("C2")).getByRole("button", { name: "Actions for C2" }));
    expect((await screen.findByRole("menuitem", { name: "Move in" })).hasAttribute("disabled")).toBe(true);
    fireEvent.click(screen.getByRole("menuitem", { name: "Move out" }));
    expect(outline()).toEqual(["A:1", "B:2", "C:3", "C2:2", "D:1"]);
  });

  it("switching the menu with unsaved changes asks first", async () => {
    signedIn([page(1, 0, 0, "Home", "/"), page(2, 0, 1, "About", "/about")], {
      "GET /sites/1/menus/footer": () => json({ ...menuOf([link(9, 0, 0, "Imprint", "/imprint")]), slot: "footer", label: "Footer" }),
    });
    renderApp("/menus");
    await screen.findByText("About", { selector: "[data-label]" });
    drag("About", "Home", 5);
    const slot = screen.getByLabelText(/^Menu/);
    fireEvent.change(slot, { target: { value: "footer" } });
    const ask = await screen.findByRole("dialog", { name: "Leave without saving?" });
    fireEvent.click(within(ask).getByRole("button", { name: "Stay" }));
    expect(outline()).toEqual(["About:1", "Home:1"]);
    expect((slot as HTMLSelectElement).value).toBe("header");

    fireEvent.change(slot, { target: { value: "footer" } });
    fireEvent.click(within(await screen.findByRole("dialog", { name: "Leave without saving?" })).getByRole("button", { name: "Leave" }));
    await screen.findByText("Imprint", { selector: "[data-label]" });
  });

  it("reaches menus kept from another theme when this one has no menus", async () => {
    signedIn([], {
      "GET /sites/1/manifest": () => {
        const m = manifestOf(1, false);
        m.sections[0]!.items.push({ id: "menus", label: "Menus", route: "/menus" });
        return json({ ...m, menuSlots: [], orphanedMenus: ["sidebar"] });
      },
      "GET /sites/1/menus/sidebar": () => json({ ...menuOf([]), slot: "sidebar", label: "sidebar", declared: false }),
    });
    renderApp("/menus");
    expect(await screen.findByText("This theme has no menus")).toBeTruthy();
    expect(screen.getByText("sidebar")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Open" }));
    expect(await screen.findByText(/^Not in this theme: the website doesn.t show this menu/)).toBeTruthy();
  });

  it("offers only the shown languages", async () => {
    signedIn([page(1, 0, 0, "Home", "/")], {
      "GET /sites": () => json([{ ...sitesList[0], locales: [{ code: "en", hidden: false }, { code: "uk", hidden: false }, { code: "de", hidden: true }] }]),
    });
    renderApp("/menus");
    await screen.findByText("Home", { selector: "[data-label]" });
    const options = await waitFor(() => {
      const o = within(screen.getByLabelText(/^Language/)).getAllByRole("option").map((x) => x.textContent);
      expect(o).toContain("uk");
      return o;
    });
    expect(options).not.toContain("de");
  });

  it("adds a page and a link", async () => {
    const api = signedIn([page(1, 0, 0, "Home", "/")], { "PUT /sites/1/menus/header": () => json(menuOf([], "v2")) });
    renderApp("/menus");
    await screen.findByText("Home", { selector: "[data-label]" });

    fireEvent.click(screen.getByRole("button", { name: "Page" }));
    const picker = await screen.findByRole("dialog", { name: "Add a page" });
    fireEvent.click(await within(picker).findByRole("button", { name: /Contact/ }));
    await screen.findByText("Contact", { selector: "[data-label]" });

    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a link" });
    fireEvent.change(within(dialog).getByLabelText(/^Label/), { target: { value: "CV" } });
    fireEvent.change(within(dialog).getByLabelText(/^Address/), { target: { value: "/files/cv.pdf" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add" }));
    await screen.findByText("CV", { selector: "[data-label]" });
    expect(outline()).toEqual(["Home:1", "Contact:1", "CV:1"]);

    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    await waitFor(() => expect(api.count("PUT /sites/1/menus/header")).toBe(1));
    const sent = api.bodies["PUT /sites/1/menus/header"]![0] as { items: Record<string, unknown>[] };
    expect(sent.items[1]).toMatchObject({ kind: "page", type: "pages", doc: "d9", weight: 1 });
    expect(sent.items[2]).toMatchObject({ kind: "link", url: "/files/cv.pdf", labels: { en: "CV" }, weight: 2 });
    expect((sent.items[1]!.id as number) < 0 && (sent.items[2]!.id as number) < 0).toBe(true);
  });

  it("a link's address hint says to start with the default language on a prefixed site only", async () => {
    signedIn([page(1, 0, 0, "Home", "/")]);
    renderApp("/menus");
    await screen.findByText("Home", { selector: "[data-label]" });
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    const plain = await screen.findByRole("dialog", { name: "Add a link" });
    expect(within(plain).queryByText(/Start addresses of this site with/)).toBeNull();
  });

  it("a link's address hint on a prefixed site says to start with the default language", async () => {
    const m = manifestOf(1, false);
    m.site.urlMode = "prefixed";
    m.sections[0]!.items.push({ id: "menus", label: "Menus", route: "/menus" });
    mockApi({
      "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
      "GET /me": () => json(meOf()),
      "GET /sites/1/manifest": () => json({ ...m, menuSlots: [{ slot: "header", label: "Header" }] }),
      "GET /sites": () => json(sitesList),
      "GET /sites/1/menus/header": () => json(menuOf([page(1, 0, 0, "Home", "/")])),
    });
    renderApp("/menus");
    await screen.findByText("Home", { selector: "[data-label]" });
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    const dialog = await screen.findByRole("dialog", { name: "Add a link" });
    expect(within(dialog).getByText(/Start addresses of this site with \/en\/, like \/en\/contact/)).toBeTruthy();
  });

  it("a save over a menu changed meanwhile is refused and offers a reload", async () => {
    let version = "v1";
    signedIn([page(1, 0, 0, "Home", "/"), page(2, 0, 1, "About", "/about")], {
      "GET /sites/1/menus/header": () => json(menuOf(version === "v1" ? [page(1, 0, 0, "Home", "/"), page(2, 0, 1, "About", "/about")] : [page(1, 0, 0, "Home", "/"), page(2, 0, 1, "About", "/about"), page(7, 0, 2, "Blog", "/blog")], version)),
      "PUT /sites/1/menus/header": () => {
        version = "v2";
        return problem(409, "menu_changed");
      },
    });
    renderApp("/menus");
    await screen.findByText("About", { selector: "[data-label]" });
    drag("About", "Home", 5);
    fireEvent.click(screen.getByRole("button", { name: "Save — goes live" }));
    // Shown in the bar (and read out once by its status line).
    expect((await screen.findAllByText(/This menu changed while you were editing it/)).length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: "Reload the menu" }));
    await screen.findByText("Blog", { selector: "[data-label]" });
    expect(outline()).toEqual(["Home:1", "About:1", "Blog:1"]);
  });
});
