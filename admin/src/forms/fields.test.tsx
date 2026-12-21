import { QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createQueryClient } from "../app/queryClient";
import { MediaScopeContext } from "../media/scope";
import { json, mockApi } from "../test/mockApi";
import { shownPointers } from "./fields";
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
