import type { Editor } from "@tiptap/core";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createRef, useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { SchemaForm } from "../forms/SchemaForm";
import { entryOf, manifestOf, meOf } from "../test/fixtures";
import { json, mockApi } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import type { FieldErrors, Schema } from "../forms/SchemaForm";
import { Canvas } from "./canvas/Canvas";
import type { CanvasHandle } from "./canvas/Canvas";
import type { BlockDef, ThemeTexts } from "./draft";
import { unshownPointers, validateDraft } from "./draft";
import { jumpTo } from "./jump";
import { ThemeTextForm } from "./ThemeTextForm";

const ONE = "/sites/1/collections/pages/entries/e1";
const text = { type: "string", maxLength: 80, "x-openholm-text": true };
const schema: Schema = {
  type: "object",
  properties: {
    eyebrow: { type: "string", maxLength: 80, "x-openholm-theme-text": true },
    title: { type: "string", minLength: 1, "x-openholm-text": true },
    lead: { ...text, maxLength: 600 },
    count: { type: "integer" },
    link: { type: "string" },
  },
};
const data = { eyebrow: "Products", title: "Software", count: 3 };
const both = [
  { id: "console", name: "Console" },
  { id: "vantage", name: "Vantage" },
];

interface Opts {
  schema?: Schema;
  themes?: ThemeTexts;
  siteThemes?: { id: string; name: string }[];
  usedBy?: (theme: string) => string[] | undefined;
  errors?: FieldErrors;
  readOnly?: boolean;
}

function show(o: Opts = {}) {
  const onData = vi.fn();
  const onThemes = vi.fn();
  function Harness() {
    const [themes, setThemes] = useState(o.themes);
    return (
      <ThemeTextForm
        schema={o.schema ?? schema}
        data={data}
        themes={themes}
        siteThemes={o.siteThemes ?? both}
        usedBy={o.usedBy ?? (() => undefined)}
        errors={o.errors ?? {}}
        pointer="/blocks/2"
        readOnly={o.readOnly ?? false}
        onData={onData}
        onThemes={(next) => {
          onThemes(next);
          setThemes(next);
        }}
      />
    );
  }
  const view = render(<Harness />);
  return { ...view, onData, onThemes };
}

const tabs = () => screen.queryAllByRole("radio").map((r) => r.textContent);
const input = (name: string | RegExp) => screen.getByRole("textbox", { name }) as HTMLInputElement;

