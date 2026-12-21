import type { JSONContent } from "@tiptap/core";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { addMessages, t } from "../i18n/t";
import { headingSchema, heroSchema, pageFieldsSchema, paragraphSchema } from "../test/schemas";
import { shownPointers } from "./fields";
import { SchemaForm } from "./SchemaForm";
import type { Schema } from "@tiptap/pm/model";
import { Fragment, Slice } from "@tiptap/pm/model";
import { InlineEditor, foldPasted } from "./inline/InlineEditor";
import type { Span } from "./inline/spans";
import { docToSpans, isSpanList, spansToDoc } from "./inline/spans";
import { validate } from "./validate";

// Controlled host so typing round-trips through state like a real page.
function Host({
  schema,
  initial,
  errors,
  onValue,
  readOnly,
}: {
  schema: Record<string, unknown>;
  initial: unknown;
  errors?: Record<string, string>;
  onValue?: (v: unknown) => void;
  readOnly?: boolean;
}) {
  const [value, setValue] = useState(initial);
  return (
    <SchemaForm
      schema={schema}
      value={value}
      errors={errors}
      readOnly={readOnly}
      onChange={(v) => {
        setValue(v);
        onValue?.(v);
      }}
    />
  );
}

function editorOf(el: HTMLElement) {
  return (el as HTMLElement & { editor: { commands: { selectAll(): boolean }; chain(): { focus(p: string): { insertContent(s: string): { run(): boolean } } }; getJSON(): JSONContent } }).editor;
}

