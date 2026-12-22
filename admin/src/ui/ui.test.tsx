import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  Avatar,
  Breadcrumbs,
  Button,
  Checkbox,
  CodeBlock,
  ConfirmDialog,
  EmptyState,
  InlineAlert,
  ContextMenu,
  Menu,
  Modal,
  Repeater,
  Segmented,
  Select,
  Skeleton,
  StatusPill,
  Switch,
  Table,
  Tabs,
  TextArea,
  TextField,
  Toast,
  ToastProvider,
  useConfirm,
  useToast,
} from "./index";

afterEach(() => {
  vi.useRealTimers();
});

describe("Button", () => {
  it("disabled does not fire onClick", async () => {
    const onClick = vi.fn();
    render(
      <Button disabled onClick={onClick}>
        Publish
      </Button>,
    );
    await userEvent.click(screen.getByRole("button", { name: "Publish" }));
    expect(onClick).not.toHaveBeenCalled();
  });

  it("loading blocks a second click and marks itself busy", async () => {
    const onClick = vi.fn();
    render(
      <Button loading loadingLabel="Publishing…" onClick={onClick}>
        Publish
      </Button>,
    );
    const button = screen.getByRole("button", { name: "Publishing…" });
    expect(button.getAttribute("aria-busy")).toBe("true");
    await userEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
  });

  it("fires onClick when enabled", async () => {
    const onClick = vi.fn();
    render(<Button onClick={onClick}>Save now</Button>);
    await userEvent.click(screen.getByRole("button", { name: "Save now" }));
    expect(onClick).toHaveBeenCalledOnce();
  });
});

describe("Field", () => {
  it("marks invalid input with the error text", () => {
    render(<TextField label="Title" hint="Shown in lists." error="Add a title." />);
    const input = screen.getByLabelText("Title");
    expect(input.getAttribute("aria-invalid")).toBe("true");
    const ids = (input.getAttribute("aria-describedby") ?? "").split(" ");
    const described = ids.map((id) => document.getElementById(id)?.textContent);
    expect(described).toContain("Add a title.");
    expect(described).toContain("Shown in lists.");
  });

  it("leaves a valid input without aria-invalid", () => {
    render(<TextField label="Title" hint="Shown in lists." />);
    const input = screen.getByLabelText("Title");
    expect(input.getAttribute("aria-invalid")).toBeNull();
    const id = input.getAttribute("aria-describedby") ?? "";
    expect(document.getElementById(id)?.textContent).toBe("Shown in lists.");
  });

  it("TextArea shows a character counter", () => {
    render(<TextArea label="Summary" maxLength={160} defaultValue="Hello" />);
    expect(screen.getByText("5 / 160")).toBeTruthy();
  });

  it("TextArea counts characters as the server does: an emoji is one", () => {
    render(<TextArea label="Note" maxLength={5} value="😀😀" onChange={() => {}} />);
    expect(screen.getByText("2 / 5")).toBeTruthy();
  });

  it("TextArea counts an uncontrolled emoji as one", () => {
    render(<TextArea label="Note" maxLength={5} defaultValue="😀" />);
    expect(screen.getByText("1 / 5")).toBeTruthy();
    fireEvent.change(screen.getByRole("textbox", { name: "Note" }), { target: { value: "😀a😀" } });
    expect(screen.getByText("3 / 5")).toBeTruthy();
  });
});

describe("Modal", () => {
  it("pads its body in both sizes unless the content lays out its own panes", () => {
    const body = (props: { size?: "wide"; flush?: boolean }) => {
      const { unmount } = render(
        <Modal open title="T" onClose={() => {}} {...props}>
          <p>content</p>
        </Modal>,
      );
      const names = screen.getByText("content").parentElement!.className;
      unmount();
      return names;
    };
    expect(body({})).not.toContain("flush");
    expect(body({ size: "wide" })).not.toContain("flush");
    expect(body({ size: "wide", flush: true })).toContain("flush");
  });

  function Harness({ onClose }: { onClose?: () => void }) {
    const [open, setOpen] = useState(false);
    return (
      <>
        <button onClick={() => setOpen(true)}>Open</button>
        <Modal
          open={open}
          title="Add language"
          onClose={() => {
            onClose?.();
            setOpen(false);
          }}
          footer={<Button>Create draft</Button>}
        >
          <button>First</button>
          <button>Second</button>
        </Modal>
      </>
    );
  }

  it("traps focus and closes on Escape", async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(<Harness onClose={onClose} />);
    const opener = screen.getByRole("button", { name: "Open" });
    await user.click(opener);

    const dialog = screen.getByRole("dialog", { name: "Add language" });
    expect(dialog.getAttribute("aria-modal")).toBe("true");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "First" }));

    // Tab from the last control wraps to the first one, Shift+Tab goes back.
    screen.getByRole("button", { name: "Create draft" }).focus();
    await user.tab();
    expect(dialog.contains(document.activeElement)).toBe(true);
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Close" }));
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Create draft" }));

    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledOnce();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(opener);
  });
});

