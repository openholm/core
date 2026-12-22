import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { mediaSummary } from "../content/canvas/BlockNode";
import { shownPointers } from "./fields";
import { SchemaForm } from "./SchemaForm";
import { validate } from "./validate";
import { hiddenNames } from "./visible";

const when = (condition: unknown) => ({ "x-openholm-visible-when": condition });

// The form of core/formschema/formschema_test.go: url depends on kind, note on url.
const object = {
  type: "object",
  additionalProperties: false,
  required: ["title", "url"],
  properties: {
    kind: { type: "string", title: "Kind", enum: ["image", "video"], default: "image" },
    url: { type: "string", title: "Url", maxLength: 5, ...when({ field: "kind", equals: "video" }) },
    note: { type: "string", title: "Note", ...when({ field: "url" }) },
    title: { type: "string", title: "Title" },
  },
};
const rows = { type: "object", properties: { items: { type: "array", title: "Items", items: { $ref: "#/$defs/row" } } }, $defs: { row: object } };

const hidden = (value: Record<string, unknown>, schema: Record<string, unknown> = object) => [...hiddenNames(schema, schema, value)].sort();

function Host({ schema, initial, onValue }: { schema: Record<string, unknown>; initial: unknown; onValue?: (v: unknown) => void }) {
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

describe("hiddenNames", () => {
  it("reads the sibling, its default and its own visibility", () => {
    expect(hidden({})).toEqual(["note", "url"]);
    expect(hidden({ url: "a" })).toEqual(["note", "url"]);
    expect(hidden({ kind: "video" })).toEqual(["note"]);
    expect(hidden({ kind: "video", url: "a" })).toEqual([]);
  });

  it("in, equals a number, and set", () => {
    const of = (condition: unknown) => ({ type: "object", properties: { a: {}, b: when(condition) } });
    expect(hidden({ a: "embed" }, of({ field: "a", in: ["video", "embed"] }))).toEqual([]);
    expect(hidden({ a: "image" }, of({ field: "a", in: ["video", "embed"] }))).toEqual(["b"]);
    expect(hidden({ a: 2 }, of({ field: "a", equals: 2 }))).toEqual([]);
    expect(hidden({}, of({ field: "a", equals: null }))).toEqual([]);
    for (const a of [undefined, null, false, 0, "", [], {}, { a: "" }]) expect(hidden({ a }, of({ field: "a" }))).toEqual(["b"]);
    for (const a of [true, 1, "a", ["a"], [""], { id: "x" }]) expect(hidden({ a }, of({ field: "a" }))).toEqual([]);
  });

  it("a part of a schema without the sibling reads the value; a broken condition hides nothing", () => {
    const part = { type: "object", properties: { url: object.properties.url } };
    expect(hidden({ kind: "video" }, part)).toEqual([]);
    expect(hidden({ kind: "image" }, part)).toEqual(["url"]);
    for (const c of ["kind", {}, { field: "a", in: "x" }]) expect(hidden({}, { type: "object", properties: { a: {}, b: when(c) } })).toEqual([]);
  });
});

describe("a form with conditions", () => {
  it("shows and hides the field, its value kept", async () => {
    const onValue = vi.fn();
    render(<Host schema={object} initial={{ title: "T", url: "abc" }} onValue={onValue} />);
    expect(screen.queryByLabelText(/Url/)).toBeNull();
    await userEvent.selectOptions(screen.getByLabelText(/Kind/), "video");
    expect((screen.getByLabelText(/Url/) as HTMLInputElement).value).toBe("abc");
    await userEvent.selectOptions(screen.getByLabelText(/Kind/), "image");
    expect(screen.queryByLabelText(/Url/)).toBeNull();
    expect(onValue).toHaveBeenLastCalledWith({ title: "T", url: "abc", kind: "image" });
  });

  it("decides each list row by itself", () => {
    render(<Host schema={rows} initial={{ items: [{ title: "a" }, { title: "b", kind: "video", url: "two" }] }} />);
    expect(screen.getAllByLabelText(/Url/).map((el) => (el as HTMLInputElement).value)).toEqual(["two"]);
  });
});

describe("errors of hidden fields", () => {
  it.each([
    [{ title: "t" }, []],
    [{ title: "t", kind: "video" }, ["/url"]],
    [{ kind: "image" }, ["/title"]],
    [{ title: "t", kind: "image", url: "too long" }, []],
    [{ title: "t", kind: "video", url: "too long" }, ["/url"]],
    [{ title: "t", kind: "image", url: "abc", note: 5 }, []],
    [{ title: "t", kind: "video", url: "abc", note: 5 }, ["/note"]],
    [{ title: "t", kind: "image", x: 1 }, [""]],
  ])("validate %j", (value, want) => {
    expect(Object.keys(validate(object, value))).toEqual(want);
  });

  it("validate decides each list row by itself", () => {
    expect(Object.keys(validate(rows, { items: [{ title: "a" }, { title: "b", kind: "video" }] }))).toEqual(["/items/1/url"]);
  });

  it("a server error left on a hidden field is not one to list elsewhere", () => {
    expect(shownPointers(object, { kind: "image", url: "x" }, { "/fields/url": "bad", "/fields/url/0": "bad" }, "/fields").sort()).toEqual(["/fields/url", "/fields/url/0"]);
  });
});

it("a closed media card says nothing of a hidden file", () => {
  const picture = { type: "object", "x-openholm-widget": "media", properties: { id: { type: "string" }, alt: { type: "string" } }, ...when({ field: "kind", equals: "image" }) };
  const schema = { type: "object", properties: { kind: { type: "string" }, picture } };
  const def = { label: "Clip", group: "media", schema } as unknown as Parameters<typeof mediaSummary>[0];
  const file = { id: "0123456789ab", alt: "A" };
  expect(mediaSummary(def, { kind: "video", picture: file })).toBeNull();
  expect(mediaSummary(def, { kind: "image", picture: file })).not.toBeNull();
});