describe("SchemaForm", () => {
  it("renders hero schema with eyebrow, title, lead, action", () => {
    render(<Host schema={heroSchema} initial={{ title: "Hi" }} />);
    expect(screen.getByLabelText(/Eyebrow/)).toBeTruthy();
    const title = screen.getByLabelText(/Title/) as HTMLInputElement;
    expect(title.value).toBe("Hi");
    expect(title.getAttribute("aria-required")).toBe("true");
    expect(screen.getByLabelText(/Lead/)).toBeTruthy();
    const action = screen.getByRole("group", { name: "Action" });
    expect(within(action).getByLabelText(/Label/)).toBeTruthy();
    expect(within(action).getByLabelText(/Link/)).toBeTruthy();
  });

  it("uses schema title and description as label and hint", () => {
    const schema = { type: "object", properties: { slug: { type: "string", title: "Address", description: "Part of the URL" } } };
    render(<Host schema={schema} initial={{}} />);
    const input = screen.getByLabelText("Address");
    expect(input.getAttribute("aria-describedby")).toBeTruthy();
    expect(screen.getByText("Part of the URL")).toBeTruthy();
  });

  it("follows x-openholm-order", () => {
    const schema = {
      type: "object",
      "x-openholm-order": ["b", "a"],
      properties: { a: { type: "string" }, b: { type: "string" } },
    };
    render(<Host schema={schema} initial={{}} />);
    const boxes = screen.getAllByRole("textbox") as HTMLInputElement[];
    expect(boxes.map((b) => b.labels?.[0]?.textContent)).toEqual(["B", "A"]);
  });

  it("heading level renders as segmented 2/3/4", async () => {
    const onValue = vi.fn();
    render(<Host schema={headingSchema} initial={{ level: 3, spans: [{ text: "x" }] }} onValue={onValue} />);
    const group = screen.getByRole("radiogroup", { name: "Level" });
    const radios = within(group).getAllByRole("radio");
    expect(radios.map((r) => r.textContent)).toEqual(["2", "3", "4"]);
    expect(radios[1]?.getAttribute("aria-checked")).toBe("true");
    await userEvent.click(radios[2] as HTMLElement);
    expect(onValue).toHaveBeenLastCalledWith({ level: 4, spans: [{ text: "x" }] });
  });

  it("lead (maxLength 600) is a textarea", () => {
    render(<Host schema={heroSchema} initial={{ title: "Hi", lead: "Long" }} />);
    expect(screen.getByLabelText(/Lead/).tagName).toBe("TEXTAREA");
    expect(screen.getByLabelText(/Title/).tagName).toBe("INPUT");
  });

  it("typing updates the value and drops a cleared optional field", async () => {
    const onValue = vi.fn();
    render(<Host schema={heroSchema} initial={{ title: "Hi", eyebrow: "a" }} onValue={onValue} />);
    await userEvent.type(screen.getByLabelText(/Title/), "!");
    expect(onValue).toHaveBeenLastCalledWith({ title: "Hi!", eyebrow: "a" });
    await userEvent.clear(screen.getByLabelText(/Eyebrow/));
    expect(onValue).toHaveBeenLastCalledWith({ title: "Hi!" });
  });

  it("maps enum to select, boolean to switch, wide integer to a number field", async () => {
    const onValue = vi.fn();
    const schema = {
      type: "object",
      properties: {
        align: { type: "string", enum: ["left", "right"] },
        wide: { type: "boolean" },
        count: { type: "integer", minimum: 0, maximum: 100 },
      },
    };
    render(<Host schema={schema} initial={{}} onValue={onValue} />);
    await userEvent.selectOptions(screen.getByLabelText("Align"), "right");
    expect(onValue).toHaveBeenLastCalledWith({ align: "right" });
    await userEvent.click(screen.getByRole("switch", { name: "Wide" }));
    expect(onValue).toHaveBeenLastCalledWith({ align: "right", wide: true });
    const count = screen.getByLabelText("Count") as HTMLInputElement;
    expect(count.type).toBe("number");
    fireEvent.change(count, { target: { value: "7" } });
    expect(onValue).toHaveBeenLastCalledWith({ align: "right", wide: true, count: 7 });
  });

  it("x-openholm-enum-labels names the options of a select", async () => {
    const onValue = vi.fn();
    const schema = {
      type: "object",
      properties: {
        publisher: { type: "string", enum: ["person", "organization"], "x-openholm-enum-labels": { person: "A person", organization: "An organization" } },
      },
    };
    render(<Host schema={schema} initial={{}} onValue={onValue} />);
    const select = screen.getByLabelText("Publisher");
    expect(within(select).getByRole("option", { name: "An organization" })).toBeTruthy();
    await userEvent.selectOptions(select, "organization");
    expect(onValue).toHaveBeenLastCalledWith({ publisher: "organization" });
  });

  it("schema label key falls back to title", () => {
    addMessages({ "notes.field.body": "Note text", "notes.field.body.help": "Shown under the title." });
    const schema = {
      type: "object",
      properties: {
        body: { type: "string", title: "Body", description: "Plain", "x-openholm-label": "notes.field.body", "x-openholm-help": "notes.field.body.help" },
        tag: { type: "string", title: "Tag", description: "One word", "x-openholm-label": "notes.field.missing", "x-openholm-help": "notes.field.missing" },
        mood: { type: "string", "x-openholm-label": "notes.field.missing" },
      },
    };
    render(<Host schema={schema} initial={{}} />);
    expect(screen.getByLabelText("Note text")).toBeTruthy();
    expect(screen.getByText("Shown under the title.")).toBeTruthy();
    // A key the modules do not ship shows the schema's text, else the humanized name.
    expect(screen.getByLabelText("Tag")).toBeTruthy();
    expect(screen.getByText("One word")).toBeTruthy();
    expect(screen.getByLabelText("Mood")).toBeTruthy();
    // Module strings never replace a core key.
    addMessages({ "common.retry": "Nope" });
    expect(t("common.retry")).not.toBe("Nope");
  });

  it("array of objects is a repeater that adds, edits and removes rows", async () => {
    const onValue = vi.fn();
    const schema = {
      type: "object",
      properties: {
        links: {
          type: "array",
          title: "Links",
          items: { type: "object", required: ["label"], properties: { label: { type: "string" } } },
        },
      },
    };
    render(<Host schema={schema} initial={{ links: [{ label: "a" }] }} onValue={onValue} />);
    await userEvent.click(screen.getByRole("button", { name: "Add item" }));
    expect(onValue).toHaveBeenLastCalledWith({ links: [{ label: "a" }, { label: "" }] });
    const second = screen.getAllByLabelText(/Label/)[1] as HTMLInputElement;
    await userEvent.type(second, "b");
    // Focus survives the edit: the row keeps its key.
    expect(document.activeElement).toBe(screen.getAllByLabelText(/Label/)[1]);
    expect(onValue).toHaveBeenLastCalledWith({ links: [{ label: "a" }, { label: "b" }] });
    await userEvent.click(screen.getByRole("button", { name: "Delete Item 1" }));
    expect(onValue).toHaveBeenLastCalledWith({ links: [{ label: "b" }] });
  });

  it("unsupported schema shows read-only JSON", () => {
    const schema = {
      type: "object",
      properties: { either: { oneOf: [{ type: "string" }, { type: "number" }] } },
    };
    render(<Host schema={schema} initial={{ either: 5 }} />);
    expect(screen.getByText("This field type is not editable here yet.")).toBeTruthy();
    expect(screen.getByText("5").tagName).toBe("PRE");
  });

  it("server errors by pointer show under the right field", () => {
    render(
      <SchemaForm
        schema={heroSchema}
        value={{ title: "", action: { label: "x", href: "" } }}
        onChange={() => {}}
        pointer="/blocks/1/data"
        errors={{ "/blocks/1/data/title": "Title is taken", "/blocks/1/data/action/href": "Bad link" }}
      />,
    );
    const title = screen.getByLabelText(/Title/);
    expect(title.getAttribute("aria-invalid")).toBe("true");
    expect(document.getElementById(title.getAttribute("aria-describedby")?.split(" ")[0] ?? "")?.textContent).toBe("Title is taken");
    const href = screen.getByLabelText(/Link/);
    expect(href.getAttribute("aria-invalid")).toBe("true");
    expect(screen.getByText("Bad link")).toBeTruthy();
    expect(screen.getByLabelText(/Eyebrow/).getAttribute("aria-invalid")).toBeNull();
  });

  it("a malformed $ref shows the unsupported box instead of crashing", () => {
    const schema = { type: "object", properties: { a: { $ref: "#/$defs/a%" } } };
    render(<Host schema={schema} initial={{ a: 1 }} />);
    expect(screen.getByText("This field type is not editable here yet.")).toBeTruthy();
  });

  it("a $ref sibling title wins over the target title", () => {
    const schema = {
      type: "object",
      properties: { a: { $ref: "#/$defs/s", title: "Mine" } },
      $defs: { s: { type: "string", title: "Theirs" } },
    };
    render(<Host schema={schema} initial={{}} />);
    expect(screen.getByLabelText("Mine")).toBeTruthy();
    expect(screen.queryByLabelText("Theirs")).toBeNull();
  });

  it("an error under a spans child shows on the editor", () => {
    render(
      <SchemaForm
        schema={paragraphSchema}
        value={{ spans: [{ text: "a", href: "//x" }] }}
        onChange={() => {}}
        pointer="/blocks/1/data"
        errors={{ "/blocks/1/data/spans/0/href": "Bad link" }}
      />,
    );
    expect(screen.getByText("Bad link")).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "Text" }).getAttribute("aria-invalid")).toBe("true");
  });

  it("renders the spans field as an inline editor and reports spans on typing", async () => {
    const onValue = vi.fn();
    render(<Host schema={paragraphSchema} initial={{ spans: [{ text: "Hello" }] }} onValue={onValue} />);
    const box = screen.getByRole("textbox", { name: "Text" });
    expect(box.textContent).toBe("Hello");
    // user-event cannot drive selection in a jsdom contenteditable, so type through the editor.
    act(() => {
      editorOf(box).chain().focus("end").insertContent("!").run();
    });
    expect(onValue).toHaveBeenLastCalledWith({ spans: [{ text: "Hello!" }] });
  });

  it("readOnly disables controls", () => {
    render(<Host schema={heroSchema} initial={{ title: "Hi" }} readOnly />);
    expect(screen.getByLabelText(/Title/).matches(":disabled")).toBe(true);
  });
});

