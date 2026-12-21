import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { blogManifestOf, entryOf, meOf } from "../test/fixtures";
import { json, mockApi, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

type Routes = Parameters<typeof mockApi>[0];

const BASE = "/sites/1/collections/blog.post/entries";
const lang = (locale: string, id: string, status: string) => ({ locale, id, status, changed: false, outdated: false });
const LANGS = [lang("uk", "e1", "published"), lang("en", "e2", "draft")];

// A post in uk (the site's default language, e1) and en (e2). Reads of the en row carry uk's shared values.
const fields = { title: "Hello", category: ["c1"], author: "da1", tags: ["g1"] };
const post = (locale: "uk" | "en", over: Record<string, unknown> = {}) =>
  entryOf({ id: locale === "uk" ? "e1" : "e2", locale, slug: "hello", title: "Hello", fields, languages: LANGS, ...over });

const term = (doc: string, title: string) => ({ doc, id: `t-${doc}`, title, slug: title, locale: "uk", status: "published", languages: [], parent: "", depth: 0, pos: 0, count: 1, children: 0, path: "" });

function signedIn(extra: Routes) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(blogManifestOf()),
    "GET /modules/taxonomy/1/vocabularies/blog_categories/tree": () =>
      json({ vocabulary: { name: "blog_categories", tree: true, label: "Categories", create: true, publish: true }, terms: [term("c1", "Notes")] }),
    "GET /modules/taxonomy/1/vocabularies/blog_tags/tree": () =>
      json({ vocabulary: { name: "blog_tags", tree: false, label: "Tags", create: true, publish: true }, terms: [term("g1", "go")] }),
    "GET /sites/1/collections/blog.author/entries": () => json([entryOf({ id: "a1", docId: "da1", locale: "uk", title: "Alex Doe", status: "published" })]),
    "GET /sites/1/collections/blog.post/entries": () => json([]),
    ...extra,
  });
}

const field = (name: string) => document.querySelector<HTMLElement>(`[data-pointer="/fields/${name}"]`);
const locked = (el: HTMLElement | null) => el?.closest("fieldset[disabled]") != null;

// Ctrl+S: saves now instead of waiting for the autosave delay.
function saveNow() {
  fireEvent.keyDown(document, { key: "s", code: "KeyS", ctrlKey: true });
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("shared fields (x-openholm-shared)", () => {
  it("a translation shows them locked, says where they are edited and never sends them", async () => {
    const api = signedIn({
      [`GET ${BASE}/e2`]: () => json(post("en")),
      [`PUT ${BASE}/e2`]: () => json(post("en", { version: "v2", fields: { ...fields, title: "Hello there" } })),
    });
    renderApp("/c/blog.post/e2");
    // category, author and related: each says it, with a link to the uk row.
    const notes = await screen.findAllByText("Shared by all languages and edited in uk.");
    expect(notes).toHaveLength(3);
    const links = screen.getAllByRole("link", { name: "Edit in uk" });
    expect(links.map((a) => a.getAttribute("href"))).toEqual(["/c/blog.post/e1", "/c/blog.post/e1", "/c/blog.post/e1"]);
    await waitFor(() => expect(field("category")).not.toBeNull());
    expect(locked(field("category"))).toBe(true);
    // Per-language fields stay editable.
    expect(locked(field("tags"))).toBe(false);
    expect(locked(field("summary"))).toBe(false);

    fireEvent.change(await screen.findByRole("textbox", { name: "Page title" }), { target: { value: "Hello there" } });
    saveNow();
    await waitFor(() => expect(api.bodies[`PUT ${BASE}/e2`]).toHaveLength(1));
    const body = api.bodies[`PUT ${BASE}/e2`]![0] as { fields: Record<string, unknown> };
    expect(body.fields).toEqual({ title: "Hello there", tags: ["g1"] });
  });

  it("the note is the description of the locked field", async () => {
    signedIn({ [`GET ${BASE}/e2`]: () => json(post("en")) });
    renderApp("/c/blog.post/e2");
    const notes = await screen.findAllByText("Shared by all languages and edited in uk.");
    const locks = [...document.querySelectorAll<HTMLElement>("fieldset[disabled]")];
    expect(locks).toHaveLength(3);
    for (const lock of locks) {
      const ids = (lock.getAttribute("aria-describedby") ?? "").split(" ");
      // The note beside this very field, not another field's.
      expect(notes.filter((n) => ids.includes(n.id))).toEqual([lock.parentElement!.querySelector(":scope > p")]);
    }
    expect(new Set(notes.map((n) => n.id)).size).toBe(3);
  });

  it("the default language edits them", async () => {
    const api = signedIn({
      [`GET ${BASE}/e1`]: () => json(post("uk")),
      [`PUT ${BASE}/e1`]: () => json(post("uk", { version: "v2" })),
    });
    renderApp("/c/blog.post/e1");
    await waitFor(() => expect(field("category")).not.toBeNull());
    expect(locked(field("category"))).toBe(false);
    expect(screen.queryByText("Shared by all languages and edited in uk.")).toBeNull();

    fireEvent.change(await screen.findByRole("textbox", { name: "Page title" }), { target: { value: "Привіт" } });
    saveNow();
    await waitFor(() => expect(api.bodies[`PUT ${BASE}/e1`]).toHaveLength(1));
    const body = api.bodies[`PUT ${BASE}/e1`]![0] as { fields: Record<string, unknown> };
    expect(body.fields).toEqual({ ...fields, title: "Привіт" });
  });

  it("a refused shared value shows its message at the field", async () => {
    signedIn({
      [`GET ${BASE}/e2`]: () => json(post("en")),
      [`PUT ${BASE}/e2`]: () => problem(422, "invalid_entry", { errors: [{ location: "/fields/category", message: "edited in uk" }] }),
    });
    renderApp("/c/blog.post/e2");
    fireEvent.change(await screen.findByRole("textbox", { name: "Page title" }), { target: { value: "Hello there" } });
    saveNow();
    const message = await screen.findByText("edited in uk");
    await waitFor(() => expect(field("category")).not.toBeNull());
    // The locked field names the message (aria-describedby) and marks itself invalid.
    const category = field("category")!;
    expect(locked(category)).toBe(true);
    expect(category.getAttribute("aria-invalid")).toBe("true");
    expect(category.getAttribute("aria-describedby")?.split(" ")).toContain(message.id);
  });
});