describe("ConfirmDialog", () => {
  it("resolves true on confirm", async () => {
    const user = userEvent.setup();
    let result: boolean | undefined;
    function Harness() {
      const { confirm, dialog } = useConfirm();
      return (
        <>
          <button
            onClick={async () => {
              result = await confirm({
                title: "Move to trash?",
                message: "The post can be restored.",
                confirmLabel: "Move to trash",
                destructive: true,
              });
            }}
          >
            Ask
          </button>
          {dialog}
        </>
      );
    }
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: "Ask" }));
    // A destructive confirm starts on Cancel, never on the destructive button.
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("button", { name: "Move to trash" }));
    expect(result).toBe(true);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("resolves false on cancel and on Escape", async () => {
    const user = userEvent.setup();
    const onResolve = vi.fn();
    render(
      <ConfirmDialog open title="Discard?" message="Gone." confirmLabel="Discard" onResolve={onResolve} />,
    );
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onResolve).toHaveBeenLastCalledWith(false);
    await user.keyboard("{Escape}");
    expect(onResolve).toHaveBeenLastCalledWith(false);
  });
});

describe("useConfirm", () => {
  it("useConfirm resolves false on a second call and on unmount", async () => {
    let confirm: ReturnType<typeof useConfirm>["confirm"] = async () => true;
    function Harness() {
      const c = useConfirm();
      confirm = c.confirm;
      return <>{c.dialog}</>;
    }
    const { unmount } = render(<Harness />);
    const opts = { title: "Sure?", message: "Gone.", confirmLabel: "Do it" };
    let first: boolean | undefined;
    let second: boolean | undefined;
    act(() => {
      void confirm(opts).then((v) => (first = v));
    });
    await screen.findByRole("dialog", { name: "Sure?" });
    act(() => {
      void confirm({ ...opts, title: "Again?" }).then((v) => (second = v));
    });
    await screen.findByRole("dialog", { name: "Again?" });
    // The superseded promise settles with false; the newer one is still pending.
    await vi.waitFor(() => expect(first).toBe(false));
    expect(second).toBeUndefined();

    unmount();
    await vi.waitFor(() => expect(second).toBe(false));
  });
});

describe("Menu", () => {
  it("moves with arrow keys", async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(
      <Menu
        label="Document actions"
        items={[
          { id: "dup", label: "Duplicate", onSelect: vi.fn() },
          { id: "hist", label: "History", onSelect },
          { id: "trash", label: "Move to trash", danger: true, onSelect: vi.fn() },
        ]}
      />,
    );
    const trigger = screen.getByRole("button", { name: "Document actions" });
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    await user.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");

    const items = screen.getAllByRole("menuitem");
    expect(document.activeElement).toBe(items[0]);
    await user.keyboard("{ArrowDown}");
    expect(document.activeElement).toBe(items[1]);
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(document.activeElement).toBe(items[0]); // wraps
    await user.keyboard("{ArrowUp}");
    expect(document.activeElement).toBe(items[2]);

    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(trigger);

    // Enter on an item selects it, closes the menu and returns focus.
    await user.keyboard("{ArrowDown}");
    await user.keyboard("{ArrowDown}");
    await user.keyboard("{Enter}");
    expect(onSelect).toHaveBeenCalledOnce();
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });
});

describe("Menu item hint", () => {
  it("menu item shows its hint", async () => {
    const user = userEvent.setup();
    render(<Menu label="Tabs" items={[{ id: "a", label: "About me", hint: "uk", onSelect: vi.fn() }]} />);
    await user.click(screen.getByRole("button", { name: "Tabs" }));
    const item = screen.getByRole("menuitem", { name: /About me/ });
    expect(item.textContent).toContain("uk");
  });
});