describe("a block form with texts for themes", () => {
  it("has no tabs without a second theme or a stored text, and none for a type without text fields", () => {
    const plain = render(<SchemaForm schema={schema} value={data} onChange={() => {}} pointer="/blocks/2/data" />);
    const want = plain.container.innerHTML.replace(/(id|for|aria-describedby|aria-labelledby)="[^"]*"/g, "");
    plain.unmount();
    const one = show({ siteThemes: [both[0]!] });
    expect(tabs()).toEqual([]);
    expect(one.container.innerHTML.replace(/(id|for|aria-describedby|aria-labelledby)="[^"]*"/g, "")).toBe(want);
    one.unmount();
    show({ schema: { type: "object", properties: { count: { type: "integer" } } } });
    expect(tabs()).toEqual([]);
  });

  it("has a tab per theme, counting its texts", () => {
    show({ themes: { console: { eyebrow: "$ whoami" } } }).unmount();
    show({ themes: { console: { eyebrow: "$ whoami" } } });
    expect(tabs()).toEqual(["All themes", "Console · 1", "Vantage"]);
    expect(screen.getByRole("radio", { name: "All themes" }).getAttribute("aria-checked")).toBe("true");
  });

  it("shows a stored text of a theme the site is not prepared for, under its id", () => {
    show({ siteThemes: [both[0]!], themes: { gone: { title: "Old" } } });
    expect(tabs()).toEqual(["All themes", "Console", "gone · 1"]);
    expect(input("Title, Only in gone").value).toBe("Old");
  });

  it("under All themes edits and removes a theme's text below its field", async () => {
    const user = userEvent.setup();
    const { onThemes, onData, container } = show({ themes: { console: { eyebrow: "$ whoami" } } });
    const row = input("Eyebrow, Only in Console");
    expect(row.value).toBe("$ whoami");
    expect(row.dataset["pointer"]).toBe("/blocks/2/themes/console/eyebrow");
    expect(container.textContent).toContain("Only in Console");
    await user.type(row, "!");
    expect(onThemes).toHaveBeenLastCalledWith({ console: { eyebrow: "$ whoami!" } });
    await user.clear(row);
    expect(screen.queryByRole("textbox", { name: "Eyebrow, Only in Console" })).not.toBeNull();
    await user.click(screen.getByRole("button", { name: "Remove the text for Console" }));
    expect(onThemes).toHaveBeenLastCalledWith(undefined);
    expect(onData).not.toHaveBeenCalled();
  });

  it("in a theme's tab offers only the text fields it uses, with the common text as the placeholder", async () => {
    const user = userEvent.setup();
    const { onThemes, onData } = show({
      themes: { vantage: { title: "V" } },
      usedBy: (theme) => (theme === "console" ? ["eyebrow", "title"] : undefined),
    });
    await user.click(screen.getByRole("radio", { name: "Console" }));
    expect(screen.getByText("Texts only for Console. An empty one shows the common text.")).toBeTruthy();
    expect(screen.getAllByRole("textbox").map((e) => (e as HTMLInputElement).placeholder)).toEqual(["Products", "Software"]);
    expect(screen.queryByRole("spinbutton")).toBeNull();
    await user.type(input("Eyebrow"), "$");
    expect(onThemes).toHaveBeenLastCalledWith({ vantage: { title: "V" }, console: { eyebrow: "$" } });
    await user.clear(input("Eyebrow"));
    expect(onThemes).toHaveBeenLastCalledWith({ vantage: { title: "V" } });
    expect(onData).not.toHaveBeenCalled();
    await user.click(screen.getByRole("radio", { name: "Vantage · 1" }));
    expect(screen.getByText(/600/)).toBeTruthy(); // the textarea's counter
    expect(input(/^Lead/).tagName).toBe("TEXTAREA");
  });

  it("shows a theme text's error at its row", () => {
    show({ themes: { console: { eyebrow: "x" } }, errors: { "/blocks/2/themes/console/eyebrow": "at most 80 characters" } });
    expect(input("Eyebrow, Only in Console").getAttribute("aria-invalid")).toBe("true");
    expect(screen.getByText("at most 80 characters")).toBeTruthy();
  });

  it("is disabled and keeps its texts when read only", () => {
    show({ themes: { console: { eyebrow: "x" } }, readOnly: true });
    expect(input("Eyebrow, Only in Console").matches(":disabled")).toBe(true);
    expect(screen.queryByRole("button", { name: "Remove the text for Console" })).toBeNull();
  });
});

const defs: Record<string, BlockDef> = { hero: { label: "Hero", schema } };
const themes = { console: { eyebrow: "$ whoami" } };
const hero = { id: "e00000001", type: "hero", data: { title: "Software" }, themes };

describe("theme texts in the draft", () => {
  const long = "x".repeat(81);
  const draft = { slug: "a", fields: {}, blocks: [{ ...hero, themes: { console: { eyebrow: long, title: "" } } }] };

  it("are checked like the common value", () => {
    const errors = validateDraft(draft, { type: "object" }, defs, true);
    expect(Object.keys(errors)).toEqual(["/blocks/0/themes/console/eyebrow"]);
    expect(unshownPointers(errors, draft, { type: "object" }, defs)).toEqual([]);
    const stray = { "/blocks/0/themes/console/count": "takes no text for a theme" };
    expect(unshownPointers(stray, draft, { type: "object" }, defs)).toEqual(Object.keys(stray));
  });
});

const editorOf = (el: HTMLElement) => (el as HTMLElement & { editor: Editor }).editor;

function canvas(initial: unknown[], phone = false) {
  const ref = createRef<CanvasHandle>();
  const onChange = vi.fn();
  function Harness() {
    const [host, setHost] = useState<HTMLElement | null>(null);
    const [open, setOpen] = useState<{ id: string; field?: string } | null>(null);
    return (
      <>
        <Canvas
          ref={ref}
          initial={initial}
          defs={defs}
          siteThemes={both}
          errors={{}}
          readOnly={false}
          onChange={onChange}
          phone={phone ? { openBlock: open?.id ?? null, field: open?.field, onOpen: (id, field) => setOpen({ id, field }), host } : undefined}
        />
        {phone && <div ref={setHost} />}
      </>
    );
  }
  const view = render(<Harness />);
  return { ...view, ref, onChange, editor: editorOf(screen.getByRole("textbox", { name: "Page content" })) };
}

const last = (onChange: ReturnType<typeof vi.fn>) => (onChange.mock.lastCall![0] as Record<string, unknown>[])[0]!;

describe("theme texts in the canvas", () => {
  it.each([false, true])("Go to focuses the row (phone: %s)", async (phone) => {
    const { ref, container } = canvas([hero], phone);
    act(() => jumpTo("/blocks/0/themes/console/eyebrow", [hero], container, ref));
    await vi.waitFor(() => expect(document.activeElement).toBe(input("Eyebrow, Only in Console")));
  });

  it("undo takes back what was typed in a theme's tab and leaves the data alone", async () => {
    const user = userEvent.setup();
    const { onChange, editor } = canvas([hero]);
    await user.click(screen.getByText("Software"));
    await user.click(screen.getByRole("radio", { name: "Vantage" }));
    await user.type(input("Eyebrow"), "V");
    expect(last(onChange)).toEqual({ ...hero, themes: { ...themes, vantage: { eyebrow: "V" } } });
    act(() => {
      editor.commands.undo();
    });
    expect(last(onChange)).toEqual(hero);
  });
});

// The editor on a page with one hero, its saves recorded.
function editor() {
  let version = 1;
  const block = { id: "c000000001", type: "hero", data: { title: "Software" } };
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => {
      const m = manifestOf(1);
      m.site.themes = both;
      (m.collections["pages"] as { blocks: unknown }).blocks = { hero: defs["hero"] };
      return json(m);
    },
    [`GET ${ONE}`]: () => json(entryOf({ blocks: [block] })),
    [`PATCH ${ONE}`]: async (req) => json(entryOf({ ...((await req.clone().json()) as object), version: `v${++version}` })),
    [`PUT ${ONE}`]: async (req) => json(entryOf({ ...((await req.clone().json()) as object), version: `v${++version}` })),
  });
}

