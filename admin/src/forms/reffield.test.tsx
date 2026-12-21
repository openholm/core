import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { entryOf } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderForm } from "../test/renderForm";

const AUTHORS = "/sites/1/collections/blog.author/entries";
const POSTS = "/sites/1/collections/blog.post/entries";

const row = (docId: string, title: string, over: Record<string, unknown> = {}) =>
  entryOf({ id: `e-${docId}`, docId, locale: "uk", title, slug: docId, status: "published", publishedVersion: 1, ...over });

// The fields as content.RefField writes them (openholm.com/modules/content/ref.go).
const author = { type: "string", title: "Author", maxLength: 64, "x-openholm-widget": "ref", "x-openholm-ref": { types: ["blog.author"], max: 1 } };
const related = {
  type: "array",
  title: "Related posts",
  maxItems: 6,
  uniqueItems: true,
  items: { type: "string", maxLength: 64 },
  "x-openholm-widget": "ref",
  "x-openholm-ref": { types: ["blog.post"], max: 6 },
};
const schemaOf = (props: Record<string, unknown>) => ({ type: "object", properties: props });

function routes() {
  return mockApi({
    [`GET ${AUTHORS}`]: () => json([row("da1", "Alex Doe"), row("da2", "Olena Melnyk", { status: "draft", publishedVersion: 0 })]),
    [`GET ${POSTS}`]: () =>
      json([
        row("dp0", "This post"),
        row("dp1", "Go generics через рік"),
        row("dp2", "Docker Compose профілі", { status: "draft", publishedVersion: 0 }),
        row("dp3", "UPS для домашнього сервера", { changed: true }),
      ]),
  });
}

afterEach(() => vi.unstubAllGlobals());

describe("reference field, one", () => {
  it("chooses an author: the field stores the document id and shows its title and type", async () => {
    routes();
    const { onValue } = renderForm({ schema: schemaOf({ author }) });
    await userEvent.click(screen.getByRole("button", { name: "Add document" }));
    const dialog = await screen.findByRole("dialog", { name: "Author" });
    expect(within(dialog).getByRole("searchbox", { name: "Search documents" })).toBeTruthy();
    const alex = await within(dialog).findByRole("option", { name: /Alex Doe/ });
    // Title, type · language and status; never an id.
    expect(alex.textContent).toContain("Author · uk");
    expect(alex.textContent).toContain("Published");
    expect(within(dialog).getByRole("option", { name: /Olena Melnyk/ }).textContent).toContain("Draft");
    expect(dialog.textContent).not.toMatch(/da1|da2|e-da/);

    await userEvent.click(alex);
    expect(onValue).toHaveBeenLastCalledWith({ author: "da1" });
    expect(screen.queryByRole("dialog")).toBeNull();
    const chosen = screen.getByRole("group", { name: "Author" });
    // The row: title and type.
    const title = within(chosen).getByText("Alex Doe");
    expect(title.parentElement!.textContent).toBe("Alex DoeAuthor");
    expect(within(chosen).getByRole("button", { name: "Change" })).toBeTruthy();
  });

  it("filters by title as you type and says when nothing matches", async () => {
    routes();
    renderForm({ schema: schemaOf({ author }), initial: { author: "da1" } });
    const chosen = screen.getByRole("group", { name: "Author" });
    expect(await within(chosen).findByText("Alex Doe")).toBeTruthy();
    await userEvent.click(within(chosen).getByRole("button", { name: "Change" }));
    const dialog = await screen.findByRole("dialog", { name: "Author" });
    await userEvent.type(within(dialog).getByRole("searchbox"), "olena");
    expect(within(dialog).getAllByRole("option").map((o) => o.textContent)).toEqual([expect.stringContaining("Olena Melnyk")]);
    await userEvent.clear(within(dialog).getByRole("searchbox"));
    await userEvent.type(within(dialog).getByRole("searchbox"), "zzz");
    expect(within(dialog).getByText("No authors match “zzz”")).toBeTruthy();
  });
});