describe("ContextMenu", () => {
  afterEach(() => vi.restoreAllMocks());

  it("context menu opens at the point", () => {
    render(<ContextMenu at={{ x: 100, y: 50 }} label="Tab actions" items={[{ id: "close", label: "Close", onSelect: vi.fn() }, { id: "copy", label: "Copy link", onSelect: vi.fn() }]} onClose={vi.fn()} />);
    const menu = screen.getByRole("menu", { name: "Tab actions" });
    expect(menu.style.left).toBe("100px");
    expect(document.activeElement).toBe(screen.getAllByRole("menuitem")[0]);
  });

  it("context menu is closed without a point", () => {
    render(<ContextMenu at={null} label="Tab actions" items={[{ id: "close", label: "Close", onSelect: vi.fn() }]} onClose={vi.fn()} />);
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("context menu closes on Escape and outside click", async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    const { rerender } = render(
      <div>
        <button type="button">outside</button>
        <ContextMenu at={{ x: 10, y: 10 }} label="Tab actions" items={[{ id: "close", label: "Close", onSelect: vi.fn() }]} onClose={onClose} />
      </div>,
    );
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
    rerender(
      <div>
        <button type="button">outside</button>
        <ContextMenu at={{ x: 12, y: 10 }} label="Tab actions" items={[{ id: "close", label: "Close", onSelect: vi.fn() }]} onClose={onClose} />
      </div>,
    );
    await user.click(screen.getByRole("button", { name: "outside" }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it("context menu item runs and closes", async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    const onSelect = vi.fn();
    render(<ContextMenu at={{ x: 10, y: 10 }} label="Tab actions" items={[{ id: "close", label: "Close", onSelect }]} onClose={onClose} />);
    await user.click(screen.getByRole("menuitem", { name: "Close" }));
    expect(onSelect).toHaveBeenCalledOnce();
    expect(onClose).toHaveBeenCalledOnce();
  });
});

describe("Menu placement", () => {
  const rectOf = (left: number, top: number, width: number, height: number) =>
    ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON: () => ({}) }) as DOMRect;

  // Trigger rect is mutable so a test can move it; the popover is 200 x 120.
  function mockLayout(trigger: { left: number; top: number }) {
    const pos = { ...trigger };
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
      if (this.getAttribute("role") === "menu") return rectOf(0, 0, 200, 120);
      if (this.getAttribute("aria-haspopup") === "menu") return rectOf(pos.left, pos.top, 24, 24);
      return rectOf(0, 0, 0, 0);
    });
    return pos;
  }

  function renderRow(align?: "start" | "end") {
    render(
      <div data-testid="row" style={{ overflow: "hidden" }}>
        <Menu label="Row actions" align={align} items={[{ id: "a", label: "Edit", onSelect: vi.fn() }]} />
      </div>,
    );
    return screen.getByRole("button", { name: "Row actions" });
  }

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("menu renders in a portal on body", async () => {
    mockLayout({ left: 100, top: 100 });
    const trigger = renderRow();
    await userEvent.setup().click(trigger);
    const menu = screen.getByRole("menu");
    expect(menu.parentElement).toBe(document.body);
    expect(screen.getByTestId("row").contains(menu)).toBe(false);
    expect(menu.style.position).toBe("fixed");
    // Below the trigger, end edge aligned: 100 + 24 + 4, 124 - 200 clamps to the 8 px margin.
    expect(menu.style.top).toBe("128px");
    expect(menu.style.left).toBe("8px");
  });

  it("menu inside a dialog is portaled into that dialog, above it", async () => {
    mockLayout({ left: 400, top: 100 });
    render(
      <div role="dialog" aria-modal="true" aria-label="Files" data-testid="dlg">
        <Menu label="Row actions" items={[{ id: "a", label: "Edit", onSelect: vi.fn() }]} />
      </div>,
    );
    await userEvent.setup().click(screen.getByRole("button", { name: "Row actions" }));
    const menu = screen.getByRole("menu");
    expect(menu.parentElement).not.toBe(document.body);
    expect(screen.getByTestId("dlg").contains(menu)).toBe(true);
    expect(menu.className).toContain("aboveModal");
    expect(menu.style.position).toBe("fixed");
  });

  it("menu outside a dialog stays on body without the aboveModal class", async () => {
    mockLayout({ left: 400, top: 100 });
    await userEvent.setup().click(renderRow());
    const menu = screen.getByRole("menu");
    expect(menu.parentElement).toBe(document.body);
    expect(menu.className).not.toContain("aboveModal");
  });

  it("menu flips above when no space below", async () => {
    // Viewport is 768 px high: 4 px below the trigger, 736 above.
    mockLayout({ left: 400, top: 740 });
    const trigger = renderRow();
    await userEvent.setup().click(trigger);
    const menu = screen.getByRole("menu");
    expect(parseFloat(menu.style.top)).toBeLessThan(740);
    expect(parseFloat(menu.style.top) + 120).toBeLessThanOrEqual(740);
  });

  it("menu stays end-aligned and inside the viewport", async () => {
    mockLayout({ left: 996, top: 100 });
    const trigger = renderRow("end");
    await userEvent.setup().click(trigger);
    const menu = screen.getByRole("menu");
    // End edge of the trigger (1020) minus the width, then clamped to innerWidth - 8.
    expect(parseFloat(menu.style.left) + 200).toBeLessThanOrEqual(window.innerWidth - 8);
    expect(parseFloat(menu.style.left)).toBeGreaterThanOrEqual(8);
  });

  it("start-aligned menu near the right edge is clamped inside the viewport", async () => {
    mockLayout({ left: 996, top: 100 });
    const trigger = renderRow("start");
    await userEvent.setup().click(trigger);
    const menu = screen.getByRole("menu");
    expect(parseFloat(menu.style.left) + 200).toBeLessThanOrEqual(window.innerWidth - 8);
  });

  it("menu follows the trigger on scroll and resize", async () => {
    const pos = mockLayout({ left: 400, top: 100 });
    const trigger = renderRow("start");
    await userEvent.setup().click(trigger);
    const menu = screen.getByRole("menu");
    expect(menu.style.top).toBe("128px");
    pos.top = 200;
    act(() => {
      fireEvent.scroll(document.body);
    });
    expect(menu.style.top).toBe("228px");
    pos.top = 300;
    act(() => {
      fireEvent(window, new Event("resize"));
    });
    expect(menu.style.top).toBe("328px");
  });

  it("outside click closes it, click inside the portal does not", async () => {
    mockLayout({ left: 400, top: 100 });
    const user = userEvent.setup();
    const trigger = renderRow();
    await user.click(trigger);
    fireEvent.mouseDown(screen.getByRole("menu"));
    expect(screen.queryByRole("menu")).not.toBeNull();
    fireEvent.mouseDown(document.body);
    expect(screen.queryByRole("menu")).toBeNull();
  });
});

