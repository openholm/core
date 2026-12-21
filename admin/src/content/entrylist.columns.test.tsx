import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { blogManifestOf, entryOf, meOf } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

const term = (doc: string, title: string) => ({ doc, id: `t-${doc}`, title, slug: title, locale: "uk", status: "published", languages: [], parent: "", depth: 0, pos: 0, count: 1, children: 0, path: "" });
const post = (n: number, title: string, fields: Record<string, unknown>) =>
  entryOf({ id: `e${n}`, docId: `d${n}`, locale: "uk", slug: `p${n}`, title, status: "published", fields: { title, ...fields } });

type Routes = Parameters<typeof mockApi>[0];

function signedIn(extra: Routes = {}) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(blogManifestOf()),
    "GET /sites/1/collections/blog.post/entries": () =>
      json([
        post(1, "Як я налаштував NATS", { tags: ["g1", "g2"], author: "da1", category: ["c1"] }),
        post(2, "Go generics через рік", { tags: ["g3"], author: "da2" }),
        post(3, "Огляд року", {}),
      ]),
    "GET /sites/1/collections/blog.author/entries": () =>
      json([
        entryOf({ id: "a1", docId: "da1", locale: "uk", title: "Alex Doe", status: "published" }),
        entryOf({ id: "a2", docId: "da2", locale: "uk", title: "Olena Melnyk", status: "published" }),
      ]),
    "GET /modules/taxonomy/1/vocabularies/blog_tags/tree": () =>
      json({ vocabulary: { name: "blog_tags", tree: false, label: "Tags", create: true, publish: true }, terms: [term("g1", "nats"), term("g2", "homelab"), term("g3", "go")] }),
    "GET /modules/taxonomy/1/vocabularies/blog_categories/tree": () =>
      json({ vocabulary: { name: "blog_categories", tree: true, label: "Categories", create: true, publish: true }, terms: [term("c1", "Notes")] }),
    ...extra,
  });
}

const rowOf = (title: string) => screen.getByRole("link", { name: title }).closest("tr")!;

afterEach(() => vi.unstubAllGlobals());

describe("posts list: list fields (List)", () => {
  it("tags as muted text after the title, an Author column with the author's name", async () => {
    signedIn();
    renderApp("/c/blog.post");
    const table = await screen.findByRole("table", { name: "Posts" });
    await within(table).findByText("nats · homelab");
    expect(within(table).getByRole("columnheader", { name: "Author" })).toBeTruthy();

    const first = rowOf("Як я налаштував NATS");
    const tags = within(first).getByText("nats · homelab");
    expect(tags.getAttribute("title")).toBe("nats · homelab");
    // On the title's line, in the title cell.
    expect(tags.closest("td")).toBe(screen.getByRole("link", { name: "Як я налаштував NATS" }).closest("td"));
    expect(within(first).getByText("Notes")).toBeTruthy();
    // The initials avatar beside the name.
    expect(within(first).getByText("AD")).toBeTruthy();
    expect(within(first).getByText("Alex Doe")).toBeTruthy();
    expect(within(rowOf("Go generics через рік")).getByText("Olena Melnyk")).toBeTruthy();
  });

  it("the Tags and Author chips filter the rows", async () => {
    signedIn();
    renderApp("/c/blog.post");
    const table = await screen.findByRole("table", { name: "Posts" });
    await within(table).findByText("nats · homelab");
    const bar = screen.getByRole("group", { name: "Filters" });
    const chips = within(bar).getAllByRole("button").map((b) => b.textContent);
    // The design's order: Status, (Language coverage), the type's chips, Updated.
    expect(chips).toEqual(["Status: all", "Author", "Tags", "Category", "Updated", "Save view"]);

    await userEvent.click(within(bar).getByRole("button", { name: "Tags" }));
    const pop = screen.getByRole("dialog", { name: "Tags" });
    await userEvent.click(within(pop).getByRole("checkbox", { name: /^go/ }));
    await waitFor(() => expect(screen.queryByRole("link", { name: "Як я налаштував NATS" })).toBeNull());
    expect(screen.getByRole("link", { name: "Go generics через рік" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Огляд року" })).toBeNull();
    await userEvent.keyboard("{Escape}");

    // Another filter narrows further: nothing has both, and Clear filters brings every row back.
    await userEvent.click(within(bar).getByRole("button", { name: /^Author/ }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "Author" })).getByRole("checkbox", { name: /^Alex Doe/ }));
    await waitFor(() => expect(screen.queryByRole("link", { name: "Go generics через рік" })).toBeNull());
    await userEvent.keyboard("{Escape}");
    await userEvent.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(await screen.findByRole("link", { name: "Огляд року" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Як я налаштував NATS" })).toBeTruthy();
  });

  it("the filters are reset when another collection opens", async () => {
    signedIn();
    const { router } = renderApp("/c/blog.post");
    const table = await screen.findByRole("table", { name: "Posts" });
    await within(table).findByText("nats · homelab");
    const bar = screen.getByRole("group", { name: "Filters" });
    await userEvent.click(within(bar).getByRole("button", { name: "Tags" }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "Tags" })).getByRole("checkbox", { name: /^go/ }));
    await waitFor(() => expect(screen.queryByRole("link", { name: "Огляд року" })).toBeNull());
    await userEvent.keyboard("{Escape}");

    // Away to the authors and back: the posts are all there again, with no filter applied.
    await act(() => router.navigate("/c/blog.author"));
    await screen.findByRole("table", { name: "Authors" });
    await act(() => router.navigate("/c/blog.post"));
    expect(await screen.findByRole("link", { name: "Огляд року" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Як я налаштував NATS" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull();
  });

  it("two terms fields with the same text show both, without a duplicate key", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    signedIn({
      // Notes is both a tag and a category: the two texts are the same.
      "GET /sites/1/collections/blog.post/entries": () => json([post(1, "Один", { tags: ["x1"], category: ["c1"] })]),
      "GET /modules/taxonomy/1/vocabularies/blog_tags/tree": () =>
        json({ vocabulary: { name: "blog_tags", tree: false, label: "Tags", create: true, publish: true }, terms: [term("x1", "Notes")] }),
    });
    renderApp("/c/blog.post");
    const table = await screen.findByRole("table", { name: "Posts" });
    await waitFor(() => expect(within(rowOf("Один")).getAllByText("Notes")).toHaveLength(2));
    expect(table).toBeTruthy();
    expect(error.mock.calls.filter((c) => String(c[0]).includes("same key"))).toEqual([]);
    error.mockRestore();
  });
});
