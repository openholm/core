import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createQueryClient } from "../app/queryClient";
import { SchemaForm } from "../forms/SchemaForm";
import { MediaScopeContext } from "../media/scope";
import { json, mockApi, problem } from "../test/mockApi";
import type { TreeTerm } from "./api";

type Routes = Parameters<typeof mockApi>[0];

const TAGS = "/modules/taxonomy/1/vocabularies/blog_tags";
const CATS = "/modules/taxonomy/1/vocabularies/blog_categories";

function term(doc: string, title: string, parent: string, depth: number, count: number, children: number, path = "", over: Partial<TreeTerm> = {}): TreeTerm {
  return { doc, id: `e-${doc}`, title, slug: title.toLowerCase(), locale: "uk", status: "published", languages: [], parent, depth, pos: 0, count, children, path, ...over };
}

const tags = () => ({
  vocabulary: { name: "blog_tags", tree: false, label: "Tags", create: true, publish: true },
  terms: [term("g1", "cms", "", 0, 5, 0), term("g2", "go", "", 0, 12, 0), term("g3", "golang", "", 0, 3, 0)],
});

// Tutorials › Go › Generics, Tutorials › Docker, Notes, News › Releases.
const cats = () => ({
  vocabulary: { name: "blog_categories", tree: true, label: "Categories", create: true, publish: false },
  terms: [
    term("t1", "Tutorials", "", 0, 24, 2),
    term("t2", "Go", "t1", 1, 11, 1, "Tutorials"),
    term("t3", "Generics", "t2", 2, 3, 0, "Tutorials › Go"),
    term("t4", "Docker", "t1", 1, 0, 0, "Tutorials"),
    term("t5", "Notes", "", 0, 9, 0),
    term("t6", "News", "", 0, 15, 1),
    term("t7", "Releases", "t6", 1, 4, 0, "News"),
  ],
});

// The field as the taxonomy module writes it (openholm.com/modules/taxonomy/field.go).
const field = (vocabulary: string, title: string, max: number, create: boolean) => ({
  type: "array",
  title,
  "x-openholm-widget": "terms",
  "x-openholm-terms": { vocabulary, max, create },
  uniqueItems: true,
  ...(max > 0 ? { maxItems: max } : {}),
  items: { type: "string", minLength: 1, maxLength: 100 },
});

function Host({ schema, initial, onValue }: { schema: Record<string, unknown>; initial: unknown; onValue: (v: unknown) => void }) {
  const [value, setValue] = useState(initial);
  return (
    <SchemaForm
      schema={schema}
      value={value}
      onChange={(v) => {
        setValue(v);
        onValue(v);
      }}
    />
  );
}

// A Note text field sits beside the terms field.
function renderField(opts: { vocabulary?: string; max?: number; create?: boolean; initial?: unknown; routes?: Routes } = {}) {
  const vocabulary = opts.vocabulary ?? "blog_tags";
  const title = vocabulary === "blog_tags" ? "Tags" : "Categories";
  const schema = {
    type: "object",
    properties: { terms: field(vocabulary, title, opts.max ?? 0, opts.create ?? true), note: { type: "string", title: "Note", maxLength: 50 } },
  };
  const api = mockApi({
    [`GET ${TAGS}/tree`]: () => json(tags()),
    [`GET ${CATS}/tree`]: () => json(cats()),
    ...opts.routes,
  });
  const onValue = vi.fn();
  const view = render(
    <QueryClientProvider client={createQueryClient()}>
      <MediaScopeContext.Provider value={{ site: 1, locale: "uk" }}>
        <Host schema={schema} initial={opts.initial ?? {}} onValue={onValue} />
      </MediaScopeContext.Provider>
    </QueryClientProvider>,
  );
  const input = screen.getByRole("combobox", { name: new RegExp(`^${title}`) }) as HTMLInputElement;
  return { api, onValue, input, unmount: view.unmount };
}

afterEach(() => vi.unstubAllGlobals());

