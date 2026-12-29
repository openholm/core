import { QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createQueryClient } from "../app/queryClient";
import { MediaScopeContext } from "../media/scope";
import { json, mockApi } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { kindOf, shownPointers } from "./fields";
import { SchemaForm } from "./SchemaForm";

// The form block's data schema (openholm.com/modules/forms/block.go): `form` is one of the site's forms.
const schema = {
  type: "object",
  required: ["form"],
  properties: { form: { type: "integer", minimum: 1, title: "Form", "x-openholm-widget": "form" } },
};

function renderBlock(value: unknown, onChange = vi.fn()) {
  // Only the names route exists: a page editor has no forms.manage, so forms-list would answer 403.
  const api = mockApi({
    "GET /modules/forms/1/names": () => json([{ id: 3, name: "Contact" }, { id: 5, name: "Order" }]),
  });
  render(
    <QueryClientProvider client={createQueryClient()}>
      <MediaScopeContext.Provider value={{ site: 1 }}>
        <SchemaForm schema={schema} value={value} onChange={onChange} />
      </MediaScopeContext.Provider>
    </QueryClientProvider>,
  );
  return { onChange, api };
}

afterEach(() => vi.unstubAllGlobals());

describe("form block widget", () => {
  it("lists the site's forms by name and stores the id", async () => {
    const { onChange, api } = renderBlock({});
    const select = (await screen.findByRole("combobox", { name: /^Form/ })) as HTMLSelectElement;
    await waitFor(() => expect(Array.from(select.options).map((o) => o.textContent)).toEqual(["Choose a form", "Contact", "Order"]));
    fireEvent.change(select, { target: { value: "5" } });
    expect(onChange).toHaveBeenLastCalledWith({ form: 5 });
    expect(api.calls).toEqual(["GET /modules/forms/1/names"]);
  });

  it("shows the stored form selected", async () => {
    renderBlock({ form: 3 });
    const select = (await screen.findByRole("combobox", { name: /^Form/ })) as HTMLSelectElement;
    await waitFor(() => expect(select.selectedOptions[0]?.textContent).toBe("Contact"));
  });

  it("says Form deleted when the stored id is gone", async () => {
    renderBlock({ form: 9 });
    const select = (await screen.findByRole("combobox", { name: /^Form/ })) as HTMLSelectElement;
    await waitFor(() => expect(select.selectedOptions[0]?.textContent).toBe("Form deleted"));
    expect(screen.getByText("The form this block pointed at is gone. Choose another one.")).toBeTruthy();
  });
});

// A list of strings with the "tags" widget (the portfolio's platforms, stack, categories).
const tagsSchema = {
  type: "object",
  properties: {
    stack: { type: "array", title: "Stack", maxItems: 3, items: { type: "string", maxLength: 8 }, "x-openholm-widget": "tags" },
  },
};

function TagsHost({ initial, onValue, schema = tagsSchema }: { initial: unknown; onValue?: (v: unknown) => void; schema?: Record<string, unknown> }) {
  const [value, setValue] = useState(initial);
  return (
    <SchemaForm
      schema={schema}
      value={value}
      onChange={(v) => {
        setValue(v);
        onValue?.(v);
      }}
    />
  );
}

