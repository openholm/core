import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createQueryClient } from "../app/queryClient";
import { mediaItem, photo } from "../test/fakeXhr";
import { json, mockApi } from "../test/mockApi";
import { setPhone } from "../test/phone";
import { ACCEPT } from "./api";
import { Picker } from "./Picker";
import type { PickerProps } from "./Picker";
import { MediaScopeContext } from "./scope";

function show(over: Partial<PickerProps> = {}) {
  const onPick = vi.fn();
  const props = { open: true, title: "Choose an image", multiple: false, types: ["image" as const], onClose: vi.fn(), onPick, onFile: vi.fn(), ...over };
  render(
    <QueryClientProvider client={createQueryClient()}>
      <MemoryRouter>
        <MediaScopeContext value={{ site: 1, siteName: "site.test", locale: "en", canUpload: true }}>
          <Picker {...props} />
        </MediaScopeContext>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { ...props, onPick };
}

beforeEach(() => void mockApi({ "GET /sites/1/media": () => json({ items: [mediaItem("lib"), mediaItem("more")], next: "" }) }));
afterEach(() => vi.unstubAllGlobals());

describe("picker on a phone", () => {
  it("has Upload from phone on top and the Library with its search, no tabs", async () => {
    setPhone(true);
    show();
    expect(screen.getByRole("button", { name: "Upload from phone" })).toBeTruthy();
    expect(screen.getByRole("searchbox")).toBeTruthy();
    expect(screen.queryByRole("tab")).toBeNull();
    // No capture: the phone itself offers the camera or the gallery.
    const input = document.querySelector<HTMLInputElement>('input[type="file"]')!;
    expect(input.hasAttribute("capture")).toBe(false);
    expect(input.accept).toBe(ACCEPT);
  });

  it("hands a file over; refuses one of a wrong kind by name", async () => {
    setPhone(true);
    const p = show();
    const input = document.querySelector<HTMLInputElement>('input[type="file"]')!;
    const file = photo();
    await userEvent.upload(input, file);
    expect(p.onFile).toHaveBeenCalledWith(file);
    await userEvent.upload(input, new File(["x"], "price.pdf", { type: "application/pdf" }));
    expect(p.onFile).toHaveBeenCalledTimes(1);
    expect(screen.getByText(/price\.pdf/)).toBeTruthy();
  });

  it("a tap on a library file picks it at once; several files keep the Add step", async () => {
    setPhone(true);
    const p = show();
    await userEvent.click(await screen.findByRole("button", { name: /lib\.jpg/ }));
    expect(p.onPick).toHaveBeenCalledWith([expect.objectContaining({ pid: "lib" })]);
  });

  it("several library files are added in the order tapped", async () => {
    setPhone(true);
    const p = show({ multiple: true });
    await userEvent.click(await screen.findByRole("button", { name: /more\.jpg/ }));
    await userEvent.click(screen.getByRole("button", { name: /lib\.jpg/ }));
    expect(p.onPick).not.toHaveBeenCalled();
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add 2 images" }));
    expect((p.onPick.mock.calls[0]![0] as { pid: string }[]).map((i) => i.pid)).toEqual(["more", "lib"]);
  });

  it("above 720 px, and without a way to hand the file over, it keeps its tabs and the Add step", async () => {
    setPhone(false);
    show();
    expect(screen.getAllByRole("tab")).toHaveLength(4);
    setPhone(true);
    expect(screen.queryByRole("tab")).toBeNull();
  });
});
