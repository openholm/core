import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { liftText } from "../content/DeleteEntryDialog";
import { addMessages } from "../i18n/t";
import { allPerms, entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import { pageFieldsSchema } from "../test/schemas";
import { applyMove } from "./api";
import type { TreeTerm } from "./api";

type Routes = Parameters<typeof mockApi>[0];

const TYPE = "taxonomy.blog_categories";
const TREE = "GET /modules/taxonomy/1/vocabularies/blog_categories/tree";
const MOVE = "POST /modules/taxonomy/1/vocabularies/blog_categories/move";

const both = (id: string, uk: "published" | "missing" = "published") => [
  { locale: "en", id, status: "published", changed: false, outdated: false },
  { locale: "uk", id: uk === "missing" ? "" : `${id}-uk`, status: uk, changed: false, outdated: false },
];

function term(doc: string, title: string, parent: string, depth: number, pos: number, count: number, children: number, over: Partial<TreeTerm> = {}): TreeTerm {
  return {
    doc,
    id: `e-${doc}`,
    title,
    slug: title.toLowerCase(),
    locale: "en",
    status: "published",
    languages: both(`e-${doc}`) as TreeTerm["languages"],
    parent,
    depth,
    pos,
    count,
    children,
    path: "",
    ...over,
  };
}

// Tutorials › Go › Generics, Tutorials › Docker, Notes.
const tree = (): TreeTerm[] => [
  term("t1", "Tutorials", "", 0, 0, 24, 2),
  term("t2", "Go", "t1", 1, 0, 11, 1),
  term("t3", "Generics", "t2", 2, 0, 3, 0, { languages: both("e-t3", "missing") as TreeTerm["languages"] }),
  term("t4", "Docker", "t1", 1, 1, 0, 0, { status: "draft" }),
  term("t5", "Notes", "", 0, 1, 9, 0),
];

const vocabulary = (over: Record<string, unknown> = {}) => ({ name: "blog_categories", tree: true, label: "Categories", create: true, publish: true, ...over });

// A site with Posts and its Categories vocabulary in the Blog group (as the blog module declares it).
function manifest(perms: Partial<typeof allPerms> = {}) {
  const m = manifestOf(1, false);
  const content = {
    id: "content",
    label: "Content",
    area: "main",
    items: [
      { id: "pages", label: "Pages", route: "/c/pages" },
      { id: "blog.post", label: "Posts", route: "/c/blog.post", group: "blog" },
      { id: TYPE, label: "Categories", route: `/t/${TYPE}`, group: "blog" },
      { id: "projects", label: "Projects", route: "/c/projects" },
    ],
    groups: [{ id: "blog", label: "Blog" }],
  };
  return {
    ...m,
    sections: [content],
    collections: {
      ...m.collections,
      [TYPE]: {
        ...m.collections.pages,
        label: "Categories",
        kind: "taxonomy",
        blocks: {},
        fields: pageFieldsSchema,
        fixedSlugs: [],
        perms: { ...allPerms, ...perms },
        labels: { singular: "blog.category", plural: "blog.categories", new: "blog.category.new", empty: "blog.categories.empty", emptyBody: "blog.categories.empty.body" },
      },
    },
    strings: {
      ...m.strings,
      "blog.category": "Category",
      "blog.categories": "Categories",
      "blog.category.new": "New category",
      "blog.categories.empty": "No categories yet",
      "blog.categories.empty.body": "Create the first category.",
    },
  };
}

function signedIn(extra: Routes = {}, opts: { perms?: Partial<typeof allPerms>; vocab?: Record<string, unknown>; terms?: () => TreeTerm[] } = {}) {
  const terms = opts.terms ?? tree;
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifest(opts.perms)),
    [TREE]: () => json({ vocabulary: vocabulary(opts.vocab), terms: terms() }),
    ...extra,
  });
}

// The term rows of the list, as "title:depth", top to bottom.
function outline() {
  return within(screen.getByRole("table", { name: "Categories" }))
    .getAllByRole("row")
    .slice(1)
    .map((r) => `${r.querySelector("[data-title]")?.textContent}:${r.getAttribute("data-level")}`);
}

const row = (title: string) => screen.getByRole("link", { name: title }).closest("tr")!;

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

