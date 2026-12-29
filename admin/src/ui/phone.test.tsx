import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import type { ReactNode } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { setPhone } from "../test/phone";
import { ConfirmDialog, Menu, Modal, Repeater, Table } from "./index";
import { Sheet } from "./Sheet";
import { useCloseWatcher } from "./useCloseWatcher";
import { useKeyboardInset } from "./useKeyboardInset";
import { usePhone } from "./usePhone";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("phone mode", () => {
  it("follows the width", () => {
    function Probe() {
      return <p>{usePhone() ? "phone" : "desktop"}</p>;
    }
    setPhone(true);
    render(<Probe />);
    expect(screen.getByText("phone")).toBeTruthy();
    setPhone(false);
    expect(screen.getByText("desktop")).toBeTruthy();
  });
});

describe("menus on a phone", () => {
  const items = (pick = vi.fn()) => [
    { id: "a", label: "Rename", onSelect: pick },
    { id: "b", label: "Delete…", danger: true, onSelect: vi.fn() },
  ];

  it("open as a sheet with the same items, and picking one closes it", async () => {
    setPhone(true);
    const pick = vi.fn();
    render(<Menu label="More" items={items(pick)} header={<p>Languages</p>} />);
    await userEvent.click(screen.getByRole("button", { name: "More" }));
    const menu = screen.getByRole("menu", { name: "More" });
    const sheet = menu.closest("[data-sheet]");
    expect(sheet).toBeTruthy();
    expect(within(sheet as HTMLElement).getByText("Languages")).toBeTruthy();
    expect(within(menu).getAllByRole("menuitem").map((el) => el.textContent)).toEqual(["Rename", "Delete…"]);
    await userEvent.click(within(menu).getByRole("menuitem", { name: "Rename" }));
    expect(pick).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("close on a tap beside the sheet, with focus back on the button", async () => {
    setPhone(true);
    render(<Menu label="More" items={items()} />);
    await userEvent.click(screen.getByRole("button", { name: "More" }));
    await userEvent.click(document.querySelector("[data-scrim]")!);
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "More" }));
  });

  it("are no sheet above 720 px, and the header is not drawn", async () => {
    setPhone(false);
    render(<Menu label="More" items={items()} header={<p>Languages</p>} />);
    await userEvent.click(screen.getByRole("button", { name: "More" }));
    expect(screen.getByRole("menu", { name: "More" }).closest("[data-sheet]")).toBeNull();
    expect(screen.queryByText("Languages")).toBeNull();
  });
});

describe("Sheet", () => {
  function Host() {
    const [open, setOpen] = useState(false);
    return (
      <>
        <button onClick={() => setOpen(true)}>Open</button>
        {open && (
          <Sheet label="Sections" onClose={() => setOpen(false)}>
            <a href="/x">Pages</a>
          </Sheet>
        )}
      </>
    );
  }

  it("takes focus, closes on Escape and gives focus back", async () => {
    render(<Host />);
    await userEvent.click(screen.getByRole("button", { name: "Open" }));
    const sheet = screen.getByRole("dialog", { name: "Sections" });
    expect(sheet.contains(document.activeElement)).toBe(true);
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Open" }));
  });
});

describe("dialogs on a phone", () => {
  it("a form dialog fills the screen, a confirm does not", () => {
    setPhone(true);
    const { rerender } = render(
      <Modal open title="Invite" onClose={() => {}}>
        <input aria-label="Name" />
      </Modal>,
    );
    expect(screen.getByRole("dialog", { name: "Invite" }).dataset["phone"]).toBe("screen");
    rerender(<ConfirmDialog open title="Sure?" message="Really" confirmLabel="Delete" onResolve={() => {}} />);
    expect(screen.getByRole("dialog", { name: "Sure?" }).dataset["phone"]).toBe("dialog");
    setPhone(false);
    expect(screen.getByRole("dialog", { name: "Sure?" }).dataset["phone"]).toBeUndefined();
  });
});

