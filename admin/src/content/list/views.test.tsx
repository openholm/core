import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { json, noContent, problem } from "../../test/mockApi";
import { renderApp } from "../../test/renderApp";
import { signedIn } from "./listFixtures";

const view = (id: number, name: string, params: Record<string, unknown>) => ({
  id,
  type: "pages",
  name,
  params: { v: 1, ...params },
  createdAt: "2026-12-14T10:00:00Z",
  updatedAt: "2026-12-14T10:00:00Z",
});

const panel = () => screen.getByRole("navigation", { name: "Content" });
const group = () => within(panel()).getByRole("region", { name: "Saved views · Pages" });

beforeEach(() => {
  vi.setSystemTime(new Date("2026-12-14T12:00:00Z"));
  localStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("saved views", () => {
  it("Save view stores the search and filters, then the panel lists the view with its count", async () => {
    let saved: ReturnType<typeof view>[] = [];
    const api = signedIn({
      "GET /sites/1/views": () => json(saved),
      "POST /sites/1/views": async (req) => {
        const body = (await req.json()) as { name: string; params: Record<string, unknown> };
        saved = [view(5, body.name, body.params)];
        return json(saved[0], 201);
      },
    });
    const { router } = renderApp("/c/pages?status=draft,unpublished");
    await screen.findByRole("link", { name: "Services" });
    await userEvent.click(screen.getByRole("button", { name: "Save view" }));
    await userEvent.type(screen.getByRole("textbox", { name: "View name" }), "Drafts");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(router.state.location.search).toContain("view=5"));
    const body = api.bodies["POST /sites/1/views"]![0] as { type: string; name: string; params: Record<string, unknown> };
    expect(body.type).toBe("pages");
    expect(body.name).toBe("Drafts");
    expect(body.params).toMatchObject({ v: 1, status: ["draft", "unpublished"] });
    expect(body.params).not.toHaveProperty("page");
    await waitFor(() => {
      const item = within(group()).getByRole("link", { name: /Drafts/ });
      expect(item.textContent).toContain("2");
      expect(item.getAttribute("aria-current")).toBe("page");
    });
  });

  it("clicking a view applies it; changing a filter offers Update and Save as new", async () => {
    const api = signedIn({
      "GET /sites/1/views": () => json([view(5, "Drafts", { status: ["draft"] })]),
      "PUT /sites/1/views/5": () => json(view(5, "Drafts", { status: ["draft", "unpublished"] })),
    });
    const { router } = renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    await userEvent.click(await within(group()).findByRole("link", { name: /Drafts/ }));
    await waitFor(() => expect(screen.queryByRole("link", { name: "About" })).toBeNull());
    expect(router.state.location.search).toContain("view=5");
    await userEvent.click(screen.getByRole("button", { name: "Status: Draft" }));
    await userEvent.click(within(screen.getByRole("dialog", { name: "Status" })).getByRole("checkbox", { name: "Unpublished" }));
    await userEvent.keyboard("{Escape}");
    expect(within(group()).getByRole("link", { name: /Drafts/ }).getAttribute("aria-current")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Save view" }));
    expect(screen.getByRole("menuitem", { name: "Save as new view…" })).toBeTruthy();
    await userEvent.click(screen.getByRole("menuitem", { name: "Update “Drafts”" }));
    await waitFor(() => expect(api.count("PUT /sites/1/views/5")).toBe(1));
    expect(api.bodies["PUT /sites/1/views/5"]![0]).toMatchObject({ params: { status: ["draft", "unpublished"] } });
  });

  it("a Table view opens as a table and is marked, though the browser keeps Cards for the type", async () => {
    localStorage.setItem("openholm.list.mode.pages", "cards");
    signedIn({ "GET /sites/1/views": () => json([view(5, "Drafts", { status: ["draft"] })]) });
    renderApp("/c/pages");
    await screen.findByRole("list", { name: "Pages" });
    await userEvent.click(await within(group()).findByRole("link", { name: /Drafts/ }));
    expect(await screen.findByRole("table", { name: "Pages" })).toBeTruthy();
    await waitFor(() => expect(within(group()).getByRole("link", { name: /Drafts/ }).getAttribute("aria-current")).toBe("page"));
    await userEvent.click(screen.getByRole("button", { name: "Save view" }));
    expect(screen.queryByRole("menuitem", { name: "Update “Drafts”" })).toBeNull();
  });

  it("a taken name shows an error", async () => {
    signedIn({
      "GET /sites/1/views": () => json([]),
      "POST /sites/1/views": () => problem(409, "name_taken", { detail: "you already have a view with this name" }),
    });
    renderApp("/c/pages?status=draft");
    await screen.findByRole("link", { name: "Services" });
    await userEvent.click(screen.getByRole("button", { name: "Save view" }));
    await userEvent.type(screen.getByRole("textbox", { name: "View name" }), "Drafts");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("You already have a view with this name.")).toBeTruthy();
  });

  it("rename and delete from the view's menu", async () => {
    let views = [view(5, "Drafts", { status: ["draft"] })];
    const api = signedIn({
      "GET /sites/1/views": () => json(views),
      "PUT /sites/1/views/5": async (req) => {
        const body = (await req.json()) as { name: string };
        views = [{ ...views[0]!, name: body.name }];
        return json(views[0]);
      },
      "DELETE /sites/1/views/5": () => {
        views = [];
        return noContent();
      },
    });
    const { router } = renderApp("/c/pages?status=draft&view=5");
    await screen.findByRole("region", { name: "Saved views · Pages" });
    await within(group()).findByRole("link", { name: /Drafts/ });
    await userEvent.click(within(group()).getByRole("button", { name: "Actions for Drafts" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Rename…" }));
    const name = screen.getByRole("textbox", { name: "View name" });
    await userEvent.clear(name);
    await userEvent.type(name, "My drafts");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await within(group()).findByRole("link", { name: /My drafts/ })).toBeTruthy();
    expect(api.bodies["PUT /sites/1/views/5"]![0]).toEqual({ name: "My drafts" });
    await userEvent.click(within(group()).getByRole("button", { name: "Actions for My drafts" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "Saved views · Pages" })).toBeNull());
    expect(router.state.location.search).not.toContain("view=");
    expect(router.state.location.search).toContain("status=draft");
  });

  it("no group outside the list, nor without views", async () => {
    signedIn({ "GET /sites/1/views": () => json([]) });
    renderApp("/c/pages");
    await screen.findByRole("link", { name: "About" });
    expect(screen.queryByRole("region", { name: "Saved views · Pages" })).toBeNull();
  });
});