describe("terms field, flat vocabulary (tag input)", () => {
  it("shows the chosen terms by title in order and reads the tree in the entry's language", async () => {
    const { api } = renderField({ initial: { terms: ["g2", "g1"] } });
    await screen.findByRole("button", { name: "Remove go" });
    const chips = screen.getAllByRole("button", { name: /^Remove / }).map((b) => b.getAttribute("aria-label"));
    expect(chips).toEqual(["Remove go", "Remove cms"]);
    const req = (vi.mocked(globalThis.fetch).mock.calls[0]![0] as Request).url;
    expect(new URL(req).searchParams.get("locale")).toBe("uk");
    expect(api.calls).toEqual([`GET ${TAGS}/tree`]);
  });

  it("suggests matches with counts while typing; Enter adds, x and Backspace remove", async () => {
    const { onValue, input } = renderField({ initial: { terms: ["g1"] } });
    await screen.findByRole("button", { name: "Remove cms" });
    await userEvent.type(input, "go");
    const list = screen.getByRole("listbox");
    expect(within(list).getAllByRole("option").map((o) => o.textContent)).toEqual(["go12", "golang3"]);
    await userEvent.keyboard("{ArrowDown}{Enter}");
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["g1", "g3"] });
    expect(input.value).toBe("");
    expect(screen.queryByRole("listbox")).toBeNull();

    await userEvent.click(screen.getByRole("button", { name: "Remove cms" }));
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["g3"] });
    // The emptied list is left out of the data, as with tags.
    await userEvent.type(input, "{Backspace}");
    expect(onValue).toHaveBeenLastCalledWith({});
  });

  it("says a chosen term is already added", async () => {
    const { onValue, input } = renderField({ initial: { terms: ["g2"] } });
    await screen.findByRole("button", { name: "Remove go" });
    await userEvent.type(input, "go{Enter}");
    expect(onValue).not.toHaveBeenCalled();
    expect(screen.getByText("“go” is already added.")).toBeTruthy();
    expect(input.getAttribute("aria-invalid")).toBe("true");
  });

  it("Esc closes the list and keeps the value", async () => {
    const { onValue, input } = renderField({ initial: { terms: ["g2"] } });
    await screen.findByRole("button", { name: "Remove go" });
    await userEvent.type(input, "cm");
    expect(screen.getByRole("listbox")).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(input.value).toBe("");
    expect(onValue).not.toHaveBeenCalled();
  });

  it("creates a term in the entry's language; a draft one is marked on its chip", async () => {
    const created = { doc: "n1", id: "e-n1", title: "homelab", slug: "homelab", locale: "uk", status: "draft", parent: "", path: "" };
    const { api, onValue, input } = renderField({ routes: { [`POST ${TAGS}/terms`]: () => json(created, 201) } });
    await waitFor(() => expect(api.calls).toContain(`GET ${TAGS}/tree`));
    await userEvent.type(input, "homelab");
    const row = await screen.findByRole("option", { name: "Create “homelab”" });
    await userEvent.click(row);
    await waitFor(() => expect(onValue).toHaveBeenLastCalledWith({ terms: ["n1"] }));
    expect(api.bodies[`POST ${TAGS}/terms`]).toEqual([{ title: "homelab", locale: "uk" }]);
    const chip = screen.getByRole("button", { name: "Remove homelab" }).parentElement!;
    expect(chip.textContent).toContain("Draft");
  });

  it("says when a term could not be created", async () => {
    const { onValue, input } = renderField({ routes: { [`POST ${TAGS}/terms`]: () => problem(403, "forbidden") } });
    await waitFor(() => expect(vi.mocked(globalThis.fetch)).toHaveBeenCalled());
    await userEvent.type(input, "homelab");
    await userEvent.click(await screen.findByRole("option", { name: "Create “homelab”" }));
    expect(await screen.findByText("Couldn’t create “homelab”. Try again.")).toBeTruthy();
    expect(onValue).not.toHaveBeenCalled();
  });

  it("without create says nothing matches and offers to clear the search", async () => {
    const { api, input } = renderField({ create: false });
    await waitFor(() => expect(api.calls).toContain(`GET ${TAGS}/tree`));
    await userEvent.type(input, "xyz");
    const list = screen.getByRole("listbox");
    expect(list.textContent).toContain("No tags match “xyz”.");
    expect(list.textContent).toContain("This field can’t add new tags.");
    expect(within(list).queryByRole("option", { name: /Create/ })).toBeNull();
    await userEvent.keyboard("{Enter}");
    expect(input.value).toBe("");
  });

  it("without the right to create terms offers no Create row", async () => {
    const { api, input } = renderField({
      routes: { [`GET ${TAGS}/tree`]: () => json({ ...tags(), vocabulary: { ...tags().vocabulary, create: false } }) },
    });
    await waitFor(() => expect(api.calls).toContain(`GET ${TAGS}/tree`));
    await userEvent.type(input, "xyz");
    expect(screen.queryByRole("option", { name: /Create/ })).toBeNull();
    expect(screen.getByRole("option", { name: "Clear search" })).toBeTruthy();
  });

  it("keeps ids it cannot show (a trashed or purged term) in place on every write", async () => {
    const { onValue, input } = renderField({ initial: { terms: ["gone", "g2"] } });
    await screen.findByRole("button", { name: "Remove go" });
    expect(screen.getAllByRole("button", { name: /^Remove / })).toHaveLength(1);
    expect(onValue).not.toHaveBeenCalled();
    await userEvent.type(input, "cms{Enter}");
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["gone", "g2", "g1"] });
    await userEvent.click(screen.getByRole("button", { name: "Remove go" }));
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["gone", "g1"] });
    // Backspace removes the last chip shown, never a hidden id.
    await userEvent.type(input, "{Backspace}");
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["gone"] });
    onValue.mockClear();
    await userEvent.type(input, "{Backspace}");
    expect(onValue).not.toHaveBeenCalled();
  });

  it("a create answered after a sibling field changed keeps both edits", async () => {
    let answer: (r: Response) => void = () => {};
    const created = { doc: "n1", id: "e-n1", title: "homelab", slug: "homelab", locale: "uk", status: "published", parent: "", path: "" };
    const { api, onValue, input } = renderField({ routes: { [`POST ${TAGS}/terms`]: () => new Promise<Response>((r) => (answer = r)) } });
    await waitFor(() => expect(api.calls).toContain(`GET ${TAGS}/tree`));
    await userEvent.type(input, "homelab");
    await userEvent.click(await screen.findByRole("option", { name: "Create “homelab”" }));
    await waitFor(() => expect(api.calls).toContain(`POST ${TAGS}/terms`));
    await userEvent.type(screen.getByRole("textbox", { name: /^Note/ }), "hi");
    expect(onValue).toHaveBeenLastCalledWith({ note: "hi" });
    answer(json(created, 201));
    await waitFor(() => expect(onValue).toHaveBeenLastCalledWith({ note: "hi", terms: ["n1"] }));
  });

  it("a create answered after the field went away writes nothing", async () => {
    let answer: (r: Response) => void = () => {};
    const created = { doc: "n1", id: "e-n1", title: "homelab", slug: "homelab", locale: "uk", status: "published", parent: "", path: "" };
    const { api, onValue, input, unmount } = renderField({ routes: { [`POST ${TAGS}/terms`]: () => new Promise<Response>((r) => (answer = r)) } });
    await waitFor(() => expect(api.calls).toContain(`GET ${TAGS}/tree`));
    await userEvent.type(input, "homelab");
    await userEvent.click(await screen.findByRole("option", { name: "Create “homelab”" }));
    await waitFor(() => expect(api.calls).toContain(`POST ${TAGS}/terms`));
    unmount();
    answer(json(created, 201));
    await new Promise((r) => setTimeout(r, 20));
    expect(onValue).not.toHaveBeenCalled();
  });

  it("stops at max with a message", async () => {
    const { onValue, input } = renderField({ max: 2, initial: { terms: ["g1", "g2"] } });
    await screen.findByRole("button", { name: "Remove go" });
    await userEvent.type(input, "golang{Enter}");
    expect(onValue).not.toHaveBeenCalled();
    expect(screen.getByText("Use at most 2 items.")).toBeTruthy();
  });

  it("max 1 is a single choice: the value stands in the control, picking replaces, x clears", async () => {
    const { onValue, input } = renderField({ max: 1, initial: { terms: ["g1"] } });
    const clear = await screen.findByRole("button", { name: "Clear Tags" });
    expect(clear.parentElement!.textContent).toBe("cms");
    expect(screen.queryByRole("button", { name: /^Remove / })).toBeNull();
    await userEvent.type(input, "golang");
    const list = screen.getByRole("listbox");
    expect(list.getAttribute("aria-multiselectable")).toBeNull();
    await userEvent.keyboard("{Enter}");
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["g3"] });
    expect(screen.getByRole("button", { name: "Clear Tags" }).parentElement!.textContent).toBe("golang");
    await userEvent.click(screen.getByRole("button", { name: "Clear Tags" }));
    expect(onValue).toHaveBeenLastCalledWith({});
    expect(screen.queryByRole("button", { name: "Clear Tags" })).toBeNull();
  });
});