describe("shownPointers", () => {
  it("names the errors a form shows beside a field", () => {
    const errors = { "/b/title": "t", "/b/ghost": "g", "/b/action/label": "l", "/b": "root" };
    expect(shownPointers(heroSchema, { title: "x" }, errors, "/b").sort()).toEqual(["/b", "/b/action/label", "/b/title"]);
    // A spans editor shows its own error, else the first one under it.
    expect(shownPointers(paragraphSchema, { spans: [] }, { "/spans/0/href": "h", "/spans/1/href": "i" })).toEqual(["/spans/0/href"]);
  });
});

describe("validate", () => {
  it("returns /title for empty required title", () => {
    expect(Object.keys(validate(pageFieldsSchema, { title: "" }))).toEqual(["/title"]);
    expect(Object.keys(validate(pageFieldsSchema, {}))).toEqual(["/title"]);
  });

  it("accepts valid data", () => {
    expect(validate(heroSchema, { title: "Hi", action: { label: "Go", href: "/x" } })).toEqual({});
  });

  it("reports nested pointers, lengths and patterns", () => {
    const errors = validate(heroSchema, { title: "x".repeat(201), action: { label: "Go", href: "//evil.com" } });
    expect(Object.keys(errors).sort()).toEqual(["/action/href", "/title"]);
  });

  it("checks span href pattern and minItems through $ref", () => {
    expect(Object.keys(validate(paragraphSchema, { spans: [{ text: "a", href: "//evil.com" }] }))).toEqual(["/spans/0/href"]);
    expect(Object.keys(validate(paragraphSchema, { spans: [] }))).toEqual(["/spans"]);
    expect(validate(paragraphSchema, { spans: [{ text: "a", href: "mailto:a@b.c" }] })).toEqual({});
  });
});