describe("repeater on a phone", () => {
  const list = (onChange: (v: string[]) => void) => (
    <Repeater items={["Tea", "Coffee"]} getKey={(v) => v} getLabel={(v) => v} renderItem={(v) => <span>{v}</span>} onChange={onChange} onAdd={() => {}} addLabel="Add" />
  );

  it("deleting an item asks first and names it; Cancel keeps it", async () => {
    setPhone(true);
    const onChange = vi.fn();
    render(list(onChange));
    await userEvent.click(screen.getByRole("button", { name: "Delete Tea" }));
    const dialog = screen.getByRole("dialog", { name: "Delete Tea?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(onChange).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "Delete Tea" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete" }));
    expect(onChange).toHaveBeenCalledWith(["Coffee"]);
  });

  it.each([true, false])("deleting one of several items with the same key leaves the others (phone: %s)", async (phone) => {
    setPhone(phone);
    const onChange = vi.fn();
    // A list of plain texts has no keys of its own (forms/fields.tsx).
    render(<Repeater items={["Tea", "Coffee", "Milk"]} getKey={() => -1} getLabel={(v) => v} renderItem={(v) => <span>{v}</span>} onChange={onChange} onAdd={() => {}} addLabel="Add" />);
    await userEvent.click(screen.getByRole("button", { name: "Delete Coffee" }));
    if (phone) await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete" }));
    expect(onChange).toHaveBeenCalledWith(["Tea", "Milk"]);
  });

  const titled = (renderItem: (v: string) => ReactNode) => (
    <Repeater
      items={["Tea", "Coffee"]}
      getKey={(v) => v}
      getLabel={(v) => v}
      getTitle={(_, i) => `Item ${i + 1}`}
      renderItem={renderItem}
      onChange={() => {}}
      onAdd={() => {}}
      addLabel="Add"
    />
  );
  const comesBefore = (a: Element, b: Element) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;

  it("an item starts with its name and its buttons", () => {
    setPhone(true);
    render(titled((v) => <span>{v}</span>));
    expect(screen.getByText("Item 1")).toBeTruthy();
    expect(comesBefore(screen.getByRole("button", { name: "Delete Tea" }), screen.getByText("Tea"))).toBe(true);
    setPhone(false);
    expect(screen.queryByText("Item 1")).toBeNull();
    expect(comesBefore(screen.getByText("Tea"), screen.getByRole("button", { name: "Delete Tea" }))).toBe(true);
  });

  it("a moved item keeps the focus, on its other arrow when it can go no further", async () => {
    setPhone(true);
    function Host() {
      const [items, setItems] = useState(["Tea", "Coffee", "Milk"]);
      return <Repeater items={items} getKey={(v) => v} getLabel={(v) => v} renderItem={(v) => <span>{v}</span>} onChange={setItems} onAdd={() => {}} addLabel="Add" />;
    }
    render(<Host />);
    const focus = () => document.activeElement?.getAttribute("aria-label");
    await userEvent.click(screen.getByRole("button", { name: "Move Tea down" }));
    expect(focus()).toBe("Move Tea down");
    await userEvent.click(screen.getByRole("button", { name: "Move Tea down" }));
    expect(focus()).toBe("Move Tea up");
  });

  it("turning the phone keeps the typed text and the focus", async () => {
    setPhone(true);
    render(titled((v) => <input aria-label={v} />));
    const input = screen.getByRole("textbox", { name: "Tea" }) as HTMLInputElement;
    await userEvent.type(input, "abc");
    setPhone(false);
    expect(screen.getByRole("textbox", { name: "Tea" })).toBe(input);
    expect(input.value).toBe("abc");
    expect(document.activeElement).toBe(input);
  });

  it("above 720 px an item is deleted at once", async () => {
    setPhone(false);
    const onChange = vi.fn();
    render(list(onChange));
    await userEvent.click(screen.getByRole("button", { name: "Delete Tea" }));
    expect(onChange).toHaveBeenCalledWith(["Coffee"]);
  });
});

describe("keyboard inset", () => {
  it("is the part of the fixed box the keyboard covers, and 0 for the browser's own bars and a zoomed page", () => {
    const vv = Object.assign(new EventTarget(), { height: 761, offsetTop: 0, scale: 1 });
    vi.stubGlobal("visualViewport", vv);
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(761);
    function Probe() {
      return <output>{useKeyboardInset()}</output>;
    }
    render(<Probe />);
    const read = () => screen.getByRole("status").textContent;
    const set = (next: Partial<typeof vv>) =>
      act(() => {
        Object.assign(vv, next);
        vv.dispatchEvent(new Event("resize"));
      });
    expect(read()).toBe("0");
    set({ height: 355, offsetTop: 30 });
    expect(read()).toBe("376");
    set({ height: 700, offsetTop: 0 });
    expect(read()).toBe("0");
    set({ height: 380, scale: 2 });
    expect(read()).toBe("0");
  });
});