describe("terms field, tree vocabulary (combobox + tree panel)", () => {
  it("shows chips with the parent path", async () => {
    renderField({ vocabulary: "blog_categories", initial: { terms: ["t3"] } });
    const chip = (await screen.findByRole("button", { name: "Remove Generics" })).parentElement!;
    expect(chip.textContent).toBe("Tutorials › Go › Generics");
  });

  it("opens a tree with checkboxes; ancestors of a checked term are indeterminate", async () => {
    const { onValue, input } = renderField({ vocabulary: "blog_categories", initial: { terms: ["t2"] } });
    await screen.findByRole("button", { name: "Remove Go" });
    await userEvent.click(input);
    const panel = screen.getByRole("tree", { name: /^Categories/ });
    const box = (name: string) => within(panel).getByRole("checkbox", { name }) as HTMLInputElement;
    expect(box("Go").checked).toBe(true);
    expect(box("Tutorials").indeterminate).toBe(true);
    expect(box("Tutorials").checked).toBe(false);
    expect(box("Notes").indeterminate).toBe(false);
    // The branch of a chosen term is open, the others folded.
    expect(box("Generics")).toBeTruthy();
    expect(within(panel).queryByRole("checkbox", { name: "Releases" })).toBeNull();
    await userEvent.click(within(panel).getByRole("button", { name: "Unfold News" }));
    expect(box("Releases")).toBeTruthy();

    await userEvent.click(box("Notes"));
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["t2", "t5"] });
    await userEvent.click(box("Go"));
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["t5"] });
    // The panel stays open for more picks.
    expect(screen.getByRole("tree", { name: /^Categories/ })).toBeTruthy();
  });

  it("typing turns the tree into a list of matches with paths; ↑↓ Enter pick", async () => {
    const { onValue, input } = renderField({ vocabulary: "blog_categories" });
    await userEvent.click(input);
    await screen.findByRole("checkbox", { name: "Tutorials" });
    await userEvent.type(input, "e");
    expect(screen.queryByRole("tree", { name: /^Categories/ })).toBeNull();
    const options = within(screen.getByRole("listbox")).getAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual([
      "Generics — Tutorials › Go3",
      "Docker — Tutorials0",
      "Notes9",
      "News15",
      "Releases — News4",
      "Create “e” in Tutorials › Go",
    ]);
    await userEvent.keyboard("{ArrowDown}{ArrowDown}{ArrowUp}{Enter}");
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["t4"] });
  });

  it("creates under the parent of the highlighted row", async () => {
    const created = { doc: "n2", id: "e-n2", title: "Gen", slug: "gen", locale: "uk", status: "draft", parent: "t2", path: "Tutorials › Go" };
    const { api, onValue, input } = renderField({ vocabulary: "blog_categories", routes: { [`POST ${CATS}/terms`]: () => json(created, 201) } });
    await waitFor(() => expect(api.calls).toContain(`GET ${CATS}/tree`));
    await userEvent.type(input, "Gen");
    // Generics (under Tutorials › Go) is highlighted, then the Create row.
    const create = screen.getByRole("option", { name: /^Create “Gen”/ });
    expect(create.textContent).toContain("in Tutorials › Go");
    await userEvent.keyboard("{ArrowDown}{Enter}");
    await waitFor(() => expect(onValue).toHaveBeenLastCalledWith({ terms: ["n2"] }));
    expect(api.bodies[`POST ${CATS}/terms`]).toEqual([{ title: "Gen", locale: "uk", parent: "t2" }]);
    const chip = screen.getByRole("button", { name: "Remove Gen" }).parentElement!;
    expect(chip.textContent).toBe("Tutorials › Go › GenDraft");
  });

  it("creates at the top level when nothing matches", async () => {
    const created = { doc: "n3", id: "e-n3", title: "Rust", slug: "rust", locale: "uk", status: "published", parent: "", path: "" };
    const { api, onValue, input } = renderField({ vocabulary: "blog_categories", routes: { [`POST ${CATS}/terms`]: () => json(created, 201) } });
    await waitFor(() => expect(api.calls).toContain(`GET ${CATS}/tree`));
    await userEvent.type(input, "Rust");
    expect(screen.getByRole("listbox").textContent).toContain("No categories match “Rust”.");
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(onValue).toHaveBeenLastCalledWith({ terms: ["n3"] }));
    expect(api.bodies[`POST ${CATS}/terms`]).toEqual([{ title: "Rust", locale: "uk" }]);
    expect(screen.getByRole("button", { name: "Remove Rust" }).parentElement!.textContent).toBe("Rust");
  });

  it("max 1: radios, the value with its path in the control, picking replaces, x clears", async () => {
    const { onValue, input } = renderField({ vocabulary: "blog_categories", max: 1, initial: { terms: ["t3"] } });
    const clear = await screen.findByRole("button", { name: "Clear Categories" });
    expect(clear.parentElement!.textContent).toBe("Tutorials › Go › Generics");
    expect(screen.queryByRole("button", { name: /^Remove / })).toBeNull();
    await userEvent.click(input);
    const group = screen.getByRole("tree", { name: /^Categories/ });
    expect(within(group).queryAllByRole("checkbox")).toHaveLength(0);
    expect((within(group).getByRole("radio", { name: "Generics" }) as HTMLInputElement).checked).toBe(true);
    await userEvent.click(within(group).getByRole("radio", { name: "Notes" }));
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["t5"] });
    expect(screen.queryByRole("tree")).toBeNull();
    await userEvent.type(input, "gene{Enter}");
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["t3"] });
    await userEvent.click(screen.getByRole("button", { name: "Clear Categories" }));
    expect(onValue).toHaveBeenLastCalledWith({});
  });
});