describe("taxonomy admin", () => {
  it("shows the vocabulary in its module's group in the sidebar, next to the type", async () => {
    signedIn();
    renderApp(`/t/${TYPE}`);
    const nav = await screen.findByRole("navigation", { name: "Content" });
    const blog = within(nav).getByRole("heading", { name: "Blog", level: 2 }).closest("section")!;
    expect(within(blog).getAllByRole("link").map((a) => a.textContent)).toEqual(["Posts", "Categories"]);
    expect(within(blog).getByRole("link", { name: "Categories" }).getAttribute("aria-current")).toBe("page");
    // One level: Categories is a sibling of Posts, not inside it.
    expect(within(blog).getByRole("link", { name: "Posts" }).closest("li")!.contains(within(blog).getByRole("link", { name: "Categories" }))).toBe(false);
  });

  it("shows the List frame: count, flush table, footer", async () => {
    signedIn();
    renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Tutorials" });
    expect(screen.getByText("5 in en")).toBeTruthy();
    expect(screen.getByRole("table", { name: "Categories" }).closest("div")!.className).toMatch(/flush/);
    const footer = screen.getByText("Showing 1–5 of 5").closest("footer")!;
    expect(footer).toBeTruthy();
    expect(within(footer).getByText(/Missing/)).toBeTruthy();
  });

  it("search sits in the filter bar, as on Posts", async () => {
    signedIn();
    renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Tutorials" });
    expect(screen.getByRole("searchbox").closest("label")!.parentElement!.className).toMatch(/bar/);
  });

  it("load failure shows the alert inside the frame padding", async () => {
    signedIn({ [TREE]: () => problem(403, "forbidden") });
    renderApp(`/t/${TYPE}`);
    const alert = await screen.findByRole("alert");
    // The frame's padded wrapper (list.alert), not the page edge.
    expect(alert.parentElement!.className).toMatch(/alert/);
  });

  it("no match hides the footer", async () => {
    signedIn({
      [TREE]: (req: Request) =>
        json({ vocabulary: vocabulary(), terms: new URL(req.url).searchParams.get("q") ? [] : tree() }),
    });
    renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Tutorials" });
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "zzz" } });
    await screen.findByText("Nothing matches “zzz”.");
    expect(screen.queryByText(/^Showing/)).toBeNull();
  });

  it("one language: no legend", async () => {
    const one = () => tree().map((x) => ({ ...x, languages: [x.languages[0]!] }));
    signedIn({}, { terms: one });
    renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Tutorials" });
    const footer = screen.getByText("Showing 1–5 of 5").closest("footer")!;
    expect(within(footer).queryByText(/Missing/)).toBeNull();
  });

  it("lists the terms in tree order with indent, counts and languages", async () => {
    signedIn();
    renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Tutorials" });
    expect(screen.getByRole("heading", { name: "Categories" })).toBeTruthy();
    expect(screen.getByText("5 in en")).toBeTruthy();
    expect(outline()).toEqual(["Tutorials:1", "Go:2", "Generics:3", "Docker:2", "Notes:1"]);
    const headers = within(screen.getByRole("table", { name: "Categories" }))
      .getAllByRole("columnheader")
      .map((h) => h.textContent);
    expect(headers).toEqual(["Order", "Name", "Status", "Languages", "Used"]);
    expect(within(row("Tutorials")).getByText("24")).toBeTruthy();
    expect(within(row("Docker")).getByText("Draft")).toBeTruthy();
    expect(within(row("Generics")).getByRole("img", { name: "uk · Missing" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Go" }).getAttribute("href")).toBe(`/c/${TYPE}/e-t2`);
    expect(screen.getByRole("button", { name: "New category" })).toBeTruthy();

    // Folding a term hides its subtree.
    fireEvent.click(within(row("Tutorials")).getByRole("button", { name: "Fold Tutorials" }));
    expect(outline()).toEqual(["Tutorials:1", "Notes:1"]);
    fireEvent.click(within(row("Tutorials")).getByRole("button", { name: "Unfold Tutorials" }));
    expect(outline()).toHaveLength(5);
  });

  it("moves a term with the keyboard", async () => {
    let terms = tree();
    const api = signedIn(
      {
        [MOVE]: async (req) => {
          const body = (await req.json()) as { doc: string; parent: string; pos: number };
          terms = applyMove(terms, body);
          return json({ doc: body.doc, parent: body.parent, pos: body.pos });
        },
      },
      { terms: () => terms },
    );
    renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Docker" });

    // Alt+→ puts Docker under Go (its previous sibling), last.
    fireEvent.keyDown(screen.getByRole("button", { name: "Move Docker" }), { key: "ArrowRight", altKey: true });
    await waitFor(() => expect(api.bodies[MOVE]).toEqual([{ doc: "t4", parent: "t2", pos: 1 }]));
    await waitFor(() => expect(outline()).toEqual(["Tutorials:1", "Go:2", "Generics:3", "Docker:3", "Notes:1"]));

    // Alt+↑ puts it before Generics.
    fireEvent.keyDown(screen.getByRole("button", { name: "Move Docker" }), { key: "ArrowUp", altKey: true });
    await waitFor(() => expect(api.bodies[MOVE]![1]).toEqual({ doc: "t4", parent: "t2", pos: 0 }));
    await waitFor(() => expect(outline()).toEqual(["Tutorials:1", "Go:2", "Docker:3", "Generics:3", "Notes:1"]));

    // Alt+← takes it out of Go, right after it.
    fireEvent.keyDown(screen.getByRole("button", { name: "Move Docker" }), { key: "ArrowLeft", altKey: true });
    await waitFor(() => expect(api.bodies[MOVE]![2]).toEqual({ doc: "t4", parent: "t1", pos: 1 }));
    await waitFor(() => expect(outline()).toEqual(["Tutorials:1", "Go:2", "Generics:3", "Docker:2", "Notes:1"]));
  });

  it("drags a term onto another to nest it", async () => {
    const api = signedIn({ [MOVE]: () => json({ doc: "t5", parent: "t4", pos: 0 }) });
    renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Notes" });
    fireEvent.dragStart(row("Notes"));
    fireEvent.dragOver(row("Docker"), { clientY: 20 });
    fireEvent.drop(row("Docker"), { clientY: 20 });
    fireEvent.dragEnd(row("Notes"));
    await waitFor(() => expect(api.bodies[MOVE]).toEqual([{ doc: "t5", parent: "t4", pos: 0 }]));
  });

  it("puts the order back when the server refuses a move", async () => {
    const api = signedIn({ [MOVE]: () => problem(409, "taxonomy.cycle") });
    renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Notes" });

    // Notes up: shown at once, then refused.
    fireEvent.keyDown(screen.getByRole("button", { name: "Move Notes" }), { key: "ArrowUp", altKey: true });
    expect(await screen.findByText("A category cannot go under itself or a category below it.")).toBeTruthy();
    expect(api.bodies[MOVE]).toEqual([{ doc: "t5", parent: "", pos: 0 }]);
    await waitFor(() => expect(outline()).toEqual(["Tutorials:1", "Go:2", "Generics:3", "Docker:2", "Notes:1"]));

    // Tutorials dropped into Go (below it): the server says no, nothing moves.
    fireEvent.dragStart(row("Tutorials"));
    fireEvent.dragOver(row("Go"), { clientY: 20 });
    fireEvent.drop(row("Go"), { clientY: 20 });
    fireEvent.dragEnd(row("Tutorials"));
    await waitFor(() => expect(api.count(MOVE)).toBe(2));
    expect(api.bodies[MOVE]![1]).toEqual({ doc: "t1", parent: "t2", pos: 1 });
    await waitFor(() => expect(outline()).toEqual(["Tutorials:1", "Go:2", "Generics:3", "Docker:2", "Notes:1"]));
  });

  it("shows a flat vocabulary as a plain list, and a tree read-only without the right to publish", async () => {
    const flat = [term("g1", "Go", "", 0, 0, 2, 0), term("g2", "Docker", "", 0, 1, 1, 0)];
    signedIn({}, { vocab: { tree: false }, terms: () => flat });
    const first = renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Docker" });
    expect(screen.queryByRole("button", { name: /^Move / })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Fold / })).toBeNull();
    expect(row("Go").getAttribute("draggable")).not.toBe("true");
    first.unmount();
    vi.unstubAllGlobals();

    signedIn({}, { vocab: { publish: false } });
    renderApp(`/t/${TYPE}`);
    await screen.findByRole("link", { name: "Tutorials" });
    expect(screen.queryByRole("button", { name: /^Move / })).toBeNull();
    expect(screen.getByRole("button", { name: "Fold Tutorials" })).toBeTruthy();
  });

  it("changes the parent from the Parent panel at once, outside the draft", async () => {
    const ONE = `/sites/1/collections/${TYPE}/entries/e-t4`;
    const api = signedIn({
      [`GET ${ONE}`]: () => json(entryOf({ id: "e-t4", docId: "t4", title: "Docker", slug: "docker", fields: { title: "Docker" } })),
      [MOVE]: () => json({ doc: "t4", parent: "", pos: 2 }),
    });
    renderApp(`/c/${TYPE}/e-t4`);
    await userEvent.click(await screen.findByRole("button", { name: /^Parent/ }));
    const parent = (await screen.findByRole("combobox", { name: "Parent" })) as HTMLSelectElement;
    expect(parent.value).toBe("t1");
    // Docker itself is not a choice; the others are, indented by level.
    expect(Array.from(parent.options).map((o) => o.textContent)).toEqual(["Top level", "Tutorials", "— Go", "— — Generics", "Notes"]);

    await userEvent.selectOptions(parent, "");
    await waitFor(() => expect(api.bodies[MOVE]).toEqual([{ doc: "t4", parent: "" }]));
    expect(await screen.findByText("Parent changed.")).toBeTruthy();
    expect(api.calls.some((c) => c.startsWith(`PUT ${ONE}`))).toBe(false);
  });

  it("shows a term again in the list when its move to the trash is undone", async () => {
    const ONE = `/sites/1/collections/${TYPE}/entries/e-t4`;
    let trashed = false;
    const api = signedIn(
      {
        [`GET ${ONE}`]: () => json(entryOf({ id: "e-t4", docId: "t4", title: "Docker", slug: "docker", fields: { title: "Docker" } })),
        [`DELETE ${ONE}`]: () => {
          trashed = true;
          return json({ trashId: "tr4" });
        },
        "POST /sites/1/trash/restore": () => {
          trashed = false;
          return json({ results: [{ trashId: "tr4", ok: true }] });
        },
      },
      { terms: () => tree().filter((x) => !trashed || x.doc !== "t4") },
    );
    const { router } = renderApp(`/c/${TYPE}/e-t4`);
    const user = userEvent.setup();
    await screen.findByRole("button", { name: /^Parent/ });
    await user.click(screen.getByRole("button", { name: "More actions" }));
    // A draft in one language goes at once, with Undo; the editor returns to the term list.
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/t/${TYPE}`));
    await waitFor(() => expect(screen.queryByRole("link", { name: "Docker" })).toBeNull());
    await screen.findByRole("link", { name: "Tutorials" });

    await user.click(await screen.findByRole("button", { name: "Undo" }));
    await waitFor(() => expect(api.bodies["POST /sites/1/trash/restore"]).toEqual([{ items: [{ type: TYPE, trashId: "tr4" }] }]));
    expect(await screen.findByRole("link", { name: "Docker" })).toBeTruthy();
  });

  it("names the lifted children with the vocabulary's labels", () => {
    const m = manifest();
    // The shell merges the manifest's strings; the labels name them.
    addMessages(m.strings);
    const collection = m.collections[TYPE]!;
    expect(liftText(1, collection)).toBe("Its category moves one level up.");
    expect(liftText(3, collection)).toBe("Its 3 categories move one level up.");
    // Without labels: the collection's own label.
    expect(liftText(2, { label: "Topics", labels: { singular: "", plural: "", new: "", empty: "", emptyBody: "" } })).toBe("Its 2 topics move one level up.");
  });

  it("leads the history crumbs of a term to its term list", async () => {
    const ONE = `/sites/1/collections/${TYPE}/entries/e-t4`;
    signedIn({
      [`GET ${ONE}`]: () => json(entryOf({ id: "e-t4", docId: "t4", title: "Docker", slug: "docker", fields: { title: "Docker" } })),
      [`GET ${ONE}/history`]: () => json([]),
    });
    renderApp(`/c/${TYPE}/e-t4/history`);
    const crumbs = await screen.findByRole("navigation", { name: "Breadcrumbs" });
    await within(crumbs).findByText("Content");
    expect(within(crumbs).getByRole("link", { name: "Categories" }).getAttribute("href")).toBe(`/t/${TYPE}`);
  });

  it("tells that the children move one level up when a term goes to the trash", async () => {
    const ONE = `/sites/1/collections/${TYPE}/entries/e-t1`;
    const languages = [
      { locale: "en", id: "e-t1", status: "published", changed: false, outdated: false },
      { locale: "uk", id: "e-t1-uk", status: "draft", changed: false, outdated: false },
    ];
    signedIn({
      [`GET ${ONE}`]: () => json(entryOf({ id: "e-t1", docId: "t1", title: "Tutorials", slug: "tutorials", fields: { title: "Tutorials" }, status: "published", languages })),
    });
    renderApp(`/c/${TYPE}/e-t1`);
    const user = userEvent.setup();
    await screen.findByRole("button", { name: /^Parent/ });
    await user.click(screen.getByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash…" }));
    const dialog = await screen.findByRole("dialog", { name: "Move “Tutorials” to the trash?" });
    // The vocabulary's own plural label names the children.
    expect(within(dialog).getByText("Its 2 categories move one level up.")).toBeTruthy();
    // Only one language: the tree stays as it is.
    await user.click(within(dialog).getByRole("radio", { name: /Only en/ }));
    expect(within(dialog).queryByText("Its 2 categories move one level up.")).toBeNull();
  });
});