describe("Repeater", () => {
  const items = [
    { id: "a", label: "Documentation" },
    { id: "b", label: "Live demo" },
    { id: "c", label: "Changelog" },
  ];

  it("moves an item down", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(
      <Repeater
        items={items}
        getKey={(i) => i.id}
        getLabel={(i) => i.label}
        renderItem={(i) => <span>{i.label}</span>}
        onChange={onChange}
        onAdd={vi.fn()}
        addLabel="Add link"
      />,
    );
    await user.click(screen.getByRole("button", { name: "Move Live demo down" }));
    expect(onChange).toHaveBeenCalledWith([items[0], items[2], items[1]]);
  });

  it("disables the edges, deletes, and stops adding at max", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const onAdd = vi.fn();
    render(
      <Repeater
        items={items}
        getKey={(i) => i.id}
        getLabel={(i) => i.label}
        renderItem={(i) => <span>{i.label}</span>}
        onChange={onChange}
        onAdd={onAdd}
        addLabel="Add link"
        max={3}
      />,
    );
    expect(screen.getByRole("button", { name: "Move Documentation up" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "Move Changelog down" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "Add link" }).hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("button", { name: "Delete Live demo" }));
    expect(onChange).toHaveBeenCalledWith([items[0], items[2]]);
    expect(onAdd).not.toHaveBeenCalled();
  });
});