describe("theme texts and the save", () => {
  it("after an undo sends an empty themes, so the server drops the text it stored", async () => {
    const api = editor();
    const sent = () => [...(api.bodies[`PUT ${ONE}`] ?? []), ...(api.bodies[`PATCH ${ONE}`] ?? [])].map((b) => (b as { blocks: Record<string, unknown>[] }).blocks[0]!["themes"]);
    renderApp("/c/pages/e1");
    const user = userEvent.setup();
    await user.click((await screen.findAllByText("Software"))[0]!);
    await screen.findByRole("radio", { name: "Vantage" });
    await user.type(input(/^Title/), "!");
    await waitFor(() => expect(sent()).toHaveLength(1), { timeout: 5000 });
    await user.click(screen.getByRole("radio", { name: "Vantage" }));
    await user.type(input("Eyebrow"), "V");
    await waitFor(() => expect(sent().at(-1)).toEqual({ vantage: { eyebrow: "V" } }), { timeout: 5000 });
    const canvas = editorOf(screen.getByRole("textbox", { name: "Page content" }));
    act(() => {
      canvas.commands.undo();
      canvas.commands.undo();
    });
    await waitFor(() => expect(sent()).toHaveLength(3), { timeout: 5000 });
    expect(sent()[2]).toEqual({});
  }, 20000);
});

describe("a form open on a theme's tab", () => {
  it("goes back to All themes for a common field asked for", async () => {
    const user = userEvent.setup();
    const props = { schema, data, themes: undefined, siteThemes: both, usedBy: () => undefined, errors: {}, pointer: "/blocks/2", readOnly: false, onData: () => {}, onThemes: () => {} };
    const { rerender } = render(<ThemeTextForm {...props} />);
    await user.click(screen.getByRole("radio", { name: "Console" }));
    rerender(<ThemeTextForm {...props} focus="/title" />);
    expect(screen.getByRole("radio", { name: "All themes" }).getAttribute("aria-checked")).toBe("true");
  });

  it("is left by Go to on a desktop, which lands on the common field", async () => {
    const user = userEvent.setup();
    const { ref, container } = canvas([hero]);
    await user.click(screen.getByText("Software"));
    await user.click(screen.getByRole("radio", { name: "Vantage" }));
    act(() => jumpTo("/blocks/0/data/title", [hero], container, ref));
    await vi.waitFor(() => expect(document.activeElement).toBe(input(/^Title/)));
    expect((document.activeElement as HTMLElement).dataset["pointer"]).toBe("/blocks/0/data/title");
  });
});
