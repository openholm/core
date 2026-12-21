import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { blogManifestOf, entryOf, meOf } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

type Routes = Parameters<typeof mockApi>[0];

const POSTS = "/sites/1/collections/blog.post/entries";
const AUTHORS = "/sites/1/collections/blog.author/entries";
const tree = (name: string) => () => json({ vocabulary: { name, tree: name === "blog_categories", label: name, create: true, publish: true }, terms: [] });

function signedIn(extra: Routes = {}, manifest: unknown = blogManifestOf()) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifest),
    [`GET ${AUTHORS}`]: () => json([]),
    [`GET ${POSTS}`]: () => json([]),
    "GET /modules/taxonomy/1/vocabularies/blog_tags/tree": tree("blog_tags"),
    "GET /modules/taxonomy/1/vocabularies/blog_categories/tree": tree("blog_categories"),
    ...extra,
  });
}

const post = entryOf({ id: "e1", docId: "d1", locale: "uk", slug: "pryvit", address: "/blog/pryvit", title: "Привіт", fields: { title: "Привіт" } });

// Ctrl+S: saves now instead of waiting for the autosave delay.
const saveNow = () => fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("real addresses (blog)", () => {
  it("the list shows each row's address as the server gives it", async () => {
    signedIn({
      [`GET ${POSTS}`]: () => json([post, entryOf({ id: "e2", docId: "d2", locale: "uk", slug: "druhyi", address: "/blog/druhyi", title: "Другий" })]),
    });
    renderApp("/c/blog.post");
    const table = await screen.findByRole("table", { name: "Posts" });
    expect(await within(table).findByText("/blog/pryvit")).toBeTruthy();
    expect(within(table).getByText("/blog/druhyi")).toBeTruthy();
    expect(within(table).queryByText("/pryvit")).toBeNull();
  });

  it("the editor's URL line and URL field follow the server's address as the slug changes", async () => {
    signedIn({ [`GET ${POSTS}/e1`]: () => json(post) });
    renderApp("/c/blog.post/e1");
    expect(await screen.findByText("site.test/blog/pryvit")).toBeTruthy();
    const url = document.querySelector<HTMLInputElement>('input[data-pointer="/slug"]')!;
    expect(url.previousElementSibling?.textContent).toBe("/blog/");
    fireEvent.change(url, { target: { value: "hello" } });
    expect(screen.getByText("site.test/blog/hello")).toBeTruthy();
  });

  it("a nested category's address keeps its parents; a translation has its language prefix", async () => {
    const m = blogManifestOf();
    const cats = { ...m.collections["blog.author"], label: "Categories", kind: "taxonomy", addressBase: "/blog/category/", preview: true, hasBlocks: false };
    const manifest = { ...m, collections: { ...m.collections, "taxonomy.blog_categories": cats } };
    const go = entryOf({ id: "c1", docId: "dc1", locale: "en", slug: "go", address: "/en/blog/category/tutorials/go", title: "Go", fields: { title: "Go" } });
    signedIn({ "GET /sites/1/collections/taxonomy.blog_categories/entries/c1": () => json(go) }, manifest);
    renderApp("/c/taxonomy.blog_categories/c1");
    expect(await screen.findByText("site.test/en/blog/category/tutorials/go")).toBeTruthy();
    expect(document.querySelector('input[data-pointer="/slug"]')?.previousElementSibling?.textContent).toBe("/en/blog/category/tutorials/");
  });

  it("a new post starts at the type's address base", async () => {
    signedIn();
    renderApp("/c/blog.post/new");
    fireEvent.change(await screen.findByRole("textbox", { name: "Page title" }), { target: { value: "Hello world" } });
    expect(screen.getByText("site.test/blog/hello-world")).toBeTruthy();
    expect(document.querySelector('input[data-pointer="/slug"]')?.previousElementSibling?.textContent).toBe("/blog/");
  });
});

describe("the summary under the title", () => {
  it("is edited in the canvas with its placeholder, not in the side panel", async () => {
    signedIn({ [`GET ${POSTS}/e1`]: () => json(post) });
    renderApp("/c/blog.post/e1");
    const summary = (await screen.findByRole("textbox", { name: "Summary" })) as HTMLTextAreaElement;
    expect(summary.placeholder).toBe("Add a summary (optional)");
    expect(summary.dataset["pointer"]).toBe("/fields/summary");
    expect(screen.getAllByRole("textbox", { name: "Summary" })).toHaveLength(1);
    // Right under the title, in the head of the canvas.
    const title = screen.getByRole("textbox", { name: "Page title" });
    expect(title.closest("h1")?.nextElementSibling).toBe(summary);
  });
});

describe("a type without a preview or blocks (an author, a term)", () => {
  const author = entryOf({ id: "a1", docId: "da1", locale: "uk", slug: "ivan", address: "/blog/author/ivan", title: "Іван", fields: { title: "Іван" } });

  function noPreview() {
    const m = blogManifestOf();
    return { ...m, collections: { ...m.collections, "blog.author": { ...m.collections["blog.author"], preview: false } } };
  }

  it("offers no Split, Preview or preview link, and shows no block canvas", async () => {
    signedIn({ [`GET ${AUTHORS}/a1`]: () => json(author) }, noPreview());
    renderApp("/c/blog.author/a1");
    await screen.findByText("site.test/blog/author/ivan");
    expect(screen.queryByRole("radio", { name: "Split" })).toBeNull();
    expect(screen.queryByRole("radio", { name: "Preview" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Open preview in new window" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: "Page content" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "More actions" }));
    expect(screen.queryByRole("menuitem", { name: "Share preview" })).toBeNull();
    expect(screen.getByRole("menuitem", { name: "Open history" })).toBeTruthy();
  });

  it("with a preview: Split and Preview are there", async () => {
    signedIn({ [`GET ${AUTHORS}/a1`]: () => json(author) });
    renderApp("/c/blog.author/a1");
    expect(await screen.findByRole("radio", { name: "Split" })).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "Page content" })).toBeNull(); // still no blocks
  });

  it("saves without blocks", async () => {
    const api = signedIn({
      [`GET ${AUTHORS}/a1`]: () => json(author),
      [`PUT ${AUTHORS}/a1`]: () => json({ ...author, title: "Іван К.", fields: { title: "Іван К." }, version: "v2" }),
    });
    renderApp("/c/blog.author/a1");
    fireEvent.change(await screen.findByRole("textbox", { name: "Page title" }), { target: { value: "Іван К." } });
    saveNow();
    await waitFor(() => expect(api.count(`PUT ${AUTHORS}/a1`)).toBe(1));
    expect(api.bodies[`PUT ${AUTHORS}/a1`]![0]).toEqual({ slug: "ivan", fields: { title: "Іван К." }, version: "v1" });
  });
});