describe("Toast", () => {
  it("disappears after its timeout", () => {
    vi.useFakeTimers();
    function Harness() {
      const { push } = useToast();
      return <button onClick={() => push({ message: "Saved as a new draft", timeout: 1000 })}>Save</button>;
    }
    render(
      <ToastProvider>
        <Harness />
      </ToastProvider>,
    );
    act(() => {
      screen.getByRole("button", { name: "Save" }).click();
    });
    expect(screen.getByRole("status").textContent).toContain("Saved as a new draft");
    act(() => {
      vi.advanceTimersByTime(999);
    });
    expect(screen.queryByRole("status")).not.toBeNull();
    act(() => {
      vi.advanceTimersByTime(2);
    });
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("calls onDismiss after the timeout, and never when timeout is 0", () => {
    vi.useFakeTimers();
    const onDismiss = vi.fn();
    const { rerender } = render(<Toast message="Link copied" timeout={500} onDismiss={onDismiss} />);
    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(onDismiss).toHaveBeenCalledOnce();

    const sticky = vi.fn();
    rerender(<Toast message="Couldn’t save" tone="error" timeout={0} onDismiss={sticky} />);
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(sticky).not.toHaveBeenCalled();
  });
});

describe("Choice controls", () => {
  it("Select reports the picked value", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(
      <Select
        label="Product status"
        value=""
        onChange={onChange}
        options={[
          { value: "active", label: "Active" },
          { value: "beta", label: "Beta" },
        ]}
      />,
    );
    await user.selectOptions(screen.getByLabelText("Product status"), "beta");
    expect(onChange).toHaveBeenCalledWith("beta");
  });

  it("Switch toggles with Space and exposes role=switch", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Switch label="Contact form" checked={false} onChange={onChange} />);
    const control = screen.getByRole("switch", { name: "Contact form" });
    expect(control.getAttribute("aria-checked")).toBe("false");
    control.focus();
    await user.keyboard(" ");
    expect(onChange).toHaveBeenCalledWith(true);
  });

  it("Checkbox supports the indeterminate state", () => {
    render(<Checkbox label="Select all" checked={false} indeterminate onChange={vi.fn()} />);
    const box = screen.getByRole("checkbox", { name: "Select all" }) as HTMLInputElement;
    expect(box.indeterminate).toBe(true);
  });

  it("Segmented with nothing chosen is reached by Tab on its first option, which carries the pointer", () => {
    render(
      <Segmented
        label="Publisher"
        options={[
          { value: "x", label: "Off", disabled: true },
          { value: "person", label: "Person" },
          { value: "org", label: "Organization" },
        ]}
        value=""
        onChange={() => {}}
        pointer="/publisher"
      />,
    );
    const person = screen.getByRole("radio", { name: "Person" });
    expect(person.tabIndex).toBe(0);
    expect(person.getAttribute("data-pointer")).toBe("/publisher");
    expect(screen.getByRole("radio", { name: "Organization" }).tabIndex).toBe(-1);
  });

  it("Segmented moves the choice with arrow keys", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(
      <Segmented
        label="Editor mode"
        value="edit"
        onChange={onChange}
        options={[
          { value: "edit", label: "Edit" },
          { value: "split", label: "Split" },
          { value: "preview", label: "Preview" },
        ]}
      />,
    );
    screen.getByRole("radio", { name: "Edit" }).focus();
    await user.keyboard("{ArrowRight}");
    expect(onChange).toHaveBeenCalledWith("split");
  });

  it("Segmented takes an extra class on its group", () => {
    const { rerender } = render(<Segmented label="Mode" value="a" onChange={() => {}} options={[{ value: "a", label: "A" }]} className="extra" />);
    expect(screen.getByRole("radiogroup").className).toMatch(/\bextra\b/);
    rerender(<Segmented label="Mode" value="a" onChange={() => {}} options={[{ value: "a", label: "A" }]} />);
    expect(screen.getByRole("radiogroup").className).not.toMatch(/undefined/);
  });
});

describe("Structure", () => {
  it("Tabs select with arrows and show the active panel", async () => {
    const user = userEvent.setup();
    function Harness() {
      const [value, setValue] = useState("doc");
      return (
        <Tabs
          label="Page sections"
          value={value}
          onChange={setValue}
          items={[
            { id: "doc", label: "Document", content: <p>Doc body</p> },
            { id: "seo", label: "SEO", count: 1, content: <p>SEO body</p> },
          ]}
        />
      );
    }
    render(<Harness />);
    expect(screen.getByText("Doc body")).toBeTruthy();
    screen.getByRole("tab", { name: /Document/ }).focus();
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: /SEO/ }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByText("SEO body")).toBeTruthy();
    // Only the active panel is exposed; the other one stays in the DOM, hidden.
    expect(screen.getByRole("tabpanel").textContent).toBe("SEO body");
    expect(screen.getByText("Doc body").closest("[role=tabpanel]")?.hasAttribute("hidden")).toBe(true);
  });

  it("Tabs aria-controls points to a rendered panel", () => {
    render(
      <Tabs
        label="Page sections"
        value="doc"
        onChange={() => {}}
        items={[
          { id: "doc", label: "Document", content: <p>Doc body</p> },
          { id: "seo", label: "SEO", content: <p>SEO body</p> },
        ]}
      />,
    );
    for (const tab of screen.getAllByRole("tab")) {
      const panel = document.getElementById(tab.getAttribute("aria-controls") ?? "");
      expect(panel).toBeTruthy();
      expect(panel?.getAttribute("role")).toBe("tabpanel");
      expect(panel?.getAttribute("aria-labelledby")).toBe(tab.id);
      expect(panel?.hasAttribute("hidden")).toBe(tab.getAttribute("aria-selected") !== "true");
    }
  });

  it("Breadcrumbs mark the current page", () => {
    render(
      <MemoryRouter>
        <Breadcrumbs items={[{ label: "Posts", to: "/posts" }, { label: "Hello world" }]} />
      </MemoryRouter>,
    );
    expect(screen.getByRole("navigation", { name: "Breadcrumbs" })).toBeTruthy();
    expect(screen.getByText("Hello world").getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "Posts" }).getAttribute("href")).toBe("/posts");
  });
});