describe("terms field, tree panel as a WAI-ARIA tree", () => {
  const rowOf = (name: string) => screen.getByRole("treeitem", { name: new RegExp(`^${name}\\b`) });
  const activeRow = (input: HTMLElement) => document.getElementById(input.getAttribute("aria-activedescendant") ?? "");

  it("is a tree of treeitems with level, position, size, expanded and checked", async () => {
    const { input } = renderField({ vocabulary: "blog_categories", initial: { terms: ["t2"] } });
    await screen.findByRole("button", { name: "Remove Go" });
    await userEvent.click(input);
    const tree = screen.getByRole("tree", { name: /^Categories/ });
    expect(tree.getAttribute("aria-multiselectable")).toBe("true");
    expect(input.getAttribute("aria-controls")).toBe(tree.id);
    const tutorials = rowOf("Tutorials");
    expect(tutorials.getAttribute("aria-level")).toBe("1");
    expect(tutorials.getAttribute("aria-posinset")).toBe("1");
    expect(tutorials.getAttribute("aria-setsize")).toBe("3");
    expect(tutorials.getAttribute("aria-expanded")).toBe("true");
    // Go is chosen, so its parent is partly checked.
    expect(tutorials.getAttribute("aria-checked")).toBe("mixed");
    const go = rowOf("Go");
    expect(go.getAttribute("aria-level")).toBe("2");
    expect(go.getAttribute("aria-posinset")).toBe("1");
    expect(go.getAttribute("aria-setsize")).toBe("2");
    expect(go.getAttribute("aria-checked")).toBe("true");
    expect(rowOf("Docker").getAttribute("aria-posinset")).toBe("2");
    expect(rowOf("Generics").getAttribute("aria-level")).toBe("3");
    // A leaf has no expanded state; a folded branch says so.
    expect(rowOf("Notes").hasAttribute("aria-expanded")).toBe(false);
    expect(rowOf("Notes").getAttribute("aria-checked")).toBe("false");
    expect(rowOf("News").getAttribute("aria-expanded")).toBe("false");
  });

  it("max 1: a tree that is not multiselectable", async () => {
    const { input } = renderField({ vocabulary: "blog_categories", max: 1 });
    await userEvent.click(input);
    const tree = await screen.findByRole("tree", { name: /^Categories/ });
    expect(tree.hasAttribute("aria-multiselectable")).toBe(false);
  });

  it("the input keeps the focus and points at the highlighted row; the arrows, Home and End move it", async () => {
    const { input } = renderField({ vocabulary: "blog_categories" });
    await userEvent.click(input);
    await screen.findByRole("tree");
    // Not typing: the first row is highlighted at once.
    expect(activeRow(input)).toBe(rowOf("Tutorials"));
    // The branches are folded; the right arrow opens the highlighted one.
    await userEvent.keyboard("{ArrowRight}{ArrowDown}");
    expect(activeRow(input)).toBe(rowOf("Go"));
    expect(document.activeElement).toBe(input);
    await userEvent.keyboard("{End}");
    // Folded News is the last visible row; its Releases are hidden.
    expect(activeRow(input)).toBe(rowOf("News"));
    await userEvent.keyboard("{Home}");
    expect(activeRow(input)).toBe(rowOf("Tutorials"));
    await userEvent.keyboard("{ArrowUp}");
    expect(activeRow(input)).toBe(rowOf("News"));
  });

  it("Space and Enter toggle the highlighted row", async () => {
    const { onValue, input } = renderField({ vocabulary: "blog_categories" });
    await userEvent.click(input);
    await screen.findByRole("tree");
    await userEvent.keyboard("{ArrowDown}");
    expect(activeRow(input)).toBe(rowOf("Notes"));
    await userEvent.keyboard(" ");
    expect(onValue).toHaveBeenLastCalledWith({ terms: ["t5"] });
    expect(rowOf("Notes").getAttribute("aria-checked")).toBe("true");
    expect(input.value).toBe("");
    await userEvent.keyboard("{Enter}");
    expect(onValue).toHaveBeenLastCalledWith({});
    expect(rowOf("Notes").getAttribute("aria-checked")).toBe("false");
  });

  it("Tab leaves the field: no checkbox, radio or fold button is a tab stop", async () => {
    const { input } = renderField({ vocabulary: "blog_categories" });
    await userEvent.click(input);
    await screen.findByRole("tree");
    for (const el of within(screen.getByRole("tree")).getAllByRole("checkbox")) expect(el.getAttribute("tabindex")).toBe("-1");
    for (const el of within(screen.getByRole("tree")).getAllByRole("button")) expect(el.getAttribute("tabindex")).toBe("-1");
    await userEvent.tab();
    expect(screen.getByRole("textbox", { name: "Note" })).toBe(document.activeElement);
    expect(screen.queryByRole("tree")).toBeNull();
  });

  it("max 1: the radios are not tab stops either", async () => {
    const { input } = renderField({ vocabulary: "blog_categories", max: 1 });
    await userEvent.click(input);
    await screen.findByRole("tree");
    for (const el of within(screen.getByRole("tree")).getAllByRole("radio")) expect(el.getAttribute("tabindex")).toBe("-1");
    await userEvent.tab();
    expect(screen.getByRole("textbox", { name: "Note" })).toBe(document.activeElement);
  });
});
