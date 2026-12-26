import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf } from "../test/fixtures";
import { setPhone } from "../test/phone";
import { json } from "../test/mockApi";
import { renderApp } from "../test/renderApp";
import { formatDateTime } from "./format";
import { signedIn } from "./list/listFixtures";

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  setPhone(true);
});
afterEach(() => vi.unstubAllGlobals());

const list = () => screen.findByRole("list", { name: "Pages" });

describe("document list on a phone", () => {
  it("a row links to the document and shows title, status and the last change", async () => {
    signedIn();
    renderApp("/c/pages");
    const row = await within(await list()).findByRole("link", { name: /About/ });
    expect(row.getAttribute("href")).toBe("/c/pages/a");
    expect(row.textContent).toContain("Published");
    expect(row.textContent).toContain(formatDateTime("2026-12-10T10:00:00Z"));
  });

  it("a document missing in the working language opens in a language it has", async () => {
    signedIn();
    renderApp("/c/pages");
    const row = await within(await list()).findByRole("link", { name: /Контакти/ });
    expect(row.getAttribute("href")).toBe("/c/pages/uk-id");
    expect(row.textContent).toContain("Missing");
  });

  it("no selection boxes, view toggle, legend or row menus; New is offered", async () => {
    signedIn();
    renderApp("/c/pages");
    await within(await list()).findByRole("link", { name: /About/ });
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(screen.queryByRole("button", { name: /Actions for|Cards|Table/ })).toBeNull();
    // Short, so it stands beside the title.
    expect(screen.getByRole("button", { name: "New page" }).textContent).toBe("New");
    expect(screen.queryByRole("table")).toBeNull();
    expect(document.querySelector("footer")!.textContent).not.toContain("Outdated");
  });

  it("an empty list offers New", async () => {
    signedIn({}, []);
    renderApp("/c/pages");
    expect(await screen.findByText("No pages yet")).toBeTruthy();
    expect(screen.getByRole("button", { name: "New page" })).toBeTruthy();
    expect(screen.getByText("Create the first page and it will show up here.")).toBeTruthy();
  });

  it("search stays, the filters open behind one button that counts them", async () => {
    signedIn();
    renderApp("/c/pages");
    const user = userEvent.setup();
    await within(await list()).findByRole("link", { name: /About/ });
    expect(screen.getByRole("searchbox", { name: "Search pages" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Status: all" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Filters" }));
    const dialog = screen.getByRole("dialog", { name: "Filters" });
    await user.click(within(dialog).getByRole("button", { name: "Status: all" }));
    await user.click(screen.getByRole("checkbox", { name: "Draft" }));
    await user.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(await screen.findByRole("button", { name: "Filters, 1 on" })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("link", { name: /About/ })).toBeNull());
    expect(screen.getByRole("link", { name: /Services/ })).toBeTruthy();
  });

  it("a cards view shows rows", async () => {
    signedIn({ "GET /sites/1/views": () => json([]) });
    renderApp("/c/pages?mode=cards");
    expect(await within(await list()).findByRole("link", { name: /About/ })).toBeTruthy();
    expect(document.querySelector('[class*="cardsArea"]')).toBeNull();
  });
});

describe("term list on a phone", () => {
  it("offers New", async () => {
    signedIn({
      "GET /sites/1/manifest": () => {
        const m = manifestOf(1);
        Object.assign(m.collections, { "taxonomy.tags": { ...m.collections.pages, label: "Tags", kind: "taxonomy" } });
        return json(m);
      },
      "GET /modules/taxonomy/1/vocabularies/tags/tree": () => json({ vocabulary: { name: "tags", tree: false, label: "Tags", create: true, publish: true }, terms: [] }),
    });
    renderApp("/t/taxonomy.tags");
    expect(await screen.findByText("No pages yet")).toBeTruthy();
    expect(screen.getByRole("button", { name: "New page" })).toBeTruthy();
  });
});
