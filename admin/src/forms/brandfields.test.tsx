import { createEvent, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { ImageFileField } from "./ImageFileField";
import { renderForm } from "../test/renderForm";

// The appearance settings' fields (core/settings/core.go).
const colour = { type: "string", default: "", pattern: "^$|^#[0-9a-fA-F]{6}$", "x-openholm-widget": "color" };
const image = (maxBytes: number) => ({
  type: "object",
  additionalProperties: false,
  required: ["data"],
  properties: { data: { type: "string", maxLength: 140000 } },
  "x-openholm-widget": "image-file",
  "x-openholm-image": { maxBytes, types: ["image/png", "image/webp", "image/svg+xml"], maxSide: 256 },
});

const colours = {
  type: "object",
  properties: {
    accent: { ...colour, title: "Accent colour", "x-openholm-derive": true },
    accentDark: { ...colour, title: "Dark accent colour" },
  },
};
const images = (maxBytes = 102400) => ({ type: "object", properties: { logo: { ...image(maxBytes), title: "Logo" } } });

const svg = (bytes = 0) => new File([`<svg xmlns="http://www.w3.org/2000/svg"/>${" ".repeat(bytes)}`], "logo.svg", { type: "image/svg+xml" });
const fileInput = (c: HTMLElement) => c.querySelector<HTMLInputElement>('input[type="file"]')!;

describe("colour field", () => {
  it("typed hex is the value", async () => {
    const { onValue } = renderForm({ schema: colours });
    await userEvent.type(screen.getByRole("textbox", { name: "Dark accent colour" }), "#1d3557");
    expect(onValue).toHaveBeenLastCalledWith({ accentDark: "#1d3557" });
    // Clearing the text removes the value.
    await userEvent.clear(screen.getByRole("textbox", { name: "Dark accent colour" }));
    expect(onValue).toHaveBeenLastCalledWith({});
  });

  it("the native picker sets the value", async () => {
    const { onValue, container } = renderForm({ schema: colours });
    const picker = container.querySelector<HTMLInputElement>('input[type="color"]')!;
    // jsdom has no picker dialog: the change event is what the browser fires.
    fireEvent.change(picker, { target: { value: "#ffd600" } });
    expect(onValue).toHaveBeenLastCalledWith({ accent: "#ffd600" });
  });

  it("shows the error of the core path", () => {
    renderForm({ schema: colours, initial: { accent: "#12" }, errors: { "/accent": "This value has the wrong format." } });
    expect(screen.getByRole("textbox", { name: "Accent colour" }).getAttribute("aria-invalid")).toBe("true");
    expect(screen.getByText("This value has the wrong format.")).toBeTruthy();
  });

  it("derive: both previews, and the contrast note under the card that changed", () => {
    renderForm({ schema: colours, initial: { accent: "#ffd600" } });
    expect(screen.getByRole("group", { name: "Light preview" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "Dark preview" })).toBeTruthy();
    const note = screen.getAllByText("Adjusted for contrast");
    expect(note).toHaveLength(1);
    expect(note[0]!.closest('[role="group"]')?.getAttribute("aria-label")).toBe("Light preview");
  });

  it("no derive flag, or nothing set: no previews", () => {
    const plain = { type: "object", properties: { accent: { ...colour, title: "Accent colour" } } };
    const view = renderForm({ schema: plain, initial: { accent: "#ffd600" } });
    expect(screen.queryByRole("group", { name: "Light preview" })).toBeNull();
    view.unmount();
    renderForm({ schema: colours, initial: {} });
    expect(screen.queryByRole("group", { name: "Light preview" })).toBeNull();
  });

  it("a half-typed hex keeps the last previews", async () => {
    renderForm({ schema: colours, initial: {} });
    const box = screen.getByRole("textbox", { name: "Accent colour" });
    await userEvent.type(box, "#1d3557");
    expect(screen.getByRole("group", { name: "Light preview" })).toBeTruthy();
    await userEvent.type(box, "{Backspace}{Backspace}{Backspace}");
    expect((box as HTMLInputElement).value).toBe("#1d3");
    expect(screen.getByRole("group", { name: "Light preview" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "Dark preview" })).toBeTruthy();
    // Clearing the text does remove them.
    await userEvent.clear(box);
    expect(screen.queryByRole("group", { name: "Light preview" })).toBeNull();
  });

  it("the sibling dark accent changes the dark preview", () => {
    renderForm({ schema: colours, initial: { accent: "#1d3557", accentDark: "#ffd600" } });
    const dark = screen.getByRole("group", { name: "Dark preview" });
    expect(dark.querySelector<HTMLElement>("[data-sample='link']")!.style.getPropertyValue("--preview-accent")).toBe("#ffd600");
  });
});

describe("image file field", () => {
  it("a chosen SVG becomes a data URL; the size shows against the limit; Remove clears it", async () => {
    const { onValue, container } = renderForm({ schema: images() });
    await userEvent.upload(fileInput(container), svg());
    await waitFor(() => expect(onValue).toHaveBeenLastCalledWith({ logo: { data: expect.stringMatching(/^data:image\/svg\+xml;base64,[A-Za-z0-9+/=]+$/) } }));
    expect(await screen.findByText("1 KB of 100 KB")).toBeTruthy();
    expect(screen.getByAltText("Preview on a light background")).toBeTruthy();
    expect(screen.getByAltText("Preview on a dark background")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(onValue).toHaveBeenLastCalledWith({});
    expect(screen.queryByRole("button", { name: "Remove" })).toBeNull();
  });

  it("a file over the limit: error text, value unchanged", async () => {
    const { onValue, container } = renderForm({ schema: images(2048) });
    await userEvent.upload(fileInput(container), svg(3000));
    expect(await screen.findByText("The file is 3 KB; the limit is 2 KB.")).toBeTruthy();
    expect(onValue).not.toHaveBeenCalled();
  });

  it("a file of another type: error text, value unchanged", async () => {
    const { onValue, container } = renderForm({ schema: images() });
    const user = userEvent.setup({ applyAccept: false });
    await user.upload(fileInput(container), new File(["GIF89a"], "a.gif", { type: "image/gif" }));
    expect(await screen.findByText("Use a PNG, WebP or SVG file.")).toBeTruthy();
    expect(onValue).not.toHaveBeenCalled();
  });

  it("shows the core error of the field and of its data", () => {
    const view = renderForm({ schema: images(), errors: { "/logo": "Logo is not a valid image." } });
    expect(screen.getByText("Logo is not a valid image.")).toBeTruthy();
    view.unmount();
    renderForm({ schema: images(), initial: { logo: { data: "data:image/png;base64,AAAA" } }, errors: { "/logo/data": "Logo is too long." } });
    expect(screen.getByText("Logo is too long.")).toBeTruthy();
  });

  const rules = { maxBytes: 102400, types: ["image/svg+xml"], maxSide: 256 };
  const bare = (onChange: (v: unknown) => void, readOnly = false) => (
    <ImageFileField label="Logo" required={false} value={undefined} onChange={onChange} pointer="/logo" readOnly={readOnly} image={rules} />
  );

  it("a file read while the form changed calls the newest onChange", async () => {
    const first = vi.fn();
    const second = vi.fn();
    const { container, rerender } = render(bare(first));
    // The change is fired and the form re-renders before the file has been read.
    fireEvent.change(fileInput(container), { target: { files: [svg()] } });
    rerender(bare(second));
    await waitFor(() => expect(second).toHaveBeenCalledWith({ data: expect.stringMatching(/^data:image\/svg\+xml;base64,/) }));
    expect(first).not.toHaveBeenCalled();
  });

  it("a drop on a read-only zone is taken from the browser and does nothing", () => {
    const onChange = vi.fn();
    const { container } = render(bare(onChange, true));
    const zone = container.querySelector("input[type=file]")!.parentElement!;
    const over = createEvent.dragOver(zone);
    fireEvent(zone, over);
    expect(over.defaultPrevented).toBe(true);
    const drop = createEvent.drop(zone, { dataTransfer: { files: [svg()] } });
    fireEvent(zone, drop);
    expect(drop.defaultPrevented).toBe(true);
    expect(onChange).not.toHaveBeenCalled();
  });
});