describe("Table", () => {
  it("renders columns and a row menu that acts on its row", async () => {
    const user = userEvent.setup();
    const onTrash = vi.fn();
    const rows = [
      { id: 1, title: "Go generics" },
      { id: 2, title: "Why Wails" },
    ];
    render(
      <Table
        label="Posts"
        columns={[{ key: "title", header: "Title", render: (r) => r.title }]}
        rows={rows}
        getKey={(r) => r.id}
        rowLabel={(r) => r.title}
        rowActions={(r) => [{ id: "trash", label: "Move to trash", onSelect: () => onTrash(r.id) }]}
      />,
    );
    expect(screen.getByRole("columnheader", { name: "Title" })).toBeTruthy();
    expect(screen.getAllByRole("row")).toHaveLength(3);
    await user.click(screen.getByRole("button", { name: "Actions for Why Wails" }));
    await user.click(screen.getByRole("menuitem", { name: "Move to trash" }));
    expect(onTrash).toHaveBeenCalledWith(2);
  });

  it("shows the empty node when there are no rows", () => {
    render(
      <Table
        label="Posts"
        columns={[{ key: "title", header: "Title", render: () => null }]}
        rows={[]}
        getKey={() => 0}
        empty={<EmptyState title="No posts yet" />}
      />,
    );
    expect(screen.getByText("No posts yet")).toBeTruthy();
  });
});

describe("Status and feedback", () => {
  it("StatusPill spells the status out", () => {
    render(<StatusPill status="trashed" />);
    expect(screen.getByText("In the trash")).toBeTruthy();
  });

  it("Avatar exposes the name and shows initials", () => {
    render(<Avatar name="Alex Doe" />);
    expect(screen.getByRole("img", { name: "Alex Doe" }).textContent).toBe("AD");
  });

  it("InlineAlert uses an alert role for errors and status otherwise", () => {
    render(
      <>
        <InlineAlert tone="error">Could not save</InlineAlert>
        <InlineAlert tone="info">Shared by all languages</InlineAlert>
      </>,
    );
    expect(screen.getByRole("alert").textContent).toContain("Could not save");
    expect(screen.getByRole("status").textContent).toContain("Shared by all languages");
  });

  it("EmptyState shows title, description and action", () => {
    render(<EmptyState title="No posts yet" description="Posts appear here." action={<Button>Create</Button>} />);
    expect(screen.getByRole("heading", { name: "No posts yet" })).toBeTruthy();
    expect(screen.getByText("Posts appear here.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Create" })).toBeTruthy();
  });

  it("Skeleton is hidden from assistive tech", () => {
    const { container } = render(<Skeleton width={120} />);
    expect(container.firstElementChild?.getAttribute("aria-hidden")).toBe("true");
  });
});

describe("CodeBlock", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("shows the whole command and copies it", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    const cmd = "make user-create EMAIL=you@example.com OWNER=1";
    render(<CodeBlock code={cmd} />);
    expect(screen.getByText(cmd)).toBeTruthy();
    // fireEvent, not user-event: user-event replaces navigator.clipboard with its own stub.
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    expect(await screen.findByRole("button", { name: "Copied" })).toBeTruthy();
    expect(writeText).toHaveBeenCalledWith(cmd);
  });

  it("falls back to execCommand without the clipboard API", async () => {
    vi.stubGlobal("navigator", { ...navigator, clipboard: undefined });
    const exec = vi.fn().mockReturnValue(true);
    Object.defineProperty(document, "execCommand", { value: exec, configurable: true });
    render(<CodeBlock code="make user-reset EMAIL=a@b.c" />);
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    expect(await screen.findByRole("button", { name: "Copied" })).toBeTruthy();
    expect(exec).toHaveBeenCalledWith("copy");
  });
});