describe("close watcher", () => {
  it("closes on the system Back where the browser has one, and is let go of when closed", () => {
    const made: { onclose: (() => void) | null; destroy: () => void }[] = [];
    vi.stubGlobal(
      "CloseWatcher",
      class {
        onclose: (() => void) | null = null;
        destroy = vi.fn();
        constructor() {
          made.push(this);
        }
      },
    );
    const onClose = vi.fn();
    function Probe({ open }: { open: boolean }) {
      useCloseWatcher(open, onClose);
      return null;
    }
    const { rerender } = render(<Probe open={false} />);
    expect(made).toHaveLength(0);
    rerender(<Probe open />);
    act(() => made[0]!.onclose?.());
    expect(onClose).toHaveBeenCalledTimes(1);
    rerender(<Probe open={false} />);
    expect(made.at(-1)!.destroy).toHaveBeenCalled();
  });
});

describe("table on a phone", () => {
  it("a row's lines all stand under its title; a single line is cut", () => {
    setPhone(true);
    const rows = [
      { id: 1, title: "Many", lines: ["first", "second"] },
      { id: 2, title: "One", line: "only" },
    ];
    render(<Table label="Rows" columns={[]} rows={rows} getKey={(r) => r.id} phoneRow={({ id: _, ...row }) => row} />);
    const many = screen.getByText("Many").closest("li")!;
    expect(within(many).getByText("first").parentElement).toBe(within(many).getByText("second").parentElement);
    expect(within(many).getByText("first").parentElement!.className).toContain("phoneLines");
    expect(screen.getByText("only").className).toContain("phoneLine");
    expect(screen.getByText("only").closest("li")!.innerHTML).not.toContain("phoneLines");
  });

  const columns = [{ key: "n", header: "Name", render: (r: string) => r }];
  const table = (extra = {}) => (
    <MemoryRouter>
      <Table label="People" columns={columns} rows={["Alex", "Olena"]} getKey={(r) => r} {...extra} />
    </MemoryRouter>
  );

  it("draws named rows as one button or link each, with the row's menu beside it", async () => {
    setPhone(true);
    const onSelect = vi.fn();
    const rowActions = () => [{ id: "x", label: "Remove", onSelect: vi.fn() }];
    render(
      table({
        rowActions,
        rowLabel: (r: string) => r,
        phoneRow: (r: string) => (r === "Alex" ? { title: r, line: "Editor", onSelect } : { title: r, status: "Active", to: "/o" }),
      }),
    );
    const list = screen.getByRole("list", { name: "People" });
    expect(screen.queryByRole("table")).toBeNull();
    await userEvent.click(within(list).getByRole("button", { name: /Alex.*Editor/ }));
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(within(list).getByRole("link", { name: /Olena.*Active/ }).getAttribute("href")).toBe("/o");
    expect(within(list).getByRole("button", { name: "Actions for Olena" })).toBeTruthy();
  });

  it("shows what stands for no rows", () => {
    setPhone(true);
    render(table({ rows: [], empty: <p>Nobody</p>, phoneRow: (r: string) => ({ title: r }) }));
    expect(screen.getByText("Nobody")).toBeTruthy();
  });

  it("shows what stands for no rows also without a named row, in place of the wide table", () => {
    setPhone(true);
    render(table({ rows: [], empty: <p>Nobody</p> }));
    expect(screen.getByText("Nobody")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("keeps its table without a named row, and above 720 px", () => {
    setPhone(true);
    const { rerender } = render(table());
    expect(screen.getByRole("table", { name: "People" })).toBeTruthy();
    setPhone(false);
    rerender(table({ phoneRow: (r: string) => ({ title: r }) }));
    expect(screen.getByRole("table", { name: "People" })).toBeTruthy();
  });
});
