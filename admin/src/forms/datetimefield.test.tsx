import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { blogManifestOf } from "../test/fixtures";
import { renderForm } from "../test/renderForm";

// blog's date field (openholm.com/modules/blog/fields.go).
const date = {
  type: "string",
  format: "date-time",
  pattern: "^$|^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})$",
  "x-openholm-widget": "datetime",
  title: "Publish date",
};
const schema = { type: "object", properties: { date } };

const input = () => screen.getByRole("textbox", { name: "Publish date" }) as HTMLInputElement;

describe("date-time field", () => {
  it("empty: the Auto state", () => {
    renderForm({ schema });
    expect(input().value).toBe("");
    expect(input().placeholder).toBe("YYYY-MM-DD HH:mm");
    expect(screen.getByText("Auto")).toBeTruthy();
    expect(screen.getByText("Set when first published. Edit to backdate.")).toBeTruthy();
  });

  it("typed in the site's time zone, stored as UTC", async () => {
    const { onValue } = renderForm({ schema, initial: { date: "2026-11-01T10:00:00Z" } });
    await userEvent.click(input());
    // The zone's offset on the date shown.
    expect(screen.getByText("Type or pick · Kyiv · UTC+2")).toBeTruthy();
    await userEvent.clear(input());
    expect(onValue).toHaveBeenLastCalledWith({});
    await userEvent.type(input(), "2026-11-03 09:00");
    expect(onValue).toHaveBeenLastCalledWith({ date: "2026-11-03T07:00:00Z" });
    // Summer time: UTC+3.
    await userEvent.clear(input());
    await userEvent.type(input(), "2026-07-01 09:00");
    expect(onValue).toHaveBeenLastCalledWith({ date: "2026-07-01T06:00:00Z" });
    expect(screen.queryByText("Auto")).toBeNull();
    expect(screen.getByText("Kyiv")).toBeTruthy();
  });

  it("shows a stored value in the site's zone; a wrong form is an error on leaving", async () => {
    const { onValue } = renderForm({ schema, initial: { date: "2026-11-03T07:00:00Z" } });
    expect(input().value).toBe("2026-11-03 09:00");
    await userEvent.clear(input());
    await userEvent.type(input(), "2026-11-3");
    await userEvent.tab();
    expect(input().getAttribute("aria-invalid")).toBe("true");
    expect(screen.getByText("This value has the wrong format.")).toBeTruthy();
    // Clearing the text removes the value.
    await userEvent.clear(input());
    expect(onValue).toHaveBeenLastCalledWith({});
  });

  it("UTC site: no offset to add", async () => {
    const { onValue } = renderForm({ schema, manifest: blogManifestOf({ timeZone: "UTC" }) });
    await userEvent.type(input(), "2026-11-03 09:00");
    expect(onValue).toHaveBeenLastCalledWith({ date: "2026-11-03T09:00:00Z" });
  });

  it("picker: month grid, keys, time boxes, Apply", async () => {
    const { onValue } = renderForm({ schema, initial: { date: "2026-11-03T07:00:00Z" } });
    await userEvent.click(screen.getByRole("button", { name: "Choose date and time" }));
    const dialog = screen.getByRole("dialog", { name: "Choose date and time" });
    expect(within(dialog).getByText("November 2026")).toBeTruthy();
    expect(within(dialog).getByText("Kyiv · UTC+2 · site timezone")).toBeTruthy();
    const grid = within(dialog).getByRole("grid", { name: "November 2026" });
    // Today's cell also says "Today" to screen readers.
    const day = () => within(grid).getByRole("gridcell", { selected: true }).textContent?.replace("Today", "");
    expect(day()).toBe("3");
    // The chosen day has the focus: → moves a day, PageDown a month.
    await userEvent.keyboard("{ArrowRight}{Enter}");
    expect(day()).toBe("4");
    await userEvent.keyboard("{PageDown}{Enter}");
    expect(within(dialog).getByText("December 2026")).toBeTruthy();
    // ↑ in the hour box: one hour; in the minute box: five minutes.
    const hour = within(dialog).getByRole("spinbutton", { name: "Hour" });
    hour.focus();
    await userEvent.keyboard("{ArrowUp}");
    expect(hour.getAttribute("aria-valuenow")).toBe("10");
    const minute = within(dialog).getByRole("spinbutton", { name: "Minute" });
    minute.focus();
    await userEvent.keyboard("{ArrowUp}{ArrowUp}");
    expect((minute as HTMLInputElement).value).toBe("10");
    expect(onValue).not.toHaveBeenCalled();
    await userEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    // 2026-12-04 10:10 in Kyiv (UTC+2).
    expect(onValue).toHaveBeenLastCalledWith({ date: "2026-12-04T08:10:00Z" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(input().value).toBe("2026-12-04 10:10");
  });

  it("picker: digits typed into the time boxes set the hour and the minute", async () => {
    const { onValue } = renderForm({ schema, initial: { date: "2026-11-03T07:00:00Z" } });
    await userEvent.click(screen.getByRole("button", { name: "Choose date and time" }));
    const dialog = screen.getByRole("dialog", { name: "Choose date and time" });
    const hour = within(dialog).getByRole("spinbutton", { name: "Hour" }) as HTMLInputElement;
    // A real text box: a click focuses it and shows the caret (a span with tabindex had neither).
    expect(hour.tagName).toBe("INPUT");
    await userEvent.click(hour);
    expect(document.activeElement).toBe(hour);
    await userEvent.keyboard("15");
    expect(hour.getAttribute("aria-valuenow")).toBe("15");
    // A digit that cannot start a two-digit hour stands alone; the next one starts over.
    await userEvent.keyboard("7");
    expect(hour.value).toBe("07");
    await userEvent.keyboard("2");
    expect(hour.value).toBe("02");
    // Letters change nothing.
    await userEvent.keyboard("x");
    expect(hour.value).toBe("02");
    // Backspace takes the last digit off: 2 → 0; then 1, 8 → 18; Backspace → 1, and 9 → 19.
    await userEvent.keyboard("{Backspace}");
    expect(hour.value).toBe("00");
    await userEvent.keyboard("18{Backspace}");
    expect(hour.value).toBe("01");
    await userEvent.keyboard("9");
    expect(hour.value).toBe("19");
    await userEvent.keyboard("{Backspace}{Backspace}23");
    expect(hour.value).toBe("23");
    const minute = within(dialog).getByRole("spinbutton", { name: "Minute" }) as HTMLInputElement;
    await userEvent.click(minute);
    await userEvent.keyboard("37");
    expect(minute.value).toBe("37");
    await userEvent.click(within(dialog).getByRole("button", { name: "Apply" }));
    // 2026-11-03 23:37 in Kyiv (UTC+2).
    expect(onValue).toHaveBeenLastCalledWith({ date: "2026-11-03T21:37:00Z" });
  });

  it("picker: lives outside the field's scrolling parents, fixed on the screen", async () => {
    renderForm({ schema, initial: { date: "2026-11-03T07:00:00Z" } });
    const field = input().closest("div")!.parentElement!;
    await userEvent.click(screen.getByRole("button", { name: "Choose date and time" }));
    const picker = screen.getByRole("dialog", { name: "Choose date and time" });
    // A sheet's body scrolls (overflow: auto) and would clip a popover kept inside it.
    expect(field.contains(picker)).toBe(false);
    expect(picker.style.position).toBe("fixed");
    // A press inside the picker keeps it open.
    await userEvent.click(within(picker).getByRole("button", { name: "Now" }));
    expect(screen.getByRole("dialog", { name: "Choose date and time" })).toBeTruthy();
  });

  it("picker: Tab goes through the days, the hour, the minute, Now, Clear and Apply", async () => {
    renderForm({ schema, initial: { date: "2026-11-03T07:00:00Z" } });
    await userEvent.click(screen.getByRole("button", { name: "Choose date and time" }));
    const dialog = screen.getByRole("dialog", { name: "Choose date and time" });
    // The chosen day has the focus on opening.
    expect(document.activeElement?.getAttribute("role")).toBe("gridcell");
    const names: string[] = [];
    for (let i = 0; i < 5; i++) {
      await userEvent.tab();
      names.push(document.activeElement?.getAttribute("aria-label") ?? document.activeElement?.textContent ?? "");
    }
    expect(names).toEqual(["Hour", "Minute", "Now", "Clear", "Apply"]);
    expect(dialog.contains(document.activeElement)).toBe(true);
  });

  it("picker: Clear removes the value", async () => {
    const { onValue } = renderForm({ schema, initial: { date: "2026-11-03T07:00:00Z" } });
    await userEvent.click(screen.getByRole("button", { name: "Choose date and time" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Clear" }));
    expect(onValue).toHaveBeenLastCalledWith({});
    expect(input().value).toBe("");
    expect(screen.getByText("Auto")).toBeTruthy();
  });
});