describe("reference field, many", () => {
  it("adds the checked posts in order, counts them, reorders by keyboard and removes", async () => {
    routes();
    const { onValue } = renderForm({ schema: schemaOf({ related }), scope: { doc: { title: "This post", type: "Post", id: "dp0" } } });
    expect(screen.getByText("0 / 6")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Add document" }));
    const dialog = await screen.findByRole("dialog", { name: "Related posts" });
    expect(within(dialog).getByRole("searchbox", { name: "Add related posts" })).toBeTruthy();
    // The post being edited is not offered.
    await within(dialog).findByRole("option", { name: /Go generics/ });
    expect(within(dialog).getAllByRole("option")).toHaveLength(3);
    expect(dialog.textContent).not.toMatch(/dp\d|e-dp/);

    await userEvent.click(within(dialog).getByRole("option", { name: /UPS для/ }));
    await userEvent.click(within(dialog).getByRole("option", { name: /Go generics/ }));
    expect(within(dialog).getByText("2 chosen · order in the field")).toBeTruthy();
    expect(onValue).not.toHaveBeenCalled();
    await userEvent.click(within(dialog).getByRole("button", { name: "Add 2" }));
    expect(onValue).toHaveBeenLastCalledWith({ related: ["dp3", "dp1"] });
    expect(screen.getByText("2 / 6")).toBeTruthy();

    const list = screen.getByRole("list", { name: "Related posts" });
    expect(within(list).getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      expect.stringContaining("UPS для домашнього сервера"),
      expect.stringContaining("Go generics через рік"),
    ]);
    // Alt+↓ on a row's handle moves it down.
    within(list).getByRole("button", { name: "Move UPS для домашнього сервера" }).focus();
    await userEvent.keyboard("{Alt>}{ArrowDown}{/Alt}");
    expect(onValue).toHaveBeenLastCalledWith({ related: ["dp1", "dp3"] });
    await waitFor(() => expect(document.activeElement?.getAttribute("aria-label")).toBe("Move UPS для домашнього сервера"));

    await userEvent.click(within(list).getByRole("button", { name: "Remove Go generics через рік" }));
    expect(onValue).toHaveBeenLastCalledWith({ related: ["dp3"] });
  });

  it("a chosen post is not offered again", async () => {
    routes();
    renderForm({ schema: schemaOf({ related }), initial: { related: ["dp1"] } });
    await screen.findByText("Go generics через рік");
    await userEvent.click(screen.getByRole("button", { name: "Add document" }));
    const dialog = await screen.findByRole("dialog", { name: "Related posts" });
    await within(dialog).findByRole("option", { name: /UPS для/ });
    expect(within(dialog).queryByRole("option", { name: /Go generics/ })).toBeNull();
  });
});

describe("reference field, errors (a 422 at /fields/author)", () => {
  const errors = { "/author": "That author is gone" };

  it("an empty field: the error is announced by the button that opens the picker", async () => {
    routes();
    renderForm({ schema: schemaOf({ author }), errors });
    const message = screen.getByText("That author is gone");
    expect(message.id).not.toBe("");
    const add = screen.getByRole("button", { name: "Add document" });
    expect(add.getAttribute("aria-invalid")).toBe("true");
    expect(add.getAttribute("aria-describedby")).toContain(message.id);
    expect(screen.getByRole("group", { name: "Author" }).getAttribute("aria-describedby")).toContain(message.id);
  });

  it("a filled field: the error is announced by the Change button", async () => {
    routes();
    renderForm({ schema: schemaOf({ author }), initial: { author: "da1" }, errors });
    const message = screen.getByText("That author is gone");
    const change = await screen.findByRole("button", { name: "Change" });
    expect(change.getAttribute("aria-invalid")).toBe("true");
    expect(change.getAttribute("aria-describedby")).toContain(message.id);
  });

  it("a list: the add button carries it, and the hint is referenced too", async () => {
    routes();
    renderForm({ schema: schemaOf({ related: { ...related, description: "Shown under the post" } }), initial: { related: ["dp1"] }, errors: { "/related": "Too many" } });
    const message = screen.getByText("Too many");
    const add = await screen.findByRole("button", { name: "Add document" });
    expect(add.getAttribute("aria-invalid")).toBe("true");
    expect(add.getAttribute("aria-describedby")).toContain(message.id);
    expect(add.getAttribute("aria-describedby")).toContain(screen.getByText("Shown under the post").id);
  });

  it("no error: nothing is described or invalid", async () => {
    routes();
    renderForm({ schema: schemaOf({ author }) });
    const add = screen.getByRole("button", { name: "Add document" });
    expect(add.hasAttribute("aria-invalid")).toBe(false);
    expect(add.hasAttribute("aria-describedby")).toBe(false);
  });
});