describe("tags widget", () => {
  it("adds on Enter and comma", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{}} onValue={onValue} />);
    const input = screen.getByRole("textbox", { name: /^Stack/ });
    await userEvent.type(input, "go{Enter}");
    expect(onValue).toHaveBeenLastCalledWith({ stack: ["go"] });
    await userEvent.type(input, "cms,");
    expect(onValue).toHaveBeenLastCalledWith({ stack: ["go", "cms"] });
    expect((input as HTMLInputElement).value).toBe("");
    expect(screen.getByRole("button", { name: "Remove go" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Remove cms" })).toBeTruthy();
  });

  it("splits pasted text at commas and keeps the order", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{}} onValue={onValue} />);
    await userEvent.click(screen.getByRole("textbox", { name: /^Stack/ }));
    await userEvent.paste("b, a,c");
    expect(onValue).toHaveBeenLastCalledWith({ stack: ["b", "a"] });
    expect((screen.getByRole("textbox", { name: /^Stack/ }) as HTMLInputElement).value).toBe("c");
  });

  it("removes on x and Backspace", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{ stack: ["go", "cms", "nats"] }} onValue={onValue} />);
    await userEvent.click(screen.getByRole("button", { name: "Remove cms" }));
    expect(onValue).toHaveBeenLastCalledWith({ stack: ["go", "nats"] });
    const input = screen.getByRole("textbox", { name: /^Stack/ });
    await userEvent.type(input, "{Backspace}");
    expect(onValue).toHaveBeenLastCalledWith({ stack: ["go"] });
    // Backspace over typed text edits the text, not the chips.
    await userEvent.type(input, "ab{Backspace}");
    expect((input as HTMLInputElement).value).toBe("a");
    expect(onValue).toHaveBeenLastCalledWith({ stack: ["go"] });
  });

  it("ignores duplicates", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{ stack: ["go", "cms"] }} onValue={onValue} />);
    const input = screen.getByRole("textbox", { name: /^Stack/ });
    await userEvent.type(input, "go{Enter}");
    expect(onValue).not.toHaveBeenCalled();
    expect(screen.getByText("“go” is already added.")).toBeTruthy();
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(document.getElementById(input.getAttribute("aria-describedby")?.split(" ")[0] ?? "")?.textContent).toBe("“go” is already added.");
    // The check is case-sensitive.
    await userEvent.clear(input);
    await userEvent.type(input, "Go{Enter}");
    expect(onValue).toHaveBeenLastCalledWith({ stack: ["go", "cms", "Go"] });
    expect(screen.queryByText("“go” is already added.")).toBeNull();
  });

  it("stops at maxItems with message", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{ stack: ["a", "b", "c"] }} onValue={onValue} />);
    const input = screen.getByRole("textbox", { name: /^Stack/ });
    await userEvent.type(input, "d{Enter}");
    expect(onValue).not.toHaveBeenCalled();
    expect(screen.getByText("Use at most 3 items.")).toBeTruthy();
    expect(input.getAttribute("aria-invalid")).toBe("true");
  });

  it("rejects item over maxLength", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{}} onValue={onValue} />);
    const input = screen.getByRole("textbox", { name: /^Stack/ });
    await userEvent.type(input, "kubernetes{Enter}");
    expect(onValue).not.toHaveBeenCalled();
    expect(screen.getByText("Use at most 8 characters.")).toBeTruthy();
    // Editing the text clears the message.
    await userEvent.type(input, "{Backspace}");
    expect(screen.queryByText("Use at most 8 characters.")).toBeNull();
  });

  it("empty list is left out of data", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{ stack: ["go"] }} onValue={onValue} />);
    await userEvent.click(screen.getByRole("button", { name: "Remove go" }));
    expect(onValue).toHaveBeenLastCalledWith({});
  });

  it("adds a typed tag when the input loses focus", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{}} onValue={onValue} />);
    await userEvent.type(screen.getByRole("textbox", { name: /^Stack/ }), "go");
    await userEvent.tab();
    expect(onValue).toHaveBeenLastCalledWith({ stack: ["go"] });
  });

  it("shows a server error of an item under the field", () => {
    render(<SchemaForm schema={tagsSchema} value={{ stack: ["go"] }} onChange={() => {}} errors={{ "/stack/0": "Taken" }} />);
    expect(screen.getByText("Taken")).toBeTruthy();
  });

  it("keeps the text of a pasted list from the first tag that cannot be added", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{ stack: ["go"] }} onValue={onValue} />);
    await userEvent.click(screen.getByRole("textbox", { name: /^Stack/ }));
    await userEvent.paste("a,go,b");
    expect(onValue).toHaveBeenLastCalledWith({ stack: ["go", "a"] });
    expect((screen.getByRole("textbox", { name: /^Stack/ }) as HTMLInputElement).value).toBe("go,b");
    expect(screen.getByText("“go” is already added.")).toBeTruthy();
  });

  it("names the first item error among the shown pointers", () => {
    expect(shownPointers(tagsSchema, { stack: ["go", "cms"] }, { "/stack/1": "x", "/stack/0": "y" })).toEqual(["/stack/1"]);
  });

  it("array of strings without widget is unsupported", () => {
    const schema = { type: "object", properties: { stack: { type: "array", title: "Stack", items: { type: "string" } } } };
    render(<TagsHost initial={{ stack: ["go"] }} schema={schema} />);
    expect(screen.getByText("This field type is not editable here yet.")).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: /^Stack/ })).toBeNull();
  });
});

// A field the site's theme does not use is marked "x-openholm-unused" by the server: no input, value kept.
describe("unused fields", () => {
  const sup = {
    type: "object",
    properties: { title: { type: "string", title: "Title" }, caption: { type: "string", title: "Caption", "x-openholm-unused": true } },
  };

  it("hides the field and keeps its value on change", async () => {
    const onChange = vi.fn();
    render(<SchemaForm schema={sup} value={{ title: "T", caption: "kept" }} onChange={onChange} />);
    expect(screen.queryByRole("textbox", { name: /^Caption/ })).toBeNull();
    const title = screen.getByRole("textbox", { name: /^Title/ });
    fireEvent.change(title, { target: { value: "T2" } });
    expect(onChange).toHaveBeenLastCalledWith({ title: "T2", caption: "kept" });
  });

  it("does not count its errors as shown", () => {
    expect(shownPointers(sup, { caption: 1 }, { "/caption": "bad", "/title": "bad" })).toEqual(["/title"]);
  });
});