describe("validate (built-in checker)", () => {
  it("does not see prototype keys as present or allowed", () => {
    const schema = { type: "object", required: ["constructor"], properties: { constructor: { type: "string" } } };
    expect(Object.keys(validate(schema, {}))).toEqual(["/constructor"]);
    const closed = { type: "object", additionalProperties: false, properties: { a: { type: "string" } } };
    expect(Object.keys(validate(closed, { toString: 1 }))).toEqual([""]);
  });

  it("reports additionalProperties on the object", () => {
    expect(Object.keys(validate(heroSchema, { title: "Hi", extra: 1 }))).toEqual([""]);
  });

  it("checks types, enums and number bounds", () => {
    const schema = {
      type: "object",
      properties: { n: { type: "integer", minimum: 2, maximum: 4 }, e: { enum: ["a", "b"] }, s: { type: "string" } },
    };
    expect(Object.keys(validate(schema, { n: 5, e: "c", s: 1 })).sort()).toEqual(["/e", "/n", "/s"]);
    expect(validate(schema, { n: 3, e: "a", s: "x" })).toEqual({});
  });
});

describe("spans", () => {
  const sample: Span[] = [{ text: "a " }, { text: "b", marks: ["strong"] }, { text: "c", href: "/x" }];

  it("spans round trip: [{text:\"a \"},{text:\"b\",marks:[\"strong\"]},{text:\"c\",href:\"/x\"}] → doc → same spans", () => {
    const doc = spansToDoc(sample);
    expect(doc.type).toBe("doc");
    expect(doc.content).toHaveLength(1);
    expect(docToSpans(doc)).toEqual(sample);
  });

  it("adjacent spans with equal marks merge", () => {
    const doc = spansToDoc([{ text: "a", marks: ["em"] }, { text: "b", marks: ["em"] }, { text: "c" }, { text: "d" }]);
    expect(docToSpans(doc)).toEqual([{ text: "ab", marks: ["em"] }, { text: "cd" }]);
  });

  it("keeps stacked marks together with a link", () => {
    const spans: Span[] = [{ text: "x", marks: ["strong", "em", "code"], href: "https://a.b" }];
    expect(docToSpans(spansToDoc(spans))).toEqual(spans);
  });

  it("empty spans give an empty paragraph and back", () => {
    expect(docToSpans(spansToDoc([]))).toEqual([]);
  });

  it("docref spans round trip as a mark", () => {
    const spans: Span[] = [{ text: "see " }, { text: "About", docref: { type: "pages", doc: "d1" } }, { text: " now", marks: ["em"] }];
    const doc = spansToDoc(spans);
    expect(doc.content?.[0]?.content?.[1]?.marks).toEqual([{ type: "docref", attrs: { type: "pages", doc: "d1" } }]);
    expect(docToSpans(doc)).toEqual(spans);
  });

  it("tells span lists the editor keeps whole from others", () => {
    expect(isSpanList([{ text: "a", marks: ["strong"], href: "/x" }, { text: "b", docref: { type: "t", doc: "d" } }])).toBe(true);
    expect(isSpanList([{ text: "a", href: "/x", docref: { type: "t", doc: "d" } }])).toBe(false);
    expect(isSpanList([{ text: "a", marks: ["underline"] }])).toBe(false);
    expect(isSpanList([{ text: "a", color: "red" }])).toBe(false);
    expect(isSpanList("a")).toBe(false);
  });
});