// A list of short enum values with the "checks" widget (the organization module's opening days) and a date field.
const daysSchema = {
  type: "array",
  title: "Days",
  uniqueItems: true,
  items: { type: "string", enum: ["mo", "tu", "we"] },
  "x-openholm-widget": "checks",
  "x-openholm-enum-labels": { mo: "Mon", tu: "Tue", we: "Wed" },
};
const dateSchema = { type: "string", title: "From", format: "date", pattern: "^$|^\\d{4}-\\d{2}-\\d{2}$", default: "" };
const checksSchema = { type: "object", properties: { days: daysSchema, from: dateSchema } };

describe("checks and date widgets", () => {
  it("picks the kinds", () => {
    expect(kindOf({ root: {} }, daysSchema)).toBe("checks");
    expect(kindOf({ root: {} }, dateSchema)).toBe("date");
  });

  it("toggles days and stores them in enum order", async () => {
    const onValue = vi.fn();
    render(<TagsHost initial={{ days: ["we"] }} onValue={onValue} schema={checksSchema} />);
    const group = screen.getByRole("group", { name: /^Days/ });
    expect(group).toBeTruthy();
    const mon = screen.getByRole("button", { name: "Mon" });
    expect(screen.getByRole("button", { name: "Tue" }).getAttribute("aria-pressed")).toBe("false");
    expect(screen.getByRole("button", { name: "Wed" }).getAttribute("aria-pressed")).toBe("true");
    await userEvent.click(mon);
    expect(onValue).toHaveBeenLastCalledWith({ days: ["mo", "we"] });
    await userEvent.click(screen.getByRole("button", { name: "Wed" }));
    expect(onValue).toHaveBeenLastCalledWith({ days: ["mo"] });
  });

  it("edits a date as YYYY-MM-DD; clearing it drops the value, as with any text field", () => {
    const onValue = vi.fn();
    const { container } = render(<TagsHost initial={{ from: "2027-01-01" }} onValue={onValue} schema={checksSchema} />);
    const input = container.querySelector('input[type="date"]') as HTMLInputElement;
    expect(input.value).toBe("2027-01-01");
    fireEvent.change(input, { target: { value: "2027-02-03" } });
    expect(onValue).toHaveBeenLastCalledWith({ from: "2027-02-03" });
    fireEvent.change(input, { target: { value: "" } });
    expect(onValue).toHaveBeenLastCalledWith({});
  });
});

describe("lists on a phone", () => {
  const text = (title: string) => ({ type: "string", title, maxLength: 60 });
  const nested = {
    type: "object",
    properties: {
      rows: {
        type: "array",
        title: "Years",
        items: { type: "object", properties: { when: text("When"), cases: { type: "array", title: "Cases", items: { type: "object", properties: { task: text("Task") } } } } },
      },
      zip: { type: "object", title: "Zip", properties: { steps: { type: "array", title: "Steps", items: { type: "object", properties: { text: text("Text") } } } } },
      links: { type: "array", title: "Social links · in order", items: { type: "object", properties: { label: text("Label") } } },
    },
  };
  const value = { rows: [{ when: "2024", cases: [{ task: "a" }, { task: "b" }] }], zip: { steps: [{ text: "c" }] }, links: [{ label: "d" }] };
  const show = () =>
    render(<SchemaForm schema={nested} value={value} onChange={() => {}} pointer="/blocks/3/data" errors={{ "/blocks/3/data/rows/0/cases/1/task": "Too long" }} />);

  it("items are named by their place in the lists around them, their buttons also by the list", () => {
    setPhone(true);
    show();
    for (const name of ["Item 1.1", "Item 1.2"]) expect(screen.getByText(name)).toBeTruthy();
    // Years, Steps (in a group, not in a list) and Social links.
    expect(screen.getAllByText("Item 1")).toHaveLength(3);
    for (const name of ["Delete Years, item 1", "Delete Cases, item 1.2", "Move Cases, item 1.1 down", "Delete Steps, item 1", "Delete Social links, item 1"]) {
      expect(screen.getByRole("button", { name })).toBeTruthy();
    }
    expect(screen.getByText("Too long")).toBeTruthy();
  });

  it("only the groups of the form itself are marked as top ones", () => {
    setPhone(true);
    show();
    const top = (name: string) => screen.getByRole("group", { name }).className.includes("top");
    expect([top("Years"), top("Zip"), top("Social links · in order")]).toEqual([true, true, true]);
    expect([top("Cases"), top("Steps")]).toEqual([false, false]);
  });

  it("above 720 px they keep their short names", () => {
    setPhone(false);
    show();
    expect(screen.queryByText("Item 1.1")).toBeNull();
    expect(screen.getAllByRole("button", { name: "Delete Item 1" }).length).toBe(4);
  });
});