describe("InlineEditor", () => {
  function Editor({ initial, onSpans }: { initial: Span[]; onSpans?: (s: Span[]) => void }) {
    const [spans, setSpans] = useState(initial);
    return (
      <InlineEditor
        label="Body"
        value={spans}
        onChange={(s) => {
          setSpans(s);
          onSpans?.(s);
        }}
      />
    );
  }

  it("Enter does not split the paragraph", async () => {
    const onSpans = vi.fn();
    render(<Editor initial={[{ text: "ab" }]} onSpans={onSpans} />);
    const box = screen.getByRole("textbox", { name: "Body" });
    await userEvent.click(box);
    // fireEvent returns false when the key was handled (default prevented), so Enter is swallowed.
    expect(fireEvent.keyDown(box, { key: "Enter" })).toBe(false);
    await userEvent.keyboard("{Enter}");
    expect(box.querySelectorAll("p")).toHaveLength(1);
    expect(onSpans).not.toHaveBeenCalled();
    expect(editorOf(box).getJSON().content).toHaveLength(1);
  });

  it("pasted paragraphs fold into one line", () => {
    render(<Editor initial={[{ text: "x" }]} />);
    const schema = (editorOf(screen.getByRole("textbox", { name: "Body" })) as unknown as { schema: Schema }).schema;
    const para = (text: string) => schema.nodeFromJSON({ type: "paragraph", content: [{ type: "text", text }] });
    const folded = foldPasted(new Slice(Fragment.from([para("a"), para("b")]), 0, 0));
    expect(folded.content.textBetween(0, folded.content.size)).toBe("a b");
    expect(folded.openStart + folded.openEnd).toBe(0);
  });

  it("toolbar marks the selection bold", async () => {
    const onSpans = vi.fn();
    render(<Editor initial={[{ text: "ab" }]} onSpans={onSpans} />);
    const box = screen.getByRole("textbox", { name: "Body" });
    act(() => {
      editorOf(box).commands.selectAll();
    });
    await userEvent.click(screen.getByRole("button", { name: "Bold" }));
    expect(onSpans).toHaveBeenLastCalledWith([{ text: "ab", marks: ["strong"] }]);
    expect(screen.getByRole("button", { name: "Bold" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("keeps a link to a page as linked text", async () => {
    const onSpans = vi.fn();
    render(<Editor initial={[{ text: "see " }, { text: "About", docref: { type: "pages", doc: "d1" } }]} onSpans={onSpans} />);
    const box = screen.getByRole("textbox", { name: "Body" });
    expect(box.querySelector('[data-docref-doc="d1"]')?.textContent).toBe("About");
    act(() => {
      editorOf(box).chain().focus("start").insertContent("I ").run();
    });
    expect(onSpans).toHaveBeenLastCalledWith([{ text: "I see " }, { text: "About", docref: { type: "pages", doc: "d1" } }]);
  });

  it("link dialog applies a valid link", () => {
    const onSpans = vi.fn();
    render(<Editor initial={[{ text: "ab" }]} onSpans={onSpans} />);
    act(() => {
      editorOf(screen.getByRole("textbox", { name: "Body" })).commands.selectAll();
    });
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Link address"), { target: { value: "https://example.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(onSpans).toHaveBeenLastCalledWith([{ text: "ab", href: "https://example.com" }]);
  });

  it("link dialog opens prefilled with the link under the caret, with Remove link", () => {
    const onSpans = vi.fn();
    render(<Editor initial={[{ text: "ab", href: "/x" }]} onSpans={onSpans} />);
    const ed = editorOf(screen.getByRole("textbox", { name: "Body" })) as unknown as { commands: { setTextSelection(p: number): boolean } };
    act(() => {
      ed.commands.setTextSelection(2);
    });
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    const dialog = screen.getByRole("dialog");
    expect((within(dialog).getByLabelText("Link address") as HTMLInputElement).value).toBe("/x");
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove link" }));
    expect(onSpans).toHaveBeenLastCalledWith([{ text: "ab" }]);
  });

  it("link dialog rejects //evil.com", () => {
    const onSpans = vi.fn();
    render(<Editor initial={[{ text: "ab" }]} onSpans={onSpans} />);
    act(() => {
      editorOf(screen.getByRole("textbox", { name: "Body" })).commands.selectAll();
    });
    fireEvent.click(screen.getByRole("button", { name: "Link" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Link address"), { target: { value: "//evil.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    expect(screen.getByRole("dialog")).toBeTruthy();
    expect(within(dialog).getByText("Use a /path, an https:// address or mailto:.")).toBeTruthy();
    expect(onSpans).not.toHaveBeenCalled();
  });
});

describe("settings widgets (x-openholm-*)", () => {
  it("renders a segmented enum, a one-line long text and per-language rows", () => {
    const onValue = vi.fn();
    const schema = {
      type: "object",
      properties: {
        publisher: { type: "string", title: "Who publishes", enum: ["person", "organization"], "x-openholm-widget": "segmented", "x-openholm-enum-labels": { person: "A person", organization: "An organization" } },
        email: { type: "string", title: "Contact e-mail", maxLength: 254, "x-openholm-widget": "line" },
        tagline: { type: "object", title: "Tagline · per language", "x-openholm-locales": true, additionalProperties: { type: "string" } },
      },
    };
    render(
      <SchemaForm
        schema={schema}
        value={{ publisher: "person", tagline: { en: "Hi", de: "Hallo" } }}
        onChange={onValue}
        locales={["en", "uk"]}
        errors={{ "/tagline/uk": "too long" }}
      />,
    );
    fireEvent.click(screen.getByRole("radio", { name: "An organization" }));
    expect(onValue).toHaveBeenLastCalledWith({ publisher: "organization", tagline: { en: "Hi", de: "Hallo" } });
    expect(screen.getByLabelText(/^Contact e-mail/).tagName).toBe("INPUT");
    // The site's languages first, then a code only the value still has.
    expect(screen.getAllByRole("textbox", { name: /^Tagline · / }).map((el) => el.getAttribute("aria-label"))).toEqual(["Tagline · en", "Tagline · uk", "Tagline · de"]);
    expect(screen.getByLabelText("Tagline · uk").getAttribute("aria-invalid")).toBe("true");
    fireEvent.change(screen.getByLabelText("Tagline · en"), { target: { value: "" } });
    expect(onValue).toHaveBeenLastCalledWith({ publisher: "person", tagline: { de: "Hallo" } });
  });

  describe("time zone", () => {
    const schema = { type: "object", properties: { timeZone: { type: "string", title: "Time zone", "x-openholm-widget": "timezone" } } };
    afterEach(() => vi.restoreAllMocks());

    function renderZone(value: string, zones: string[] | Error) {
      vi.spyOn(Intl, "supportedValuesOf").mockImplementation(() => {
        if (zones instanceof Error) throw zones;
        return zones;
      });
      const onValue = vi.fn();
      render(<SchemaForm schema={schema} value={{ timeZone: value }} onChange={onValue} errors={{}} />);
      return onValue;
    }

    it("searches the zones; space finds an underscore; arrows and Enter pick", async () => {
      const onValue = renderZone("Europe/Kyiv", ["America/New_York", "Europe/Kyiv", "Europe/London"]);
      const box = screen.getByRole("combobox", { name: "Time zone" });
      expect((box as HTMLInputElement).value).toBe("Europe/Kyiv");
      expect(box.getAttribute("data-pointer")).toBe("/timeZone");
      const user = userEvent.setup();
      await user.clear(box);
      await user.type(box, "new y");
      const list = screen.getByRole("listbox", { name: "Time zone" });
      expect(within(list).getAllByRole("option").map((o) => o.textContent)).toEqual(["America/New_York"]);
      await user.keyboard("{Enter}");
      expect(onValue).toHaveBeenLastCalledWith({ timeZone: "America/New_York" });
      expect(screen.queryByRole("listbox")).toBeNull();

      // UTC comes first; ↓ moves from the current value.
      await user.click(box);
      expect(within(screen.getByRole("listbox")).getAllByRole("option").map((o) => o.textContent)).toEqual(["UTC", "America/New_York", "Europe/Kyiv", "Europe/London"]);
      await user.keyboard("{ArrowDown}{Enter}");
      expect(onValue).toHaveBeenLastCalledWith({ timeZone: "Europe/London" });
    });

    it("Esc and leaving the field keep the old value; nothing found says so", async () => {
      const onValue = renderZone("Europe/Kyiv", ["Europe/Kyiv", "Europe/London"]);
      const box = screen.getByRole("combobox", { name: "Time zone" }) as HTMLInputElement;
      const user = userEvent.setup();
      await user.clear(box);
      await user.type(box, "xyz");
      expect(screen.getByText("No time zones match “xyz”.")).toBeTruthy();
      await user.keyboard("{Escape}");
      expect(box.value).toBe("Europe/Kyiv");
      await user.type(box, "Lon");
      await user.tab();
      expect(box.value).toBe("Europe/Kyiv");
      expect(onValue).not.toHaveBeenCalled();
    });

    it("keeps a value the list lacks and falls back to a text box without a list", () => {
      renderZone("Europe/Kiev", ["Europe/Kyiv"]);
      fireEvent.click(screen.getByRole("combobox", { name: "Time zone" }));
      expect(within(screen.getByRole("listbox")).getAllByRole("option").map((o) => o.textContent)).toEqual(["UTC", "Europe/Kyiv", "Europe/Kiev"]);
    });

    it("is a text box when the browser cannot list zones", () => {
      renderZone("UTC", new RangeError("no"));
      expect(screen.queryByRole("combobox")).toBeNull();
      expect((screen.getByRole("textbox", { name: "Time zone" }) as HTMLInputElement).value).toBe("UTC");
    });
  });
});
